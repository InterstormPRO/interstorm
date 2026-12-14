package handler

import (
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
	"github.com/InterstormPRO/interstorm/services/api/internal/ingest"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// KnowledgeHandler serves the workspace knowledge-base management API and the
// per-agent bindings the "Знания и данные" section of the agent settings
// edits (phase 4, task 4.5).
//
// Management is admin territory: the router gates the writes on
// settings:write, the same root-equivalent tier as the embedding provider,
// because a base is shared by every agent bound to it. Reads are open to any
// signed-in member instead — the binding checkboxes are drawn from the same
// list, and deciding which base an agent may search takes agents:write on
// that agent, which is the permission the binding routes already require.
//
// The /projects/{projectId}/knowledge-bases routes let a project admin manage
// its own bases under connections:write. They list the workspace-wide rows
// too, but only the project's own can be changed; the ownership check itself
// lives in projectBase. Sync and reconcile stay workspace-admin only.
type KnowledgeHandler struct {
	svc knowledgedom.Service
}

// NewKnowledgeHandler returns a handler wired to the knowledge service.
func NewKnowledgeHandler(svc knowledgedom.Service) *KnowledgeHandler {
	return &KnowledgeHandler{svc: svc}
}

// List handles GET /knowledge-bases.
func (h *KnowledgeHandler) List(w http.ResponseWriter, r *http.Request) {
	bases, err := h.svc.List(r.Context(), knowledgedom.KnowledgeBaseFilter{
		Query: r.URL.Query().Get("q"),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeBasesResponse{Items: dto.KnowledgeBasesFromEntities(bases)})
}

// Get handles GET /knowledge-bases/{kbId}.
func (h *KnowledgeHandler) Get(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	kb, err := h.svc.Get(r.Context(), kbID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeBaseFromEntity(kb))
}

// Create handles POST /knowledge-bases.
//
// A workspace base has no owner: the customer's requirement is that the
// workspace holds them and the agent opts in through a binding, so
// owner_project_id stays nil and the name is unique across the workspace.
// The project route sets the owner instead.
func (h *KnowledgeHandler) Create(w http.ResponseWriter, r *http.Request) {
	h.create(w, r, nil)
}

// ProjectList handles GET /projects/{projectId}/knowledge-bases: the
// workspace-wide bases and the project's own.
func (h *KnowledgeHandler) ProjectList(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	bases, err := h.svc.List(r.Context(), knowledgedom.KnowledgeBaseFilter{
		OwnerProjectID: &projectID,
		Query:          r.URL.Query().Get("q"),
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeBasesResponse{Items: dto.KnowledgeBasesFromEntities(bases)})
}

// ProjectGet handles GET /projects/{projectId}/knowledge-bases/{kbId}.
func (h *KnowledgeHandler) ProjectGet(w http.ResponseWriter, r *http.Request) {
	if !h.projectBase(w, r, false) {
		return
	}
	h.Get(w, r)
}

// ProjectCreate handles POST /projects/{projectId}/knowledge-bases: the new
// base belongs to the project.
func (h *KnowledgeHandler) ProjectCreate(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.create(w, r, &projectID)
}

// ProjectUpdate handles PATCH /projects/{projectId}/knowledge-bases/{kbId}.
func (h *KnowledgeHandler) ProjectUpdate(w http.ResponseWriter, r *http.Request) {
	if !h.projectBase(w, r, true) {
		return
	}
	h.Update(w, r)
}

// ProjectDelete handles DELETE /projects/{projectId}/knowledge-bases/{kbId}.
func (h *KnowledgeHandler) ProjectDelete(w http.ResponseWriter, r *http.Request) {
	if !h.projectBase(w, r, true) {
		return
	}
	h.Delete(w, r)
}

// ProjectListDocuments handles
// GET /projects/{projectId}/knowledge-bases/{kbId}/documents.
func (h *KnowledgeHandler) ProjectListDocuments(w http.ResponseWriter, r *http.Request) {
	if !h.projectBase(w, r, false) {
		return
	}
	h.ListDocuments(w, r)
}

// ProjectUploadDocument handles
// POST /projects/{projectId}/knowledge-bases/{kbId}/documents.
func (h *KnowledgeHandler) ProjectUploadDocument(w http.ResponseWriter, r *http.Request) {
	if !h.projectBase(w, r, true) {
		return
	}
	h.UploadDocument(w, r)
}

// ProjectReprocessDocument handles
// POST /projects/{projectId}/knowledge-bases/{kbId}/documents/{docId}/reprocess.
func (h *KnowledgeHandler) ProjectReprocessDocument(w http.ResponseWriter, r *http.Request) {
	if !h.projectBase(w, r, true) {
		return
	}
	h.ReprocessDocument(w, r)
}

// ProjectDeleteDocument handles
// DELETE /projects/{projectId}/knowledge-bases/{kbId}/documents/{docId}.
func (h *KnowledgeHandler) ProjectDeleteDocument(w http.ResponseWriter, r *http.Request) {
	if !h.projectBase(w, r, true) {
		return
	}
	h.DeleteDocument(w, r)
}

// ProjectAddSource handles POST /projects/{projectId}/knowledge-bases/{kbId}/sources.
func (h *KnowledgeHandler) ProjectAddSource(w http.ResponseWriter, r *http.Request) {
	if !h.projectBase(w, r, true) {
		return
	}
	h.AddSource(w, r)
}

// create is the shared body of the workspace and project create routes;
// ownerProjectID nil keeps the base workspace-wide.
func (h *KnowledgeHandler) create(w http.ResponseWriter, r *http.Request, ownerProjectID *uuid.UUID) {
	var req dto.CreateKnowledgeBaseRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	creatorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	kb, err := h.svc.Create(r.Context(), knowledgedom.CreateKnowledgeBaseInput{
		Name:           req.Name,
		Description:    req.Description,
		OwnerProjectID: ownerProjectID,
		ChunkSize:      req.ChunkSize,
		ChunkOverlap:   req.ChunkOverlap,
		CreatedBy:      &creatorID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.KnowledgeBaseFromEntity(kb))
}

// projectBase checks the project's right to the base in the path: a
// workspace-wide base can be read, only the project's own can be changed.
// Another project's base answers 404, so a project cannot learn that its id
// exists.
func (h *KnowledgeHandler) projectBase(w http.ResponseWriter, r *http.Request, write bool) bool {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	kb, err := h.svc.Get(r.Context(), kbID)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	if kb.OwnerProjectID == nil && !write {
		return true
	}
	if kb.OwnerProjectID == nil || *kb.OwnerProjectID != projectID {
		presenter.Error(w, r, knowledgedom.ErrNotFound)
		return false
	}
	return true
}

// Update handles PATCH /knowledge-bases/{kbId}.
func (h *KnowledgeHandler) Update(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateKnowledgeBaseRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	kb, err := h.svc.Update(r.Context(), kbID, knowledgedom.UpdateKnowledgeBaseInput{
		Name:         req.Name,
		Description:  req.Description,
		ChunkSize:    req.ChunkSize,
		ChunkOverlap: req.ChunkOverlap,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeBaseFromEntity(kb))
}

// Delete handles DELETE /knowledge-bases/{kbId}. Documents, chunks and
// bindings go with it (ON DELETE CASCADE).
func (h *KnowledgeHandler) Delete(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.Delete(r.Context(), kbID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// ListDocuments handles GET /knowledge-bases/{kbId}/documents.
func (h *KnowledgeHandler) ListDocuments(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	docs, err := h.svc.ListDocuments(r.Context(), kbID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeDocumentsResponse{Items: dto.KnowledgeDocumentsFromEntities(docs)})
}

// UploadDocument handles POST /knowledge-bases/{kbId}/documents as a
// multipart request with a "file" field.
//
// The file goes through the same pipeline the worker reads from, so the
// browser and an MCP client cannot end up with two ingestion rules: empty,
// oversized, unsupported and already-present files are all judged there.
func (h *KnowledgeHandler) UploadDocument(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	// Cap the request before it is buffered: the parser's own limit is a hard
	// answer, so there is no point reading far past it to say "too large".
	r.Body = http.MaxBytesReader(w, r.Body, ingest.MaxInputBytes+(1<<20))
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, apierr.New(apierr.CodeKnowledgeFileTooLarge,
				"the file is larger than the knowledge base accepts"))
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, `a multipart "file" field is required`))
		return
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, ingest.MaxInputBytes+1))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, apierr.New(apierr.CodeKnowledgeFileTooLarge,
				"the file is larger than the knowledge base accepts"))
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "the uploaded file could not be read"))
		return
	}

	uploaderID, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	doc, queued, err := h.svc.UploadDocument(r.Context(), knowledgedom.UploadDocumentInput{
		KBID:        kbID,
		FileName:    header.Filename,
		ContentType: header.Header.Get("Content-Type"),
		Data:        data,
		AddedBy:     &uploaderID,
	})
	if err != nil {
		writeKnowledgeError(w, r, err)
		return
	}
	presenter.Created(w, r, dto.KnowledgeUploadResponse{
		Document: dto.KnowledgeDocumentFromEntity(doc),
		Queued:   queued,
	})
}

// ReprocessDocument handles POST /knowledge-bases/{kbId}/documents/{docId}/reprocess.
func (h *KnowledgeHandler) ReprocessDocument(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	docID, err := parseKnowledgeDocumentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	doc, err := h.svc.ReprocessDocument(r.Context(), kbID, docID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeDocumentFromEntity(doc))
}

// DeleteDocument handles DELETE /knowledge-bases/{kbId}/documents/{docId}.
func (h *KnowledgeHandler) DeleteDocument(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	docID, err := parseKnowledgeDocumentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteDocument(r.Context(), kbID, docID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// ListBindings handles GET on both agent paths (global /agents/{agentId} and
// project /projects/{projectId}/agents/{agentId}) — the path parameter is the
// same, and the router has already authorized the caller for that agent.
func (h *KnowledgeHandler) ListBindings(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseAgentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	bindings, err := h.svc.Bindings(r.Context(), agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeBindingsResponse{Items: dto.KnowledgeBindingsFromEntities(bindings)})
}

// SetBindings handles PUT on both agent paths: the body's kb_ids become the
// agent's exact binding set.
func (h *KnowledgeHandler) SetBindings(w http.ResponseWriter, r *http.Request) {
	agentID, err := parseAgentID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SetKnowledgeBindingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	// On the project route every id must be the project's own or
	// workspace-wide; another project's base answers 404.
	if projectID := optionalProjectID(r); projectID != nil {
		for _, id := range req.KBIDs {
			base, err := h.svc.Get(r.Context(), id)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			if base.OwnerProjectID != nil && *base.OwnerProjectID != *projectID {
				presenter.Error(w, r, knowledgedom.ErrNotFound)
				return
			}
		}
	}
	bindings, err := h.svc.SetBindings(r.Context(), agentID, req.KBIDs)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeBindingsResponse{Items: dto.KnowledgeBindingsFromEntities(bindings)})
}

// SaveSyncSettings handles PUT /knowledge-bases/{kbId}/sync — the base's
// project mirror switch (task 4.6). The project is validated against the main
// database before it is stored, so a dialog cannot leave a base pointing at a
// project that was deleted a moment ago.
func (h *KnowledgeHandler) SaveSyncSettings(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.SyncKnowledgeBaseRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	kb, err := h.svc.SaveSyncSettings(r.Context(), kbID, knowledgedom.SyncSettingsInput{
		ProjectID:       req.ProjectID,
		SyncProjectDocs: req.SyncProjectDocs,
	})
	if err != nil {
		writeKnowledgeError(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeBaseFromEntity(kb))
}

// AddSource handles POST /knowledge-bases/{kbId}/sources: fetch a page and
// keep its text in the base. The fetch is synchronous — the caller learns now
// whether the link is readable — while chunking and embedding stay on the
// ingest worker like every other source.
func (h *KnowledgeHandler) AddSource(w http.ResponseWriter, r *http.Request) {
	kbID, err := parseKnowledgeBaseID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.AddKnowledgeSourceRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	addedBy, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	doc, queued, err := h.svc.AddLink(r.Context(), kbID, req.URL, &addedBy)
	if err != nil {
		writeKnowledgeError(w, r, err)
		return
	}
	presenter.Created(w, r, dto.KnowledgeUploadResponse{
		Document: dto.KnowledgeDocumentFromEntity(doc),
		Queued:   queued,
	})
}

// SyncReport handles GET /knowledge-sync/report: the last reconcile pass, or
// null when none has run yet.
func (h *KnowledgeHandler) SyncReport(w http.ResponseWriter, r *http.Request) {
	run, err := h.svc.SyncReport(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.KnowledgeSyncReportResponse{Run: dto.KnowledgeReconcileRunFromEntity(run)})
}

// RunReconcile handles POST /knowledge-sync/reconcile: one pass now, for an
// administrator who does not want to wait for the periodic one.
func (h *KnowledgeHandler) RunReconcile(w http.ResponseWriter, r *http.Request) {
	run, err := h.svc.RunReconcile(r.Context())
	if err != nil && run == nil {
		presenter.Error(w, r, err)
		return
	}
	// A pass that ran but reported a failed step still answered the question
	// the caller asked; the report says so in its status and error fields.
	presenter.OK(w, r, dto.KnowledgeReconcileRunFromEntity(run))
}

// writeKnowledgeError maps the ingestion pipeline's sentinels, which are not
// domain errors and so have no presenter mapping of their own.
func writeKnowledgeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ingest.ErrTooLarge):
		presenter.Error(w, r, apierr.New(apierr.CodeKnowledgeFileTooLarge, err.Error()))
	case errors.Is(err, ingest.ErrUnsupported):
		presenter.Error(w, r, apierr.New(apierr.CodeKnowledgeFileUnsupported, err.Error()))
	case errors.Is(err, ingest.ErrNoText):
		presenter.Error(w, r, apierr.New(apierr.CodeKnowledgeFileEmpty, err.Error()))
	default:
		presenter.Error(w, r, err)
	}
}

// parseKnowledgeBaseID reads {kbId} from the path.
func parseKnowledgeBaseID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "kbId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid knowledge base id")
	}
	return id, nil
}

// parseKnowledgeDocumentID reads {docId} from the path.
func parseKnowledgeDocumentID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "docId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid document id")
	}
	return id, nil
}

// parseAgentID reads {agentId} from the path. Both the global and the project
// agent routes name it the same way, so one helper serves both.
func parseAgentID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "agentId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid agent id")
	}
	return id, nil
}
