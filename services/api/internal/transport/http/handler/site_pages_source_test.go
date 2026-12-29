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
// Site pages: the code view's source read and save
// ---------------------------------------------------------------------------

// fakeSiteSourceSvc implements the two source routes under test; embedding
// sitedom.Service keeps the rest of the interface satisfied — the handler
// never calls them on these routes.
type fakeSiteSourceSvc struct {
	sitedom.Service
	get  func(ctx context.Context, projectID, siteID uuid.UUID, file string) (*sitedom.SitePageSource, error)
	save func(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageSourceInput) (*sitedom.SitePageSource, error)

	lastFile  string
	lastIn    sitedom.SitePageSourceInput
	saveCalls int
	getCalls  int
}

func (f *fakeSiteSourceSvc) GetSitePageSource(ctx context.Context, projectID, siteID uuid.UUID, file string) (*sitedom.SitePageSource, error) {
	f.getCalls++
	f.lastFile = file
	if f.get != nil {
		return f.get(ctx, projectID, siteID, file)
	}
	return nil, sitedom.ErrSitePageSourceNotFound
}

func (f *fakeSiteSourceSvc) SaveSitePageSource(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageSourceInput) (*sitedom.SitePageSource, error) {
	f.saveCalls++
	f.lastIn = in
	if f.save != nil {
		return f.save(ctx, projectID, siteID, actorID, in)
	}
	return nil, sitedom.ErrSitePageSourceInvalid
}

func newSitePageSourceRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Get("/projects/{projectId}/sites/{siteId}/pages/source", h.GetSitePageSource)
	r.Put("/projects/{projectId}/sites/{siteId}/pages/source", h.SaveSitePageSource)
	return r
}

func TestGetSitePageSource_Success(t *testing.T) {
	svc := &fakeSiteSourceSvc{
		get: func(_ context.Context, _, _ uuid.UUID, file string) (*sitedom.SitePageSource, error) {
			return &sitedom.SitePageSource{
				File:      file,
				Content:   "---\nconst x = 1;\n---\n<p>{x}</p>\n",
				Kind:      sitedom.PageKindCustom,
				Size:      34,
				UpdatedAt: "2026-01-03T00:00:00Z",
			}, nil
		},
	}
	r := newSitePageSourceRouter(svc)

	w := do(t, r, http.MethodGet,
		fmt.Sprintf("/projects/%s/sites/%s/pages/source?file=src/pages/old.astro", uuid.New(), uuid.New()), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SitePageSourceResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.File != "src/pages/old.astro" || env.Data.Kind != sitedom.PageKindCustom || env.Data.Size != 34 {
		t.Errorf("payload = %+v, want the file source back", env.Data)
	}
	if env.Data.Content != "---\nconst x = 1;\n---\n<p>{x}</p>\n" || env.Data.UpdatedAt != "2026-01-03T00:00:00Z" {
		t.Errorf("payload = %+v, want the markup and timestamp", env.Data)
	}
	if svc.lastFile != "src/pages/old.astro" {
		t.Errorf("file = %q, want the query parameter forwarded", svc.lastFile)
	}
}

func TestGetSitePageSource_MapsErrors(t *testing.T) {
	cases := []struct {
		err      error
		status   int
		errorKey string
	}{
		{sitedom.ErrSitePageSourceNotFound, http.StatusNotFound, "SITE_PAGE_SOURCE_NOT_FOUND"},
		{sitedom.ErrSitePageSourceKit, http.StatusBadRequest, "SITE_PAGE_SOURCE_KIT"},
		{sitedom.ErrSitePageSourceTooLarge, http.StatusRequestEntityTooLarge, "SITE_PAGE_SOURCE_TOO_LARGE"},
		{sitedom.ErrSitePageSourceInvalid, http.StatusBadRequest, "SITE_PAGE_SOURCE_INVALID"},
	}
	for _, c := range cases {
		svc := &fakeSiteSourceSvc{
			get: func(context.Context, uuid.UUID, uuid.UUID, string) (*sitedom.SitePageSource, error) {
				return nil, c.err
			},
		}
		r := newSitePageSourceRouter(svc)

		w := do(t, r, http.MethodGet,
			fmt.Sprintf("/projects/%s/sites/%s/pages/source?file=src/pages/old.astro", uuid.New(), uuid.New()), nil)
		if w.Code != c.status {
			t.Errorf("err %v: expected %d, got %d: %s", c.err, c.status, w.Code, w.Body.String())
		}
		if code := errorCode(t, w); code != c.errorKey {
			t.Errorf("err %v: unexpected error_code %s, want %s", c.err, code, c.errorKey)
		}
	}
}

func TestSaveSitePageSource_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteSourceSvc{
		save: func(_ context.Context, pid, sid, _ uuid.UUID, in sitedom.SitePageSourceInput) (*sitedom.SitePageSource, error) {
			if pid != projectID || sid != siteID {
				t.Errorf("expected %s/%s, got %s/%s", projectID, siteID, pid, sid)
			}
			return &sitedom.SitePageSource{
				File:      in.File,
				Content:   in.Content,
				Kind:      sitedom.PageKindTemplate,
				Size:      int64(len(in.Content)),
				UpdatedAt: "2026-01-03T00:00:00Z",
			}, nil
		},
	}
	r := newSitePageSourceRouter(svc)

	body := "{\n  \"title\": \"About us\"\n}\n"
	w := do(t, r, http.MethodPut, fmt.Sprintf("/projects/%s/sites/%s/pages/source", projectID, siteID),
		jsonBody(t, map[string]any{"file": "src/content/pages/about.json", "content": body}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SitePageSourceResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.File != "src/content/pages/about.json" || env.Data.Content != body || env.Data.Kind != sitedom.PageKindTemplate {
		t.Errorf("payload = %+v, want the saved entry document back", env.Data)
	}
	if svc.lastIn.File != "src/content/pages/about.json" || svc.lastIn.Content != body {
		t.Errorf("service input = %+v, want the file and content forwarded", svc.lastIn)
	}
}

func TestSaveSitePageSource_MalformedJSON(t *testing.T) {
	svc := &fakeSiteSourceSvc{}
	r := newSitePageSourceRouter(svc)

	w := do(t, r, http.MethodPut, fmt.Sprintf("/projects/%s/sites/%s/pages/source", uuid.New(), uuid.New()),
		bytes.NewBufferString("not json"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.saveCalls != 0 {
		t.Fatal("service must not be called on a malformed body")
	}
}

func TestSaveSitePageSource_MapsErrors(t *testing.T) {
	cases := []struct {
		err      error
		status   int
		errorKey string
	}{
		{sitedom.ErrSitePageSourceNotFound, http.StatusNotFound, "SITE_PAGE_SOURCE_NOT_FOUND"},
		{sitedom.ErrSitePageSourceInvalid, http.StatusBadRequest, "SITE_PAGE_SOURCE_INVALID"},
		{sitedom.ErrSitePageSourceTooLarge, http.StatusRequestEntityTooLarge, "SITE_PAGE_SOURCE_TOO_LARGE"},
		{sitedom.ErrSitePageSourceKit, http.StatusBadRequest, "SITE_PAGE_SOURCE_KIT"},
	}
	for _, c := range cases {
		svc := &fakeSiteSourceSvc{
			save: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, sitedom.SitePageSourceInput) (*sitedom.SitePageSource, error) {
				return nil, c.err
			},
		}
		r := newSitePageSourceRouter(svc)

		w := do(t, r, http.MethodPut, fmt.Sprintf("/projects/%s/sites/%s/pages/source", uuid.New(), uuid.New()),
			jsonBody(t, map[string]any{"file": "src/pages/old.astro", "content": "<h1>x</h1>\n"}))
		if w.Code != c.status {
			t.Errorf("err %v: expected %d, got %d: %s", c.err, c.status, w.Code, w.Body.String())
		}
		if code := errorCode(t, w); code != c.errorKey {
			t.Errorf("err %v: unexpected error_code %s, want %s", c.err, code, c.errorKey)
		}
	}
}
