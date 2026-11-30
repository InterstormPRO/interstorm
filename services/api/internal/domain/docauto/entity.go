// Package docauto models the "document automation" resources the two docauto
// blocks in the automation builder work with: a reusable form (output format +
// field mapping + rules + optional template), the immutable versions published
// from it, and the per-scan documents produced at run time.
package docauto

import (
	"time"

	"github.com/google/uuid"
)

// OutputFormat is what the fill block produces for a form.
type OutputFormat string

// Supported output formats.
const (
	FormatDOCX OutputFormat = "docx"
	FormatXLSX OutputFormat = "xlsx"
	FormatJSON OutputFormat = "json"
)

// ValidOutputFormats is the set the API and the fill block accept.
var ValidOutputFormats = map[OutputFormat]bool{
	FormatDOCX: true,
	FormatXLSX: true,
	FormatJSON: true,
}

// NeedsTemplate reports whether the format is filled from an uploaded file.
// JSON forms have no template — the mapping alone describes the result.
func (f OutputFormat) NeedsTemplate() bool {
	return f == FormatDOCX || f == FormatXLSX
}

// FieldType is a coarse type hint used by extraction and validation.
type FieldType string

// Field types.
const (
	FieldText   FieldType = "text"
	FieldNumber FieldType = "number"
	FieldDate   FieldType = "date"
	FieldBool   FieldType = "bool"
)

// Field is one value the parse block pulls out of a scan.
//
// Key is the stable identifier used in values, rules, templates (as
// {{Key}} unless Placeholder says otherwise) and the JSON output. Label and
// Hint steer the extraction model; Hint is the "native hint" a user writes
// once ("ИНН, 10 или 12 цифр, обычно рядом с адресом").
//
// Mask and Search make a field resolvable without a model. Search is a regex
// whose first capture group (or whole match) is the raw value; when it is
// empty, a search is derived from Mask. Mask is the format the value must
// take: '#' is a digit, '@' a Cyrillic letter, '&' a Latin letter, every other
// character is a literal. A masked value is normalised — separators inserted,
// case folded, lookalike letters folded to the mask's alphabet — so
// "А111АА777" becomes "А 111 АА 777" and reaches the template that way.
type Field struct {
	Key         string    `json:"key"`
	Label       string    `json:"label,omitempty"`
	Type        FieldType `json:"type,omitempty"`
	Hint        string    `json:"hint,omitempty"`
	Placeholder string    `json:"placeholder,omitempty"`
	Required    bool      `json:"required,omitempty"`
	Mask        string    `json:"mask,omitempty"`
	Search      string    `json:"search,omitempty"`
}

// Deterministic reports whether the field can be resolved from the recognised
// text without asking a model.
func (f Field) Deterministic() bool {
	return f.Mask != "" || f.Search != ""
}

// Token is the template placeholder that receives the field's value.
func (f Field) Token() string {
	if f.Placeholder != "" {
		return f.Placeholder
	}
	return "{{" + f.Key + "}}"
}

// ExtractionStrategy says how the parse block fills a form's fields.
//
// The default is auto: every field with a mask or a search pattern is resolved
// from the recognised text, and the extraction model is asked only about the
// fields that are still empty — so a form whose fields are all covered by
// patterns never calls a model at all. Rules asks no model ever; LLM skips the
// deterministic pass.
type ExtractionStrategy string

// Extraction strategies.
const (
	StrategyAuto  ExtractionStrategy = "auto"
	StrategyRules ExtractionStrategy = "rules"
	StrategyLLM   ExtractionStrategy = "llm"
)

// ValidExtractionStrategies is the set the API accepts.
var ValidExtractionStrategies = map[ExtractionStrategy]bool{
	StrategyAuto:  true,
	StrategyRules: true,
	StrategyLLM:   true,
}

// EffectiveStrategy defaults an unset strategy to auto.
func (s ExtractionStrategy) EffectiveStrategy() ExtractionStrategy {
	if s == "" {
		return StrategyAuto
	}
	return s
}

// RuleKind is the validation primitive a rule applies.
type RuleKind string

// Rule kinds. The evaluator in service/docauto implements the deterministic
// ones; RuleLLM is recorded and executed through the semantic checker later,
// and never silently passes (it reports "skipped").
const (
	RuleRequired    RuleKind = "required"
	RuleRegex       RuleKind = "regex"
	RuleRange       RuleKind = "range"
	RuleDate        RuleKind = "date"
	RuleEqualsField RuleKind = "equals_field"
	RuleIn          RuleKind = "in"
	RuleSum         RuleKind = "sum"
	RuleLLM         RuleKind = "llm"
)

// Severity decides whether an issue blocks filling or only warns.
type Severity string

// Issue severities.
const (
	SeverityBlocking Severity = "blocking"
	SeverityWarning  Severity = "warning"
)

// Rule is one check over the extracted values. Field names the value it
// inspects (for RuleSum it is the total). Min/Max are the bounds of a range
// check; Other is the field a rule compares against; Values is the allowed set.
type Rule struct {
	Key      string   `json:"key,omitempty"`
	Field    string   `json:"field"`
	Kind     RuleKind `json:"kind"`
	Pattern  string   `json:"pattern,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Other    string   `json:"other,omitempty"`
	Values   []string `json:"values,omitempty"`
	Message  string   `json:"message,omitempty"`
	Prompt   string   `json:"prompt,omitempty"`
	Severity Severity `json:"severity,omitempty"`
}

// EffectiveSeverity defaults a rule to blocking, like the product's strict
// default: an unmarked check must not pass silently.
func (r Rule) EffectiveSeverity() Severity {
	if r.Severity == SeverityWarning {
		return SeverityWarning
	}
	return SeverityBlocking
}

// Issue is one validation finding for a document.
type Issue struct {
	Field    string   `json:"field,omitempty"`
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Severity Severity `json:"severity,omitempty"`
}

// FormStatus is draft (editable, not usable by blocks) or published.
type FormStatus string

// Form statuses.
const (
	FormDraft     FormStatus = "draft"
	FormPublished FormStatus = "published"
)

// Form is the reusable definition a docauto block references.
type Form struct {
	ID             uuid.UUID
	ProjectID      uuid.UUID
	Name           string
	Description    string
	OutputFormat   OutputFormat
	ParentFormID   *uuid.UUID
	Status         FormStatus
	TemplateFileID *uuid.UUID
	Fields         []Field
	Rules          []Rule
	CreatedBy      *uuid.UUID
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// FormVersion is an immutable snapshot published from a form. Automations pin
// a version, never the mutable draft.
type FormVersion struct {
	ID             uuid.UUID
	FormID         uuid.UUID
	Version        int
	OutputFormat   OutputFormat
	TemplateFileID *uuid.UUID
	Fields         []Field
	Rules          []Rule
	PublishedBy    *uuid.UUID
	PublishedAt    time.Time
}

// DocumentStatus is the lifecycle of one parsed scan.
type DocumentStatus string

// Document statuses.
const (
	DocumentParsed         DocumentStatus = "parsed"
	DocumentReviewRequired DocumentStatus = "review_required"
	DocumentApproved       DocumentStatus = "approved"
	DocumentFilled         DocumentStatus = "filled"
	DocumentFailed         DocumentStatus = "failed"
	// DocumentDisputed is a filled document whose verification found a value
	// that disagrees with the scan or never made it into the rendered file.
	// It is not a failure — the file exists — but a human has to settle the
	// disagreements before the result can be trusted.
	DocumentDisputed DocumentStatus = "disputed"
)

// Disagreement codes the verification block reports.
const (
	// DisagreementNotInSource: the value does not occur in the recognised
	// text, so it was not read from this scan (typed by hand, read from
	// another document, or guessed).
	DisagreementNotInSource = "not_in_source"
	// DisagreementNotInDocument: the value the form holds never made it into
	// the filled file — the template lacked its placeholder, or the filler
	// skipped the part that holds it.
	DisagreementNotInDocument = "not_in_document"
	// DisagreementPlaceholderLeft: a {{token}} survived filling, so the file
	// shows a placeholder where a value belongs.
	DisagreementPlaceholderLeft = "placeholder_left"
	// DisagreementMissingValue: a required field is empty in the filled
	// document.
	DisagreementMissingValue = "missing_value"
)

// Disagreement is one finding of the verification block: a field whose value
// does not match the scan, does not appear in the filled document, or a
// placeholder the fill left behind. The протокол разногласий (JSON + DOCX) is
// built from this list, so every entry carries the field, the value in
// question and a human-readable message.
type Disagreement struct {
	Field    string   `json:"field,omitempty"`
	Label    string   `json:"label,omitempty"`
	Code     string   `json:"code"`
	Value    string   `json:"value,omitempty"`
	Message  string   `json:"message"`
	Severity Severity `json:"severity,omitempty"`
}

// EffectiveSeverity defaults a disagreement to blocking: a value that does not
// match the scan is exactly what the block exists to escalate.
func (d Disagreement) EffectiveSeverity() Severity {
	if d.Severity == SeverityWarning {
		return SeverityWarning
	}
	return SeverityBlocking
}

// Document is one scan processed against a form version: the extracted
// values, the issues found, and where the evidence for each value came from.
// Confidence holds the extractor's per-field score so re-validating after a
// manual edit keeps the "recognised doubtfully" warnings instead of silently
// dropping them.
type Document struct {
	ID            uuid.UUID
	ProjectID     uuid.UUID
	FormVersionID uuid.UUID
	TaskID        *uuid.UUID
	SourceFileID  *uuid.UUID
	// SourceText is the recognised text the values were read from. It is kept
	// so the verification block can compare a value with what the scan
	// actually said without paying the provider to read the scan twice.
	SourceText   string
	Values       map[string]string
	Issues       []Issue
	Evidence     map[string]string
	Confidence   map[string]float64
	Status       DocumentStatus
	OutputFileID *uuid.UUID
	// Disagreements is the last verification's findings — empty means the
	// filled file matched the scan and the form. VerifiedAt is nil until the
	// verification block has run on the document.
	Disagreements []Disagreement
	VerifiedAt    *time.Time
	// ApprovedBy/ApprovedAt record the human decision. They are also set
	// when blocking issues were overridden with a reason, so "who let this
	// through and when" does not live only inside a warning message.
	ApprovedBy *uuid.UUID
	ApprovedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// HasDisagreements reports whether the last verification found anything to
// escalate.
func (d *Document) HasDisagreements() bool {
	return len(d.Disagreements) > 0
}

// HasBlockingIssues reports whether any issue blocks filling.
func (d *Document) HasBlockingIssues() bool {
	for _, is := range d.Issues {
		if is.EffectiveSeverity() == SeverityBlocking {
			return true
		}
	}
	return false
}

// EffectiveSeverity defaults an issue to blocking unless marked as a warning.
func (i Issue) EffectiveSeverity() Severity {
	if i.Severity == SeverityWarning {
		return SeverityWarning
	}
	return SeverityBlocking
}
