package docauto

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Where the extraction model comes from. An administrator picks exactly one,
// and the pipeline never hops between them on its own: a block that was told to
// use the meetings provider does not silently start spending on a different
// account because the first one was unreachable.
const (
	// ProviderSourceEnv keeps the installation on its DOCAUTO_LLM_* variables.
	// It is the stored default, so an untouched row changes nothing.
	ProviderSourceEnv = "env"
	// ProviderSourceMeetings reuses the protocol provider configured under
	// Admin → Settings → Встречи, key included.
	ProviderSourceMeetings = "meetings"
	// ProviderSourceOwn is the block's own endpoint: base URL, model and key
	// live in this row and go nowhere else.
	ProviderSourceOwn = "own"
	// ProviderSourceNone is not a choice an administrator makes. The resolver
	// reports it when the chosen source has nothing usable in it, which is the
	// state the parse block degrades on instead of failing on.
	ProviderSourceNone = "none"
)

// ProviderSettings is the singleton admin-managed extraction provider.
// ExtractAPIKeyCiphertext holds ciphertext, never plaintext, and is never
// mapped into an API response: the sanitised copy carries APIKeySet instead.
type ProviderSettings struct {
	ExtractSource           string
	ExtractBaseURL          string
	ExtractModel            string
	ExtractAPIKeyCiphertext *string
	UpdatedAt               time.Time
	UpdatedBy               *uuid.UUID
	// APIKeySet survives the sanitising step that drops the ciphertext, so a
	// response can still say "a key is stored" without carrying it.
	APIKeySet bool
}

// HasAPIKey reports whether a provider key is stored.
func (s *ProviderSettings) HasAPIKey() bool {
	return s != nil && (s.APIKeySet || s.ExtractAPIKeyCiphertext != nil)
}

// ProviderSettingsInput is the writable provider form. APIKey follows the
// embedding, meetings and image convention: nil keeps the stored key, ""
// clears it, any other value replaces it.
type ProviderSettingsInput struct {
	ExtractSource  string
	ExtractBaseURL string
	ExtractModel   string
	APIKey         *string
}

// ProviderTestResult is the outcome of one real short completion. OK=false is a
// provider-side failure and is shown inline in the form rather than becoming a
// 4xx, so the administrator can read what the endpoint answered.
type ProviderTestResult struct {
	OK        bool
	Detail    string
	LatencyMS int64
}

// RecognitionTier is one of the ways a scan gets read: reported here so the
// settings page can say which are in place without the administrator having to
// trigger a run to find out. Note is the how-to-turn-it-on line shown next to
// an off tier; it stays empty for a tier that needs nothing.
type RecognitionTier struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
	Note       string `json:"note,omitempty"`
}

// ProviderRepository is implemented by the Postgres repository. It is separate
// from Repository on purpose: the document repository is the pipeline's seam,
// faked in a dozen tests, and a settings row has nothing to do with it.
type ProviderRepository interface {
	GetProviderSettings(ctx context.Context) (*ProviderSettings, error)
	SaveProviderSettings(ctx context.Context, s *ProviderSettings) error
}

// ProviderAdmin is what the HTTP layer depends on: the settings tab, its
// connection probe, and the read-only recognition diagnostics.
type ProviderAdmin interface {
	Settings(ctx context.Context) (*ProviderSettings, error)
	RecognitionStatus(ctx context.Context) []RecognitionTier
	UpdateSettings(ctx context.Context, in ProviderSettingsInput, actorID uuid.UUID) (*ProviderSettings, error)
	TestSettings(ctx context.Context, in ProviderSettingsInput) (*ProviderTestResult, error)
}
