package webfetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	knowledgedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/knowledge"
)

// The fetcher is the one place in the product that issues a request shaped by
// a user, so its refusals are the point of these tests: a private address, a
// non-text document and an oversized body must all be rejected before they
// reach anything that would index them.

func TestNormalizeURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		ok   bool
	}{
		{"keeps the path and query", "https://Example.COM/docs/a?page=2", "https://example.com/docs/a?page=2", true},
		{"drops the fragment", "https://example.com/docs#install", "https://example.com/docs", true},
		{"trims the field", "  http://example.com/  ", "http://example.com/", true},
		{"rejects another scheme", "ftp://example.com/docs", "", false},
		{"rejects a bare host", "example.com/docs", "", false},
		{"rejects an empty link", "   ", "", false},
		{"rejects a hostless link", "https:///docs", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeURL(tc.in)
			if tc.ok {
				if err != nil || got != tc.want {
					t.Fatalf("NormalizeURL(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
				}
				return
			}
			if !errors.Is(err, knowledgedom.ErrSourceInvalid) {
				t.Fatalf("NormalizeURL(%q) = %q, %v; want ErrSourceInvalid", tc.in, got, err)
			}
		})
	}
}

func TestFetch_RefusesAddressesOutsideThePublicInternet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<p>internal wiki</p>"))
	}))
	t.Cleanup(srv.Close)

	f := New()
	for _, target := range []string{
		srv.URL + "/docs",                          // loopback: the test server itself
		"http://169.254.169.254/latest/meta-data/", // cloud metadata
		"http://10.0.0.5/internal",                 // RFC 1918
		"http://[::1]:8080/local",                  // IPv6 loopback
	} {
		if _, err := f.Fetch(context.Background(), target); !errors.Is(err, knowledgedom.ErrSourceUnreachable) {
			t.Errorf("Fetch(%s) = %v; want ErrSourceUnreachable", target, err)
		}
	}
}

func TestFetch_ExtractsAPageWhenTheAddressIsAllowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Deploy guide</title></head>
			<body><nav>menu</nav><h2>Steps</h2><p>Run make deploy.</p></body></html>`))
	}))
	t.Cleanup(srv.Close)

	f := NewWithOptions(Options{AllowPrivate: true})
	page, err := f.Fetch(context.Background(), srv.URL+"/docs#install")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if page.URL != srv.URL+"/docs" {
		t.Fatalf("page URL = %q, want the fetched address without its fragment", page.URL)
	}
	if page.Title != "Deploy guide" {
		t.Fatalf("title = %q", page.Title)
	}
	if want := "Steps\nRun make deploy."; page.Text != want {
		t.Fatalf("text = %q, want %q", page.Text, want)
	}
}

func TestFetch_RefusesWhatIsNotATextPage(t *testing.T) {
	cases := map[string]struct {
		contentType string
		body        string
		want        error
	}{
		"pdf":        {"application/pdf", "%PDF-1.7", knowledgedom.ErrSourceInvalid},
		"image":      {"image/png", "\x89PNG", knowledgedom.ErrSourceInvalid},
		"html shell": {"text/html", `<html><body><script>boot()</script></body></html>`, knowledgedom.ErrSourceInvalid},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			f := NewWithOptions(Options{AllowPrivate: true})
			if _, err := f.Fetch(context.Background(), srv.URL+"/doc"); !errors.Is(err, tc.want) {
				t.Fatalf("fetch = %v; want %v", err, tc.want)
			}
		})
	}
}

func TestFetch_RejectsAPageOverTheLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<p>" + strings.Repeat("x", 4096) + "</p>"))
	}))
	t.Cleanup(srv.Close)

	f := NewWithOptions(Options{AllowPrivate: true, MaxBytes: 1024})
	if _, err := f.Fetch(context.Background(), srv.URL+"/big"); !errors.Is(err, knowledgedom.ErrSourceTooLarge) {
		t.Fatalf("fetch = %v; want ErrSourceTooLarge", err)
	}
}

func TestFetch_PlainTextIsNamedAfterItsAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("line one\r\n\r\nline two\r\n"))
	}))
	t.Cleanup(srv.Close)

	f := NewWithOptions(Options{AllowPrivate: true})
	page, err := f.Fetch(context.Background(), srv.URL+"/notes/changelog.txt")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if page.Title != "changelog.txt" {
		t.Fatalf("title = %q, want the last path segment", page.Title)
	}
	if want := "line one\n\nline two"; page.Text != want {
		t.Fatalf("text = %q, want %q", page.Text, want)
	}
}

func TestFetch_ReportsAnErrorStatusAsUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	f := NewWithOptions(Options{AllowPrivate: true})
	if _, err := f.Fetch(context.Background(), srv.URL+"/missing"); !errors.Is(err, knowledgedom.ErrSourceUnreachable) {
		t.Fatalf("fetch = %v; want ErrSourceUnreachable", err)
	}
}

func TestIsPublic(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8":              true,
		"203.0.113.10":         true,
		"127.0.0.1":            false,
		"10.1.2.3":             false,
		"172.16.0.1":           false,
		"192.168.1.1":          false,
		"169.254.169.254":      false,
		"0.0.0.0":              false,
		"::1":                  false,
		"::ffff:10.0.0.1":      false,
		"2001:4860:4860::8888": true,
	}
	for raw, want := range cases {
		if got := isPublic(net.ParseIP(raw)); got != want {
			t.Errorf("isPublic(%s) = %v, want %v", raw, got, want)
		}
	}
	if isPublic(nil) {
		t.Error("isPublic(nil) = true, want false")
	}
}
