package docauto

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// maxTemplateBytes caps an uploaded template; documents and spreadsheets of a
// few hundred kilobytes are the norm, 20 MiB leaves room for heavy ones.
const maxTemplateBytes = 20 << 20

// maxNameRunes keeps form names usable in the builder's selects.
const maxNameRunes = 120

// fieldKeyRE accepts a token-safe key: no whitespace, no braces (braces are
// what the template placeholder syntax is made of).
var fieldKeyRE = regexp.MustCompile(`^[^\s{}]{1,64}$`)

// --- forms ---------------------------------------------------------------------

// ListForms implements docautodom.Service.
func (s *Service) ListForms(ctx context.Context, projectID uuid.UUID) ([]*docautodom.Form, error) {
	return s.repo.ListForms(ctx, projectID)
}

// GetForm implements docautodom.Service.
func (s *Service) GetForm(ctx context.Context, projectID, formID uuid.UUID) (*docautodom.Form, error) {
	return s.repo.GetForm(ctx, projectID, formID)
}

// CreateForm creates a draft form and, for docx/xlsx, stores its template.
func (s *Service) CreateForm(ctx context.Context, projectID, actorID uuid.UUID, in docautodom.FormInput) (*docautodom.Form, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: name is required", docautodom.ErrInvalidInput)
	}
	if utf8.RuneCountInString(name) > maxNameRunes {
		return nil, fmt.Errorf("%w: name is longer than %d characters", docautodom.ErrInvalidInput, maxNameRunes)
	}
	if !docautodom.ValidOutputFormats[in.OutputFormat] {
		return nil, fmt.Errorf("%w: unsupported output format %q", docautodom.ErrInvalidInput, in.OutputFormat)
	}
	form := &docautodom.Form{
		ProjectID:         projectID,
		Name:              name,
		Description:       strings.TrimSpace(in.Description),
		OutputFormat:      in.OutputFormat,
		Status:            docautodom.FormDraft,
		Fields:            in.Fields,
		Repeats:           in.Repeats,
		Rules:             in.Rules,
		CoverageThreshold: in.CoverageThreshold,
		CreatedBy:         &actorID,
	}
	if err := validateDefinition(form, len(in.Template) > 0); err != nil {
		return nil, err
	}
	if form.OutputFormat.NeedsTemplate() {
		if err := s.storeTemplate(ctx, actorID, form, in.TemplateFileName, in.TemplateContentType, in.Template); err != nil {
			return nil, err
		}
	} else if len(in.Template) > 0 {
		return nil, fmt.Errorf("%w: a json form has no template to fill", docautodom.ErrInvalidInput)
	}
	if form.OutputFormat.NeedsJSONTemplate() && len(in.JSONTemplate) > 0 {
		template, err := parseJSONTemplate(in.JSONTemplate)
		if err != nil {
			return nil, err
		}
		form.JSONTemplate = template
	}
	if err := s.repo.CreateForm(ctx, form); err != nil {
		return nil, err
	}
	return form, nil
}

// UpdateForm edits a form. Published forms stay editable, but the edit only
// reaches an automation after the form is published again: blocks reference a
// version, never the draft.
func (s *Service) UpdateForm(ctx context.Context, projectID, formID, actorID uuid.UUID, in docautodom.FormDraftInput) (*docautodom.Form, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, fmt.Errorf("%w: name cannot be blank", docautodom.ErrInvalidInput)
		}
		if utf8.RuneCountInString(name) > maxNameRunes {
			return nil, fmt.Errorf("%w: name is longer than %d characters", docautodom.ErrInvalidInput, maxNameRunes)
		}
		form.Name = name
	}
	if in.Description != nil {
		form.Description = strings.TrimSpace(*in.Description)
	}
	if in.Fields != nil {
		form.Fields = *in.Fields
	}
	if in.Repeats != nil {
		form.Repeats = *in.Repeats
	}
	if in.Rules != nil {
		form.Rules = *in.Rules
	}
	if in.CoverageThreshold != nil {
		form.CoverageThreshold = *in.CoverageThreshold
	}
	if in.ClearTemplate {
		if !form.OutputFormat.NeedsTemplate() {
			return nil, fmt.Errorf("%w: a json form has no template", docautodom.ErrInvalidInput)
		}
		form.TemplateFileID = nil
		form.SourceFileID = nil
	}
	if len(in.Template) > 0 {
		if !form.OutputFormat.NeedsTemplate() {
			return nil, fmt.Errorf("%w: a json form has no template to fill", docautodom.ErrInvalidInput)
		}
		if err := s.storeTemplate(ctx, actorID, form, in.TemplateFileName, in.TemplateContentType, in.Template); err != nil {
			return nil, err
		}
	}
	if form.OutputFormat.NeedsJSONTemplate() {
		switch {
		case in.ClearJSONTemplate:
			form.JSONTemplate = nil
		case len(in.JSONTemplate) > 0:
			template, err := parseJSONTemplate(in.JSONTemplate)
			if err != nil {
				return nil, err
			}
			form.JSONTemplate = template
		}
	}
	if err := validateDefinition(form, len(in.Template) > 0); err != nil {
		return nil, err
	}
	if err := s.repo.UpdateForm(ctx, form); err != nil {
		return nil, err
	}
	return form, nil
}

// PublishForm freezes the current draft as the next immutable version.
//
// Publishing is the point where markup becomes binding: a field with no place
// in the template (no token, no JSON path) is refused, because the value would
// be parsed on every run and never reach the file. It is also where the draft
// stops being allowed to be empty — a version with no fields freezes nothing a
// later run could fill. The returned missing list is the old diagnostics
// channel — the field keys whose token the template lacks — and stays empty
// whenever the publish succeeds.
func (s *Service) PublishForm(ctx context.Context, projectID, formID, actorID uuid.UUID) (*docautodom.FormVersion, []string, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, nil, err
	}
	if err := validateDefinition(form, false); err != nil {
		return nil, nil, err
	}
	if len(form.Fields) == 0 {
		return nil, nil, fmt.Errorf("%w: a form needs at least one field to publish", docautodom.ErrInvalidInput)
	}
	missing, gaps, err := s.markupGaps(ctx, form)
	if err != nil {
		return nil, nil, err
	}
	if len(gaps) > 0 {
		return nil, missing, fmt.Errorf("%w: %s", docautodom.ErrTemplateNotMarked, strings.Join(gaps, "; "))
	}
	publisher := actorID
	version := &docautodom.FormVersion{PublishedBy: &publisher}
	if err := s.repo.PublishForm(ctx, form, version); err != nil {
		return nil, nil, err
	}
	return version, missing, nil
}

// markupGaps lists what stops a draft from being published: a field with no
// place in the template, a field of one repeat group inside another group's
// row, and a group whose row carries no markers. missing carries the field keys
// the template has no token for, which is what the editor shows as diagnostics.
func (s *Service) markupGaps(ctx context.Context, form *docautodom.Form) (missing, gaps []string, err error) {
	if !form.OutputFormat.NeedsTemplate() {
		return nil, s.jsonMarkupGaps(form), nil
	}
	if form.TemplateFileID == nil {
		return nil, nil, docautodom.ErrTemplateMissing
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, nil, err
	}
	blocks, err := platformdocauto.Blocks(form.OutputFormat, data)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
	}
	// One pass over the template: which tokens exist, which group each token's
	// row belongs to, and which groups have a marked row at all.
	groupOf := make(map[string]string, len(blocks))
	marked := make(map[string]bool, len(form.Repeats))
	for _, b := range blocks {
		if b.Repeat != "" {
			marked[b.Repeat] = true
		}
		for _, token := range b.Tokens {
			if _, ok := groupOf[token]; !ok {
				groupOf[token] = b.Repeat
			}
		}
	}
	used := make(map[string]bool, len(form.Repeats))
	for _, f := range form.Fields {
		group, ok := groupOf[f.Token()]
		if !ok {
			missing = append(missing, f.Key)
			gaps = append(gaps, fmt.Sprintf("field %q has no place in the template", f.Key))
			continue
		}
		if f.Repeat == "" {
			continue
		}
		used[f.Repeat] = true
		if group != f.Repeat {
			gaps = append(gaps, fmt.Sprintf("field %q of group %q sits in another group's row", f.Key, f.Repeat))
		}
	}
	for _, r := range form.Repeats {
		if used[r.Name] && !marked[r.Name] {
			gaps = append(gaps, fmt.Sprintf("group %q has no marked row in the template", r.Name))
		}
	}
	return missing, gaps, nil
}

// jsonMarkupGaps is the same check for a json form, where a field's place is a
// path into the JSON template instead of a token. A field of a repeating group
// has to read an element of that group's array: a group whose field points
// outside it would repeat one row while writing another.
func (s *Service) jsonMarkupGaps(form *docautodom.Form) []string {
	var gaps []string
	probe := make([]docautodom.Field, 0, len(form.Fields))
	for _, f := range form.Fields {
		path := strings.TrimSpace(f.Path)
		if path == "" {
			gaps = append(gaps, fmt.Sprintf("field %q has no JSON path", f.Key))
			continue
		}
		if f.Repeat != "" {
			if group := platformdocauto.JSONGroupPath(path); docautodom.RepeatGroupName(group) != f.Repeat {
				gaps = append(gaps, fmt.Sprintf("field %q of group %q reads %q, outside the group", f.Key, f.Repeat, path))
			}
		}
		probe = append(probe, f)
	}
	if len(form.JSONTemplate) == 0 || len(probe) == 0 {
		return gaps
	}
	absent, err := platformdocauto.MissingJSONPaths(form.JSONTemplate, probe)
	if err != nil {
		return append(gaps, err.Error())
	}
	for _, key := range absent {
		gaps = append(gaps, fmt.Sprintf("field %q points outside the JSON template", key))
	}
	return gaps
}

// storeTemplate validates and stores an uploaded template on the form.
func (s *Service) storeTemplate(ctx context.Context, actorID uuid.UUID, form *docautodom.Form, fileName, contentType string, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("%w: %s forms need a template file", docautodom.ErrTemplateMissing, form.OutputFormat)
	}
	if len(data) > maxTemplateBytes {
		return fmt.Errorf("%w: template exceeds %d bytes", docautodom.ErrInvalidInput, maxTemplateBytes)
	}
	if err := validateTemplateArchive(form.OutputFormat, data); err != nil {
		return err
	}
	name := strings.TrimSpace(fileName)
	if name == "" {
		name = "template." + string(form.OutputFormat)
	}
	if contentType == "" {
		contentType = templateContentType(form.OutputFormat)
	}
	file, err := s.files.CreateDocautoArtifact(ctx, actorID, path.Base(name), contentType, data)
	if err != nil {
		return err
	}
	// The uploaded bytes become both the original and the starting markup:
	// marking up rewrites template_file_id, and "reset markup" restores from
	// source_file_id without asking the user to upload again.
	form.TemplateFileID = &file.ID
	form.SourceFileID = &file.ID
	return nil
}

// parseJSONTemplate validates an uploaded JSON structure and keeps it as the
// form's template. Storing the raw bytes (rather than a re-encoded structure)
// preserves key order, which is what the output must repeat.
func parseJSONTemplate(data []byte) (json.RawMessage, error) {
	if len(data) > maxTemplateBytes {
		return nil, fmt.Errorf("%w: template exceeds %d bytes", docautodom.ErrInvalidInput, maxTemplateBytes)
	}
	if _, err := platformdocauto.ParseJSONTemplate(data); err != nil {
		return nil, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
	}
	return json.RawMessage(data), nil
}

// validateDefinition checks a form's field map and rules as a whole: keys must
// be unique and token-safe, and every rule must point at fields that exist.
// templateProvided tells whether the caller is supplying a template right now
// (so the template-presence check can look past it).
//
// A draft is allowed to carry no fields at all, and that is the state a person
// is actually in after uploading a contract: the document is there, the field
// list is not, and the markup pass is what fills it in from the blocks the
// template offers. Demanding a key here forced them to invent one blind before
// ever seeing the document, so completeness belongs to publishing, where a
// version stops being a draft.
func validateDefinition(form *docautodom.Form, templateProvided bool) error {
	if !docautodom.ValidOutputFormats[form.OutputFormat] {
		return fmt.Errorf("%w: unsupported output format %q", docautodom.ErrInvalidInput, form.OutputFormat)
	}
	if form.OutputFormat.NeedsTemplate() && form.TemplateFileID == nil && !templateProvided {
		return fmt.Errorf("%w: %s forms need a template file", docautodom.ErrTemplateMissing, form.OutputFormat)
	}
	if !form.OutputFormat.NeedsTemplate() && form.TemplateFileID != nil {
		return fmt.Errorf("%w: a json form has no template", docautodom.ErrInvalidInput)
	}
	if form.CoverageThreshold < 0 || form.CoverageThreshold > 100 {
		return fmt.Errorf("%w: coverage threshold must be between 0 and 100", docautodom.ErrInvalidInput)
	}
	// Repeating groups follow from the fields, not from storage: deriving them
	// here keeps a definition valid whether it was just edited or reloaded.
	form.DeriveRepeats()
	repeats := make(map[string]bool, len(form.Repeats))
	for i := range form.Repeats {
		rep := &form.Repeats[i]
		rep.Name = strings.TrimSpace(rep.Name)
		if !fieldKeyRE.MatchString(rep.Name) {
			return fmt.Errorf("%w: repeat name %q must be 1-64 characters without spaces or braces", docautodom.ErrInvalidInput, rep.Name)
		}
		if repeats[rep.Name] {
			return fmt.Errorf("%w: duplicate repeat %q", docautodom.ErrInvalidInput, rep.Name)
		}
		repeats[rep.Name] = true
		if path := strings.TrimSpace(rep.JSONPath); path != "" {
			if err := platformdocauto.ValidateJSONPath(path); err != nil {
				return fmt.Errorf("%w: repeat %q: %v", docautodom.ErrInvalidInput, rep.Name, err)
			}
			rep.JSONPath = path
		}
	}
	keys := make(map[string]bool, len(form.Fields))
	placeholders := make(map[string]bool, len(form.Fields))
	for i := range form.Fields {
		f := &form.Fields[i]
		f.Key = strings.TrimSpace(f.Key)
		if !fieldKeyRE.MatchString(f.Key) {
			return fmt.Errorf("%w: field key %q must be 1-64 characters without spaces or braces", docautodom.ErrInvalidInput, f.Key)
		}
		if keys[f.Key] {
			return fmt.Errorf("%w: duplicate field key %q", docautodom.ErrInvalidInput, f.Key)
		}
		keys[f.Key] = true
		switch f.Type {
		case "", docautodom.FieldText, docautodom.FieldNumber, docautodom.FieldDate, docautodom.FieldBool:
		default:
			return fmt.Errorf("%w: field %q has unknown type %q", docautodom.ErrInvalidInput, f.Key, f.Type)
		}
		if f.Type == "" {
			f.Type = docautodom.FieldText
		}
		if f.Placeholder != "" {
			if !fieldKeyRE.MatchString(f.Placeholder) {
				return fmt.Errorf("%w: placeholder %q of field %q must not contain spaces or braces", docautodom.ErrInvalidInput, f.Placeholder, f.Key)
			}
			if placeholders[f.Placeholder] || keys[f.Placeholder] {
				return fmt.Errorf("%w: placeholder %q is used twice", docautodom.ErrInvalidInput, f.Placeholder)
			}
			placeholders[f.Placeholder] = true
		}
		if f.Mask != "" {
			if len(parseMask(f.Mask).kinds) == 0 {
				return fmt.Errorf("%w: mask %q of field %q has no placeholders (#, @ or &)", docautodom.ErrInvalidInput, f.Mask, f.Key)
			}
			if _, err := maskSearchRegexp(f.Mask); err != nil {
				return fmt.Errorf("%w: mask of field %q does not compile: %v", docautodom.ErrInvalidInput, f.Key, err)
			}
		}
		if search := strings.TrimSpace(f.Search); search != "" {
			if _, err := regexp.Compile(search); err != nil {
				return fmt.Errorf("%w: search pattern of field %q does not compile: %v", docautodom.ErrInvalidInput, f.Key, err)
			}
		}
		if f.Path != "" {
			if err := platformdocauto.ValidateJSONPath(f.Path); err != nil {
				return fmt.Errorf("%w: field %q: %v", docautodom.ErrInvalidInput, f.Key, err)
			}
		}
		if f.Anchor != nil {
			f.Anchor.Label = strings.TrimSpace(f.Anchor.Label)
			if f.Anchor.Label == "" {
				return fmt.Errorf("%w: field %q has an anchor without a label", docautodom.ErrInvalidInput, f.Key)
			}
			if f.Anchor.Direction == "" {
				f.Anchor.Direction = docautodom.AnchorRight
			}
			if !docautodom.ValidAnchorDirections[f.Anchor.Direction] {
				return fmt.Errorf("%w: field %q has unknown anchor direction %q", docautodom.ErrInvalidInput, f.Key, f.Anchor.Direction)
			}
			if f.Anchor.MaxDistance < 0 {
				return fmt.Errorf("%w: field %q has a negative anchor distance", docautodom.ErrInvalidInput, f.Key)
			}
		}
		if f.Repeat != "" && !repeats[f.Repeat] {
			// DeriveRepeats registers every group a field names, so this only
			// fires for a caller that built the form without it.
			return fmt.Errorf("%w: field %q belongs to unknown repeat %q", docautodom.ErrInvalidInput, f.Key, f.Repeat)
		}
	}
	for i := range form.Rules {
		r := &form.Rules[i]
		if err := validateRule(r, keys); err != nil {
			return err
		}
	}
	return nil
}

// validateRule checks one rule against the form's field set.
func validateRule(r *docautodom.Rule, keys map[string]bool) error {
	if !keys[r.Field] {
		return fmt.Errorf("%w: rule %q points at unknown field %q", docautodom.ErrInvalidInput, r.Kind, r.Field)
	}
	switch r.Kind {
	case docautodom.RuleRequired:
	case docautodom.RuleRegex:
		if strings.TrimSpace(r.Pattern) == "" {
			return fmt.Errorf("%w: regex rule on %q needs a pattern", docautodom.ErrInvalidInput, r.Field)
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return fmt.Errorf("%w: regex rule on %q does not compile: %v", docautodom.ErrInvalidInput, r.Field, err)
		}
	case docautodom.RuleRange:
		if r.Min == nil && r.Max == nil {
			return fmt.Errorf("%w: range rule on %q needs min or max", docautodom.ErrInvalidInput, r.Field)
		}
		if r.Min != nil && r.Max != nil && *r.Min > *r.Max {
			return fmt.Errorf("%w: range rule on %q has min above max", docautodom.ErrInvalidInput, r.Field)
		}
	case docautodom.RuleDate:
	case docautodom.RuleEqualsField, docautodom.RuleSum:
		if r.Other == "" {
			return fmt.Errorf("%w: %s rule on %q needs other fields", docautodom.ErrInvalidInput, r.Kind, r.Field)
		}
		for _, other := range strings.Split(r.Other, ",") {
			other = strings.TrimSpace(other)
			if other == "" {
				continue
			}
			if !keys[other] {
				return fmt.Errorf("%w: %s rule on %q references unknown field %q", docautodom.ErrInvalidInput, r.Kind, r.Field, other)
			}
		}
	case docautodom.RuleIn:
		if len(r.Values) == 0 {
			return fmt.Errorf("%w: in rule on %q needs at least one allowed value", docautodom.ErrInvalidInput, r.Field)
		}
	case docautodom.RuleLLM:
		if strings.TrimSpace(r.Prompt) == "" && strings.TrimSpace(r.Message) == "" {
			return fmt.Errorf("%w: llm rule on %q needs a prompt", docautodom.ErrInvalidInput, r.Field)
		}
	default:
		return fmt.Errorf("%w: unknown rule kind %q", docautodom.ErrInvalidInput, r.Kind)
	}
	if r.Severity != "" && r.Severity != docautodom.SeverityBlocking && r.Severity != docautodom.SeverityWarning {
		return fmt.Errorf("%w: rule on %q has unknown severity %q", docautodom.ErrInvalidInput, r.Field, r.Severity)
	}
	return nil
}

// validateTemplateArchive makes sure the uploaded bytes really are the OOXML
// package the chosen format needs — a .doc file renamed to .docx would
// otherwise fail only at fill time, after the scan was already paid for.
func validateTemplateArchive(format docautodom.OutputFormat, data []byte) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("%w: the template is not a %s file", docautodom.ErrInvalidInput, format)
	}
	want := ""
	switch format {
	case docautodom.FormatDOCX:
		want = "word/document.xml"
	case docautodom.FormatXLSX:
		want = "xl/workbook.xml"
	default:
		return fmt.Errorf("%w: %s forms take no template", docautodom.ErrInvalidInput, format)
	}
	for _, f := range zr.File {
		if !safeArchiveEntryName(f.Name) {
			return fmt.Errorf("%w: the template has an unsafe entry %q", docautodom.ErrInvalidInput, f.Name)
		}
		if f.Name == want {
			return nil
		}
	}
	return fmt.Errorf("%w: the template has no %s part", docautodom.ErrInvalidInput, want)
}

// safeArchiveEntryName rejects entry names that could escape an extraction
// root. The validator only reads the archive, but the same bytes are re-zipped
// by the filler and handed back to callers that may unpack them.
func safeArchiveEntryName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

func templateContentType(format docautodom.OutputFormat) string {
	switch format {
	case docautodom.FormatXLSX:
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	default:
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
}

// outputSpec names the filled artifact.
func outputSpec(format docautodom.OutputFormat) (fileName, contentType string) {
	switch format {
	case docautodom.FormatXLSX:
		return "document.xlsx", templateContentType(format)
	case docautodom.FormatJSON:
		return "document.json", "application/json"
	default:
		return "document.docx", templateContentType(format)
	}
}

// fillValues maps both the field key and its custom placeholder to the value,
// so a template may use {{key}} or its own token.
func fillValues(fields []docautodom.Field, values map[string]string) map[string]string {
	out := make(map[string]string, len(values)*2)
	for k, v := range values {
		out[k] = v
	}
	for _, f := range fields {
		if f.Placeholder != "" {
			out[f.Placeholder] = values[f.Key]
		}
	}
	return out
}
