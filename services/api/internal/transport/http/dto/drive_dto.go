package dto

import (
	"time"

	"github.com/google/uuid"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
)

// DriveConnectionResponse is one project- or workspace-owned drive account in
// the "Данные" screen. The credential is never part of it: HasCredential tells
// the form whether one is stored, and only a new value replaces the old one.
type DriveConnectionResponse struct {
	ID uuid.UUID `json:"id"`
	// ProjectID is the owning project; nil means workspace-wide, which a
	// project-scoped screen shows read-only.
	ProjectID      *uuid.UUID `json:"project_id"`
	Provider       string     `json:"provider"`
	Name           string     `json:"name"`
	CredentialKind string     `json:"credential_kind"`
	// HasCredential is false while an oauth connector waits for its consent
	// round trip, which the panel shows as "нужно войти".
	HasCredential bool `json:"has_credential"`
	// AccountLogin is the provider's label for the account, e.g.
	// "ivan.petrov"; empty until the credential was verified once.
	AccountLogin   string     `json:"account_login"`
	TokenExpiresAt *time.Time `json:"token_expires_at"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// DriveConnectionsResponse is the connector list.
type DriveConnectionsResponse struct {
	Items []DriveConnectionResponse `json:"items"`
}

// DriveAccountResponse is one member's own drive account ("Мой Яндекс").
type DriveAccountResponse struct {
	ID             uuid.UUID  `json:"id"`
	Provider       string     `json:"provider"`
	Name           string     `json:"name"`
	CredentialKind string     `json:"credential_kind"`
	HasCredential  bool       `json:"has_credential"`
	AccountLogin   string     `json:"account_login"`
	TokenExpiresAt *time.Time `json:"token_expires_at"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// DriveAccountsResponse is the caller's account list.
type DriveAccountsResponse struct {
	Items []DriveAccountResponse `json:"items"`
}

// CreateDriveConnectionRequest is the body of POST /drive/connections. An
// oauth connector is created without a credential and becomes usable after
// the consent round trip; a token connector carries the pasted token.
type CreateDriveConnectionRequest struct {
	Name           string `json:"name"`
	Provider       string `json:"provider"`
	CredentialKind string `json:"credential_kind"`
	Credential     string `json:"credential"`
}

// UpdateDriveConnectionRequest is a partial update: nil fields are left alone.
type UpdateDriveConnectionRequest struct {
	Name       *string `json:"name"`
	Credential *string `json:"credential"`
}

// DriveConnectionTestResponse is the answer to "проверить". A credential the
// provider refused is a 200 with ok=false and the provider's message, so the
// form can show the diagnostic instead of a generic error toast.
type DriveConnectionTestResponse struct {
	OK           bool   `json:"ok"`
	AccountLogin string `json:"account_login"`
	Error        string `json:"error,omitempty"`
}

// ConnectDriveAccountRequest stores a pasted token as the caller's own
// account. An empty name takes the provider's login.
type ConnectDriveAccountRequest struct {
	Name  string `json:"name"`
	Token string `json:"token"`
}

// StartDriveOAuthRequest asks for a consent link: a new member account when
// Name is set, the connector in the path when it is called on one.
type StartDriveOAuthRequest struct {
	Name string `json:"name"`
}

// DriveOAuthStartResponse is where the browser has to go to grant read access.
// State is handed back by the provider and is what the finish call carries.
type DriveOAuthStartResponse struct {
	URL   string `json:"url"`
	State string `json:"state"`
}

// FinishDriveOAuthRequest is the body of POST /drive/oauth/finish: the two
// parameters the provider appended to the registered redirect URL.
type FinishDriveOAuthRequest struct {
	State string `json:"state"`
	Code  string `json:"code"`
}

// DriveOAuthResultResponse says which row the consent round trip filled in.
type DriveOAuthResultResponse struct {
	AccountID    *uuid.UUID `json:"account_id,omitempty"`
	ConnectionID *uuid.UUID `json:"connection_id,omitempty"`
	AccountLogin string     `json:"account_login"`
}

// DriveEntryResponse is one folder or file of a listing, for the folder picker.
type DriveEntryResponse struct {
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	IsDir    bool      `json:"is_dir"`
	Checksum string    `json:"checksum"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// DriveEntriesResponse is one folder's contents.
type DriveEntriesResponse struct {
	Items []DriveEntryResponse `json:"items"`
}

// DriveConnectionFromEntity maps one connector to its response.
func DriveConnectionFromEntity(c *drivedom.Connection) DriveConnectionResponse {
	return DriveConnectionResponse{
		ID:             c.ID,
		ProjectID:      c.ProjectID,
		Provider:       string(c.Provider),
		Name:           c.Name,
		CredentialKind: string(c.CredentialKind),
		HasCredential:  c.HasCredential,
		AccountLogin:   c.AccountLogin,
		TokenExpiresAt: c.TokenExpiresAt,
		Status:         string(c.Status),
		CreatedAt:      c.CreatedAt,
		UpdatedAt:      c.UpdatedAt,
	}
}

// DriveConnectionsFromEntities maps a connector list.
func DriveConnectionsFromEntities(connections []*drivedom.Connection) []DriveConnectionResponse {
	out := make([]DriveConnectionResponse, 0, len(connections))
	for _, c := range connections {
		out = append(out, DriveConnectionFromEntity(c))
	}
	return out
}

// DriveAccountFromEntity maps one member account to its response.
func DriveAccountFromEntity(a *drivedom.UserAccount) DriveAccountResponse {
	return DriveAccountResponse{
		ID:             a.ID,
		Provider:       string(a.Provider),
		Name:           a.Name,
		CredentialKind: string(a.CredentialKind),
		HasCredential:  a.HasCredential,
		AccountLogin:   a.AccountLogin,
		TokenExpiresAt: a.TokenExpiresAt,
		Status:         string(a.Status),
		CreatedAt:      a.CreatedAt,
		UpdatedAt:      a.UpdatedAt,
	}
}

// DriveAccountsFromEntities maps an account list.
func DriveAccountsFromEntities(accounts []*drivedom.UserAccount) []DriveAccountResponse {
	out := make([]DriveAccountResponse, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, DriveAccountFromEntity(a))
	}
	return out
}

// DriveConnectionTestFromDomain maps a probe result.
func DriveConnectionTestFromDomain(res *drivedom.TestResult) DriveConnectionTestResponse {
	if res == nil {
		return DriveConnectionTestResponse{}
	}
	return DriveConnectionTestResponse{OK: res.OK, AccountLogin: res.AccountLogin, Error: res.Error}
}

// DriveOAuthStartFromDomain maps a consent link.
func DriveOAuthStartFromDomain(start *drivedom.OAuthStart) DriveOAuthStartResponse {
	if start == nil {
		return DriveOAuthStartResponse{}
	}
	return DriveOAuthStartResponse{URL: start.URL, State: start.State}
}

// DriveOAuthResultFromDomain maps the outcome of a consent round trip.
func DriveOAuthResultFromDomain(res *drivedom.OAuthResult) DriveOAuthResultResponse {
	if res == nil {
		return DriveOAuthResultResponse{}
	}
	return DriveOAuthResultResponse{
		AccountID:    res.AccountID,
		ConnectionID: res.ConnectionID,
		AccountLogin: res.AccountLogin,
	}
}

// DriveEntriesFromEntities maps a folder listing.
func DriveEntriesFromEntities(entries []*drivedom.Entry) []DriveEntryResponse {
	out := make([]DriveEntryResponse, 0, len(entries))
	for _, e := range entries {
		out = append(out, DriveEntryResponse{
			Path:     e.Path,
			Name:     e.Name,
			IsDir:    e.IsDir,
			Checksum: e.Checksum,
			Size:     e.Size,
			Modified: e.Modified,
		})
	}
	return out
}
