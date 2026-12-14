package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// docautoTemplateMaxBytes caps the template part of a multipart form request.
// It mirrors the service's own cap; checking here fails the upload before the
// whole body is buffered.
const docautoTemplateMaxBytes = 20 << 20

// docautoFormBodyLimit leaves room for the JSON payload next to a
// maximum-size template.
const docautoFormBodyLimit = docautoTemplateMaxBytes + 1<<20

// DocautoHandler serves docauto forms and the documents the parse block
// produces. Project routes are gated by the workflows permission keys, the
// same ones the automation builder uses — a form is meaningless without a
// block that runs it.
type DocautoHandler struct {
	svc docautodom.Service
}

// NewDocautoHandler returns a handler over the docauto service.
func NewDocautoHandler(svc docautodom.Service) *DocautoHandler {
	return &DocautoHandler{svc: svc}
}

// --- forms -----------------------------------------------------------------

// ListForms handles GET /projects/{projectId}/docauto/forms.
func (h *DocautoHandler) ListForms(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	forms, err := h.svc.ListForms(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormsFromEntities(forms))
}

// GetForm handles GET /projects/{projectId}/docauto/forms/{formId}.
func (h *DocautoHandler) GetForm(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	formID, err := parseDocautoID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	form, err := h.svc.GetForm(r.Context(), projectID, formID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// CreateForm handles POST /projects/{projectId}/docauto/forms.
//
// The body is JSON, or multipart/form-data with a "payload" part and a
// "template" file when the form's output is docx/xlsx. Multipart keeps the
// template out of base64 (a 20 MiB cap would inflate by a third) and lets the
// browser submit the two together.
func (h *DocautoHandler) CreateForm(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.CreateDocautoFormRequest
	tpl, ok := bindDocautoForm(w, r, &req)
	if !ok {
		return
	}
	form, err := h.svc.CreateForm(r.Context(), projectID, actorID, req.ToInput(tpl))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.DocautoFormFromEntity(form))
}

// UpdateForm handles PATCH /projects/{projectId}/docauto/forms/{formId}.
func (h *DocautoHandler) UpdateForm(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	formID, err := parseDocautoID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateDocautoFormRequest
	tpl, ok := bindDocautoForm(w, r, &req)
	if !ok {
		return
	}
	form, err := h.svc.UpdateForm(r.Context(), projectID, formID, actorID, req.ToInput(tpl))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// PublishForm handles POST /projects/{projectId}/docauto/forms/{formId}/publish.
func (h *DocautoHandler) PublishForm(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	formID, err := parseDocautoID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	version, missing, err := h.svc.PublishForm(r.Context(), projectID, formID, actorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := dto.DocautoFormVersionFromEntity(version)
	resp.MissingTemplateTokens = missing
	presenter.Created(w, r, resp)
}

// --- markup (Studio) -------------------------------------------------------

// GetFormMarkup handles GET /projects/{projectId}/docauto/forms/{formId}/markup.
//
// It is the editor's read: every addressable block of the template in body
// order, the tokens already written into it, and — when the preview could be
// rendered — the box each block occupies on the page.
func (h *DocautoHandler) GetFormMarkup(w http.ResponseWriter, r *http.Request) {
	projectID, formID, ok := docautoFormIDs(w, r)
	if !ok {
		return
	}
	markup, err := h.svc.GetFormMarkup(r.Context(), projectID, formID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoMarkupFromEntity(markup))
}

// GetFormMarkupPreview handles GET /projects/{projectId}/docauto/forms/{formId}/markup/preview.
//
// The canvas draws this PDF. It is the same LibreOffice rendering the
// attachment preview uses, cached by the template's file id, so the editor's
// second open costs nothing.
func (h *DocautoHandler) GetFormMarkupPreview(w http.ResponseWriter, r *http.Request) {
	projectID, formID, ok := docautoFormIDs(w, r)
	if !ok {
		return
	}
	previewFile, err := h.svc.FormMarkupPreview(r.Context(), projectID, formID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	w.Header().Set("Content-Type", previewFile.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; frame-ancestors 'self'")
	w.Header().Set("Content-Disposition", "inline; filename=\""+previewFile.FileName+"\"")
	// A markup edit stores new bytes and repoints the form, so the PDF behind
	// this URL changes: it must not be cached by the browser.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(previewFile.Data)
}

// MarkFormField handles POST .../forms/{formId}/markup/token.
func (h *DocautoHandler) MarkFormField(w http.ResponseWriter, r *http.Request) {
	projectID, formID, actorID, ok := docautoFormActor(w, r)
	if !ok {
		return
	}
	var req dto.DocautoMarkFieldRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	form, err := h.svc.MarkFormField(r.Context(), projectID, formID, actorID, req.ToEdit())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// UnmarkFormField handles DELETE .../forms/{formId}/markup/token?field_key=.
func (h *DocautoHandler) UnmarkFormField(w http.ResponseWriter, r *http.Request) {
	projectID, formID, actorID, ok := docautoFormActor(w, r)
	if !ok {
		return
	}
	fieldKey := strings.TrimSpace(r.URL.Query().Get("field_key"))
	if fieldKey == "" {
		presenter.Error(w, r, fmt.Errorf("%w: field_key is required", docautodom.ErrInvalidInput))
		return
	}
	form, err := h.svc.UnmarkFormField(r.Context(), projectID, formID, actorID, fieldKey)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// RebindFormField handles POST .../forms/{formId}/markup/rebind.
func (h *DocautoHandler) RebindFormField(w http.ResponseWriter, r *http.Request) {
	projectID, formID, actorID, ok := docautoFormActor(w, r)
	if !ok {
		return
	}
	var req dto.DocautoMarkFieldRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	form, err := h.svc.RebindFormField(r.Context(), projectID, formID, actorID, req.ToEdit())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// MarkFormRepeat handles POST .../forms/{formId}/markup/repeat.
func (h *DocautoHandler) MarkFormRepeat(w http.ResponseWriter, r *http.Request) {
	projectID, formID, actorID, ok := docautoFormActor(w, r)
	if !ok {
		return
	}
	var req dto.DocautoMarkRepeatRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	form, err := h.svc.MarkFormRepeat(r.Context(), projectID, formID, actorID, req.ToEdit())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// UnmarkFormRepeat handles DELETE .../forms/{formId}/markup/repeat?group=.
func (h *DocautoHandler) UnmarkFormRepeat(w http.ResponseWriter, r *http.Request) {
	projectID, formID, actorID, ok := docautoFormActor(w, r)
	if !ok {
		return
	}
	group := strings.TrimSpace(r.URL.Query().Get("group"))
	if group == "" {
		presenter.Error(w, r, fmt.Errorf("%w: group is required", docautodom.ErrInvalidInput))
		return
	}
	form, err := h.svc.UnmarkFormRepeat(r.Context(), projectID, formID, actorID, group)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// BindFormFieldPath handles POST .../forms/{formId}/markup/json.
func (h *DocautoHandler) BindFormFieldPath(w http.ResponseWriter, r *http.Request) {
	projectID, formID, actorID, ok := docautoFormActor(w, r)
	if !ok {
		return
	}
	var req dto.DocautoBindPathRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	form, err := h.svc.BindFormFieldPath(r.Context(), projectID, formID, actorID, req.ToBinding())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// ResetFormMarkup handles POST .../forms/{formId}/markup/reset: the template
// goes back to the bytes the user uploaded.
func (h *DocautoHandler) ResetFormMarkup(w http.ResponseWriter, r *http.Request) {
	projectID, formID, actorID, ok := docautoFormActor(w, r)
	if !ok {
		return
	}
	form, err := h.svc.ResetFormMarkup(r.Context(), projectID, formID, actorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// SuggestFormMarkup handles POST .../forms/{formId}/markup/suggest.
//
// It reports the places the system can work out for itself from the template's
// own text and the field definitions, and writes nothing: the editor shows the
// list and only an apply commits it. It is read-permitted because it is a
// computation over the form, so a viewer can see what the template would get.
func (h *DocautoHandler) SuggestFormMarkup(w http.ResponseWriter, r *http.Request) {
	projectID, formID, ok := docautoFormIDs(w, r)
	if !ok {
		return
	}
	suggestions, err := h.svc.SuggestFormMarkup(r.Context(), projectID, formID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoMarkupSuggestionsFromEntity(suggestions))
}

// ApplyMarkupSuggestions handles POST .../forms/{formId}/markup/suggest/apply:
// the guesses the user accepted become the template, in one stored artifact.
func (h *DocautoHandler) ApplyMarkupSuggestions(w http.ResponseWriter, r *http.Request) {
	projectID, formID, actorID, ok := docautoFormActor(w, r)
	if !ok {
		return
	}
	var req dto.DocautoApplySuggestionsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	form, err := h.svc.ApplyMarkupSuggestions(r.Context(), projectID, formID, actorID, req.FieldKeys)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoFormFromEntity(form))
}

// --- documents -------------------------------------------------------------

// GetDocument handles GET /projects/{projectId}/docauto/documents/{documentId}.
func (h *DocautoHandler) GetDocument(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	documentID, err := parseDocautoID(r, "documentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	doc, err := h.svc.GetDocument(r.Context(), projectID, documentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoDocumentFromEntity(doc))
}

// UpdateDocument handles PATCH /projects/{projectId}/docauto/documents/{documentId}/values.
func (h *DocautoHandler) UpdateDocument(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	documentID, err := parseDocautoID(r, "documentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateDocautoDocumentRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	doc, err := h.svc.UpdateDocumentValues(r.Context(), projectID, documentID, req.Values)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoDocumentFromEntity(doc))
}

// ApproveDocument handles POST /projects/{projectId}/docauto/documents/{documentId}/approve.
func (h *DocautoHandler) ApproveDocument(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	documentID, err := parseDocautoID(r, "documentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.ApproveDocautoDocumentRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	doc, err := h.svc.ApproveDocument(r.Context(), projectID, documentID, actorID, req.Reason)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoDocumentFromEntity(doc))
}

// FillDocument handles POST /projects/{projectId}/docauto/documents/{documentId}/fill.
//
// This is the manual "fill" button of the review screen: a document parsed by
// the block is corrected and approved by a human, who then produces the file
// without re-running the automation.
func (h *DocautoHandler) FillDocument(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	documentID, err := parseDocautoID(r, "documentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	doc, err := h.svc.FillDocument(r.Context(), projectID, documentID, actorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoDocumentFromEntity(doc))
}

// VerifyDocument handles POST /projects/{projectId}/docauto/documents/{documentId}/verify.
//
// It is the review screen's "check" button: the filled file is compared with
// the values the form holds and with the scan the document was parsed from,
// and a протокол разногласий is attached to the task when something disagrees.
func (h *DocautoHandler) VerifyDocument(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	documentID, err := parseDocautoID(r, "documentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	doc, err := h.svc.VerifyDocument(r.Context(), projectID, documentID, actorID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DocautoDocumentFromEntity(doc))
}

// --- helpers ---------------------------------------------------------------

// bindDocautoForm decodes a docauto form request from either a JSON body or a
// multipart body carrying "payload" and (optionally) "template". It writes
// the error response itself and returns ok=false on failure.
func bindDocautoForm(w http.ResponseWriter, r *http.Request, dst any) (dto.DocautoTemplateUpload, bool) {
	var upload dto.DocautoTemplateUpload
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		if !middleware.BindJSON(w, r, dst) {
			return upload, false
		}
		return upload, true
	}

	r.Body = http.MaxBytesReader(w, r.Body, docautoFormBodyLimit)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		presenter.Error(w, r, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err))
		return upload, false
	}
	payload := r.FormValue("payload")
	if strings.TrimSpace(payload) == "" {
		payload = multipartPartBody(r, "payload")
	}
	if strings.TrimSpace(payload) == "" {
		presenter.Error(w, r, fmt.Errorf("%w: the payload part is empty", docautodom.ErrInvalidInput))
		return upload, false
	}
	if err := json.Unmarshal([]byte(payload), dst); err != nil {
		presenter.Error(w, r, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err))
		return upload, false
	}

	file, header, err := r.FormFile("template")
	switch {
	case errors.Is(err, http.ErrMissingFile):
		return upload, true
	case err != nil:
		presenter.Error(w, r, fmt.Errorf("%w: %v", docautodom.ErrInvalidInput, err))
		return upload, false
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, docautoTemplateMaxBytes+1))
	if err != nil {
		presenter.Error(w, r, fmt.Errorf("%w: read template: %v", docautodom.ErrInvalidInput, err))
		return upload, false
	}
	if len(data) > docautoTemplateMaxBytes {
		presenter.Error(w, r, apierr.New(apierr.CodePayloadTooLarge,
			fmt.Sprintf("the template exceeds %d bytes", docautoTemplateMaxBytes)))
		return upload, false
	}
	upload = dto.DocautoTemplateUpload{
		FileName:    header.Filename,
		ContentType: header.Header.Get("Content-Type"),
		Data:        data,
	}
	return upload, true
}

// multipartPartBody returns a part that arrived as a file rather than as a
// form field. A browser gives a nameless Blob the filename "blob", and Go
// sorts any part carrying a filename into the file set, where FormValue never
// looks — so a payload sent as a Blob has to be read this way. Empty means the
// part is not there at all.
func multipartPartBody(r *http.Request, name string) string {
	file, _, err := r.FormFile(name)
	if err != nil {
		return ""
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, docautoFormBodyLimit))
	if err != nil {
		return ""
	}
	return string(data)
}

// parseDocautoID reads a UUID path parameter of the docauto routes.
func parseDocautoID(r *http.Request, param string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, param))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid "+param)
	}
	return id, nil
}

// docautoFormIDs reads the project and form ids of a form route, writing the
// error response itself.
func docautoFormIDs(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, bool) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, uuid.Nil, false
	}
	formID, err := parseDocautoID(r, "formId")
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, uuid.Nil, false
	}
	return projectID, formID, true
}

// docautoFormActor additionally reads the acting account, which markup edits
// record on the artifacts they store.
func docautoFormActor(w http.ResponseWriter, r *http.Request) (uuid.UUID, uuid.UUID, uuid.UUID, bool) {
	projectID, formID, ok := docautoFormIDs(w, r)
	if !ok {
		return uuid.Nil, uuid.Nil, uuid.Nil, false
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return uuid.Nil, uuid.Nil, uuid.Nil, false
	}
	return projectID, formID, actorID, true
}
