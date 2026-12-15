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
// UpdateSiteLanguages (growth-plan slice L, decision 15 — multilingual sites)
// ---------------------------------------------------------------------------

// fakeSiteLanguagesSvc implements the one route's method; embedding
// sitedom.Service keeps the rest of the interface satisfied.
type fakeSiteLanguagesSvc struct {
	sitedom.Service
	setLanguages func(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteLanguagesInput) (*sitedom.SetSiteLanguagesResult, error)
	lastIn       sitedom.SetSiteLanguagesInput
	lastSite     uuid.UUID
	calls        int
}

func (f *fakeSiteLanguagesSvc) SetSiteLanguages(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.SetSiteLanguagesInput) (*sitedom.SetSiteLanguagesResult, error) {
	f.calls++
	f.lastIn = in
	f.lastSite = siteID
	if f.setLanguages != nil {
		return f.setLanguages(ctx, projectID, siteID, in)
	}
	return nil, sitedom.ErrSiteNotFound
}

func newSiteLanguagesRouter(svc sitedom.Service) chi.Router {
	r := chi.NewRouter()
	h := handler.NewSiteHandler(svc)
	r.Patch("/projects/{projectId}/sites/{siteId}/languages", h.UpdateSiteLanguages)
	return r
}

func TestUpdateSiteLanguages_Success(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteLanguagesSvc{
		setLanguages: func(_ context.Context, pid, sid uuid.UUID, _ sitedom.SetSiteLanguagesInput) (*sitedom.SetSiteLanguagesResult, error) {
			if pid != projectID || sid != siteID {
				t.Errorf("expected %s/%s, got %s/%s", projectID, siteID, pid, sid)
			}
			return &sitedom.SetSiteLanguagesResult{
				Site: &sitedom.Site{
					ID: sid, ProjectID: pid, Slug: "x", Status: sitedom.StatusReady,
					Locales: []string{"ru", "en"}, DefaultLocale: "ru",
				},
				Applied: true,
			}, nil
		},
	}
	r := newSiteLanguagesRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/languages", projectID, siteID),
		jsonBody(t, map[string]any{"locales": []string{"en", "ru"}, "default_locale": "ru"}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var env struct {
		Data dto.SiteLanguagesResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if !env.Data.Applied || env.Data.Reason != "" {
		t.Fatalf("payload state wrong: %+v", env.Data)
	}
	if got := fmt.Sprint(env.Data.Site.Locales); got != "[ru en]" || env.Data.Site.DefaultLocale != "ru" {
		t.Fatalf("payload locales wrong: %v / %q", env.Data.Site.Locales, env.Data.Site.DefaultLocale)
	}
	if len(svc.lastIn.Locales) != 2 || svc.lastIn.Locales[0] != "en" || svc.lastIn.DefaultLocale != "ru" {
		t.Errorf("input not forwarded: %+v", svc.lastIn)
	}
}

// A site that has never had languages chosen answers with an empty array, not
// null — the panel maps the list without a nil check.
func TestUpdateSiteLanguages_SingleLanguageSiteSerialisesEmptyList(t *testing.T) {
	projectID, siteID := uuid.New(), uuid.New()
	svc := &fakeSiteLanguagesSvc{
		setLanguages: func(_ context.Context, pid, sid uuid.UUID, _ sitedom.SetSiteLanguagesInput) (*sitedom.SetSiteLanguagesResult, error) {
			return &sitedom.SetSiteLanguagesResult{
				Site:   &sitedom.Site{ID: sid, ProjectID: pid, Status: sitedom.StatusReady},
				Reason: sitedom.ReasonLanguagesNotReady,
			}, nil
		},
	}
	r := newSiteLanguagesRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/languages", projectID, siteID),
		jsonBody(t, map[string]any{}))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	data := raw["data"].(map[string]any)
	site := data["site"].(map[string]any)
	locales, ok := site["locales"].([]any)
	if !ok || len(locales) != 0 {
		t.Fatalf("site.locales = %v, want an empty array", site["locales"])
	}
	if data["applied"] != false {
		t.Errorf("applied = %v, want false", data["applied"])
	}
}

func TestUpdateSiteLanguages_Errors(t *testing.T) {
	cases := []struct {
		err  error
		want int
		code string
	}{
		{fmt.Errorf("%w: %q is not a language tag", sitedom.ErrSiteLanguagesInvalid, "not a tag"), http.StatusBadRequest, "SITE_LANGUAGES_INVALID"},
		{sitedom.ErrSiteNotFound, http.StatusNotFound, "SITE_NOT_FOUND"},
	}
	for _, c := range cases {
		svc := &fakeSiteLanguagesSvc{setLanguages: func(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ sitedom.SetSiteLanguagesInput) (*sitedom.SetSiteLanguagesResult, error) {
			return nil, c.err
		}}
		r := newSiteLanguagesRouter(svc)

		w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/languages", uuid.New(), uuid.New()),
			jsonBody(t, map[string]any{"locales": []string{"en"}}))
		if w.Code != c.want {
			t.Errorf("%v: expected %d, got %d: %s", c.err, c.want, w.Code, w.Body.String())
			continue
		}
		if got := errorCode(t, w); got != c.code {
			t.Errorf("%v: unexpected error_code %s, want %s", c.err, got, c.code)
		}
	}
}

func TestUpdateSiteLanguages_RejectsMalformedBody(t *testing.T) {
	svc := &fakeSiteLanguagesSvc{}
	r := newSiteLanguagesRouter(svc)

	w := do(t, r, http.MethodPatch, fmt.Sprintf("/projects/%s/sites/%s/languages", uuid.New(), uuid.New()),
		bytes.NewBufferString("{not json"))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if svc.calls != 0 {
		t.Errorf("service called %d times on a malformed body", svc.calls)
	}
}
