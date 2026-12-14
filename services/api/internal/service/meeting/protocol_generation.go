package meetingsvc

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
)

// Protocol template bounds. They keep one LLM request predictable and stop a
// template from turning into a second, hidden prompt language.
const (
	maxProtocolTemplateName   = 120
	maxProtocolDescription    = 500
	maxProtocolInstruction    = 4000
	maxProtocolSections       = 12
	maxProtocolSectionTitle   = 80
	maxProtocolSectionHint    = 300
	maxProtocolTranscriptRune = 60_000
	// protocolMaxTokens bounds one generated protocol.
	protocolMaxTokens = 6000
)

// BaseProtocolTemplate is the built-in template. It is a code constant rather
// than a row: a meeting with a nil protocol_template_id was produced by it, and
// an empty project needs no seeding to get a usable protocol.
var BaseProtocolTemplate = meetingdom.ProtocolTemplate{
	Name:        "Base meeting protocol",
	Description: "Participants, discussion, decisions, action items and open questions.",
	Instruction: "Summarize the meeting from the transcript. Never invent facts that are not in it; when something is unclear, record it as an open question.",
	Sections: []meetingdom.ProtocolSection{
		{Title: "Participants", Hint: "Who spoke and in what role."},
		{Title: "Agenda", Hint: "The topics that were discussed, in the order they came up."},
		{Title: "Discussion", Hint: "The key points of each topic with the arguments that were raised."},
		{Title: "Decisions", Hint: "What was decided, by whom, and on what grounds."},
		{Title: "Action items", Hint: "Tasks with the owner and deadline that were named."},
		{Title: "Open questions", Hint: "What was left unresolved and needs a follow-up."},
	},
}

// RequestProtocol queues a protocol generation for one meeting. It is the only
// way a protocol is created: nothing is generated automatically after a
// transcription.
func (s *Service) RequestProtocol(ctx context.Context, projectID, meetingID, actorID uuid.UUID, templateID *uuid.UUID) (*meetingdom.Meeting, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return nil, err
	}
	if m.Status == meetingdom.MeetingCancelled {
		return nil, meetingdom.ErrMeetingEnded
	}
	if m.TranscriptionStatus != meetingdom.TranscriptionReady || m.TranscriptText == nil {
		return nil, meetingdom.ErrProtocolNotReady
	}
	if m.ProtocolGenerationStatus == meetingdom.ProtocolGenerationQueued || m.ProtocolGenerationStatus == meetingdom.ProtocolGenerationRunning {
		return nil, meetingdom.ErrProtocolBusy
	}
	if templateID != nil {
		if _, err := s.repo.FindProtocolTemplate(ctx, projectID, *templateID); err != nil {
			return nil, err
		}
	} else {
		// An explicit template wins, then the project default, then the
		// built-in base (nil template id).
		def, err := s.repo.FindDefaultProtocolTemplate(ctx, projectID)
		if err != nil {
			return nil, err
		}
		if def != nil {
			templateID = &def.ID
		}
	}
	if err := s.repo.QueueProtocolGeneration(ctx, m.ID, templateID, actorID); err != nil {
		return nil, err
	}
	m.ProtocolGenerationStatus = meetingdom.ProtocolGenerationQueued
	m.ProtocolGenerationNotice = ""
	m.ProtocolTemplateID = templateID
	m.ProtocolRequestedBy = &actorID
	s.publish(ctx, m, events.TopicMeetingUpdated, actorID, nil)
	return m, nil
}

// GenerateProtocol builds the protocol for a meeting claimed by the worker,
// stores it, and attaches it to the source task. Provider failures do not fail
// the request: the deterministic base protocol is stored with a notice that
// explains why, so the organizer always gets something editable.
func (s *Service) GenerateProtocol(ctx context.Context, m *meetingdom.Meeting) error {
	transcript := ""
	if m.TranscriptText != nil {
		transcript = *m.TranscriptText
	}
	markdown, notice := s.buildProtocol(ctx, m, transcript)
	actor := actorOrCreator(m)
	if m.ProtocolRequestedBy != nil {
		actor = *m.ProtocolRequestedBy
	}
	if err := s.ensureProtocolFile(ctx, m, markdown, actor); err != nil {
		return err
	}
	if err := s.repo.SetProtocolGenerationResult(ctx, m.ID, m.ProtocolTemplateID, markdown, notice); err != nil {
		return err
	}
	m.ProtocolMarkdown = &markdown
	m.ProtocolGenerationStatus = meetingdom.ProtocolGenerationReady
	m.ProtocolGenerationNotice = notice
	s.publish(ctx, m, events.TopicMeetingUpdated, actor, nil)
	if m.SourceTaskID == nil {
		return s.repo.SetAttachmentStatus(ctx, m.ID, meetingdom.AttachmentNotNeeded)
	}
	if _, err := s.AttachToTask(ctx, meetingdom.AttachInput{
		ProjectID: m.ProjectID, MeetingID: m.ID, TaskID: *m.SourceTaskID, ActorID: actor,
	}); err != nil {
		// The protocol itself is durable; the attachment has its own retry
		// queue and must not turn a stored protocol into a failure.
		_ = s.repo.DeferProtocolAttachment(ctx, m.ID, time.Now().Add(time.Minute))
		_ = s.repo.SetAttachmentStatus(ctx, m.ID, meetingdom.AttachmentFailed)
		m.ProtocolAttachmentStatus = meetingdom.AttachmentFailed
		s.publish(ctx, m, events.TopicMeetingUpdated, actor, nil)
	}
	return nil
}

// ProtocolView returns the protocol panel state for one meeting.
func (s *Service) ProtocolView(ctx context.Context, projectID, meetingID uuid.UUID) (*meetingdom.ProtocolView, error) {
	m, err := s.repo.FindByID(ctx, projectID, meetingID)
	if err != nil {
		return nil, err
	}
	view := &meetingdom.ProtocolView{
		TemplateID: m.ProtocolTemplateID, GenerationStatus: m.ProtocolGenerationStatus,
		Notice: m.ProtocolGenerationNotice, UpdatedAt: m.UpdatedAt,
	}
	if m.ProtocolMarkdown != nil {
		view.Markdown = *m.ProtocolMarkdown
	}
	if m.ProtocolTemplateID != nil {
		template, err := s.repo.FindProtocolTemplate(ctx, projectID, *m.ProtocolTemplateID)
		if err == nil && template != nil {
			view.TemplateName = template.Name
		}
	}
	return view, nil
}

// buildProtocol returns the markdown and, when the AI path was unavailable, a
// notice naming the reason the base protocol was used instead.
func (s *Service) buildProtocol(ctx context.Context, m *meetingdom.Meeting, transcript string) (string, string) {
	template := BaseProtocolTemplate
	if m.ProtocolTemplateID != nil {
		stored, err := s.repo.FindProtocolTemplate(ctx, m.ProjectID, *m.ProtocolTemplateID)
		if err != nil {
			return s.baseProtocol(ctx, m, transcript), "the selected template is no longer available"
		}
		template = *stored
	}
	if s.providers == nil {
		return s.baseProtocol(ctx, m, transcript), "the protocol provider is not configured"
	}
	system, user := buildProtocolPrompt(m, transcript, template, s.providers.ProtocolLanguage(ctx))
	reply, err := s.providers.Chat(ctx, system, user, protocolMaxTokens)
	if err != nil {
		return s.baseProtocol(ctx, m, transcript), truncateNotice(err.Error())
	}
	return stripMarkdownFence(reply), ""
}

// baseProtocol is the deterministic fallback: the transcript itself, wrapped in
// the meeting header, which the organizer can edit like any other protocol.
func (s *Service) baseProtocol(ctx context.Context, m *meetingdom.Meeting, transcript string) string {
	participants, err := s.repo.ListParticipants(ctx, m.ID)
	if err != nil {
		participants = nil
	}
	return BuildProtocolMarkdown(m, transcript, m.TranscriptSegments, participants)
}

// buildProtocolPrompt assembles the two messages the model sees: the template
// instruction plus the section contract, then the meeting metadata and
// transcript.
func buildProtocolPrompt(m *meetingdom.Meeting, transcript string, template meetingdom.ProtocolTemplate, language string) (string, string) {
	var system strings.Builder
	system.WriteString("You write meeting minutes in Markdown from a meeting transcript.\n\n")
	system.WriteString("Template: " + template.Name + "\n")
	if template.Description != "" {
		system.WriteString("Purpose: " + template.Description + "\n")
	}
	system.WriteString("\nInstructions:\n" + template.Instruction + "\n")
	sections := template.Sections
	if len(sections) == 0 {
		sections = BaseProtocolTemplate.Sections
	}
	system.WriteString("\nUse exactly these top-level sections, in this order, each as a `## ` heading:\n")
	for _, section := range sections {
		system.WriteString("- " + section.Title)
		if section.Hint != "" {
			system.WriteString(" — " + section.Hint)
		}
		system.WriteString("\n")
	}
	system.WriteString("\nStart with a single `# ` heading that is the meeting title, then the sections. ")
	system.WriteString("Return only the Markdown document: no preamble, no code fences, no commentary. ")
	if strings.TrimSpace(language) != "" {
		system.WriteString("Write in the language of the transcript (most likely " + strings.TrimSpace(language) + ").")
	} else {
		system.WriteString("Write in the language of the transcript.")
	}

	var user strings.Builder
	user.WriteString("Meeting: " + m.Title + "\n")
	user.WriteString("Date: " + m.ScheduledAt.UTC().Format(time.RFC3339) + "\n")
	fmt.Fprintf(&user, "Planned duration: %d minutes\n", m.DurationMinutes)
	if strings.TrimSpace(m.Description) != "" {
		user.WriteString("Description: " + strings.TrimSpace(m.Description) + "\n")
	}
	user.WriteString("\nTranscript:\n")
	user.WriteString(truncateTranscript(transcript))
	return system.String(), user.String()
}

// truncateTranscript keeps the request inside a predictable size while telling
// the model that the tail is missing.
func truncateTranscript(transcript string) string {
	transcript = strings.TrimSpace(transcript)
	if utf8.RuneCountInString(transcript) <= maxProtocolTranscriptRune {
		return transcript
	}
	runes := []rune(transcript)
	total := len(runes)
	head := string(runes[:maxProtocolTranscriptRune])
	return fmt.Sprintf("%s\n\n[transcript truncated: the first %d of %d characters are shown]", head, maxProtocolTranscriptRune, total)
}

// stripMarkdownFence removes a wrapper the model adds despite being asked not
// to, because the stored file would otherwise start with ```markdown.
func stripMarkdownFence(reply string) string {
	text := strings.TrimSpace(reply)
	if !strings.HasPrefix(text, "```") {
		return text
	}
	lines := strings.Split(text, "\n")
	if len(lines) < 2 || !strings.HasSuffix(strings.TrimSpace(lines[len(lines)-1]), "```") {
		return text
	}
	return strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
}

func truncateNotice(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "the protocol provider failed"
	}
	runes := []rune(reason)
	if len(runes) > 500 {
		reason = string(runes[:500]) + "…"
	}
	return reason
}

// ── Project templates ───────────────────────────────────────────────────────

// ListProtocolTemplates returns the built-in base first (zero ID) and then the
// project's own templates.
func (s *Service) ListProtocolTemplates(ctx context.Context, projectID uuid.UUID) ([]*meetingdom.ProtocolTemplate, error) {
	stored, err := s.repo.ListProtocolTemplates(ctx, projectID)
	if err != nil {
		return nil, err
	}
	base := BaseProtocolTemplate
	base.ProjectID = projectID
	out := make([]*meetingdom.ProtocolTemplate, 0, len(stored)+1)
	out = append(out, &base)
	return append(out, stored...), nil
}

func (s *Service) CreateProtocolTemplate(ctx context.Context, in meetingdom.ProtocolTemplateInput) (*meetingdom.ProtocolTemplate, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	name, description, instruction, sections, err := normaliseTemplateInput(in)
	if err != nil {
		return nil, err
	}
	if err := s.ensureTemplateNameFree(ctx, in.ProjectID, name, uuid.Nil); err != nil {
		return nil, err
	}
	now := time.Now()
	actor := in.ActorID
	template := &meetingdom.ProtocolTemplate{
		ID: uuid.New(), ProjectID: in.ProjectID, Name: name, Description: description,
		Instruction: instruction, Sections: sections, CreatedBy: &actor, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.CreateProtocolTemplate(ctx, template); err != nil {
		return nil, err
	}
	if in.IsDefault {
		if err := s.repo.SetDefaultProtocolTemplate(ctx, in.ProjectID, template.ID); err != nil {
			return nil, err
		}
		template.IsDefault = true
	}
	return template, nil
}

func (s *Service) UpdateProtocolTemplate(ctx context.Context, in meetingdom.ProtocolTemplateInput) (*meetingdom.ProtocolTemplate, error) {
	if err := s.enabled(); err != nil {
		return nil, err
	}
	if in.ID == uuid.Nil {
		return nil, meetingdom.ErrInvalidMeeting
	}
	name, description, instruction, sections, err := normaliseTemplateInput(in)
	if err != nil {
		return nil, err
	}
	existing, err := s.repo.FindProtocolTemplate(ctx, in.ProjectID, in.ID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureTemplateNameFree(ctx, in.ProjectID, name, in.ID); err != nil {
		return nil, err
	}
	existing.Name, existing.Description, existing.Instruction, existing.Sections = name, description, instruction, sections
	// The default flag is owned by SetDefaultProtocolTemplate, which clears the
	// previous default in the same transaction.
	existing.IsDefault = false
	if err := s.repo.UpdateProtocolTemplate(ctx, existing); err != nil {
		return nil, err
	}
	if in.IsDefault {
		if err := s.repo.SetDefaultProtocolTemplate(ctx, in.ProjectID, existing.ID); err != nil {
			return nil, err
		}
		existing.IsDefault = true
	}
	return existing, nil
}

func (s *Service) DeleteProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) error {
	if err := s.enabled(); err != nil {
		return err
	}
	return s.repo.DeleteProtocolTemplate(ctx, projectID, id)
}

func (s *Service) SetDefaultProtocolTemplate(ctx context.Context, projectID, id uuid.UUID) error {
	if err := s.enabled(); err != nil {
		return err
	}
	return s.repo.SetDefaultProtocolTemplate(ctx, projectID, id)
}

// ensureTemplateNameFree enforces the case-insensitive uniqueness the database
// index guarantees, so a duplicate is answered as a validation error rather
// than as a storage failure.
func (s *Service) ensureTemplateNameFree(ctx context.Context, projectID uuid.UUID, name string, exceptID uuid.UUID) error {
	templates, err := s.repo.ListProtocolTemplates(ctx, projectID)
	if err != nil {
		return err
	}
	for _, template := range templates {
		if template.ID == exceptID {
			continue
		}
		if strings.EqualFold(template.Name, name) {
			return meetingdom.ErrProtocolTemplateNameTaken
		}
	}
	return nil
}

func normaliseTemplateInput(in meetingdom.ProtocolTemplateInput) (string, string, string, []meetingdom.ProtocolSection, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxProtocolTemplateName {
		return "", "", "", nil, fmt.Errorf("%w: template name must be 1-120 characters", meetingdom.ErrInvalidMeeting)
	}
	description := strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(description) > maxProtocolDescription {
		return "", "", "", nil, fmt.Errorf("%w: template description is too long", meetingdom.ErrInvalidMeeting)
	}
	instruction := strings.TrimSpace(in.Instruction)
	if instruction == "" || utf8.RuneCountInString(instruction) > maxProtocolInstruction {
		return "", "", "", nil, fmt.Errorf("%w: template instruction must be 1-4000 characters", meetingdom.ErrInvalidMeeting)
	}
	if len(in.Sections) > maxProtocolSections {
		return "", "", "", nil, fmt.Errorf("%w: a template accepts at most 12 sections", meetingdom.ErrInvalidMeeting)
	}
	sections := make([]meetingdom.ProtocolSection, 0, len(in.Sections))
	for _, section := range in.Sections {
		title := strings.TrimSpace(section.Title)
		hint := strings.TrimSpace(section.Hint)
		if title == "" || utf8.RuneCountInString(title) > maxProtocolSectionTitle {
			return "", "", "", nil, fmt.Errorf("%w: section titles must be 1-80 characters", meetingdom.ErrInvalidMeeting)
		}
		if utf8.RuneCountInString(hint) > maxProtocolSectionHint {
			return "", "", "", nil, fmt.Errorf("%w: section hints are at most 300 characters", meetingdom.ErrInvalidMeeting)
		}
		sections = append(sections, meetingdom.ProtocolSection{Title: title, Hint: hint})
	}
	return name, description, instruction, sections, nil
}
