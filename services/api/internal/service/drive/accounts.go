package drivesvc

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
)

// oauthStateLifetime bounds how long a consent link stays usable.
const oauthStateLifetime = 10 * time.Minute

// oauthState is what the signed state carries: which row the callback fills in
// and, for a new member account, its name and owner.
type oauthState struct {
	// Kind is "account" or "connection".
	Kind string `json:"k"`
	// ID is the connector id for kind=connection.
	ID uuid.UUID `json:"id,omitempty"`
	// UserID is the member starting a personal connection.
	UserID uuid.UUID `json:"uid,omitempty"`
	// Name is the account name the member typed.
	Name string `json:"name,omitempty"`
	// ExpiresAt is a unix timestamp.
	ExpiresAt int64 `json:"exp"`
}

// ListAccounts returns the caller's own accounts, without credentials.
func (s *Service) ListAccounts(ctx context.Context, userID uuid.UUID) ([]*drivedom.UserAccount, error) {
	accounts, err := s.repo.ListUserAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]*drivedom.UserAccount, 0, len(accounts))
	for _, account := range accounts {
		out = append(out, hideAccount(account))
	}
	return out, nil
}

// ConnectAccount stores a pasted token as the caller's own account. The token is
// verified first, so a typo fails here rather than at the first run.
func (s *Service) ConnectAccount(ctx context.Context, userID uuid.UUID, name, token string) (*drivedom.UserAccount, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, drivedom.ErrCredentialRequired
	}
	info, err := s.client.Account(ctx, token)
	if err != nil {
		return nil, providerError(err)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = info.Login
	}
	if utf8.RuneCountInString(name) > drivedom.MaxNameLength {
		return nil, drivedom.ErrNameRequired
	}
	sealed, err := s.seal(token)
	if err != nil {
		return nil, err
	}
	account, err := s.repo.CreateUserAccount(ctx, drivedom.AccountWrite{
		UserID:           userID,
		Provider:         drivedom.ProviderYandexDisk,
		Name:             name,
		CredentialKind:   drivedom.CredentialToken,
		CredentialSecret: &sealed,
		AccountLogin:     info.Login,
		Status:           drivedom.StatusActive,
	})
	if err != nil {
		return nil, err
	}
	return hideAccount(account), nil
}

// DeleteAccount removes one of the caller's accounts. Another member's account
// answers ErrAccountNotOwned rather than "not found", so the panel can say why
// the node it referenced stopped working.
func (s *Service) DeleteAccount(ctx context.Context, userID, id uuid.UUID) error {
	account, err := s.repo.GetUserAccount(ctx, id)
	if err != nil {
		return err
	}
	if account.UserID != userID {
		return drivedom.ErrAccountNotOwned
	}
	s.forgetToken(id)
	return s.repo.DeleteUserAccount(ctx, id)
}

// StartOAuth returns the consent URL for a new member account.
func (s *Service) StartOAuth(ctx context.Context, userID uuid.UUID, name string) (*drivedom.OAuthStart, error) {
	if s.oauth == nil || !s.oauth.OAuthConfigured() {
		return nil, drivedom.ErrOAuthNotConfigured
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Яндекс.Диск"
	}
	if utf8.RuneCountInString(name) > drivedom.MaxNameLength {
		return nil, drivedom.ErrNameRequired
	}
	state, err := s.signState(oauthState{Kind: "account", UserID: userID, Name: name})
	if err != nil {
		return nil, err
	}
	return &drivedom.OAuthStart{URL: s.oauth.AuthorizeURL(state), State: state}, nil
}

// StartConnectionOAuth returns the consent URL that fills an existing
// connector's credential — the administrator authorizing the dedicated account
// once.
func (s *Service) StartConnectionOAuth(ctx context.Context, connectionID uuid.UUID) (*drivedom.OAuthStart, error) {
	if s.oauth == nil || !s.oauth.OAuthConfigured() {
		return nil, drivedom.ErrOAuthNotConfigured
	}
	if _, err := s.repo.GetConnection(ctx, connectionID); err != nil {
		return nil, err
	}
	state, err := s.signState(oauthState{Kind: "connection", ID: connectionID})
	if err != nil {
		return nil, err
	}
	return &drivedom.OAuthStart{URL: s.oauth.AuthorizeURL(state), State: state}, nil
}

// FinishOAuth exchanges the callback's code and stores the credential on the row
// the state names.
func (s *Service) FinishOAuth(ctx context.Context, state, code string) (*drivedom.OAuthResult, error) {
	if s.oauth == nil || !s.oauth.OAuthConfigured() {
		return nil, drivedom.ErrOAuthNotConfigured
	}
	payload, err := s.verifyState(state)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("%w: no code in the callback", drivedom.ErrOAuthStateInvalid)
	}
	access, refresh, expiresIn, err := s.oauth.Exchange(ctx, code)
	if err != nil {
		return nil, providerError(err)
	}
	info, err := s.client.Account(ctx, access)
	if err != nil {
		return nil, providerError(err)
	}
	// The stored credential is the refresh token when the application issues
	// one, and the access token otherwise: Yandex answers without a refresh
	// token for applications that do not ask for offline access, and the
	// access token still lives a year there.
	kind := drivedom.CredentialOAuth
	credential := refresh
	var expiresAt *time.Time
	if credential == "" {
		kind = drivedom.CredentialToken
		credential = access
	}
	if expiresIn > 0 && kind == drivedom.CredentialToken {
		expiry := time.Now().Add(time.Duration(expiresIn) * time.Second)
		expiresAt = &expiry
	}
	sealed, err := s.seal(credential)
	if err != nil {
		return nil, err
	}

	switch payload.Kind {
	case "connection":
		connection, err := s.repo.GetConnection(ctx, payload.ID)
		if err != nil {
			return nil, err
		}
		if _, err := s.repo.UpdateConnection(ctx, connection.ID, drivedom.Write{
			ProjectID:        connection.ProjectID,
			Provider:         connection.Provider,
			Name:             connection.Name,
			CredentialKind:   kind,
			CredentialSecret: &sealed,
			AccountLogin:     info.Login,
			TokenExpiresAt:   expiresAt,
			Status:           drivedom.StatusActive,
		}); err != nil {
			return nil, err
		}
		s.forgetToken(connection.ID)
		return &drivedom.OAuthResult{ConnectionID: &connection.ID, AccountLogin: info.Login}, nil

	case "account":
		account, err := s.repo.CreateUserAccount(ctx, drivedom.AccountWrite{
			UserID:           payload.UserID,
			Provider:         drivedom.ProviderYandexDisk,
			Name:             payload.Name,
			CredentialKind:   kind,
			CredentialSecret: &sealed,
			AccountLogin:     info.Login,
			TokenExpiresAt:   expiresAt,
			Status:           drivedom.StatusActive,
		})
		if err != nil {
			return nil, err
		}
		return &drivedom.OAuthResult{AccountID: &account.ID, AccountLogin: info.Login}, nil
	}
	return nil, drivedom.ErrOAuthStateInvalid
}

// signState renders payload as base64url(json) "." base64url(hmac).
func (s *Service) signState(payload oauthState) (string, error) {
	payload.ExpiresAt = time.Now().Add(oauthStateLifetime).Unix()
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("drive: encode oauth state: %w", err)
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, s.oauth.StateKey())
	mac.Write([]byte(body))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + signature, nil
}

// verifyState checks the signature and the expiry and returns the payload.
func (s *Service) verifyState(state string) (*oauthState, error) {
	body, signature, ok := strings.Cut(state, ".")
	if !ok || body == "" || signature == "" {
		return nil, drivedom.ErrOAuthStateInvalid
	}
	mac := hmac.New(sha256.New, s.oauth.StateKey())
	mac.Write([]byte(body))
	expected, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil || !hmac.Equal(mac.Sum(nil), expected) {
		return nil, drivedom.ErrOAuthStateInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, drivedom.ErrOAuthStateInvalid
	}
	var payload oauthState
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, drivedom.ErrOAuthStateInvalid
	}
	if payload.ExpiresAt == 0 || time.Now().Unix() > payload.ExpiresAt {
		return nil, drivedom.ErrOAuthStateInvalid
	}
	return &payload, nil
}
