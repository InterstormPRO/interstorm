package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

type fakeLLMCatalogSvc struct {
	admin        *llmcatalogdom.AdminCatalog
	effective    llmcatalogdom.EffectiveCatalog
	adminErr     error
	effectiveErr error
	updateErr    error

	lastInput llmcatalogdom.UpdateInput
	lastActor uuid.UUID
	updates   int
}

func (f *fakeLLMCatalogSvc) Effective(context.Context) (llmcatalogdom.EffectiveCatalog, error) {
	return f.effective, f.effectiveErr
}

func (f *fakeLLMCatalogSvc) GetAdmin(context.Context) (*llmcatalogdom.AdminCatalog, error) {
	return f.admin, f.adminErr
}

func (f *fakeLLMCatalogSvc) Update(_ context.Context, input llmcatalogdom.UpdateInput, actor uuid.UUID) (*llmcatalogdom.AdminCatalog, error) {
	f.updates++
	f.lastInput = input
	f.lastActor = actor
	return f.admin, f.updateErr
}

var _ llmcatalogdom.Service = (*fakeLLMCatalogSvc)(nil)

func newLLMCatalogTestRouter(svc llmcatalogdom.Service) chi.Router {
	h := handler.NewLLMCatalogHandler(svc)
	r := chi.NewRouter()
	r.Get("/admin/settings/llm-catalog", h.GetAdmin)
	r.Put("/admin/settings/llm-catalog", h.Update)
	r.Get("/agents/llm-models", h.GetEffective)
	return r
}

func doLLMCatalogRequest(t *testing.T, h http.Handler, method, path, body string, actor *uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	ctx := context.Background()
	if actor != nil {
		ctx = middleware.WithActorID(ctx, *actor)
	}
	req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLLMCatalogHandlerGetAdmin(t *testing.T) {
	actor := uuid.New()
	svc := &fakeLLMCatalogSvc{admin: &llmcatalogdom.AdminCatalog{
		Providers: []llmcatalogdom.AdminProvider{{
			Key: "anthropic", BaseURL: "https://api.anthropic.com", Enabled: false,
			Models: []string{}, DefaultModels: []string{"claude-default"},
		}},
		UpdatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		UpdatedBy: &actor,
	}}
	h := newLLMCatalogTestRouter(svc)

	rec := doLLMCatalogRequest(t, h, http.MethodGet, "/admin/settings/llm-catalog", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		Success bool `json:"success"`
		Data    struct {
			Providers []struct {
				Key           string   `json:"key"`
				BaseURL       string   `json:"base_url"`
				Enabled       bool     `json:"enabled"`
				Models        []string `json:"models"`
				DefaultModels []string `json:"default_models"`
			} `json:"providers"`
			UpdatedAt time.Time  `json:"updated_at"`
			UpdatedBy *uuid.UUID `json:"updated_by"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.Success || len(envelope.Data.Providers) != 1 {
		t.Fatalf("unexpected envelope: %+v", envelope)
	}
	provider := envelope.Data.Providers[0]
	if provider.Key != "anthropic" || provider.BaseURL != "https://api.anthropic.com" || provider.Enabled {
		t.Fatalf("unexpected provider: %+v", provider)
	}
	if provider.Models == nil || len(provider.Models) != 0 || len(provider.DefaultModels) != 1 {
		t.Fatalf("unexpected model lists: %+v", provider)
	}
	if envelope.Data.UpdatedBy == nil || *envelope.Data.UpdatedBy != actor {
		t.Fatalf("updated_by = %v, want %s", envelope.Data.UpdatedBy, actor)
	}
}

func TestLLMCatalogHandlerUpdateForwardsOverridesAndActor(t *testing.T) {
	actor := uuid.New()
	svc := &fakeLLMCatalogSvc{admin: &llmcatalogdom.AdminCatalog{Providers: []llmcatalogdom.AdminProvider{}}}
	h := newLLMCatalogTestRouter(svc)
	body := `{"disabled_providers":["anthropic"],"model_overrides":{"openai":["gpt-custom"]}}`

	rec := doLLMCatalogRequest(t, h, http.MethodPut, "/admin/settings/llm-catalog", body, &actor)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if svc.updates != 1 || svc.lastActor != actor {
		t.Fatalf("updates = %d, actor = %s, want 1 and %s", svc.updates, svc.lastActor, actor)
	}
	if len(svc.lastInput.DisabledProviders) != 1 || svc.lastInput.DisabledProviders[0] != "anthropic" {
		t.Fatalf("disabled providers = %v", svc.lastInput.DisabledProviders)
	}
	if got := svc.lastInput.ModelOverrides["openai"]; len(got) != 1 || got[0] != "gpt-custom" {
		t.Fatalf("model overrides = %v", svc.lastInput.ModelOverrides)
	}
}

func TestLLMCatalogHandlerUpdateRejectsMalformedBodies(t *testing.T) {
	actor := uuid.New()
	for _, body := range []string{
		``,
		`null`,
		`[]`,
		`{"disabled_providers":{}}`,
		`{"model_overrides":[]}`,
		`{"model_overrides":{"openai":"gpt-custom"}}`,
		`{} {}`,
	} {
		t.Run(body, func(t *testing.T) {
			svc := &fakeLLMCatalogSvc{}
			h := newLLMCatalogTestRouter(svc)
			rec := doLLMCatalogRequest(t, h, http.MethodPut, "/admin/settings/llm-catalog", body, &actor)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
			}
			if svc.updates != 0 {
				t.Fatal("malformed body reached the service")
			}
		})
	}
}

func TestLLMCatalogHandlerUpdateRequiresActor(t *testing.T) {
	svc := &fakeLLMCatalogSvc{}
	h := newLLMCatalogTestRouter(svc)
	rec := doLLMCatalogRequest(t, h, http.MethodPut, "/admin/settings/llm-catalog", `{}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if svc.updates != 0 {
		t.Fatal("unauthenticated update reached the service")
	}
}

func TestLLMCatalogHandlerUpdateMapsValidationError(t *testing.T) {
	actor := uuid.New()
	svc := &fakeLLMCatalogSvc{updateErr: llmcatalogdom.ErrInvalidOverrides}
	h := newLLMCatalogTestRouter(svc)
	rec := doLLMCatalogRequest(t, h, http.MethodPut, "/admin/settings/llm-catalog", `{}`, &actor)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
	var envelope struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.ErrorCode != "BAD_REQUEST" {
		t.Fatalf("error_code = %q, want BAD_REQUEST", envelope.ErrorCode)
	}
}

func TestLLMCatalogHandlerGetEffectivePreservesRawShape(t *testing.T) {
	svc := &fakeLLMCatalogSvc{effective: llmcatalogdom.EffectiveCatalog{
		"anthropic": {Models: []string{"claude-custom"}, BaseURL: "https://api.anthropic.com"},
	}}
	h := newLLMCatalogTestRouter(svc)
	rec := doLLMCatalogRequest(t, h, http.MethodGet, "/agents/llm-models", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got map[string]struct {
		Models  []string `json:"models"`
		BaseURL string   `json:"base_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got["anthropic"].Models) != 1 || got["anthropic"].Models[0] != "claude-custom" || got["anthropic"].BaseURL != "https://api.anthropic.com" {
		t.Fatalf("unexpected effective catalog: %s", rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte(`"success"`)) || bytes.Contains(rec.Body.Bytes(), []byte(`"data"`)) {
		t.Fatalf("effective catalog must not use an envelope: %s", rec.Body.String())
	}
}

func TestLLMCatalogHandlerErrorsAreInternal(t *testing.T) {
	svc := &fakeLLMCatalogSvc{
		adminErr:     errors.New("database password leaked"),
		effectiveErr: errors.New("database password leaked"),
	}
	h := newLLMCatalogTestRouter(svc)
	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodGet, "/admin/settings/llm-catalog"},
		{http.MethodGet, "/agents/llm-models"},
	} {
		rec := doLLMCatalogRequest(t, h, tc.method, tc.path, "", nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s status = %d, want 500", tc.path, rec.Code)
		}
		if bytes.Contains(rec.Body.Bytes(), []byte("database password leaked")) {
			t.Fatalf("%s leaked internal error: %s", tc.path, rec.Body.String())
		}
	}
}
