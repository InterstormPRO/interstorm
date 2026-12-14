// Package imagegendom holds the admin-managed image generation provider: the
// singleton settings row (migration 000111), the generation contract the
// platform client fulfils, and the sentinel errors the HTTP presenter maps to
// API codes.
package imagegendom

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrInvalidSettings is a rejected settings form: bad URL shape, empty
	// model, malformed size. Handled as a 400, never as a probe failure.
	ErrInvalidSettings = errors.New("imagegen: invalid provider settings")
	// ErrEncryptionUnavailable means a key was supplied while the instance
	// has no ENCRYPTION_KEY, so it could not be sealed at rest.
	ErrEncryptionUnavailable = errors.New("imagegen: provider encryption is unavailable")
	// ErrNotConfigured means neither the stored row nor the environment says
	// where to generate — the settings page has never been filled in.
	ErrNotConfigured = errors.New("imagegen: provider is not configured")
	// ErrPromptInvalid is an empty or oversized prompt.
	ErrPromptInvalid = errors.New("imagegen: prompt is invalid")
	// ErrGenerationFailed wraps any provider-side failure (unreachable host,
	// rejected key, no image in the answer).
	ErrGenerationFailed = errors.New("imagegen: generation failed")
)

// Settings is the singleton admin-managed provider row. APIKeyCiphertext holds
// ciphertext, never plaintext, and is never mapped into an API response: the
// sanitised copy carries APIKeySet instead.
type Settings struct {
	BaseURL          string
	APIKeyCiphertext *string
	Model            string
	DefaultSize      string
	UpdatedAt        time.Time
	UpdatedBy        *uuid.UUID
	// APIKeySet survives the sanitising step that nils the ciphertext, so a
	// response can still say "a key is stored" without carrying it.
	APIKeySet bool
}

// HasAPIKey reports whether a provider key is stored.
func (s *Settings) HasAPIKey() bool {
	return s != nil && (s.APIKeySet || s.APIKeyCiphertext != nil)
}

// SettingsInput is the writable provider form. APIKey follows the embedding
// and meetings convention: nil keeps the stored key, "" clears it, any other
// value replaces it.
type SettingsInput struct {
	BaseURL     string
	Model       string
	DefaultSize string
	APIKey      *string
}

// TestResult is the outcome of a real one-image probe. OK=false is a
// provider-side failure and is shown inline in the form instead of becoming a
// 4xx.
type TestResult struct {
	OK        bool
	Detail    string
	LatencyMS int64
}

// GenerateInput is one generation request from an agent.
type GenerateInput struct {
	Prompt string
	Size   string
}

// GeneratedImage is a decoded provider answer, ready to be stored as an
// attachment.
type GeneratedImage struct {
	Data        []byte
	ContentType string
	Extension   string
	Model       string
	Size        string
}

// Repository is implemented by the Postgres repository; kept separate from the
// service so the seam can be faked on its own.
type Repository interface {
	GetImageProviderSettings(ctx context.Context) (*Settings, error)
	SaveImageProviderSettings(ctx context.Context, s *Settings) error
}

// Service is what the HTTP layer depends on: the admin settings tab, its
// connection probe, and the agent-facing generation call.
type Service interface {
	Settings(ctx context.Context) (*Settings, error)
	UpdateSettings(ctx context.Context, in SettingsInput, actorID uuid.UUID) (*Settings, error)
	TestSettings(ctx context.Context, in SettingsInput) (*TestResult, error)
	Generate(ctx context.Context, in GenerateInput) (*GeneratedImage, error)
}
