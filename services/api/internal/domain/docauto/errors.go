package docauto

import "errors"

// Domain errors. Each one is mapped to an API error code in apierr and to an
// HTTP status in the presenter, so the web client can tell "the admin has not
// configured the OCR provider" apart from "this form has blocking issues".
var (
	// ErrFormNotFound is returned when a form or version does not exist in the
	// project (or is invisible to the caller).
	ErrFormNotFound = errors.New("docauto: form not found")
	// ErrDocumentNotFound is returned when a parsed document does not exist.
	ErrDocumentNotFound = errors.New("docauto: document not found")
	// ErrInvalidInput covers malformed field/rule definitions and bad formats.
	ErrInvalidInput = errors.New("docauto: invalid input")
	// ErrFormNameTaken is returned when two forms of one project would share
	// a name (case-insensitive).
	ErrFormNameTaken = errors.New("docauto: a form with this name already exists")
	// ErrTemplateMissing is returned when a docx/xlsx form has no template
	// file attached, so filling has nothing to write into.
	ErrTemplateMissing = errors.New("docauto: template file is missing")
	// ErrNotPublished is returned when a block references a form that has no
	// published version yet.
	ErrNotPublished = errors.New("docauto: form has no published version")
	// ErrNoSourceFile is returned when the parse block cannot find a scan on
	// the task to read.
	ErrNoSourceFile = errors.New("docauto: no source document on the task")
	// ErrBlockingIssues is returned by fill when the document still has
	// blocking issues and nobody has approved it.
	ErrBlockingIssues = errors.New("docauto: document has blocking issues")
	// ErrOverrideReasonRequired is returned when someone approves a document
	// that still has blocking issues without saying why.
	ErrOverrideReasonRequired = errors.New("docauto: approve a document with blocking issues only with a reason")
	// ErrProviderNotConfigured is returned when OCR or the extraction model
	// has no endpoint/key configured.
	ErrProviderNotConfigured = errors.New("docauto: provider is not configured")
	// ErrProviderFailed wraps a provider-side failure (bad key, quota,
	// unreadable file) that is not the caller's fault.
	ErrProviderFailed = errors.New("docauto: provider failed")
	// ErrNotFilled is returned by verification when the document has not been
	// filled yet, so there is nothing to check against the template.
	ErrNotFilled = errors.New("docauto: document is not filled yet")
	// ErrMarkupStale means the editor's block id or token no longer exists in
	// the template — it was re-uploaded or reset in another tab, so the page
	// has to reload its map before marking anything else.
	ErrMarkupStale = errors.New("docauto: the template changed, refresh the editor")
	// ErrTemplateNotMarked blocks publishing a form whose template does not
	// carry a place for every field: the value would be parsed and never reach
	// the file, which is worse than refusing to publish.
	ErrTemplateNotMarked = errors.New("docauto: the template has no place for some fields")
)
