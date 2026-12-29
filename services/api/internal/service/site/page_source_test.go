package sitesvc

// The page source half: creating a page from an existing source file and the
// code view's read/save. What these tests own is the wiring around the scripts —
// the staging upload the create and the save travel through, the payload shape,
// the mapped refusals, and the caps that refuse before the environment is ever
// touched. The scripts' own behaviour lives in pages_script_test.go.

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// pageSourceEnvs answers the page-source script; answer is handed the whole
// command line so the tests see the base64 payload the service carried.
func pageSourceEnvs(answer func(script string) (string, int, error)) *fakeContentEnvs {
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"node " + contentScriptsDir + "/page-source.mjs": answer,
		},
	}
}

// A page created from an existing source file stages the markup into the
// environment, names the extension in the payload and answers a custom page
// whose locale follows the route's first segment.
func TestCreateSitePageFromSourceWritesCustomFile(t *testing.T) {
	var seen string
	envs := pagesEnvs(nil, func(script string) (string, int, error) {
		seen = script
		return `{"ok":true,"kind":"custom","file":"src/pages/ru/promo.astro","entry":"","route":"/ru/promo","size":21,"updatedAt":"2026-01-03T00:00:00Z","menu":"skipped:no-settings","routeFile":"ok"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)
	site.Locales = []string{"en", "ru"}
	site.DefaultLocale = "en"

	source := "<h1>Promo</h1>\n"
	page, err := svc.CreateSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageInput{
		Route: "/ru/promo", Title: " Promo ", Source: source, SourceExt: ".astro",
	})
	if err != nil {
		t.Fatalf("CreateSitePage: %v", err)
	}
	if page.Kind != sitedom.PageKindCustom || page.File != "src/pages/ru/promo.astro" || page.Route != "/ru/promo" {
		t.Errorf("page = %+v, want the custom page file at its route", page)
	}
	if page.Editable || page.Toggleable || page.Entry != "" || page.InMenu {
		t.Errorf("page = %+v, want a custom page with no inline edit, chrome or entry", page)
	}
	if page.Locale != "ru" || page.Title != "Promo" || page.Size != 21 || page.UpdatedAt != "2026-01-03T00:00:00Z" {
		t.Errorf("page = %+v, want the route locale and the report's identity", page)
	}

	payload := pagesPayload(t, seen, "pages-write.mjs")
	if payload["sourceStaged"] != true || payload["sourceExt"] != "astro" {
		t.Errorf("payload = %v, want the staged source and its extension", payload)
	}
	if _, ok := payload["template"]; ok {
		t.Errorf("payload = %v, a source page must not carry a template", payload)
	}

	copies := envs.copySnapshot()
	if len(copies) != 1 || copies[0].dest != envScratchDir {
		t.Fatalf("copies = %+v, want one staging upload into the scratch dir", copies)
	}
	body, ok := copies[0].files[pageSourceStagingName]
	if !ok {
		t.Fatalf("staging upload = %+v, want %s", copies[0].files, pageSourceStagingName)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(body))
	if err != nil || string(decoded) != source {
		t.Errorf("staged body = %q (%v), want the markup", decoded, err)
	}
}

func TestCreateSitePageFromSourceRefusesBeforeTheEnvironment(t *testing.T) {
	envs := pagesEnvs(nil, nil)
	svc, _, site := contentReadySite(t, envs)

	bad := []struct {
		in   sitedom.SitePageInput
		want error
	}{
		{sitedom.SitePageInput{Route: "promo", Title: "X", Source: "   "}, sitedom.ErrSitePageSourceInvalid},
		{sitedom.SitePageInput{Route: "promo", Title: "X", Source: "<h1>x</h1>", SourceExt: "jsx"}, sitedom.ErrSitePageSourceInvalid},
		{sitedom.SitePageInput{Route: "promo", Title: "X", Source: strings.Repeat("a", sitedom.MaxSitePageSourceBytes+1)}, sitedom.ErrSitePageSourceTooLarge},
	}
	for _, c := range bad {
		if _, err := svc.CreateSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(), c.in); !errors.Is(err, c.want) {
			t.Errorf("input ext=%q: err = %v, want %v", c.in.SourceExt, err, c.want)
		}
	}
	if envs.execTotal() != 0 || envs.copyTotal() != 0 {
		t.Errorf("the refused payloads reached the environment: %d execs, %d uploads", envs.execTotal(), envs.copyTotal())
	}
}

func TestCreateSitePageFromSourceMapsTheScriptRefusals(t *testing.T) {
	cases := []struct {
		reason string
		want   error
	}{
		{"exists", sitedom.ErrSitePageExists},
		{"hidden", sitedom.ErrSitePageExists},
		{"kit", sitedom.ErrSitePageSourceKit},
		{"bad-source", sitedom.ErrSitePageSourceInvalid},
		{"staging-missing", sitedom.ErrSitePageSourceInvalid},
		{"too-large", sitedom.ErrSitePageSourceTooLarge},
	}
	for _, c := range cases {
		envs := pagesEnvs(nil, func(string) (string, int, error) {
			return `{"ok":false,"reason":"` + c.reason + `"}`, 1, nil
		})
		svc, _, site := contentReadySite(t, envs)

		_, err := svc.CreateSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageInput{
			Route: "promo", Title: "Promo", Source: "<h1>x</h1>",
		})
		if !errors.Is(err, c.want) {
			t.Errorf("reason %q: err = %v, want %v", c.reason, err, c.want)
		}
	}
}

func TestGetSitePageSourceReadsTheFile(t *testing.T) {
	var seen string
	envs := pageSourceEnvs(func(script string) (string, int, error) {
		seen = script
		return `{"ok":true,"op":"read","file":"src/pages/old.astro","content":"<h1>Old</h1>\n","kind":"custom","size":14,"updatedAt":"2026-01-03T00:00:00Z"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)

	src, err := svc.GetSitePageSource(context.Background(), site.ProjectID, site.ID, " src/pages/old.astro ")
	if err != nil {
		t.Fatalf("GetSitePageSource: %v", err)
	}
	if src.File != "src/pages/old.astro" || src.Content != "<h1>Old</h1>\n" || src.Kind != sitedom.PageKindCustom {
		t.Errorf("source = %+v, want the file's markup back", src)
	}
	if src.Size != 14 || src.UpdatedAt != "2026-01-03T00:00:00Z" {
		t.Errorf("source = %+v, want the report's identity", src)
	}
	payload := pagesPayload(t, seen, "page-source.mjs")
	if payload["op"] != "read" || payload["file"] != "src/pages/old.astro" {
		t.Errorf("payload = %v, want the trimmed path read", payload)
	}
}

func TestGetSitePageSourceRefusesBadPathsBeforeTheEnvironment(t *testing.T) {
	envs := pageSourceEnvs(nil)
	svc, _, site := contentReadySite(t, envs)

	for _, file := range []string{"", "../secret.astro", "src/pages/../../etc/passwd", "/etc/passwd", "src/pages/x.js", "src/content/pages/x.md", "notes.txt", "src/pages/a\\b.astro"} {
		if _, err := svc.GetSitePageSource(context.Background(), site.ProjectID, site.ID, file); !errors.Is(err, sitedom.ErrSitePageSourceInvalid) {
			t.Errorf("file %q: err = %v, want ErrSitePageSourceInvalid", file, err)
		}
	}
	if envs.execTotal() != 0 {
		t.Errorf("the refused paths reached the environment: %d execs", envs.execTotal())
	}
}

func TestGetSitePageSourceMapsTheScriptRefusals(t *testing.T) {
	cases := []struct {
		reason string
		want   error
	}{
		{"missing", sitedom.ErrSitePageSourceNotFound},
		{"kit", sitedom.ErrSitePageSourceKit},
		{"too-large", sitedom.ErrSitePageSourceTooLarge},
		{"bad-file", sitedom.ErrSitePageSourceInvalid},
	}
	for _, c := range cases {
		envs := pageSourceEnvs(func(string) (string, int, error) {
			return `{"ok":false,"reason":"` + c.reason + `"}`, 1, nil
		})
		svc, _, site := contentReadySite(t, envs)

		_, err := svc.GetSitePageSource(context.Background(), site.ProjectID, site.ID, "src/pages/old.astro")
		if !errors.Is(err, c.want) {
			t.Errorf("reason %q: err = %v, want %v", c.reason, err, c.want)
		}
	}
}

// Saving a page's source stages the new text, runs the write op, commits the
// workspace under a message naming the file and hands the saved source back.
func TestSaveSitePageSourceStagesAndCommits(t *testing.T) {
	var seen string
	envs := pageSourceEnvs(func(script string) (string, int, error) {
		seen = script
		return `{"ok":true,"op":"write","file":"src/content/pages/about.json","kind":"template","size":24,"updatedAt":"2026-01-03T00:00:00Z"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)

	content := "{\n  \"title\": \"About us\"\n}\n"
	src, err := svc.SaveSitePageSource(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageSourceInput{
		File: "src/content/pages/about.json", Content: content,
	})
	if err != nil {
		t.Fatalf("SaveSitePageSource: %v", err)
	}
	if src.File != "src/content/pages/about.json" || src.Content != content || src.Kind != sitedom.PageKindTemplate {
		t.Errorf("source = %+v, want the saved entry document back", src)
	}
	if src.Size != 24 || src.UpdatedAt != "2026-01-03T00:00:00Z" {
		t.Errorf("source = %+v, want the report's identity", src)
	}
	payload := pagesPayload(t, seen, "page-source.mjs")
	if payload["op"] != "write" || payload["file"] != "src/content/pages/about.json" {
		t.Errorf("payload = %v, want the write op at the entry path", payload)
	}
	copies := envs.copySnapshot()
	if len(copies) != 1 || copies[0].dest != envScratchDir {
		t.Fatalf("copies = %+v, want one staging upload into the scratch dir", copies)
	}
	if got := string(copies[0].files[pageSourceStagingName]); got != base64.StdEncoding.EncodeToString([]byte(content)) {
		t.Errorf("staged body = %q, want the base64 content", got)
	}
	committed := false
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "content: edit src/content/pages/about.json") {
			committed = true
		}
	}
	if !committed {
		t.Error("the source save was not committed")
	}
}

func TestSaveSitePageSourceRefusesBeforeTheEnvironment(t *testing.T) {
	envs := pageSourceEnvs(nil)
	svc, _, site := contentReadySite(t, envs)

	cases := []struct {
		file, content string
		want          error
	}{
		{"../secret.astro", "<h1>x</h1>", sitedom.ErrSitePageSourceInvalid},
		{"src/pages/x.js", "<h1>x</h1>", sitedom.ErrSitePageSourceInvalid},
		{"src/pages/old.astro", "   \n", sitedom.ErrSitePageSourceInvalid},
		{"src/pages/old.astro", strings.Repeat("a", sitedom.MaxSitePageSourceBytes+1), sitedom.ErrSitePageSourceTooLarge},
		{"src/content/pages/about.json", "{not json", sitedom.ErrSitePageSourceInvalid},
		{"src/content/pages/about.json", "[1,2]", sitedom.ErrSitePageSourceInvalid},
		{"src/content/pages/about.json", "null", sitedom.ErrSitePageSourceInvalid},
	}
	for _, c := range cases {
		if _, err := svc.SaveSitePageSource(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageSourceInput{
			File: c.file, Content: c.content,
		}); !errors.Is(err, c.want) {
			t.Errorf("file %q: err = %v, want %v", c.file, err, c.want)
		}
	}
	if envs.execTotal() != 0 || envs.copyTotal() != 0 {
		t.Errorf("the refused payloads reached the environment: %d execs, %d uploads", envs.execTotal(), envs.copyTotal())
	}
}

func TestSaveSitePageSourceMapsTheScriptRefusals(t *testing.T) {
	cases := []struct {
		reason string
		want   error
	}{
		{"missing", sitedom.ErrSitePageSourceNotFound},
		{"kit", sitedom.ErrSitePageSourceKit},
		{"too-large", sitedom.ErrSitePageSourceTooLarge},
		{"bad-json", sitedom.ErrSitePageSourceInvalid},
		{"bad-source", sitedom.ErrSitePageSourceInvalid},
		{"staging-missing", sitedom.ErrContentExecFailed},
	}
	for _, c := range cases {
		envs := pageSourceEnvs(func(string) (string, int, error) {
			return `{"ok":false,"reason":"` + c.reason + `"}`, 1, nil
		})
		svc, _, site := contentReadySite(t, envs)

		_, err := svc.SaveSitePageSource(context.Background(), site.ProjectID, site.ID, uuid.New(), sitedom.SitePageSourceInput{
			File: "src/pages/old.astro", Content: "<h1>x</h1>\n",
		})
		if !errors.Is(err, c.want) {
			t.Errorf("reason %q: err = %v, want %v", c.reason, err, c.want)
		}
	}
}
