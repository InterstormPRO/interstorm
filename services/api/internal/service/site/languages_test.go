package sitesvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// -------------------------------------------------------------------------
// Language set normalisation
// -------------------------------------------------------------------------

func TestNormalizeSiteLocales(t *testing.T) {
	over := make([]string, 0, sitedom.MaxSiteLocales+1)
	for i := 0; i <= sitedom.MaxSiteLocales; i++ {
		over = append(over, fmt.Sprintf("q%s", string(rune('a'+i%26))+string(rune('a'+i/26))))
	}
	cases := []struct {
		name    string
		in      sitedom.SetSiteLanguagesInput
		want    []string
		wantDef string
		wantErr bool
	}{
		{
			name:    "trims and drops repeats",
			in:      sitedom.SetSiteLanguagesInput{Locales: []string{" en ", "ru", "EN"}},
			want:    []string{"en", "ru"},
			wantDef: "en",
		},
		{
			name:    "default moves to the front in its own spelling",
			in:      sitedom.SetSiteLanguagesInput{Locales: []string{"en", "pt-BR"}, DefaultLocale: "pt-br"},
			want:    []string{"pt-BR", "en"},
			wantDef: "pt-BR",
		},
		{
			name: "region subtags are languages too",
			in:   sitedom.SetSiteLanguagesInput{Locales: []string{"zh-Hans-CN", "en"}},
			want: []string{"zh-Hans-CN", "en"}, wantDef: "zh-Hans-CN",
		},
		{
			name: "empty set clears the site",
			in:   sitedom.SetSiteLanguagesInput{},
			want: nil, wantDef: "",
		},
		{
			name:    "a default without a set makes no sense",
			in:      sitedom.SetSiteLanguagesInput{DefaultLocale: "en"},
			wantErr: true,
		},
		{
			name:    "a default outside the set is refused",
			in:      sitedom.SetSiteLanguagesInput{Locales: []string{"en", "ru"}, DefaultLocale: "de"},
			wantErr: true,
		},
		{
			name:    "a malformed tag is refused",
			in:      sitedom.SetSiteLanguagesInput{Locales: []string{"english"}},
			wantErr: true,
		},
		{
			name:    "a path-shaped tag is refused",
			in:      sitedom.SetSiteLanguagesInput{Locales: []string{"en/../etc"}},
			wantErr: true,
		},
		{
			name:    "too many languages",
			in:      sitedom.SetSiteLanguagesInput{Locales: over},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, def, err := normalizeSiteLocales(tc.in)
			if tc.wantErr {
				if !errors.Is(err, sitedom.ErrSiteLanguagesInvalid) {
					t.Fatalf("normalizeSiteLocales err = %v, want ErrSiteLanguagesInvalid", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeSiteLocales: %v", err)
			}
			if def != tc.wantDef {
				t.Errorf("default = %q, want %q", def, tc.wantDef)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("locales = %v, want %v", got, tc.want)
			}
		})
	}
}

// -------------------------------------------------------------------------
// SetSiteLanguages
// -------------------------------------------------------------------------

// languageSite puts a ready site with a running environment into the fake repo.
func languageSite(t *testing.T, envs siteEnvironmentAccess) (*Service, *fakeSiteRepo, *sitedom.Site) {
	t.Helper()
	return contentReadySite(t, envs)
}

// languageExec answers the two execs the language pass makes: the schema dump
// and the i18n write. The "node <dir>/…" prefix keeps the markers apart — every
// launch command also names every script it lays down.
func languageExec(languagesAnswer func(script string) (string, int, error)) *fakeContentEnvs {
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"node " + contentScriptsDir + "/dump.mjs": func(string) (string, int, error) {
				return contentDumpJSON("posts"), 0, nil
			},
			"node " + contentScriptsDir + "/languages.mjs": languagesAnswer,
		},
	}
}

func TestSetSiteLanguagesAppliesToWorkspace(t *testing.T) {
	envs := languageExec(func(string) (string, int, error) {
		return `{"ok":true,"astro":"written","content":"written","patched":1,"locales":2}`, 0, nil
	})
	svc, repo, site := languageSite(t, envs)

	res, err := svc.SetSiteLanguages(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteLanguagesInput{Locales: []string{"en", "ru"}, DefaultLocale: "ru"})
	if err != nil {
		t.Fatalf("SetSiteLanguages: %v", err)
	}
	if !res.Applied || res.Reason != "" {
		t.Fatalf("result = %+v, want applied with no reason", res)
	}
	if strings.Join(site.Locales, ",") != "ru,en" || site.DefaultLocale != "ru" {
		t.Fatalf("row = %v / %q, want [ru en] / ru", site.Locales, site.DefaultLocale)
	}
	var ran bool
	for _, cmd := range envs.execs {
		if strings.Contains(cmd, "node "+contentScriptsDir+"/languages.mjs") {
			ran = true
			if !strings.Contains(cmd, `'["ru","en"]' 'ru'`) {
				t.Errorf("language exec lost its arguments: %s", cmd)
			}
		}
	}
	if !ran {
		t.Fatal("the i18n script never ran in the workspace")
	}
	// The cached dump carries the picker for the editor's next paint.
	cached := repo.schemas[site.ID]
	if cached == nil || len(cached.Collections) != 1 {
		t.Fatalf("cached dump = %+v", cached)
	}
	assertLocaleEnum(t, cached.Collections[0].Schema, "ru", "en")
}

func TestSetSiteLanguagesWorkspaceFailureKeepsTheRow(t *testing.T) {
	envs := languageExec(func(string) (string, int, error) {
		return "boom: astro.config.mjs not found", 1, nil
	})
	svc, _, site := languageSite(t, envs)

	res, err := svc.SetSiteLanguages(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteLanguagesInput{Locales: []string{"en", "ru"}})
	if err != nil {
		t.Fatalf("SetSiteLanguages: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonLanguagesWorkspace {
		t.Fatalf("result = %+v, want workspace-failed", res)
	}
	if !strings.Contains(res.Detail, "boom") {
		t.Errorf("detail = %q, want the script's own failure", res.Detail)
	}
	if strings.Join(site.Locales, ",") != "en,ru" {
		t.Errorf("row locales = %v, want the user's choice kept", site.Locales)
	}
}

func TestSetSiteLanguagesDefersToProvisioning(t *testing.T) {
	svc, repo, site := languageSite(t, languageExec(func(string) (string, int, error) {
		return `{}`, 0, nil
	}))
	site.Status = sitedom.StatusCreating

	res, err := svc.SetSiteLanguages(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteLanguagesInput{Locales: []string{"en", "de"}})
	if err != nil {
		t.Fatalf("SetSiteLanguages: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonLanguagesNotReady {
		t.Fatalf("result = %+v, want not-ready", res)
	}
	if strings.Join(repo.sites[site.ID].Locales, ",") != "en,de" {
		t.Errorf("stored locales = %v, want the choice persisted", repo.sites[site.ID].Locales)
	}
	if len(svc.contentEnv.(*fakeContentEnvs).execs) != 0 {
		t.Error("a provisioning site must not be touched in the workspace")
	}
}

func TestSetSiteLanguagesWithoutWorkspaceAccess(t *testing.T) {
	repo := newFakeSiteRepo()
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Slug: "landing", Status: sitedom.StatusReady}
	repo.sites[site.ID] = site
	svc := New(repo, nil)

	res, err := svc.SetSiteLanguages(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteLanguagesInput{Locales: []string{"en", "fr"}})
	if err != nil {
		t.Fatalf("SetSiteLanguages: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonLanguagesNoWorkspace {
		t.Fatalf("result = %+v, want no-workspace", res)
	}
}

func TestSetSiteLanguagesRejectsMalformedSet(t *testing.T) {
	svc, _, site := languageSite(t, languageExec(func(string) (string, int, error) { return `{}`, 0, nil }))

	_, err := svc.SetSiteLanguages(context.Background(), site.ProjectID, site.ID,
		sitedom.SetSiteLanguagesInput{Locales: []string{"not a tag"}})
	if !errors.Is(err, sitedom.ErrSiteLanguagesInvalid) {
		t.Fatalf("err = %v, want ErrSiteLanguagesInvalid", err)
	}
	if len(site.Locales) != 0 {
		t.Errorf("row locales = %v, want untouched on a rejected set", site.Locales)
	}
}

func TestSetSiteLanguagesClearsBackToSingleLanguage(t *testing.T) {
	envs := languageExec(func(string) (string, int, error) {
		return `{"ok":true,"astro":"removed","content":"kept","patched":0,"locales":0}`, 0, nil
	})
	svc, repo, site := languageSite(t, envs)
	site.Locales = []string{"en", "ru"}
	site.DefaultLocale = "en"

	res, err := svc.SetSiteLanguages(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteLanguagesInput{})
	if err != nil {
		t.Fatalf("SetSiteLanguages: %v", err)
	}
	if !res.Applied {
		t.Fatalf("result = %+v, want the clear applied too", res)
	}
	if len(site.Locales) != 0 || site.DefaultLocale != "" {
		t.Errorf("row = %v / %q, want cleared", site.Locales, site.DefaultLocale)
	}
	// A single-language site's schemas are exactly what they declare.
	cached := repo.schemas[site.ID]
	if cached == nil || len(cached.Collections) != 1 {
		t.Fatalf("cached dump = %+v", cached)
	}
	if strings.Contains(string(cached.Collections[0].Schema), `"locale"`) {
		t.Errorf("schema kept a locale field after the clear: %s", cached.Collections[0].Schema)
	}
}

// -------------------------------------------------------------------------
// The CMS picker
// -------------------------------------------------------------------------

func assertLocaleEnum(t *testing.T, raw json.RawMessage, want ...string) {
	t.Helper()
	var schema map[string]json.RawMessage
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("schema is not an object: %v", err)
	}
	var props map[string]json.RawMessage
	if err := json.Unmarshal(schema["properties"], &props); err != nil {
		t.Fatalf("properties are not an object: %v", err)
	}
	var field struct {
		Type string   `json:"type"`
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(props["locale"], &field); err != nil {
		t.Fatalf("no locale property in %s", raw)
	}
	if field.Type != "string" {
		t.Errorf("locale type = %q, want string", field.Type)
	}
	if strings.Join(field.Enum, ",") != strings.Join(want, ",") {
		t.Errorf("locale enum = %v, want %v", field.Enum, want)
	}
}

func TestInjectLocaleSchemas(t *testing.T) {
	collections := []sitedom.ContentCollection{
		{Name: "posts", Schema: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}},"required":["title"]}`)},
	}
	injectLocaleSchemas(collections, []string{"en", "ru"})
	assertLocaleEnum(t, collections[0].Schema, "en", "ru")

	// The picker is the first field of the form, the declared order survives,
	// nothing is dropped.
	props := mustPropertyRaw(t, collections[0].Schema, "properties")
	var ordered jsonObject
	if err := json.Unmarshal(props, &ordered); err != nil {
		t.Fatalf("properties: %v", err)
	}
	if len(ordered.keys) == 0 || ordered.keys[0] != "locale" {
		t.Errorf("property order = %v, want locale first", ordered.keys)
	}
	if !strings.Contains(string(collections[0].Schema), `"title"`) ||
		!strings.Contains(string(collections[0].Schema), `"required"`) {
		t.Errorf("injection dropped declared schema content: %s", collections[0].Schema)
	}
}

func TestInjectLocaleSchemasKeepsDeclaredField(t *testing.T) {
	collections := []sitedom.ContentCollection{{
		Name:   "pages",
		Schema: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"},"locale":{"type":"string","description":"own words"}}}`),
	}}
	injectLocaleSchemas(collections, []string{"de", "en"})
	assertLocaleEnum(t, collections[0].Schema, "de", "en")
	if !strings.Contains(string(collections[0].Schema), "own words") {
		t.Errorf("the collection's own description was overwritten: %s", collections[0].Schema)
	}
	var props jsonObject
	if err := json.Unmarshal(mustPropertyRaw(t, collections[0].Schema, "properties"), &props); err != nil {
		t.Fatalf("properties: %v", err)
	}
	if len(props.keys) < 2 || props.keys[1] != "locale" {
		t.Errorf("locale lost its declared position: %v", props.keys)
	}
}

func TestInjectLocaleSchemasSkipsSingleLanguage(t *testing.T) {
	for _, locales := range [][]string{nil, {"en"}} {
		collections := []sitedom.ContentCollection{{Name: "posts", Schema: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"}}}`)}}
		before := string(collections[0].Schema)
		injectLocaleSchemas(collections, locales)
		if string(collections[0].Schema) != before {
			t.Errorf("schema changed for locales %v: %s", locales, collections[0].Schema)
		}
	}
}

// mustPropertyRaw returns one top-level property's raw bytes of a JSON object.
func mustPropertyRaw(t *testing.T, raw json.RawMessage, key string) json.RawMessage {
	t.Helper()
	var obj jsonObject
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	val, ok := obj.get(key)
	if !ok {
		t.Fatalf("no %q in %s", key, raw)
	}
	return val
}
