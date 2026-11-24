package embeddingdom

import "errors"

// Sentinel domain errors. Every validation failure maps to a 400 with a
// specific message the settings page can show next to the offending field;
// transport-level failures of the provider itself are reported by the test
// endpoint as {ok: false, error} instead of a 4xx (see TestResult handling in
// the handler).
var (
	// ErrUnknownProvider indicates provider is not native/ollama/openai_compatible.
	ErrUnknownProvider = errors.New("embedding: unknown provider")
	// ErrUnknownModel indicates the requested model is not in the catalog for
	// the selected provider.
	ErrUnknownModel = errors.New("embedding: unknown model for provider")
	// ErrBaseURLRequired indicates the provider is HTTP-based but base_url is empty.
	ErrBaseURLRequired = errors.New("embedding: base url required for provider")
	// ErrInvalidBaseURL indicates base_url is not an absolute http(s) URL.
	ErrInvalidBaseURL = errors.New("embedding: invalid base url")
	// ErrAPIKeyRequired indicates the provider needs a key and none is stored
	// or supplied.
	ErrAPIKeyRequired = errors.New("embedding: api key required for provider")
	// ErrEncryptionUnavailable indicates an API key was supplied but
	// ENCRYPTION_KEY is not configured, so the key cannot be stored safely.
	ErrEncryptionUnavailable = errors.New("embedding: encryption key not configured")
	// ErrDimensionMismatch indicates the provider returned vectors whose width
	// differs from the catalog entry for the model.
	ErrDimensionMismatch = errors.New("embedding: vector dimension mismatch from provider")
	// ErrEmptyInput indicates Embed was called with no texts.
	ErrEmptyInput = errors.New("embedding: no texts to embed")
)

// IsValidationError reports whether err is one of the input-validation
// sentinels above — i.e. the admin's request is wrong and deserves a 400 — as
// opposed to a failure of the provider itself, which the settings page shows as
// a {ok: false} diagnostic.
func IsValidationError(err error) bool {
	for _, sentinel := range []error{
		ErrUnknownProvider,
		ErrUnknownModel,
		ErrBaseURLRequired,
		ErrInvalidBaseURL,
		ErrAPIKeyRequired,
		ErrEncryptionUnavailable,
		ErrEmptyInput,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}
