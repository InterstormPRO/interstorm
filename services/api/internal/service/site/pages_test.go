package sitesvc

// The pages service half (slice 3). What these tests own is the wiring around
// the two scripts: the inventory decodes into the domain's pages with the
// site's languages carried into the dump, a refused write maps to the sentinels
// the error surface knows, and the caps refuse before the environment is ever
// touched. The scripts' own behaviour lives in pages_script_test.go.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// pagesEnvs answers the two page scripts; answer is handed the whole command
// line, which is how the tests see the base64 payload the service carried.
func pagesEnvs(list, write func(script string) (string, int, error)) *fakeContentEnvs {
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"node " + contentScriptsDir + "/pages.mjs":       list,
			"node " + contentScriptsDir + "/pages-write.mjs": write,
		},
	}
}

// pagesPayload decodes the base64 argv the service passed to a script call.
// The recorded command is the whole launch script, so the payload is read off
// the line that actually runs the named script.
func pagesPayload(t *testing.T, script, name string) map[string]any {
	t.Helper()
	marker := "node " + contentScriptsDir + "/" + name
	var line string
	for _, l := range strings.Split(script, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), marker) {
			line = strings.TrimSpace(l)
		}
	}
	if line == "" {
		t.Fatalf("command does not run %s:\n%s", name, script)
	}
	fields := strings.Fields(line)
	if len(fields) < 3 {
		t.Fatalf("command carries no payload: %q", line)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.Trim(fields[len(fields)-1], "'\""))
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("payload %q: %v", raw, err)
	}
	return out
}

func TestListSitePagesCarriesTheLanguagesAndDecodes(t *testing.T) {
	var seen string
	envs := pagesEnvs(func(script string) (string, int, error) {
		seen = script
		return `{"ok":true,"pages":[{"route":"/","file":"src/content/pages/home.json","kind":"template","entry":"home","editable":true,"inMenu":true,"locale":"","title":"Home","description":"","updatedAt":"2026-01-01T00:00:00Z","size":10},{"route":"/old","file":"src/pages/old.astro","kind":"custom","entry":"","editable":false,"inMenu":false,"locale":"","title":"Old","description":"","updatedAt":"2026-01-02T00:00:00Z","size":20}]}`, 0, nil
	}, nil)
	svc, _, site := contentReadySite(t, envs)
	site.Locales = []string{"en", "ru"}

	pages, err := svc.ListSitePages(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListSitePages: %v", err)
	}
	if len(pages) != 2 || pages[0].Route != "/" || pages[1].Title != "Old" {
		t.Fatalf("pages = %+v, want the dump's two routes", pages)
	}
	// The two halves of the inventory keep their difference: the collection
	// entry is addressable and editable, the owner's file is neither.
	if pages[0].Kind != sitedom.PageKindTemplate || pages[0].Entry != "home" || !pages[0].Editable || !pages[0].InMenu {
		t.Errorf("template page = %+v, want the entry the editor saves to", pages[0])
	}
	if pages[1].Kind != sitedom.PageKindCustom || pages[1].Editable || pages[1].Entry != "" {
		t.Errorf("custom page = %+v, want a route the studio only previews", pages[1])
	}
	// The site's languages travel with the dump so the script can mark the
	// routes that belong to one.
	payload := pagesPayload(t, seen, "pages.mjs")
	locales, _ := payload["locales"].([]any)
	if len(locales) != 2 || locales[0] != "en" || locales[1] != "ru" {
		t.Errorf("locales = %v, want the site's languages", payload["locales"])
	}
}

func TestListSitePagesFailsOnExecError(t *testing.T) {
	envs := pagesEnvs(func(string) (string, int, error) {
		return "boom", 1, nil
	}, nil)
	svc, _, site := contentReadySite(t, envs)

	_, err := svc.ListSitePages(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrContentExecFailed) {
		t.Fatalf("err = %v, want ErrContentExecFailed", err)
	}
}

func TestCreateSitePageWritesThePayload(t *testing.T) {
	var seen string
	envs := pagesEnvs(nil, func(script string) (string, int, error) {
		seen = script
		return `{"ok":true,"file":"src/content/pages/about.json","entry":"about","route":"/about","size":42,"updatedAt":"2026-01-03T00:00:00Z","menu":"added","routeFile":"ok"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)
	site.DefaultLocale = "ru"

	page, err := svc.CreateSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageInput{
		Route:       "/about",
		Title:       " About ",
		Description: "Who we are",
		Template:    sitedom.PageTemplatePage,
		AddToMenu:   true,
	})
	if err != nil {
		t.Fatalf("CreateSitePage: %v", err)
	}
	// The answer is a template page: the route and the entry the script wrote,
	// and the editability the studio needs to let the owner click into it.
	if page.Route != "/about" || page.File != "src/content/pages/about.json" || page.Kind != sitedom.PageKindTemplate {
		t.Errorf("page = %+v, want the written entry at its route", page)
	}
	if page.Entry != "about" || !page.Editable || !page.InMenu {
		t.Errorf("page = %+v, want the entry, editability and the menu state", page)
	}
	if page.Title != "About" || page.Size != 42 || page.UpdatedAt != "2026-01-03T00:00:00Z" {
		t.Errorf("page = %+v, want the report's identity", page)
	}
	payload := pagesPayload(t, seen, "pages-write.mjs")
	if payload["route"] != "about" || payload["title"] != "About" || payload["template"] != "page" || payload["addToMenu"] != true {
		t.Errorf("payload = %v, want the trimmed route and the flags", payload)
	}
	// The page is written in the site's own language, so a Russian site gets a
	// Russian heading instead of the English fallback.
	if payload["locale"] != "ru" {
		t.Errorf("payload locale = %v, want the site's default language", payload["locale"])
	}
}

func TestCreateSitePageMapsTheScriptRefusals(t *testing.T) {
	cases := []struct {
		reason string
		want   error
	}{
		{"exists", sitedom.ErrSitePageExists},
		// A route an owner's .astro file answers is the same conflict for the
		// owner: the studio cannot land a page where one is already served.
		{"hidden", sitedom.ErrSitePageExists},
		{"bad-route", sitedom.ErrSitePageRouteInvalid},
		{"bad-title", sitedom.ErrSitePageInvalid},
	}
	for _, c := range cases {
		envs := pagesEnvs(nil, func(string) (string, int, error) {
			return `{"ok":false,"reason":"` + c.reason + `"}`, 1, nil
		})
		svc, _, site := contentReadySite(t, envs)

		_, err := svc.CreateSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageInput{
			Route: "about", Title: "About",
		})
		if !errors.Is(err, c.want) {
			t.Errorf("reason %q: err = %v, want %v", c.reason, err, c.want)
		}
	}
}

func TestCreateSitePageRefusesBeforeTheEnvironment(t *testing.T) {
	envs := pagesEnvs(nil, nil)
	svc, _, site := contentReadySite(t, envs)

	bad := []sitedom.SitePageInput{
		{Route: "../secret", Title: "X"},                 // traversal
		{Route: "About", Title: "X"},                     // not lowercase
		{Route: "a b", Title: "X"},                       // a space
		{Route: "about", Title: ""},                      // no title
		{Route: "about", Title: "X", Template: "wizard"}, // unknown template
	}
	for _, in := range bad {
		if _, err := svc.CreateSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(), in); err == nil {
			t.Errorf("input %+v was accepted", in)
		}
	}
	if envs.execTotal() != 0 {
		t.Errorf("the refused payloads reached the environment: %d execs", envs.execTotal())
	}
}

// manifestEnvs answers only the manifest read — the command is a plain shell
// test and cat, not one of the pipeline scripts, so it is matched on the path
// the kit writes its manifest to.
func manifestEnvs(answer func(script string) (string, int, error)) *fakeContentEnvs {
	return &fakeContentEnvs{
		env:       runningEnv(),
		responses: map[string]func(script string) (string, int, error){"kit.manifest.json": answer},
	}
}

func TestGetKitManifestReadsTheWorkspaceFile(t *testing.T) {
	var seen string
	envs := manifestEnvs(func(script string) (string, int, error) {
		seen = script
		// The real file is pretty-printed; the service flattens it inside the
		// environment, and a shell banner ahead of it must not break the read.
		return "Welcome to the workspace\n{\"version\":1,\"fields\":{" +
			"\"pages/home/hero.title\":{\"kind\":\"text\",\"label\":{\"ru\":\"Заголовок\",\"en\":\"Title\"},\"required\":true}," +
			"\"site/site/logo\":{\"kind\":\"image\",\"label\":{\"en\":\"Logo\"}}}}", 0, nil
	})
	svc, _, site := contentReadySite(t, envs)

	manifest, err := svc.GetKitManifest(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetKitManifest: %v", err)
	}
	if manifest.Version != 1 || len(manifest.Fields) != 2 {
		t.Fatalf("manifest = %+v, want the workspace's two fields", manifest)
	}
	field, ok := manifest.Field("pages/home/hero.title")
	if !ok || field.Kind != sitedom.KitFieldText || !field.Required || field.LabelFor("ru") != "Заголовок" {
		t.Errorf("hero.title = %+v %v, want the required text field", field, ok)
	}
	if logo, ok := manifest.Field("site/site/logo"); !ok || logo.Kind != sitedom.KitFieldImage || logo.Required {
		t.Errorf("logo = %+v %v, want the optional image field", logo, ok)
	}
	// The read is addressed inside the site's project directory, where every
	// other content step runs.
	if !strings.Contains(seen, "cd '") || !strings.Contains(seen, sitedom.KitManifestRelPath) {
		t.Errorf("command = %q, want the workspace-relative manifest path", seen)
	}
}

// A workspace with no manifest is the normal state for a site scaffolded before
// stage 3, not a failure: the studio labels fields by their path instead.
func TestGetKitManifestIsLenientWhenTheKitWroteNone(t *testing.T) {
	for _, out := range []string{`{"absent":true}`, "", "   "} {
		envs := manifestEnvs(func(string) (string, int, error) { return out, 0, nil })
		svc, _, site := contentReadySite(t, envs)

		manifest, err := svc.GetKitManifest(context.Background(), site.ProjectID, site.ID)
		if err != nil {
			t.Fatalf("GetKitManifest(%q): %v", out, err)
		}
		if !manifest.Empty() {
			t.Errorf("output %q: manifest = %+v, want an empty one", out, manifest)
		}
	}
}

// A manifest someone edited into invalid JSON says nothing about the fields the
// preview marks, so the studio is handed the empty contract rather than an
// error it cannot show the owner anything about.
func TestGetKitManifestSurvivesABrokenFile(t *testing.T) {
	envs := manifestEnvs(func(string) (string, int, error) { return `{"version":1,"fields":{`, 0, nil })
	svc, _, site := contentReadySite(t, envs)

	manifest, err := svc.GetKitManifest(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("GetKitManifest: %v", err)
	}
	if !manifest.Empty() {
		t.Errorf("manifest = %+v, want an empty one for a file that will not parse", manifest)
	}
}

// The chrome write: the service carries the entry and both flags into
// pages-chrome.mjs, maps what the script wrote into a template page, and
// commits the result under a message naming the route.
func TestSetSitePageChromeWritesTheFlags(t *testing.T) {
	var seen string
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"grep -q hideHeader": func(string) (string, int, error) { return "", 0, nil },
			"node " + contentScriptsDir + "/pages-chrome.mjs": func(script string) (string, int, error) {
				seen = script
				return `{"ok":true,"file":"src/content/pages/ru/about.json","entry":"ru/about","route":"/ru/about","title":"О нас","description":"Кто мы","hideHeader":true,"hideFooter":false,"size":42,"updatedAt":"2026-01-03T00:00:00Z"}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)
	site.Locales = []string{"en", "ru"}

	page, err := svc.SetSitePageChrome(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageChromeInput{
		Entry: "/ru/about", HideHeader: true,
	})
	if err != nil {
		t.Fatalf("SetSitePageChrome: %v", err)
	}
	if page.Route != "/ru/about" || page.File != "src/content/pages/ru/about.json" || page.Entry != "ru/about" {
		t.Errorf("page = %+v, want the written entry at its route", page)
	}
	if page.Kind != sitedom.PageKindTemplate || !page.Editable || !page.Toggleable {
		t.Errorf("page = %+v, want the toggleable template page", page)
	}
	if !page.HideHeader || page.HideFooter {
		t.Errorf("page = %+v, want hideHeader on and hideFooter off", page)
	}
	if page.Locale != "ru" || page.Title != "О нас" || page.Size != 42 || page.UpdatedAt != "2026-01-03T00:00:00Z" {
		t.Errorf("page = %+v, want the locale and the report's identity", page)
	}
	payload := pagesPayload(t, seen, "pages-chrome.mjs")
	if payload["entry"] != "ru/about" || payload["hideHeader"] != true || payload["hideFooter"] != false {
		t.Errorf("payload = %v, want the trimmed entry and the flags", payload)
	}
	committed := false
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "content: page chrome /ru/about") {
			committed = true
		}
	}
	if !committed {
		t.Error("the chrome write was not committed")
	}
}

func TestSetSitePageChromeMapsTheScriptRefusals(t *testing.T) {
	cases := []struct {
		reason string
		want   error
	}{
		{"missing", sitedom.ErrSitePageMissing},
		{"bad-route", sitedom.ErrSitePageRouteInvalid},
		{"bad-entry", sitedom.ErrSitePageInvalid},
	}
	for _, c := range cases {
		envs := &fakeContentEnvs{
			env: runningEnv(),
			responses: map[string]func(script string) (string, int, error){
				"grep -q hideHeader": func(string) (string, int, error) { return "", 0, nil },
				"node " + contentScriptsDir + "/pages-chrome.mjs": func(string) (string, int, error) {
					return `{"ok":false,"reason":"` + c.reason + `"}`, 1, nil
				},
			},
		}
		svc, _, site := contentReadySite(t, envs)

		_, err := svc.SetSitePageChrome(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageChromeInput{
			Entry: "about", HideHeader: true,
		})
		if !errors.Is(err, c.want) {
			t.Errorf("reason %q: err = %v, want %v", c.reason, err, c.want)
		}
	}
}

func TestSetSitePageChromeRefusesBeforeTheEnvironment(t *testing.T) {
	envs := &fakeContentEnvs{env: runningEnv()}
	svc, _, site := contentReadySite(t, envs)

	for _, entry := range []string{"", "../secret", "About", "a b", "a//b"} {
		if _, err := svc.SetSitePageChrome(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageChromeInput{
			Entry: entry, HideHeader: true,
		}); !errors.Is(err, sitedom.ErrSitePageRouteInvalid) {
			t.Errorf("entry %q: err = %v, want ErrSitePageRouteInvalid", entry, err)
		}
	}
	if envs.execTotal() != 0 {
		t.Errorf("the refused payloads reached the environment: %d execs", envs.execTotal())
	}
}

// A kit whose schema predates the flags would strip them on the next content
// read, so the service re-applies the kit before writing — the probe, then the
// kit, then the chrome write.
func TestSetSitePageChromeReappliesAStaleKit(t *testing.T) {
	var order []string
	envs := &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"grep -q hideHeader": func(string) (string, int, error) {
				order = append(order, "probe")
				return "", 1, nil
			},
			"node " + contentScriptsDir + "/kit.mjs": func(string) (string, int, error) {
				order = append(order, "kit")
				return `{"ok":true,"installed":true}`, 0, nil
			},
			"node " + contentScriptsDir + "/pages-chrome.mjs": func(string) (string, int, error) {
				order = append(order, "chrome")
				return `{"ok":true,"file":"src/content/pages/about.json","entry":"about","route":"/about","title":"About","description":"","hideHeader":false,"hideFooter":true,"size":10,"updatedAt":"2026-01-03T00:00:00Z"}`, 0, nil
			},
		},
	}
	svc, _, site := contentReadySite(t, envs)

	page, err := svc.SetSitePageChrome(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageChromeInput{
		Entry: "about", HideFooter: true,
	})
	if err != nil {
		t.Fatalf("SetSitePageChrome: %v", err)
	}
	if !page.HideFooter {
		t.Errorf("page = %+v, want hideFooter on", page)
	}
	if len(order) != 3 || order[0] != "probe" || order[1] != "kit" || order[2] != "chrome" {
		t.Errorf("order = %v, want probe, kit, chrome", order)
	}
}

func TestGetKitManifestReportsAnUnreachableWorkspace(t *testing.T) {
	envs := manifestEnvs(func(string) (string, int, error) { return "boom", 1, nil })
	svc, _, site := contentReadySite(t, envs)

	_, err := svc.GetKitManifest(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrContentExecFailed) {
		t.Fatalf("err = %v, want ErrContentExecFailed", err)
	}
}
