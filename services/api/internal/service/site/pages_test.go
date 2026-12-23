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
		return `{"ok":true,"pages":[{"route":"/","file":"src/pages/index.astro","kind":"static","title":"","description":"","updatedAt":"2026-01-01T00:00:00Z","size":10},{"route":"/about","file":"src/pages/about.astro","kind":"static","title":"About","description":"","updatedAt":"2026-01-02T00:00:00Z","size":20}]}`, 0, nil
	}, nil)
	svc, _, site := contentReadySite(t, envs)
	site.Locales = []string{"en", "ru"}

	pages, err := svc.ListSitePages(context.Background(), site.ProjectID, site.ID)
	if err != nil {
		t.Fatalf("ListSitePages: %v", err)
	}
	if len(pages) != 2 || pages[0].Route != "/" || pages[1].Title != "About" {
		t.Fatalf("pages = %+v, want the dump's two routes", pages)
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
		return `{"ok":true,"file":"src/pages/about.astro","size":42,"updatedAt":"2026-01-03T00:00:00Z","menu":"added"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)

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
	if page.Route != "/about" || page.File != "src/pages/about.astro" || page.Kind != sitedom.PageKindStatic {
		t.Errorf("page = %+v, want the written file at its route", page)
	}
	if page.Title != "About" || page.Size != 42 || page.UpdatedAt != "2026-01-03T00:00:00Z" {
		t.Errorf("page = %+v, want the report's identity", page)
	}
	payload := pagesPayload(t, seen, "pages-write.mjs")
	if payload["route"] != "about" || payload["title"] != "About" || payload["template"] != "page" || payload["addToMenu"] != true {
		t.Errorf("payload = %v, want the trimmed route and the flags", payload)
	}
}

func TestCreateSitePageMapsTheScriptRefusals(t *testing.T) {
	cases := []struct {
		reason string
		want   error
	}{
		{"exists", sitedom.ErrSitePageExists},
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
