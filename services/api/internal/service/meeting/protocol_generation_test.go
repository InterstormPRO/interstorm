package meetingsvc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

// protocolRepoStub adds the on-demand protocol methods to the meeting stub, so
// a test only has to fill in the template list and see what was queued.
type protocolRepoStub struct {
	*meetingRepoStub
	templates      []*meetingdom.ProtocolTemplate
	queued         bool
	queuedTemplate *uuid.UUID
	queuedActor    uuid.UUID
	storedMarkdown string
	storedNotice   string
	storedTemplate *uuid.UUID
	protocolFiles  []uuid.UUID
	deferred       int
}

func (r *protocolRepoStub) ListProtocolTemplates(context.Context, uuid.UUID) ([]*meetingdom.ProtocolTemplate, error) {
	return r.templates, nil
}

func (r *protocolRepoStub) FindProtocolTemplate(_ context.Context, _ uuid.UUID, id uuid.UUID) (*meetingdom.ProtocolTemplate, error) {
	for _, template := range r.templates {
		if template.ID == id {
			return template, nil
		}
	}
	return nil, meetingdom.ErrProtocolTemplateNotFound
}

func (r *protocolRepoStub) FindDefaultProtocolTemplate(context.Context, uuid.UUID) (*meetingdom.ProtocolTemplate, error) {
	for _, template := range r.templates {
		if template.IsDefault {
			return template, nil
		}
	}
	return nil, nil
}

func (r *protocolRepoStub) CreateProtocolTemplate(_ context.Context, t *meetingdom.ProtocolTemplate) error {
	r.templates = append(r.templates, t)
	return nil
}

func (r *protocolRepoStub) UpdateProtocolTemplate(_ context.Context, t *meetingdom.ProtocolTemplate) error {
	for i, existing := range r.templates {
		if existing.ID == t.ID {
			r.templates[i] = t
			return nil
		}
	}
	return meetingdom.ErrProtocolTemplateNotFound
}

func (r *protocolRepoStub) DeleteProtocolTemplate(_ context.Context, _ uuid.UUID, id uuid.UUID) error {
	for i, template := range r.templates {
		if template.ID == id {
			r.templates = append(r.templates[:i], r.templates[i+1:]...)
			return nil
		}
	}
	return meetingdom.ErrProtocolTemplateNotFound
}

func (r *protocolRepoStub) SetDefaultProtocolTemplate(_ context.Context, _ uuid.UUID, id uuid.UUID) error {
	for _, template := range r.templates {
		template.IsDefault = template.ID == id
	}
	return nil
}

func (r *protocolRepoStub) QueueProtocolGeneration(_ context.Context, _ uuid.UUID, templateID *uuid.UUID, actorID uuid.UUID) error {
	r.queued = true
	r.queuedTemplate = templateID
	r.queuedActor = actorID
	return nil
}

func (r *protocolRepoStub) SetProtocolGenerationResult(_ context.Context, _ uuid.UUID, templateID *uuid.UUID, markdown, notice string) error {
	r.storedMarkdown, r.storedNotice, r.storedTemplate = markdown, notice, templateID
	return nil
}

func (r *protocolRepoStub) SetProtocolFile(_ context.Context, _, fileID uuid.UUID) error {
	r.protocolFiles = append(r.protocolFiles, fileID)
	return nil
}

func (r *protocolRepoStub) DeferProtocolAttachment(context.Context, uuid.UUID, time.Time) error {
	r.deferred++
	return nil
}

func newProtocolRepo(m *meetingdom.Meeting) *protocolRepoStub {
	return &protocolRepoStub{meetingRepoStub: &meetingRepoStub{meeting: m}}
}

func readyMeeting() *meetingdom.Meeting {
	transcript := "Alice: we ship on Friday.\nBob: agreed."
	return &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: uuid.New(), Title: "Release sync",
		Description:              "Weekly sync",
		Status:                   meetingdom.MeetingEnded,
		ScheduledAt:              time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC),
		DurationMinutes:          30,
		TranscriptionStatus:      meetingdom.TranscriptionReady,
		TranscriptText:           &transcript,
		ProtocolGenerationStatus: meetingdom.ProtocolGenerationNone,
	}
}

func protocolTestService(repo meetingdom.Repository, providers *ProviderService) *Service {
	svc := New(repo, &liveKitStub{}, &artifactsStub{}, &taskRepoStub{}, &memberRepoStub{}, nil, &activityStub{}, nil,
		Config{Meetings: config.MeetingsConfig{Enabled: true, MaxDurationMinutes: 480}})
	if providers != nil {
		svc.WithProviders(providers)
	}
	return svc
}

// chatServer plays the OpenAI-compatible endpoint: reply is the assistant text
// and status decides whether the provider accepted the call.
func chatServer(reply string, status int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if status != http.StatusOK {
			http.Error(w, `{"error":{"message":"model overloaded"}}`, status)
			return
		}
		content, _ := json.Marshal(reply)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":` + string(content) + `}}]}`))
	}))
}

func llmProviders(t *testing.T, baseURL string) *ProviderService {
	t.Helper()
	repo := &providerRepoStub{stored: &meetingdom.ProviderSettings{LLMBaseURL: baseURL, LLMModel: "gpt-test"}}
	return NewProviders(repo, testEncryptor(t), config.MeetingsConfig{})
}

func TestListProtocolTemplatesStartsWithTheBuiltInBase(t *testing.T) {
	projectID := uuid.New()
	stored := &meetingdom.ProtocolTemplate{ID: uuid.New(), ProjectID: projectID, Name: "Sales call"}
	svc := protocolTestService(&protocolRepoStub{meetingRepoStub: &meetingRepoStub{}, templates: []*meetingdom.ProtocolTemplate{stored}}, nil)

	templates, err := svc.ListProtocolTemplates(context.Background(), projectID)
	if err != nil {
		t.Fatalf("ListProtocolTemplates error = %v", err)
	}
	if len(templates) != 2 {
		t.Fatalf("templates = %d, want the base plus the stored one", len(templates))
	}
	if templates[0].ID != uuid.Nil || templates[0].Name != BaseProtocolTemplate.Name {
		t.Fatalf("first template = %+v, want the built-in base", templates[0])
	}
	if templates[1] != stored {
		t.Fatal("the project template is missing")
	}
}

func TestCreateProtocolTemplateValidatesItsInput(t *testing.T) {
	long := strings.Repeat("a", 121)
	hint := strings.Repeat("h", 301)
	sections := make([]meetingdom.ProtocolSection, 13)
	for i := range sections {
		sections[i] = meetingdom.ProtocolSection{Title: "Section"}
	}
	cases := map[string]meetingdom.ProtocolTemplateInput{
		"empty name":        {Name: " ", Instruction: "do it"},
		"name too long":     {Name: long, Instruction: "do it"},
		"empty instruction": {Name: "Weekly"},
		"too many sections": {Name: "Weekly", Instruction: "do it", Sections: sections},
		"empty section":     {Name: "Weekly", Instruction: "do it", Sections: []meetingdom.ProtocolSection{{Title: " "}}},
		"section too long":  {Name: "Weekly", Instruction: "do it", Sections: []meetingdom.ProtocolSection{{Title: strings.Repeat("t", 81)}}},
		"hint too long":     {Name: "Weekly", Instruction: "do it", Sections: []meetingdom.ProtocolSection{{Title: "Decisions", Hint: hint}}},
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			svc := protocolTestService(newProtocolRepo(nil), nil)
			input.ProjectID = uuid.New()
			if _, err := svc.CreateProtocolTemplate(context.Background(), input); !errors.Is(err, meetingdom.ErrInvalidMeeting) {
				t.Fatalf("error = %v, want ErrInvalidMeeting", err)
			}
		})
	}
}

func TestCreateProtocolTemplateTrimsAndKeepsTheSectionOrder(t *testing.T) {
	projectID, actorID := uuid.New(), uuid.New()
	repo := newProtocolRepo(nil)
	svc := protocolTestService(repo, nil)

	template, err := svc.CreateProtocolTemplate(context.Background(), meetingdom.ProtocolTemplateInput{
		ProjectID: projectID, ActorID: actorID,
		Name: "  Weekly  ", Description: "  team sync ",
		Instruction: "  Summarize strictly. ",
		Sections: []meetingdom.ProtocolSection{
			{Title: " Decisions ", Hint: " what was agreed "},
			{Title: "Risks"},
		},
	})
	if err != nil {
		t.Fatalf("CreateProtocolTemplate error = %v", err)
	}
	if template.Name != "Weekly" || template.Description != "team sync" || template.Instruction != "Summarize strictly." {
		t.Fatalf("template = %+v, want trimmed values", template)
	}
	if len(template.Sections) != 2 || template.Sections[0].Title != "Decisions" || template.Sections[0].Hint != "what was agreed" {
		t.Fatalf("sections = %+v, want them trimmed and in order", template.Sections)
	}
	if template.CreatedBy == nil || *template.CreatedBy != actorID {
		t.Fatal("created_by was not recorded")
	}
	if template.IsDefault {
		t.Fatal("a template is not the default unless it is asked for")
	}
}

func TestCreateProtocolTemplateRejectsADuplicateNameIgnoringCase(t *testing.T) {
	projectID := uuid.New()
	repo := newProtocolRepo(nil)
	repo.templates = []*meetingdom.ProtocolTemplate{{ID: uuid.New(), ProjectID: projectID, Name: "Weekly sync"}}
	svc := protocolTestService(repo, nil)

	_, err := svc.CreateProtocolTemplate(context.Background(), meetingdom.ProtocolTemplateInput{
		ProjectID: projectID, Name: "WEEKLY SYNC", Instruction: "do it",
	})
	if !errors.Is(err, meetingdom.ErrProtocolTemplateNameTaken) {
		t.Fatalf("error = %v, want ErrProtocolTemplateNameTaken", err)
	}
}

func TestCreateProtocolTemplateCanMakeItselfTheDefault(t *testing.T) {
	projectID := uuid.New()
	repo := newProtocolRepo(nil)
	repo.templates = []*meetingdom.ProtocolTemplate{{ID: uuid.New(), ProjectID: projectID, Name: "Old", IsDefault: true}}
	svc := protocolTestService(repo, nil)

	template, err := svc.CreateProtocolTemplate(context.Background(), meetingdom.ProtocolTemplateInput{
		ProjectID: projectID, Name: "New", Instruction: "do it", IsDefault: true,
	})
	if err != nil {
		t.Fatalf("CreateProtocolTemplate error = %v", err)
	}
	if !template.IsDefault {
		t.Fatal("the created template was not marked as the default")
	}
	for _, stored := range repo.templates {
		if stored.ID != template.ID && stored.IsDefault {
			t.Fatalf("template %q kept the default flag", stored.Name)
		}
	}
}

func TestUpdateProtocolTemplateAllowsItsOwnNameInAnotherCase(t *testing.T) {
	projectID := uuid.New()
	id := uuid.New()
	repo := newProtocolRepo(nil)
	repo.templates = []*meetingdom.ProtocolTemplate{{ID: id, ProjectID: projectID, Name: "Weekly sync", Instruction: "old"}}
	svc := protocolTestService(repo, nil)

	if _, err := svc.UpdateProtocolTemplate(context.Background(), meetingdom.ProtocolTemplateInput{
		ProjectID: projectID, ID: id, Name: "weekly SYNC", Instruction: "new",
	}); err != nil {
		t.Fatalf("UpdateProtocolTemplate error = %v, want its own name to be allowed", err)
	}
	if repo.templates[0].Instruction != "new" {
		t.Fatalf("instruction = %q, want the update applied", repo.templates[0].Instruction)
	}
}

func TestUpdateProtocolTemplateWithoutAnIDIsRejected(t *testing.T) {
	svc := protocolTestService(newProtocolRepo(nil), nil)
	if _, err := svc.UpdateProtocolTemplate(context.Background(), meetingdom.ProtocolTemplateInput{ProjectID: uuid.New(), Name: "X", Instruction: "y"}); !errors.Is(err, meetingdom.ErrInvalidMeeting) {
		t.Fatalf("error = %v, want ErrInvalidMeeting", err)
	}
}

func TestRequestProtocolRequiresAFinishedTranscription(t *testing.T) {
	meeting := readyMeeting()
	meeting.TranscriptionStatus = meetingdom.TranscriptionProcessing
	repo := newProtocolRepo(meeting)
	svc := protocolTestService(repo, nil)

	if _, err := svc.RequestProtocol(context.Background(), meeting.ProjectID, meeting.ID, uuid.New(), nil); !errors.Is(err, meetingdom.ErrProtocolNotReady) {
		t.Fatalf("error = %v, want ErrProtocolNotReady", err)
	}
	if repo.queued {
		t.Fatal("a meeting without a transcript queued a generation")
	}
}

func TestRequestProtocolRejectsAMeetingThatIsAlreadyGenerating(t *testing.T) {
	for _, status := range []meetingdom.ProtocolGenerationStatus{meetingdom.ProtocolGenerationQueued, meetingdom.ProtocolGenerationRunning} {
		meeting := readyMeeting()
		meeting.ProtocolGenerationStatus = status
		repo := newProtocolRepo(meeting)
		svc := protocolTestService(repo, nil)
		if _, err := svc.RequestProtocol(context.Background(), meeting.ProjectID, meeting.ID, uuid.New(), nil); !errors.Is(err, meetingdom.ErrProtocolBusy) {
			t.Fatalf("status %s: error = %v, want ErrProtocolBusy", status, err)
		}
		if repo.queued {
			t.Fatalf("status %s: the generation was queued twice", status)
		}
	}
}

func TestRequestProtocolResolvesTheTemplateInOrder(t *testing.T) {
	t.Run("explicit template wins", func(t *testing.T) {
		meeting := readyMeeting()
		chosen := &meetingdom.ProtocolTemplate{ID: uuid.New(), ProjectID: meeting.ProjectID, Name: "Chosen"}
		def := &meetingdom.ProtocolTemplate{ID: uuid.New(), ProjectID: meeting.ProjectID, Name: "Default", IsDefault: true}
		repo := newProtocolRepo(meeting)
		repo.templates = []*meetingdom.ProtocolTemplate{chosen, def}
		svc := protocolTestService(repo, nil)
		actor := uuid.New()

		if _, err := svc.RequestProtocol(context.Background(), meeting.ProjectID, meeting.ID, actor, &chosen.ID); err != nil {
			t.Fatalf("RequestProtocol error = %v", err)
		}
		if repo.queuedTemplate == nil || *repo.queuedTemplate != chosen.ID {
			t.Fatalf("queued template = %v, want the requested one", repo.queuedTemplate)
		}
		if repo.queuedActor != actor {
			t.Fatal("the requester was not recorded")
		}
	})

	t.Run("project default is used when none is requested", func(t *testing.T) {
		meeting := readyMeeting()
		def := &meetingdom.ProtocolTemplate{ID: uuid.New(), ProjectID: meeting.ProjectID, Name: "Default", IsDefault: true}
		repo := newProtocolRepo(meeting)
		repo.templates = []*meetingdom.ProtocolTemplate{def}
		svc := protocolTestService(repo, nil)

		updated, err := svc.RequestProtocol(context.Background(), meeting.ProjectID, meeting.ID, uuid.New(), nil)
		if err != nil {
			t.Fatalf("RequestProtocol error = %v", err)
		}
		if repo.queuedTemplate == nil || *repo.queuedTemplate != def.ID {
			t.Fatalf("queued template = %v, want the project default", repo.queuedTemplate)
		}
		if updated.ProtocolGenerationStatus != meetingdom.ProtocolGenerationQueued {
			t.Fatalf("status = %s, want queued", updated.ProtocolGenerationStatus)
		}
	})

	t.Run("the base template is queued as no template at all", func(t *testing.T) {
		meeting := readyMeeting()
		repo := newProtocolRepo(meeting)
		svc := protocolTestService(repo, nil)

		if _, err := svc.RequestProtocol(context.Background(), meeting.ProjectID, meeting.ID, uuid.New(), nil); err != nil {
			t.Fatalf("RequestProtocol error = %v", err)
		}
		if repo.queuedTemplate != nil {
			t.Fatalf("queued template = %v, want nil for the built-in base", repo.queuedTemplate)
		}
	})

	t.Run("an unknown template is rejected", func(t *testing.T) {
		meeting := readyMeeting()
		repo := newProtocolRepo(meeting)
		svc := protocolTestService(repo, nil)
		missing := uuid.New()

		if _, err := svc.RequestProtocol(context.Background(), meeting.ProjectID, meeting.ID, uuid.New(), &missing); !errors.Is(err, meetingdom.ErrProtocolTemplateNotFound) {
			t.Fatalf("error = %v, want ErrProtocolTemplateNotFound", err)
		}
		if repo.queued {
			t.Fatal("an unknown template queued a generation")
		}
	})
}

func TestGenerateProtocolStoresTheModelReply(t *testing.T) {
	reply := "```markdown\n# Release sync\n\n## Decisions\nShip on Friday.\n```"
	server := chatServer(reply, http.StatusOK)
	defer server.Close()

	meeting := readyMeeting()
	repo := newProtocolRepo(meeting)
	svc := protocolTestService(repo, llmProviders(t, server.URL))

	if err := svc.GenerateProtocol(context.Background(), meeting); err != nil {
		t.Fatalf("GenerateProtocol error = %v", err)
	}
	if !strings.HasPrefix(repo.storedMarkdown, "# Release sync") || strings.Contains(repo.storedMarkdown, "```") {
		t.Fatalf("stored markdown = %q, want the reply without its fence", repo.storedMarkdown)
	}
	if repo.storedNotice != "" {
		t.Fatalf("notice = %q, want none for a successful generation", repo.storedNotice)
	}
	if meeting.ProtocolGenerationStatus != meetingdom.ProtocolGenerationReady {
		t.Fatalf("status = %s, want ready", meeting.ProtocolGenerationStatus)
	}
	if len(repo.protocolFiles) != 1 {
		t.Fatalf("protocol files = %d, want one written", len(repo.protocolFiles))
	}
	if repo.attachment != meetingdom.AttachmentNotNeeded {
		t.Fatalf("attachment status = %s, want not_needed without a source task", repo.attachment)
	}
}

func TestGenerateProtocolFallsBackToTheBaseWithANotice(t *testing.T) {
	server := chatServer("", http.StatusInternalServerError)
	defer server.Close()

	meeting := readyMeeting()
	repo := newProtocolRepo(meeting)
	svc := protocolTestService(repo, llmProviders(t, server.URL))

	if err := svc.GenerateProtocol(context.Background(), meeting); err != nil {
		t.Fatalf("GenerateProtocol error = %v, want the fallback instead of a failure", err)
	}
	if !strings.Contains(repo.storedMarkdown, "we ship on Friday") {
		t.Fatalf("stored markdown = %q, want the transcript-based base protocol", repo.storedMarkdown)
	}
	if !strings.Contains(repo.storedNotice, "model overloaded") {
		t.Fatalf("notice = %q, want the provider reason", repo.storedNotice)
	}
	if meeting.ProtocolGenerationStatus != meetingdom.ProtocolGenerationReady {
		t.Fatalf("status = %s, want ready even for the fallback", meeting.ProtocolGenerationStatus)
	}
}

func TestGenerateProtocolWithoutAProviderUsesTheBase(t *testing.T) {
	meeting := readyMeeting()
	repo := newProtocolRepo(meeting)
	svc := protocolTestService(repo, nil)

	if err := svc.GenerateProtocol(context.Background(), meeting); err != nil {
		t.Fatalf("GenerateProtocol error = %v", err)
	}
	if !strings.Contains(repo.storedNotice, "not configured") {
		t.Fatalf("notice = %q, want it to name the missing provider", repo.storedNotice)
	}
	if repo.storedMarkdown == "" {
		t.Fatal("no protocol was stored")
	}
}

func TestGenerateProtocolUsesTheSelectedTemplate(t *testing.T) {
	var system string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil && len(body.Messages) > 0 {
			system = body.Messages[0].Content
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"# x\n\n## Agenda\n- one"}}]}`))
	}))
	defer server.Close()

	meeting := readyMeeting()
	template := &meetingdom.ProtocolTemplate{
		ID: uuid.New(), ProjectID: meeting.ProjectID, Name: "Sales call", Instruction: "Focus on the deal.",
		Sections: []meetingdom.ProtocolSection{{Title: "Agenda", Hint: "topics"}},
	}
	meeting.ProtocolTemplateID = &template.ID
	repo := newProtocolRepo(meeting)
	repo.templates = []*meetingdom.ProtocolTemplate{template}
	svc := protocolTestService(repo, llmProviders(t, server.URL))

	if err := svc.GenerateProtocol(context.Background(), meeting); err != nil {
		t.Fatalf("GenerateProtocol error = %v", err)
	}
	if !strings.Contains(system, "Sales call") || !strings.Contains(system, "Focus on the deal.") {
		t.Fatalf("request body = %q, want the selected template in the prompt", system)
	}
	if repo.storedTemplate == nil || *repo.storedTemplate != template.ID {
		t.Fatalf("stored template = %v, want the selected one", repo.storedTemplate)
	}
}

func TestGenerateProtocolFallsBackWhenTheTemplateDisappeared(t *testing.T) {
	gone := uuid.New()
	meeting := readyMeeting()
	meeting.ProtocolTemplateID = &gone
	repo := newProtocolRepo(meeting)
	svc := protocolTestService(repo, nil)

	if err := svc.GenerateProtocol(context.Background(), meeting); err != nil {
		t.Fatalf("GenerateProtocol error = %v", err)
	}
	if !strings.Contains(repo.storedNotice, "no longer available") {
		t.Fatalf("notice = %q, want it to explain the missing template", repo.storedNotice)
	}
}

func TestBuildProtocolPromptStatesTheSectionContract(t *testing.T) {
	meeting := readyMeeting()
	template := meetingdom.ProtocolTemplate{
		Name: "Sales call", Description: "A discovery call", Instruction: "Focus on objections.",
		Sections: []meetingdom.ProtocolSection{
			{Title: "Context", Hint: "who the customer is"},
			{Title: "Next steps", Hint: "owners and dates"},
		},
	}
	system, user := buildProtocolPrompt(meeting, "Alice: we ship on Friday.", template, "ru")

	for _, want := range []string{"Sales call", "A discovery call", "Focus on objections.", "Context", "who the customer is", "Next steps", "owners and dates", "`## `", "ru", "no code fences"} {
		if !strings.Contains(system, want) {
			t.Fatalf("system prompt is missing %q:\n%s", want, system)
		}
	}
	if strings.Index(system, "Context") > strings.Index(system, "Next steps") {
		t.Fatal("the sections are not in template order")
	}
	for _, want := range []string{"Release sync", "2026-02-03T10:00:00Z", "Weekly sync", "Alice: we ship on Friday."} {
		if !strings.Contains(user, want) {
			t.Fatalf("user prompt is missing %q:\n%s", want, user)
		}
	}
}

func TestBuildProtocolPromptWithoutSectionsUsesTheBaseContract(t *testing.T) {
	meeting := readyMeeting()
	system, _ := buildProtocolPrompt(meeting, "text", meetingdom.ProtocolTemplate{Name: "Empty", Instruction: "do it"}, "")
	if !strings.Contains(system, BaseProtocolTemplate.Sections[0].Title) {
		t.Fatal("an empty template did not fall back to the base section contract")
	}
	if !strings.Contains(system, "Write in the language of the transcript.") {
		t.Fatal("the prompt did not ask for the transcript language")
	}
}

func TestTruncateTranscriptKeepsTheHeadAndSaysSo(t *testing.T) {
	short := "  hello  "
	if got := truncateTranscript(short); got != "hello" {
		t.Fatalf("short transcript = %q, want it trimmed", got)
	}
	long := strings.Repeat("a", maxProtocolTranscriptRune+10)
	got := truncateTranscript(long)
	head, marker, found := strings.Cut(got, "\n\n[transcript truncated")
	if !found {
		t.Fatalf("tail = %q, want the truncation marker", got[len(got)-90:])
	}
	if len(head) != maxProtocolTranscriptRune {
		t.Fatalf("kept %d characters, want %d", len(head), maxProtocolTranscriptRune)
	}
	if !strings.HasPrefix(marker, ": the first 60000 of 60010 characters are shown]") {
		t.Fatalf("marker = %q, want it to name how much was kept", marker)
	}
}

func TestStripMarkdownFence(t *testing.T) {
	if got := stripMarkdownFence("```markdown\n# Title\n```"); got != "# Title" {
		t.Fatalf("fenced reply = %q", got)
	}
	if got := stripMarkdownFence("  # Title  "); got != "# Title" {
		t.Fatalf("plain reply = %q", got)
	}
	if got := stripMarkdownFence("```\nunterminated"); got != "```\nunterminated" {
		t.Fatalf("unterminated fence = %q, want it left alone", got)
	}
}

func TestProtocolViewReportsTheStoredTemplateName(t *testing.T) {
	meeting := readyMeeting()
	markdown := "# Release sync\n\n## Decisions\nShip it."
	meeting.ProtocolMarkdown = &markdown
	meeting.ProtocolGenerationStatus = meetingdom.ProtocolGenerationReady
	meeting.ProtocolGenerationNotice = "showing the base protocol"
	template := &meetingdom.ProtocolTemplate{ID: uuid.New(), ProjectID: meeting.ProjectID, Name: "Weekly"}
	meeting.ProtocolTemplateID = &template.ID
	repo := newProtocolRepo(meeting)
	repo.templates = []*meetingdom.ProtocolTemplate{template}
	svc := protocolTestService(repo, nil)

	view, err := svc.ProtocolView(context.Background(), meeting.ProjectID, meeting.ID)
	if err != nil {
		t.Fatalf("ProtocolView error = %v", err)
	}
	if view.Markdown != markdown || view.TemplateName != "Weekly" || view.Notice != "showing the base protocol" {
		t.Fatalf("view = %+v", view)
	}
}

func TestProtocolViewIsEmptyBeforeAnyGeneration(t *testing.T) {
	meeting := readyMeeting()
	repo := newProtocolRepo(meeting)
	svc := protocolTestService(repo, nil)

	view, err := svc.ProtocolView(context.Background(), meeting.ProjectID, meeting.ID)
	if err != nil {
		t.Fatalf("ProtocolView error = %v", err)
	}
	if view.Markdown != "" || view.GenerationStatus != meetingdom.ProtocolGenerationNone {
		t.Fatalf("view = %+v, want an empty payload rather than an error", view)
	}
}

func TestCapabilitiesReportsProviderReadiness(t *testing.T) {
	svc := protocolTestService(newProtocolRepo(nil), nil)
	caps, err := svc.Capabilities(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("Capabilities error = %v", err)
	}
	if caps.STTReady || caps.LLMReady {
		t.Fatalf("capabilities = %+v, want both providers reported as not ready without a resolver", caps)
	}

	enc := testEncryptor(t)
	repo := &providerRepoStub{stored: &meetingdom.ProviderSettings{
		STTBaseURL: "https://stt.example/v1", STTModel: "whisper-1",
		LLMBaseURL: "https://llm.example/v1", LLMModel: "gpt-test",
	}}
	svc = protocolTestService(newProtocolRepo(nil), NewProviders(repo, enc, config.MeetingsConfig{}))
	caps, err = svc.Capabilities(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("Capabilities error = %v", err)
	}
	if !caps.STTReady || !caps.LLMReady {
		t.Fatalf("capabilities = %+v, want both providers ready", caps)
	}
}
