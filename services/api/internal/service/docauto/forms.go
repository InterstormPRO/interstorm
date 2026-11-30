package docauto

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	platformdocauto "github.com/Paca-AI/api/internal/platform/docauto"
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
		ProjectID:    projectID,
		Name:         name,
		Description:  strings.TrimSpace(in.Description),
		OutputFormat: in.OutputFormat,
		Status:       docautodom.FormDraft,
		Fields:       in.Fields,
		Rules:        in.Rules,
		CreatedBy:    &actorID,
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
	if in.Rules != nil {
		form.Rules = *in.Rules
	}
	if in.ClearTemplate {
		if !form.OutputFormat.NeedsTemplate() {
			return nil, fmt.Errorf("%w: a json form has no template", docautodom.ErrInvalidInput)
		}
		form.TemplateFileID = nil
	}
	if len(in.Template) > 0 {
		if !form.OutputFormat.NeedsTemplate() {
			return nil, fmt.Errorf("%w: a json form has no template to fill", docautodom.ErrInvalidInput)
		}
		if err := s.storeTemplate(ctx, actorID, form, in.TemplateFileName, in.TemplateContentType, in.Template); err != nil {
			return nil, err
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

// PublishForm freezes the current draft as the next immutable version. It also
// reports the fields whose placeholder the template does not contain: the
// version is still published, but the editor warns that those values will not
// appear in the filled file.
func (s *Service) PublishForm(ctx context.Context, projectID, formID, actorID uuid.UUID) (*docautodom.FormVersion, []string, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, nil, err
	}
	if err := validateDefinition(form, false); err != nil {
		return nil, nil, err
	}
	publisher := actorID
	version := &docautodom.FormVersion{PublishedBy: &publisher}
	if err := s.repo.PublishForm(ctx, form, version); err != nil {
		return nil, nil, err
	}
	missing, err := s.missingTemplateTokens(ctx, version)
	if err != nil {
		// The version is published; reporting the template problem must not
		// turn a successful publish into a failed request.
		return version, nil, nil
	}
	return version, missing, nil
}

// missingTemplateTokens reads the published template and lists the field
// placeholders it does not contain. A JSON form has no template.
func (s *Service) missingTemplateTokens(ctx context.Context, version *docautodom.FormVersion) ([]string, error) {
	if !version.OutputFormat.NeedsTemplate() || version.TemplateFileID == nil {
		return nil, nil
	}
	template, err := s.readTemplate(ctx, version)
	if err != nil {
		return nil, err
	}
	tokens := make([]string, 0, len(version.Fields))
	for _, f := range version.Fields {
		tokens = append(tokens, f.Token())
	}
	return platformdocauto.MissingTokens(version.OutputFormat, template, tokens)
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
	form.TemplateFileID = &file.ID
	return nil
}

// validateDefinition checks a form's field map and rules as a whole: keys must
// be unique and token-safe, and every rule must point at fields that exist.
// templateProvided tells whether the caller is supplying a template right now
// (so the template-presence check can look past it).
func validateDefinition(form *docautodom.Form, templateProvided bool) error {
	if !docautodom.ValidOutputFormats[form.OutputFormat] {
		return fmt.Errorf("%w: unsupported output format %q", docautodom.ErrInvalidInput, form.OutputFormat)
	}
	if len(form.Fields) == 0 {
		return fmt.Errorf("%w: a form needs at least one field", docautodom.ErrInvalidInput)
	}
	if form.OutputFormat.NeedsTemplate() && form.TemplateFileID == nil && !templateProvided {
		return fmt.Errorf("%w: %s forms need a template file", docautodom.ErrTemplateMissing, form.OutputFormat)
	}
	if !form.OutputFormat.NeedsTemplate() && form.TemplateFileID != nil {
		return fmt.Errorf("%w: a json form has no template", docautodom.ErrInvalidInput)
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
