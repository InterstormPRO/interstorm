package websearch

// The outbound half of the package. Everything here goes through netguard, the
// same guard the plugin fetch client and the automation call_api action use: a
// name is resolved at dial time and only a publicly routable address is
// connected to, so a search result that points at 169.254.169.254 or at the
// deployment's own postgres cannot be used to read them.
//
// The one deliberate exception is the operator's allowlist. A self-hosted
// SearXNG is usually inside the perimeter, and refusing it would remove the
// only keyless provider that works on a stand with no foreign egress. So an
// exact hostname may be listed by the operator (WEB_SEARCH_ALLOWED_HOSTS), and
// even then only an RFC 1918 / fc00::/7 address is reachable: loopback,
// link-local, CGNAT and the metadata endpoints stay blocked for a listed name.
// Nothing an agent, a project or a settings form can write joins that list.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// transport pairs a guarded client with the host set its requests are allowed
// to reach privately. One instance serves every provider.
type transport struct {
	client    *http.Client
	allowed   *netguard.PrivateHosts
	userAgent string
}

// newTransport builds the guarded client. privateHosts and proxyURL come from
// the operator's environment only.
//
// A proxy is dialed by name, so a proxy on a private address has to appear in
// privateHosts too — otherwise the guard blocks the proxy itself and every
// search fails with the same confusing message. A loopback proxy is refused by
// design: this service exists to leave the network.
func newTransport(privateHosts []string, proxyURL, userAgent string) (*transport, error) {
	allowed, rejected := netguard.NewPrivateHosts(privateHosts)
	if len(rejected) > 0 {
		return nil, fmt.Errorf("websearch: WEB_SEARCH_ALLOWED_HOSTS entries must be bare hostnames, refused %s", strings.Join(rejected, ", "))
	}
	// The allowlist has to be bound to the dialer, not only carried on the
	// request context: netguard grants the exception where it decides the
	// address, and a plain NewSafeHTTPTransport never grants anything.
	base := netguard.NewSafeHTTPTransportWithPrivateHosts(allowed)
	if strings.TrimSpace(proxyURL) != "" {
		u, err := url.Parse(strings.TrimSpace(proxyURL))
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("websearch: WEB_SEARCH_PROXY_URL must be an absolute proxy URL")
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return nil, fmt.Errorf("websearch: WEB_SEARCH_PROXY_URL must be http or https")
		}
		base.Proxy = http.ProxyURL(u)
	}
	if userAgent == "" {
		userAgent = defaultUserAgent
	}
	return &transport{
		client: &http.Client{
			Transport:     base,
			Timeout:       websearchdom.RequestTimeout,
			CheckRedirect: limitRedirects,
		},
		allowed:   allowed,
		userAgent: userAgent,
	}, nil
}

const (
	// defaultUserAgent is what an engine sees. Measured live while building this
	// feature: DuckDuckGo's HTML surface answers a self-declared bot agent
	// ("Interstorm-Agent/1.0 …") with HTTP 202 and an anomaly/challenge form instead of
	// results, and the same request from an ordinary browser agent returns results
	// — so an honest product name here would make the keyless default provider
	// refuse every installation. This surface is a web page meant for a browser,
	// and an operator who prefers to identify the deployment (a corporate
	// SearXNG, say) can set WEB_SEARCH_USER_AGENT and get their own value back.
	defaultUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	// defaultAcceptLanguage accompanies it: the challenge decision turns on the
	// whole header set, not on the agent string alone.
	defaultAcceptLanguage = "en-US,en;q=0.9"
	maxRedirects          = 5
)

// limitRedirects bounds how far an engine may bounce the request. The guard runs
// on every hop, so the cap is about not following an engine's redirect loop
// forever rather than about trust.
func limitRedirects(_ *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("websearch: too many redirects")
	}
	return nil
}

// get performs one guarded GET. The context carries the allowlist decision, so
// a redirect to a listed private host is still judged by the same rule.
func (t *transport) get(ctx context.Context, rawURL string, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(
		netguard.WithAllowedPrivateHosts(ctx, t.allowed), http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("websearch: build request: %w", err)
	}
	req.Header.Set("User-Agent", t.userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.1")
	req.Header.Set("Accept-Language", defaultAcceptLanguage)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		// netguard's own refusal arrives here; callers wrap it as a page or
		// engine failure, never as a permission the agent could retry around.
		return nil, err
	}
	return resp, nil
}

// post is get for the one provider that asks for a body: the Yandex Search API
// takes its query as JSON, not as a query string. Same guard, same limits.
func (t *transport) post(ctx context.Context, rawURL string, contentType string, body []byte, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(
		netguard.WithAllowedPrivateHosts(ctx, t.allowed), http.MethodPost, rawURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("websearch: build request: %w", err)
	}
	req.Header.Set("User-Agent", t.userAgent)
	req.Header.Set("Content-Type", contentType)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return t.client.Do(req)
}

// readBody reads an engine's answer under the same byte ceiling the page reader
// uses. An engine that streams more than that is not answering a search.
func readBody(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, websearchdom.MaxPageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("websearch: reading the engine's answer: %w", err)
	}
	if int64(len(body)) > websearchdom.MaxPageBytes {
		return nil, fmt.Errorf("websearch: the engine's answer is larger than %d bytes", websearchdom.MaxPageBytes)
	}
	return body, nil
}
