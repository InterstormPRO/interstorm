package webfetch

// The HTTP half of the package: fetch a page, refuse anything that is not a
// text document, and refuse to reach addresses that are not on the public
// internet.
//
// The address rule matters because a workspace administrator can type any URL
// into a knowledge base, which makes this service the one place in the product
// where a browser-shaped request originates from inside the deployment. Left
// open, "http://10.0.0.5/" or "http://169.254.169.254/latest/meta-data/" would
// turn that form into a probe of the network the API runs in. The dialer
// therefore resolves the name itself and connects only to public addresses,
// which also covers a public name that resolves to a private one.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// Defaults from the spec's shape: a page is a page, not a download.
const (
	defaultMaxBytes = 5 << 20 // 5 MiB of HTML is already a large article
	defaultTimeout  = 20 * time.Second
	maxRedirects    = 5
	defaultUA       = "Interstorm-KnowledgeBase/1.0 (+https://github.com/InterstormPRO/interstorm)"
)

// Options configures a Fetcher. The zero value is the production policy.
type Options struct {
	// MaxBytes bounds the response body read from a page.
	MaxBytes int64
	// Timeout bounds the whole request, redirects included.
	Timeout time.Duration
	// AllowPrivate permits loopback and private addresses. It exists for
	// deployments that deliberately ingest an internal wiki; the default
	// refuses them (see the file comment).
	AllowPrivate bool
	// UserAgent identifies this service to the sites it reads.
	UserAgent string
}

// Fetcher fetches pages over HTTP(S) and returns their text.
type Fetcher struct {
	client   *http.Client
	maxBytes int64
	ua       string
}

// New returns a Fetcher with the production policy.
func New() *Fetcher { return NewWithOptions(Options{}) }

// NewWithOptions returns a Fetcher with options applied over the defaults.
func NewWithOptions(o Options) *Fetcher {
	if o.MaxBytes <= 0 {
		o.MaxBytes = defaultMaxBytes
	}
	if o.Timeout <= 0 {
		o.Timeout = defaultTimeout
	}
	if o.UserAgent == "" {
		o.UserAgent = defaultUA
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	dial := dialer.DialContext
	if !o.AllowPrivate {
		dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if !isPublic(ip.IP) {
					continue
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			}
			return nil, fmt.Errorf("%w: %s does not resolve to a public address", knowledgedom.ErrSourceUnreachable, host)
		}
	}

	transport := &http.Transport{
		DialContext:           dial,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &Fetcher{
		client: &http.Client{
			Transport: transport,
			Timeout:   o.Timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= maxRedirects {
					return errors.New("too many redirects")
				}
				return nil
			},
		},
		maxBytes: o.MaxBytes,
		ua:       o.UserAgent,
	}
}

// Fetch reads one page. The error is always one the domain knows:
// ErrSourceInvalid for something that is not a text page, ErrSourceReachable
// for anything that went wrong on the way.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (knowledgedom.Page, error) {
	target, err := NormalizeURL(rawURL)
	if err != nil {
		return knowledgedom.Page{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return knowledgedom.Page{}, fmt.Errorf("%w: %v", knowledgedom.ErrSourceInvalid, err)
	}
	req.Header.Set("User-Agent", f.ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.1")

	resp, err := f.client.Do(req)
	if err != nil {
		return knowledgedom.Page{}, fmt.Errorf("%w: %v", knowledgedom.ErrSourceUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return knowledgedom.Page{}, fmt.Errorf("%w: %s answered %s", knowledgedom.ErrSourceUnreachable, target, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes+1))
	if err != nil {
		return knowledgedom.Page{}, fmt.Errorf("%w: reading the page: %v", knowledgedom.ErrSourceUnreachable, err)
	}
	if int64(len(body)) > f.maxBytes {
		return knowledgedom.Page{}, fmt.Errorf("%w: the page is larger than %d bytes", knowledgedom.ErrSourceTooLarge, f.maxBytes)
	}

	final := target
	if resp.Request != nil && resp.Request.URL != nil {
		final = stripFragment(resp.Request.URL)
	}

	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	switch mediaType {
	case "", "text/html", "application/xhtml+xml":
		title, text, err := ExtractText(strings.NewReader(string(body)))
		if err != nil {
			if errors.Is(err, ErrEmpty) {
				return knowledgedom.Page{}, fmt.Errorf("%w: the page has no text", knowledgedom.ErrSourceInvalid)
			}
			return knowledgedom.Page{}, fmt.Errorf("%w: %v", knowledgedom.ErrSourceInvalid, err)
		}
		return knowledgedom.Page{URL: final, Title: title, Text: text}, nil
	case "text/plain", "text/markdown", "text/x-markdown", "text/csv":
		text := strings.TrimSpace(strings.ReplaceAll(string(body), "\r\n", "\n"))
		if text == "" {
			return knowledgedom.Page{}, fmt.Errorf("%w: the page has no text", knowledgedom.ErrSourceInvalid)
		}
		return knowledgedom.Page{URL: final, Title: titleFromURL(final), Text: text}, nil
	default:
		return knowledgedom.Page{}, fmt.Errorf("%w: %s is %s, not a text page", knowledgedom.ErrSourceInvalid, final, mediaType)
	}
}

// NormalizeURL validates a link and returns it in the form a source is stored
// under: absolute http(s), lower-case scheme and host, no fragment. Two links
// that differ only in a "#section" suffix are the same page and must not
// become two sources.
func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: the link is empty", knowledgedom.ErrSourceInvalid)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %v", knowledgedom.ErrSourceInvalid, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%w: %q is not http or https", knowledgedom.ErrSourceInvalid, raw)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%w: %q has no host", knowledgedom.ErrSourceInvalid, raw)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	return u.String(), nil
}

func stripFragment(u *url.URL) string {
	c := *u
	c.Fragment = ""
	return c.String()
}

// titleFromURL is the fallback name of a page that has no <title>: its last
// path segment, or the host when the path is empty.
func titleFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	last := strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), "/")
	if i := strings.LastIndexAny(last, "/"); i >= 0 {
		last = last[i+1:]
	}
	if last != "" {
		return last
	}
	return u.Host
}

// isPublic reports whether ip is an address on the open internet. Everything
// else — loopback, RFC 1918, link-local (the cloud metadata service lives at
// 169.254.169.254), multicast, the unspecified address — is refused.
func isPublic(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	// IPv4-mapped IPv6 (::ffff:10.0.0.1) reports as IPv6 for every method
	// above; unwrap it so the private ranges are checked on the real address.
	if v4 := ip.To4(); v4 != nil {
		return !net.IP(v4).IsLoopback() && !net.IP(v4).IsPrivate() &&
			!net.IP(v4).IsLinkLocalUnicast() && !net.IP(v4).IsLinkLocalMulticast()
	}
	return true
}
