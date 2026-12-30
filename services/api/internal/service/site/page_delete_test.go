package sitesvc

// The delete half of the pages feature. What these tests own is the wiring
// around pages-delete.mjs: the payload naming the file the inventory reported,
// the commit that follows a removal, the schemas refreshed only when the gone
// file was a collection entry, and the refusals the error surface knows — above
// all the home page, which the domain turns away before the environment is ever
// touched so a stale studio inventory cannot take a site's root offline. The
// script's own behaviour lives in pages_script_test.go.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// pageDeleteEnvs answers the delete script; answer is handed the whole command
// line, so the tests see the base64 payload the service carried.
func pageDeleteEnvs(answer func(script string) (string, int, error)) *fakeContentEnvs {
	return &fakeContentEnvs{
		env: runningEnv(),
		responses: map[string]func(script string) (string, int, error){
			"node " + contentScriptsDir + "/pages-delete.mjs": answer,
		},
	}
}

// Removing a page unlinks its file, commits the workspace under a message
// naming the route that stopped answering and hands back what the script saw.
func TestDeleteSitePageRunsTheScriptAndCommits(t *testing.T) {
	var seen string
	envs := pageDeleteEnvs(func(script string) (string, int, error) {
		seen = script
		return `{"ok":true,"file":"src/content/pages/about.json","kind":"template","route":"/about"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)

	gone, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
		sitedom.SitePageDeleteInput{File: " src/content/pages/about.json "})
	if err != nil {
		t.Fatalf("DeleteSitePage: %v", err)
	}
	if gone.File != "src/content/pages/about.json" || gone.Kind != sitedom.PageKindTemplate || gone.Route != "/about" {
		t.Errorf("deletion = %+v, want the script's answer", gone)
	}
	payload := pagesPayload(t, seen, "pages-delete.mjs")
	if payload["file"] != "src/content/pages/about.json" {
		t.Errorf("payload = %v, want the trimmed path", payload)
	}
	committed := false
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "content: delete page /about") {
			committed = true
		}
	}
	if !committed {
		t.Error("the removal was not committed")
	}
	// A collection entry changes what the content dump describes, so the cached
	// schemas are refreshed; a custom file is nobody's schema.
	dumped := false
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "node "+contentScriptsDir+"/dump.mjs") {
			dumped = true
		}
	}
	if !dumped {
		t.Error("an entry removal must refresh the content schemas")
	}
}

// A custom page is only a file: nothing to re-dump, and the delete still commits.
func TestDeleteSitePageLeavesCustomPagesAlone(t *testing.T) {
	envs := pageDeleteEnvs(func(string) (string, int, error) {
		return `{"ok":true,"file":"src/pages/old.astro","kind":"custom","route":"/old"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)

	gone, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
		sitedom.SitePageDeleteInput{File: "src/pages/old.astro"})
	if err != nil {
		t.Fatalf("DeleteSitePage: %v", err)
	}
	if gone.Kind != sitedom.PageKindCustom || gone.Route != "/old" {
		t.Errorf("deletion = %+v, want the custom page at /old", gone)
	}
	for _, script := range envs.snapshot() {
		if strings.Contains(script, "node "+contentScriptsDir+"/dump.mjs") {
			t.Fatal("a custom page is not a collection entry: nothing to re-dump")
		}
	}
}

// The script's own answer is the file identity the response carries; when it
// leaves the path out, the request's is honest enough to echo back.
func TestDeleteSitePageFillsTheFileTheScriptOmitted(t *testing.T) {
	envs := pageDeleteEnvs(func(string) (string, int, error) {
		return `{"ok":true,"kind":"custom","route":"/old"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)

	gone, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
		sitedom.SitePageDeleteInput{File: "src/pages/old.astro"})
	if err != nil {
		t.Fatalf("DeleteSitePage: %v", err)
	}
	if gone.File != "src/pages/old.astro" {
		t.Errorf("deletion = %+v, want the requested path echoed", gone)
	}
}

// The site's root page is refused by the domain, so the workspace is never
// asked — and neither is a path that is not a page file at all.
func TestDeleteSitePageRefusesBeforeTheEnvironment(t *testing.T) {
	envs := pageDeleteEnvs(nil)
	svc, _, site := contentReadySite(t, envs)

	home := []string{
		"src/content/pages/home.json",
		"src/content/pages/index.json",
		"src/pages/index.astro",
		"src/pages/Index.md",
		"  src/pages/index.html  ",
	}
	for _, file := range home {
		if _, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
			sitedom.SitePageDeleteInput{File: file}); !errors.Is(err, sitedom.ErrSitePageHomeProtected) {
			t.Errorf("home %q: err = %v, want ErrSitePageHomeProtected", file, err)
		}
	}
	bad := []string{"", "../secret.astro", "src/pages/../../etc/passwd", "/etc/passwd", "src/pages/x.js", "src/content/pages/x.md", "notes.txt", "src/pages/a\\b.astro"}
	for _, file := range bad {
		if _, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
			sitedom.SitePageDeleteInput{File: file}); !errors.Is(err, sitedom.ErrSitePageSourceInvalid) {
			t.Errorf("path %q: err = %v, want ErrSitePageSourceInvalid", file, err)
		}
	}
	if envs.execTotal() != 0 {
		t.Errorf("the refused payloads reached the environment: %d execs", envs.execTotal())
	}
}

// A nested index belongs to its own folder, so the protection cannot be used to
// strand a whole section of the site.
func TestDeleteSitePageAllowsNestedIndexes(t *testing.T) {
	envs := pageDeleteEnvs(func(string) (string, int, error) {
		return `{"ok":true,"file":"src/pages/blog/index.astro","kind":"custom","route":"/blog"}`, 0, nil
	})
	svc, _, site := contentReadySite(t, envs)

	if _, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
		sitedom.SitePageDeleteInput{File: "src/pages/blog/index.astro"}); err != nil {
		t.Fatalf("DeleteSitePage: %v", err)
	}
}

func TestDeleteSitePageMapsTheScriptRefusals(t *testing.T) {
	cases := []struct {
		reason string
		want   error
	}{
		{"home", sitedom.ErrSitePageHomeProtected},
		{"missing", sitedom.ErrSitePageMissing},
		{"kit", sitedom.ErrSitePageSourceKit},
		{"bad-file", sitedom.ErrSitePageSourceInvalid},
		{"bad-input", sitedom.ErrSitePageSourceInvalid},
	}
	for _, c := range cases {
		envs := pageDeleteEnvs(func(string) (string, int, error) {
			return `{"ok":false,"reason":"` + c.reason + `"}`, 1, nil
		})
		svc, _, site := contentReadySite(t, envs)

		_, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
			sitedom.SitePageDeleteInput{File: "src/pages/old.astro"})
		if !errors.Is(err, c.want) {
			t.Errorf("reason %q: err = %v, want %v", c.reason, err, c.want)
		}
	}
}

// A script that died without reporting is the environment's failure, and a
// refusal must never be followed by a commit — the workspace either lost the
// page or kept it, and the git history says which.
func TestDeleteSitePageSurvivesANonReportFailure(t *testing.T) {
	for _, out := range []string{"boom", `{"ok":true}`} {
		envs := pageDeleteEnvs(func(string) (string, int, error) { return out, 1, nil })
		svc, _, site := contentReadySite(t, envs)

		_, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
			sitedom.SitePageDeleteInput{File: "src/pages/old.astro"})
		if !errors.Is(err, sitedom.ErrContentExecFailed) {
			t.Errorf("output %q: err = %v, want ErrContentExecFailed", out, err)
		}
		for _, script := range envs.snapshot() {
			if strings.Contains(script, "content: delete page") {
				t.Errorf("output %q: a refused delete was committed", out)
			}
		}
	}
}

// Success that will not parse leaves the service unable to name the route, so it
// reports the environment rather than inventing one.
func TestDeleteSitePageReportsMalformedSuccess(t *testing.T) {
	envs := pageDeleteEnvs(func(string) (string, int, error) { return "not json", 0, nil })
	svc, _, site := contentReadySite(t, envs)

	_, err := svc.DeleteSitePage(context.Background(), site.ProjectID, site.ID, uuid.New(),
		sitedom.SitePageDeleteInput{File: "src/pages/old.astro"})
	if !errors.Is(err, sitedom.ErrContentExecFailed) {
		t.Fatalf("err = %v, want ErrContentExecFailed", err)
	}
}
