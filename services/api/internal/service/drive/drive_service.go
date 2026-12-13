// Package drivesvc implements drivedom.Service: connector and member-account
// management, the OAuth exchange, folder browsing for the node panel, and the
// folder run the worker's drive nodes execute.
//
// The provider (internal/platform/drive) is injected as an interface, so the
// service is testable without a network and a second provider (Google Drive)
// plugs in without touching this file.
package drivesvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	drv "github.com/InterstormPRO/interstorm/services/api/internal/platform/drive"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// Provider is the cloud-drive client the service reads with. *drv.Client is the
// production implementation; tests substitute a fake.
type Provider interface {
	Account(ctx context.Context, token string) (drv.AccountInfo, error)
	ListPage(ctx context.Context, src drv.Source, path string, offset, limit int) (drv.Page, error)
	Download(ctx context.Context, src drv.Source, item drv.Item, maxBytes int64) ([]byte, string, error)
}

// OAuthClient is the consent exchange, kept separate from Provider because a
// deployment without an OAuth application still reads folders with pasted
// tokens.
type OAuthClient interface {
	OAuthConfigured() bool
	AuthorizeURL(state string) string
	// StateKey signs the callback state; it is derived from the application
	// secret so no extra environment variable is needed.
	StateKey() []byte
	Exchange(ctx context.Context, code string) (accessToken, refreshToken string, expiresIn int, err error)
	Refresh(ctx context.Context, refreshToken string) (accessToken string, expiresIn int, err error)
}

// Attacher stores downloaded bytes and attaches them to a task. The attachment
// service implements it; the returned id is what the ledger records.
type Attacher interface {
	AttachDriveFile(ctx context.Context, projectID, taskID uuid.UUID, fileName, contentType string, data []byte) (uuid.UUID, error)
}

// Service is the concrete drivedom.Service.
type Service struct {
	repo   drivedom.Repository
	enc    *secret.Encryptor
	client Provider
	oauth  OAuthClient
	attach Attacher
	log    *slog.Logger

	// tokens caches the short-lived access tokens exchanged from a refresh
	// token, so one folder walk does not refresh per page.
	tokensMu sync.Mutex
	tokens   map[uuid.UUID]cachedToken
}

type cachedToken struct {
	accessToken string
	expiresAt   time.Time
}

// New returns a drive service. enc may be nil (plaintext storage, the same
// fallback every connector uses).
func New(repo drivedom.Repository, enc *secret.Encryptor, client Provider) *Service {
	return &Service{
		repo:   repo,
		enc:    enc,
		client: client,
		log:    slog.Default(),
		tokens: make(map[uuid.UUID]cachedToken),
	}
}

// WithAttacher attaches downloaded files to tasks. Without it a run fails its
// step rather than panicking.
func (s *Service) WithAttacher(attacher Attacher) *Service {
	s.attach = attacher
	return s
}

// WithOAuth attaches the consent exchange. A service without one still works:
// StartOAuth answers ErrOAuthNotConfigured.
func (s *Service) WithOAuth(oauth OAuthClient) *Service {
	s.oauth = oauth
	return s
}

// WithLogger sets the logger used for provider warnings.
func (s *Service) WithLogger(log *slog.Logger) *Service {
	if log != nil {
		s.log = log
	}
	return s
}

var _ drivedom.Service = (*Service)(nil)

// List returns every workspace-wide connector, without credentials.
func (s *Service) List(ctx context.Context) ([]*drivedom.Connection, error) {
	connections, err := s.repo.ListConnections(ctx)
	if err != nil {
		return nil, err
	}
	return hideConnections(connections), nil
}

// ListForProject returns the workspace connectors plus the project's own.
func (s *Service) ListForProject(ctx context.Context, projectID uuid.UUID) ([]*drivedom.Connection, error) {
	connections, err := s.repo.ListConnectionsForProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return hideConnections(connections), nil
}

// Get returns one connector without its credential.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*drivedom.Connection, error) {
	connection, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	return hideConnection(connection), nil
}

// Create validates the input, verifies the credential against the provider and
// stores the connector.
func (s *Service) Create(ctx context.Context, in drivedom.CreateInput) (*drivedom.Connection, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > drivedom.MaxNameLength {
		return nil, drivedom.ErrNameRequired
	}
	if !in.Provider.Valid() {
		return nil, drivedom.ErrProviderInvalid
	}
	if !in.CredentialKind.Valid() {
		return nil, drivedom.ErrCredentialKindInvalid
	}

	w := drivedom.Write{
		ProjectID:      in.ProjectID,
		Provider:       in.Provider,
		Name:           name,
		CredentialKind: in.CredentialKind,
		Status:         drivedom.StatusActive,
	}
	if in.CredentialKind == drivedom.CredentialOAuth {
		// The row is created first; the consent callback fills the refresh
		// token in. An oauth connector therefore exists before it works,
		// which the panel shows as "нужно войти".
		empty := ""
		w.CredentialSecret = &empty
	} else {
		token := strings.TrimSpace(in.Credential)
		if token == "" {
			return nil, drivedom.ErrCredentialRequired
		}
		info, err := s.client.Account(ctx, token)
		if err != nil {
			return nil, providerError(err)
		}
		w.AccountLogin = info.Login
		sealed, err := s.seal(token)
		if err != nil {
			return nil, err
		}
		w.CredentialSecret = &sealed
	}

	connection, err := s.repo.CreateConnection(ctx, w, in.CreatedBy)
	if err != nil {
		return nil, err
	}
	return hideConnection(connection), nil
}

// Update renames a connector and/or replaces its token.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in drivedom.UpdateInput) (*drivedom.Connection, error) {
	current, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	w := drivedom.Write{
		ProjectID:      current.ProjectID,
		Provider:       current.Provider,
		Name:           current.Name,
		CredentialKind: current.CredentialKind,
		AccountLogin:   current.AccountLogin,
		TokenExpiresAt: current.TokenExpiresAt,
		Status:         current.Status,
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || utf8.RuneCountInString(name) > drivedom.MaxNameLength {
			return nil, drivedom.ErrNameRequired
		}
		w.Name = name
	}
	if in.Credential != nil {
		token := strings.TrimSpace(*in.Credential)
		if token == "" {
			return nil, drivedom.ErrCredentialRequired
		}
		info, err := s.client.Account(ctx, token)
		if err != nil {
			return nil, providerError(err)
		}
		sealed, err := s.seal(token)
		if err != nil {
			return nil, err
		}
		w.CredentialKind = drivedom.CredentialToken
		w.CredentialSecret = &sealed
		w.AccountLogin = info.Login
		w.Status = drivedom.StatusActive
	}
	updated, err := s.repo.UpdateConnection(ctx, id, w)
	if err != nil {
		return nil, err
	}
	s.forgetToken(id)
	return hideConnection(updated), nil
}

// Delete removes a connector. Nodes that used it report a missing connector.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	s.forgetToken(id)
	return s.repo.DeleteConnection(ctx, id)
}

// Test verifies the stored credential and reports the account it belongs to.
func (s *Service) Test(ctx context.Context, id uuid.UUID) (*drivedom.TestResult, error) {
	connection, err := s.repo.GetConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	token, err := s.connectionToken(ctx, connection)
	if err != nil {
		return &drivedom.TestResult{OK: false, Error: err.Error()}, nil
	}
	info, err := s.client.Account(ctx, token)
	if err != nil {
		return &drivedom.TestResult{OK: false, Error: providerError(err).Error()}, nil
	}
	if info.Login != connection.AccountLogin {
		w := drivedom.Write{
			ProjectID:      connection.ProjectID,
			Provider:       connection.Provider,
			Name:           connection.Name,
			CredentialKind: connection.CredentialKind,
			AccountLogin:   info.Login,
			TokenExpiresAt: connection.TokenExpiresAt,
			Status:         drivedom.StatusActive,
		}
		if _, err := s.repo.UpdateConnection(ctx, connection.ID, w); err != nil {
			s.log.Warn("drive: store account login", "connection_id", connection.ID, "err", err)
		}
	}
	return &drivedom.TestResult{OK: true, AccountLogin: info.Login}, nil
}

// connectionToken resolves a connector's access token, exchanging the stored
// refresh token when the connector uses OAuth.
func (s *Service) connectionToken(ctx context.Context, connection *drivedom.Connection) (string, error) {
	if connection.Status == drivedom.StatusRevoked {
		return "", drivedom.ErrAccessRevoked
	}
	sealed := connection.CredentialSecret
	if sealed == "" {
		return "", fmt.Errorf("%w: connector %q has no credential yet", drivedom.ErrAccessRevoked, connection.Name)
	}
	credential, err := s.open(sealed)
	if err != nil {
		return "", err
	}
	return s.exchange(ctx, connection.ID, connection.CredentialKind, credential)
}

// accountToken is connectionToken's per-member counterpart.
func (s *Service) accountToken(ctx context.Context, account *drivedom.UserAccount) (string, error) {
	if account.Status == drivedom.StatusRevoked {
		return "", drivedom.ErrAccessRevoked
	}
	if account.CredentialSecret == "" {
		return "", fmt.Errorf("%w: account %q has no credential yet", drivedom.ErrAccessRevoked, account.Name)
	}
	credential, err := s.open(account.CredentialSecret)
	if err != nil {
		return "", err
	}
	return s.exchange(ctx, account.ID, account.CredentialKind, credential)
}

// exchange turns a stored credential into a usable access token. A pasted token
// is one already; a refresh token is exchanged and cached until shortly before
// it expires.
func (s *Service) exchange(ctx context.Context, id uuid.UUID, kind drivedom.CredentialKind, credential string) (string, error) {
	if kind == drivedom.CredentialToken {
		return credential, nil
	}
	if s.oauth == nil || !s.oauth.OAuthConfigured() {
		return "", drivedom.ErrOAuthNotConfigured
	}
	s.tokensMu.Lock()
	cached, ok := s.tokens[id]
	s.tokensMu.Unlock()
	if ok && time.Now().Before(cached.expiresAt) {
		return cached.accessToken, nil
	}
	access, expiresIn, err := s.oauth.Refresh(ctx, credential)
	if err != nil {
		// A failed refresh is the one signal that the person has to
		// reconnect; the node that hit it pauses.
		return "", fmt.Errorf("%w: %v", drivedom.ErrAccessRevoked, err)
	}
	lifetime := time.Duration(expiresIn) * time.Second
	if lifetime <= 0 {
		lifetime = 10 * time.Minute
	}
	// Refresh a minute early so a long walk does not fail mid-way.
	s.tokensMu.Lock()
	s.tokens[id] = cachedToken{accessToken: access, expiresAt: time.Now().Add(lifetime - time.Minute)}
	s.tokensMu.Unlock()
	return access, nil
}

// forgetToken drops a cached access token after a credential change.
func (s *Service) forgetToken(id uuid.UUID) {
	s.tokensMu.Lock()
	delete(s.tokens, id)
	s.tokensMu.Unlock()
}

// seal encrypts a credential for storage.
func (s *Service) seal(plaintext string) (string, error) {
	if s.enc == nil || plaintext == "" {
		return plaintext, nil
	}
	sealed, err := s.enc.Encrypt(plaintext)
	if err != nil {
		return "", fmt.Errorf("drive: seal credential: %w", err)
	}
	return sealed, nil
}

// open decrypts a stored credential.
func (s *Service) open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if s.enc == nil {
		return sealed, nil
	}
	plaintext, err := s.enc.Decrypt(sealed)
	if err != nil {
		return "", drivedom.ErrCredentialUnreadable
	}
	return plaintext, nil
}

// providerError maps the provider package's sentinels onto the domain's.
func providerError(err error) error {
	switch {
	case errors.Is(err, drv.ErrAccessRevoked):
		return fmt.Errorf("%w: %v", drivedom.ErrAccessRevoked, err)
	case errors.Is(err, drv.ErrNotFound):
		return fmt.Errorf("%w: %v", drivedom.ErrFolderNotFound, err)
	case errors.Is(err, drv.ErrTooLarge):
		return fmt.Errorf("%w: %v", drivedom.ErrFileTooLarge, err)
	default:
		return err
	}
}

// hideConnection drops the sealed credential from a value about to become an API
// response.
func hideConnection(c *drivedom.Connection) *drivedom.Connection {
	if c == nil {
		return nil
	}
	out := *c
	out.CredentialSecret = ""
	return &out
}

func hideConnections(connections []*drivedom.Connection) []*drivedom.Connection {
	out := make([]*drivedom.Connection, 0, len(connections))
	for _, c := range connections {
		out = append(out, hideConnection(c))
	}
	return out
}

// hideAccount is hideConnection's account counterpart.
func hideAccount(a *drivedom.UserAccount) *drivedom.UserAccount {
	if a == nil {
		return nil
	}
	out := *a
	out.CredentialSecret = ""
	return &out
}
