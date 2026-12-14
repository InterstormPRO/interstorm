package drive

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// newTestClient points a client at srv, whose URL also stands in for the
// pre-signed download host.
func newTestClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New(Config{APIBaseURL: srv.URL, HTTPClient: srv.Client()}), srv
}

func TestListPage_PublicSourceAsksByLink(t *testing.T) {
	var gotQuery url.Values
	var gotAuth string
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/v1/disk/public/resources" {
			t.Errorf("path = %s, want the public resources endpoint", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"_embedded":{"total":2,"limit":100,"offset":0,"items":[
			{"name":"a.pdf","path":"/a.pdf","type":"file","size":10,"md5":"m1","modified":"2026-01-02T03:04:05Z"},
			{"name":"sub","path":"/sub","type":"dir"}
		]}}`))
	})

	page, err := client.ListPage(context.Background(),
		Source{PublicKey: "https://disk.yandex.ru/d/abc"}, "sub", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery.Get("public_key") != "https://disk.yandex.ru/d/abc" {
		t.Fatalf("public_key = %q", gotQuery.Get("public_key"))
	}
	if gotQuery.Get("path") != "/sub" {
		t.Fatalf("path = %q, want the folder inside the published tree", gotQuery.Get("path"))
	}
	if gotQuery.Get("fields") != listingFields {
		t.Fatalf("fields = %q", gotQuery.Get("fields"))
	}
	if gotAuth != "" {
		t.Fatalf("a public listing carried an Authorization header: %q", gotAuth)
	}
	if len(page.Items) != 2 || page.Total != 2 {
		t.Fatalf("page = %+v", page)
	}
	if page.Items[0].IsDir || page.Items[0].Checksum != "m1" {
		t.Fatalf("item = %+v", page.Items[0])
	}
	if !page.Items[0].Modified.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("modified = %v", page.Items[0].Modified)
	}
	if !page.Items[1].IsDir {
		t.Fatalf("a folder was listed as a file: %+v", page.Items[1])
	}
}

func TestListPage_TokenSourceUsesDiskPath(t *testing.T) {
	var gotQuery url.Values
	var gotAuth string
	client, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"_embedded":{"items":[]}}`))
	})

	if _, err := client.ListPage(context.Background(), Source{Token: "tok"}, "Inbox", 0, 50); err != nil {
		t.Fatal(err)
	}
	if gotQuery.Get("path") != "disk:/Inbox" {
		t.Fatalf("path = %q, want the normalized disk path", gotQuery.Get("path"))
	}
	if gotAuth != "OAuth tok" {
		t.Fatalf("authorization = %q", gotAuth)
	}
}

func TestListPage_MapsProviderRefusals(t *testing.T) {
	cases := []struct {
		status int
		want   error
	}{
		{http.StatusUnauthorized, ErrAccessRevoked},
		{http.StatusForbidden, ErrAccessRevoked},
		{http.StatusNotFound, ErrNotFound},
		{http.StatusTooManyRequests, ErrRateLimited},
	}
	for _, tc := range cases {
		client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"error":"Err","description":"no"}`))
		})
		_, err := client.ListPage(context.Background(), Source{Token: "tok"}, "", 0, 10)
		if !errors.Is(err, tc.want) {
			t.Fatalf("status %d: err = %v, want %v", tc.status, err, tc.want)
		}
	}
}

func TestDownload_RefusesTooLargeBeforeCalling(t *testing.T) {
	calls := 0
	client, _ := newTestClient(t, func(http.ResponseWriter, *http.Request) { calls++ })

	_, _, err := client.Download(context.Background(), Source{Token: "tok"},
		Item{Path: "disk:/big.zip", Size: 1024}, 10)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if calls != 0 {
		t.Fatalf("the provider was called %d times, want none", calls)
	}
}

func TestDownload_FetchesTheSignedHref(t *testing.T) {
	var srv *httptest.Server
	var hrefAuth string
	handler := func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/disk/resources/download":
			_, _ = w.Write([]byte(`{"href":"` + srv.URL + `/bytes"}`))
		case "/bytes":
			hrefAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("payload"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
	var client *Client
	client, srv = newTestClient(t, handler)

	data, contentType, err := client.Download(context.Background(), Source{Token: "tok"},
		Item{Path: "disk:/a.pdf", Size: 7}, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "payload" || contentType != "application/pdf" {
		t.Fatalf("data = %q, type = %q", data, contentType)
	}
	if hrefAuth != "" {
		t.Fatalf("the signed href request carried the token: %q", hrefAuth)
	}
}

func TestDownload_CatchesUnderReportedSize(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bytes" {
			_, _ = w.Write([]byte("0123456789"))
			return
		}
		_, _ = w.Write([]byte(`{"href":"` + srv.URL + `/bytes"}`))
	}))
	defer srv.Close()
	client := New(Config{APIBaseURL: srv.URL, HTTPClient: srv.Client()})

	_, _, err := client.Download(context.Background(), Source{Token: "tok"},
		Item{Path: "disk:/a.bin"}, 5)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge for an under-reported size", err)
	}
}

func TestAccount_ReportsLogin(t *testing.T) {
	client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"user":{"login":"ivan.petrov","display_name":"Ivan"}}`))
	})
	info, err := client.Account(context.Background(), "tok")
	if err != nil {
		t.Fatal(err)
	}
	if info.Login != "ivan.petrov" || info.Display != "Ivan" {
		t.Fatalf("info = %+v", info)
	}
}

func TestAccount_RejectsAnswerWithoutLogin(t *testing.T) {
	client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"user":{}}`))
	})
	_, err := client.Account(context.Background(), "tok")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestOAuthConfigured(t *testing.T) {
	if New(Config{}).OAuthConfigured() {
		t.Fatal("a client without an application must not offer consent")
	}
	client := New(Config{ClientID: "id", ClientSecret: "secret", RedirectURL: "https://interstorm.example/api/v1/drive/oauth/callback"})
	if !client.OAuthConfigured() {
		t.Fatal("a configured client must offer consent")
	}
	authorize := client.AuthorizeURL("state-1")
	if !strings.Contains(authorize, "state=state-1") || !strings.Contains(authorize, "force_confirm=yes") {
		t.Fatalf("authorize url = %q", authorize)
	}
}
