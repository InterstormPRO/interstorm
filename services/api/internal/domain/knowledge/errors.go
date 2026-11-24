package knowledge

import (
	"errors"
)

// Domain errors. The transport layer maps ErrNotFound to 404 and everything
// else here to 400; the repository returns the not-found and conflict ones,
// the service adds the validation ones.
var (
	// ErrNotFound is a knowledge base, document or binding target that does
	// not exist (or, for documents, was already deleted).
	ErrNotFound = errors.New("knowledge: not found")
	// ErrNameTaken is a second base with the same name (case-insensitive) in
	// the workspace.
	ErrNameTaken = errors.New("knowledge: a knowledge base with this name already exists")
	// ErrNameRequired is an empty or overly long name.
	ErrNameRequired = errors.New("knowledge: name is required and must be at most 200 characters")
	// ErrDescriptionTooLong is a description over the column's practical
	// limit; the UI never produces it, an API client can.
	ErrDescriptionTooLong = errors.New("knowledge: description must be at most 2000 characters")
	// ErrInvalidChunking is a chunk size or overlap outside the supported
	// range, or an overlap that is not smaller than the size.
	ErrInvalidChunking = errors.New("knowledge: chunk size must be between 100 and 4000 tokens and overlap smaller than the size")
	// ErrUnknownKnowledgeBase is a binding target that does not exist.
	ErrUnknownKnowledgeBase = errors.New("knowledge: one of the selected knowledge bases does not exist")
	// ErrDuplicateDocument is an upload whose sha256 already has a document
	// in the same base. The uploader treats it as a no-op and returns the
	// existing row, which is exactly what the dedupe contract asks for.
	ErrDuplicateDocument = errors.New("knowledge: this file is already in the knowledge base")
	// ErrDisabled is returned when the API runs without kb-db configured
	// (KB_APP_DSN/KB_READER_DSN unset). Handlers translate it to 503 so the
	// UI can hide the feature instead of showing a broken page.
	ErrDisabled = errors.New("knowledge: the knowledge base is not configured on this deployment")
	// ErrQueryRequired is a rag_search with an empty or blank query.
	ErrQueryRequired = errors.New("knowledge: a search query is required")
	// ErrNotBound is a search naming a base the calling agent is not bound
	// to. It is a permission answer (403), not a validation one: an agent
	// reaches exactly the bases bound to it, whatever the caller's own
	// rights are.
	ErrNotBound = errors.New("knowledge: the agent is not bound to this knowledge base")
	// ErrSourceInvalid is a link that is not an absolute http(s) URL, or a
	// page that answered with something that is not text.
	ErrSourceInvalid = errors.New("knowledge: a source link must be an absolute http or https URL of a text page")
	// ErrSourceUnreachable is a page that could not be fetched: DNS, TLS, a
	// timeout, an error status, or an address the fetcher refuses to reach.
	ErrSourceUnreachable = errors.New("knowledge: the page could not be fetched")
	// ErrSourceTooLarge is a page above the fetcher's body limit.
	ErrSourceTooLarge = errors.New("knowledge: the page is too large to ingest")
	// ErrSyncNeedsProject is a base switched to mirror project documents
	// without naming the project.
	ErrSyncNeedsProject = errors.New("knowledge: mirroring project documents needs a project")
	// ErrUnknownProject is a mirror pointed at a project that does not exist.
	ErrUnknownProject = errors.New("knowledge: the selected project does not exist")
)

// IsValidationError reports whether err is a caller mistake (as opposed to an
// infrastructure failure), so the presenter can answer 400 instead of 500.
func IsValidationError(err error) bool {
	for _, sentinel := range []error{
		ErrNameTaken, ErrNameRequired, ErrDescriptionTooLong, ErrInvalidChunking, ErrUnknownKnowledgeBase,
		ErrQueryRequired, ErrSourceInvalid, ErrSyncNeedsProject, ErrUnknownProject,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}

// IsStatus reports whether a document status is one the schema accepts. Used
// by ingestion to guard against typos before they reach a CHECK constraint.
func IsStatus(s DocumentStatus) bool {
	switch s {
	case DocumentPending, DocumentProcessing, DocumentReady, DocumentFailed:
		return true
	}
	return false
}
