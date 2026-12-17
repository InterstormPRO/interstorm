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
	// The connect-domain wizard's read (slice F3).
	domainStatus func(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteDomainStatus, error)
	// The SSH web-server wizard (slice F, variant B).
	webserverSetup func(ctx context.Context, projectID, targetID uuid.UUID, in sitedom.SSHWebServerSetupInput) (*sitedom.SSHWebServerSetup, error)
	lastSetupIn    sitedom.SSHWebServerSetupInput
	setupCalls     int
}

func (f *fakeSiteHostingSvc) SetupTargetWebServer(ctx context.Context, projectID, targetID uuid.UUID, in sitedom.SSHWebServerSetupInput) (*sitedom.SSHWebServerSetup, error) {
	f.setupCalls++
	f.lastSetupIn = in
	if f.webserverSetup != nil {
		return f.webserverSetup(ctx, projectID, targetID, in)
	}
	return nil, sitedom.ErrPublishTargetNotFound
}

func (f *fakeSiteHostingSvc) GetSiteDomainStatus(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteDomainStatus, error) {
	if f.domainStatus != nil {
		return f.domainStatus(ctx, projectID, siteID)
	}
	return nil, sitedom.ErrSiteNotFound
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
	r.Get("/projects/{projectId}/sites/{siteId}/hosting/status", h.GetSiteDomainStatus)
	r.Post("/projects/{projectId}/publish-targets/{targetId}/webserver/setup", h.SetupTargetWebServer)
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
				HostingMode: sitedom.HostingModeInterstorm,
				Domain:      &domain,
				PublicURL:   &publicURL,
			}, nil
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/hosting", projectID, siteID),
		jsonBody(t, map[string]any{"hosting_mode": "interstorm", "domain": domain, "public_url": publicURL}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.HostingMode != sitedom.HostingModeInterstorm || env.Data.Domain == nil || *env.Data.Domain != domain {
		t.Fatalf("payload hosting fields wrong: %+v", env.Data)
	}
	// The double pointers must reach the service as-is: a value is set, not
	// nil — the clear/unchanged distinction lives in the pointers.
	if svc.lastIn.HostingMode == nil || *svc.lastIn.HostingMode != "interstorm" {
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

// ---------------------------------------------------------------------------
// GetSiteDomainStatus (growth-plan slice F3 — the connect-domain wizard)
// ---------------------------------------------------------------------------

func TestGetSiteDomainStatus_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	instanceIP := "203.0.113.10"
	svc := &fakeSiteHostingSvc{
		domainStatus: func(_ context.Context, pid, sid uuid.UUID) (*sitedom.SiteDomainStatus, error) {
			if pid != projectID || sid != siteID {
				t.Errorf("expected %s/%s, got %s/%s", projectID, siteID, pid, sid)
			}
			return &sitedom.SiteDomainStatus{
				SiteID:          siteID,
				HostingMode:     sitedom.HostingModeInterstorm,
				PlatformHost:    "landing.example.com",
				CustomDomain:    "example.org",
				DomainConnected: true,
				InstanceIPs:     []string{instanceIP},
				Records: []sitedom.DNSRecord{
					{Name: "@", Type: "A", Value: instanceIP, TTL: 300},
				},
				ResolvedIPs:        []string{instanceIP},
				ResolvesToInstance: true,
				Certificate:        sitedom.SiteDomainCertificate{Issued: true},
			}, nil
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/hosting/status", projectID, siteID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteDomainStatusResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.PlatformHost != "landing.example.com" || env.Data.CustomDomain != "example.org" {
		t.Fatalf("hosts wrong: %+v", env.Data)
	}
	if !env.Data.DomainConnected || len(env.Data.InstanceIPs) != 1 || env.Data.InstanceIPs[0] != instanceIP {
		t.Fatalf("payload wrong: %+v", env.Data)
	}
	if len(env.Data.Records) != 1 || env.Data.Records[0].Name != "@" || env.Data.Records[0].Type != "A" || env.Data.Records[0].TTL != 300 {
		t.Fatalf("records wrong: %+v", env.Data.Records)
	}
	if env.Data.AwaitsDNS || !env.Data.ResolvesToInstance || !env.Data.CertificateIssued {
		t.Fatalf("state flags wrong: %+v", env.Data)
	}
}

func TestGetSiteDomainStatus_ExternalConflict(t *testing.T) {
	svc := &fakeSiteHostingSvc{
		domainStatus: func(context.Context, uuid.UUID, uuid.UUID) (*sitedom.SiteDomainStatus, error) {
			return nil, sitedom.ErrSiteDomainConnectUnsupported
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/hosting/status", uuid.New(), uuid.New()), nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SITE_DOMAIN_CONNECT_UNSUPPORTED" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

func TestGetSiteDomainStatus_HostingUnavailable(t *testing.T) {
	svc := &fakeSiteHostingSvc{
		domainStatus: func(context.Context, uuid.UUID, uuid.UUID) (*sitedom.SiteDomainStatus, error) {
			return nil, sitedom.ErrSiteHostingUnavailable
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/hosting/status", uuid.New(), uuid.New()), nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SITE_HOSTING_UNAVAILABLE" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

// ---------------------------------------------------------------------------
// PublishSite (growth-plan slice F — a interstorm-hosted publish carries no target)
// ---------------------------------------------------------------------------

type fakeSitePublishSvc struct {
	sitedom.Service
	publish func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.PublishInput) (*sitedom.SiteDeploy, error)
	lastIn  sitedom.PublishInput
	calls   int
}

func (f *fakeSitePublishSvc) Publish(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.PublishInput) (*sitedom.SiteDeploy, error) {
	f.calls++
	f.lastIn = in
	if f.publish != nil {
		return f.publish(ctx, projectID, siteID, in)
	}
	return &sitedom.SiteDeploy{
		ID:     uuid.New(),
		SiteID: siteID,
		Status: sitedom.DeployStatusPending,
	}, nil
}

func newSitePublishRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Post("/projects/{projectId}/sites/{siteId}/publish", h.PublishSite)
	return r
}

func TestPublishSite_EmptyBodyForwardsNilTarget(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSitePublishSvc{}
	r := newSitePublishRouter(svc)

	// An empty body is the normal shape of a Interstorm-hosting publish — the
	// handler must treat it as "no target", not as a decode error.
	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/publish", projectID, siteID), nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if svc.calls != 1 {
		t.Fatalf("service calls = %d, want 1", svc.calls)
	}
	if svc.lastIn.TargetID != uuid.Nil {
		t.Fatalf("target id = %v, want nil", svc.lastIn.TargetID)
	}
}

func TestPublishSite_ForwardsTarget(t *testing.T) {
	targetID := uuid.New()
	svc := &fakeSitePublishSvc{}
	r := newSitePublishRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/publish", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"target_id": targetID}))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastIn.TargetID != targetID {
		t.Fatalf("target id = %v, want %v", svc.lastIn.TargetID, targetID)
	}
}

func TestPublishSite_MalformedJSON(t *testing.T) {
	svc := &fakeSitePublishSvc{}
	r := newSitePublishRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/publish", uuid.New(), uuid.New()),
		bytes.NewBufferString("not json"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.calls != 0 {
		t.Fatal("service must not be called on a malformed body")
	}
}

// ---------------------------------------------------------------------------
// SetupTargetWebServer (growth-plan slice F, variant B — SSH web-server wizard)
// ---------------------------------------------------------------------------

func TestSetupTargetWebServer_Success(t *testing.T) {
	projectID, targetID := uuid.New(), uuid.New()
	svc := &fakeSiteHostingSvc{
		webserverSetup: func(_ context.Context, pid, tid uuid.UUID, in sitedom.SSHWebServerSetupInput) (*sitedom.SSHWebServerSetup, error) {
			if pid != projectID || tid != targetID {
				t.Errorf("expected %s/%s, got %s/%s", projectID, targetID, pid, tid)
			}
			return &sitedom.SSHWebServerSetup{
				TargetID: targetID, Kind: "nginx", Domain: "example.com",
				Docroot: "/var/www/site", Reloaded: true,
			}, nil
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/publish-targets/%s/webserver/setup", projectID, targetID),
		jsonBody(t, map[string]any{"domain": "example.com"}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastSetupIn.Domain != "example.com" || svc.setupCalls != 1 {
		t.Fatalf("service received %+v (calls %d)", svc.lastSetupIn, svc.setupCalls)
	}
	var env struct {
		Data dto.TargetWebServerSetupResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.TargetID != targetID || env.Data.Kind != "nginx" || env.Data.Domain != "example.com" || env.Data.Docroot != "/var/www/site" || !env.Data.Reloaded {
		t.Fatalf("payload wrong: %+v", env.Data)
	}
}

func TestSetupTargetWebServer_MissingDomain(t *testing.T) {
	svc := &fakeSiteHostingSvc{}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/publish-targets/%s/webserver/setup", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.setupCalls != 0 {
		t.Fatal("service must not be called without a domain")
	}
}

func TestSetupTargetWebServer_Undetected(t *testing.T) {
	svc := &fakeSiteHostingSvc{
		webserverSetup: func(context.Context, uuid.UUID, uuid.UUID, sitedom.SSHWebServerSetupInput) (*sitedom.SSHWebServerSetup, error) {
			return nil, sitedom.ErrSSHWebServerUndetected
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/publish-targets/%s/webserver/setup", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"domain": "example.com"}))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SSH_WEB_SERVER_UNDETECTED" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

func TestSetupTargetWebServer_SetupFailed(t *testing.T) {
	svc := &fakeSiteHostingSvc{
		webserverSetup: func(context.Context, uuid.UUID, uuid.UUID, sitedom.SSHWebServerSetupInput) (*sitedom.SSHWebServerSetup, error) {
			return nil, sitedom.ErrSSHWebServerSetupFailed
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/publish-targets/%s/webserver/setup", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"domain": "example.com"}))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SSH_WEB_SERVER_SETUP_FAILED" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

func TestSetupTargetWebServer_Unavailable(t *testing.T) {
	svc := &fakeSiteHostingSvc{
		webserverSetup: func(context.Context, uuid.UUID, uuid.UUID, sitedom.SSHWebServerSetupInput) (*sitedom.SSHWebServerSetup, error) {
			return nil, sitedom.ErrSSHWebServerUnavailable
		},
	}
	r := newSiteHostingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/publish-targets/%s/webserver/setup", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"domain": "example.com"}))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SSH_WEB_SERVER_UNAVAILABLE" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

// ---------------------------------------------------------------------------
// RollbackDeploy (growth-plan slice G — rebuild from a past deploy's commit)
// ---------------------------------------------------------------------------

type fakeSiteRollbackSvc struct {
	sitedom.Service
	rollback func(ctx context.Context, projectID, siteID, deployID uuid.UUID, createdBy *uuid.UUID) (*sitedom.SiteDeploy, error)
	lastIn   struct {
		projectID, siteID, deployID uuid.UUID
	}
	calls int
}

func (f *fakeSiteRollbackSvc) RollbackDeploy(ctx context.Context, projectID, siteID, deployID uuid.UUID, createdBy *uuid.UUID) (*sitedom.SiteDeploy, error) {
	f.calls++
	f.lastIn.projectID, f.lastIn.siteID, f.lastIn.deployID = projectID, siteID, deployID
	if f.rollback != nil {
		return f.rollback(ctx, projectID, siteID, deployID, createdBy)
	}
	return &sitedom.SiteDeploy{
		ID:         uuid.New(),
		SiteID:     siteID,
		CommitSHA:  "old1234",
		RollbackOf: &deployID,
		Status:     sitedom.DeployStatusPending,
	}, nil
}

func newSiteRollbackRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Post("/projects/{projectId}/sites/{siteId}/deploys/{deployId}/rollback", h.RollbackDeploy)
	return r
}

func TestRollbackDeploy_CreatesLedgerRow(t *testing.T) {
	projectID, siteID, deployID := uuid.New(), uuid.New(), uuid.New()
	svc := &fakeSiteRollbackSvc{}
	r := newSiteRollbackRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/deploys/%s/rollback", projectID, siteID, deployID), nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if svc.calls != 1 || svc.lastIn.projectID != projectID || svc.lastIn.siteID != siteID || svc.lastIn.deployID != deployID {
		t.Fatalf("service received %+v (calls %d)", svc.lastIn, svc.calls)
	}
	var env struct {
		Data dto.DeployResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.RollbackOf == nil || *env.Data.RollbackOf != deployID {
		t.Fatalf("payload rollback_of = %v, want %v", env.Data.RollbackOf, deployID)
	}
	if env.Data.CommitSHA != "old1234" {
		t.Fatalf("payload commit_sha = %q, want old1234", env.Data.CommitSHA)
	}
}

func TestRollbackDeploy_NotRollbackable(t *testing.T) {
	svc := &fakeSiteRollbackSvc{
		rollback: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, *uuid.UUID) (*sitedom.SiteDeploy, error) {
			return nil, sitedom.ErrDeployNotRollbackable
		},
	}
	r := newSiteRollbackRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/deploys/%s/rollback", uuid.New(), uuid.New(), uuid.New()), nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "DEPLOY_NOT_ROLLBACKABLE" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

func TestRollbackDeploy_BadDeployID(t *testing.T) {
	svc := &fakeSiteRollbackSvc{}
	r := newSiteRollbackRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/deploys/not-a-uuid/rollback", uuid.New(), uuid.New()), nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.calls != 0 {
		t.Fatal("service must not be called with an unparseable deploy id")
	}
}

// ---------------------------------------------------------------------------
// DuplicateSite (growth-plan slice L, decision 12)
// ---------------------------------------------------------------------------

// fakeSiteDuplicateSvc implements the one route's method; embedding
// sitedom.Service keeps the rest of the interface satisfied.
type fakeSiteDuplicateSvc struct {
	sitedom.Service
	duplicate func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.DuplicateSiteInput) (*sitedom.Site, error)
	lastIn    sitedom.DuplicateSiteInput
	lastSite  uuid.UUID
	calls     int
}

func (f *fakeSiteDuplicateSvc) DuplicateSite(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.DuplicateSiteInput) (*sitedom.Site, error) {
	f.calls++
	f.lastIn = in
	f.lastSite = siteID
	if f.duplicate != nil {
		return f.duplicate(ctx, projectID, siteID, in)
	}
	return nil, sitedom.ErrSiteNotFound
}

func newSiteDuplicateRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Post("/projects/{projectId}/sites/{siteId}/duplicate", h.DuplicateSite)
	return r
}

func TestDuplicateSite_CreatesQueuedCopy(t *testing.T) {
	projectID, siteID, repoID := uuid.New(), uuid.New(), uuid.New()
	svc := &fakeSiteDuplicateSvc{
		duplicate: func(_ context.Context, pid, sid uuid.UUID, _ sitedom.DuplicateSiteInput) (*sitedom.Site, error) {
			if pid != projectID || sid != siteID {
				t.Errorf("expected %s/%s, got %s/%s", projectID, siteID, pid, sid)
			}
			// The copy is a new row: creating, with its own id.
			return &sitedom.Site{
				ID: uuid.New(), ProjectID: pid, Name: "Marketing copy", Slug: "marketing-copy",
				Starter: "blog", Status: sitedom.StatusCreating, HostingMode: sitedom.HostingModeInterstorm,
			}, nil
		},
	}
	r := newSiteDuplicateRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/duplicate", projectID, siteID),
		jsonBody(t, map[string]any{"name": "Marketing copy", "slug": "marketing-copy", "repository_id": repoID}))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.Status != sitedom.StatusCreating || env.Data.Slug != "marketing-copy" {
		t.Fatalf("payload = %+v", env.Data)
	}
	// Provenance stays server-side: the response carries no clone pointer.
	if raw := w.Body.String(); bytes.Contains([]byte(raw), []byte("clone_from")) {
		t.Fatalf("internal provenance leaked into the payload: %s", raw)
	}
	if svc.calls != 1 || svc.lastSite != siteID {
		t.Fatalf("service calls = %d (site %s)", svc.calls, svc.lastSite)
	}
	if svc.lastIn.Name != "Marketing copy" || svc.lastIn.Slug != "marketing-copy" {
		t.Fatalf("input not forwarded: %+v", svc.lastIn)
	}
	// The pre-created repository the user linked for the copy rides through.
	if svc.lastIn.RepositoryID == nil || *svc.lastIn.RepositoryID != repoID {
		t.Fatalf("repository_id not forwarded: %v", svc.lastIn.RepositoryID)
	}
}

func TestDuplicateSite_RequiresNameAndSlug(t *testing.T) {
	for _, body := range []map[string]any{
		{"slug": "copy"},
		{"name": "Copy"},
	} {
		svc := &fakeSiteDuplicateSvc{}
		r := newSiteDuplicateRouter(svc)
		w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/duplicate", uuid.New(), uuid.New()), jsonBody(t, body))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
		if svc.calls != 0 {
			t.Fatal("service must not be called without name and slug")
		}
	}
}

func TestDuplicateSite_SourceNotReady(t *testing.T) {
	svc := &fakeSiteDuplicateSvc{
		duplicate: func(context.Context, uuid.UUID, uuid.UUID, sitedom.DuplicateSiteInput) (*sitedom.Site, error) {
			return nil, sitedom.ErrSiteNotReady
		},
	}
	r := newSiteDuplicateRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/duplicate", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"name": "Copy", "slug": "copy"}))
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "SITE_NOT_READY" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}
