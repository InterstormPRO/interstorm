package llmcatalog

import "errors"

// ErrInvalidOverrides indicates malformed, unknown, duplicate, or unsafe
// catalog overrides. Its message identifies the concrete validation failure.
var ErrInvalidOverrides = errors.New("llm catalog: invalid overrides")
