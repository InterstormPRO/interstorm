package sitesvc

// The typography pipeline: reading faces out of uploaded packages (single files
// and .zip archives), storing them under the site's own prefix, resolving the
// saved set into brand.mjs's plan, the open-font catalog search and the Google
// import. Outbound HTTP goes through the same fake the favicon download tests
// use, routed by URL so css2 and the gstatic files answer from one seam.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// -------------------------------------------------------------------------
// Font fixtures
// -------------------------------------------------------------------------

// woff2Body/fontBody produce bytes whose signature matches the extension.
func woff2Body(n int) []byte {
	return append([]byte("wOF2"), bytes.Repeat([]byte{0xAB}, n)...)
}

func ttfBody(n int) []byte {
	return append([]byte{0x00, 0x01, 0x00, 0x00}, bytes.Repeat([]byte{0xCD}, n)...)
}

// zipEntry is one archive member: a path and its bytes.
type zipEntry struct {
	name string
	body []byte
}

// buildFontZip packs entries into an in-memory archive.
func buildFontZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("zip create %q: %v", e.name, err)
		}
		if _, err := w.Write(e.body); err != nil {
			t.Fatalf("zip write %q: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// b64 is the transport shape the upload input expects.
func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// fontStoredFont builds a family the domain validates, for tests that need a
// collection without running the upload path.
func fontStoredFont(name string, fileNames ...string) sitedom.FontFamily {
	fam := sitedom.FontFamily{ID: uuid.New(), Name: name, Source: sitedom.FontSourceUpload}
	for _, n := range fileNames {
		fam.Files = append(fam.Files, sitedom.FontFile{
			Key: "sites/x/fonts/" + n, Name: n, MIME: "font/woff2", Size: 128, Weight: 400, Style: "normal",
		})
	}
	return fam
}

// fakeFontHTTP routes outbound calls by URL substring, in order, and logs them
// — the catalog dump, the css2 answer and the gstatic files all come from here.
type fakeFontHTTP struct {
	routes []fakeFontHTTPRoute
	calls  []fakeFontHTTPCall
}

type fakeFontHTTPRoute struct {
	needle string
	status int
	body   string
}

type fakeFontHTTPCall struct {
	url string
	ua  string
}

func (f *fakeFontHTTP) Do(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	f.calls = append(f.calls, fakeFontHTTPCall{url: u, ua: req.Header.Get("User-Agent")})
	for _, r := range f.routes {
		if !strings.Contains(u, r.needle) {
			continue
		}
		return &http.Response{
			StatusCode: r.status,
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader(r.body)),
		}, nil
	}
	return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("not found"))}, nil
}

// resetFontCatalog clears the process-wide catalog cache: every test starts
// from "never fetched" and leaves no residue for the next one.
func resetFontCatalog(t *testing.T) {
	t.Helper()
	catalogCache.mu.Lock()
	catalogCache.at = time.Time{}
	catalogCache.families = nil
	catalogCache.mu.Unlock()
	t.Cleanup(func() {
		catalogCache.mu.Lock()
		catalogCache.at = time.Time{}
		catalogCache.families = nil
		catalogCache.mu.Unlock()
	})
}

// -------------------------------------------------------------------------
// Name parsing
// -------------------------------------------------------------------------

func TestParseFontFaceName(t *testing.T) {
	cases := []struct {
		base   string
		family string
		weight int
		style  string
	}{
		{"Inter", "Inter", 400, "normal"},
		{"Inter-Bold", "Inter", 700, "normal"},
		{"Inter-BoldItalic", "Inter", 700, "italic"},
		{"Inter_Italic", "Inter", 400, "italic"},
		{"Inter-Oblique", "Inter", 400, "italic"},
		{"Roboto Thin", "Roboto", 100, "normal"},
		{"Roboto-ThinItalic", "Roboto", 100, "italic"},
		{"Roboto Light", "Roboto", 300, "normal"},
		{"Roboto Medium", "Roboto", 500, "normal"},
		{"Roboto SemiBold", "Roboto", 600, "normal"},
		{"Roboto Demibold", "Roboto", 600, "normal"},
		{"Roboto ExtraBold", "Roboto", 800, "normal"},
		{"Roboto UltraBold", "Roboto", 800, "normal"},
		{"Roboto ExtraLight", "Roboto", 200, "normal"},
		{"Roboto Black", "Roboto", 900, "normal"},
		{"Roboto Heavy", "Roboto", 900, "normal"},
		{"Roboto Roman", "Roboto", 400, "normal"},
		{"Inter-SemiBoldItalic", "Inter", 600, "italic"},
		{"Inter-BoldOblique", "Inter", 700, "italic"},
		{"Inter-400italic", "Inter", 400, "italic"},
		{"RobotoItalic", "RobotoItalic", 400, "normal"},   // a name part, not a face token
		{"Source Sans 3", "Source Sans 3", 400, "normal"}, // a version digit stays
		{"MyFont-300", "MyFont", 300, "normal"},
		{"MyFont-450", "MyFont", 450, "normal"},     // the band is the CSS one, 50s included
		{"MyFont-050", "MyFont 050", 400, "normal"}, // below 100 it is a name part
		{"PlayfairDisplay-Bold", "PlayfairDisplay", 700, "normal"},
		{"Текст-Bold", "", 700, "normal"}, // a non-ASCII part drops out; the caller falls back
		{"", "", 400, "normal"},
	}
	for _, tc := range cases {
		family, weight, style := parseFontFaceName(tc.base)
		if family != tc.family || weight != tc.weight || style != tc.style {
			t.Errorf("parseFontFaceName(%q) = %q/%d/%q, want %q/%d/%q",
				tc.base, family, weight, style, tc.family, tc.weight, tc.style)
		}
	}
}

func TestSanitizeFontName(t *testing.T) {
	cases := []struct{ raw, fallback, want string }{
		{"  Inter  ", "Font", "Inter"},
		{"Inter   Semi  Bold", "Font", "Inter Semi Bold"},
		{`Roboto"Bold`, "Font", "Roboto Bold"}, // the quote becomes a space
		{"../etc/passwd", "Font", "Font"},      // a name that cannot start safely falls back
		{".Hidden", "Font", "Font"},            // ditto for a leading dot
		{"", "Fallback", "Fallback"},
		{"!!!", "Fallback", "Fallback"},
		{"Шрифт", "Fallback", "Fallback"}, // non-ASCII falls back, never rejects
		{strings.Repeat("A", 200), "Font", strings.Repeat("A", 64)},
	}
	for _, tc := range cases {
		if got := sanitizeFontName(tc.raw, tc.fallback); got != tc.want {
			t.Errorf("sanitizeFontName(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestFontSignatureOK(t *testing.T) {
	if !fontSignatureOK(".woff2", woff2Body(4)) {
		t.Error("a woff2 signature was refused")
	}
	if !fontSignatureOK(".woff", append([]byte("wOFF"), 1, 2, 3)) {
		t.Error("a woff signature was refused")
	}
	if !fontSignatureOK(".ttf", ttfBody(4)) || !fontSignatureOK(".ttf", append([]byte("true"), 1, 2, 3)) {
		t.Error("a ttf signature was refused")
	}
	if !fontSignatureOK(".otf", append([]byte("OTTO"), 1, 2, 3)) {
		t.Error("an otf signature was refused")
	}
	if fontSignatureOK(".woff2", []byte("wOFF")) || fontSignatureOK(".ttf", []byte("GIF8")) ||
		fontSignatureOK(".ttf", []byte{0x00, 0x01}) || fontSignatureOK(".exe", ttfBody(4)) {
		t.Error("a non-matching body was accepted")
	}
}

// -------------------------------------------------------------------------
// extractFontFaces
// -------------------------------------------------------------------------

func TestExtractFontFacesSingleFiles(t *testing.T) {
	faces, err := extractFontFaces("Inter-Bold.woff2", woff2Body(64))
	if err != nil {
		t.Fatalf("extractFontFaces: %v", err)
	}
	if len(faces) != 1 || faces[0].Family != "Inter" || faces[0].Weight != 700 ||
		faces[0].Style != "normal" || faces[0].Ext != ".woff2" {
		t.Fatalf("faces = %+v, want the Inter 700 face", faces[0])
	}
	// The extension is case-insensitive and the family falls back when the
	// name says nothing usable.
	faces, err = extractFontFaces("!!!.TTF", ttfBody(16))
	if err != nil {
		t.Fatalf("extractFontFaces(!!!.TTF): %v", err)
	}
	if faces[0].Family != "Font" || faces[0].Ext != ".ttf" {
		t.Errorf("face = %+v, want the fallback family and a lowercase ext", faces[0])
	}
	// A cyrillic file name is not rejected — it loses the name and keeps the
	// face, under the fallback the caller can still render.
	faces, err = extractFontFaces("Текст-Bold.ttf", ttfBody(16))
	if err != nil {
		t.Fatalf("extractFontFaces(Текст-Bold.ttf): %v", err)
	}
	if faces[0].Family != "Font" || faces[0].Weight != 700 {
		t.Errorf("face = %+v, want the fallback family at weight 700", faces[0])
	}
}

func TestExtractFontFacesRefusesNonFonts(t *testing.T) {
	if _, err := extractFontFaces("Inter.woff2", nil); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Errorf("empty body err = %v, want ErrSiteFontInvalid", err)
	}
	if _, err := extractFontFaces("notes.txt", []byte("hello")); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Errorf("txt err = %v, want ErrSiteFontInvalid", err)
	}
	if _, err := extractFontFaces("Inter.eot", []byte("EH")); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Errorf("eot err = %v, want ErrSiteFontInvalid", err)
	}
	if _, err := extractFontFaces("Inter.woff2", []byte("wOFF wrong")); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Errorf("bad signature err = %v, want ErrSiteFontInvalid", err)
	}
	if _, err := extractFontFaces("Inter.woff2", woff2Body(sitedom.MaxSiteFontBytes)); !errors.Is(err, sitedom.ErrSiteFontTooLarge) {
		t.Errorf("oversize err = %v, want ErrSiteFontTooLarge", err)
	}
}

func TestExtractFontFacesFromZip(t *testing.T) {
	entries := []zipEntry{
		{name: "Inter/Inter-Bold.ttf", body: ttfBody(32)},
		{name: "Inter/Inter-BoldItalic.ttf", body: ttfBody(32)},
		{name: "fonts/Roboto-Regular.woff2", body: woff2Body(32)}, // a generic folder names no family
		{name: "readme.txt", body: []byte("license")},             // not a font
		{name: "evil/../../../etc/passwd.woff2", body: woff2Body(8)},
		{name: "/absolute/Roboto.woff2", body: woff2Body(8)},
		{name: "Inter/mislabeled.woff2", body: []byte("GIF89aaaaa")}, // skipped, the pack still ships
	}
	faces, err := extractFontFacesFromZip("package.zip", buildFontZip(t, entries))
	if err != nil {
		t.Fatalf("extractFontFacesFromZip: %v", err)
	}
	if len(faces) != 3 {
		t.Fatalf("faces = %+v, want the three real font files", faces)
	}
	byName := map[string]string{}
	for _, f := range faces {
		byName[f.Family+":"+f.Style] = f.Family
	}
	if _, ok := byName["Inter:italic"]; !ok {
		t.Error("the folder-named family with an italic face was lost")
	}
	if _, ok := byName["Roboto:normal"]; !ok {
		t.Errorf("fonts/Roboto-Regular.woff2 should be family Roboto, got %+v", faces)
	}
	for _, f := range faces {
		if strings.Contains(f.Family, "..") || strings.Contains(f.Family, "/") {
			t.Errorf("a traversal entry reached the faces: %+v", f)
		}
		if !fontSignatureOK(f.Ext, f.Bytes) {
			t.Errorf("face %+v carries a body its extension denies", f)
		}
	}
}

func TestExtractFontFacesFromZipGuards(t *testing.T) {
	if _, err := extractFontFacesFromZip("pack.zip", buildFontZip(t, []zipEntry{{name: "readme.txt", body: []byte("x")}})); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Errorf("fontless archive err = %v, want ErrSiteFontInvalid", err)
	}
	if _, err := extractFontFacesFromZip("pack.zip", []byte("not a zip at all")); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Errorf("broken archive err = %v, want ErrSiteFontInvalid", err)
	}
	// A bomb: the declared uncompressed size is capped before anything opens.
	var bomb []zipEntry
	for i := 0; i < 9; i++ {
		bomb = append(bomb, zipEntry{name: "bomb/F" + string(rune('a'+i)) + ".ttf", body: bytes.Repeat([]byte{0}, 4<<20)})
	}
	if _, err := extractFontFacesFromZip("bomb.zip", buildFontZip(t, bomb)); !errors.Is(err, sitedom.ErrSiteFontTooLarge) {
		t.Errorf("zip bomb err = %v, want ErrSiteFontTooLarge", err)
	}
	// Too many entries.
	var many []zipEntry
	for i := 0; i < 201; i++ {
		many = append(many, zipEntry{name: "F" + uuid.NewString()[:8] + ".woff2", body: woff2Body(4)})
	}
	if _, err := extractFontFacesFromZip("many.zip", buildFontZip(t, many)); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Errorf("201 entries err = %v, want ErrSiteFontInvalid", err)
	}
}

// -------------------------------------------------------------------------
// UploadSiteFonts
// -------------------------------------------------------------------------

func TestUploadSiteFontsStoresAndMerges(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{"ok":true,"fonts":"none"}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)

	got, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteFontsInput{
		Files: []sitedom.SiteFontUploadFile{
			{Name: "Inter-Regular.woff2", ContentB64: b64(woff2Body(64))},
			{Name: "Inter-Bold.woff2", ContentB64: b64(woff2Body(64))},
			{Name: "Roboto.zip", ContentB64: b64(buildFontZip(t, []zipEntry{{name: "Roboto/Roboto-Medium.ttf", body: ttfBody(32)}}))},
		},
	})
	if err != nil {
		t.Fatalf("UploadSiteFonts: %v", err)
	}
	if len(got.Branding.Fonts.Families) != 2 {
		t.Fatalf("families = %+v, want Inter (two faces merged) and Roboto", got.Branding.Fonts.Families)
	}
	inter := got.Branding.Fonts.Families[0]
	if inter.Name != "Inter" || len(inter.Files) != 2 || inter.Source != sitedom.FontSourceUpload {
		t.Errorf("Inter family = %+v, want two upload faces", inter)
	}
	if inter.Files[0].Weight != 400 || inter.Files[1].Weight != 700 {
		t.Errorf("weights = %d/%d, want 400 then 700", inter.Files[0].Weight, inter.Files[1].Weight)
	}
	if got.Branding.Fonts.Body != "" || got.Branding.Fonts.Headings != "" || got.Branding.Fonts.Mono != "" {
		t.Errorf("slots = %+v, an upload must not pick a slot", got.Branding.Fonts)
	}
	if len(store.objs) != 3 {
		t.Fatalf("%d object(s) stored, want three faces", len(store.objs))
	}
	for _, fam := range got.Branding.Fonts.Families {
		for _, file := range fam.Files {
			obj, ok := store.objs[file.Key]
			if !ok {
				t.Errorf("object %q is missing", file.Key)
				continue
			}
			if !strings.HasPrefix(file.Key, "sites/"+site.ID.String()+"/fonts/") {
				t.Errorf("key %q is outside the site's prefix", file.Key)
			}
			if !fontSignatureOK(extOf(file.Name), obj.data) {
				t.Errorf("object %q holds bytes that are not %s", file.Key, file.Name)
			}
			if obj.contentType != sitedom.FontExtensions[extOf(file.Name)] {
				t.Errorf("object %q content type = %q, want the font mime", file.Key, obj.contentType)
			}
			if !strings.HasPrefix(file.Name, "paca-") {
				t.Errorf("stored name %q lacks the paca- ownership marker", file.Name)
			}
		}
	}
}

// extOf is a stored file name's lowercase extension.
func extOf(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return ""
	}
	return strings.ToLower(name[i:])
}

func TestUploadSiteFontsRefusesBadInput(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)

	cases := []struct {
		name string
		in   sitedom.UploadSiteFontsInput
		want error
	}{
		{"no files", sitedom.UploadSiteFontsInput{}, sitedom.ErrSiteFontInvalid},
		{"not base64", sitedom.UploadSiteFontsInput{Files: []sitedom.SiteFontUploadFile{{Name: "A.woff2", ContentB64: "!!!"}}}, sitedom.ErrSiteFontInvalid},
		{"not a font", sitedom.UploadSiteFontsInput{Files: []sitedom.SiteFontUploadFile{{Name: "notes.txt", ContentB64: b64([]byte("hi"))}}}, sitedom.ErrSiteFontInvalid},
		{"wrong signature", sitedom.UploadSiteFontsInput{Files: []sitedom.SiteFontUploadFile{{Name: "A.woff2", ContentB64: b64([]byte("GIF89a1234"))}}}, sitedom.ErrSiteFontInvalid},
		{"oversized", sitedom.UploadSiteFontsInput{Files: []sitedom.SiteFontUploadFile{{Name: "A.woff2", ContentB64: b64(woff2Body(sitedom.MaxSiteFontBytes))}}}, sitedom.ErrSiteFontTooLarge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, tc.in); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if len(store.objs) != 0 {
		t.Errorf("%d object(s) stored for rejected uploads", len(store.objs))
	}
}

func TestUploadSiteFontsRollsBackOnLimits(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)

	// The byte cap: the row already holds the whole allowance.
	site.Branding.Fonts = sitedom.SiteFonts{Families: []sitedom.FontFamily{
		{ID: uuid.New(), Name: "Full", Source: sitedom.FontSourceUpload, Files: []sitedom.FontFile{{
			Key: "sites/x/fonts/paca-full-00000000.woff2", Name: "paca-full-00000000.woff2",
			MIME: "font/woff2", Size: sitedom.MaxSiteFontsTotalBytes, Weight: 400, Style: "normal",
		}}},
	}}
	_, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteFontsInput{
		Files: []sitedom.SiteFontUploadFile{{Name: "New-Regular.woff2", ContentB64: b64(woff2Body(64))}},
	})
	if !errors.Is(err, sitedom.ErrSiteFontLimit) {
		t.Fatalf("byte cap err = %v, want ErrSiteFontLimit", err)
	}
	if len(store.objs) != 0 {
		t.Errorf("%d object(s) survived the rejected write", len(store.objs))
	}
	if len(site.Branding.Fonts.Families) != 1 {
		t.Errorf("families = %d, want the row untouched", len(site.Branding.Fonts.Families))
	}

	// The family cap.
	full := sitedom.SiteFonts{}
	for i := 0; i < sitedom.MaxSiteFontFamilies; i++ {
		full.Families = append(full.Families, fontStoredFont("F"+uuid.NewString()[:4], "paca-f.woff2"))
	}
	site.Branding.Fonts = full
	if _, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteFontsInput{
		Files: []sitedom.SiteFontUploadFile{{Name: "Another-Regular.woff2", ContentB64: b64(woff2Body(64))}},
	}); !errors.Is(err, sitedom.ErrSiteFontLimit) {
		t.Fatalf("family cap err = %v, want ErrSiteFontLimit", err)
	}
	if len(store.objs) != 0 {
		t.Errorf("%d object(s) survived the family cap", len(store.objs))
	}
}

func TestUploadSiteFontsWithoutStore(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, site := contentReadySite(t, envs)
	_, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteFontsInput{
		Files: []sitedom.SiteFontUploadFile{{Name: "A.woff2", ContentB64: b64(woff2Body(8))}},
	})
	if !errors.Is(err, sitedom.ErrSiteStorageUnavailable) {
		t.Fatalf("err = %v, want ErrSiteStorageUnavailable", err)
	}
}

// -------------------------------------------------------------------------
// The plan handed to brand.mjs
// -------------------------------------------------------------------------

func TestBuildFontsPlan(t *testing.T) {
	fam := fontStoredFont("My Sans", "paca-my-sans-11111111.woff2", "paca-my-sans-22222222.woff2")
	mono := fontStoredFont("My Mono", "paca-my-mono-33333333.woff2")
	mono.Files[0].Weight = 500
	mono.Files[0].Style = "italic"
	mono.Files[0].Ranges = "U+0400-045F"
	site := &sitedom.Site{Branding: sitedom.SiteBranding{Fonts: sitedom.SiteFonts{
		Body:     fam.ID.String(),
		Headings: "std:georgia",
		Mono:     mono.ID.String(),
		Families: []sitedom.FontFamily{fam, mono},
	}}}

	plan := buildFontsPlan(site)
	if plan == nil {
		t.Fatal("buildFontsPlan returned nil for a set with slots")
	}
	if plan.Body != `"My Sans", sans-serif` {
		t.Errorf("body = %q, want the quoted family with its generic fallback", plan.Body)
	}
	if plan.Headings != `Georgia, Cambria, "Times New Roman", Times, serif` {
		t.Errorf("headings = %q, want the georgia stack verbatim", plan.Headings)
	}
	if plan.Mono != `"My Mono", monospace` {
		t.Errorf("mono = %q, want the monospace fallback", plan.Mono)
	}
	if len(plan.Faces) != 3 {
		t.Fatalf("faces = %+v, want two My Sans plus one My Mono", plan.Faces)
	}
	for i, want := range []string{"paca-font-0.b64", "paca-font-1.b64", "paca-font-2.b64"} {
		if plan.Faces[i].Staged != want {
			t.Errorf("face %d staged as %q, want %q", i, plan.Faces[i].Staged, want)
		}
	}
	if plan.Faces[0].Family != "My Sans" || plan.Faces[0].File != "paca-my-sans-11111111.woff2" {
		t.Errorf("face 0 = %+v, want the family's own declaration", plan.Faces[0])
	}
	if plan.Faces[2].Weight != 500 || plan.Faces[2].Style != "italic" || plan.Faces[2].Ranges != "U+0400-045F" {
		t.Errorf("face 2 = %+v, want the italic 500 with its unicode-range", plan.Faces[2])
	}

	// A family used by two slots stages its faces once.
	shared := &sitedom.Site{Branding: sitedom.SiteBranding{Fonts: sitedom.SiteFonts{
		Body: fam.ID.String(), Headings: fam.ID.String(), Families: []sitedom.FontFamily{fam},
	}}}
	sharedPlan := buildFontsPlan(shared)
	if len(sharedPlan.Faces) != 2 {
		t.Errorf("shared family staged %d faces, want 2", len(sharedPlan.Faces))
	}
	if sharedPlan.Body != sharedPlan.Headings {
		t.Errorf("body %q / headings %q, want the same CSS", sharedPlan.Body, sharedPlan.Headings)
	}

	// No slot chosen: no plan, brand.mjs drops the section.
	if buildFontsPlan(&sitedom.Site{Branding: sitedom.SiteBranding{Fonts: sitedom.SiteFonts{
		Families: []sitedom.FontFamily{fam},
	}}}) != nil {
		t.Error("an unchosen collection produced a plan")
	}
	// A slot that names nothing resolves to empty rather than guessing.
	dangling := buildFontsPlan(&sitedom.Site{Branding: sitedom.SiteBranding{Fonts: sitedom.SiteFonts{
		Body: uuid.NewString(), Headings: "std:nope", Mono: "std:arial",
	}}})
	if dangling == nil || dangling.Body != "" || dangling.Headings != "" {
		t.Fatalf("dangling plan = %+v, want only the resolvable mono", dangling)
	}
	if !strings.HasPrefix(dangling.Mono, "Arial,") {
		t.Errorf("mono = %q, want the arial stack", dangling.Mono)
	}
}

func TestSetSiteBrandingFontsOnlyReachesTheWorkspace(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) {
		return `{"ok":true,"css":"written","theme":"none","favicon":"kept","fonts":"written","patched":1}`, 0, nil
	})
	svc, _, store, site := brandingSite(t, envs)

	uploaded, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteFontsInput{
		Files: []sitedom.SiteFontUploadFile{{Name: "Inter-Regular.woff2", ContentB64: b64(woff2Body(64))}},
	})
	if err != nil {
		t.Fatalf("UploadSiteFonts: %v", err)
	}
	famID := uploaded.Branding.Fonts.Families[0].ID
	faceKey := uploaded.Branding.Fonts.Families[0].Files[0].Key
	stored, ok := store.objs[faceKey]
	if !ok {
		t.Fatalf("object %q missing", faceKey)
	}

	// A save with no colors, no themes, no favicon — only a slot choice.
	res, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteBrandingInput{
		Branding: sitedom.SiteBranding{Fonts: sitedom.SiteFonts{Body: famID.String()}},
	})
	if err != nil {
		t.Fatalf("SetSiteBranding: %v", err)
	}
	if !res.Applied {
		t.Fatalf("result = %+v, want the fonts-only pass applied", res)
	}
	// The upload's own quiet pass runs the script too (with no plan — nothing
	// was chosen yet); the branding save is the second launch, and that one
	// must carry the resolved typography.
	var ran bool
	var plan *brandingFontsPlan
	for _, cmd := range envs.snapshot() {
		if !strings.Contains(cmd, "node "+contentScriptsDir+"/brand.mjs") {
			continue
		}
		ran = true
		if in := decodeBrandingPayload(t, cmd); in.Fonts != nil {
			plan = in.Fonts
		}
	}
	if !ran {
		t.Fatal("brand.mjs never ran for a fonts-only branding set")
	}
	if plan == nil {
		t.Fatal("no launch carried a font plan")
	}
	if plan.Body != `"Inter", sans-serif` {
		t.Errorf("plan body = %q, want the quoted family with its fallback", plan.Body)
	}
	if len(plan.Faces) != 1 || plan.Faces[0].Staged != "paca-font-0.b64" || plan.Faces[0].File == "" {
		t.Fatalf("plan faces = %+v, want the one staged face", plan.Faces)
	}
	// The face's bytes travel as base64 into /tmp beside the favicon's slot.
	var staged bool
	for _, c := range envs.copySnapshot() {
		if body64, ok := c.files["paca-font-0.b64"]; ok {
			staged = true
			decoded, err := base64.StdEncoding.DecodeString(string(body64))
			if err != nil || !bytes.Equal(decoded, stored.data) {
				t.Errorf("staged bytes = %q, want the stored face", decoded)
			}
		}
	}
	if !staged {
		t.Error("the font file was never staged into the workspace")
	}
}

func TestSetSiteBrandingKeepsTheRowFamilies(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{"ok":true}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)

	got, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteFontsInput{
		Files: []sitedom.SiteFontUploadFile{{Name: "Inter-Regular.woff2", ContentB64: b64(woff2Body(64))}},
	})
	if err != nil {
		t.Fatalf("UploadSiteFonts: %v", err)
	}
	famID := got.Branding.Fonts.Families[0].ID
	// The view the panel echoes back carries no storage keys, and a client may
	// send junk families: the save keeps the row's collection either way.
	res, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteBrandingInput{
		Branding: sitedom.SiteBranding{Fonts: sitedom.SiteFonts{
			Body:     famID.String(),
			Families: []sitedom.FontFamily{{ID: uuid.New(), Name: "Echoed!!", Source: "somewhere"}},
		}},
	})
	if err != nil {
		t.Fatalf("SetSiteBranding: %v", err)
	}
	if !res.Applied {
		t.Fatalf("result = %+v, want applied", res)
	}
	families := site.Branding.Fonts.Families
	if len(families) != 1 || families[0].ID != famID || families[0].Files[0].Key == "" {
		t.Fatalf("row families = %+v, want the uploaded family intact", families)
	}
	if len(store.objs) != 1 {
		t.Errorf("%d object(s) after the save, want the one face", len(store.objs))
	}
}

func TestSetSiteBrandingRejectsUnknownFamilySlot(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, _, site := brandingSite(t, envs)

	_, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteBrandingInput{
		Branding: sitedom.SiteBranding{Fonts: sitedom.SiteFonts{Headings: uuid.NewString()}},
	})
	if !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Fatalf("err = %v, want ErrSiteFontInvalid", err)
	}
	if site.Branding.Fonts.Headings != "" {
		t.Errorf("row slot = %q, want untouched", site.Branding.Fonts.Headings)
	}
}

func TestSetSiteBrandingFontsNeedTheStore(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, site := contentReadySite(t, envs) // no WithSiteFiles
	fam := fontStoredFont("Inter", "paca-inter-44444444.woff2")
	site.Branding.Fonts = sitedom.SiteFonts{Body: fam.ID.String(), Families: []sitedom.FontFamily{fam}}

	res, err := svc.SetSiteBranding(context.Background(), site.ProjectID, site.ID, sitedom.SetSiteBrandingInput{
		Branding: sitedom.SiteBranding{Fonts: site.Branding.Fonts},
	})
	if err != nil {
		t.Fatalf("SetSiteBranding: %v", err)
	}
	if res.Applied || res.Reason != sitedom.ReasonBrandingWorkspace {
		t.Fatalf("result = %+v, want workspace-failed", res)
	}
	if !strings.Contains(res.Detail, "storage") {
		t.Errorf("detail = %q, want the missing store named", res.Detail)
	}
}

func TestReadFontPlanBytes(t *testing.T) {
	ctx := context.Background()
	fam := fontStoredFont("Inter", "paca-inter-55555555.woff2")
	site := &sitedom.Site{Branding: sitedom.SiteBranding{Fonts: sitedom.SiteFonts{
		Body: fam.ID.String(), Families: []sitedom.FontFamily{fam},
	}}}
	plan := buildFontsPlan(site)
	if plan == nil {
		t.Fatal("buildFontsPlan returned nil")
	}

	// A face the collection no longer lists is refused: the stylesheet must
	// not declare an @font-face whose bytes are gone.
	orphan := &brandingFontsPlan{Body: plan.Body, Faces: []brandingFace{
		{Family: "Inter", File: "paca-gone-00000000.woff2", Staged: "paca-font-0.b64"},
	}}
	if _, err := readFontPlanBytes(ctx, newFakeSiteStore(), "site-files", site, orphan); !errors.Is(err, sitedom.ErrSiteFontNotFound) {
		t.Errorf("orphan err = %v, want ErrSiteFontNotFound", err)
	}
	// A listed face whose object vanished fails the same way.
	if _, err := readFontPlanBytes(ctx, newFakeSiteStore(), "site-files", site, plan); err == nil ||
		!strings.Contains(err.Error(), "read object") {
		t.Errorf("missing object err = %v, want the read failure", err)
	}
	// The bytes come back keyed by the staging name the plan announced.
	store := newFakeSiteStore()
	body := woff2Body(8)
	store.objs[fam.Files[0].Key] = fakeStoredObj{contentType: "font/woff2", data: body}
	got, err := readFontPlanBytes(ctx, store, "site-files", site, plan)
	if err != nil {
		t.Fatalf("readFontPlanBytes: %v", err)
	}
	if !bytes.Equal(got["paca-font-0.b64"], body) {
		t.Errorf("staged bytes = %q, want the stored face", got["paca-font-0.b64"])
	}
	// No store at all, faces pending: the apply fails rather than writing a
	// stylesheet that points at nothing.
	if _, err := readFontPlanBytes(ctx, nil, "", site, plan); !errors.Is(err, sitedom.ErrSiteStorageUnavailable) {
		t.Errorf("no store err = %v, want ErrSiteStorageUnavailable", err)
	}
	// A plan without faces needs no store.
	if got, err := readFontPlanBytes(ctx, nil, "", site, &brandingFontsPlan{Body: "Georgia, serif"}); err != nil || got != nil {
		t.Errorf("std-only plan = %+v/%v, want no bytes and no error", got, err)
	}
}

// -------------------------------------------------------------------------
// The open-font catalog
// -------------------------------------------------------------------------

func TestSearchSiteFonts(t *testing.T) {
	resetFontCatalog(t)
	var families []string
	for _, f := range []struct{ name, category, subsets string }{
		{"Roboto", "sans-serif", `"latin","cyrillic"`},
		{"Roboto Mono", "monospace", `"latin"`},
		{"A Roboto", "serif", `"latin"`},
		{"Inter", "sans-serif", `"latin","cyrillic"`},
		{"Шрифт", "sans-serif", `"cyrillic"`}, // unsanitizable: never offered
	} {
		families = append(families, `{"family":"`+f.name+`","category":"`+f.category+`","subsets":[`+f.subsets+`]}`)
	}
	body := `{"familyMetadataList":[` + strings.Join(families, ",") + `]}`
	httpFake := &fakeFontHTTP{routes: []fakeFontHTTPRoute{{needle: "fonts.google.com", status: 200, body: body}}}
	svc, _, _ := contentReadySite(t, brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil }))
	svc = svc.WithImportHTTP(httpFake)

	items, err := svc.SearchSiteFonts(context.Background(), " rob ")
	if err != nil {
		t.Fatalf("SearchSiteFonts: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("items = %+v, want the three Roboto hits", items)
	}
	if items[0].Family != "Roboto" || items[1].Family != "Roboto Mono" {
		t.Errorf("order = %q, %q, want prefix matches first", items[0].Family, items[1].Family)
	}
	if items[2].Family != "A Roboto" {
		t.Errorf("tail = %q, want the substring match last", items[2].Family)
	}
	if !strings.Contains(strings.Join(items[0].Subsets, ","), "cyrillic") {
		t.Errorf("subsets = %v, want cyrillic reported for the first hit", items[0].Subsets)
	}
	if strings.Contains(httpFake.calls[0].url, "rob") {
		t.Error("the query must not be sent upstream — the catalog is cached and filtered locally")
	}

	// The catalog is fetched once and cached for the next search.
	if _, err := svc.SearchSiteFonts(context.Background(), "inter"); err != nil {
		t.Fatalf("second search: %v", err)
	}
	if len(httpFake.calls) != 1 {
		t.Errorf("%d upstream call(s), want the cache to answer the second search", len(httpFake.calls))
	}
	// An empty query lists the catalog's head.
	head, err := svc.SearchSiteFonts(context.Background(), "")
	if err != nil || len(head) == 0 {
		t.Fatalf("empty query = %+v / %v, want the catalog head", head, err)
	}
	if head[0].Family != "Roboto" {
		t.Errorf("head[0] = %q, want the catalog's first family", head[0].Family)
	}
}

func TestSearchSiteFontsCapsResults(t *testing.T) {
	resetFontCatalog(t)
	var families []string
	for i := 0; i < 60; i++ {
		families = append(families, `{"family":"Cap`+uuid.NewString()[:6]+`","category":"sans-serif","subsets":["latin"]}`)
	}
	svc, _, _ := contentReadySite(t, brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil }))
	svc = svc.WithImportHTTP(&fakeFontHTTP{routes: []fakeFontHTTPRoute{
		{needle: "fonts.google.com", status: 200, body: `{"familyMetadataList":[` + strings.Join(families, ",") + `]}`},
	}})
	items, err := svc.SearchSiteFonts(context.Background(), "cap")
	if err != nil {
		t.Fatalf("SearchSiteFonts: %v", err)
	}
	if len(items) != sitedom.MaxSiteFontSearchResults {
		t.Fatalf("%d results, want the %d cap", len(items), sitedom.MaxSiteFontSearchResults)
	}
}

func TestSearchSiteFontsReportsUpstreamFailures(t *testing.T) {
	cases := []struct {
		name  string
		route fakeFontHTTPRoute
	}{
		{"500", fakeFontHTTPRoute{needle: "fonts.google.com", status: 500, body: "oops"}},
		{"garbage", fakeFontHTTPRoute{needle: "fonts.google.com", status: 200, body: "<html>"}},
		{"empty list", fakeFontHTTPRoute{needle: "fonts.google.com", status: 200, body: `{"familyMetadataList":[]}`}},
		{"no route", fakeFontHTTPRoute{needle: "never-matches", status: 200, body: ""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetFontCatalog(t)
			svc, _, _ := contentReadySite(t, brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil }))
			svc = svc.WithImportHTTP(&fakeFontHTTP{routes: []fakeFontHTTPRoute{tc.route}})
			if _, err := svc.SearchSiteFonts(context.Background(), "inter"); !errors.Is(err, sitedom.ErrSiteFontSearchFailed) {
				t.Errorf("err = %v, want ErrSiteFontSearchFailed", err)
			}
		})
	}
}

// -------------------------------------------------------------------------
// AddGoogleFont
// -------------------------------------------------------------------------

// googleCSSFixture is a css2 answer: the same weight in three subsets plus an
// italic, from which only latin and cyrillic may be kept.
const googleCSSFixture = `/* cyrillic */
@font-face { font-family: 'Inter'; font-style: normal; font-weight: 400; src: url(https://fonts.gstatic.com/s/inter/v13/cy-400.woff2) format('woff2'); unicode-range: U+0301,U+0400-045F; }
/* greek */
@font-face { font-family: 'Inter'; font-style: normal; font-weight: 400; src: url(https://fonts.gstatic.com/s/inter/v13/gr-400.woff2) format('woff2'); }
/* latin */
@font-face { font-family: 'Inter'; font-style: normal; font-weight: 400; src: url(https://fonts.gstatic.com/s/inter/v13/la-400.woff2) format('woff2'); unicode-range: U+0000-00FF; }
/* latin */
@font-face { font-family: 'Inter'; font-style: italic; font-weight: 400; src: url(https://fonts.gstatic.com/s/inter/v13/la-400i.woff2) format('woff2'); }
/* cyrillic */
@font-face { font-family: 'Inter'; font-style: normal; font-weight: 400; src: url(https://evil.example.com/x.woff2) format('woff2'); }
/* latin */
@font-face { font-family: 'Inter'; font-style: normal; font-weight: 400; src: url(https://fonts.gstatic.com/s/inter/v13/la-400.woff2) format('woff2'); }`

func googleFontHTTP() *fakeFontHTTP {
	return &fakeFontHTTP{routes: []fakeFontHTTPRoute{
		{needle: "fonts.googleapis.com/css2", status: 200, body: googleCSSFixture},
		{needle: "fonts.gstatic.com", status: 200, body: string(woff2Body(48))},
	}}
}

func TestParseGoogleFontCSS(t *testing.T) {
	faces := parseGoogleFontCSS(googleCSSFixture)
	if len(faces) != 3 {
		t.Fatalf("faces = %+v, want cyrillic 400, latin 400, latin italic 400 (greek, off-host and duplicate dropped)", faces)
	}
	if faces[0].Style != "normal" || faces[0].Ranges == "" || faces[0].Weight != 400 {
		t.Errorf("face 0 = %+v, want the cyrillic face with its range", faces[0])
	}
	if faces[1].Ranges == faces[0].Ranges {
		t.Error("latin and cyrillic must keep their own unicode-range")
	}
	if faces[2].Style != "italic" {
		t.Errorf("face 2 = %+v, want the italic", faces[2])
	}
	for _, f := range faces {
		if !strings.HasPrefix(f.Family, "https://fonts.gstatic.com/") || f.Ext != ".woff2" {
			t.Errorf("face %+v, want a gstatic woff2 url until the download swaps it", f)
		}
	}
	if got := parseGoogleFontCSS("no faces here"); got != nil {
		t.Errorf("parse of a non-css body = %+v, want none", got)
	}
}

func TestAddGoogleFontImportsLatinAndCyrillic(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{"ok":true,"fonts":"none"}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)
	httpFake := googleFontHTTP()
	svc = svc.WithImportHTTP(httpFake)

	got, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, sitedom.AddGoogleFontInput{
		Family: "Inter", Weights: []int{400},
	})
	if err != nil {
		t.Fatalf("AddGoogleFont: %v", err)
	}
	if len(got.Branding.Fonts.Families) != 1 {
		t.Fatalf("families = %+v, want the imported one", got.Branding.Fonts.Families)
	}
	fam := got.Branding.Fonts.Families[0]
	if fam.Name != "Inter" || fam.Source != sitedom.FontSourceGoogle {
		t.Fatalf("family = %+v, want Inter from google", fam)
	}
	if len(fam.Files) != 3 {
		t.Fatalf("files = %+v, want the three kept faces", fam.Files)
	}
	for _, f := range fam.Files {
		obj, ok := store.objs[f.Key]
		if !ok {
			t.Errorf("object %q missing", f.Key)
			continue
		}
		if !fontSignatureOK(".woff2", obj.data) {
			t.Errorf("stored bytes for %q are not a woff2", f.Name)
		}
		if !strings.HasPrefix(f.Key, "sites/"+site.ID.String()+"/fonts/") {
			t.Errorf("key %q is outside the site's prefix", f.Key)
		}
	}
	// css2 is asked once, with a browser UA so the answer is woff2.
	var css2Calls []fakeFontHTTPCall
	for _, c := range httpFake.calls {
		if strings.Contains(c.url, "css2") {
			css2Calls = append(css2Calls, c)
		}
	}
	if len(css2Calls) != 1 || !strings.Contains(css2Calls[0].ua, "Chrome") {
		t.Fatalf("css2 calls = %+v, want one with the woff2-preferring UA", css2Calls[0])
	}
	if !strings.Contains(css2Calls[0].url, "display=swap") {
		t.Errorf("css2 url = %q, want display=swap", css2Calls[0].url)
	}
}

func TestAddGoogleFontSortsAndDedupsAxes(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{"ok":true}`, 0, nil })
	svc, _, _, site := brandingSite(t, envs)
	httpFake := googleFontHTTP()
	svc = svc.WithImportHTTP(httpFake)

	if _, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, sitedom.AddGoogleFontInput{
		Family: "Roboto Serif", Weights: []int{700, 400, 400}, IncludeItalic: true,
	}); err != nil {
		t.Fatalf("AddGoogleFont: %v", err)
	}
	var family string
	for _, c := range httpFake.calls {
		if !strings.Contains(c.url, "css2") {
			continue
		}
		parsed, err := url.Parse(c.url)
		if err != nil {
			t.Fatalf("css2 url: %v", err)
		}
		family = parsed.Query().Get("family")
	}
	// Sorted, deduplicated, and the italic axis pairs each weight.
	if want := "Roboto+Serif:ital,wght@0,400;1,400;0,700;1,700"; family != want {
		t.Errorf("css2 family = %q, want %q", family, want)
	}
}

func TestAddGoogleFontReimportKeepsTheFamilyID(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{"ok":true}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)
	svc = svc.WithImportHTTP(googleFontHTTP())

	first, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, sitedom.AddGoogleFontInput{Family: "Inter", Weights: []int{400}})
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	famID := first.Branding.Fonts.Families[0].ID
	oldKeys := map[string]bool{}
	for _, f := range first.Branding.Fonts.Families[0].Files {
		oldKeys[f.Key] = true
	}
	// The slot points at the family: a re-import must not strand it.
	site.Branding.Fonts.Body = famID.String()

	second, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, sitedom.AddGoogleFontInput{Family: "Inter", Weights: []int{400, 700}})
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	fam := second.Branding.Fonts.Families[0]
	if fam.ID != famID || len(second.Branding.Fonts.Families) != 1 {
		t.Fatalf("family = %+v, want the same id replaced in place", fam)
	}
	for k := range oldKeys {
		if _, ok := store.objs[k]; ok {
			t.Errorf("replaced object %q survived", k)
		}
	}
	if len(store.objs) != len(fam.Files) {
		t.Errorf("%d object(s), want only the new %d faces", len(store.objs), len(fam.Files))
	}
	if site.Branding.Fonts.Body != famID.String() {
		t.Errorf("slot = %q, want the choice preserved", site.Branding.Fonts.Body)
	}
}

func TestAddGoogleFontRefusesBadRequests(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)
	svc = svc.WithImportHTTP(googleFontHTTP())

	cases := []struct {
		name string
		in   sitedom.AddGoogleFontInput
	}{
		{"empty family", sitedom.AddGoogleFontInput{Family: ""}},
		{"junk family", sitedom.AddGoogleFontInput{Family: "!!!"}},
		{"too many weights", sitedom.AddGoogleFontInput{Family: "Inter", Weights: []int{100, 200, 300, 400, 500, 600, 700, 800, 900, 950}}},
		{"weight off the band", sitedom.AddGoogleFontInput{Family: "Inter", Weights: []int{450}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, tc.in); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
				t.Errorf("err = %v, want ErrSiteFontInvalid", err)
			}
		})
	}
	if len(store.objs) != 0 {
		t.Errorf("%d object(s) stored for refused imports", len(store.objs))
	}
}

func TestAddGoogleFontYieldsToAnUploadedName(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, _, site := brandingSite(t, envs)
	svc = svc.WithImportHTTP(googleFontHTTP())

	if _, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteFontsInput{
		Files: []sitedom.SiteFontUploadFile{{Name: "Inter-Regular.woff2", ContentB64: b64(woff2Body(32))}},
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if _, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, sitedom.AddGoogleFontInput{Family: "Inter"}); !errors.Is(err, sitedom.ErrSiteFontInvalid) {
		t.Fatalf("err = %v, want ErrSiteFontInvalid (an upload owns that name)", err)
	}
}

func TestAddGoogleFontReportsUpstreamFailures(t *testing.T) {
	cases := []struct {
		name  string
		route fakeFontHTTPRoute
	}{
		{"css2 is down", fakeFontHTTPRoute{needle: "css2", status: 503, body: "gone"}},
		{"css2 says nothing", fakeFontHTTPRoute{needle: "css2", status: 200, body: "/* vietnamese */\n@font-face { font-family: 'X'; font-weight: 400; src: url(https://fonts.gstatic.com/x.woff2); }"}},
		{"the file is missing", fakeFontHTTPRoute{needle: "gstatic", status: 404, body: ""}},
		{"the file is not a font", fakeFontHTTPRoute{needle: "gstatic", status: 200, body: "<html>"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
			svc, _, store, site := brandingSite(t, envs)
			svc = svc.WithImportHTTP(&fakeFontHTTP{routes: []fakeFontHTTPRoute{
				tc.route,
				{needle: "css2", status: 200, body: googleCSSFixture},
			}})
			_, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, sitedom.AddGoogleFontInput{Family: "Inter"})
			if !errors.Is(err, sitedom.ErrSiteFontSearchFailed) {
				t.Fatalf("err = %v, want ErrSiteFontSearchFailed", err)
			}
			if len(store.objs) != 0 {
				t.Errorf("%d object(s) survived the failed import", len(store.objs))
			}
			if len(site.Branding.Fonts.Families) != 0 {
				t.Errorf("families = %+v, want none registered", site.Branding.Fonts.Families)
			}
		})
	}
}

func TestAddGoogleFontWithoutStore(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{}`, 0, nil })
	svc, _, site := contentReadySite(t, envs)
	svc = svc.WithImportHTTP(googleFontHTTP())
	if _, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, sitedom.AddGoogleFontInput{Family: "Inter"}); !errors.Is(err, sitedom.ErrSiteStorageUnavailable) {
		t.Fatalf("err = %v, want ErrSiteStorageUnavailable", err)
	}
}

// -------------------------------------------------------------------------
// DeleteSiteFont
// -------------------------------------------------------------------------

func TestDeleteSiteFontClearsSlotsAndObjects(t *testing.T) {
	envs := brandingEnvs(func(string) (string, int, error) { return `{"ok":true,"fonts":"removed"}`, 0, nil })
	svc, _, store, site := brandingSite(t, envs)
	svc = svc.WithImportHTTP(googleFontHTTP())

	// Two families from the two entry paths, so the delete can prove it only
	// touches the one it was named.
	if _, err := svc.UploadSiteFonts(context.Background(), site.ProjectID, site.ID, sitedom.UploadSiteFontsInput{
		Files: []sitedom.SiteFontUploadFile{{Name: "Inter-Regular.woff2", ContentB64: b64(woff2Body(32))}},
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if _, err := svc.AddGoogleFont(context.Background(), site.ProjectID, site.ID, sitedom.AddGoogleFontInput{Family: "Roboto"}); err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(site.Branding.Fonts.Families) != 2 {
		t.Fatalf("families = %+v, want the upload plus the import", site.Branding.Fonts.Families)
	}
	keep := site.Branding.Fonts.Families[0]
	drop := site.Branding.Fonts.Families[1]
	site.Branding.Fonts.Body = drop.ID.String()
	site.Branding.Fonts.Mono = keep.ID.String()

	if err := svc.DeleteSiteFont(context.Background(), site.ProjectID, site.ID, drop.ID); err != nil {
		t.Fatalf("DeleteSiteFont: %v", err)
	}
	if len(site.Branding.Fonts.Families) != 1 || site.Branding.Fonts.Families[0].ID != keep.ID {
		t.Fatalf("families = %+v, want only the untouched one", site.Branding.Fonts.Families)
	}
	if site.Branding.Fonts.Body != "" {
		t.Errorf("body slot = %q, want cleared", site.Branding.Fonts.Body)
	}
	if site.Branding.Fonts.Mono != keep.ID.String() {
		t.Errorf("mono slot = %q, want the surviving family", site.Branding.Fonts.Mono)
	}
	for _, f := range drop.Files {
		if _, ok := store.objs[f.Key]; ok {
			t.Errorf("object %q survived the delete", f.Key)
		}
	}
	for _, f := range keep.Files {
		if _, ok := store.objs[f.Key]; !ok {
			t.Errorf("object %q of another family was dropped", f.Key)
		}
	}
	if err := svc.DeleteSiteFont(context.Background(), site.ProjectID, site.ID, uuid.New()); !errors.Is(err, sitedom.ErrSiteFontNotFound) {
		t.Errorf("unknown family err = %v, want ErrSiteFontNotFound", err)
	}
}
