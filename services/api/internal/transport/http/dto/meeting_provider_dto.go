package dto

import (
	"time"

	"github.com/google/uuid"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
)

// MeetingSTTSettingsResponse is the transcription block of the admin page. The
// stored key is never returned: APIKeySet tells the form to keep it.
type MeetingSTTSettingsResponse struct {
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	Language  string `json:"language"`
	APIKeySet bool   `json:"api_key_set"`
}

// MeetingLLMSettingsResponse is the protocol-provider block.
type MeetingLLMSettingsResponse struct {
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	APIKeySet bool   `json:"api_key_set"`
}

// MeetingProviderSettingsResponse carries both blocks: they are saved
// separately but shown together.
type MeetingProviderSettingsResponse struct {
	STT       MeetingSTTSettingsResponse `json:"stt"`
	LLM       MeetingLLMSettingsResponse `json:"llm"`
	UpdatedAt time.Time                  `json:"updated_at"`
	UpdatedBy *uuid.UUID                 `json:"updated_by,omitempty"`
}

func MeetingProviderSettingsFromEntity(s *meetingdom.ProviderSettings) MeetingProviderSettingsResponse {
	return MeetingProviderSettingsResponse{
		STT: MeetingSTTSettingsResponse{
			BaseURL: s.STTBaseURL, Model: s.STTModel, Language: s.STTLanguage, APIKeySet: s.HasSTTKey(),
		},
		LLM: MeetingLLMSettingsResponse{
			BaseURL: s.LLMBaseURL, Model: s.LLMModel, APIKeySet: s.HasLLMKey(),
		},
		UpdatedAt: s.UpdatedAt, UpdatedBy: s.UpdatedBy,
	}
}

// UpdateMeetingSTTSettingsRequest saves only the transcription block. An
// omitted api_key keeps the stored one, "" clears it.
type UpdateMeetingSTTSettingsRequest struct {
	BaseURL  string  `json:"base_url"`
	Model    string  `json:"model"`
	Language string  `json:"language"`
	APIKey   *string `json:"api_key"`
}

func (r UpdateMeetingSTTSettingsRequest) ToInput() meetingdom.STTProviderInput {
	return meetingdom.STTProviderInput{BaseURL: r.BaseURL, Model: r.Model, Language: r.Language, APIKey: r.APIKey}
}

type UpdateMeetingLLMSettingsRequest struct {
	BaseURL string  `json:"base_url"`
	Model   string  `json:"model"`
	APIKey  *string `json:"api_key"`
}

func (r UpdateMeetingLLMSettingsRequest) ToInput() meetingdom.LLMProviderInput {
	return meetingdom.LLMProviderInput{BaseURL: r.BaseURL, Model: r.Model, APIKey: r.APIKey}
}

type MeetingProviderTestResponse struct {
	OK        bool   `json:"ok"`
	Detail    string `json:"detail"`
	LatencyMS int64  `json:"latency_ms"`
}

func MeetingProviderTestFromEntity(r *meetingdom.ProviderTestResult) MeetingProviderTestResponse {
	return MeetingProviderTestResponse{OK: r.OK, Detail: r.Detail, LatencyMS: r.LatencyMS}
}
