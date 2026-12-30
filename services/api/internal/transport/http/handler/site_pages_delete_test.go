package handler_test

import (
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
// Site pages: the studio's page removal
// ---------------------------------------------------------------------------

// fakeSitePageDeleteSvc implements the one route under test; embedding
// sitedom.Service keeps the rest of the interface satisfied — the handler never
// calls it on this route.
type fakeSitePageDeleteSvc struct {
	sitedom.Service
	del func(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageDeleteInput) (*sitedom.SitePageDeletion, error)

	lastProj, lastSite uuid.UUID
	lastFile           string
	calls              int
}

func (f *fakeSitePageDeleteSvc) DeleteSitePage(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SitePageDeleteInput) (*sitedom.SitePageDeletion, error) {
	f.calls++
	f.lastProj, f.lastSite = projectID, siteID
	f.lastFile = in.File
	if f.del != nil {
		return f.del(ctx, projectID, siteID, actorID, in)
	}
	return nil, sitedom.ErrSitePageMissing
}

func newSitePageDeleteRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Delete("/projects/{projectId}/sites/{siteId}/pages", h.DeleteSitePage)
	return r
}

// The path travels as a query parameter, the way the code view's read does: a
// DELETE body is a page nobody can cache-bust by hand.
func TestDeleteSitePage_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSitePageDeleteSvc{
		del: func(_ context.Context, _, _, _ uuid.UUID, in sitedom.SitePageDeleteInput) (*sitedom.SitePageDeletion, error) {
			return &sitedom.SitePageDeletion{
				File:  in.File,
				Kind:  sitedom.PageKindTemplate,
				Route: "/about",
			}, nil
		},
	}
	r := newSitePageDeleteRouter(svc)

	w := do(t, r, http.MethodDelete,
		fmt.Sprintf("/projects/%s/sites/%s/pages?file=src/content/pages/about.json", projectID, siteID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SitePageDeletionResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if env.Data.File != "src/content/pages/about.json" || env.Data.Kind != "template" || env.Data.Route != "/about" {
		t.Errorf("data = %+v, want the removed page's identity", env.Data)
	}
	if svc.calls != 1 || svc.lastProj != projectID || svc.lastSite != siteID {
		t.Errorf("calls = %d, proj/site = %s/%s, want the route's ids", svc.calls, svc.lastProj, svc.lastSite)
	}
	if svc.lastFile != "src/content/pages/about.json" {
		t.Errorf("service input file = %q, want the query parameter", svc.lastFile)
	}
}

// An absent parameter is not "delete the site": it reaches the domain as an
// empty path and is refused there.
func TestDeleteSitePage_WithoutFile(t *testing.T) {
	svc := &fakeSitePageDeleteSvc{
		del: func(_ context.Context, _, _, _ uuid.UUID, in sitedom.SitePageDeleteInput) (*sitedom.SitePageDeletion, error) {
			if in.File != "" {
				t.Errorf("input file = %q, want the empty query", in.File)
			}
			return nil, in.Validate()
		},
	}
	r := newSitePageDeleteRouter(svc)

	w := do(t, r, http.MethodDelete, fmt.Sprintf("/projects/%s/sites/%s/pages", uuid.New(), uuid.New()), nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SITE_PAGE_SOURCE_INVALID" {
		t.Errorf("error_code = %s, want SITE_PAGE_SOURCE_INVALID", code)
	}
	if svc.calls != 1 {
		t.Errorf("calls = %d, want the service to do the refusing", svc.calls)
	}
}

func TestDeleteSitePage_MapsErrors(t *testing.T) {
	cases := []struct {
		err      error
		status   int
		errorKey string
	}{
		{sitedom.ErrSitePageHomeProtected, http.StatusConflict, "SITE_PAGE_HOME_PROTECTED"},
		{sitedom.ErrSitePageMissing, http.StatusNotFound, "SITE_PAGE_NOT_FOUND"},
		{sitedom.ErrSitePageSourceKit, http.StatusBadRequest, "SITE_PAGE_SOURCE_KIT"},
		{sitedom.ErrSitePageSourceInvalid, http.StatusBadRequest, "SITE_PAGE_SOURCE_INVALID"},
		{sitedom.ErrSiteNotReady, http.StatusConflict, "SITE_NOT_READY"},
	}
	for _, c := range cases {
		svc := &fakeSitePageDeleteSvc{
			del: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, sitedom.SitePageDeleteInput) (*sitedom.SitePageDeletion, error) {
				return nil, c.err
			},
		}
		r := newSitePageDeleteRouter(svc)

		w := do(t, r, http.MethodDelete,
			fmt.Sprintf("/projects/%s/sites/%s/pages?file=src/pages/old.astro", uuid.New(), uuid.New()), nil)
		if w.Code != c.status {
			t.Errorf("err %v: expected %d, got %d: %s", c.err, c.status, w.Code, w.Body.String())
		}
		if code := errorCode(t, w); code != c.errorKey {
			t.Errorf("err %v: unexpected error_code %s, want %s", c.err, code, c.errorKey)
		}
	}
}
