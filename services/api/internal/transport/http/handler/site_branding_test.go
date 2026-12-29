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
// Branding, themes and favicon (migration 000144) + the creation wizard's
// language/theme choices (block 3)
// ---------------------------------------------------------------------------

// fakeSiteBrandingSvc implements the branding/favicon routes' methods;
// embedding sitedom.Service keeps the rest of the interface satisfied.
type fakeSiteBrandingSvc struct {
	sitedom.Service
	setBranding    func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteBrandingInput) (*sitedom.SiteBrandingResult, error)
	propose        func(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) (*sitedom.BrandingProposal, error)
	setFavicon     func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteFaviconInput) (*sitedom.SiteFaviconResult, error)
	faviconFromURL func(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) (*sitedom.SiteFaviconResult, error)
	clearFavicon   func(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteFaviconResult, error)
	getFavicon     func(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteFaviconContent, error)
	create         func(ctx context.Context, projectID uuid.UUID, in sitedom.CreateSiteInput) (*sitedom.Site, error)

	lastBrandingIn sitedom.SetSiteBrandingInput
	lastProposeURL string
	lastFaviconIn  sitedom.SetSiteFaviconInput
	lastCreateIn   sitedom.CreateSiteInput
	calls          int
}

func (f *fakeSiteBrandingSvc) SetSiteBranding(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteBrandingInput) (*sitedom.SiteBrandingResult, error) {
	f.calls++
	f.lastBrandingIn = in
	if f.setBranding != nil {
		return f.setBranding(ctx, projectID, siteID, in)
	}
	return nil, sitedom.ErrSiteNotFound
}

func (f *fakeSiteBrandingSvc) ProposeSiteBranding(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) (*sitedom.BrandingProposal, error) {
	f.calls++
	f.lastProposeURL = rawURL
	if f.propose != nil {
		return f.propose(ctx, projectID, siteID, rawURL)
	}
	return nil, sitedom.ErrSiteNotReady
}

func (f *fakeSiteBrandingSvc) SetSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteFaviconInput) (*sitedom.SiteFaviconResult, error) {
	f.calls++
	f.lastFaviconIn = in
	if f.setFavicon != nil {
		return f.setFavicon(ctx, projectID, siteID, in)
	}
	return nil, sitedom.ErrSiteNotFound
}

func (f *fakeSiteBrandingSvc) SetSiteFaviconFromURL(ctx context.Context, projectID, siteID uuid.UUID, rawURL string) (*sitedom.SiteFaviconResult, error) {
	f.calls++
	f.lastProposeURL = rawURL
	if f.faviconFromURL != nil {
		return f.faviconFromURL(ctx, projectID, siteID, rawURL)
	}
	return nil, sitedom.ErrSiteNotFound
}

func (f *fakeSiteBrandingSvc) ClearSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteFaviconResult, error) {
	f.calls++
	if f.clearFavicon != nil {
		return f.clearFavicon(ctx, projectID, siteID)
	}
	return nil, sitedom.ErrSiteFaviconNotFound
}

func (f *fakeSiteBrandingSvc) GetSiteFavicon(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteFaviconContent, error) {
	f.calls++
	if f.getFavicon != nil {
		return f.getFavicon(ctx, projectID, siteID)
	}
	return nil, sitedom.ErrSiteFaviconNotFound
}

func (f *fakeSiteBrandingSvc) CreateSite(ctx context.Context, projectID uuid.UUID, in sitedom.CreateSiteInput) (*sitedom.Site, error) {
	f.calls++
	f.lastCreateIn = in
	if f.create != nil {
		return f.create(ctx, projectID, in)
	}
	return nil, sitedom.ErrSiteNotFound
}

func newSiteBrandingRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Put("/projects/{projectId}/sites/{siteId}/branding", h.SetSiteBranding)
	r.Post("/projects/{projectId}/sites/{siteId}/branding/propose", h.ProposeSiteBranding)
	r.Post("/projects/{projectId}/sites/{siteId}/favicon", h.UploadSiteFavicon)
	r.Post("/projects/{projectId}/sites/{siteId}/favicon/from-url", h.SetSiteFaviconFromURL)
	r.Delete("/projects/{projectId}/sites/{siteId}/favicon", h.ClearSiteFavicon)
	r.Get("/projects/{projectId}/sites/{siteId}/favicon", h.GetSiteFavicon)
	r.Post("/projects/{projectId}/sites", h.CreateSite)
	return r
}

func brandingSite(sid, pid uuid.UUID) *sitedom.Site {
	key := "sites/" + sid.String() + "/favicon/favicon.png"
	return &sitedom.Site{
		ID: sid, ProjectID: pid, Name: "Old site", Slug: "old-site", Status: sitedom.StatusReady,
		Branding:      sitedom.SiteBranding{Background: "#ffffff", Brand: "#ff0000"},
		ThemesEnabled: true,
		FaviconKey:    &key,
		FaviconName:   "favicon.png",
		FaviconMime:   "image/png",
	}
}

func TestSetSiteBranding_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteBrandingSvc{
		setBranding: func(_ context.Context, pid, sid uuid.UUID, _ sitedom.SetSiteBrandingInput) (*sitedom.SiteBrandingResult, error) {
			if pid != projectID || sid != siteID {
				t.Errorf("expected %s/%s, got %s/%s", projectID, siteID, pid, sid)
			}
			return &sitedom.SiteBrandingResult{Site: brandingSite(sid, pid), Applied: true}, nil
		},
	}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodPut, fmt.Sprintf("/projects/%s/sites/%s/branding", projectID, siteID),
		jsonBody(t, map[string]any{
			"branding":       map[string]any{"background": "#ffffff", "brand": "#ff0000"},
			"themes_enabled": true,
		}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteBrandingResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if !env.Data.Applied || env.Data.Reason != "" {
		t.Fatalf("payload state wrong: %+v", env.Data)
	}
	if env.Data.Site.Branding.Brand != "#ff0000" || !env.Data.Site.ThemesEnabled {
		t.Fatalf("payload site wrong: %+v", env.Data.Site)
	}
	// favicon_url is the raw-bytes API path — the storage key never travels.
	if env.Data.Site.FaviconURL == nil ||
		*env.Data.Site.FaviconURL != fmt.Sprintf("/api/v1/projects/%s/sites/%s/favicon", projectID, siteID) {
		t.Fatalf("favicon_url = %v", env.Data.Site.FaviconURL)
	}
	if svc.lastBrandingIn.Branding.Brand != "#ff0000" || !svc.lastBrandingIn.ThemesEnabled {
		t.Errorf("input not forwarded: %+v", svc.lastBrandingIn)
	}
}

func TestSetSiteBranding_NotReadyIsAStateNotAnError(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteBrandingSvc{
		setBranding: func(_ context.Context, pid, sid uuid.UUID, _ sitedom.SetSiteBrandingInput) (*sitedom.SiteBrandingResult, error) {
			return &sitedom.SiteBrandingResult{
				Site:   brandingSite(sid, pid),
				Reason: sitedom.ReasonBrandingNotReady,
			}, nil
		},
	}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodPut, fmt.Sprintf("/projects/%s/sites/%s/branding", projectID, siteID),
		jsonBody(t, map[string]any{"branding": map[string]any{"text": "#111111"}}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteBrandingResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.Applied || env.Data.Reason != sitedom.ReasonBrandingNotReady {
		t.Fatalf("payload state wrong: %+v", env.Data)
	}
}

func TestSetSiteBranding_Errors(t *testing.T) {
	cases := []struct {
		err  error
		want int
		code string
	}{
		{sitedom.ErrSiteBrandingInvalid, http.StatusBadRequest, "SITE_BRANDING_INVALID"},
		{sitedom.ErrSiteNotFound, http.StatusNotFound, "SITE_NOT_FOUND"},
	}
	for _, c := range cases {
		svc := &fakeSiteBrandingSvc{setBranding: func(context.Context, uuid.UUID, uuid.UUID, sitedom.SetSiteBrandingInput) (*sitedom.SiteBrandingResult, error) {
			return nil, c.err
		}}
		r := newSiteBrandingRouter(svc)

		w := do(t, r, http.MethodPut, fmt.Sprintf("/projects/%s/sites/%s/branding", uuid.New(), uuid.New()),
			jsonBody(t, map[string]any{"branding": map[string]any{"brand": "not-a-color"}}))
		if w.Code != c.want {
			t.Errorf("%v: expected %d, got %d: %s", c.err, c.want, w.Code, w.Body.String())
			continue
		}
		if got := errorCode(t, w); got != c.code {
			t.Errorf("%v: unexpected error_code %s, want %s", c.err, got, c.code)
		}
	}
}

func TestProposeSiteBranding_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteBrandingSvc{
		propose: func(_ context.Context, _, _ uuid.UUID, rawURL string) (*sitedom.BrandingProposal, error) {
			return &sitedom.BrandingProposal{
				Colors:      sitedom.SiteBranding{Background: "#f5f5f5", Brand: "#0066cc"},
				FaviconURLs: []string{"https://old.example/favicon.ico"},
				SourceURL:   rawURL,
			}, nil
		},
	}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/branding/propose", projectID, siteID),
		jsonBody(t, map[string]any{"url": "https://old.example/"}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastProposeURL != "https://old.example/" {
		t.Fatalf("url not forwarded: %q", svc.lastProposeURL)
	}
	// The proposal is flat: the embedded color set plus the candidates.
	var env struct {
		Data struct {
			Background  string   `json:"background"`
			Brand       string   `json:"brand"`
			FaviconURLs []string `json:"favicon_urls"`
			SourceURL   string   `json:"source_url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.Background != "#f5f5f5" || env.Data.Brand != "#0066cc" || env.Data.SourceURL != "https://old.example/" {
		t.Fatalf("payload wrong: %+v", env.Data)
	}
	if len(env.Data.FaviconURLs) != 1 || env.Data.FaviconURLs[0] != "https://old.example/favicon.ico" {
		t.Fatalf("favicon candidates wrong: %v", env.Data.FaviconURLs)
	}
}

func TestProposeSiteBranding_NotReady(t *testing.T) {
	svc := &fakeSiteBrandingSvc{}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/branding/propose", uuid.New(), uuid.New()),
		jsonBody(t, map[string]any{"url": "https://old.example/"}))
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", w.Code, w.Body.String())
	}
	if got := errorCode(t, w); got != "SITE_NOT_READY" {
		t.Fatalf("unexpected error_code %s", got)
	}
}

func TestUploadSiteFavicon_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteBrandingSvc{
		setFavicon: func(_ context.Context, _, sid uuid.UUID, _ sitedom.SetSiteFaviconInput) (*sitedom.SiteFaviconResult, error) {
			return &sitedom.SiteFaviconResult{Site: brandingSite(sid, projectID), Applied: true}, nil
		},
	}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/favicon", projectID, siteID),
		jsonBody(t, map[string]any{
			"name":           "favicon.png",
			"content_base64": "aWNv",
			"content_type":   "image/png",
		}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastFaviconIn.Name != "favicon.png" || svc.lastFaviconIn.ContentB64 != "aWNv" || svc.lastFaviconIn.ContentType != "image/png" {
		t.Fatalf("input not forwarded: %+v", svc.lastFaviconIn)
	}
	// The base64 length translates to the byte count the cap check runs on.
	if svc.lastFaviconIn.ContentLen != 3 {
		t.Fatalf("content length = %d, want 3", svc.lastFaviconIn.ContentLen)
	}
	var env struct {
		Data dto.SiteFaviconResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if !env.Data.Applied || env.Data.Reason != "" || env.Data.Site.ID != siteID {
		t.Fatalf("payload state wrong: %+v", env.Data)
	}
}

func TestUploadSiteFavicon_Errors(t *testing.T) {
	cases := []struct {
		err  error
		want int
		code string
	}{
		{sitedom.ErrSiteFaviconInvalid, http.StatusBadRequest, "SITE_FAVICON_INVALID"},
		{sitedom.ErrSiteFaviconTooLarge, http.StatusBadRequest, "SITE_FAVICON_TOO_LARGE"},
		{sitedom.ErrSiteStorageUnavailable, http.StatusServiceUnavailable, "SITE_STORAGE_UNAVAILABLE"},
	}
	for _, c := range cases {
		svc := &fakeSiteBrandingSvc{setFavicon: func(context.Context, uuid.UUID, uuid.UUID, sitedom.SetSiteFaviconInput) (*sitedom.SiteFaviconResult, error) {
			return nil, c.err
		}}
		r := newSiteBrandingRouter(svc)

		w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/favicon", uuid.New(), uuid.New()),
			jsonBody(t, map[string]any{"name": "icon.exe", "content_base64": "aWNv"}))
		if w.Code != c.want {
			t.Errorf("%v: expected %d, got %d: %s", c.err, c.want, w.Code, w.Body.String())
			continue
		}
		if got := errorCode(t, w); got != c.code {
			t.Errorf("%v: unexpected error_code %s, want %s", c.err, got, c.code)
		}
	}
}

func TestSetSiteFaviconFromURL_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteBrandingSvc{
		faviconFromURL: func(_ context.Context, _, sid uuid.UUID, _ string) (*sitedom.SiteFaviconResult, error) {
			return &sitedom.SiteFaviconResult{Site: brandingSite(sid, projectID), Applied: true}, nil
		},
	}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites/%s/favicon/from-url", projectID, siteID),
		jsonBody(t, map[string]any{"url": "https://old.example/favicon.ico"}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastProposeURL != "https://old.example/favicon.ico" {
		t.Fatalf("url not forwarded: %q", svc.lastProposeURL)
	}
	var env struct {
		Data dto.SiteFaviconResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if !env.Data.Applied || env.Data.Site.ID != siteID {
		t.Fatalf("payload state wrong: %+v", env.Data)
	}
}

func TestClearSiteFavicon_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	cleared := false
	svc := &fakeSiteBrandingSvc{clearFavicon: func(_ context.Context, _, sid uuid.UUID) (*sitedom.SiteFaviconResult, error) {
		cleared = true
		return &sitedom.SiteFaviconResult{Site: brandingSite(sid, projectID), Applied: true}, nil
	}}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodDelete, fmt.Sprintf("/projects/%s/sites/%s/favicon", projectID, siteID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !cleared {
		t.Fatal("the service was not asked to clear the favicon")
	}
	var env struct {
		Data dto.SiteFaviconResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if !env.Data.Applied || env.Data.Site.ID != siteID {
		t.Fatalf("payload state wrong: %+v", env.Data)
	}
}

func TestClearSiteFavicon_NotReadyStillReportsTheRow(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteBrandingSvc{clearFavicon: func(_ context.Context, _, sid uuid.UUID) (*sitedom.SiteFaviconResult, error) {
		return &sitedom.SiteFaviconResult{
			Site:   brandingSite(sid, projectID),
			Reason: sitedom.ReasonBrandingNotReady,
		}, nil
	}}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodDelete, fmt.Sprintf("/projects/%s/sites/%s/favicon", projectID, siteID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteFaviconResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if env.Data.Applied || env.Data.Reason != sitedom.ReasonBrandingNotReady {
		t.Fatalf("payload state wrong: %+v", env.Data)
	}
}

func TestGetSiteFavicon_ServesRawBytes(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteBrandingSvc{
		getFavicon: func(_ context.Context, _, _ uuid.UUID) (*sitedom.SiteFaviconContent, error) {
			return &sitedom.SiteFaviconContent{Bytes: []byte("PNGDATA"), MIME: "image/png"}, nil
		},
	}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/favicon", projectID, siteID), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", got)
	}
	if w.Body.String() != "PNGDATA" {
		t.Fatalf("body = %q", w.Body.String())
	}
}

func TestGetSiteFavicon_NotFound(t *testing.T) {
	svc := &fakeSiteBrandingSvc{}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodGet, fmt.Sprintf("/projects/%s/sites/%s/favicon", uuid.New(), uuid.New()), nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
	if got := errorCode(t, w); got != "SITE_FAVICON_NOT_FOUND" {
		t.Fatalf("unexpected error_code %s", got)
	}
}

// The creation wizard's language/theme choices (block 3) ride the same POST:
// the service normalises the locale set and the provisioner applies the whole
// pass before the first commit.
func TestCreateSite_ForwardsLocalesAndThemes(t *testing.T) {
	projectID := uuid.New()
	svc := &fakeSiteBrandingSvc{
		create: func(_ context.Context, pid uuid.UUID, _ sitedom.CreateSiteInput) (*sitedom.Site, error) {
			return &sitedom.Site{
				ID: uuid.New(), ProjectID: pid, Name: "New site", Slug: "new-site",
				Status: sitedom.StatusCreating, Locales: []string{"ru", "en"}, DefaultLocale: "ru",
				ThemesEnabled: true,
			}, nil
		},
	}
	r := newSiteBrandingRouter(svc)

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/sites", projectID),
		jsonBody(t, map[string]any{
			"name":           "New site",
			"slug":           "new-site",
			"locales":        []string{"ru", "en"},
			"default_locale": "ru",
			"themes_enabled": true,
		}))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if got := fmt.Sprint(svc.lastCreateIn.Locales); got != "[ru en]" {
		t.Fatalf("locales not forwarded: %v", svc.lastCreateIn.Locales)
	}
	if svc.lastCreateIn.DefaultLocale != "ru" || !svc.lastCreateIn.ThemesEnabled {
		t.Fatalf("default locale/themes not forwarded: %+v", svc.lastCreateIn)
	}
}
