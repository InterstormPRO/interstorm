package sitesvc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

// -------------------------------------------------------------------------
// Fixtures
// -------------------------------------------------------------------------

// kitImportDump is the dump a kit site answers: the kit's 'pages' collection
// beside the site settings collection.
func kitImportDump(entryPaths ...string) string {
	pages := sitedom.ContentCollection{
		Name:       "pages",
		Schema:     json.RawMessage(importTitleSchema),
		EntryPaths: entryPaths,
	}
	site := sitedom.ContentCollection{
		Name:       "site",
		Schema:     json.RawMessage(importTitleSchema),
		EntryPaths: []string{"src/content/site/site.json"},
	}
	out, _ := json.Marshal(map[string]any{"collections": []sitedom.ContentCollection{site, pages}})
	return string(out)
}

// kitPagesListing is pages.mjs's reply for the studio's page inventory.
func kitPagesListing(t *testing.T, pages ...sitedom.SitePage) string {
	t.Helper()
	if pages == nil {
		pages = []sitedom.SitePage{}
	}
	out, err := json.Marshal(map[string]any{"ok": true, "pages": pages})
	if err != nil {
		t.Fatalf("listing fixture: %v", err)
	}
	return string(out)
}

// kitImportEnvs answers the content scripts the kit pass runs: the kit dump,
// the page inventory and the save and kit scripts. The fake's test -f probe is
// left unanswered, which reads as the kit's collections file being in place.
func kitImportEnvs(t *testing.T, listing string) *fakeContentEnvs {
	t.Helper()
	envs := importEnvs(kitImportDump("src/content/pages/home.json"))
	envs.responses[nodeScript("pages.mjs")] = func(string) (string, int, error) {
		return listing, 0, nil
	}
	envs.responses[nodeScript("kit.mjs")] = func(string) (string, int, error) {
		return `{"ok":true,"files":1}`, 0, nil
	}
	return envs
}

// execQuotedArg decodes the base64 argument a launch line carried after marker.
// The scripts put base64 payloads on the command line, so a test can read the
// exact document a script was handed without running node.
func execQuotedArg(t *testing.T, command, marker string) string {
	t.Helper()
	idx := strings.Index(command, marker)
	if idx < 0 {
		t.Fatalf("command does not carry %q:\n%s", marker, command)
	}
	rest := command[idx+len(marker):]
	end := strings.Index(rest, "'")
	if end < 0 {
		t.Fatalf("shell quote never closes after %q:\n%s", marker, command)
	}
	raw, err := base64.StdEncoding.DecodeString(rest[:end])
	if err != nil {
		t.Fatalf("decode argument after %q: %v", marker, err)
	}
	return string(raw)
}

// savedKitPage is the document one save.mjs invocation wrote for pages/<entry>.
func savedKitPage(t *testing.T, envs *fakeContentEnvs, entry string) map[string]any {
	t.Helper()
	marker := nodeScript("save.mjs") + " 'pages' '" + entry + "' '"
	for _, command := range envs.snapshot() {
		if !strings.Contains(command, marker) {
			continue
		}
		var data map[string]any
		if err := json.Unmarshal([]byte(execQuotedArg(t, command, marker)), &data); err != nil {
			t.Fatalf("saved %s payload: %v", entry, err)
		}
		return data
	}
	t.Fatalf("no save.mjs invocation wrote pages/%s:\n%s", entry, strings.Join(envs.pipelineExecs(), "\n"))
	return nil
}

// -------------------------------------------------------------------------
// Route → kit entry path
// -------------------------------------------------------------------------

func TestKitEntryForPathMapsRoutes(t *testing.T) {
	cases := []struct {
		path  string
		entry string
		route string
	}{
		{"/", "home", "/"},
		{"/about", "about", "/about"},
		{"/blog/intro", "blog/intro", "/blog/intro"},
		{"/Blog/My Post.html", "blog/my-post", "/blog/my-post"},
		{"/home", "home/index", "/home"},
		{"/index", "index-page", "/index-page"},
		{"/pricing_2", "pricing_2", "/pricing_2"},
	}
	for _, tc := range cases {
		st := newKitImportState(nil)
		entry, route := kitEntryForPath(tc.path, st)
		if entry != tc.entry || route != tc.route {
			t.Errorf("kitEntryForPath(%q) = (%q, %q), want (%q, %q)", tc.path, entry, route, tc.entry, tc.route)
		}
	}
}

func TestKitEntryForPathResolvesCollisions(t *testing.T) {
	// A template entry already carrying the name is kept: the import lands
	// beside it instead of replacing the owner's page.
	st := newKitImportState([]sitedom.SitePage{
		{Route: "/about", File: "src/content/pages/about.json", Kind: sitedom.PageKindTemplate, Entry: "about"},
	})
	if entry, route := kitEntryForPath("/about", st); entry != "about-2" || route != "/about-2" {
		t.Errorf("template collision = (%q, %q), want (about-2, /about-2)", entry, route)
	}
	// An owner's file answers the route: the candidate moves aside.
	st = newKitImportState([]sitedom.SitePage{
		{Route: "/pricing", File: "src/pages/pricing.astro", Kind: sitedom.PageKindCustom},
	})
	if entry, route := kitEntryForPath("/pricing", st); entry != "pricing-2" || route != "/pricing-2" {
		t.Errorf("owner collision = (%q, %q), want (pricing-2, /pricing-2)", entry, route)
	}
	// Two source paths that normalize onto one entry in the same pass.
	st = newKitImportState(nil)
	if entry, _ := kitEntryForPath("/blog/intro", st); entry != "blog/intro" {
		t.Fatalf("first = %q", entry)
	}
	if entry, route := kitEntryForPath("/blog/intro", st); entry != "blog/intro-2" || route != "/blog/intro-2" {
		t.Errorf("batch collision = (%q, %q), want (blog/intro-2, /blog/intro-2)", entry, route)
	}
}

// -------------------------------------------------------------------------
// Blocks → kit page JSON
// -------------------------------------------------------------------------

func TestBuildKitPageDataMapsBlocksToSections(t *testing.T) {
	svc := &Service{}
	origin, _ := importOrigin("https://example.com")
	img := &importState{names: map[string]bool{}, imagesLeft: maxImportImagesTotal, date: "2026-01-01"}
	blocks := []webfetch.Block{
		{Kind: webfetch.BlockHeading, Level: 1, Text: "Acme Tools"},
		{Kind: webfetch.BlockParagraph, Text: "We build small tools."},
		{Kind: webfetch.BlockHeading, Level: 2, Text: "Features"},
		{Kind: webfetch.BlockListItem, Text: "Fast — ships today"},
		{Kind: webfetch.BlockListItem, Text: "Simple: no setup"},
		{Kind: webfetch.BlockHeading, Level: 2, Text: "FAQ"},
		{Kind: webfetch.BlockHeading, Level: 3, Text: "Is it free?"},
		{Kind: webfetch.BlockParagraph, Text: "Yes, forever."},
		{Kind: webfetch.BlockHeading, Level: 2, Text: "Ready to start?"},
		{Kind: webfetch.BlockParagraph, Text: "Write to us today."},
		{Kind: webfetch.BlockHeading, Level: 2, Text: "Gallery"},
		{Kind: webfetch.BlockImage, Src: "https://cdn.example/pic.png", Alt: "A picture"},
	}

	data, landed, remote := svc.buildKitPageData(context.Background(), nil, nil, "", origin, img, "about", "Acme Tools", blocks)
	if landed != 0 || remote != 1 {
		t.Errorf("pictures: landed=%d remote=%d, want 0 and 1", landed, remote)
	}
	if data["title"] != "Acme Tools" || data["description"] != "We build small tools." {
		t.Errorf("top level = %+v", data)
	}
	hero, _ := data["hero"].(map[string]any)
	if hero["title"] != "Acme Tools" || hero["text"] != "We build small tools." || hero["image"] != nil {
		t.Errorf("hero = %+v", hero)
	}
	seo, _ := data["seo"].(map[string]any)
	if seo["title"] != "Acme Tools" || seo["description"] != "We build small tools." {
		t.Errorf("seo = %+v", seo)
	}
	sections, _ := data["sections"].([]map[string]any)
	if len(sections) != 4 {
		t.Fatalf("sections = %+v, want features, faq, cta and imageText", sections)
	}

	if sections[0]["type"] != "features" || sections[0]["heading"] != "Features" {
		t.Errorf("features section = %+v", sections[0])
	}
	cards, _ := sections[0]["items"].([]map[string]any)
	if len(cards) != 2 || cards[0]["title"] != "Fast" || cards[0]["text"] != "ships today" ||
		cards[1]["title"] != "Simple" || cards[1]["text"] != "no setup" {
		t.Errorf("feature cards = %+v", cards)
	}

	if sections[1]["type"] != "faq" || sections[1]["heading"] != "FAQ" {
		t.Errorf("faq section = %+v", sections[1])
	}
	faq, _ := sections[1]["items"].([]map[string]any)
	if len(faq) != 1 || faq[0]["q"] != "Is it free?" || faq[0]["a"] != "Yes, forever." {
		t.Errorf("faq items = %+v", faq)
	}

	if sections[2]["type"] != "cta" || sections[2]["heading"] != "Ready to start?" || sections[2]["body"] != "Write to us today." {
		t.Errorf("cta section = %+v", sections[2])
	}
	if sections[3]["type"] != "imageText" || sections[3]["image"] != "https://cdn.example/pic.png" {
		t.Errorf("imageText section = %+v", sections[3])
	}
}

func TestBuildKitPageDataOpensHeroAndJoinsText(t *testing.T) {
	svc := &Service{}
	origin, _ := importOrigin("https://example.com")
	img := &importState{names: map[string]bool{}, imagesLeft: maxImportImagesTotal, date: "2026-01-01"}
	blocks := []webfetch.Block{
		{Kind: webfetch.BlockImage, Src: "https://cdn.example/hero.png", Alt: "Hero"},
		{Kind: webfetch.BlockHeading, Level: 1, Text: "Hello"},
		{Kind: webfetch.BlockParagraph, Text: "Intro line."},
		{Kind: webfetch.BlockHeading, Level: 2, Text: "Story"},
		{Kind: webfetch.BlockParagraph, Text: "A tale."},
		{Kind: webfetch.BlockParagraph, Text: "Second."},
	}

	data, _, remote := svc.buildKitPageData(context.Background(), nil, nil, "", origin, img, "home", "Hello", blocks)
	if remote != 1 {
		t.Errorf("remote = %d, want the off-origin hero picture counted", remote)
	}
	hero, _ := data["hero"].(map[string]any)
	if hero["image"] != "https://cdn.example/hero.png" || hero["title"] != "Hello" || hero["text"] != "Intro line." {
		t.Fatalf("hero = %+v", hero)
	}
	sections, _ := data["sections"].([]map[string]any)
	if len(sections) != 1 {
		t.Fatalf("sections = %+v", sections)
	}
	story := sections[0]
	if story["type"] != "text" || story["heading"] != "Story" || story["body"] != "A tale.\n\nSecond." {
		t.Errorf("story section = %+v", story)
	}
}

// -------------------------------------------------------------------------
// The pass
// -------------------------------------------------------------------------

func TestExecuteImportWritesKitPagesAsJSON(t *testing.T) {
	src := newImportSource(t)
	src.serveAbout()
	src.files["/pricing"] = `<html><head><title>Pricing</title></head><body><h1>Pricing</h1><p>Plans.</p></body></html>`
	src.files["/blog/intro"] = `<html><head><title>Intro</title></head><body><h1>Intro</h1><p>Hello readers.</p></body></html>`
	listing := kitPagesListing(t,
		sitedom.SitePage{Route: "/", File: "src/pages/index.astro", Kind: sitedom.PageKindCustom},
		sitedom.SitePage{Route: "/pricing", File: "src/pages/pricing.astro", Kind: sitedom.PageKindCustom},
	)
	envs := kitImportEnvs(t, listing)
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	pages := []string{src.URL + "/about", src.URL + "/pricing", src.URL + "/blog/intro"}
	if err := svc.executeImport(context.Background(), site, imp, pages); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if imp.Collection != "pages" {
		t.Errorf("collection = %q, want the kit's pages", imp.Collection)
	}
	if imp.ImportedCount != 2 || len(imp.Pages) != 3 {
		t.Fatalf("imported = %d over %d pages: %+v", imp.ImportedCount, len(imp.Pages), imp.Pages)
	}

	about := imp.Pages[0]
	if about.EntryPath != "about.json" || about.Route != "/about" || about.Title != "About us" {
		t.Errorf("about report = %+v", about)
	}
	if about.Error != "" {
		t.Errorf("about error = %q", about.Error)
	}
	// The picture lands in the page's own library folder, the same place the
	// studio's editor puts one.
	if about.Images != 1 || !strings.Contains(about.Warning, "remote") {
		t.Errorf("about pictures = %d, warning = %q", about.Images, about.Warning)
	}

	pricing := imp.Pages[1]
	if pricing.Error == "" || !strings.Contains(pricing.Error, "src/pages/pricing.astro") {
		t.Errorf("owner collision = %+v, want the owner file named", pricing)
	}
	if pricing.EntryPath != "" || pricing.Route != "" {
		t.Errorf("owner collision must not claim an entry: %+v", pricing)
	}

	intro := imp.Pages[2]
	if intro.EntryPath != "blog/intro.json" || intro.Route != "/blog/intro" || intro.Error != "" {
		t.Errorf("nested page report = %+v", intro)
	}

	// Only the two importable pages were written, each through save.mjs into
	// the kit's pages collection.
	if saves := execCount(envs, nodeScript("save.mjs")); saves != 2 {
		t.Fatalf("saves = %d, want one per imported page", saves)
	}
	data := savedKitPage(t, envs, "about.json")
	hero, _ := data["hero"].(map[string]any)
	if hero["title"] != "About the company" {
		t.Errorf("about.json hero = %+v", hero)
	}
	sections, _ := data["sections"].([]any)
	if len(sections) == 0 {
		t.Fatalf("about.json carries no sections: %+v", data)
	}
	// The same-origin logo became a library URL in the page folder.
	encoded, _ := json.Marshal(data)
	if !strings.Contains(string(encoded), "/images/pages/about/about-logo") {
		t.Errorf("about.json does not reference the imported logo: %s", encoded)
	}
	if got := savedKitPage(t, envs, "blog/intro.json"); got["title"] != "Intro" {
		t.Errorf("blog/intro.json = %+v", got)
	}

	// A non-root import never asks the kit to rewrite the site's index page.
	if runs := execCount(envs, nodeScript("kit.mjs")); runs != 0 {
		t.Errorf("kit.mjs runs = %d, want none without a root import", runs)
	}
}

func TestExecuteKitImportClaimsTheDemoHome(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\n"
	src.files["/"] = `<html><head><title>Welcome</title></head><body><h1>Welcome</h1><p>Landing copy.</p></body></html>`
	listing := kitPagesListing(t,
		sitedom.SitePage{Route: "/", File: "src/pages/index.astro", Kind: sitedom.PageKindCustom},
	)
	envs := kitImportEnvs(t, listing)
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/"}); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if imp.ImportedCount != 1 || len(imp.Pages) != 1 {
		t.Fatalf("imported = %d over %d pages", imp.ImportedCount, len(imp.Pages))
	}
	home := imp.Pages[0]
	if home.EntryPath != "home.json" || home.Route != "/" || home.Error != "" {
		t.Fatalf("home report = %+v", home)
	}
	if !strings.Contains(home.Warning, "replaced the starter demo") {
		t.Errorf("home warning = %q, want the index takeover reported", home.Warning)
	}
	if got := savedKitPage(t, envs, "home.json"); got["title"] != "Welcome" {
		t.Errorf("home.json = %+v", got)
	}
	if runs := execCount(envs, nodeScript("kit.mjs")); runs != 1 {
		t.Fatalf("kit.mjs runs = %d, want the one claim pass", runs)
	}
	command := lastExec(envs, nodeScript("kit.mjs"))
	var input map[string]any
	payload := execQuotedArg(t, command, nodeScript("kit.mjs")+" '")
	if err := json.Unmarshal([]byte(payload), &input); err != nil {
		t.Fatalf("kit input payload: %v", err)
	}
	if input["claimIndex"] != true {
		t.Errorf("kit input claimIndex = %v, want true", input["claimIndex"])
	}
}

func TestExecuteKitImportSkipsAnOwnedRoot(t *testing.T) {
	src := newImportSource(t)
	src.files["/robots.txt"] = "User-agent: *\n"
	src.files["/"] = `<html><head><title>Welcome</title></head><body><h1>Welcome</h1><p>Landing copy.</p></body></html>`
	listing := kitPagesListing(t,
		sitedom.SitePage{Route: "/", File: "src/pages/index.md", Kind: sitedom.PageKindCustom},
	)
	envs := kitImportEnvs(t, listing)
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/"})
	if err == nil || !strings.Contains(err.Error(), "src/pages/index.md") {
		t.Fatalf("err = %v, want the owner's root file named", err)
	}
	if got := execCount(envs, nodeScript("save.mjs")); got != 0 {
		t.Errorf("saves = %d, an owned root must not be written", got)
	}
}

// A starter with a markdown collection called 'pages' but no kit on disk keeps
// the markdown import: the dump alone does not make a site a kit site.
func TestKitImportNeedsTheKitCollectionsFile(t *testing.T) {
	src := newImportSource(t)
	src.serveAbout()
	envs := importEnvs(importDumpJSON("pages", importTitleSchema, "src/content/pages/first.md"))
	envs.responses["test -f"] = func(string) (string, int, error) { return "", 1, nil }
	svc, _, site := importReadyService(t, envs)
	imp := &sitedom.SiteImport{ID: uuid.New(), SiteID: site.ID, SourceURL: src.URL, Status: sitedom.ImportStatusRunning}

	if err := svc.executeImport(context.Background(), site, imp, []string{src.URL + "/about"}); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if imp.Pages[0].EntryPath != "about.md" {
		t.Errorf("entry = %q, want the markdown path when the kit is absent", imp.Pages[0].EntryPath)
	}
	if runs := execCount(envs, nodeScript("kit.mjs")); runs != 0 {
		t.Errorf("kit.mjs runs = %d, want none", runs)
	}
}
