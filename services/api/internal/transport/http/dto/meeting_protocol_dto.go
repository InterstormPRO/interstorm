package dto

import (
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

// MeetingProtocolResponse is the protocol panel payload: the stored markdown
// plus how it was produced, so the page can explain a base-protocol fallback
// and offer "regenerate" with the same template preselected.
type MeetingProtocolResponse struct {
	Markdown         string                              `json:"markdown"`
	TemplateID       *uuid.UUID                          `json:"template_id,omitempty"`
	TemplateName     string                              `json:"template_name"`
	GenerationStatus meetingdom.ProtocolGenerationStatus `json:"generation_status"`
	Notice           string                              `json:"notice"`
	UpdatedAt        time.Time                           `json:"updated_at"`
}

func MeetingProtocolFromView(v *meetingdom.ProtocolView) MeetingProtocolResponse {
	return MeetingProtocolResponse{
		Markdown: v.Markdown, TemplateID: v.TemplateID, TemplateName: v.TemplateName,
		GenerationStatus: v.GenerationStatus, Notice: v.Notice, UpdatedAt: v.UpdatedAt,
	}
}

type GenerateMeetingProtocolRequest struct {
	TemplateID *uuid.UUID `json:"template_id"`
}

type ProtocolTemplateSectionResponse struct {
	Title string `json:"title"`
	Hint  string `json:"hint"`
}

type MeetingProtocolTemplateResponse struct {
	ID          uuid.UUID                         `json:"id"`
	Name        string                            `json:"name"`
	Description string                            `json:"description"`
	Instruction string                            `json:"instruction"`
	Sections    []ProtocolTemplateSectionResponse `json:"sections"`
	IsDefault   bool                              `json:"is_default"`
	// BuiltIn marks the code-defined base template, which is read-only and has
	// a zero ID.
	BuiltIn   bool      `json:"built_in"`
	CreatedAt time.Time `json:"created_at,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

func MeetingProtocolTemplateFromEntity(t *meetingdom.ProtocolTemplate) MeetingProtocolTemplateResponse {
	sections := make([]ProtocolTemplateSectionResponse, 0, len(t.Sections))
	for _, section := range t.Sections {
		sections = append(sections, ProtocolTemplateSectionResponse{Title: section.Title, Hint: section.Hint})
	}
	return MeetingProtocolTemplateResponse{
		ID: t.ID, Name: t.Name, Description: t.Description, Instruction: t.Instruction, Sections: sections,
		IsDefault: t.IsDefault, BuiltIn: t.ID == uuid.Nil, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

type MeetingProtocolTemplateListResponse struct {
	Items []MeetingProtocolTemplateResponse `json:"items"`
}

type MeetingProtocolTemplateRequest struct {
	Name        string                            `json:"name"`
	Description string                            `json:"description"`
	Instruction string                            `json:"instruction"`
	Sections    []ProtocolTemplateSectionResponse `json:"sections"`
	IsDefault   bool                              `json:"is_default"`
}

func (r MeetingProtocolTemplateRequest) ToInput(projectID, id, actorID uuid.UUID) meetingdom.ProtocolTemplateInput {
	sections := make([]meetingdom.ProtocolSection, 0, len(r.Sections))
	for _, section := range r.Sections {
		sections = append(sections, meetingdom.ProtocolSection{Title: section.Title, Hint: section.Hint})
	}
	return meetingdom.ProtocolTemplateInput{
		ProjectID: projectID, ID: id, ActorID: actorID, Name: r.Name, Description: r.Description,
		Instruction: r.Instruction, Sections: sections, IsDefault: r.IsDefault,
	}
}
