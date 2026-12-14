package handler

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// DriveHandler serves the cloud-drive connector: the workspace or project
// connectors, the member's own accounts, the OAuth consent round trip and the
// folder browser the automation node panel's folder picker reads.
//
// Reading is open to any signed-in member — the node panel draws its connector
// choice from the list — while every write takes settings:write on the
// workspace routes and connections:write on the project ones, exactly like the
// SQL and 1C connectors. The member's own accounts are the exception: they
// belong to the caller, so no workspace permission gates them.
type DriveHandler struct {
	svc drivedom.Service
}

// NewDriveHandler returns a handler wired to the drive service.
func NewDriveHandler(svc drivedom.Service) *DriveHandler {
	return &DriveHandler{svc: svc}
}

// List handles GET /drive/connections.
func (h *DriveHandler) List(w http.ResponseWriter, r *http.Request) {
	connections, err := h.svc.List(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveConnectionsResponse{Items: dto.DriveConnectionsFromEntities(connections)})
}

// ProjectList handles GET /projects/{projectId}/drive-connections: the
// workspace-wide connectors and the project's own.
func (h *DriveHandler) ProjectList(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	connections, err := h.svc.ListForProject(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveConnectionsResponse{Items: dto.DriveConnectionsFromEntities(connections)})
}

// Get handles GET /drive/connections/{connectionId}.
func (h *DriveHandler) Get(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseDriveConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	connection, err := h.svc.Get(r.Context(), connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveConnectionFromEntity(connection))
}

// ProjectGet handles GET /projects/{projectId}/drive-connections/{connectionId}.
func (h *DriveHandler) ProjectGet(w http.ResponseWriter, r *http.Request) {
	if !h.projectConnection(w, r, false) {
		return
	}
	h.Get(w, r)
}

// Create handles POST /drive/connections.
func (h *DriveHandler) Create(w http.ResponseWriter, r *http.Request) {
	h.create(w, r, nil)
}

// ProjectCreate handles POST /projects/{projectId}/drive-connections.
func (h *DriveHandler) ProjectCreate(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.create(w, r, &projectID)
}

func (h *DriveHandler) create(w http.ResponseWriter, r *http.Request, projectID *uuid.UUID) {
	var req dto.CreateDriveConnectionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	creatorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	connection, err := h.svc.Create(r.Context(), drivedom.CreateInput{
		ProjectID:      projectID,
		Provider:       drivedom.Provider(req.Provider),
		Name:           req.Name,
		CredentialKind: drivedom.CredentialKind(req.CredentialKind),
		Credential:     req.Credential,
		CreatedBy:      &creatorID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.DriveConnectionFromEntity(connection))
}

// Update handles PATCH /drive/connections/{connectionId}.
func (h *DriveHandler) Update(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseDriveConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var req dto.UpdateDriveConnectionRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	connection, err := h.svc.Update(r.Context(), connectionID, drivedom.UpdateInput{
		Name:       req.Name,
		Credential: req.Credential,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveConnectionFromEntity(connection))
}

// ProjectUpdate handles PATCH /projects/{projectId}/drive-connections/{connectionId}.
func (h *DriveHandler) ProjectUpdate(w http.ResponseWriter, r *http.Request) {
	if !h.projectConnection(w, r, true) {
		return
	}
	h.Update(w, r)
}

// Delete handles DELETE /drive/connections/{connectionId}.
func (h *DriveHandler) Delete(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseDriveConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.Delete(r.Context(), connectionID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// ProjectDelete handles DELETE /projects/{projectId}/drive-connections/{connectionId}.
func (h *DriveHandler) ProjectDelete(w http.ResponseWriter, r *http.Request) {
	if !h.projectConnection(w, r, true) {
		return
	}
	h.Delete(w, r)
}

// Test handles POST /drive/connections/{connectionId}/test.
func (h *DriveHandler) Test(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseDriveConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	result, err := h.svc.Test(r.Context(), connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveConnectionTestFromDomain(result))
}

// ProjectTest handles POST /projects/{projectId}/drive-connections/{connectionId}/test.
func (h *DriveHandler) ProjectTest(w http.ResponseWriter, r *http.Request) {
	if !h.projectConnection(w, r, false) {
		return
	}
	h.Test(w, r)
}

// StartConnectionOAuth handles POST /drive/connections/{connectionId}/oauth:
// the consent link an administrator follows once to fill the connector's
// credential.
func (h *DriveHandler) StartConnectionOAuth(w http.ResponseWriter, r *http.Request) {
	connectionID, err := parseDriveConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	start, err := h.svc.StartConnectionOAuth(r.Context(), connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveOAuthStartFromDomain(start))
}

// ProjectStartConnectionOAuth handles the project-scoped sibling.
func (h *DriveHandler) ProjectStartConnectionOAuth(w http.ResponseWriter, r *http.Request) {
	if !h.projectConnection(w, r, true) {
		return
	}
	h.StartConnectionOAuth(w, r)
}

// ListAccounts handles GET /drive/accounts: the caller's own accounts.
func (h *DriveHandler) ListAccounts(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	accounts, err := h.svc.ListAccounts(r.Context(), userID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveAccountsResponse{Items: dto.DriveAccountsFromEntities(accounts)})
}

// ConnectAccount handles POST /drive/accounts: a pasted token becomes the
// caller's account.
func (h *DriveHandler) ConnectAccount(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.ConnectDriveAccountRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	account, err := h.svc.ConnectAccount(r.Context(), userID, req.Name, req.Token)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.DriveAccountFromEntity(account))
}

// DeleteAccount handles DELETE /drive/accounts/{accountId}.
func (h *DriveHandler) DeleteAccount(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	accountID, err := uuid.Parse(chi.URLParam(r, "accountId"))
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid drive account id"))
		return
	}
	if err := h.svc.DeleteAccount(r.Context(), userID, accountID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// StartAccountOAuth handles POST /drive/accounts/oauth: the consent link for a
// new member account.
func (h *DriveHandler) StartAccountOAuth(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.StartDriveOAuthRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	start, err := h.svc.StartOAuth(r.Context(), userID, req.Name)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveOAuthStartFromDomain(start))
}

// FinishOAuth handles POST /drive/oauth/finish: the browser page the provider
// redirected to hands the two callback parameters here, and the signed state
// says which row the credential belongs to. It needs no permission beyond
// being signed in — the state itself is the authorization.
func (h *DriveHandler) FinishOAuth(w http.ResponseWriter, r *http.Request) {
	var req dto.FinishDriveOAuthRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.FinishOAuth(r.Context(), req.State, req.Code)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveOAuthResultFromDomain(result))
}

// Browse handles GET /drive/browse.
func (h *DriveHandler) Browse(w http.ResponseWriter, r *http.Request) {
	h.browse(w, r, nil)
}

// ProjectBrowse handles GET /projects/{projectId}/drive/browse: the same
// listing, with a project connector checked for belonging to that project.
func (h *DriveHandler) ProjectBrowse(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.browse(w, r, &projectID)
}

func (h *DriveHandler) browse(w http.ResponseWriter, r *http.Request, projectID *uuid.UUID) {
	userID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	access, err := driveAccessFromQuery(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// A project screen may pick a workspace connector or one the project
	// owns; another project's connector answers 404, so the panel cannot
	// learn that its id exists.
	if projectID != nil && access.Mode == drivedom.AccessConnection && access.ConnectionID != nil {
		connection, err := h.svc.Get(r.Context(), *access.ConnectionID)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		if connection.ProjectID != nil && *connection.ProjectID != *projectID {
			presenter.Error(w, r, drivedom.ErrNotFound)
			return
		}
	}
	entries, err := h.svc.Browse(r.Context(), userID, access, r.URL.Query().Get("path"))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.DriveEntriesResponse{Items: dto.DriveEntriesFromEntities(entries)})
}

// projectConnection checks the project's right to the connector in the path:
// a workspace-wide row can be read and tested, only the project's own can be
// changed or deleted. Another project's connector answers 404, so a project
// cannot learn that its id exists.
func (h *DriveHandler) projectConnection(w http.ResponseWriter, r *http.Request, write bool) bool {
	connectionID, err := parseDriveConnectionID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	connection, err := h.svc.Get(r.Context(), connectionID)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	if connection.ProjectID == nil && !write {
		return true
	}
	if connection.ProjectID == nil || *connection.ProjectID != projectID {
		presenter.Error(w, r, drivedom.ErrNotFound)
		return false
	}
	return true
}

// parseDriveConnectionID reads {connectionId} from the path.
func parseDriveConnectionID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "connectionId"))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, "invalid drive connection id")
	}
	return id, nil
}

// driveAccessFromQuery reads the node's access choice off a browse request.
// The three shapes mirror the node panel's "Доступ" selector, so the browser
// asks with exactly what the node will later be saved with.
func driveAccessFromQuery(r *http.Request) (drivedom.Access, error) {
	query := r.URL.Query()
	access := drivedom.Access{
		Mode:      drivedom.AccessMode(strings.TrimSpace(query.Get("access_mode"))),
		PublicKey: strings.TrimSpace(query.Get("public_key")),
	}
	if access.Mode == "" {
		access.Mode = drivedom.AccessPublic
	}
	if !access.Mode.Valid() {
		return drivedom.Access{}, drivedom.ErrAccessInvalid
	}
	if raw := strings.TrimSpace(query.Get("connection_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return drivedom.Access{}, apierr.New(apierr.CodeBadRequest, "invalid drive connection id")
		}
		access.ConnectionID = &id
	}
	if raw := strings.TrimSpace(query.Get("account_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return drivedom.Access{}, apierr.New(apierr.CodeBadRequest, "invalid drive account id")
		}
		access.UserAccountID = &id
	}
	return access, nil
}
