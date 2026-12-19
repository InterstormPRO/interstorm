package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
)

// ---------------------------------------------------------------------------
// Site import by URL (growth-plan slice L, decision 13)
// ---------------------------------------------------------------------------

// fakeSiteImportSvc implements the import routes' methods; embedding
// sitedom.Service keeps the rest of the interface satisfied, and the routes
// under test never call it.
type fakeSiteImportSvc struct {
	sitedom.Service
	discover func(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) ([]sitedom.SiteImportPage, error)
	start    func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.ImportSiteInput) (*sitedom.SiteImport, error)
	list     func(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteImport, error)
	get      func(ctx context.Context, projectID, siteID, importID uuid.UUID) (*sitedom.SiteImport, error)

	lastRawURL    string
	lastIn        sitedom.ImportSiteInput
	lastSite      uuid.UUID
	lastImport    uuid.UUID
	lastLimit     int
	lastOffset    int
	discoverCalls int
	startCalls    int
}

func (f *fakeSiteImportSvc) DiscoverSiteImport(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) ([]sitedom.SiteImportPage, error) {
	f.discoverCalls++
	f.lastRawURL = rawURL
	f.lastSite = siteID
	if f.discover != nil {
		return f.discover(ctx, projectID, siteID, rawURL)
	}
	return nil, sitedom.ErrImportUnreachable
}

func (f *fakeSiteImportSvc) StartSiteImport(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.ImportSiteInput) (*sitedom.SiteImport, error) {
	f.startCalls++
	f.lastIn = in
	f.lastSite = siteID
	if f.start != nil {
		return f.start(ctx, projectID, siteID, in)
	}
	return nil, sitedom.ErrSiteNotFound
}

func (f *fakeSiteImportSvc) ListSiteImports(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteImport, error) {
	f.lastLimit, f.lastOffset = limit, offset
	if f.list != nil {
		return f.list(ctx, projectID, siteID, limit, offset)
	}
	return nil, nil
}

func (f *fakeSiteImportSvc) GetSiteImport(ctx context.Context, projectID, siteID, importID uuid.UUID) (*sitedom.SiteImport, error) {
	f.lastSite, f.lastImport = siteID, importID
	if f.get != nil {
		return f.get(ctx, projectID, siteID, importID)
	}
	return nil, sitedom.ErrImportNotFound
}

func newSiteImportRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Post("/projects/{projectId}/sites/{siteId}/imports/discover", h.DiscoverSiteImport)
	r.Post("/projects/{projectId}/sites/{siteId}/imports", h.StartSiteImport)
	r.Get("/projects/{projectId}/sites/{siteId}/imports", h.ListSiteImports)
	r.Get("/projects/{projectId}/sites/{siteId}/imports/{importId}", h.GetSiteImport)
	return r
}

// importRow is a ledger row in the shape the wizard reads back.
func importRow(siteID uuid.UUID, status string) *sitedom.SiteImport {
	now := time.Now().UTC()
	msg := "the source site is not answering"
	return &sitedom.SiteImport{
		ID: uuid.New(), SiteID: siteID, SourceURL: "https://old.example", Collection: "posts",
		Status: status, TotalCount: 2, ImportedCount: 1,
		Pages: []sitedom.SiteImportPageResult{
			{SourceURL: "https://old.example/about", EntryPath: "about.md", Title: "About", Images: 1},
			{SourceURL: "https://old.example/gone", Error: "404 not found"},
		},
		ErrorMessage: &msg,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

func TestDiscoverSiteImport_ReturnsThePageTree(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteImportSvc{
		discover: func(_ context.Context, _, _ uuid.UUID, _ string) ([]sitedom.SiteImportPage, error) {
			return []sitedom.SiteImportPage{
				{URL: "https://old.example/", Path: "", Title: "Home", Kind: sitedom.ImportPageKindPage},
				{URL: "https://old.example/blog", Path: "/blog", Title: "Blog", Depth: 1, Kind: sitedom.ImportPageKindCatalog},
				{URL: "https://old.example/blog/hello", Path: "/blog/hello", Title: "Hello", Depth: 2, Parent: "/blog", Kind: sitedom.ImportPageKindPage},
			}, nil
		},
	}
	r := newSiteImportRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/imports/discover", projectID, siteID),
		jsonBody(t, map[string]any{"source_url": "old.example"}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.DiscoverImportResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if svc.discoverCalls != 1 || svc.lastRawURL != "old.example" || svc.lastSite != siteID {
		t.Fatalf("service calls = %d (%q, site %s)", svc.discoverCalls, svc.lastRawURL, svc.lastSite)
	}
	// The tree arrives whole: the wizard renders depth, parent and the catalog
	// kind without recomputing any of it.
	if len(env.Data.Pages) != 3 {
		t.Fatalf("pages = %+v", env.Data.Pages)
	}
	if env.Data.Pages[1].Kind != sitedom.ImportPageKindCatalog || env.Data.Pages[2].Parent != "/blog" {
		t.Fatalf("tree = %+v", env.Data.Pages)
	}
}

// The three ways a source can fail to be crawlable read differently to the user,
// and the wizard's copy depends on that distinction.
func TestDiscoverSiteImport_MapsSourceFailures(t *testing.T) {
	cases := []struct {
		err  error
		code int
		want string
	}{
		{sitedom.ErrImportURLInvalid, http.StatusBadRequest, "SITE_IMPORT_URL_INVALID"},
		{sitedom.ErrImportUnreachable, http.StatusBadGateway, "SITE_IMPORT_UNREACHABLE"},
		{sitedom.ErrImportNothingDiscovered, http.StatusUnprocessableEntity, "SITE_IMPORT_NOTHING_DISCOVERED"},
		{sitedom.ErrImportBlockedByRobots, http.StatusForbidden, "SITE_IMPORT_ROBOTS_BLOCKED"},
		{sitedom.ErrSiteNotFound, http.StatusNotFound, "SITE_NOT_FOUND"},
	}
	for _, c := range cases {
		svc := &fakeSiteImportSvc{
			discover: func(context.Context, uuid.UUID, uuid.UUID, string) ([]sitedom.SiteImportPage, error) {
				return nil, c.err
			},
		}
		r := newSiteImportRouter(svc)
		w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/imports/discover", uuid.New(), uuid.New()),
			jsonBody(t, map[string]any{"source_url": "https://old.example"}))
		if w.Code != c.code {
			t.Errorf("%v: expected %d, got %d: %s", c.err, c.code, w.Code, w.Body.String())
			continue
		}
		if got := errorCode(t, w); got != c.want {
			t.Errorf("%v: unexpected error_code %s, want %s", c.err, got, c.want)
		}
	}
}

func TestDiscoverSiteImport_RejectsMalformedBody(t *testing.T) {
	svc := &fakeSiteImportSvc{}
	r := newSiteImportRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/imports/discover", uuid.New(), uuid.New()),
		bytes.NewBufferString("{not json"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.discoverCalls != 0 {
		t.Fatal("a body that cannot be read must not reach the service")
	}
}

func TestStartSiteImport_QueuesThePass(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	row := importRow(siteID, sitedom.ImportStatusPending)
	row.ErrorMessage = nil
	svc := &fakeSiteImportSvc{
		start: func(_ context.Context, _, _ uuid.UUID, _ sitedom.ImportSiteInput) (*sitedom.SiteImport, error) {
			return row, nil
		},
	}
	r := newSiteImportRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/imports", projectID, siteID),
		jsonBody(t, map[string]any{
			"source_url": "https://old.example",
			"pages":      []string{"https://old.example/", "/about"},
			"collection": "posts",
		}))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteImportResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.ID != row.ID || env.Data.Status != sitedom.ImportStatusPending || env.Data.TotalCount != 2 {
		t.Fatalf("payload = %+v", env.Data)
	}
	if svc.startCalls != 1 {
		t.Fatalf("service calls = %d", svc.startCalls)
	}
	// The selection travels as the user made it: order kept, collection honored.
	if len(svc.lastIn.Pages) != 2 || svc.lastIn.Pages[1] != "/about" || svc.lastIn.Collection != "posts" {
		t.Fatalf("input not forwarded: %+v", svc.lastIn)
	}
	if svc.lastIn.CreatedBy == nil {
		t.Fatal("the import must record who asked for it")
	}
}

// The HTML migration mode (000145): the wizard's selector rides the same
// POST, the service validates it and the ledger row answers with the mode so
// the history can label the pass.
func TestStartSiteImport_ForwardsHTMLMode(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	row := importRow(siteID, sitedom.ImportStatusPending)
	row.ErrorMessage = nil
	row.Mode = sitedom.ImportModeHTML
	svc := &fakeSiteImportSvc{
		start: func(_ context.Context, _, _ uuid.UUID, _ sitedom.ImportSiteInput) (*sitedom.SiteImport, error) {
			return row, nil
		},
	}
	r := newSiteImportRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/imports", projectID, siteID),
		jsonBody(t, map[string]any{
			"source_url": "https://old.example",
			"pages":      []string{"https://old.example/"},
			"mode":       "html",
		}))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastIn.Mode != sitedom.ImportModeHTML {
		t.Fatalf("input mode not forwarded: %+v", svc.lastIn)
	}
	var env struct {
		Data dto.SiteImportResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.Mode != sitedom.ImportModeHTML {
		t.Fatalf("payload mode = %q, want %q", env.Data.Mode, sitedom.ImportModeHTML)
	}
}

func TestStartSiteImport_MapsRequestFailures(t *testing.T) {
	cases := []struct {
		err  error
		code int
		want string
	}{
		{sitedom.ErrImportURLInvalid, http.StatusBadRequest, "SITE_IMPORT_URL_INVALID"},
		{sitedom.ErrImportPagesInvalid, http.StatusBadRequest, "SITE_IMPORT_PAGES_INVALID"},
		{sitedom.ErrImportModeInvalid, http.StatusBadRequest, "SITE_IMPORT_MODE_INVALID"},
		{sitedom.ErrImportInFlight, http.StatusConflict, "SITE_IMPORT_IN_PROGRESS"},
		{sitedom.ErrSiteNotReady, http.StatusConflict, "SITE_NOT_READY"},
		{sitedom.ErrImportFailed, http.StatusBadGateway, "SITE_IMPORT_FAILED"},
	}
	for _, c := range cases {
		svc := &fakeSiteImportSvc{
			start: func(context.Context, uuid.UUID, uuid.UUID, sitedom.ImportSiteInput) (*sitedom.SiteImport, error) {
				return nil, c.err
			},
		}
		r := newSiteImportRouter(svc)
		w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/imports", uuid.New(), uuid.New()),
			jsonBody(t, map[string]any{"source_url": "https://old.example", "pages": []string{"/about"}}))
		if w.Code != c.code {
			t.Errorf("%v: expected %d, got %d: %s", c.err, c.code, w.Code, w.Body.String())
			continue
		}
		if got := errorCode(t, w); got != c.want {
			t.Errorf("%v: unexpected error_code %s, want %s", c.err, got, c.want)
		}
	}
}

func TestListSiteImports_Paginates(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteImportSvc{
		list: func(context.Context, uuid.UUID, uuid.UUID, int, int) ([]*sitedom.SiteImport, error) {
			return []*sitedom.SiteImport{importRow(siteID, sitedom.ImportStatusSuccess)}, nil
		},
	}
	r := newSiteImportRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/imports?page_size=5&page=2", projectID, siteID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data struct {
			Items    []dto.SiteImportResponse `json:"items"`
			PageSize int                      `json:"page_size"`
			Page     int                      `json:"page"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if len(env.Data.Items) != 1 || env.Data.Items[0].ImportedCount != 1 {
		t.Fatalf("items = %+v", env.Data.Items)
	}
	// The per-page report rides along, so the panel can show which page was
	// skipped without a second request.
	if got := env.Data.Items[0].Pages[1].Error; got == "" {
		t.Fatalf("page report = %+v", env.Data.Items[0].Pages)
	}
	if svc.lastLimit != 5 || svc.lastOffset != 5 {
		t.Fatalf("paging = limit %d offset %d, want 5/5", svc.lastLimit, svc.lastOffset)
	}
	if env.Data.PageSize != 5 || env.Data.Page != 2 {
		t.Fatalf("echo = %+v", env.Data)
	}
}

func TestGetSiteImport_ReadsOneRow(t *testing.T) {
	projectID, siteID, importID := uuid.New(), uuid.New(), uuid.New()
	row := importRow(siteID, sitedom.ImportStatusRunning)
	svc := &fakeSiteImportSvc{
		get: func(_ context.Context, _, _ uuid.UUID, id uuid.UUID) (*sitedom.SiteImport, error) {
			if id != importID {
				return nil, sitedom.ErrImportNotFound
			}
			return row, nil
		},
	}
	r := newSiteImportRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/imports/%s", projectID, siteID, importID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteImportResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.Status != sitedom.ImportStatusRunning || env.Data.Collection != "posts" {
		t.Fatalf("payload = %+v", env.Data)
	}

	// A row the site never had is missing, not forbidden — the wizard's poll
	// stops instead of leaking that the id exists elsewhere.
	missing := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/imports/%s", projectID, siteID, uuid.New()), nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", missing.Code, missing.Body.String())
	}
	if code := errorCode(t, missing); code != "SITE_IMPORT_NOT_FOUND" {
		t.Fatalf("unexpected error_code %s", code)
	}

	bad := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/imports/not-a-uuid", projectID, siteID), nil)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a malformed id, got %d: %s", bad.Code, bad.Body.String())
	}
}
