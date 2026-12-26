package sitesvc

// The image library's scripts run inside a site environment against a
// public/images tree the studio did not lay out, so — like the pages and the kit
// scripts — these execute the real embedded bytes with the real node and skip when
// node is absent. What they own: the two tiers (public/images and
// public/images/pages/<page>/), each folder's own .metadata.json, the URL a
// listing reports for each tier, and the refusals a bad name or a bad page earns.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// imagesScripts writes every embedded image script into a temp dir and
// syntax-checks it, so each test runs exactly the bytes the product ships.
func imagesScripts(t *testing.T) (node string, files map[string]string) {
	t.Helper()
	node = nodeBin(t)
	dir := t.TempDir()
	files = map[string]string{}
	for name, body := range map[string]string{
		"images-list.mjs":    imagesListScript,
		"images-write.mjs":   imagesWriteScript,
		"images-meta.mjs":    imagesMetaScript,
		"images-delete.mjs":  imagesDeleteScript,
		"images-content.mjs": imagesContentScript,
	} {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if out, err := exec.Command(node, "--check", file).CombinedOutput(); err != nil {
			t.Fatalf("%s does not parse: %v\n%s", name, err, out)
		}
		files[name] = file
	}
	return node, files
}

// execImagesScriptIn runs one script with dir as the working directory and
// returns its last stdout line with the exit code — a refused run still answers
// on stdout.
func execImagesScriptIn(t *testing.T, node, script, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(node, append([]string{script}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("run %s: %v\n%s", filepath.Base(script), err, out)
		}
		code = ee.ExitCode()
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return lines[len(lines)-1], code
}

// stageImageBytes writes the staging file images-write.mjs decodes. The path is
// fixed by the script (the service uploads into the environment's /tmp), so a
// host without a writable /tmp skips rather than fails.
func stageImageBytes(t *testing.T, raw []byte) {
	t.Helper()
	const staging = "/tmp/paca-image-upload.b64"
	if err := os.WriteFile(staging, []byte(base64.StdEncoding.EncodeToString(raw)), 0o600); err != nil {
		t.Skipf("the write script stages through /tmp: %v", err)
	}
}

// imagesListReport decodes images-list.mjs' answer.
type imagesListReport struct {
	Images []struct {
		Name string `json:"name"`
		Page string `json:"page"`
		URL  string `json:"url"`
		Size int64  `json:"size"`
		Alt  string `json:"alt"`
	} `json:"images"`
}

// imageByName finds one listed picture.
func (r imagesListReport) imageByName(name string) (string, string, string) {
	for _, img := range r.Images {
		if img.Name == name {
			return img.Page, img.URL, img.Alt
		}
	}
	return "", "", ""
}

// libraryScaffold is the smallest tree the library scripts see: two root
// pictures with their metadata, one page folder with its own metadata, and the
// noise a real workspace carries — a hidden file, a stray directory, a folder
// whose name the API could never answer for.
func libraryScaffold(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeKitFile(t, dir, "public/images/hero.jpg", "root-bytes")
	writeKitFile(t, dir, "public/images/.metadata.json", `{
  "hero.jpg": {"alt": "Hero", "focalPoint": {"x": 50, "y": 30}}
}
`)
	writeKitFile(t, dir, "public/images/pages/about/one.png", "about-bytes")
	writeKitFile(t, dir, "public/images/pages/about/.metadata.json", `{
  "one.png": {"alt": "Team", "crop": {"x": 0, "y": 0, "width": 50, "height": 50}}
}
`)
	writeKitFile(t, dir, "public/images/pages/home/two.png", "home-bytes")
	// Unreachable through the API, so unlisted.
	writeKitFile(t, dir, "public/images/pages/Bad Name/three.png", "junk")
	// Not a page folder: the library never walks a directory of its own.
	writeKitFile(t, dir, "public/images/og/four.png", "junk")
	writeKitFile(t, dir, "public/images/.hidden.png", "junk")
	return dir
}

func TestImagesListScriptWalksBothTiers(t *testing.T) {
	node, files := imagesScripts(t)
	dir := libraryScaffold(t)

	line, code := execImagesScriptIn(t, node, files["images-list.mjs"], dir)
	if code != 0 {
		t.Fatalf("listing failed: %s", line)
	}
	var report imagesListReport
	if err := json.Unmarshal([]byte(line), &report); err != nil {
		t.Fatalf("report %q: %v", line, err)
	}
	// The root, the two page folders — and none of the noise.
	if len(report.Images) != 3 {
		t.Fatalf("expected the whole library, got %+v", report.Images)
	}
	if page, url, alt := report.imageByName("hero.jpg"); page != "" || url != "/images/hero.jpg" || alt != "Hero" {
		t.Errorf("root picture listed as %q/%q/%q", page, url, alt)
	}
	if page, url, alt := report.imageByName("one.png"); page != "about" || url != "/images/pages/about/one.png" || alt != "Team" {
		t.Errorf("page picture listed as %q/%q/%q", page, url, alt)
	}
	if page, url, _ := report.imageByName("two.png"); page != "home" || url != "/images/pages/home/two.png" {
		t.Errorf("a page folder without metadata listed as %q/%q", page, url)
	}
	for _, junk := range []string{"three.png", "four.png", ".hidden.png"} {
		if page, url, _ := report.imageByName(junk); page != "" || url != "" {
			t.Errorf("%s must not be listed", junk)
		}
	}
}

// The listing answers three ways: no argument walks everything (what the service
// asks for, because its cache holds the whole library), an empty page is the root
// alone, a slug is that folder alone.
func TestImagesListScriptPageFilter(t *testing.T) {
	node, files := imagesScripts(t)
	dir := libraryScaffold(t)

	line, code := execImagesScriptIn(t, node, files["images-list.mjs"], dir, "")
	if code != 0 {
		t.Fatalf("root listing failed: %s", line)
	}
	var root imagesListReport
	if err := json.Unmarshal([]byte(line), &root); err != nil {
		t.Fatalf("report %q: %v", line, err)
	}
	if len(root.Images) != 1 || root.Images[0].Name != "hero.jpg" {
		t.Fatalf("an empty page must list the root alone, got %+v", root.Images)
	}

	line, code = execImagesScriptIn(t, node, files["images-list.mjs"], dir, "about")
	if code != 0 {
		t.Fatalf("page listing failed: %s", line)
	}
	about := imagesListReport{}
	if err := json.Unmarshal([]byte(line), &about); err != nil {
		t.Fatalf("report %q: %v", line, err)
	}
	if len(about.Images) != 1 || about.Images[0].Name != "one.png" {
		t.Fatalf("the page filter answered %+v", about.Images)
	}

	// A folder the naming rules refuse answers as an empty library rather than
	// reaching outside public/images.
	line, code = execImagesScriptIn(t, node, files["images-list.mjs"], dir, "../../etc")
	if code != 0 {
		t.Fatalf("a refused page must exit 0: %s", line)
	}
	escaped := imagesListReport{}
	if err := json.Unmarshal([]byte(line), &escaped); err != nil {
		t.Fatalf("report %q: %v", line, err)
	}
	if len(escaped.Images) != 0 {
		t.Fatalf("a bad page leaked entries: %+v", escaped.Images)
	}
}

func TestImagesWriteScriptLandsInThePageFolder(t *testing.T) {
	node, files := imagesScripts(t)
	dir := t.TempDir()

	stageImageBytes(t, []byte("picture"))
	line, code := execImagesScriptIn(t, node, files["images-write.mjs"], dir, "hero.png", "about")
	if code != 0 {
		t.Fatalf("write failed: %s", line)
	}
	if !strings.Contains(line, `"ok":true`) || !strings.Contains(line, `"page":"about"`) {
		t.Fatalf("unexpected write report: %s", line)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "public/images/pages/about/hero.png"))
	if err != nil || string(raw) != "picture" {
		t.Fatalf("the picture did not land in the page folder: %s, %v", raw, err)
	}
	// The root stays untouched — no stray file beside the page's own.
	if _, err := os.Stat(filepath.Join(dir, "public/images/hero.png")); !os.IsNotExist(err) {
		t.Fatalf("a page write also created a root file: %v", err)
	}
}

func TestImagesWriteScriptRootIsUnchangedBehaviour(t *testing.T) {
	node, files := imagesScripts(t)
	dir := t.TempDir()

	stageImageBytes(t, []byte("picture"))
	line, code := execImagesScriptIn(t, node, files["images-write.mjs"], dir, "hero.png", "")
	if code != 0 {
		t.Fatalf("root write failed: %s", line)
	}
	if _, err := os.Stat(filepath.Join(dir, "public/images/hero.png")); err != nil {
		t.Fatalf("an empty page must write the root: %v", err)
	}
}

func TestImagesWriteScriptRefusesBadArguments(t *testing.T) {
	node, files := imagesScripts(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"traversal", []string{"../escape.png", ""}, "bad-name"},
		{"nested name", []string{"a/b.png", ""}, "bad-name"},
		{"page traversal", []string{"hero.png", "../../etc"}, "bad-page"},
		{"page case", []string{"hero.png", "About"}, "bad-page"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			stageImageBytes(t, []byte("picture"))
			line, code := execImagesScriptIn(t, node, files["images-write.mjs"], dir, c.args...)
			if code == 0 || !strings.Contains(line, c.want) {
				t.Fatalf("expected %q, got exit %d: %s", c.want, code, line)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Fatalf("a refused write created files: %v", entries)
			}
		})
	}
}

func TestImagesMetaScriptUsesTheFolderMetadata(t *testing.T) {
	node, files := imagesScripts(t)
	dir := libraryScaffold(t)

	patch := base64.StdEncoding.EncodeToString([]byte(`{"alt":"New team","crop":null}`))
	line, code := execImagesScriptIn(t, node, files["images-meta.mjs"], dir, "one.png", "about", patch)
	if code != 0 {
		t.Fatalf("metadata failed: %s", line)
	}
	var report struct {
		OK    bool   `json:"ok"`
		Page  string `json:"page"`
		Entry *struct {
			Alt string `json:"alt"`
		} `json:"entry"`
	}
	if err := json.Unmarshal([]byte(line), &report); err != nil {
		t.Fatalf("report %q: %v", line, err)
	}
	if !report.OK || report.Page != "about" || report.Entry == nil || report.Entry.Alt != "New team" {
		t.Fatalf("unexpected metadata report: %s", line)
	}

	// The page folder's own metadata changed; the root's did not.
	body, err := os.ReadFile(filepath.Join(dir, "public/images/pages/about/.metadata.json"))
	if err != nil || !strings.Contains(string(body), "New team") {
		t.Fatalf("the page metadata was not rewritten: %s, %v", body, err)
	}
	// The seed's other key survives: the patch only dropped the crop.
	if strings.Contains(string(body), "crop") {
		t.Fatalf("the crop should have been dropped, the rest kept: %s", body)
	}
	if !strings.Contains(string(body), "one.png") {
		t.Fatalf("the entry's other keys should have been kept: %s", body)
	}
	rootBody, err := os.ReadFile(filepath.Join(dir, "public/images/.metadata.json"))
	if err != nil || !strings.Contains(string(rootBody), "Hero") {
		t.Fatalf("the root metadata must survive a page edit: %s, %v", rootBody, err)
	}
}

// A picture's name is only unique inside its folder: the same name in the root is
// a different file, and a page's delete must not reach it.
func TestImagesMetaAndDeleteKeepTheTwoTiersApart(t *testing.T) {
	node, files := imagesScripts(t)
	dir := libraryScaffold(t)
	writeKitFile(t, dir, "public/images/one.png", "root-copy")
	writeKitFile(t, dir, "public/images/.other.json", "{}\n")

	patch := base64.StdEncoding.EncodeToString([]byte(`{"alt":"Only the page"}`))
	if line, code := execImagesScriptIn(t, node, files["images-meta.mjs"], dir, "one.png", "about", patch); code != 0 {
		t.Fatalf("metadata failed: %s", line)
	}
	line, code := execImagesScriptIn(t, node, files["images-delete.mjs"], dir, "one.png", "about")
	if code != 0 {
		t.Fatalf("delete failed: %s", line)
	}
	if _, err := os.Stat(filepath.Join(dir, "public/images/pages/about/one.png")); !os.IsNotExist(err) {
		t.Fatalf("the page picture survived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "public/images/one.png")); err != nil {
		t.Fatalf("the root picture of the same name was removed: %v", err)
	}
	// Its metadata entry went with it.
	body, err := os.ReadFile(filepath.Join(dir, "public/images/pages/about/.metadata.json"))
	if err != nil || strings.Contains(string(body), "one.png") {
		t.Fatalf("the deleted picture kept its metadata: %s, %v", body, err)
	}

	// A page whose folder does not exist answers as not-found, never as a
	// creation.
	if line, code := execImagesScriptIn(t, node, files["images-delete.mjs"], dir, "one.png", "elsewhere"); code == 0 || !strings.Contains(line, "not-found") {
		t.Fatalf("expected not-found for a folder without the file, got exit %d: %s", code, line)
	}
}

func TestImagesContentScriptReadsThePageFolder(t *testing.T) {
	node, files := imagesScripts(t)
	dir := libraryScaffold(t)
	writeKitFile(t, dir, "public/images/two.png", "root-copy")

	line, code := execImagesScriptIn(t, node, files["images-content.mjs"], dir, "two.png", "home")
	if code != 0 {
		t.Fatalf("content failed: %s", line)
	}
	var report struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal([]byte(line), &report); err != nil {
		t.Fatalf("report %q: %v", line, err)
	}
	// "home-bytes" — the page's file, not the root's same-named one.
	if got, want := decodeOrEmpty(t, report.Content), "home-bytes"; got != want {
		t.Fatalf("content = %q, want %q", got, want)
	}

	// The same name in the root is a different file, so reading it empty-handed
	// must not reach into the page's folder.
	line, code = execImagesScriptIn(t, node, files["images-content.mjs"], dir, "two.png", "")
	if code != 0 {
		t.Fatalf("root content failed: %s", line)
	}
	root := struct {
		Content string `json:"content"`
	}{}
	if err := json.Unmarshal([]byte(line), &root); err != nil {
		t.Fatalf("report %q: %v", line, err)
	}
	if got, want := decodeOrEmpty(t, root.Content), "root-copy"; got != want {
		t.Fatalf("root content = %q, want %q", got, want)
	}
	if line, code := execImagesScriptIn(t, node, files["images-content.mjs"], dir, "hero.jpg", "../etc"); code == 0 || !strings.Contains(line, "bad-page") {
		t.Fatalf("expected bad-page, got exit %d: %s", code, line)
	}
}

func decodeOrEmpty(t *testing.T, b64 string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("decode content: %v", err)
	}
	return string(raw)
}
