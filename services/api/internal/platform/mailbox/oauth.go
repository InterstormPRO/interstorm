package mailbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emersion/go-sasl"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// Mechanisms an oauth mailbox is authenticated with. go-sasl names OAUTHBEARER,
// PLAIN, LOGIN and the anonymous ones; XOAUTH2 is not in it, and it is the one every
// provider this product serves still answers, so it is built here.
const (
	mechanismOAuthBearer = "OAUTHBEARER"
	mechanismXOAuth2     = "XOAUTH2"
)

// defaultOAuthTimeout bounds one exchange or refresh. A consent round trip is a
// browser's business; this is the server-to-server half, which is either fast or
// down.
const defaultOAuthTimeout = 30 * time.Second

// Token is what an identity provider handed back.
//
// RefreshToken is the half that matters: an oauth mailbox that stops working when its
// access token does is a mailbox that stops working every hour. It is stored beside
// the access token in the mailbox's sealed credential field, and the service uses it
// to replace the access token before it expires — or, when the expiry is unknown,
// after the first rejection.
type Token struct {
	AccessToken  string
	RefreshToken string
	// Expiry is when the access token stops being accepted. Zero means the provider
	// said nothing.
	Expiry    time.Time
	TokenType string
	Scope     string
}

// TokenEndpoint is where an installation exchanges and refreshes tokens.
type TokenEndpoint struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
	// Scopes is the space-separated list asked for at consent. It is sent again on a
	// refresh because a provider that granted less than asked for would otherwise
	// silently keep the smaller grant.
	Scopes string
	// PrivateHosts lets the token endpoint be on the installation's own network,
	// which is where a self-hosted identity provider lives. The exception is an
	// explicit configuration line, exactly as for a mail host.
	PrivateHosts *netguard.PrivateHosts
	// Timeout bounds one request. Zero means defaultOAuthTimeout.
	Timeout time.Duration
}

// TokenEndpointFor builds the endpoint for one provider: the installation's
// application over the profile's built-ins. It reports false when there is nothing to
// build from — no application, or no endpoints for the provider — which is the same
// condition Profile.AcceptedAuthKinds uses, so a mailbox is never offered an oauth
// kind that cannot complete.
func TokenEndpointFor(profile Profile, app OAuthApplication, hosts *netguard.PrivateHosts) (TokenEndpoint, bool) {
	if !app.Configured() {
		return TokenEndpoint{}, false
	}
	endpoints := profile.Endpoints(app)
	if endpoints.Empty() {
		return TokenEndpoint{}, false
	}
	return TokenEndpoint{
		TokenURL:     endpoints.TokenURL,
		ClientID:     app.ClientID,
		ClientSecret: app.ClientSecret,
		Scopes:       endpoints.Scopes,
		PrivateHosts: hosts,
		Timeout:      defaultOAuthTimeout,
	}, true
}

// AuthorizeURL is the consent screen a user is sent to. state is what ties the
// callback back to the installation that asked for it.
//
// Slice 1 connects an oauth mailbox with a token pasted into the settings block; this
// is what the callback route uses once there is one, and it is built here so the two
// cannot drift apart.
func AuthorizeURL(profile Profile, app OAuthApplication, state string) (string, error) {
	endpoints := profile.Endpoints(app)
	if endpoints.Empty() {
		return "", fmt.Errorf("%w: the %s profile has no consent screen configured on this installation",
			ErrUnsupportedAuth, profile.ID)
	}
	query := url.Values{}
	query.Set("client_id", app.ClientID)
	query.Set("response_type", "code")
	if app.RedirectURL != "" {
		query.Set("redirect_uri", app.RedirectURL)
	}
	if endpoints.Scopes != "" {
		query.Set("scope", endpoints.Scopes)
	}
	if state != "" {
		query.Set("state", state)
	}
	return endpoints.AuthorizeURL + "?" + query.Encode(), nil
}

// ExchangeCode trades an authorization code for a token.
func ExchangeCode(ctx context.Context, endpoint TokenEndpoint, code, redirectURL string) (Token, error) {
	form := url.Values{
		"grant_type":   {"authorization_code"},
		"code":         {code},
		"redirect_uri": {redirectURL},
	}
	return tokenRequest(ctx, endpoint, form)
}

// Refresh trades a refresh token for a new access token.
func Refresh(ctx context.Context, endpoint TokenEndpoint, refreshToken string) (Token, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	}
	if endpoint.Scopes != "" {
		form.Set("scope", endpoint.Scopes)
	}
	return tokenRequest(ctx, endpoint, form)
}

// tokenRequest is the one place an installation talks to an identity provider.
func tokenRequest(ctx context.Context, endpoint TokenEndpoint, form url.Values) (Token, error) {
	if endpoint.TokenURL == "" {
		return Token{}, fmt.Errorf("%w: no token endpoint is configured", ErrUnsupportedAuth)
	}
	// The guard needs the allowance in the dialer and in the context: without
	// both, an identity provider on the installation's own network is refused as
	// an SSRF target.
	if !endpoint.PrivateHosts.Empty() {
		ctx = netguard.WithAllowedPrivateHosts(ctx, endpoint.PrivateHosts)
	}
	return tokenRoundTrip(ctx, endpoint, form)
}

func tokenRoundTrip(ctx context.Context, endpoint TokenEndpoint, form url.Values) (Token, error) {
	form.Set("client_id", endpoint.ClientID)
	form.Set("client_secret", endpoint.ClientSecret)

	timeout := endpoint.Timeout
	if timeout <= 0 {
		timeout = defaultOAuthTimeout
	}
	client := netguard.NewSafeHTTPClient(timeout)
	if !endpoint.PrivateHosts.Empty() {
		client = netguard.NewSafeHTTPClientWithPrivateHosts(timeout, endpoint.PrivateHosts)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("%w: the identity provider did not answer: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return Token{}, tokenError(resp.StatusCode, body)
	}

	var payload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return Token{}, fmt.Errorf("%w: the identity provider answered with something that is not a token: %w", ErrAuth, err)
	}
	if payload.AccessToken == "" {
		return Token{}, fmt.Errorf("%w: the identity provider returned no access token", ErrAuth)
	}
	token := Token{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
		TokenType:    payload.TokenType,
		Scope:        payload.Scope,
	}
	if payload.ExpiresIn > 0 {
		token.Expiry = time.Now().Add(time.Duration(payload.ExpiresIn) * time.Second)
	}
	return token, nil
}

// tokenError classifies a rejection. A refused exchange is a credential failure — the
// refresh token was revoked or rotated away — while an identity provider that does not
// answer is an outage worth retrying. The provider's text is kept because "invalid_grant"
// on its own tells an administrator nothing about which of the two happened.
func tokenError(status int, body []byte) error {
	reason := strings.TrimSpace(string(body))
	if len(reason) > 300 {
		reason = reason[:300]
	}
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusBadRequest:
		return fmt.Errorf("%w: the identity provider refused the exchange: %s", ErrAuth, reason)
	case status >= 500:
		return fmt.Errorf("%w: the identity provider is unavailable: %s", ErrUnavailable, reason)
	default:
		return fmt.Errorf("%w: the identity provider answered %d: %s", ErrUnavailable, status, reason)
	}
}

// oauthMechanism builds the SASL client an oauth mailbox is authenticated with.
//
// OAUTHBEARER is preferred where the server offers it, because it is the mechanism
// RFC 7628 defines and the one that reports a rejected token with a reason. XOAUTH2 is
// the older form and is what every provider still answers; go-sasl does not implement
// it, so it is below.
//
// supports answers whether the server offers a mechanism. The two libraries disagree on
// the shape — IMAP returns an error alongside the answer, SMTP does not — so the caller
// adapts its own.
func oauthMechanism(supports func(string) bool, host string, port int, username, token string) (sasl.Client, error) {
	if token == "" {
		return nil, fmt.Errorf("%w: the mailbox has no access token yet", ErrAuth)
	}
	mechanism := mechanismXOAuth2
	if supports(mechanismOAuthBearer) {
		mechanism = mechanismOAuthBearer
	}
	if !supports(mechanism) {
		return nil, fmt.Errorf("%w: the server does not offer %s", ErrUnsupportedAuth, mechanism)
	}
	switch mechanism {
	case mechanismOAuthBearer:
		return sasl.NewOAuthBearerClient(&sasl.OAuthBearerOptions{
			Username: username,
			Token:    token,
			Host:     host,
			Port:     port,
		}), nil
	default:
		return newXOAuth2Client(username, token), nil
	}
}

// xOAuth2Client is the XOAUTH2 mechanism. Both libraries base64 the initial response
// themselves, so Start hands back the raw payload rather than an encoded one.
type xOAuth2Client struct {
	username string
	token    string
}

func newXOAuth2Client(username, token string) *xOAuth2Client {
	return &xOAuth2Client{username: username, token: token}
}

// Start satisfies sasl.Client. The payload is RFC 5054's single line: the user, the
// bearer token, and the two empty attributes that end it.
func (c *xOAuth2Client) Start() (string, []byte, error) {
	if c.token == "" {
		return "", nil, fmt.Errorf("%w: the mailbox has no access token yet", ErrAuth)
	}
	payload := "user=" + c.username + "\x01auth=Bearer " + c.token + "\x01\x01"
	return mechanismXOAuth2, []byte(payload), nil
}

// Next answers a challenge. XOAUTH2 has a single round: a server that sends a challenge
// is refusing the token, and the text it sends is the only reason anyone gets — an
// expired or revoked token is the common case — so it is carried into the error instead
// of being dropped.
func (c *xOAuth2Client) Next(challenge []byte) ([]byte, error) {
	return nil, fmt.Errorf("%w: the server refused the token: %s",
		ErrAuth, strings.TrimSpace(string(challenge)))
}
