package llmcatalogsvc

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	llmcatalogdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/llmcatalog"
)

type fakeRepository struct {
	row       *llmcatalogdom.Overrides
	writeErr  error
	lockCalls int
}

func (r *fakeRepository) Get(context.Context) (*llmcatalogdom.Overrides, error) {
	return cloneOverrides(r.row), nil
}

func (r *fakeRepository) WithLock(_ context.Context, fn func(*llmcatalogdom.Overrides) (*llmcatalogdom.Overrides, error)) (*llmcatalogdom.Overrides, error) {
	r.lockCalls++
	if r.writeErr != nil {
		return nil, r.writeErr
	}
	updated, err := fn(cloneOverrides(r.row))
	if err != nil {
		return nil, err
	}
	if updated != nil {
		r.row = cloneOverrides(updated)
	}
	return cloneOverrides(r.row), nil
}

func newTestService(t *testing.T) (*Service, *fakeRepository) {
	t.Helper()
	repo := &fakeRepository{row: &llmcatalogdom.Overrides{
		DisabledProviders: []string{},
		ModelOverrides:    map[string][]string{},
		UpdatedAt:         time.Now().UTC(),
	}}
	svc, err := New(repo)
	if err != nil {
		t.Fatal(err)
	}
	return svc, repo
}

func TestEffectiveDefaultsAndOverrides(t *testing.T) {
	svc, repo := newTestService(t)
	effective, err := svc.Effective(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(effective) != 25 {
		t.Fatalf("effective provider count = %d, want 25", len(effective))
	}
	if !reflect.DeepEqual(effective["anthropic"].Models, svc.defaults["anthropic"].Models) {
		t.Fatal("default Anthropic models changed")
	}

	repo.row.DisabledProviders = []string{"anthropic"}
	repo.row.ModelOverrides = map[string][]string{"openai": {"gpt-custom"}}
	effective, err = svc.Effective(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := effective["anthropic"]; ok {
		t.Fatal("disabled provider remains effective")
	}
	if got := effective["openai"].Models; !reflect.DeepEqual(got, []string{"gpt-custom"}) {
		t.Fatalf("OpenAI models = %v", got)
	}
	if effective["openai"].BaseURL != "https://api.openai.com" {
		t.Fatalf("OpenAI base URL = %q", effective["openai"].BaseURL)
	}
}

func TestUpdateCanonicalizesAndResets(t *testing.T) {
	svc, repo := newTestService(t)
	actor := uuid.New()
	admin, err := svc.Update(t.Context(), llmcatalogdom.UpdateInput{
		DisabledProviders: []string{" ANTHROPIC "},
		ModelOverrides: map[string][]string{
			"OpenAI": {" gpt-custom ", "gpt-5"},
		},
	}, actor)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repo.row.DisabledProviders, []string{"anthropic"}) {
		t.Fatalf("disabled providers = %v", repo.row.DisabledProviders)
	}
	if got := repo.row.ModelOverrides["openai"]; !reflect.DeepEqual(got, []string{"gpt-custom", "gpt-5"}) {
		t.Fatalf("OpenAI override = %v", got)
	}
	if repo.row.UpdatedBy == nil || *repo.row.UpdatedBy != actor {
		t.Fatal("updated_by was not recorded")
	}
	if repo.row.UpdatedAt.Location() != time.UTC {
		t.Fatalf("updated_at location = %v", repo.row.UpdatedAt.Location())
	}
	if len(admin.Providers) != 25 {
		t.Fatalf("admin provider count = %d", len(admin.Providers))
	}
	found := false
	for _, provider := range admin.Providers {
		if provider.Key == "anthropic" {
			found = true
			if provider.Enabled || len(provider.DefaultModels) == 0 {
				t.Fatalf("disabled Anthropic admin row = %+v", provider)
			}
		}
	}
	if !found {
		t.Fatal("admin view omitted disabled provider")
	}

	admin, err = svc.Update(t.Context(), llmcatalogdom.UpdateInput{}, actor)
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.row.DisabledProviders) != 0 || len(repo.row.ModelOverrides) != 0 {
		t.Fatalf("reset did not clear overrides: %+v", repo.row)
	}
	for _, provider := range admin.Providers {
		if !provider.Enabled || !reflect.DeepEqual(provider.Models, provider.DefaultModels) {
			t.Fatalf("reset provider %q = %+v", provider.Key, provider)
		}
	}
}

func TestUpdateRejectsInvalidOverrides(t *testing.T) {
	svc, repo := newTestService(t)
	allDisabled := make([]string, 0, len(svc.defaults))
	for key := range svc.defaults {
		allDisabled = append(allDisabled, key)
	}
	tooMany := make([]string, MaxModelsPerProvider+1)
	for i := range tooMany {
		tooMany[i] = "model"
	}
	tests := []struct {
		name  string
		input llmcatalogdom.UpdateInput
	}{
		{name: "unknown disabled provider", input: llmcatalogdom.UpdateInput{DisabledProviders: []string{"missing"}}},
		{name: "unknown model provider", input: llmcatalogdom.UpdateInput{ModelOverrides: map[string][]string{"missing": {"model"}}}},
		{name: "duplicate disabled provider", input: llmcatalogdom.UpdateInput{DisabledProviders: []string{"openai", "OpenAI"}}},
		{name: "duplicate canonical model provider", input: llmcatalogdom.UpdateInput{ModelOverrides: map[string][]string{"openai": {"a"}, "OpenAI": {"b"}}}},
		{name: "empty model", input: llmcatalogdom.UpdateInput{ModelOverrides: map[string][]string{"openai": {" "}}}},
		{name: "duplicate trimmed model", input: llmcatalogdom.UpdateInput{ModelOverrides: map[string][]string{"openai": {"model", " model "}}}},
		{name: "long model", input: llmcatalogdom.UpdateInput{ModelOverrides: map[string][]string{"openai": {strings.Repeat("x", MaxModelIDLength+1)}}}},
		{name: "too many models", input: llmcatalogdom.UpdateInput{ModelOverrides: map[string][]string{"openai": tooMany}}},
		{name: "enabled provider without models", input: llmcatalogdom.UpdateInput{ModelOverrides: map[string][]string{"openai": {}}}},
		{name: "all providers disabled", input: llmcatalogdom.UpdateInput{DisabledProviders: allDisabled}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := repo.lockCalls
			_, err := svc.Update(t.Context(), tt.input, uuid.New())
			if !errors.Is(err, llmcatalogdom.ErrInvalidOverrides) {
				t.Fatalf("Update error = %v, want ErrInvalidOverrides", err)
			}
			if repo.lockCalls != before {
				t.Fatal("invalid input reached the repository")
			}
		})
	}
}

func TestDisabledProviderMayHaveEmptyModels(t *testing.T) {
	svc, repo := newTestService(t)
	_, err := svc.Update(t.Context(), llmcatalogdom.UpdateInput{
		DisabledProviders: []string{"anthropic"},
		ModelOverrides:    map[string][]string{"anthropic": {}},
	}, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if models, ok := repo.row.ModelOverrides["anthropic"]; !ok || models == nil || len(models) != 0 {
		t.Fatal("empty disabled-provider override was not retained as an array")
	}
}

func TestUpdatePropagatesRepositoryError(t *testing.T) {
	svc, repo := newTestService(t)
	repo.writeErr = errors.New("database unavailable")
	_, err := svc.Update(t.Context(), llmcatalogdom.UpdateInput{}, uuid.New())
	if !errors.Is(err, repo.writeErr) {
		t.Fatalf("Update error = %v", err)
	}
}

func cloneOverrides(in *llmcatalogdom.Overrides) *llmcatalogdom.Overrides {
	if in == nil {
		return nil
	}
	out := &llmcatalogdom.Overrides{
		DisabledProviders: append([]string{}, in.DisabledProviders...),
		ModelOverrides:    cloneModelOverrides(in.ModelOverrides),
		UpdatedAt:         in.UpdatedAt,
	}
	if in.UpdatedBy != nil {
		id := *in.UpdatedBy
		out.UpdatedBy = &id
	}
	return out
}
