package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
)

// ---------------------------------------------------------------------------
// Site pages: the inventory's chrome flags and the per-page toggle
// ---------------------------------------------------------------------------

// fakeSitePageSvc implements the two page routes under test; embedding
// sitedom.Service keeps the rest of the interface satisfied — the handler
// never calls them on these routes.
type fakeSitePageSvc struct {
	sitedom.Service
	list   func(ctx context.Context, projectID, siteID uuid.UUID) ([]sitedom.SitePage, error)
	chrome func(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageChromeInput) (*sitedom.SitePage, error)

	lastIn    sitedom.SitePageChromeInput
	calls     int
	lastSite  uuid.UUID
	lastProj  uuid.UUID
	listCalls int
}

func (f *fakeSitePageSvc) ListSitePages(ctx context.Context, projectID, siteID uuid.UUID) ([]sitedom.SitePage, error) {
	f.listCalls++
	if f.list != nil {
		return f.list(ctx, projectID, siteID)
	}
	return nil, sitedom.ErrSiteNotFound
}

func (f *fakeSitePageSvc) SetSitePageChrome(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageChromeInput) (*sitedom.SitePage, error) {
	f.calls++
	f.lastIn = in
	f.lastProj, f.lastSite = projectID, siteID
	if f.chrome != nil {
		return f.chrome(ctx, projectID, siteID, actorID, in)
	}
	return nil, sitedom.ErrSitePageMissing
}

func newSitePagesRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Get("/projects/{projectId}/sites/{siteId}/pages", h.ListSitePages)
	r.Patch("/projects/{projectId}/sites/{siteId}/pages/chrome", h.SetSitePageChrome)
	return r
}

func TestListSitePages_CarriesChromeFlags(t *testing.T) {
	svc := &fakeSitePageSvc{
		list: func(_ context.Context, _ uuid.UUID, _ uuid.UUID) ([]sitedom.SitePage, error) {
			return []sitedom.SitePage{
				{
					Route: "/about", File: "src/content/pages/about.json", Kind: sitedom.PageKindTemplate,
					Entry: "about", Editable: true, Toggleable: true, HideHeader: true, Title: "About",
				},
				{
					Route: "/old", File: "src/pages/old.astro", Kind: sitedom.PageKindCustom, Title: "Old",
				},
			}, nil
		},
	}
	r := newSitePagesRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/pages", uuid.New(), uuid.New()), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SitePageListResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if len(env.Data.Items) != 2 {
		t.Fatalf("items = %+v, want two routes", env.Data.Items)
	}
	about := env.Data.Items[0]
	if !about.Toggleable || !about.HideHeader || about.HideFooter {
		t.Errorf("about = %+v, want the toggleable page hiding its header", about)
	}
	if custom := env.Data.Items[1]; custom.Toggleable || custom.HideHeader || custom.HideFooter {
		t.Errorf("custom = %+v, want no chrome toggles", custom)
	}
}

func TestSetSitePageChrome_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSitePageSvc{
		chrome: func(_ context.Context, pid, sid, _ uuid.UUID, in sitedom.SitePageChromeInput) (*sitedom.SitePage, error) {
			if pid != projectID || sid != siteID {
				t.Errorf("expected %s/%s, got %s/%s", projectID, siteID, pid, sid)
			}
			return &sitedom.SitePage{
				Route: "/about", File: "src/content/pages/about.json", Kind: sitedom.PageKindTemplate,
				Entry: "about", Editable: true, Toggleable: true,
				HideHeader: in.HideHeader, HideFooter: in.HideFooter,
				Title: "About", Description: "Who we are",
			}, nil
		},
	}
	r := newSitePagesRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/pages/chrome", projectID, siteID),
		jsonBody(t, map[string]any{"entry": "about", "hide_header": true, "hide_footer": false}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SitePageResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.Entry != "about" || !env.Data.HideHeader || env.Data.HideFooter || !env.Data.Toggleable {
		t.Errorf("payload = %+v, want the page with hide_header on", env.Data)
	}
	if svc.lastIn.Entry != "about" || !svc.lastIn.HideHeader || svc.lastIn.HideFooter {
		t.Errorf("service input = %+v, want the flags forwarded", svc.lastIn)
	}
}

func TestSetSitePageChrome_MapsMissingPage(t *testing.T) {
	svc := &fakeSitePageSvc{
		chrome: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, sitedom.SitePageChromeInput) (*sitedom.SitePage, error) {
			return nil, sitedom.ErrSitePageMissing
		},
	}
	r := newSitePagesRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/pages/chrome", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"entry": "ghost", "hide_header": true}))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SITE_PAGE_NOT_FOUND" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

func TestSetSitePageChrome_MalformedJSON(t *testing.T) {
	svc := &fakeSitePageSvc{}
	r := newSitePagesRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/pages/chrome", uuid.New(), uuid.New()),
		bytes.NewBufferString("not json"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.calls != 0 {
		t.Fatal("service must not be called on a malformed body")
	}
}
