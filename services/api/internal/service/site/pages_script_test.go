package sitesvc

// The pages scripts run inside a site environment against an Astro tree
// nobody reviewed, so — like the kit script's tests — these execute the real
// embedded bytes with the real node and skip when node is absent. What they
// own: the route inventory's mapping (index collapses, [param] becomes
// :param, [...rest] becomes *), the kind classification, the title/description
// extraction and its data-title guard, the locale marking, and the write
// half's refusals — an existing file, a bad route, a missing menu — plus the
// templates' behaviour around the site's primary form.

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pagesPage is one inventoried route.
type pagesPage struct {
	Route       string `json:"route"`
	File        string `json:"file"`
	Kind        string `json:"kind"`
	Locale      string `json:"locale"`
	Title       string `json:"title"`
	Description string `json:"description"`
	UpdatedAt   string `json:"updatedAt"`
	Size        int64  `json:"size"`
}

// pagesReport is the shape both scripts print on their last stdout line.
type pagesReport struct {
	OK          bool        `json:"ok"`
	Reason      string      `json:"reason"`
	File        string      `json:"file"`
	Size        int64       `json:"size"`
	UpdatedAt   string      `json:"updatedAt"`
	Menu        string      `json:"menu"`
	Description string      `json:"description"`
	Pages       []pagesPage `json:"pages"`
}

// pagesScripts writes both embedded scripts into a temp dir and syntax-checks
// them, so every test below runs exactly the bytes the product ships.
func pagesScripts(t *testing.T) (node, listFile, writeFile string) {
	t.Helper()
	node = nodeBin(t)
	dir := t.TempDir()
	listFile = filepath.Join(dir, "pages.mjs")
	writeFile = filepath.Join(dir, "pages-write.mjs")
	for name, body := range map[string]string{listFile: pagesScript, writeFile: pagesWriteScript} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if out, err := exec.Command(node, "--check", name).CombinedOutput(); err != nil {
			t.Fatalf("%s does not parse: %v\n%s", filepath.Base(name), err, out)
		}
	}
	return node, listFile, writeFile
}

// execPages runs one script with a base64 JSON argv and decodes its report.
func execPages(t *testing.T, node, script, dir string, in any) pagesReport {
	t.Helper()
	payload, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	cmd := exec.Command(node, script, base64.StdEncoding.EncodeToString(payload))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var report pagesReport
	if err == nil {
		if uerr := json.Unmarshal([]byte(lines[len(lines)-1]), &report); uerr != nil {
			t.Fatalf("report %q: %v", out, uerr)
		}
		if !report.OK {
			t.Fatalf("pages script reported failure: %s", report.Reason)
		}
		return report
	}
	// A failed run still answers on stdout; the caller decides whether the
	// exit code was the refusal it expected.
	if uerr := json.Unmarshal([]byte(lines[len(lines)-1]), &report); uerr != nil {
		t.Fatalf("script failed with no report: %v\n%s", err, out)
	}
	return report
}

// pageByRoute finds one inventoried page.
func pageByRoute(report pagesReport, route string) pagesPage {
	for _, p := range report.Pages {
		if p.Route == route {
			return p
		}
	}
	return pagesPage{}
}

// -------------------------------------------------------------------------
// The inventory
// -------------------------------------------------------------------------

func TestPagesScriptInventoriesRoutes(t *testing.T) {
	node, listFile, _ := pagesScripts(t)
	dir := scaffoldKit(t) // package.json + src/pages/index.astro

	writeKitFile(t, dir, "src/pages/about/index.astro", `---
export const title = 'About';
export const description = 'Who we are';
---
<h1>About</h1>
`)
	writeKitFile(t, dir, "src/pages/blog/[slug].astro", `---
export function getStaticPaths() { return []; }
const { slug } = Astro.params;
---
<p>{slug}</p>
`)
	writeKitFile(t, dir, "src/pages/ru/contacts.astro", `<SiteLayout title="Контакты">
<h1>Контакты</h1>
</SiteLayout>
`)
	writeKitFile(t, dir, "src/pages/posts/index.md", `---
title: Posts
description: Everything we wrote
---
The feed.
`)
	writeKitFile(t, dir, "src/pages/news.astro", `---
import { getCollection } from 'astro:content';
const posts = await getCollection('posts');
---
<ul>{posts.map((p) => <li>{p.data.title}</li>)}</ul>
`)
	writeKitFile(t, dir, "src/pages/legacy.html", `<html><head><title>Legacy</title></head><body>Old</body></html>
`)
	// The data-title guard: an attribute that only looks like a title.
	writeKitFile(t, dir, "src/pages/guard.astro", `<div data-title="nope" class="card"></div>
`)

	report := execPages(t, node, listFile, dir, map[string]any{"locales": []string{"ru", "en"}})
	if !report.OK {
		t.Fatalf("not ok")
	}

	// The scaffold's index.astro collapses into '/'.
	if page := pageByRoute(report, "/"); page.Route != "/" {
		t.Errorf("the scaffold index is missing its root route: %+v", report.Pages)
	}
	if page := pageByRoute(report, "/about"); page.Title != "About" || page.Description != "Who we are" {
		t.Errorf("about = %+v, want the frontmatter's title and description", page)
	}
	if page := pageByRoute(report, "/blog/:slug"); page.Kind != "dynamic" {
		t.Errorf("blog/[slug] kind = %q, want dynamic", page.Kind)
	}
	if page := pageByRoute(report, "/ru/contacts"); page.Locale != "ru" || page.Title != "Контакты" {
		t.Errorf("ru/contacts = %+v, want the locale marked and the literal title read", page)
	}
	if page := pageByRoute(report, "/posts"); page.Title != "Posts" || page.Description != "Everything we wrote" {
		t.Errorf("posts = %+v, want the markdown frontmatter", page)
	}
	if page := pageByRoute(report, "/news"); page.Kind != "collection" {
		t.Errorf("news kind = %q, want collection", page.Kind)
	}
	if page := pageByRoute(report, "/legacy"); page.Title != "Legacy" {
		t.Errorf("legacy = %+v, want the literal <title>", page)
	}
	if page := pageByRoute(report, "/guard"); page.Title != "" {
		t.Errorf("guard title = %q, want empty — data-title must not read as a title", page.Title)
	}

	// Sorted by route, and every entry carries its file and a size.
	for i := 1; i < len(report.Pages); i++ {
		if report.Pages[i-1].Route > report.Pages[i].Route {
			t.Fatalf("pages not sorted: %q before %q", report.Pages[i-1].Route, report.Pages[i].Route)
		}
	}
	for _, p := range report.Pages {
		if !strings.HasPrefix(p.File, "src/pages/") || p.Size <= 0 || p.UpdatedAt == "" {
			t.Errorf("incomplete entry: %+v", p)
		}
	}
}

func TestPagesScriptAnswersEmptyWithoutPagesDir(t *testing.T) {
	node, listFile, _ := pagesScripts(t)
	dir := t.TempDir()
	writeKitFile(t, dir, "package.json", "{\n  \"name\": \"site\"\n}\n")
	report := execPages(t, node, listFile, dir, nil)
	if len(report.Pages) != 0 {
		t.Fatalf("pages = %+v, want an empty inventory", report.Pages)
	}
}

// -------------------------------------------------------------------------
// The write
// -------------------------------------------------------------------------

func TestPagesWriteCreatesPageWithoutSettings(t *testing.T) {
	node, _, writeFile := pagesScripts(t)
	dir := scaffoldKit(t)

	report := execPages(t, node, writeFile, dir, map[string]any{
		"route": "about", "title": "About", "description": "Who we are",
		"template": "page", "addToMenu": true,
	})
	if report.File != "src/pages/about.astro" || report.Size <= 0 || report.UpdatedAt == "" {
		t.Fatalf("report = %+v, want the written file", report)
	}
	if report.Menu != "skipped:no-settings" {
		t.Errorf("menu = %q, want skipped:no-settings — the scaffold has no site.json", report.Menu)
	}
	body := readFileString(t, dir, "src/pages/about.astro")
	for _, want := range []string{
		"import SiteLayout from '../paca-kit/SiteLayout.astro';",
		"import Button from '../paca-kit/Button.astro';",
		`const title = "About";`,
		`const description = "Who we are";`,
		"<h1>{title}</h1>",
		`<Button href="/">Home</Button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "LeadForm") {
		t.Errorf("page template must not pull the lead form:\n%s", body)
	}
}

func TestPagesWriteFollowsRouteNesting(t *testing.T) {
	node, _, writeFile := pagesScripts(t)
	dir := scaffoldKit(t)

	report := execPages(t, node, writeFile, dir, map[string]any{"route": "blog/post", "title": "Post"})
	if report.File != "src/pages/blog/post.astro" {
		t.Fatalf("file = %q, want the nested path", report.File)
	}
	body := readFileString(t, dir, "src/pages/blog/post.astro")
	if !strings.Contains(body, "import SiteLayout from '../../paca-kit/SiteLayout.astro';") {
		t.Errorf("nested import depth is wrong:\n%s", body)
	}
}

func TestPagesWriteRefusesExistingFile(t *testing.T) {
	node, _, writeFile := pagesScripts(t)
	dir := scaffoldKit(t)

	execPages(t, node, writeFile, dir, map[string]any{"route": "about", "title": "About"})
	report := execPages(t, node, writeFile, dir, map[string]any{"route": "about", "title": "Again"})
	if report.OK || report.Reason != "exists" {
		t.Fatalf("second write = %+v, want the exists refusal", report)
	}
}

func TestPagesWriteRejectsBadRoutes(t *testing.T) {
	node, _, writeFile := pagesScripts(t)
	dir := scaffoldKit(t)

	for _, route := range []string{"", "About", "a b", "../secret", "a//b"} {
		report := execPages(t, node, writeFile, dir, map[string]any{"route": route, "title": "X"})
		if report.OK || report.Reason != "bad-route" {
			t.Errorf("route %q = %+v, want the bad-route refusal", route, report)
		}
	}
	report := execPages(t, node, writeFile, dir, map[string]any{"route": "ok", "title": ""})
	if report.OK || report.Reason != "bad-title" {
		t.Errorf("empty title = %+v, want the bad-title refusal", report)
	}
}

func TestPagesWriteMenuDedupe(t *testing.T) {
	node, _, writeFile := pagesScripts(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content/site/site.json", `{
  "name": "Site",
  "menu": [
    {"label": "Home", "href": "/"},
    {"label": "About", "href": "/about"}
  ],
  "contacts": {},
  "socials": []
}
`)

	// The href is already in the menu: the write lands, the menu does not grow.
	report := execPages(t, node, writeFile, dir, map[string]any{"route": "about", "title": "About", "addToMenu": true})
	if report.Menu != "skipped:exists" {
		t.Errorf("menu = %q, want skipped:exists", report.Menu)
	}
	report = execPages(t, node, writeFile, dir, map[string]any{"route": "team", "title": "Team", "addToMenu": true})
	if report.Menu != "added" {
		t.Errorf("menu = %q, want added", report.Menu)
	}
	settings := readFileString(t, dir, "src/content/site/site.json")
	if strings.Count(settings, `"/team"`) != 1 || strings.Count(settings, `"/about"`) != 1 {
		t.Errorf("menu entries duplicated:\n%s", settings)
	}
}

func TestPagesWriteTemplatesFollowTheMainForm(t *testing.T) {
	node, _, writeFile := pagesScripts(t)

	// No forms yet: the landing's CTA is a plain link and the contacts page
	// carries no form.
	dir := scaffoldKit(t)
	execPages(t, node, writeFile, dir, map[string]any{"route": "start", "title": "Start", "template": "landing"})
	body := readFileString(t, dir, "src/pages/start.astro")
	if !strings.Contains(body, `<Button href="/">Get in touch</Button>`) {
		t.Errorf("landing without a form must fall back to a link:\n%s", body)
	}
	execPages(t, node, writeFile, dir, map[string]any{"route": "contact", "title": "Contact", "template": "contacts"})
	body = readFileString(t, dir, "src/pages/contact.astro")
	if strings.Contains(body, "LeadForm") {
		t.Errorf("contacts without a form must not import it:\n%s", body)
	}

	// The primary form exists: the landing's CTA jumps to it and the contacts
	// page carries it.
	dir = scaffoldKit(t)
	writeKitFile(t, dir, "src/paca-kit/forms.json", `{"forms":[{"slug":"main","name":"Main","webhook":"https://example.com/hook","fields":[{"key":"phone","label":"Phone","type":"tel","required":true}]}]}`)
	execPages(t, node, writeFile, dir, map[string]any{"route": "start", "title": "Start", "template": "landing"})
	body = readFileString(t, dir, "src/pages/start.astro")
	if !strings.Contains(body, `<Button form="main">Get in touch</Button>`) {
		t.Errorf("landing with the main form must jump to it:\n%s", body)
	}
	execPages(t, node, writeFile, dir, map[string]any{"route": "contact", "title": "Contact", "template": "contacts"})
	body = readFileString(t, dir, "src/pages/contact.astro")
	if !strings.Contains(body, "import LeadForm from '../paca-kit/LeadForm.astro';") || !strings.Contains(body, `<LeadForm form="main" />`) {
		t.Errorf("contacts with the main form must carry it:\n%s", body)
	}
}
