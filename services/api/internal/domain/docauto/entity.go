// Package docauto models the "document automation" resources the two docauto
// blocks in the automation builder work with: a reusable form (output format +
// field mapping + rules + optional template), the immutable versions published
// from it, and the per-scan documents produced at run time.
package docauto

import (
	"encoding/json"
	"strings"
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
// Only docx/xlsx work that way; a JSON form's template is a structure stored on
// the form itself, not an OOXML package to write into.
func (f OutputFormat) NeedsTemplate() bool {
	return f == FormatDOCX || f == FormatXLSX
}

// NeedsJSONTemplate reports whether the format keeps an uploaded JSON
// structure as its template.
func (f OutputFormat) NeedsJSONTemplate() bool {
	return f == FormatJSON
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

// AnchorDirection says where a value sits relative to its label. Right is the
// usual "Итого: 1200" layout; below is the stacked "Грузополучатель" / value
// form many waybills use.
type AnchorDirection string

// Anchor directions.
const (
	AnchorRight AnchorDirection = "right"
	AnchorBelow AnchorDirection = "below"
)

// ValidAnchorDirections is the set the API accepts.
var ValidAnchorDirections = map[AnchorDirection]bool{
	AnchorRight: true,
	AnchorBelow: true,
}

// Anchor locates a field by the label printed next to it instead of by its own
// pattern. This is what separates values that look identical but belong to
// different parties: "Грузополучатель" and "Грузоотправитель" carry the same
// kind of text with no distinguishing mask, so the only durable difference is
// which label they follow. Label is matched case-insensitively among the words
// the reader produced; Direction and MaxDistance bound the search; Page pins
// the lookup to one page when the label repeats on every page (0 = any page).
//
// The metadata is written by the markup editor now; resolving a field through
// its anchor is executed by the parse block's anchor extraction, which is
// designed together with the automation nodes.
type Anchor struct {
	Label       string          `json:"label"`
	Direction   AnchorDirection `json:"direction,omitempty"`
	MaxDistance float64         `json:"max_distance,omitempty"`
	Page        int             `json:"page,omitempty"`
}

// Repeat is a repeating group: one array of the output. In docx/xlsx it is the
// template row whose cells carry the group's fields; in JSON it is the array at
// JSONPath. Label is what the editor shows ("Строки таблицы").
type Repeat struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	JSONPath string `json:"json_path,omitempty"`
}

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
//
// Path, Anchor and Repeat come from the visual markup:
//   - Path is where the field lands in a JSON template ("invoice.number",
//     "items[].price"); it replaces token placement for JSON forms.
//   - Anchor tells the reader where to look when the value has no pattern.
//   - Repeat names the group this field belongs to, so the filler knows which
//     template row (docx/xlsx) or array element (JSON) the value repeats in.
type Field struct {
	Key         string    `json:"key"`
	Label       string    `json:"label,omitempty"`
	Type        FieldType `json:"type,omitempty"`
	Hint        string    `json:"hint,omitempty"`
	Placeholder string    `json:"placeholder,omitempty"`
	Required    bool      `json:"required,omitempty"`
	Mask        string    `json:"mask,omitempty"`
	Search      string    `json:"search,omitempty"`
	Path        string    `json:"path,omitempty"`
	Anchor      *Anchor   `json:"anchor,omitempty"`
	Repeat      string    `json:"repeat,omitempty"`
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

// Warning is one degradation a block ran through: it did the work with less
// than the ideal set of providers, so the result is usable but incomplete.
// Unlike an Issue it says nothing about the document's content — it says what
// the pipeline could not do — which is why it never pushes a document into
// review and travels with the run's step instead.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Degradation codes. A code is stable and localizable; the Message is what the
// operator sees when no translation exists for it.
const (
	// WarnExtractionProviderMissing means the model that fills what rules and
	// masks cannot was not configured: the remaining fields were left empty.
	WarnExtractionProviderMissing = "extraction_provider_missing"
	// WarnTierUnavailable means a reading tier the administrator switched on did
	// not answer, so the chain went on without it. The document was read — by a
	// later tier, or this warning names the one that failed — which is why it is
	// a warning and not the step's error.
	WarnTierUnavailable = "tier_unavailable"
	// WarnRecognitionEscalated means the reading that was kept came from a tier
	// the previous one could not satisfy, or that no tier satisfied the
	// thresholds at all and the best answer was taken anyway. A run history line
	// saying "the scan was difficult" is what tells a reviewer to trust the
	// numbers less without re-reading the paper.
	WarnRecognitionEscalated = "recognition_escalated"
)

// FormStatus is draft (editable, not usable by blocks) or published.
type FormStatus string

// Form statuses.
const (
	FormDraft     FormStatus = "draft"
	FormPublished FormStatus = "published"
)

// DefaultCoverageThreshold is the fill percentage a form starts with: every
// field has to be read. It is a constructor default, not an INSERT default, so
// the value a form was created with stays visible even if the product default
// changes later.
const DefaultCoverageThreshold = 100

// Form is the reusable definition a docauto block references.
type Form struct {
	ID           uuid.UUID
	ProjectID    uuid.UUID
	Name         string
	Description  string
	OutputFormat OutputFormat
	ParentFormID *uuid.UUID
	Status       FormStatus
	// TemplateFileID is the marked template the filler writes into: for a
	// docx/xlsx form it holds the {{tokens}} the editor placed.
	TemplateFileID *uuid.UUID
	// SourceFileID is the file exactly as the user uploaded it. Marking up
	// rewrites the template body, so this is what "reset markup" restores.
	SourceFileID *uuid.UUID
	// JSONTemplate is a JSON form's uploaded structure: key order, nesting
	// and arrays the output repeats.
	JSONTemplate json.RawMessage
	// CoverageThreshold is the fill percentage at which the reading is
	// considered good enough. Configured here; executed on the automation
	// nodes' escalation.
	CoverageThreshold int
	Fields            []Field
	// Repeats are the form's repeating groups, referenced by Field.Repeat.
	Repeats   []Repeat
	Rules     []Rule
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// EffectiveCoverageThreshold reads a form's threshold, falling back to the
// product default for rows that predate the column.
func (f *Form) EffectiveCoverageThreshold() int {
	if f == nil || f.CoverageThreshold <= 0 {
		return DefaultCoverageThreshold
	}
	return f.CoverageThreshold
}

// FormVersion is an immutable snapshot published from a form. Automations pin
// a version, never the mutable draft.
type FormVersion struct {
	ID                uuid.UUID
	FormID            uuid.UUID
	Version           int
	OutputFormat      OutputFormat
	TemplateFileID    *uuid.UUID
	JSONTemplate      json.RawMessage
	CoverageThreshold int
	Fields            []Field
	Repeats           []Repeat
	Rules             []Rule
	PublishedBy       *uuid.UUID
	PublishedAt       time.Time
}

// EffectiveCoverageThreshold reads a version's threshold, falling back to the
// product default.
func (v *FormVersion) EffectiveCoverageThreshold() int {
	if v == nil || v.CoverageThreshold <= 0 {
		return DefaultCoverageThreshold
	}
	return v.CoverageThreshold
}

// RepeatGroupPath reports the array a JSON path reads through: "items[].price"
// reads through "items[]", "lines[].totals.net" through "lines[]", and
// "invoice.number" through nothing.
func RepeatGroupPath(path string) string {
	segments := strings.Split(path, ".")
	if len(segments) < 2 {
		return ""
	}
	for i := len(segments) - 2; i >= 0; i-- {
		if strings.HasSuffix(segments[i], "[]") {
			return strings.Join(segments[:i+1], ".")
		}
	}
	return ""
}

// RepeatGroupName is the group an array path reads as: the array's own key, so
// "items[]" and "lines[].totals" never end up as two groups for one array.
func RepeatGroupName(groupPath string) string {
	segments := strings.Split(groupPath, ".")
	last := strings.TrimSuffix(segments[len(segments)-1], "[]")
	if last != "" {
		return last
	}
	return strings.TrimSuffix(groupPath, "[]")
}

// DeriveRepeats restores the form's repeating groups from the fields that point
// into them.
//
// A group is not a stored definition: what the user wrote down is the field's
// group name (or, for a json form, the path of the array it reads). Storing the
// groups separately would let the two drift apart, so they are derived on every
// read instead, and a group exists exactly as long as a field belongs to it.
func (f *Form) DeriveRepeats() {
	f.Repeats = deriveRepeats(f.Repeats, f.Fields)
}

// DeriveRepeats restores a version's repeating groups the same way: the
// published snapshot holds fields, and the groups follow from them.
func (v *FormVersion) DeriveRepeats() {
	v.Repeats = deriveRepeats(v.Repeats, v.Fields)
}

// deriveRepeats adds the groups the fields point into to the ones already
// listed. An existing entry keeps its label and array path: it was written by
// the editor, and renaming a group must survive the round trip through storage.
func deriveRepeats(repeats []Repeat, fields []Field) []Repeat {
	out := repeats
	seen := make(map[string]bool, len(repeats))
	for _, rep := range repeats {
		seen[rep.Name] = true
	}
	for _, f := range fields {
		if f.Repeat == "" || seen[f.Repeat] {
			continue
		}
		group := Repeat{Name: f.Repeat, Label: f.Repeat}
		if path := RepeatGroupPath(f.Path); path != "" {
			group.JSONPath = path
		}
		seen[f.Repeat] = true
		out = append(out, group)
	}
	if len(out) == 0 {
		return nil
	}
	return out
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
	SourceText string
	Values     map[string]string
	Issues     []Issue
	Evidence   map[string]string
	Confidence map[string]float64
	// RepeatRows holds the rows read for each repeating group ("items" → one
	// map per row). The filler duplicates the group's template row once per
	// record; an empty list drops the row. It is stored with the document
	// because filling runs later, often as a second block.
	RepeatRows   map[string][]map[string]string
	Status       DocumentStatus
	OutputFileID *uuid.UUID
	// Disagreements is the last verification's findings — empty means the
	// filled file matched the scan and the form. VerifiedAt is nil until the
	// verification block has run on the document.
	Disagreements []Disagreement
	VerifiedAt    *time.Time
	// OCRTrace records which reading tiers ran for this scan and what each
	// said, so "why is this value empty" is answerable without re-reading.
	OCRTrace json.RawMessage
	// Warnings reports what the pipeline could not do on this run (a provider
	// that was missing). It is deliberately NOT a column: a degradation belongs
	// to the run that hit it, and the step's output snapshot keeps it. Because
	// CreateDocument replaces the struct with the stored row, the parse
	// pipeline assigns Warnings after that call — moving the assignment earlier
	// loses it silently.
	Warnings []Warning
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
