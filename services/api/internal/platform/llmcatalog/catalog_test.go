package llmcatalog

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestDefaultCatalogMatchesAgentRunner(t *testing.T) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	path := filepath.Join(filepath.Dir(sourceFile), "..", "..", "..", "..", "agent-runner", "data", "llm_models.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read agent-runner catalog: %v", err)
	}
	want, err := parseCatalog(raw)
	if err != nil {
		t.Fatalf("parse agent-runner catalog: %v", err)
	}
	got, err := Catalog()
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("API default catalog differs from services/agent-runner/data/llm_models.json")
	}
}

func TestDefaultCatalogProviderAndModelCounts(t *testing.T) {
	catalog, err := Catalog()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(catalog); got != 25 {
		t.Fatalf("provider count = %d, want 25", got)
	}
	total := 0
	for key, provider := range catalog {
		total += len(provider.Models)
		if len(provider.Models) == 0 {
			t.Errorf("provider %q has no models", key)
		}
	}
	if total != 321 {
		t.Fatalf("model count = %d, want 321", total)
	}
	interstorm, ok := catalog["Interstorm"]
	if !ok {
		t.Fatal("Interstorm provider missing")
	}
	if interstorm.BaseURL != "https://api.interstorm.site/api/v1" {
		t.Fatalf("Interstorm base URL = %q", interstorm.BaseURL)
	}
	if len(interstorm.Models) != 34 {
		t.Fatalf("Interstorm model count = %d, want 34", len(interstorm.Models))
	}
}
