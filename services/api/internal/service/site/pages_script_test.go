package sitesvc

// The pages scripts run inside a site environment against an Astro tree
// nobody reviewed, so — like the kit script's tests — these execute the real
// embedded bytes with the real node and skip when node is absent. What they
// own: the inventory's two halves (a pages-collection entry is a template the
// studio edits inline, an owner's file under src/pages is a custom page it
// never touches), the route mapping (index collapses, [param] becomes :param,
// [...rest] becomes *), the menu marking, the title/description extraction and
// its data-title guard, the locale marking, and the write half's refusals — an
// existing entry, a route an owner already answers, a bad route — plus what the
// templates do about the site's primary form. The delete half owns the removal of
// one page's file: the root kept, the kit's markup kept, everything else gone with
// the route it stopped answering spelled the studio's way.

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pagesPage is one inventoried page, in either of its two kinds.
type pagesPage struct {
	Route       string `json:"route"`
	File        string `json:"file"`
	Kind        string `json:"kind"`
	Entry       string `json:"entry"`
	Editable    bool   `json:"editable"`
	InMenu      bool   `json:"inMenu"`
	Locale      string `json:"locale"`
	Title       string `json:"title"`
	Description string `json:"description"`
	UpdatedAt   string `json:"updatedAt"`
	Size        int64  `json:"size"`
	HideHeader  bool   `json:"hideHeader"`
	HideFooter  bool   `json:"hideFooter"`
	Toggleable  bool   `json:"toggleable"`
}

// pagesReport is the shape both scripts print on their last stdout line.
type pagesReport struct {
	OK        bool   `json:"ok"`
	Reason    string `json:"reason"`
	Kind      string `json:"kind"`
	File      string `json:"file"`
	Entry     string `json:"entry"`
	Route     string `json:"route"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updatedAt"`
	Menu      string `json:"menu"`
	// Content is page-source.mjs's read answer — the whole file text.
	Content string `json:"content"`
	// 'ok' when src/pages/[...route].astro is there to serve the new entry,
	// 'missing' when the kit never ran — a page nobody can reach is worth
	// reporting rather than hiding.
	RouteFile string      `json:"routeFile"`
	Pages     []pagesPage `json:"pages"`
	// The chrome report echoes the flags the entry now carries.
	HideHeader bool `json:"hideHeader"`
	HideFooter bool `json:"hideFooter"`
}

// pagesScripts writes the embedded page scripts into a temp dir and
// syntax-checks them, so every test below runs exactly the bytes the product
// ships (page-source.mjs is checked here too; pageSourceFile returns its path).
func pagesScripts(t *testing.T) (node, listFile, writeFile, chromeFile string) {
	t.Helper()
	node = nodeBin(t)
	dir := t.TempDir()
	listFile = filepath.Join(dir, "pages.mjs")
	writeFile = filepath.Join(dir, "pages-write.mjs")
	chromeFile = filepath.Join(dir, "pages-chrome.mjs")
	for name, body := range map[string]string{
		listFile:                              pagesScript,
		writeFile:                             pagesWriteScript,
		chromeFile:                            pagesChromeScript,
		filepath.Join(dir, "page-source.mjs"): pageSourceScript,
	} {
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if out, err := exec.Command(node, "--check", name).CombinedOutput(); err != nil {
			t.Fatalf("%s does not parse: %v\n%s", filepath.Base(name), err, out)
		}
	}
	return node, listFile, writeFile, chromeFile
}

// pageSourceFile writes page-source.mjs into a temp dir and syntax-checks it,
// returning the node binary and the script path.
func pageSourceFile(t *testing.T) (node, file string) {
	t.Helper()
	node = nodeBin(t)
	file = filepath.Join(t.TempDir(), "page-source.mjs")
	if err := os.WriteFile(file, []byte(pageSourceScript), 0o600); err != nil {
		t.Fatalf("write page-source.mjs: %v", err)
	}
	if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
		t.Fatalf("page-source.mjs does not parse: %v\n%s", err, out)
	}
	return node, file
}

// pageDeleteFile writes pages-delete.mjs into a temp dir and syntax-checks it,
// returning the node binary and the script path.
func pageDeleteFile(t *testing.T) (node, file string) {
	t.Helper()
	node = nodeBin(t)
	file = filepath.Join(t.TempDir(), "pages-delete.mjs")
	if err := os.WriteFile(file, []byte(pagesDeleteScript), 0o600); err != nil {
		t.Fatalf("write pages-delete.mjs: %v", err)
	}
	if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
		t.Fatalf("pages-delete.mjs does not parse: %v\n%s", err, out)
	}
	return node, file
}

// stagePageSource writes the page source's staging file the way the service's
// tar upload does. The scripts read a fixed /tmp path, so a host without a
// writable /tmp skips rather than fails.
func stagePageSource(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile("/tmp/paca-page-source.b64", []byte(base64.StdEncoding.EncodeToString([]byte(content))), 0o600); err != nil {
		t.Skipf("the page scripts stage through /tmp: %v", err)
	}
}

// clearPageSourceStaging removes any staging file a refused call left behind,
// so a "no staging" case starts from a clean /tmp.
func clearPageSourceStaging(t *testing.T) {
	t.Helper()
	if err := os.Remove("/tmp/paca-page-source.b64"); err != nil && !os.IsNotExist(err) {
		t.Skipf("the page scripts stage through /tmp: %v", err)
	}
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
	node, listFile, _, _ := pagesScripts(t)
	dir := scaffoldKit(t) // package.json + src/pages/index.astro

	// The collection half: a page is data, so its title and description come out
	// of the entry (seo wins, because that is what the page actually renders).
	writeKitFile(t, dir, "src/content/pages/about.json", `{
  "title": "About", "description": "Who we are",
  "sections": [{"type": "text", "heading": "Hi"}]
}
`)
	writeKitFile(t, dir, "src/content/pages/ru/team.json", `{
  "title": "Команда", "seo": {"title": "Наша команда", "description": "Кто мы"}
}
`)
	// Hidden behind the scaffold's index.astro, which answers '/' as an owner's
	// file: listing the entry would promise an edit that changes nothing.
	writeKitFile(t, dir, "src/content/pages/home.json", "{\n  \"title\": \"Home\"\n}\n")
	writeKitFile(t, dir, "src/content/site/site.json", `{
  "name": "Site",
  "menu": [{"label": "About", "href": "/about"}],
  "contacts": {}, "socials": []
}
`)

	// The owner's half: hand-written files, listed so the studio can show them and
	// refuse to edit them inline.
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
	// The kit's own route file answers every route and carries the ownership
	// marker, so it is chrome rather than a page of its own.
	writeKitFile(t, dir, "src/pages/[...route].astro", "---\n// paca:site-kit\n---\n<SitePage entry={entry} />\n")

	report := execPages(t, node, listFile, dir, map[string]any{"locales": []string{"ru", "en"}})
	if !report.OK {
		t.Fatalf("not ok")
	}

	about := pageByRoute(report, "/about")
	if about.Kind != "template" || !about.Editable || about.Entry != "about" {
		t.Errorf("about = %+v, want an editable template entry named about", about)
	}
	if about.Title != "About" || about.Description != "Who we are" {
		t.Errorf("about = %+v, want the entry's title and description", about)
	}
	if !about.InMenu {
		t.Errorf("about = %+v, want inMenu — the site menu links /about", about)
	}
	if !strings.HasPrefix(about.File, "src/content/pages/") || about.Size <= 0 {
		t.Errorf("about = %+v, want the entry file and its size", about)
	}
	// A template page is the one kind whose chrome flags can be toggled, and an
	// entry that never set them shows the chrome.
	if !about.Toggleable || about.HideHeader || about.HideFooter {
		t.Errorf("about = %+v, want a toggleable page with the chrome on", about)
	}
	// seo overrides the plain fields, and a nested entry keeps its folder as the
	// locale segment.
	team := pageByRoute(report, "/ru/team")
	if team.Kind != "template" || team.Title != "Наша команда" || team.Description != "Кто мы" {
		t.Errorf("ru/team = %+v, want the seo title and description", team)
	}
	if team.Locale != "ru" || team.Entry != "ru/team" {
		t.Errorf("ru/team = %+v, want the locale marked and the nested entry id", team)
	}
	if pageByRoute(report, "/").Entry == "home" {
		t.Error("home.json must not be listed behind an owner's index.astro")
	}
	// The root route is still there, as the owner's own page.
	root := pageByRoute(report, "/")
	if root.Kind != "custom" || root.Editable || root.Toggleable {
		t.Errorf("root = %+v, want a custom page the studio leaves alone", root)
	}
	if page := pageByRoute(report, "/blog/:slug"); page.Kind != "custom" || page.Editable {
		t.Errorf("blog/[slug] = %+v, want a custom dynamic route", page)
	}
	if page := pageByRoute(report, "/ru/contacts"); page.Locale != "ru" || page.Title != "Контакты" {
		t.Errorf("ru/contacts = %+v, want the locale marked and the literal title read", page)
	}
	if page := pageByRoute(report, "/posts"); page.Title != "Posts" || page.Description != "Everything we wrote" {
		t.Errorf("posts = %+v, want the markdown frontmatter", page)
	}
	// A page that reads a collection is still an owner's file: what decides the
	// kind is whether the studio has markers to click, not where the data comes from.
	if page := pageByRoute(report, "/news"); page.Kind != "custom" || page.Editable {
		t.Errorf("news = %+v, want custom and not inline-editable", page)
	}
	if page := pageByRoute(report, "/legacy"); page.Title != "Legacy" {
		t.Errorf("legacy = %+v, want the literal <title>", page)
	}
	if page := pageByRoute(report, "/guard"); page.Title != "" {
		t.Errorf("guard title = %q, want empty — data-title must not read as a title", page.Title)
	}
	// The kit's route file answers every route, so it must not appear as one.
	for _, p := range report.Pages {
		if p.Route == "/*" || strings.Contains(p.File, "[...route]") {
			t.Errorf("the kit's route file was listed as a page: %+v", p)
		}
	}

	// Sorted by route, and every entry carries a file of its own kind.
	for i := 1; i < len(report.Pages); i++ {
		if report.Pages[i-1].Route > report.Pages[i].Route {
			t.Fatalf("pages not sorted: %q before %q", report.Pages[i-1].Route, report.Pages[i].Route)
		}
	}
	for _, p := range report.Pages {
		wantPrefix := "src/pages/"
		if p.Kind == "template" {
			wantPrefix = "src/content/pages/"
		}
		if !strings.HasPrefix(p.File, wantPrefix) || p.Size <= 0 || p.UpdatedAt == "" {
			t.Errorf("incomplete entry: %+v", p)
		}
	}
}

func TestPagesScriptAnswersEmptyWithoutPagesDir(t *testing.T) {
	node, listFile, _, _ := pagesScripts(t)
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

// An entry a page renders is not markup: it is the JSON the studio writes back
// to, so the created file has to be readable as data, carry the title the owner
// typed, and report honestly when the kit's route file is missing.
func TestPagesWriteCreatesPageWithoutSettings(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)
	dir := scaffoldKit(t)

	report := execPages(t, node, writeFile, dir, map[string]any{
		"route": "about", "title": "About", "description": "Who we are",
		"template": "page", "addToMenu": true,
	})
	if report.File != "src/content/pages/about.json" || report.Size <= 0 || report.UpdatedAt == "" {
		t.Fatalf("report = %+v, want the written entry", report)
	}
	if report.Entry != "about" || report.Route != "/about" {
		t.Errorf("report = %+v, want the entry id and the route it answers", report)
	}
	// The scaffold has no site.json, so the menu cannot grow — said out loud
	// rather than lost.
	if report.Menu != "skipped:no-settings" {
		t.Errorf("menu = %q, want skipped:no-settings", report.Menu)
	}
	// Nothing wrote src/pages/[...route].astro, so the entry has no route yet.
	if report.RouteFile != "missing" {
		t.Errorf("routeFile = %q, want missing", report.RouteFile)
	}

	var doc struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Sections    []struct {
			Type    string `json:"type"`
			Heading string `json:"heading"`
			Body    string `json:"body"`
		} `json:"sections"`
	}
	if err := json.Unmarshal([]byte(readFileString(t, dir, "src/content/pages/about.json")), &doc); err != nil {
		t.Fatalf("the entry is not valid JSON: %v", err)
	}
	if doc.Title != "About" || doc.Description != "Who we are" {
		t.Errorf("entry = %+v, want the title and description back", doc)
	}
	if len(doc.Sections) == 0 || doc.Sections[0].Type != "text" {
		t.Errorf("entry sections = %+v, want a starting text block", doc.Sections)
	}
	// A plain page never pulls the lead form in — it has no form to place.
	for _, section := range doc.Sections {
		if section.Type == "form" {
			t.Errorf("page template produced a form block: %+v", doc.Sections)
		}
	}
}

// The route nests the way a folder does, and the entry lands at the same depth so
// its route is derivable from the file name alone.
func TestPagesWriteFollowsRouteNesting(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)
	dir := scaffoldKit(t)

	report := execPages(t, node, writeFile, dir, map[string]any{"route": "blog/post", "title": "Post"})
	if report.File != "src/content/pages/blog/post.json" {
		t.Fatalf("file = %q, want the nested entry", report.File)
	}
	if report.Route != "/blog/post" {
		t.Errorf("route = %q, want /blog/post", report.Route)
	}
	body := readFileString(t, dir, "src/content/pages/blog/post.json")
	if !strings.Contains(body, `"title": "Post"`) {
		t.Errorf("nested entry body:\n%s", body)
	}
}

// A route an owner's file already answers is refused: the entry would be real
// content behind a URL that shows something else, which reads as a broken editor.
func TestPagesWriteRefusesAHiddenRoute(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/pages/pricing.astro", "---\n<title>Pricing</title>\n---\n<h1>Pricing</h1>\n")

	report := execPages(t, node, writeFile, dir, map[string]any{"route": "pricing", "title": "Prices"})
	if report.OK || report.Reason != "hidden" {
		t.Fatalf("write = %+v, want the hidden refusal", report)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "content", "pages", "pricing.json")); err == nil {
		t.Error("a hidden route must not leave an entry behind")
	}

	// The kit's own files do not hide a route: they render the entries.
	dir = scaffoldKit(t)
	writeKitFile(t, dir, "src/pages/[...route].astro", "---\n// paca:site-kit\n---\n<SitePage entry={entry} />\n")
	if report := execPages(t, node, writeFile, dir, map[string]any{"route": "terms", "title": "Terms"}); !report.OK {
		t.Fatalf("write = %+v, want the entry written next to the kit's route file", report)
	}
}

func TestPagesWriteRefusesExistingFile(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)
	dir := scaffoldKit(t)

	execPages(t, node, writeFile, dir, map[string]any{"route": "about", "title": "About"})
	report := execPages(t, node, writeFile, dir, map[string]any{"route": "about", "title": "Again"})
	if report.OK || report.Reason != "exists" {
		t.Fatalf("second write = %+v, want the exists refusal", report)
	}
}

func TestPagesWriteRejectsBadRoutes(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)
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
	node, _, writeFile, _ := pagesScripts(t)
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

// The templates are starting points, not layouts: a landing's call to action and a
// contacts page's block follow the site's primary form, because a form that does
// not exist cannot be pointed at.
func TestPagesWriteTemplatesFollowTheMainForm(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)

	// A page-shaped entry reads its sections out of the JSON, so the test decodes
	// the same file the studio will open.
	type entry struct {
		Hero struct {
			Title string `json:"title"`
			Cta   *struct {
				Label string `json:"label"`
				Href  string `json:"href"`
				Form  string `json:"form"`
			} `json:"cta"`
		} `json:"hero"`
		Sections []struct {
			Type    string `json:"type"`
			Heading string `json:"heading"`
			Label   string `json:"label"`
			Href    string `json:"href"`
			Form    string `json:"form"`
		} `json:"sections"`
	}
	readEntry := func(t *testing.T, dir, rel string) entry {
		t.Helper()
		var out entry
		if err := json.Unmarshal([]byte(readFileString(t, dir, rel)), &out); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		return out
	}
	hasFormBlock := func(doc entry) bool {
		for _, section := range doc.Sections {
			if section.Type == "form" {
				return true
			}
		}
		return false
	}

	// No forms yet: the landing's CTA is a plain link, the contacts page carries no
	// form block, and a call to action stands in for one.
	dir := scaffoldKit(t)
	execPages(t, node, writeFile, dir, map[string]any{"route": "start", "title": "Start", "template": "landing"})
	doc := readEntry(t, dir, "src/content/pages/start.json")
	if doc.Hero.Cta == nil || doc.Hero.Cta.Form != "" || doc.Hero.Cta.Href != "/" {
		t.Errorf("landing without a form = %+v, want the hero cta to link", doc.Hero.Cta)
	}
	if hasFormBlock(doc) {
		t.Errorf("landing without a form must not place a form block: %+v", doc.Sections)
	}
	cta := false
	for _, section := range doc.Sections {
		if section.Type == "cta" {
			cta = true
		}
	}
	if !cta {
		t.Errorf("landing without a form = %+v, want a cta block", doc.Sections)
	}

	execPages(t, node, writeFile, dir, map[string]any{"route": "contact", "title": "Contact", "template": "contacts"})
	doc = readEntry(t, dir, "src/content/pages/contact.json")
	if hasFormBlock(doc) {
		t.Errorf("contacts without a form must not carry one: %+v", doc.Sections)
	}

	// The primary form exists: the landing's CTA opens it and the contacts page
	// places it as a block.
	dir = scaffoldKit(t)
	writeKitFile(t, dir, "src/paca-kit/forms.json", `{"forms":[{"slug":"main","name":"Main","webhook":"https://example.com/hook","fields":[{"key":"phone","label":"Phone","type":"tel","required":true}]}]}`)
	execPages(t, node, writeFile, dir, map[string]any{"route": "start", "title": "Start", "template": "landing"})
	doc = readEntry(t, dir, "src/content/pages/start.json")
	if doc.Hero.Cta == nil || doc.Hero.Cta.Form != "main" {
		t.Errorf("landing with the main form = %+v, want the hero cta to open it", doc.Hero.Cta)
	}
	if !hasFormBlock(doc) {
		t.Errorf("landing with the main form = %+v, want a form block", doc.Sections)
	}

	execPages(t, node, writeFile, dir, map[string]any{"route": "contact", "title": "Contact", "template": "contacts"})
	doc = readEntry(t, dir, "src/content/pages/contact.json")
	if !hasFormBlock(doc) {
		t.Errorf("contacts with the main form must carry it: %+v", doc.Sections)
	}
	for _, section := range doc.Sections {
		if section.Type == "form" && section.Form != "main" {
			t.Errorf("form block points at %q, want the primary form", section.Form)
		}
	}
}

// The words a new page starts with belong to the language it is created in — the
// owner is the one who reads them first.
func TestPagesWriteTemplatesFollowTheLocale(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)
	dir := scaffoldKit(t)

	execPages(t, node, writeFile, dir, map[string]any{"route": "uslugi", "title": "Услуги", "locale": "ru"})
	body := readFileString(t, dir, "src/content/pages/uslugi.json")
	if !strings.Contains(body, "Услуги") || strings.Contains(body, "Click any text on the preview") {
		t.Errorf("a russian page started in english:\n%s", body)
	}

	dir = scaffoldKit(t)
	execPages(t, node, writeFile, dir, map[string]any{"route": "services", "title": "Services"})
	body = readFileString(t, dir, "src/content/pages/services.json")
	if !strings.Contains(body, "Services") {
		t.Errorf("an english page lost its title:\n%s", body)
	}
}

// -------------------------------------------------------------------------
// The chrome toggles
// -------------------------------------------------------------------------

// An entry that already carries the flags is inventoried with them, so the
// studio's page list shows a page that hides the chrome as hidden.
func TestPagesScriptReportsChromeFlags(t *testing.T) {
	node, listFile, _, _ := pagesScripts(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content/pages/home.json", `{"title":"Home"}`)
	writeKitFile(t, dir, "src/content/pages/about.json", `{"title":"About","hideHeader":true}`)
	writeKitFile(t, dir, "src/content/pages/press.json", `{"title":"Press","hideHeader":true,"hideFooter":true}`)
	writeKitFile(t, dir, "src/pages/index.astro", "---\n// paca:site-kit\n---\n<SitePage />\n")

	report := execPages(t, node, listFile, dir, nil)
	home := pageByRoute(report, "/")
	if !home.Toggleable || home.HideHeader || home.HideFooter {
		t.Errorf("home = %+v, want the chrome on", home)
	}
	about := pageByRoute(report, "/about")
	if !about.Toggleable || !about.HideHeader || about.HideFooter {
		t.Errorf("about = %+v, want hideHeader only", about)
	}
	press := pageByRoute(report, "/press")
	if !press.HideHeader || !press.HideFooter {
		t.Errorf("press = %+v, want both flags", press)
	}
}

// The chrome write sets the two flags on an entry and removes them when turned
// back off, leaving every other key of the JSON untouched — the page's texts
// are not this write's to lose.
func TestPagesChromeSetsAndClearsFlags(t *testing.T) {
	node, _, _, chromeFile := pagesScripts(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content/pages/about.json", `{
  "title": "About",
  "description": "Who we are",
  "sections": [{"type": "text", "heading": "Hi"}]
}
`)

	report := execPages(t, node, chromeFile, dir, map[string]any{
		"entry": "about", "hideHeader": true, "hideFooter": false,
	})
	if report.File != "src/content/pages/about.json" || report.Route != "/about" || !report.HideHeader || report.HideFooter {
		t.Fatalf("report = %+v, want the written entry with hideHeader on", report)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(readFileString(t, dir, "src/content/pages/about.json")), &doc); err != nil {
		t.Fatalf("the entry is not valid JSON: %v", err)
	}
	if doc["hideHeader"] != true {
		t.Errorf("entry = %v, want hideHeader true", doc)
	}
	if _, ok := doc["hideFooter"]; ok {
		t.Errorf("entry = %v, a false flag must be absent rather than stored", doc)
	}
	if doc["title"] != "About" || doc["description"] != "Who we are" {
		t.Errorf("entry lost its texts: %v", doc)
	}
	if _, ok := doc["sections"]; !ok {
		t.Errorf("entry lost its sections: %v", doc)
	}

	// Both on: a home entry answers the root route.
	writeKitFile(t, dir, "src/content/pages/home.json", `{"title": "Home"}`)
	report = execPages(t, node, chromeFile, dir, map[string]any{
		"entry": "home", "hideHeader": true, "hideFooter": true,
	})
	if report.Route != "/" || !report.HideHeader || !report.HideFooter {
		t.Fatalf("home report = %+v, want both flags on the root route", report)
	}

	// Both off: the keys are gone again and the entry reads as it started.
	report = execPages(t, node, chromeFile, dir, map[string]any{
		"entry": "home", "hideHeader": false, "hideFooter": false,
	})
	if report.HideHeader || report.HideFooter {
		t.Errorf("report = %+v, want the flags cleared", report)
	}
	if body := readFileString(t, dir, "src/content/pages/home.json"); strings.Contains(body, "hide") {
		t.Errorf("cleared entry still carries a flag:\n%s", body)
	}
}

func TestPagesChromeRefusesMissingAndBadEntries(t *testing.T) {
	node, _, _, chromeFile := pagesScripts(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content/pages/broken.json", "{not json")
	writeKitFile(t, dir, "src/content/pages/list.json", "[1,2]")

	report := execPages(t, node, chromeFile, dir, map[string]any{"entry": "ghost", "hideHeader": true})
	if report.OK || report.Reason != "missing" {
		t.Errorf("missing entry = %+v, want the missing refusal", report)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "content", "pages", "ghost.json")); err == nil {
		t.Error("a missing entry must not be created")
	}
	for _, entry := range []string{"", "About", "a b", "../secret", "a//b"} {
		report := execPages(t, node, chromeFile, dir, map[string]any{"entry": entry, "hideHeader": true})
		if report.OK || report.Reason != "bad-route" {
			t.Errorf("entry %q = %+v, want the bad-route refusal", entry, report)
		}
	}
	for _, entry := range []string{"broken", "list"} {
		report := execPages(t, node, chromeFile, dir, map[string]any{"entry": entry, "hideHeader": true})
		if report.OK || report.Reason != "bad-entry" {
			t.Errorf("entry %q = %+v, want the bad-entry refusal", entry, report)
		}
	}
}

// -------------------------------------------------------------------------
// Pages from an existing source file
// -------------------------------------------------------------------------

// A page born from a staged source file is written verbatim under src/pages —
// a custom page the inventory lists and the code view edits, never a collection
// entry — and its menu href travels the same way a template page's does.
func TestPagesWriteCustomSourceLandsMarkup(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content/site/site.json", `{
  "name": "Site",
  "menu": [],
  "contacts": {},
  "socials": []
}
`)
	source := "---\nconst title = 'Promo';\n---\n<h1>{title}</h1>\n"
	stagePageSource(t, source)

	report := execPages(t, node, writeFile, dir, map[string]any{
		"route": "promo", "title": "Promo", "sourceStaged": true, "sourceExt": "astro", "addToMenu": true,
	})
	if report.Kind != "custom" || report.File != "src/pages/promo.astro" || report.Entry != "" || report.Route != "/promo" {
		t.Fatalf("report = %+v, want a custom page file at /promo", report)
	}
	if report.Menu != "added" || report.Size <= 0 || report.UpdatedAt == "" {
		t.Errorf("report = %+v, want the menu entry and the file's identity", report)
	}
	if got := readFileString(t, dir, "src/pages/promo.astro"); got != source {
		t.Errorf("written page:\n%s\nwant:\n%s", got, source)
	}
	if _, err := os.Stat(filepath.Join(dir, "src", "content", "pages", "promo.json")); err == nil {
		t.Error("a custom page must not write a pages collection entry")
	}
	if body := readFileString(t, dir, "src/content/site/site.json"); !strings.Contains(body, `"/promo"`) {
		t.Errorf("menu did not grow:\n%s", body)
	}
}

func TestPagesWriteCustomSourceRefusals(t *testing.T) {
	node, _, writeFile, _ := pagesScripts(t)

	// An owner's file already answers the route: the write is refused like an
	// existing entry and the file is left alone.
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/pages/promo.astro", "<h1>Old</h1>\n")
	stagePageSource(t, "<h1>New</h1>\n")
	report := execPages(t, node, writeFile, dir, map[string]any{
		"route": "promo", "title": "Promo", "sourceStaged": true, "sourceExt": "astro",
	})
	if report.OK || report.Reason != "exists" {
		t.Fatalf("existing file = %+v, want the exists refusal", report)
	}
	if got := readFileString(t, dir, "src/pages/promo.astro"); got != "<h1>Old</h1>\n" {
		t.Errorf("existing file overwritten:\n%s", got)
	}

	// A collection entry already answers the route: a custom file would shadow
	// it, so the route is refused the way an owner's file hides a new entry.
	dir = scaffoldKit(t)
	writeKitFile(t, dir, "src/content/pages/promo.json", `{"title":"Promo"}`)
	stagePageSource(t, "<h1>New</h1>\n")
	report = execPages(t, node, writeFile, dir, map[string]any{
		"route": "promo", "title": "Promo", "sourceStaged": true, "sourceExt": "astro",
	})
	if report.OK || report.Reason != "hidden" {
		t.Fatalf("shadowed entry = %+v, want the hidden refusal", report)
	}

	// Markup claiming to be kit output would vanish from the inventory: refused.
	dir = scaffoldKit(t)
	stagePageSource(t, "---\n// paca:site-kit\n---\n<SitePage />\n")
	report = execPages(t, node, writeFile, dir, map[string]any{
		"route": "promo", "title": "Promo", "sourceStaged": true, "sourceExt": "astro",
	})
	if report.OK || report.Reason != "kit" {
		t.Fatalf("kit-marked body = %+v, want the kit refusal", report)
	}

	// An unsupported extension never reaches the file system.
	dir = scaffoldKit(t)
	stagePageSource(t, "<h1>x</h1>\n")
	report = execPages(t, node, writeFile, dir, map[string]any{
		"route": "promo", "title": "Promo", "sourceStaged": true, "sourceExt": "jsx",
	})
	if report.OK || report.Reason != "bad-source" {
		t.Fatalf("unknown ext = %+v, want the bad-source refusal", report)
	}

	// Without a staging upload the write refuses rather than landing an empty file.
	dir = scaffoldKit(t)
	clearPageSourceStaging(t)
	report = execPages(t, node, writeFile, dir, map[string]any{
		"route": "promo", "title": "Promo", "sourceStaged": true, "sourceExt": "astro",
	})
	if report.OK || report.Reason != "staging-missing" {
		t.Fatalf("no staging = %+v, want the staging-missing refusal", report)
	}

	// The root route lands index.<ext>, never a file literally named home.
	dir = t.TempDir()
	writeKitFile(t, dir, "package.json", "{\n  \"name\": \"site\"\n}\n")
	stagePageSource(t, "<h1>Home</h1>\n")
	report = execPages(t, node, writeFile, dir, map[string]any{
		"route": "home", "title": "Home", "sourceStaged": true, "sourceExt": "html",
	})
	if !report.OK || report.File != "src/pages/index.html" || report.Route != "/" {
		t.Fatalf("home = %+v, want src/pages/index.html at /", report)
	}
}

// -------------------------------------------------------------------------
// Reading and saving one page's file text
// -------------------------------------------------------------------------

func TestPageSourceScriptReadsAndWrites(t *testing.T) {
	node, file := pageSourceFile(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content/pages/about.json", "{\n  \"title\": \"About\"\n}\n")
	writeKitFile(t, dir, "src/pages/old.astro", "---\nconst x = 1;\n---\n<p>{x}</p>\n")

	// A template page's source is its collection entry document.
	report := execPages(t, node, file, dir, map[string]any{"op": "read", "file": "src/content/pages/about.json"})
	if report.Kind != "template" || !strings.Contains(report.Content, `"title": "About"`) || report.Size <= 0 || report.UpdatedAt == "" {
		t.Fatalf("template read = %+v, want the entry document back", report)
	}
	// A custom page's source is its markup.
	report = execPages(t, node, file, dir, map[string]any{"op": "read", "file": "src/pages/old.astro"})
	if report.Kind != "custom" || !strings.Contains(report.Content, "const x = 1;") {
		t.Fatalf("custom read = %+v, want the markup back", report)
	}

	// Saving a custom page replaces its text verbatim.
	custom := "---\nconst y = 2;\n---\n<p>{y}</p>\n"
	stagePageSource(t, custom)
	report = execPages(t, node, file, dir, map[string]any{"op": "write", "file": "src/pages/old.astro"})
	if report.Kind != "custom" || report.Size <= 0 || report.UpdatedAt == "" {
		t.Fatalf("custom write = %+v, want the fresh file identity", report)
	}
	if got := readFileString(t, dir, "src/pages/old.astro"); got != custom {
		t.Errorf("written markup:\n%s\nwant:\n%s", got, custom)
	}

	// Saving a template page stores the new entry document.
	entry := "{\n  \"title\": \"About us\",\n  \"sections\": []\n}\n"
	stagePageSource(t, entry)
	report = execPages(t, node, file, dir, map[string]any{"op": "write", "file": "src/content/pages/about.json"})
	if report.Kind != "template" || report.Size <= 0 {
		t.Fatalf("template write = %+v, want the fresh file identity", report)
	}
	if got := readFileString(t, dir, "src/content/pages/about.json"); got != entry {
		t.Errorf("written entry:\n%s\nwant:\n%s", got, entry)
	}
}

func TestPageSourceScriptRefusals(t *testing.T) {
	node, file := pageSourceFile(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/pages/[...route].astro", "---\n// paca:site-kit\n---\n<SitePage />\n")
	writeKitFile(t, dir, "src/content/pages/broken.json", "{not json")

	for _, f := range []string{
		"", "../secret.astro", "src/pages/../../etc/passwd", "/etc/passwd",
		"src/pages/a\\b.astro", "src/pages/.hidden.astro", "src/pages/x.js",
		"src/content/pages/x.txt", "src/content/pages/x.md", "notes.txt",
	} {
		report := execPages(t, node, file, dir, map[string]any{"op": "read", "file": f})
		if report.OK || report.Reason != "bad-file" {
			t.Errorf("path %q = %+v, want the bad-file refusal", f, report)
		}
	}

	report := execPages(t, node, file, dir, map[string]any{"op": "read", "file": "src/pages/ghost.astro"})
	if report.OK || report.Reason != "missing" {
		t.Errorf("missing file = %+v, want the missing refusal", report)
	}
	// The kit's own generated markup is never handed out for editing.
	report = execPages(t, node, file, dir, map[string]any{"op": "read", "file": "src/pages/[...route].astro"})
	if report.OK || report.Reason != "kit" {
		t.Errorf("kit file = %+v, want the kit refusal", report)
	}

	// Writes refuse a missing file, kit-marked markup and a broken entry
	// document — each without touching the workspace.
	stagePageSource(t, "<h1>x</h1>\n")
	report = execPages(t, node, file, dir, map[string]any{"op": "write", "file": "src/pages/ghost.astro"})
	if report.OK || report.Reason != "missing" {
		t.Errorf("write missing = %+v, want the missing refusal", report)
	}
	stagePageSource(t, "{not json")
	report = execPages(t, node, file, dir, map[string]any{"op": "write", "file": "src/content/pages/broken.json"})
	if report.OK || report.Reason != "bad-json" {
		t.Errorf("broken entry = %+v, want the bad-json refusal", report)
	}
	if got := readFileString(t, dir, "src/content/pages/broken.json"); got != "{not json" {
		t.Errorf("a refused entry write changed the file:\n%s", got)
	}
	stagePageSource(t, "[1,2]\n")
	report = execPages(t, node, file, dir, map[string]any{"op": "write", "file": "src/content/pages/broken.json"})
	if report.OK || report.Reason != "bad-json" {
		t.Errorf("array entry = %+v, want the bad-json refusal", report)
	}
	stagePageSource(t, "---\n// paca:site-kit\n---\n<SitePage />\n")
	writeKitFile(t, dir, "src/pages/fresh.astro", "<h1>Fresh</h1>\n")
	report = execPages(t, node, file, dir, map[string]any{"op": "write", "file": "src/pages/fresh.astro"})
	if report.OK || report.Reason != "kit" {
		t.Errorf("kit-marked write = %+v, want the kit refusal", report)
	}
	if got := readFileString(t, dir, "src/pages/fresh.astro"); got != "<h1>Fresh</h1>\n" {
		t.Errorf("a refused write changed the file:\n%s", got)
	}
	// Without a staging upload the write refuses rather than emptying the file.
	clearPageSourceStaging(t)
	report = execPages(t, node, file, dir, map[string]any{"op": "write", "file": "src/content/pages/broken.json"})
	if report.OK || report.Reason != "staging-missing" {
		t.Errorf("no staging = %+v, want the staging-missing refusal", report)
	}
}

// -------------------------------------------------------------------------
// Deleting one page
// -------------------------------------------------------------------------

// stillThere reports whether a workspace file survived a call. Every refusal
// below is worth two assertions: the reason the script answered and the fact
// that a refused page is still on disk.
func stillThere(t *testing.T, dir, rel string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

// A page is its own file, so deleting one is unlinking exactly the path the
// inventory reported — the collection entry of a template page, the markup of a
// custom one. Nothing else is touched: the header menu and the page's picture
// folder outlive the file, and the owner is told about them rather than having
// their settings edited behind the delete.
func TestPagesDeleteRemovesTheFileAndReportsTheRoute(t *testing.T) {
	node, file := pageDeleteFile(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content/pages/about.json", "{\n  \"title\": \"About\"\n}\n")
	writeKitFile(t, dir, "src/pages/old.astro", "<h1>Old</h1>\n")
	writeKitFile(t, dir, "src/content/site/site.json", `{
  "name": "Site",
  "menu": [{"label": "About", "href": "/about"}],
  "contacts": {}, "socials": []
}
`)
	writeKitFile(t, dir, "public/images/pages/about/hero.svg", "<svg></svg>\n")

	report := execPages(t, node, file, dir, map[string]any{"file": "src/content/pages/about.json"})
	if report.Kind != "template" || report.Route != "/about" || report.File != "src/content/pages/about.json" {
		t.Fatalf("report = %+v, want the entry at /about", report)
	}
	if stillThere(t, dir, "src/content/pages/about.json") {
		t.Error("the entry was not removed")
	}
	if body := readFileString(t, dir, "src/content/site/site.json"); !strings.Contains(body, `"/about"`) {
		t.Errorf("the menu entry vanished with the page:\n%s", body)
	}
	if !stillThere(t, dir, "public/images/pages/about/hero.svg") {
		t.Error("the page's picture folder is not this delete's to remove")
	}
	// The site's own files and the other pages stand.
	if !stillThere(t, dir, "src/pages/index.astro") || !stillThere(t, dir, "src/pages/old.astro") {
		t.Error("deleting one page removed more than it")
	}

	report = execPages(t, node, file, dir, map[string]any{"file": "src/pages/old.astro"})
	if report.Kind != "custom" || report.Route != "/old" {
		t.Errorf("custom delete = %+v, want the custom page at /old", report)
	}
	if stillThere(t, dir, "src/pages/old.astro") {
		t.Error("the custom page was not removed")
	}
}

// The root is the one page a site must always answer, so both of the shapes that
// serve it are refused — the kit's home entry and the index a hand-made workspace
// uses — while a nested index stays deletable as the page of its own folder.
func TestPagesDeleteProtectsTheHome(t *testing.T) {
	node, file := pageDeleteFile(t)

	for _, rel := range []string{
		"src/content/pages/home.json",
		"src/content/pages/index.json",
		"src/pages/index.astro",
		"src/pages/Index.astro",
		"src/pages/index.md",
	} {
		dir := scaffoldKit(t)
		if rel != "src/pages/index.astro" {
			writeKitFile(t, dir, rel, "{\n  \"title\": \"Home\"\n}\n")
		}
		report := execPages(t, node, file, dir, map[string]any{"file": rel})
		if report.OK || report.Reason != "home" {
			t.Errorf("%s = %+v, want the home refusal", rel, report)
		}
		if !stillThere(t, dir, rel) {
			t.Errorf("%s was deleted despite the protection", rel)
		}
	}

	// A folder's own index answers that folder, not the site: it is a page like
	// any other, and its route collapses the way the inventory spells it.
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/pages/blog/index.astro", "<h1>Blog</h1>\n")
	writeKitFile(t, dir, "src/content/pages/news/index.json", "{\n  \"title\": \"News\"\n}\n")
	report := execPages(t, node, file, dir, map[string]any{"file": "src/pages/blog/index.astro"})
	if report.Route != "/blog" || report.Kind != "custom" {
		t.Errorf("nested index = %+v, want the custom page at /blog", report)
	}
	report = execPages(t, node, file, dir, map[string]any{"file": "src/content/pages/news/index.json"})
	if report.Route != "/news" || report.Kind != "template" {
		t.Errorf("nested entry index = %+v, want the entry at /news", report)
	}
}

// The path is re-checked here rather than trusted from the inventory, and a page
// that is not a page — gone, or the kit's own markup the kit writes back — is
// refused without the workspace losing anything.
func TestPagesDeleteRefusals(t *testing.T) {
	node, file := pageDeleteFile(t)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/pages/[...route].astro", "---\n// paca:site-kit\n---\n<SitePage />\n")
	writeKitFile(t, dir, "src/content/pages/broken.json", "{not json")

	// A delete of a path outside the two page shapes never reaches the file
	// system: the same guard the code view reads under, plus the empty name.
	for _, rel := range []string{
		"", "../secret.astro", "src/pages/../../etc/passwd", "/etc/passwd",
		"src/pages/a\\b.astro", "src/pages/.hidden.astro", "src/pages/x.js",
		"src/content/pages/x.md", "src/content/pages/x.txt", "notes.txt",
	} {
		report := execPages(t, node, file, dir, map[string]any{"file": rel})
		if report.OK || report.Reason != "bad-file" {
			t.Errorf("path %q = %+v, want the bad-file refusal", rel, report)
		}
	}

	report := execPages(t, node, file, dir, map[string]any{"file": "src/pages/ghost.astro"})
	if report.OK || report.Reason != "missing" {
		t.Errorf("absent file = %+v, want the missing refusal", report)
	}
	// A stale inventory may name a file the owner already removed; that is the
	// same answer, not a crash.
	report = execPages(t, node, file, dir, map[string]any{"file": "src/content/pages/ghost.json"})
	if report.OK || report.Reason != "missing" {
		t.Errorf("absent entry = %+v, want the missing refusal", report)
	}
	// The kit's route file answers every entry, so removing it would take the
	// whole site's content offline.
	report = execPages(t, node, file, dir, map[string]any{"file": "src/pages/[...route].astro"})
	if report.OK || report.Reason != "kit" {
		t.Errorf("kit file = %+v, want the kit refusal", report)
	}
	if !stillThere(t, dir, "src/pages/[...route].astro") {
		t.Error("the kit's route file was removed")
	}
	// An entry the studio cannot parse is still a page: the delete is about the
	// file, not the document inside it.
	if report = execPages(t, node, file, dir, map[string]any{"file": "src/content/pages/broken.json"}); !report.OK {
		t.Errorf("broken entry = %+v, want it removed", report)
	}
}

// The route the studio jumps back to after a delete has to be the one the
// inventory used for the same file, so the delete script spells dynamic segments
// exactly the way pages.mjs does.
func TestPagesDeleteSpellsTheRoute(t *testing.T) {
	node, file := pageDeleteFile(t)

	cases := []struct{ file, kind, route string }{
		{"src/pages/blog/[slug].astro", "custom", "/blog/:slug"},
		{"src/pages/docs/[...rest].md", "custom", "/docs/*"},
		{"src/pages/deep/a/b.mdx", "custom", "/deep/a/b"},
		{"src/pages/ru/contacts.astro", "custom", "/ru/contacts"},
		{"src/content/pages/blog/post.json", "template", "/blog/post"},
		{"src/content/pages/ru/team.json", "template", "/ru/team"},
	}
	for _, c := range cases {
		dir := scaffoldKit(t)
		body := "{\n  \"title\": \"X\"\n}\n"
		if c.kind == "custom" {
			body = "<h1>X</h1>\n"
		}
		writeKitFile(t, dir, c.file, body)
		report := execPages(t, node, file, dir, map[string]any{"file": c.file})
		if report.Kind != c.kind || report.Route != c.route {
			t.Errorf("%s = %+v, want the %s page at %s", c.file, report, c.kind, c.route)
		}
		if stillThere(t, dir, c.file) {
			t.Errorf("%s was not removed", c.file)
		}
	}
}
