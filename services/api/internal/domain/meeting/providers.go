package meetingdom

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ProtocolSection is one ordered block the generated protocol must contain.
// Hint is the short instruction the model sees for that block ("what belongs
// here"), so the template author does not have to write one big prompt.
type ProtocolSection struct {
	Title string `json:"title"`
	Hint  string `json:"hint"`
}

// ProtocolTemplate is a project-owned instruction for protocol generation.
// The built-in base protocol is not stored: a meeting with a nil
// ProtocolTemplateID was produced by BuildProtocolMarkdown.
type ProtocolTemplate struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	Name        string
	Description string
	Instruction string
	Sections    []ProtocolSection
	IsDefault   bool
	CreatedBy   *uuid.UUID
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ProtocolTemplateInput is the writable shape of a template. ID is empty when
// creating. ActorID is recorded as created_by on create only.
type ProtocolTemplateInput struct {
	ProjectID   uuid.UUID
	ID          uuid.UUID
	ActorID     uuid.UUID
	Name        string
	Description string
	Instruction string
	Sections    []ProtocolSection
	IsDefault   bool
}

// ProviderSettings is the singleton admin-managed provider row (migration
// 000109). Key fields hold ciphertext, never plaintext, and are never mapped
// into an API response.
type ProviderSettings struct {
	STTBaseURL          string
	STTAPIKeyCiphertext *string
	STTModel            string
	STTLanguage         string
	LLMBaseURL          string
	LLMAPIKeyCiphertext *string
	LLMModel            string
	UpdatedAt           time.Time
	UpdatedBy           *uuid.UUID
	// STTKeySet/LLMKeySet survive the sanitising step that nils the
	// ciphertexts, so a response can still say "a key is stored" without
	// carrying it.
	STTKeySet bool
	LLMKeySet bool
}

// HasSTTKey reports whether a transcription key is stored.
func (p *ProviderSettings) HasSTTKey() bool {
	return p != nil && (p.STTKeySet || p.STTAPIKeyCiphertext != nil)
}

// HasLLMKey reports whether a protocol provider key is stored.
func (p *ProviderSettings) HasLLMKey() bool {
	return p != nil && (p.LLMKeySet || p.LLMAPIKeyCiphertext != nil)
}

// STTProviderInput is the writable transcription block. APIKey follows the
// embedding convention: nil keeps the stored key, "" clears it, any other
// value replaces it.
type STTProviderInput struct {
	BaseURL  string
	Model    string
	Language string
	APIKey   *string
}

// LLMProviderInput is the writable protocol-provider block.
type LLMProviderInput struct {
	BaseURL string
	Model   string
	APIKey  *string
}

// ProviderTestResult is the outcome of a real probe request. OK=false is a
// provider-side failure (bad key, wrong model, unreachable host) and is
// reported to the settings page instead of being turned into a 4xx.
type ProviderTestResult struct {
	OK        bool
	Detail    string
	LatencyMS int64
}

// ProviderSettingsRepository is implemented by the meetings repository; it is
// kept separate from Repository so the provider seam can be faked on its own.
type ProviderSettingsRepository interface {
	GetMeetingProviderSettings(ctx context.Context) (*ProviderSettings, error)
	SaveMeetingSTTSettings(ctx context.Context, s *ProviderSettings) error
	SaveMeetingLLMSettings(ctx context.Context, s *ProviderSettings) error
}
