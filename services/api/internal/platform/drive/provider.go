// Package drive speaks the cloud-drive REST APIs the connector reads folders
// with. Yandex Disk is the only implementation so far; the Provider interface is
// what a second one (Google Drive) plugs into, so nothing above this package
// knows a provider's request shapes.
//
// The client deliberately knows nothing about Interstorm PRO's connectors, sealing or the
// file ledger: it takes a source (an access token, a public link, or neither for
// a public link) and answers with entries and bytes.
package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// Provider errors. They are what the service turns into a paused node or a
// skipped file, so each one has to mean exactly one thing.
var (
	// ErrAccessRevoked is a 401/403 from the provider: the token expired or
	// the account revoked the application.
	ErrAccessRevoked = errors.New("drive provider: access revoked")
	// ErrNotFound is a 404: the folder or file is gone (or never visible to
	// this account).
	ErrNotFound = errors.New("drive provider: not found")
	// ErrRateLimited is a 429: the provider wants the caller to slow down.
	ErrRateLimited = errors.New("drive provider: rate limited")
	// ErrTooLarge is a file above the caller's cap. The client refuses before
	// downloading rather than after.
	ErrTooLarge = errors.New("drive provider: file too large")
	// ErrUnsupported is a provider answer this build cannot interpret.
	ErrUnsupported = errors.New("drive provider: unsupported answer")
)

// Source addresses a folder: an access token for a disk, or a public key for a
// published link, and normally exactly one of the two.
type Source struct {
	// Token is an OAuth access token. Empty for a fully public link.
	Token string
	// PublicKey is the share link ("https://disk.yandex.ru/d/...") of a
	// published folder. Empty for a disk path.
	PublicKey string
}

// Public reports whether the source reads a published link, in which case the
// token may still be set (a link restricted to invited users) but is not
// required.
func (s Source) Public() bool { return s.PublicKey != "" }

// Item is one file or folder as a provider lists it.
type Item struct {
	// Path is the provider's identifier: the full path inside the disk for a
	// token source, the path relative to the public resource for a link.
	Path string
	Name string
	// IsDir marks a folder; folders are walked, never downloaded.
	IsDir bool
	// Checksum is the provider's content hash — md5 on Yandex Disk, empty for
	// folders.
	Checksum string
	Size     int64
	Modified time.Time
}

// Page is one listing answer.
type Page struct {
	Items  []Item
	Total  int
	Offset int
	Limit  int
}

// AccountInfo is who a token belongs to, as the provider reports it.
type AccountInfo struct {
	Login   string
	Display string
}

// Provider is one cloud drive's REST surface.
type Provider interface {
	// Account reports whose token this is; it is how a credential is verified
	// before it is stored.
	Account(ctx context.Context, token string) (AccountInfo, error)
	// ListPage lists one folder page.
	ListPage(ctx context.Context, src Source, path string, offset, limit int) (Page, error)
	// Download fetches one file's bytes, refusing anything above maxBytes.
	Download(ctx context.Context, src Source, item Item, maxBytes int64) ([]byte, string, error)
}

// Config is the client's endpoints. Every one of them is overridable so the e2e
// stack can point the API at a stub and so a self-hosted install behind a proxy
// can keep the traffic local.
type Config struct {
	// APIBaseURL is the REST root, https://cloud-api.yandex.net by default.
	APIBaseURL string
	// OAuthAuthorizeURL and OAuthTokenURL are Yandex's consent and token
	// endpoints.
	OAuthAuthorizeURL string
	OAuthTokenURL     string
	// ClientID and ClientSecret identify Interstorm PRO's OAuth application. Empty
	// means the OAuth mode is off and only pasted tokens work.
	ClientID     string
	ClientSecret string
	// RedirectURL is the absolute callback URL registered for the
	// application, e.g. https://interstorm.example.com/api/v1/drive/oauth/callback.
	RedirectURL string
	// HTTPClient is optional; a timeout-bounded client is used otherwise.
	HTTPClient *http.Client
}

// Defaults for Config's optional fields.
const (
	DefaultAPIBaseURL       = "https://cloud-api.yandex.net"
	DefaultOAuthAuthorize   = "https://oauth.yandex.ru/authorize"
	DefaultOAuthTokenURL    = "https://oauth.yandex.ru/token"
	requestTimeout          = 30 * time.Second
	downloadTimeout         = 5 * time.Minute
	maxProviderAnswerLength = 32 << 20
)

// Client is the Yandex Disk implementation of Provider plus the OAuth exchange.
type Client struct {
	cfg  Config
	http *http.Client
	// downloadHTTP fetches the pre-signed href a download call answers with;
	// it is a plain client because the href lives on another host.
	downloadHTTP *http.Client
}

// New returns a client for cfg, filling the defaults.
func New(cfg Config) *Client {
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = DefaultAPIBaseURL
	}
	cfg.APIBaseURL = strings.TrimRight(cfg.APIBaseURL, "/")
	if cfg.OAuthAuthorizeURL == "" {
		cfg.OAuthAuthorizeURL = DefaultOAuthAuthorize
	}
	if cfg.OAuthTokenURL == "" {
		cfg.OAuthTokenURL = DefaultOAuthTokenURL
	}
	client := cfg.HTTPClient
	if client == nil {
		// Both the REST root and the pre-signed download href come from the
		// provider, never from a user, but the guard is still the right
		// default: it refuses an answer that redirects the download at a
		// private address.
		client = netguard.NewSafeHTTPClient(requestTimeout)
	}
	return &Client{cfg: cfg, http: client, downloadHTTP: client}
}

// OAuthConfigured reports whether the consent screen can be offered at all.
func (c *Client) OAuthConfigured() bool {
	return c.cfg.ClientID != "" && c.cfg.ClientSecret != "" && c.cfg.RedirectURL != ""
}

var _ Provider = (*Client)(nil)

// apiError is Yandex's error body.
type apiError struct {
	Name        string `json:"error"`
	Description string `json:"description"`
	Message     string `json:"message"`
}

// do runs one request and maps the provider's failure onto the package's
// sentinels. body may be nil.
func (c *Client) do(ctx context.Context, method, url string, token string, body io.Reader, contentType string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, fmt.Errorf("drive provider: build request: %w", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "OAuth "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("drive provider: %s %s: %w", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxProviderAnswerLength))
	if err != nil {
		return nil, fmt.Errorf("drive provider: read answer: %w", err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return data, nil
	}

	var apiErr apiError
	_ = json.Unmarshal(data, &apiErr)
	detail := apiErr.Description
	if detail == "" {
		detail = apiErr.Message
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("%w: %s", ErrAccessRevoked, detail)
	case http.StatusNotFound:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, detail)
	case http.StatusTooManyRequests:
		retry := resp.Header.Get("Retry-After")
		if retry == "" {
			return nil, ErrRateLimited
		}
		return nil, fmt.Errorf("%w: retry after %s", ErrRateLimited, retry)
	}
	return nil, fmt.Errorf("drive provider: %s %s answered %d: %s", method, url, resp.StatusCode, detail)
}

// queryEscape is url.QueryEscape, kept here so callers do not import net/url
// only for one call.
func queryEscape(value string) string { return url.QueryEscape(value) }
