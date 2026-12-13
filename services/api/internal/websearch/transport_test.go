package websearch

// The outbound guard, exercised against the real netguard rather than a stub.
//
// These tests are the reason the feature can promise that a search result cannot
// be used to read the deployment's own network: the address rule is applied at
// dial time, the operator's allowlist narrows it for named hosts only, and even
// then only for ranges that a self-hosted engine legitimately lives in.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// privateFixtureAddress finds a hostname that resolves to a non-loopback private
// address, which is what an in-perimeter SearXNG looks like from inside a
// container. Where the environment has none, the grant test has nothing to
// assert and says so rather than passing vacuously.
func privateFixtureAddress(t *testing.T) (string, net.IP) {
	t.Helper()
	name, err := os.Hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		t.Skip("the environment gives no hostname to allowlist")
	}
	ips, err := net.LookupIP(name)
	if err != nil {
		t.Skipf("the hostname %q does not resolve: %v", name, err)
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil && v4.IsPrivate() && !v4.IsLoopback() && !v4.IsUnspecified() {
			return name, v4
		}
	}
	t.Skipf("the hostname %q resolves only to addresses the guard never grants", name)
	return "", nil
}

// privateInstance binds a fixture engine to a private, non-loopback address and
// answers with one body. The base URL names the host rather than the address,
// because the allowlist is a set of names — that is what keeps it an operator's
// decision about a service instead of a way to point at a number.
func privateInstance(t *testing.T, body string) (host, baseURL string) {
	t.Helper()
	name, ip := privateFixtureAddress(t)
	ln, err := net.Listen("tcp", ip.String()+":0")
	if err != nil {
		t.Skipf("cannot bind the fixture to %s: %v", ip, err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return name, fmt.Sprintf("http://%s:%d", name, ln.Addr().(*net.TCPAddr).Port)
}

const searXNGOneResult = `{"results":[{"title":"Страница","url":"https://example.com/a","content":"Кратко"}]}`

// TestEngineRefusesAPrivateInstanceUntilTheOperatorListsIt is the whole
// WEB_SEARCH_ALLOWED_HOSTS decision in one test: a SearXNG inside the perimeter is
// unreachable by default, a listed name reaches it, a different listed name grants
// nothing, and the answer is parsed by the same code either way.
func TestEngineRefusesAPrivateInstanceUntilTheOperatorListsIt(t *testing.T) {
	host, baseURL := privateInstance(t, searXNGOneResult)
	settings := &websearchdom.Settings{
		Enabled: true, Provider: websearchdom.ProviderSearXNG, SearXNGBaseURL: baseURL,
	}
	query := Query{Text: "учебник", Limit: 2, Settings: settings}
	ctx := context.Background()

	plain, err := NewEngine(Options{})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	results, provider, err := plain.Search(ctx, query)
	if err == nil || !IsBlocked(err) || !errors.Is(err, netguard.ErrBlocked) {
		t.Errorf("unlisted instance: got %d results and %v, want the guard's refusal", len(results), err)
	}
	if provider != websearchdom.ProviderSearXNG {
		t.Errorf("provider = %q, want the row's own name even on a failure", provider)
	}

	listed, err := NewEngine(Options{PrivateHosts: []string{strings.ToUpper(host)}})
	if err != nil {
		t.Fatalf("NewEngine with the allowlist: %v", err)
	}
	results, provider, err = listed.Search(ctx, query)
	if err != nil {
		t.Fatalf("a listed instance should answer: %v", err)
	}
	if provider != websearchdom.ProviderSearXNG || len(results) != 1 || results[0].URL != "https://example.com/a" {
		t.Fatalf("got %q and %+v, want the one page the instance serves", provider, results)
	}

	// Listing some other service buys this one nothing.
	other, err := NewEngine(Options{PrivateHosts: []string{"git.internal"}})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	if _, _, err := other.Search(ctx, query); !IsBlocked(err) {
		t.Errorf("an unrelated allowlist entry: got %v, want a refusal", err)
	}
}

func TestTransportRefusesPrivateAddresses(t *testing.T) {
	tr, err := newTransport(nil, "", "")
	if err != nil {
		t.Fatalf("newTransport: %v", err)
	}
	cases := map[string]string{
		"loopback":         "http://127.0.0.1:8080/search",
		"loopback name":    "http://localhost:8080/search",
		"rfc1918":          "http://10.0.0.9:8080/search",
		"carrier-grade":    "http://100.64.0.1:8080/search",
		"cloud metadata":   "http://169.254.169.254/latest/meta-data",
		"unique local v6":  "http://[fd00::5]:8080/search",
		"link-local":       "http://169.254.1.1/search",
		"ipv4-mapped v6":   "http://[::ffff:10.0.0.9]:8080/search",
		"6to4 to loopback": "http://[2002:7f00:1::]/search",
	}
	for name, url := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := tr.get(context.Background(), url, nil)
			if err == nil {
				t.Fatalf("%s: the request went out", url)
			}
			if !errors.Is(err, netguard.ErrBlocked) {
				t.Errorf("%s: got %v, want the guard's own refusal", url, err)
			}
			if !IsBlocked(err) {
				t.Errorf("%s: IsBlocked(%v) = false, so the caller would read it as a broken engine", url, err)
			}
		})
	}
}

// TestAllowlistedNameStillCannotReachLoopback is the boundary the operator's list
// does not move: listing a name makes its RFC 1918 answers reachable, never the
// machine the API process runs on.
func TestAllowlistedNameStillCannotReachLoopback(t *testing.T) {
	tr, err := newTransport([]string{"localhost", "ip6-localhost"}, "", "")
	if err != nil {
		t.Fatalf("newTransport rejected the operator's names: %v", err)
	}
	for _, url := range []string{"http://localhost:8080/search", "http://127.0.0.1:8080/search"} {
		if _, err := tr.get(context.Background(), url, nil); !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("%s: got %v, want a refusal even for a listed name", url, err)
		}
	}
}

func TestNewTransportRefusesMalformedOperatorSettings(t *testing.T) {
	// An IP literal or a wildcard in the allowlist is a mistake that would widen
	// the exception far past one service, so it has to stop startup.
	if _, err := newTransport([]string{"10.0.0.9"}, "", ""); err == nil ||
		!strings.Contains(err.Error(), "WEB_SEARCH_ALLOWED_HOSTS") {
		t.Errorf("an IP literal in the allowlist: got %v, want a refusal naming the variable", err)
	}
	if _, err := newTransport([]string{"*.corp.example"}, "", ""); err == nil {
		t.Error("a wildcard in the allowlist must be refused, not honoured")
	}
	if _, err := newTransport(nil, "", ""); err != nil {
		t.Errorf("an empty allowlist must build: %v", err)
	}
	for _, bad := range []string{"not a url", "socks5://proxy.corp:1080", "https://"} {
		if _, err := newTransport(nil, bad, ""); err == nil ||
			!strings.Contains(err.Error(), "WEB_SEARCH_PROXY_URL") {
			t.Errorf("proxy %q: got %v, want a refusal naming the variable", bad, err)
		}
	}
	if _, err := newTransport(nil, "  ", ""); err != nil {
		t.Errorf("a blank proxy means no proxy: %v", err)
	}
}

func TestNewTransportCarriesTheAllowlistToTheDialer(t *testing.T) {
	tr, err := newTransport([]string{"SearXNG.Corp", " git.internal "}, "", "")
	if err != nil {
		t.Fatalf("newTransport: %v", err)
	}
	if got := tr.allowed.Names(); len(got) != 2 || got[0] != "git.internal" || got[1] != "searxng.corp" {
		t.Errorf("allowed = %v, want the operator's names, canonicalised and sorted", got)
	}
	if tr.userAgent != defaultUserAgent {
		t.Errorf("userAgent = %q, want the default when the operator set none", tr.userAgent)
	}
	if tr.client.Timeout != websearchdom.RequestTimeout {
		t.Errorf("client timeout = %s, want the domain's round-trip budget", tr.client.Timeout)
	}
}

func TestLimitRedirects(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://example.com", nil)
	for n := 0; n < maxRedirects; n++ {
		via := make([]*http.Request, n)
		if err := limitRedirects(req, via); err != nil {
			t.Errorf("%d hops already taken: %v", n, err)
		}
	}
	if err := limitRedirects(req, make([]*http.Request, maxRedirects)); err == nil {
		t.Error("the redirect chain must stop at the cap")
	}
}

func TestReadBodyCapsTheAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "huge") {
			_, _ = w.Write(make([]byte, websearchdom.MaxPageBytes+1))
			return
		}
		_, _ = w.Write([]byte("small"))
	}))
	defer srv.Close()
	tr := fixtureTransport(t, srv)

	resp, err := tr.get(context.Background(), srv.URL+"/small", nil)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, err := readBody(resp.Body)
	_ = resp.Body.Close()
	if err != nil || string(body) != "small" {
		t.Fatalf("readBody = %q, %v", body, err)
	}

	resp, err = tr.get(context.Background(), srv.URL+"/huge", nil)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck // the fixture closes it anyway.
	if _, err := readBody(resp.Body); err == nil ||
		!strings.Contains(err.Error(), fmt.Sprint(websearchdom.MaxPageBytes)) {
		t.Errorf("an oversized answer must be refused with its ceiling named, got %v", err)
	}
}

func TestTransportGetSendsHeadersAndPostCarriesABody(t *testing.T) {
	var got http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = *r.Clone(r.Context())
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	tr := fixtureTransport(t, srv)

	if _, err := tr.get(context.Background(), srv.URL, map[string]string{"Referer": srv.URL}); err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Header.Get("Referer") != srv.URL {
		t.Errorf("Referer = %q", got.Header.Get("Referer"))
	}
	if !strings.Contains(got.Header.Get("Accept"), "text/html") {
		t.Errorf("Accept = %q, want html first", got.Header.Get("Accept"))
	}

	resp, err := tr.post(context.Background(), srv.URL, "application/json", []byte(`{"a":1}`), map[string]string{"Authorization": "Api-Key k"})
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	_ = resp.Body.Close()
	if got.Method != http.MethodPost || got.Header.Get("Authorization") != "Api-Key k" {
		t.Errorf("post headers = %s %q", got.Method, got.Header.Get("Authorization"))
	}
}

func TestTransportRejectsAnUnparsableURL(t *testing.T) {
	tr, err := newTransport(nil, "", "")
	if err != nil {
		t.Fatalf("newTransport: %v", err)
	}
	if _, err := tr.get(context.Background(), "http://exa mple.com/search?q=1", nil); err == nil {
		t.Error("a URL the request builder refuses must not be attempted")
	}
}
