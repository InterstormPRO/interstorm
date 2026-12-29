package sitesvc

// The embedded brand.mjs executes inside the site environment against the
// owner's Astro tree. These tests run the real script with the real node (when
// installed) to pin the favicon contract: an uploaded icon replaces the
// starter's own <link rel*=icon> links while remembering the original href,
// and removing the favicon puts those links back.

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// brandScriptFile writes the embedded brand.mjs next to a temp dir and
// syntax-checks it, so the tests run exactly the bytes the product ships.
func brandScriptFile(t *testing.T, node string) string {
	t.Helper()
	script, ok := contentScriptFiles()["brand.mjs"]
	if !ok {
		t.Fatal("brand.mjs is not registered")
	}
	file := filepath.Join(t.TempDir(), "brand.mjs")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatalf("write brand.mjs: %v", err)
	}
	if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
		t.Fatalf("brand.mjs does not parse: %v\n%s", err, out)
	}
	return file
}

// runBrandScript executes brand.mjs against a project dir and decodes its
// report.
func runBrandScript(t *testing.T, node, script, dir string, in brandingScriptInput) brandingReport {
	t.Helper()
	payload, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	cmd := exec.Command(node, script, base64.StdEncoding.EncodeToString(payload))
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("brand.mjs failed: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var report brandingReport
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &report); err != nil {
		t.Fatalf("report %q: %v", out, err)
	}
	if !report.OK {
		t.Fatalf("brand.mjs reported failure: %s", out)
	}
	return report
}

// stageBrandFavicon writes the favicon's base64 staging file where brand.mjs
// reads it (the service uploads the same scratch file before exec).
func stageBrandFavicon(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join("/tmp", siteFaviconStagingName)
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString([]byte(content))), 0o600); err != nil {
		t.Fatalf("stage favicon: %v", err)
	}
	return path
}

func TestBrandScriptRewritesAndRestoresIconLinks(t *testing.T) {
	node := nodeBin(t)
	script := brandScriptFile(t, node)
	dir := t.TempDir()
	writeKitFile(t, dir, "public/favicon.svg", "<svg/>")
	writeKitFile(t, dir, "src/layouts/Base.astro", `---
const title = 'Home';
---
<html>
  <head>
    <meta charset="utf-8" />
    <link rel="icon" href="/favicon.svg" type="image/svg+xml" />
    <link rel="apple-touch-icon" href="/apple.png" />
  </head>
  <body><slot /></body>
</html>
`)

	ext := ".png"
	staging := stageBrandFavicon(t, "<svg-new/>")
	defer os.Remove(staging)

	report := runBrandScript(t, node, script, dir, brandingScriptInput{Favicon: &ext})
	if report.Favicon != "written" {
		t.Fatalf("favicon state = %q, want written", report.Favicon)
	}
	body := readFileString(t, dir, "src/layouts/Base.astro")
	for _, needle := range []string{
		`href="/paca-favicon.png"`,
		`data-paca-orig="/favicon.svg"`,
		`data-paca-orig="/apple.png"`,
	} {
		if !strings.Contains(body, needle) {
			t.Errorf("rewritten astro lost %s:\n%s", needle, body)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "public", "paca-favicon.png")); err != nil {
		t.Errorf("uploaded favicon was not copied into public/: %v", err)
	}

	// A second pass with the same icon must change nothing.
	staging = stageBrandFavicon(t, "<svg-new/>")
	report = runBrandScript(t, node, script, dir, brandingScriptInput{Favicon: &ext})
	if report.Favicon != "written" {
		t.Fatalf("second pass favicon state = %q, want written", report.Favicon)
	}
	again := readFileString(t, dir, "src/layouts/Base.astro")
	if again != body {
		t.Errorf("second pass changed the page:\nfirst:\n%s\nsecond:\n%s", body, again)
	}

	// Removing the favicon restores the owner's original links and drops the
	// product's copy from public/.
	report = runBrandScript(t, node, script, dir, brandingScriptInput{})
	if report.Favicon != "removed" {
		t.Fatalf("removal favicon state = %q, want removed", report.Favicon)
	}
	restored := readFileString(t, dir, "src/layouts/Base.astro")
	for _, needle := range []string{
		`href="/favicon.svg"`,
		`href="/apple.png"`,
	} {
		if !strings.Contains(restored, needle) {
			t.Errorf("restored astro lost %s:\n%s", needle, restored)
		}
	}
	for _, gone := range []string{"paca-favicon", "data-paca-orig"} {
		if strings.Contains(restored, gone) {
			t.Errorf("restored astro still carries %s:\n%s", gone, restored)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "public", "paca-favicon.png")); !os.IsNotExist(err) {
		t.Errorf("paca-favicon.png survived the removal: %v", err)
	}

	// Removing again is a no-op.
	report = runBrandScript(t, node, script, dir, brandingScriptInput{})
	if report.Favicon != "removed" {
		t.Fatalf("second removal favicon state = %q, want removed", report.Favicon)
	}
	if final := readFileString(t, dir, "src/layouts/Base.astro"); final != restored {
		t.Errorf("second removal changed the page:\nfirst:\n%s\nsecond:\n%s", restored, final)
	}
}

func TestKitScriptHeadFallsBackToPublicFaviconAndTypesThem(t *testing.T) {
	node := nodeBin(t)
	script := kitScriptFile(t, node)
	dir := scaffoldKit(t)
	writeKitFile(t, dir, "src/content.config.ts", "export const collections = {\n};\n")
	execKit(t, node, script, dir, kitScriptInput{SiteName: "Landing"})

	head := readFileString(t, dir, "src/paca-kit/SiteHead.astro")
	for _, needle := range []string{
		"publicFile('paca-favicon') || publicFile('favicon.')",
		"image/png",
		"image/svg+xml",
		"image/x-icon",
		"image/webp",
		"type={iconType}",
	} {
		if !strings.Contains(head, needle) {
			t.Errorf("SiteHead.astro lost %s:", needle)
		}
	}
}
