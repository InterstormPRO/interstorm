package docauto

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	platformdocauto "github.com/Paca-AI/api/internal/platform/docauto"
)

// Visual markup, service half: the Studio editor reads a form's template as a
// list of blocks, the user marks a block with a field, and this file writes the
// field's placeholder into the file.
//
// Every edit produces a new artifact and repoints the form at it. The original
// upload stays in source_file_id, which is what "reset markup" restores: files
// in the object store are immutable, so an edit can never damage the template a
// user uploaded.

// --- map -----------------------------------------------------------------------

// GetFormMarkup implements docautodom.Service.
func (s *Service) GetFormMarkup(ctx context.Context, projectID, formID uuid.UUID) (*docautodom.MarkupMap, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	out := &docautodom.MarkupMap{
		Format:  form.OutputFormat,
		Fields:  form.Fields,
		Repeats: form.Repeats,
	}
	if !platformdocauto.MarkupSupported(form.OutputFormat) || form.TemplateFileID == nil {
		// A json form, or a docx form whose template was cleared: the editor
		// has nothing to draw, and the client shows the tree alone.
		return out, nil
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, err
	}
	blocks, err := platformdocauto.Blocks(form.OutputFormat, data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
	}
	if pdf, pdfErr := s.templatePDF(ctx, form); pdfErr == nil && len(pdf) > 0 {
		out.Preview = true
		if s.workerPDF != nil && s.workerPDF.Configured() {
			if words, wordsErr := s.workerPDF.PDFWords(ctx, pdf); wordsErr == nil {
				blocks, out.Aligned = platformdocauto.AlignBlocks(blocks, words.Words)
			}
		}
	}
	out.Blocks = markupBlocks(blocks)
	out.Repeats = templateRepeats(out.Repeats, blocks)
	return out, nil
}

// FormMarkupPreview implements docautodom.Service: the rendered template the
// canvas shows. The conversion is the attachment preview service's, so the
// second open of a form costs nothing.
func (s *Service) FormMarkupPreview(ctx context.Context, projectID, formID uuid.UUID) (*docautodom.MarkupPreview, error) {
	form, err := s.markupForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	pdf, err := s.templatePDF(ctx, form)
	if err != nil {
		return nil, err
	}
	return &docautodom.MarkupPreview{FileName: "template.pdf", ContentType: "application/pdf", Data: pdf}, nil
}

// templatePDF renders a template to PDF, or reports that rendering is not
// available — the editor then works in structure mode.
func (s *Service) templatePDF(ctx context.Context, form *docautodom.Form) ([]byte, error) {
	if s.previews == nil || !s.previews.Enabled() || form.TemplateFileID == nil {
		return nil, docautodom.ErrProviderNotConfigured
	}
	fileID := *form.TemplateFileID
	return s.previews.PDF(ctx, fileID, "template."+string(form.OutputFormat), templateContentType(form.OutputFormat),
		func(ctx context.Context) ([]byte, error) {
			return s.readArtifact(ctx, fileID)
		})
}

// markupForm loads a form whose template the editor can write tokens into.
func (s *Service) markupForm(ctx context.Context, projectID, formID uuid.UUID) (*docautodom.Form, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	if !platformdocauto.MarkupSupported(form.OutputFormat) {
		return nil, fmt.Errorf("%w: %s forms are marked up through their JSON template", docautodom.ErrInvalidInput, form.OutputFormat)
	}
	if form.TemplateFileID == nil {
		return nil, docautodom.ErrTemplateMissing
	}
	return form, nil
}

// markupField loads a form and one of its fields.
func (s *Service) markupField(ctx context.Context, projectID, formID uuid.UUID, fieldKey string) (*docautodom.Form, *docautodom.Field, error) {
	form, err := s.markupForm(ctx, projectID, formID)
	if err != nil {
		return nil, nil, err
	}
	for i := range form.Fields {
		if form.Fields[i].Key == strings.TrimSpace(fieldKey) {
			return form, &form.Fields[i], nil
		}
	}
	return nil, nil, fmt.Errorf("%w: unknown field %q", docautodom.ErrInvalidInput, fieldKey)
}

// --- edits ---------------------------------------------------------------------

// MarkFormField implements docautodom.Service.
func (s *Service) MarkFormField(ctx context.Context, projectID, formID, actorID uuid.UUID, edit docautodom.MarkupTokenEdit) (*docautodom.Form, error) {
	form, field, err := s.markupField(ctx, projectID, formID, edit.FieldKey)
	if err != nil {
		return nil, err
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, err
	}
	out, err := platformdocauto.InsertToken(form.OutputFormat, data, platformdocauto.TokenEdit{
		BlockID: edit.BlockID,
		Offset:  edit.Offset,
		Length:  edit.Length,
		Token:   field.Token(),
	})
	if err != nil {
		return nil, markupError(err)
	}
	return s.saveTemplate(ctx, actorID, form, out)
}

// UnmarkFormField implements docautodom.Service.
func (s *Service) UnmarkFormField(ctx context.Context, projectID, formID, actorID uuid.UUID, fieldKey string) (*docautodom.Form, error) {
	form, field, err := s.markupField(ctx, projectID, formID, fieldKey)
	if err != nil {
		return nil, err
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, err
	}
	out, err := platformdocauto.RemoveToken(form.OutputFormat, data, field.Token())
	if err != nil {
		return nil, markupError(err)
	}
	return s.saveTemplate(ctx, actorID, form, out)
}

// RebindFormField implements docautodom.Service. A field's placeholder appears
// once — twice would be two places to write — so moving it is a removal
// followed by an insert, and a missing old placeholder is not a failure: the
// editor may be rebinding a field it has not placed yet.
func (s *Service) RebindFormField(ctx context.Context, projectID, formID, actorID uuid.UUID, edit docautodom.MarkupTokenEdit) (*docautodom.Form, error) {
	form, field, err := s.markupField(ctx, projectID, formID, edit.FieldKey)
	if err != nil {
		return nil, err
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, err
	}
	if removed, err := platformdocauto.RemoveToken(form.OutputFormat, data, field.Token()); err == nil {
		data = removed
	} else if !errors.Is(err, platformdocauto.ErrTokenNotFound) {
		return nil, markupError(err)
	}
	out, err := platformdocauto.InsertToken(form.OutputFormat, data, platformdocauto.TokenEdit{
		BlockID: edit.BlockID,
		Offset:  edit.Offset,
		Length:  edit.Length,
		Token:   field.Token(),
	})
	if err != nil {
		return nil, markupError(err)
	}
	return s.saveTemplate(ctx, actorID, form, out)
}

// MarkFormRepeat implements docautodom.Service. Marking a row defines the group
// when the draft does not have it yet, so the editor's "repeat this row" is one
// request instead of two.
func (s *Service) MarkFormRepeat(ctx context.Context, projectID, formID, actorID uuid.UUID, edit docautodom.MarkupRepeatEdit) (*docautodom.Form, error) {
	form, err := s.markupForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	group := strings.TrimSpace(edit.Group)
	if !fieldKeyRE.MatchString(group) {
		return nil, fmt.Errorf("%w: repeat name %q must be 1-64 characters without spaces or braces", docautodom.ErrInvalidInput, group)
	}
	if !hasRepeat(form, group) {
		form.Repeats = append(form.Repeats, docautodom.Repeat{Name: group})
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, err
	}
	out, err := platformdocauto.MarkRepeat(form.OutputFormat, data, edit.BlockID, group)
	if err != nil {
		return nil, markupError(err)
	}
	return s.saveTemplate(ctx, actorID, form, out)
}

// UnmarkFormRepeat implements docautodom.Service. The group stays in the draft:
// its fields still belong to it, and forgetting the name would orphan them.
func (s *Service) UnmarkFormRepeat(ctx context.Context, projectID, formID, actorID uuid.UUID, group string) (*docautodom.Form, error) {
	form, err := s.markupForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	data, err := s.readArtifact(ctx, *form.TemplateFileID)
	if err != nil {
		return nil, err
	}
	out, err := platformdocauto.UnmarkRepeat(form.OutputFormat, data, strings.TrimSpace(group))
	if err != nil {
		return nil, markupError(err)
	}
	return s.saveTemplate(ctx, actorID, form, out)
}

// BindFormFieldPath implements docautodom.Service: a json form has no tokens,
// so a field is marked by pointing it at a path of the JSON template.
func (s *Service) BindFormFieldPath(ctx context.Context, projectID, formID, actorID uuid.UUID, binding docautodom.MarkupJSONBinding) (*docautodom.Form, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	if form.OutputFormat.NeedsTemplate() {
		return nil, fmt.Errorf("%w: a %s form is marked up on its template, not by a JSON path", docautodom.ErrInvalidInput, form.OutputFormat)
	}
	path := strings.TrimSpace(binding.Path)
	var field *docautodom.Field
	for i := range form.Fields {
		if form.Fields[i].Key == strings.TrimSpace(binding.FieldKey) {
			field = &form.Fields[i]
			break
		}
	}
	if field == nil {
		return nil, fmt.Errorf("%w: unknown field %q", docautodom.ErrInvalidInput, binding.FieldKey)
	}
	if path == "" {
		field.Path = ""
		field.Repeat = ""
	} else {
		if err := platformdocauto.ValidateJSONPath(path); err != nil {
			return nil, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
		}
		if len(form.JSONTemplate) > 0 {
			probe := []docautodom.Field{{Key: field.Key, Path: path}}
			missing, err := platformdocauto.MissingJSONPaths(form.JSONTemplate, probe)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
			}
			if len(missing) > 0 {
				return nil, fmt.Errorf("%w: the JSON template has no path %q", docautodom.ErrInvalidInput, path)
			}
		}
		field.Path = path
		// A path that crosses an array is a repeating block by itself: the filler
		// expands the group and writes the field inside each element, so the path
		// and the group are one decision, not two.
		field.Repeat = ""
		if group := platformdocauto.JSONGroupPath(path); group != "" {
			name := jsonRepeatName(group)
			field.Repeat = name
			registerJSONRepeat(form, name, group)
		}
	}
	if err := s.repo.UpdateForm(ctx, form); err != nil {
		return nil, err
	}
	return form, nil
}

// jsonRepeatName turns an array path into the group's name: "items[]" and
// "lines[].totals" both read as the array's own key, so the same array never
// ends up with two groups.
func jsonRepeatName(groupPath string) string {
	return docautodom.RepeatGroupName(groupPath)
}

// registerJSONRepeat records a group the fields now point into. The label is the
// name until someone renames it, and the stored path is the array the group
// repeats.
func registerJSONRepeat(form *docautodom.Form, name, groupPath string) {
	for i := range form.Repeats {
		if form.Repeats[i].Name != name {
			continue
		}
		if form.Repeats[i].JSONPath == "" {
			form.Repeats[i].JSONPath = groupPath
		}
		if form.Repeats[i].Label == "" {
			form.Repeats[i].Label = name
		}
		return
	}
	form.Repeats = append(form.Repeats, docautodom.Repeat{
		Name:     name,
		Label:    name,
		JSONPath: groupPath,
	})
}

// ResetFormMarkup implements docautodom.Service: the template goes back to the
// bytes that were uploaded, dropping every token and repeat marker.
func (s *Service) ResetFormMarkup(ctx context.Context, projectID, formID, actorID uuid.UUID) (*docautodom.Form, error) {
	form, err := s.repo.GetForm(ctx, projectID, formID)
	if err != nil {
		return nil, err
	}
	if form.SourceFileID == nil {
		return nil, docautodom.ErrTemplateMissing
	}
	form.TemplateFileID = form.SourceFileID
	if err := s.repo.UpdateForm(ctx, form); err != nil {
		return nil, err
	}
	return form, nil
}

// --- helpers -------------------------------------------------------------------

// saveTemplate stores an edited template and repoints the form at it.
func (s *Service) saveTemplate(ctx context.Context, actorID uuid.UUID, form *docautodom.Form, data []byte) (*docautodom.Form, error) {
	if len(data) > maxTemplateBytes {
		return nil, fmt.Errorf("%w: template exceeds %d bytes", docautodom.ErrInvalidInput, maxTemplateBytes)
	}
	file, err := s.files.CreateDocautoArtifact(ctx, actorID,
		"template."+string(form.OutputFormat), templateContentType(form.OutputFormat), data)
	if err != nil {
		return nil, err
	}
	form.TemplateFileID = &file.ID
	if err := s.repo.UpdateForm(ctx, form); err != nil {
		return nil, err
	}
	return form, nil
}

// markupError turns a platform-level markup failure into a domain error, so the
// editor gets a 4xx it can act on instead of a server fault.
func markupError(err error) error {
	switch {
	case errors.Is(err, platformdocauto.ErrBlockNotFound),
		errors.Is(err, platformdocauto.ErrTokenNotFound),
		errors.Is(err, platformdocauto.ErrBlockNotSelected):
		return fmt.Errorf("%w: %v", docautodom.ErrMarkupStale, err)
	default:
		return fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err)
	}
}

// hasRepeat reports whether the draft already declares a repeat group.
func hasRepeat(form *docautodom.Form, name string) bool {
	for _, r := range form.Repeats {
		if r.Name == name {
			return true
		}
	}
	return false
}

// markupBlocks projects platform blocks onto the API's shape.
func markupBlocks(in []platformdocauto.Block) []docautodom.MarkupBlock {
	out := make([]docautodom.MarkupBlock, 0, len(in))
	for _, b := range in {
		block := docautodom.MarkupBlock{
			ID:       b.ID,
			Kind:     string(b.Kind),
			Text:     b.Text,
			Table:    b.Table,
			Row:      b.Row,
			RowIndex: b.RowIndex,
			Sheet:    b.Sheet,
			Cell:     b.Cell,
			Repeat:   b.Repeat,
			Tokens:   b.Tokens,
			Page:     b.Page,
		}
		if b.Rect != nil {
			block.Rect = &docautodom.MarkupRect{X: b.Rect.X, Y: b.Rect.Y, W: b.Rect.W, H: b.Rect.H}
		}
		out = append(out, block)
	}
	return out
}

// templateRepeats adds the groups the template itself marks. A row can be marked
// before any of its fields exists and that mark has to survive a reload: the
// form's groups are derived from the fields, so the template is the other half
// of the answer.
func templateRepeats(repeats []docautodom.Repeat, blocks []platformdocauto.Block) []docautodom.Repeat {
	seen := make(map[string]bool, len(repeats))
	for _, rep := range repeats {
		seen[rep.Name] = true
	}
	for _, b := range blocks {
		if b.Repeat == "" || seen[b.Repeat] {
			continue
		}
		seen[b.Repeat] = true
		repeats = append(repeats, docautodom.Repeat{Name: b.Repeat, Label: b.Repeat})
	}
	return repeats
}
