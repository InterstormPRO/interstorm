package websearch

// The paid index, against a fixture that speaks its envelope.
//
// Yandex is the one provider that bills per request, so its tests are also about
// what is sent: the index the administrator chose, the page size the caller asked
// for, and a query short enough that the API does not refuse it. The answer is a
// Base64 XML document inside JSON, and its two shapes of text block — plain
// chardata and <word> children — both have to reduce to readable prose without
// the <mark> markup the engine puts around matched words.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// yandexEnvelopeJSON wraps an XML payload the way the Search API v2 does.
func yandexEnvelopeJSON(t *testing.T, payload string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{
		"rawData": base64.StdEncoding.EncodeToString([]byte(payload)),
		"id":      "req-1",
	})
	if err != nil {
		t.Fatalf("build the envelope: %v", err)
	}
	return string(raw)
}

// yandexDocs is one ru-index payload: a doc with a plain title and headline, a doc
// whose text arrives as nested and marked <word> blocks, and a site-section entry
// with no address of its own, which cannot be cited and must not be returned.
const yandexDocs = `<?xml version="1.0" encoding="UTF-8"?>
<yandexresult><response request-id="r1"><error code="0"><text></text></error>
<docs kind="main"><request><query><word text="учебник"/></query></request>
<doc id="1"><title>Первый документ</title><url>https://example.ru/one</url>
	<headline>Кратко о первом</headline></doc>
<doc id="2"><title><web>Второй документ</web></title>
	<url>https://example.ru/two?from=search</url>
	<headline><word title="Слово"/><word>обычный <mark>текст</mark></word></headline></doc>
<doc id="3"><title>Раздел сайта</title><headline>без адреса</headline></doc>
</docs></response></yandexresult>`

func newYandexFixture(t *testing.T, status int, body string) (*yandexSearch, func() (*http.Request, yandexRequest)) {
	t.Helper()
	var (
		seen    http.Request
		payload yandexRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = *r.Clone(r.Context())
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &payload)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	y := &yandexSearch{t: fixtureTransport(t, srv), apiKey: "test-key", folderID: "folder-1", endpoint: srv.URL}
	return y, func() (*http.Request, yandexRequest) { return &seen, payload }
}

func TestYandexSearchParsesTheXMLInsideItsEnvelope(t *testing.T) {
	y, request := newYandexFixture(t, http.StatusOK, yandexEnvelopeJSON(t, yandexDocs))
	results, err := y.Search(context.Background(), "учебник физики", 2, &websearchdom.Settings{
		Provider: websearchdom.ProviderYandex, YandexIndex: "ru",
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want the 2 documents that have an address: %+v", len(results), results)
	}
	if results[0].Title != "Первый документ" || results[0].URL != "https://example.ru/one" {
		t.Errorf("first result = %+v", results[0])
	}
	if results[0].Snippet != "Кратко о первом" {
		t.Errorf("first snippet = %q", results[0].Snippet)
	}
	// A title carried by a nested element keeps its text and loses its markup, and
	// the query string stays part of the citation.
	if results[1].Title != "Второй документ" {
		t.Errorf("second title = %q, want the nested text with no markup", results[1].Title)
	}
	if results[1].URL != "https://example.ru/two?from=search" {
		t.Errorf("second url = %q", results[1].URL)
	}
	// The <mark> around a matched word must not delete the word: chardata alone
	// would give "Слово обычный" and leave a hole where "текст" belongs.
	if !strings.Contains(results[1].Snippet, "Слово") || !strings.Contains(results[1].Snippet, "обычный текст") ||
		strings.ContainsAny(results[1].Snippet, "<>") {
		t.Errorf("second snippet = %q, want the words joined, the marked word kept and no markup", results[1].Snippet)
	}

	req, body := request()
	if req.Method != http.MethodPost {
		t.Errorf("method = %s, want POST", req.Method)
	}
	if got := req.Header.Get("Authorization"); got != "Api-Key test-key" {
		t.Errorf("Authorization = %q, want the key in the API's own form", got)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	if body.Query.QueryText != "учебник физики" {
		t.Errorf("queryText = %q", body.Query.QueryText)
	}
	if body.Query.SearchType != "SEARCH_TYPE_RU" || body.L10n != "LOCALIZATION_RU" {
		t.Errorf("index mapping = %q / %q, want the ru pair", body.Query.SearchType, body.L10n)
	}
	if body.GroupSpec.GroupsOnPage != "2" {
		t.Errorf("groupsOnPage = %q, want the caller's cap: every group is billed", body.GroupSpec.GroupsOnPage)
	}
	if body.ResponseFormat != "FORMAT_XML" || body.FolderID != "folder-1" {
		t.Errorf("envelope fields = %+v, want the xml format and the configured folder", body)
	}
}

func TestYandexIndexes(t *testing.T) {
	cases := []struct {
		in         string
		searchType string
		l10n       string
	}{
		{"", "SEARCH_TYPE_RU", "LOCALIZATION_RU"},
		{"ru", "SEARCH_TYPE_RU", "LOCALIZATION_RU"},
		{"RU", "SEARCH_TYPE_RU", "LOCALIZATION_RU"},
		{"tr", "SEARCH_TYPE_TR", "LOCALIZATION_TR"},
		{"world", "SEARCH_TYPE_COM", "LOCALIZATION_EN"},
		{"en", "SEARCH_TYPE_COM", "LOCALIZATION_EN"},
		{" world ", "SEARCH_TYPE_COM", "LOCALIZATION_EN"},
		{"bogus", "SEARCH_TYPE_RU", "LOCALIZATION_RU"},
	}
	for _, c := range cases {
		gotType, gotL10n := yandexIndexes(&websearchdom.Settings{YandexIndex: c.in})
		if gotType != c.searchType || gotL10n != c.l10n {
			t.Errorf("yandexIndexes(%q) = %q, %q; want %q, %q", c.in, gotType, gotL10n, c.searchType, c.l10n)
		}
	}
	if gotType, _ := yandexIndexes(nil); gotType != "SEARCH_TYPE_RU" {
		t.Errorf("a missing row must default to the ru index, got %q", gotType)
	}
}

func TestYandexStatuses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		check  func(error) bool
		hint   string
	}{
		{
			name:   "code 15 is the engine answering with nothing",
			status: http.StatusOK,
			body:   yandexEnvelopeJSON(t, `<yandexresult><response><error code="15"><text>Нет результатов</text></error><docs></docs></response></yandexresult>`),
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrEmpty) },
			hint:   "ErrEmpty: the account works, the topic is just thin",
		},
		{
			name:   "a payload with no documents at all is empty too",
			status: http.StatusOK,
			body:   yandexEnvelopeJSON(t, `<yandexresult><response><docs><doc><title>без адреса</title></doc></docs></response></yandexresult>`),
			check:  func(err error) bool { return errors.Is(err, websearchdom.ErrEmpty) },
			hint:   "ErrEmpty",
		},
		{
			name:   "an application error is the engine's answer, not a refusal of us",
			status: http.StatusOK,
			body:   yandexEnvelopeJSON(t, `<yandexresult><response><error code="7"><text>Неверный параметр</text></error></response></yandexresult>`),
			check: func(err error) bool {
				return err != nil && strings.Contains(err.Error(), "Неверный параметр") &&
					!IsBlocked(err) && !errors.Is(err, websearchdom.ErrEmpty)
			},
			hint: "a provider-side failure quoting the engine",
		},
		{
			name:   "an error code with no text still names itself",
			status: http.StatusOK,
			body:   yandexEnvelopeJSON(t, `<yandexresult><response><error code="9"></error></response></yandexresult>`),
			check: func(err error) bool {
				return err != nil && strings.Contains(err.Error(), "9") && !IsBlocked(err)
			},
			hint: "a provider-side failure naming the code",
		},
		{
			name:   "a 401 is the key",
			status: http.StatusUnauthorized,
			body:   `{"detail":"unauthorized"}`,
			check: func(err error) bool {
				return errors.Is(err, websearchdom.ErrBlocked) && strings.Contains(err.Error(), "key")
			},
			hint: "ErrBlocked naming the key, so the settings page says what to fix",
		},
		{
			name:   "a 429 is the quota",
			status: http.StatusTooManyRequests,
			body:   ``,
			check: func(err error) bool {
				return errors.Is(err, websearchdom.ErrBlocked) && strings.Contains(err.Error(), "rate-limited")
			},
			hint: "ErrBlocked saying the deployment was rate-limited",
		},
		{
			name:   "an envelope with no payload is not an empty web",
			status: http.StatusOK,
			body:   `{"id":"req-2"}`,
			check: func(err error) bool {
				return err != nil && strings.Contains(err.Error(), "no payload") && !IsBlocked(err) && !errors.Is(err, websearchdom.ErrEmpty)
			},
			hint: "a provider-side failure",
		},
		{
			name:   "a payload that is not base64",
			status: http.StatusOK,
			body:   `{"rawData":"not base64 !!!"}`,
			check: func(err error) bool {
				return err != nil && strings.Contains(err.Error(), "base64") && !IsBlocked(err)
			},
			hint: "a provider-side failure",
		},
		{
			name:   "an answer that is not the envelope",
			status: http.StatusOK,
			body:   `<html>a captive portal</html>`,
			check: func(err error) bool {
				return err != nil && !IsBlocked(err) && !errors.Is(err, websearchdom.ErrEmpty)
			},
			hint: "a provider-side failure",
		},
		{
			name:   "a 503 is the service being down",
			status: http.StatusServiceUnavailable,
			body:   ``,
			check: func(err error) bool {
				return err != nil && !IsBlocked(err) && !errors.Is(err, websearchdom.ErrEmpty)
			},
			hint: "a provider-side failure",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			y, _ := newYandexFixture(t, c.status, c.body)
			_, err := y.Search(context.Background(), "q", 5, nil)
			if !c.check(err) {
				t.Fatalf("got %v, want %s", err, c.hint)
			}
		})
	}
}

// TestYandexTrimsAnOverlongQuery: the API refuses more than 400 characters, and a
// model that pasted a paragraph into `query` is a realistic caller. Refusing the
// whole search over it would read as a broken deployment.
func TestYandexTrimsAnOverlongQuery(t *testing.T) {
	y, request := newYandexFixture(t, http.StatusOK, yandexEnvelopeJSON(t, yandexDocs))
	long := strings.Repeat("длинно", 200) // 1200 runes of two-byte Cyrillic.
	if _, err := y.Search(context.Background(), long, 2, nil); err != nil {
		t.Fatalf("Search: %v", err)
	}
	_, body := request()
	runes := []rune(body.Query.QueryText)
	if len(runes) != 400 {
		t.Errorf("queryText is %d runes, want the API's 400-rune ceiling", len(runes))
	}
	if !utf8.ValidString(body.Query.QueryText) {
		t.Error("trimming must land on a rune boundary")
	}
}
