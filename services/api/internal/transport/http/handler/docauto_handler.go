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

	"github.com/Paca-AI/api/internal/apierr"
	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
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

// parseDocautoID reads a UUID path parameter of the docauto routes.
func parseDocautoID(r *http.Request, param string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, param))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid "+param)
	}
	return id, nil
}
