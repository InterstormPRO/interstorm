package websearchdom

import "errors"

// The distinctions below are the feature's contract with a model. A tool that
// answers "no results" for a provider nobody configured teaches the agent to
// search again with the same words, and the deployment pays for it; a tool that
// answers "search is not configured" tells the human what to fix.
var (
	// ErrInvalidInput is a rejected settings form — an unknown provider, a URL
	// that is not http(s), a limit outside its bounds. It is a 400, never a
	// silent default, because the administrator is about to rely on the value.
	ErrInvalidInput = errors.New("websearch: the settings form is invalid")
	// ErrNotConfigured is a chosen provider with no credential or base URL
	// behind it. The fix is in admin settings; nothing the agent retries helps.
	ErrNotConfigured = errors.New("websearch: the selected provider is not configured")
	// ErrBlocked is the engine refusing this deployment — a 429, a captcha, an
	// empty shell where results belong. Shared egress means one agent's burst
	// can bring this on everyone, which is why it is reported and not retried.
	ErrBlocked = errors.New("websearch: the search engine refused this request")
	// ErrEmpty is an engine that answered with nothing. It is carried as a
	// status rather than a failure: a successful search with zero hits is a
	// normal result the model should see.
	ErrEmpty = errors.New("websearch: the search returned no results")
	// ErrDisabled is the deployment switch off, or this agent's switch off.
	ErrDisabled = errors.New("websearch: web access is disabled")
	// ErrLimited is the agent's per-minute budget exhausted. A 429 the client
	// can retry later, not a refusal.
	ErrLimited = errors.New("websearch: rate limit exceeded")
	// ErrQuotaExceeded is the agent's daily knowledge-base save budget.
	ErrQuotaExceeded = errors.New("websearch: the daily limit for saved pages is used up")

	// The three below are a malformed tool call rather than an outcome. They
	// follow the rag handler's convention: an empty query or a missing
	// knowledge-base id is a 400 the caller must fix, not a status to read.
	ErrQueryRequired = errors.New("websearch: a search needs a query")
	ErrURLRequired   = errors.New("websearch: a page address is required")
	ErrKBRequired    = errors.New("websearch: a knowledge base id is required")
	// ErrNotBound is a save into a knowledge base the agent is not bound to. It
	// is a 403 and not a status, because the agent has nothing to do with the
	// answer: the binding is a human's decision. Same rule as rag search.
	ErrNotBound = errors.New("websearch: the agent is not bound to this knowledge base")
)
