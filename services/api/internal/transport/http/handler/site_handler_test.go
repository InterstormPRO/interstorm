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
// UpdateSiteHosting (growth-plan slice F — hosting mode, domain, public URL)
// ---------------------------------------------------------------------------

// fakeSiteHostingSvc implements the one method the route needs; embedding
// sitedom.Service keeps the rest of the interface satisfied — the handler
// never calls them on this route.
type fakeSiteHostingSvc struct {
	sitedom.Service
	updateSiteHosting func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.UpdateSiteHostingInput) (*sitedom.Site, error)
	lastIn            sitedom.UpdateSiteHostingInput
	calls             int
}

func (f *fakeSiteHostingSvc) UpdateSiteHosting(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.UpdateSiteHostingInput) (*sitedom.Site, error) {
	f.calls++
	f.lastIn = in
	if f.updateSiteHosting != nil {
		return f.updateSiteHosting(ctx, projectID, siteID, in)
	}
	return nil, sitedom.ErrSiteNotFound
}

func newSiteHostingRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Patch("/projects/{projectId}/sites/{siteId}/hosting", h.UpdateSiteHosting)
	return r
}

func TestUpdateSiteHosting_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	domain := "example.com"
	publicURL := "https://example.com"
	svc := &fakeSiteHostingSvc{
		updateSiteHosting: func(_ context.Context, pid, sid uuid.UUID, _ sitedom.UpdateSiteHostingInput) (*sitedom.Site, error) {
			if pid != projectID || sid != siteID {
				t.Errorf("expected %s/%s, got %s/%s", projectID, siteID, pid, sid)
			}
			return &sitedom.Site{
				ID: siteID, ProjectID: projectID, Name: "X", Slug: "x",
				Status:      sitedom.StatusReady,
				HostingMode: sitedom.HostingModePaca,
				Domain:      &domain,
				PublicURL:   &publicURL,
			}, nil
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/hosting", projectID, siteID),
		jsonBody(t, map[string]any{"hosting_mode": "paca", "domain": domain, "public_url": publicURL}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.HostingMode != sitedom.HostingModePaca || env.Data.Domain == nil || *env.Data.Domain != domain {
		t.Fatalf("payload hosting fields wrong: %+v", env.Data)
	}
	// The double pointers must reach the service as-is: a value is set, not
	// nil — the clear/unchanged distinction lives in the pointers.
	if svc.lastIn.HostingMode == nil || *svc.lastIn.HostingMode != "paca" {
		t.Errorf("hosting_mode not forwarded: %v", svc.lastIn.HostingMode)
	}
	if svc.lastIn.Domain == nil || *svc.lastIn.Domain == nil || **svc.lastIn.Domain != domain {
		t.Errorf("domain not forwarded: %v", svc.lastIn.Domain)
	}
}

func TestUpdateSiteHosting_ClearsOnNull(t *testing.T) {
	svc := &fakeSiteHostingSvc{
		updateSiteHosting: func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ sitedom.UpdateSiteHostingInput) (*sitedom.Site, error) {
			return &sitedom.Site{Status: sitedom.StatusReady}, nil
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/hosting", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"domain": nil}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastIn.Domain == nil {
		t.Fatal("domain key must reach the service as present")
	}
	if *svc.lastIn.Domain != nil {
		t.Fatalf("JSON null must decode to a pointer-to-nil (explicit clear), got %v", **svc.lastIn.Domain)
	}
}

func TestUpdateSiteHosting_InvalidDomain(t *testing.T) {
	svc := &fakeSiteHostingSvc{
		updateSiteHosting: func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ sitedom.UpdateSiteHostingInput) (*sitedom.Site, error) {
			return nil, sitedom.ErrSiteDomainInvalid
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/hosting", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"domain": "https://example.com"}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SITE_DOMAIN_INVALID" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

func TestUpdateSiteHosting_MalformedJSON(t *testing.T) {
	svc := &fakeSiteHostingSvc{}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/hosting", uuid.New(), uuid.New()),
		bytes.NewBufferString("not json"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.calls != 0 {
		t.Fatal("service must not be called on a malformed body")
	}
}
