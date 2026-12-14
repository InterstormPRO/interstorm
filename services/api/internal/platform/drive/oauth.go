package drive

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// yandexToken is the answer of both the code exchange and the refresh call.
type yandexToken struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
	// ErrorDescription carries Yandex's explanation for a refused
	// grant, e.g. "Code has expired".
	ErrorDescription string `json:"error_description"`
}

// AuthorizeURL is the consent screen a member is sent to. The scope is not a
// parameter on Yandex's side — it comes from the registered application, which
// must ask for cloud_api:disk.read and nothing more.
func (c *Client) AuthorizeURL(state string) string {
	query := url.Values{}
	query.Set("response_type", "code")
	query.Set("client_id", c.cfg.ClientID)
	query.Set("redirect_uri", c.cfg.RedirectURL)
	query.Set("state", state)
	// force_confirm keeps a second member from silently reusing the first
	// one's already-granted consent when both connect the same browser
	// profile.
	query.Set("force_confirm", "yes")
	separator := "?"
	if strings.Contains(c.cfg.OAuthAuthorizeURL, "?") {
		separator = "&"
	}
	return c.cfg.OAuthAuthorizeURL + separator + query.Encode()
}

// StateKey is the HMAC key the service signs an OAuth state with. It is derived
// from the application secret, so a deployment without an OAuth application has
// no state to sign either — and no new environment variable is needed.
func (c *Client) StateKey() []byte {
	sum := sha256.Sum256([]byte("interstorm-drive-oauth-state:" + c.cfg.ClientSecret))
	return sum[:]
}

// Exchange turns a consent code into tokens. The refresh token is what a
// connector stores; the access token is only useful for the next hour.
func (c *Client) Exchange(ctx context.Context, code string) (accessToken, refreshToken string, expiresIn int, err error) {
	return c.tokenRequest(ctx, url.Values{
		"grant_type": {"authorization_code"},
		"code":       {code},
	})
}

// Refresh exchanges a stored refresh token for a fresh access token.
func (c *Client) Refresh(ctx context.Context, refreshToken string) (accessToken string, expiresIn int, err error) {
	access, _, lifetime, err := c.tokenRequest(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	})
	return access, lifetime, err
}

// tokenRequest posts one grant to the token endpoint and maps a refusal onto
// ErrAccessRevoked: an expired code and a revoked refresh token are the same
// thing to the caller, which is "this credential does not work".
func (c *Client) tokenRequest(ctx context.Context, form url.Values) (string, string, int, error) {
	if !c.OAuthConfigured() {
		return "", "", 0, fmt.Errorf("drive provider: OAuth application is not configured")
	}
	form.Set("client_id", c.cfg.ClientID)
	form.Set("client_secret", c.cfg.ClientSecret)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.OAuthTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", 0, fmt.Errorf("drive provider: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", 0, fmt.Errorf("drive provider: token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	var answer yandexToken
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		return "", "", 0, fmt.Errorf("drive provider: token answer: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || answer.Error != "" {
		detail := answer.ErrorDescription
		if detail == "" {
			detail = answer.Error
		}
		return "", "", 0, fmt.Errorf("%w: %s", ErrAccessRevoked, detail)
	}
	if answer.AccessToken == "" {
		return "", "", 0, fmt.Errorf("%w: token answer carries no access token", ErrUnsupported)
	}
	return answer.AccessToken, answer.RefreshToken, answer.ExpiresIn, nil
}
