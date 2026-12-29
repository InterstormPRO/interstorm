package sitesvc

// The embedded kit script runs where the product cannot see it: inside a site
// environment, against an Astro tree nobody reviewed. A quoting slip inside the
// Go raw string is invisible to the compiler and turns into a broken site build
// for the owner, so these tests execute the real script with the real node when
// node exists (the CI runners carry it) and skip when it does not. The fake-exec
// tests in kit_test.go cover the Go half; this file covers the JavaScript half.

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// nodeBin locates a node runtime, or skips the test. The suite must stay runnable
// on a machine that only has the Go toolchain.
func nodeBin(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed: the embedded site scripts are not executed here")
	}
	return path
}

// kitScriptFile writes the embedded script next to a temp dir and syntax-checks
// it, so every test below runs exactly the bytes the product ships.
func kitScriptFile(t *testing.T, node string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "kit.mjs")
	if err := os.WriteFile(file, []byte(kitScript), 0o600); err != nil {
		t.Fatalf("write kit.mjs: %v", err)
	}
	if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
		t.Fatalf("kit.mjs does not parse: %v\n%s", err, out)
	}
	return file
}

// writeKitFile creates a file inside the scaffolded project, making its parents.
func writeKitFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// scaffoldKit builds the smallest tree kit.mjs treats as an Astro project.
func scaffoldKit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeKitFile(t, dir, "package.json", "{\n  \"name\": \"site\",\n  \"type\": \"module\"\n}\n")
	writeKitFile(t, dir, "src/pages/index.astro", "---\nlayout: '../layouts/Base.astro'\n---\n<h1>Hi</h1>\n")
	return dir
}

// execKit runs the script against a project dir and decodes its report.
func execKit(t *testing.T, node, script, dir string, in kitScriptInput) kitReport {
	t.Helper()
	payload, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	cmd := exec.Command(node, script, base64.StdEncoding.EncodeToString(payload))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("kit.mjs failed: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var report kitReport
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &report); err != nil {
		t.Fatalf("report %q: %v", out, err)
	}
	if !report.OK {
		t.Fatalf("kit.mjs reported failure: %s", report.Reason)
	}
	return report
}

// readKitTree snapshots the product-owned files, which is how the idempotency
// test proves a second pass rewrote nothing.
func readKitTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := filepath.Join(dir, "src", "paca-kit")
	err := filepath.WalkDir(root, func(path string, ent fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ent.IsDir() {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(body)
		return nil
	})
	if err != nil {
		t.Fatalf("walk the kit tree: %v", err)
	}
	return out
}

// readFileString reads a project file for an assertion.
func readFileString(t *testing.T, dir, rel string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(body)
}

// The two strings the kit stamps its own work with: the generated line every
// component opens with, and the marker block the content config carries.
const (
	kitMarker = "paca:site-kit"
	kitBegin  = "/* paca:site-kit begin */"
)

// -------------------------------------------------------------------------
// Every embedded script must at least parse
// -------------------------------------------------------------------------

// TestEmbeddedSiteScriptsParse is the cheap, broad guard: the site scripts live
// as Go raw strings, so an unbalanced quote compiles and only fails when a site
// runs it. node --check catches that without needing a workspace.
func TestEmbeddedSiteScriptsParse(t *testing.T) {
	node := nodeBin(t)
	dir := t.TempDir()
	for name, body := range contentScriptFiles() {
		if !strings.HasSuffix(name, ".mjs") {
			continue
		}
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
			t.Errorf("%s does not parse: %v\n%s", name, err, out)
		}
	}
}

// -------------------------------------------------------------------------
// The kit pass
// -------------------------------------------------------------------------

func TestKitScriptWritesChromeAndSeedsSettings(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts",
		"import { defineCollection, z } from 'astro:content';\n"+
			"import { glob } from 'astro/loaders';\n\n"+
			"const posts = defineCollection({ loader: glob({ pattern: ['**/*.md'], base: './src/content/posts' }), schema: z.object({ title: z.string() }) });\n\n"+
			"export const collections = {\n  posts,\n};\n")

	report := execKit(t, node, script, dir, kitScriptInput{
		SiteName: "Landing", DefaultLocale: "en", BootstrapConfig: contentBootstrapConfig,
	})
	if report.Files == 0 || report.SiteJSON != "seeded" || report.SiteCollection != "wired" {
		t.Fatalf("report = %+v, want the chrome written and the collection wired", report)
	}
	// The tree arrived bare, so the kit cannot report itself installed: that flag
	// is read off the files before this pass writes them.
	if report.Installed {
		t.Errorf("report = %+v, want installed false on a starter that had no chrome", report)
	}

	for _, name := range []string{
		"SiteHead.astro", "SiteLayout.astro", "SiteHeader.astro", "SiteFooter.astro",
		"Button.astro", "LeadForm.astro", "site-kit.css", "collections.mjs", "forms.json",
	} {
		if _, err := os.Stat(filepath.Join(dir, "src", "paca-kit", name)); err != nil {
			t.Errorf("kit file %s was not written: %v", name, err)
		}
	}
	// Product-owned files say so, which is what lets the skill tell an agent to
	// leave them alone.
	if !strings.Contains(readFileString(t, dir, "src/paca-kit/SiteLayout.astro"), kitMarker) {
		t.Error("SiteLayout.astro carries no product-ownership marker")
	}
	// The settings entry is seeded with the site's name and one menu item, and the
	// collection reads it through the glob loader — the file loader would break the
	// content dump.
	seeded := readFileString(t, dir, "src/content/site/site.json")
	if !strings.Contains(seeded, "\"name\": \"Landing\"") || !strings.Contains(seeded, "\"href\": \"/\"") {
		t.Errorf("site.json seed = %s", seeded)
	}
	collections := readFileString(t, dir, "src/paca-kit/collections.mjs")
	if !strings.Contains(collections, "glob(") || strings.Contains(collections, "file(") {
		t.Errorf("collections.mjs must load 'site' with glob, never file:\n%s", collections)
	}

	config := readFileString(t, dir, "src/content.config.ts")
	if !strings.Contains(config, kitBegin) || !strings.Contains(config, "...pacaCollections,") {
		t.Fatalf("config was not wired:\n%s", config)
	}
	if !strings.Contains(config, "posts,") {
		t.Errorf("the owner's own collections were lost:\n%s", config)
	}
	// The import specifier is relative to the config file's directory.
	if !strings.Contains(config, "'./paca-kit/collections.mjs'") {
		t.Errorf("kit import specifier is wrong:\n%s", config)
	}
}

func TestKitScriptIsIdempotent(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	in := kitScriptInput{SiteName: "Landing", BootstrapConfig: contentBootstrapConfig}

	first := execKit(t, node, script, dir, in)
	if first.SiteCollection != "wired" {
		t.Fatalf("first pass = %+v, want wired", first)
	}
	if first.Installed {
		t.Errorf("first pass = %+v, want installed false: nothing was in the tree yet", first)
	}
	before := readKitTree(t, dir)
	beforeConfig := readFileString(t, dir, "src/content.config.ts")
	beforeEntry := readFileString(t, dir, "src/content/site/site.json")

	rep := execKit(t, node, script, dir, in)
	if rep.SiteJSON != "kept" || rep.SiteCollection != "already" {
		t.Fatalf("second pass = %+v, want the entry kept and the config already wired", rep)
	}
	// The second pass rewrote no byte and still reports the kit in place: that is
	// the signal get_site shows an agent, so a re-apply must not read as a bare
	// starter.
	if !rep.Installed {
		t.Errorf("second pass = %+v, want installed true once every component is owned", rep)
	}
	// Files counts what changed, so a re-apply that found the kit in place
	// answers 0 rather than the kit's inventory.
	if rep.Files != 0 {
		t.Errorf("second pass = %+v, want 0 files changed", rep)
	}
	if after := readKitTree(t, dir); len(after) != len(before) {
		t.Fatalf("file count changed: %d after, %d before", len(after), len(before))
	} else {
		for name, body := range before {
			if after[name] != body {
				t.Errorf("%s changed on a second pass", name)
			}
		}
	}
	if readFileString(t, dir, "src/content.config.ts") != beforeConfig {
		t.Error("the content config changed on a second pass")
	}
	if readFileString(t, dir, "src/content/site/site.json") != beforeEntry {
		t.Error("the settings entry was rewritten by a re-apply")
	}
}

// TestKitScriptReportsHandWrittenChrome pins the other half of the installed
// signal: a component the owner rewrote is not the kit's file, and the pass that
// restores it makes the tree installed again.
func TestKitScriptReportsHandWrittenChrome(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	in := kitScriptInput{SiteName: "Landing", BootstrapConfig: contentBootstrapConfig}

	execKit(t, node, script, dir, in)
	// One component replaced by hand: the kit is no longer fully in this tree, and
	// saying so is what keeps an agent from assuming the chrome it reads is the
	// product's own.
	writeKitFile(t, dir, "src/paca-kit/Button.astro", "---\nconst {} = Astro.props;\n---\n<button><slot /></button>\n")

	// The hand-written component is the one file this pass has to change.
	if rep := execKit(t, node, script, dir, in); rep.Installed || rep.Files != 1 {
		t.Errorf("report = %+v, want installed false and 1 file changed while a component is hand-written", rep)
	}
	// The pass above overwrote the hand-written file with the product one, so the
	// tree now reads as installed.
	if rep := execKit(t, node, script, dir, in); !rep.Installed {
		t.Errorf("report = %+v, want installed true after the kit restored its file", rep)
	}
}

// A kit site whose root is still the starter's demo page shadows home.json:
// the import pass claims the index with claimIndex, and only then is the demo
// file replaced. A plain re-apply must leave it alone.
func TestKitScriptClaimIndexReplacesDemoHome(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	writeKitFile(t, dir, "src/content/pages/home.json", "{\n  \"title\": \"Welcome\"\n}\n")
	demo := readFileString(t, dir, "src/pages/index.astro")

	in := kitScriptInput{SiteName: "Landing", BootstrapConfig: contentBootstrapConfig}
	if rep := execKit(t, node, script, dir, in); rep.IndexFile != "skipped" {
		t.Fatalf("plain apply = %+v, want the demo index skipped", rep)
	}
	if got := readFileString(t, dir, "src/pages/index.astro"); got != demo {
		t.Fatalf("a plain apply displaced the demo index:\n%s", got)
	}

	in.ClaimIndex = true
	if rep := execKit(t, node, script, dir, in); rep.IndexFile != "written" {
		t.Fatalf("claim pass = %+v, want the index written", rep)
	}
	got := readFileString(t, dir, "src/pages/index.astro")
	if !strings.Contains(got, "SitePage.astro") || !strings.Contains(got, kitMarker) {
		t.Errorf("the index is not the kit's home:\n%s", got)
	}
	// The claim pass leaves the rest of the kit alone: it is still idempotent.
	before := readKitTree(t, dir)
	if rep := execKit(t, node, script, dir, in); rep.Files != 0 {
		t.Fatalf("re-apply = %+v, want no files changed", rep)
	}
	if after := readKitTree(t, dir); len(after) != len(before) {
		t.Fatalf("file count changed after re-apply: %d vs %d", len(after), len(before))
	}
}

func TestKitScriptLeavesTheOwnersMenuAlone(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	owned := "{\n  \"name\": \"Hand made\",\n  \"menu\": [\n    { \"label\": \"Prices\", \"href\": \"/prices\" }\n  ]\n}\n"
	writeKitFile(t, dir, "src/content/site/site.json", owned)

	execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing", BootstrapConfig: contentBootstrapConfig})
	if got := readFileString(t, dir, "src/content/site/site.json"); got != owned {
		t.Errorf("the owner's settings were overwritten:\n%s", got)
	}
}

func TestKitScriptWiresLegacyOneLineExport(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = { posts };\n")

	if rep := execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing"}); rep.SiteCollection != "wired" {
		t.Fatalf("report = %+v, want a one-line export wired too", rep)
	}
	config := readFileString(t, dir, "src/content.config.ts")
	if !strings.Contains(config, "...pacaCollections, posts };") {
		t.Errorf("one-line export not wired:\n%s", config)
	}
}

func TestKitScriptRefusesUnwritableConfig(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	// A config the product cannot recognise as a collections export: the chrome
	// still lands, only the wiring is skipped with a reason.
	writeKitFile(t, dir, "src/content.config.ts", "export default defineConfig({});\n")

	rep := execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing"})
	if rep.Files == 0 {
		t.Fatalf("report = %+v, want the chrome written anyway", rep)
	}
	if !strings.HasPrefix(rep.SiteCollection, "skipped:") {
		t.Errorf("siteCollection = %q, want a skipped reason", rep.SiteCollection)
	}
}

func TestKitScriptBootstrapsAMissingConfig(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)

	rep := execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing", BootstrapConfig: contentBootstrapConfig})
	if rep.Config != "src/content.config.ts" || rep.SiteCollection != "wired" {
		t.Fatalf("report = %+v, want a bootstrapped config wired", rep)
	}
	if !strings.Contains(readFileString(t, dir, "src/content.config.ts"), "...pacaCollections,") {
		t.Error("bootstrapped config carries no kit spread")
	}
}

func TestKitScriptWritesFormsJSON(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")

	in := kitScriptInput{
		SiteName:  "Landing",
		APIOrigin: "https://app.example.com/console/",
		Forms: []kitForm{
			{
				Slug: mainFormSlug, Name: "Заявка",
				Webhook: leadWebhookPathPrefix + "aaa", Token: "sekret",
				SubmitLabel: "Отправить", SuccessText: "Спасибо!",
				Fields: []kitFormField{
					{Key: "name", Label: "Имя", Type: "text", Required: true},
					{Key: "bad key!", Label: "x", Type: "text"},
					{Key: "plan", Label: "Тариф", Type: "select", Options: []string{"start", "pro", " "}},
				},
			},
			{Slug: "Bad Slug", Webhook: "/x"},
			{Slug: "nohook", Webhook: ""},
		},
	}
	rep := execKit(t, node, script, dir, in)
	if rep.Forms != 1 {
		t.Fatalf("forms = %d, want the one well-formed form", rep.Forms)
	}

	var out struct {
		Forms []struct {
			Slug        string `json:"slug"`
			Webhook     string `json:"webhook"`
			Token       string `json:"token"`
			SubmitLabel string `json:"submitLabel"`
			Fields      []struct {
				Key     string   `json:"key"`
				Type    string   `json:"type"`
				Options []string `json:"options"`
			} `json:"fields"`
		} `json:"forms"`
	}
	if err := json.Unmarshal([]byte(readFileString(t, dir, "src/paca-kit/forms.json")), &out); err != nil {
		t.Fatalf("forms.json: %v", err)
	}
	if len(out.Forms) != 1 || out.Forms[0].Slug != mainFormSlug {
		t.Fatalf("forms.json = %s", readFileString(t, dir, "src/paca-kit/forms.json"))
	}
	// A relative webhook becomes absolute: the site is served from its own domain,
	// so a same-origin path would post to the wrong server.
	if want := "https://app.example.com/console" + leadWebhookPathPrefix + "aaa"; out.Forms[0].Webhook != want {
		t.Errorf("webhook = %q, want %q", out.Forms[0].Webhook, want)
	}
	if out.Forms[0].Token != "sekret" {
		t.Errorf("token = %q", out.Forms[0].Token)
	}
	// The malformed key is dropped, the select keeps its trimmed options.
	var keys []string
	for _, f := range out.Forms[0].Fields {
		keys = append(keys, f.Key)
		if f.Key == "plan" && strings.Join(f.Options, ",") != "start,pro" {
			t.Errorf("select options = %v", f.Options)
		}
	}
	if strings.Join(keys, ",") != "name,plan" {
		t.Errorf("fields = %v, want name and plan only", keys)
	}
}

// TestKitScriptHeadStaysIndependentOfBranding pins the ordering guarantee: the
// chrome links the branding assets by looking into public/ at build time, so
// neither pass has to run first and no dead link is ever emitted.
func TestKitScriptHeadStaysIndependentOfBranding(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing"})

	head := readFileString(t, dir, "src/paca-kit/SiteHead.astro")
	for _, needle := range []string{"paca-brand.css", "paca-theme.js", "existsSync"} {
		if !strings.Contains(head, needle) {
			t.Errorf("SiteHead.astro does not probe public/ for %s", needle)
		}
	}
	// The branding pass must not inject into the kit's own components: its block
	// there would be wiped by the next kit re-apply.
	brand, ok := contentScriptFiles()["brand.mjs"]
	if !ok {
		t.Fatal("brand.mjs is not registered")
	}
	if !strings.Contains(brand, "join('src', 'paca-kit')") {
		t.Error("brand.mjs no longer skips src/paca-kit")
	}
}

// -------------------------------------------------------------------------
// Forms in the preview (stage 4)
// -------------------------------------------------------------------------

// TestKitScriptMarksTheLeadFormForTheStudio: the studio opens a form's panel from
// a click on the preview, and the click only means anything if the generated
// component carries the slug the panel has to look up. The submit handler binds
// to its own attribute, so both names must survive on the same node.
func TestKitScriptMarksTheLeadFormForTheStudio(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing"})

	form := readFileString(t, dir, "src/paca-kit/LeadForm.astro")
	for _, needle := range []string{
		`data-paca-form={def.slug}`,      // the studio's marker
		`data-paca-lead-form={def.slug}`, // what the submit handler binds to
	} {
		if !strings.Contains(form, needle) {
			t.Errorf("LeadForm.astro lost %s", needle)
		}
	}
	// The page's form section reaches the marker through the component, so a page
	// made of sections needs no markup of its own to be clickable.
	section := readFileString(t, dir, "src/paca-kit/PageSection.astro")
	if !strings.Contains(section, "<LeadForm form={section.form} />") {
		t.Error("PageSection.astro no longer renders a section's form through LeadForm")
	}
}

// TestPreviewRuntimeReportsFormsBeforeFields pins the protocol the studio reads:
// a form is reported as a form (never as the input that was hit), it wins over a
// field marker, its box keeps travelling to the popover while the page scrolls,
// and a click inside it never reaches the page's own submit handler.
func TestPreviewRuntimeReportsFormsBeforeFields(t *testing.T) {
	needle := func(name string) {
		t.Helper()
		if !strings.Contains(previewInjectScript, name) {
			t.Errorf("preview runtime lost %s", name)
		}
	}
	for _, s := range []string{
		`closest("[data-paca-form]")`,
		`type: "formFocus"`,
		`type: "formRect"`,
		`[data-paca-form]{cursor:pointer}`,
		`[data-paca-form]:hover`,
	} {
		needle(s)
	}
	// Priority, not coincidence: the form branch has to be the one that answers a
	// click that lands on an input, which both selectors match.
	formAt := strings.Index(previewInjectScript, `closest("[data-paca-form]")`)
	fieldAt := strings.Index(previewInjectScript, `closest("[data-paca-field]")`)
	if formAt < 0 || fieldAt < 0 || formAt > fieldAt {
		t.Fatalf("form branch must be checked before the field branch: form=%d field=%d", formAt, fieldAt)
	}
	// The form branch stops the click: the preview is not a place to file a real
	// lead, and typing into the field would leave the panel behind.
	branch := previewInjectScript[formAt:min(formAt+400, len(previewInjectScript))]
	if !strings.Contains(branch, "event.preventDefault();") {
		t.Error("the form branch does not prevent the page's own handling")
	}
	// A form reports the slug, not a field address: the panel is keyed by slug.
	if strings.Contains(branch, `"field:"`) || !strings.Contains(branch, `form.getAttribute("data-paca-form")`) {
		t.Error("the form branch does not report the form's slug")
	}
}

// -------------------------------------------------------------------------
// The generated components are valid Astro
// -------------------------------------------------------------------------

// frontmatterTagPattern is the shape Astro's template parser owns: an opening
// tag, a closing tag or a self-closing element.
var frontmatterTagPattern = regexp.MustCompile(`</?[A-Za-z]`)

// TestKitScriptKeepsJsxOutOfFrontmatter is the guard the site build needs: a
// component's frontmatter fence is plain TypeScript, so an element written there
// is not a compile warning but a broken site — astro build stops with
// "Expected `>` but found `Identifier`" and every publish fails. The inline
// editor's markers made helpers tempting, so the rule is checked on the files the
// kit actually writes.
func TestKitScriptKeepsJsxOutOfFrontmatter(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing"})

	matches, err := filepath.Glob(filepath.Join(dir, "src", "paca-kit", "*.astro"))
	if err != nil || len(matches) == 0 {
		t.Fatalf("no kit components to inspect (matches=%d): %v", len(matches), err)
	}
	for _, path := range matches {
		body := readFileString(t, dir, filepath.Join("src", "paca-kit", filepath.Base(path)))
		fence := frontmatterOf(t, filepath.Base(path), body)
		for i, line := range strings.Split(fence, "\n") {
			trimmed := strings.TrimSpace(line)
			// A comment may describe a tag; only code is parsed.
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") ||
				strings.HasPrefix(trimmed, "/*") {
				continue
			}
			if frontmatterTagPattern.MatchString(trimmed) {
				t.Errorf("%s frontmatter line %d writes JSX where Astro parses TypeScript: %s",
					filepath.Base(path), i+1, trimmed)
			}
		}
	}
}

// frontmatterOf returns the text between the first and the second '---' fence.
func frontmatterOf(t *testing.T, name, body string) string {
	t.Helper()
	if !strings.HasPrefix(body, "---") {
		t.Fatalf("%s does not open with a frontmatter fence", name)
	}
	rest := body[3:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		t.Fatalf("%s has no closing frontmatter fence", name)
	}
	return rest[:end]
}

// TestKitRouteStaticPathsIsSelfContained is the second half of the same rule:
// Astro hoists an `export` out of the frontmatter into the module scope, so
// getStaticPaths runs where the fence's other statements were never evaluated.
// A const declared next to it reads as undefined at collection time and the
// owner sees a bare "X is not defined" from inside node_modules. The test lifts
// the generated function out of the file and runs it alone — with only the
// content layer stubbed — which is exactly the context Astro will give it.
func TestKitRouteStaticPathsIsSelfContained(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	// A route the site's own file answers: the catch-all has to step aside for it.
	writeKitFile(t, dir, "src/pages/pricing.astro", "---\n<p>pricing</p>\n")
	execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing"})

	route := readFileString(t, dir, "src/pages/[...route].astro")
	fn := staticPathsSource(t, route)

	harness := filepath.Join(t.TempDir(), "check.mjs")
	body := "const getCollection = async () => ([\n" +
		"  { id: 'home' }, { id: 'index' }, { id: 'about' },\n" +
		"  { id: 'blog/hello' }, { id: 'pricing' },\n" +
		"]);\n" +
		strings.Replace(fn, "export async function", "async function", 1) + "\n" +
		"const paths = await getStaticPaths();\n" +
		"console.log(JSON.stringify(paths.map((p) => p.params.route)));\n"
	if err := os.WriteFile(harness, []byte(body), 0o600); err != nil {
		t.Fatalf("write the harness: %v", err)
	}
	out, err := exec.Command(node, harness).CombinedOutput()
	if err != nil {
		t.Fatalf("the generated getStaticPaths does not run on its own: %v\n%s\n--- source ---\n%s",
			err, out, body)
	}
	got := strings.TrimSpace(string(out))
	// 'home'/'index' belong to src/pages/index.astro and are dropped by the id
	// rule, 'pricing' is dropped because the owner's file answers /pricing — the
	// shadow test compares routeOf(id) against the baked set even though the
	// param carries the id, which is what a rest parameter needs.
	want := `["about","blog/hello"]`
	if got != want {
		t.Errorf("routes = %s, want %s", got, want)
	}
}

// staticPathsSource extracts the generated export async function
// getStaticPaths(...) { ... } verbatim, brace-matched, from a route file.
func staticPathsSource(t *testing.T, route string) string {
	t.Helper()
	at := strings.Index(route, "export async function getStaticPaths()")
	if at < 0 {
		t.Fatalf("the route file lost its getStaticPaths export:\n%s", route)
	}
	body := route[at:]
	open := strings.Index(body, "{")
	if open < 0 {
		t.Fatalf("getStaticPaths has no body:\n%s", body)
	}
	depth := 0
	for i := open; i < len(body); i++ {
		switch body[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return body[:i+1]
			}
		}
	}
	t.Fatalf("getStaticPaths is not brace-balanced:\n%s", body)
	return ""
}
