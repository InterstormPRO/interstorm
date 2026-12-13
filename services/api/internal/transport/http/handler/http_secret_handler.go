package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// HttpSecretHandler serves the named secret values an outbound automation block
// references instead of embedding.
//
// Nothing in this handler returns a secret. Create and Update take one in,
// List/Get report the label and the reference string, and the value can only be
// replaced or deleted. That is the whole point of moving it out of
// automation_nodes.config: the node config round-trips through the builder, so
// whatever lives there is readable by everyone with workflows:read.
//
// The /projects/{projectId}/http-secrets routes are what the automation builder
// and a project admin use, gated by connections:read/write exactly like the SQL,
// 1C and drive connector routes. The workspace routes mirror them under
// settings:write for writes, with reads open to any signed-in member so a
// project's picker can list the shared rows.
type HttpSecretHandler struct {
	svc httpsecretdom.Service
}

// NewHttpSecretHandler returns a handler wired to the secret-value service.
func NewHttpSecretHandler(svc httpsecretdom.Service) *HttpSecretHandler {
	return &HttpSecretHandler{svc: svc}
}

// List handles GET /http-secrets.
func (h *HttpSecretHandler) List(w http.ResponseWriter, r *http.Request) {
	values, err := h.svc.List(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.HttpSecretsResponse{Items: dto.HttpSecretsFromEntities(values)})
}

// Get handles GET /http-secrets/{secretId}.
func (h *HttpSecretHandler) Get(w http.ResponseWriter, r *http.Request) {
	secretID, err := parseHttpSecretID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	value, err := h.svc.Get(r.Context(), secretID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.HttpSecretFromEntity(value))
}

// Create handles POST /http-secrets: a workspace-wide secret.
func (h *HttpSecretHandler) Create(w http.ResponseWriter, r *http.Request) {
	h.create(w, r, nil)
}

// Update handles PATCH /http-secrets/{secretId}.
func (h *HttpSecretHandler) Update(w http.ResponseWriter, r *http.Request) {
	secretID, err := parseHttpSecretID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateHttpSecretRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	value, err := h.svc.Update(r.Context(), secretID, httpsecretdom.UpdateInput{
		Name:  req.Name,
		Value: req.Value,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.HttpSecretFromEntity(value))
}

// Delete handles DELETE /http-secrets/{secretId}. A node left referencing the
// deleted secret fails its own step with "not found", which is the actionable
// state; the automation itself is not modified.
func (h *HttpSecretHandler) Delete(w http.ResponseWriter, r *http.Request) {
	secretID, err := parseHttpSecretID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.Delete(r.Context(), secretID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// --- project-scoped routes --------------------------------------------------

// ProjectList handles GET /projects/{projectId}/http-secrets: the workspace
// secrets and the project's own. This is what the node panel's picker reads.
func (h *HttpSecretHandler) ProjectList(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	values, err := h.svc.ListForProject(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.HttpSecretsResponse{Items: dto.HttpSecretsFromEntities(values)})
}

// ProjectGet handles GET /projects/{projectId}/http-secrets/{secretId}.
func (h *HttpSecretHandler) ProjectGet(w http.ResponseWriter, r *http.Request) {
	if !h.projectSecret(w, r, false) {
		return
	}
	h.Get(w, r)
}

// ProjectCreate handles POST /projects/{projectId}/http-secrets: the new secret
// belongs to the project.
func (h *HttpSecretHandler) ProjectCreate(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.create(w, r, &projectID)
}

// ProjectUpdate handles PATCH /projects/{projectId}/http-secrets/{secretId}.
func (h *HttpSecretHandler) ProjectUpdate(w http.ResponseWriter, r *http.Request) {
	if !h.projectSecret(w, r, true) {
		return
	}
	h.Update(w, r)
}

// ProjectDelete handles DELETE /projects/{projectId}/http-secrets/{secretId}.
func (h *HttpSecretHandler) ProjectDelete(w http.ResponseWriter, r *http.Request) {
	if !h.projectSecret(w, r, true) {
		return
	}
	h.Delete(w, r)
}

// --- shared bodies ----------------------------------------------------------

// create is the body of both create routes; a nil projectID keeps the secret
// workspace-wide.
func (h *HttpSecretHandler) create(w http.ResponseWriter, r *http.Request, projectID *uuid.UUID) {
	var req dto.CreateHttpSecretRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	creatorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	value, err := h.svc.Create(r.Context(), httpsecretdom.CreateInput{
		ProjectID: projectID,
		Name:      req.Name,
		Value:     req.Value,
		CreatedBy: &creatorID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.HttpSecretFromEntity(value))
}

// projectSecret checks the project's right to the secret in the path: a
// workspace-wide row can be read, only the project's own can be changed or
// deleted. Another project's secret answers 404, so one project cannot learn
// that another's id exists.
func (h *HttpSecretHandler) projectSecret(w http.ResponseWriter, r *http.Request, write bool) bool {
	secretID, err := parseHttpSecretID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	value, err := h.svc.Get(r.Context(), secretID)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	if value.ProjectID == nil && !write {
		return true
	}
	if value.ProjectID == nil || *value.ProjectID != projectID {
		presenter.Error(w, r, httpsecretdom.ErrNotFound)
		return false
	}
	return true
}

func parseHttpSecretID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "secretId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid secret id")
	}
	return id, nil
}
