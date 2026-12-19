package sitedom

// The typography set's own rules: the built-in stack catalog, the slot value
// grammar and the ceilings a saved set must respect. The service validates
// through SiteFonts.Validate() on every write, so everything the panel can
// reach has to be decided here, in the domain, without a store or a workspace.

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// fontTestFamily is a family the validators accept: one stored woff2 face with
// a service-shaped name (fontStoredName's slug, spaces included).
func fontTestFamily(name string) FontFamily {
	return FontFamily{
		ID:     uuid.New(),
		Name:   name,
		Source: FontSourceUpload,
		Files: []FontFile{{
			Key:    "sites/site/fonts/obj.woff2",
			Name:   "paca-" + strings.ToLower(strings.ReplaceAll(name, " ", "-")) + "-1a2b3c4d.woff2",
			MIME:   "font/woff2",
			Size:   1024,
			Weight: 400,
			Style:  "normal",
		}},
	}
}

func TestStdFontStackCatalogIsClosedAndSafe(t *testing.T) {
	if len(StdFontStacks) != 6 {
		t.Fatalf("catalog has %d stacks, want the six built-ins", len(StdFontStacks))
	}
	seen := map[string]bool{}
	for _, s := range StdFontStacks {
		if seen[s.ID] {
			t.Errorf("stack id %q appears twice", s.ID)
		}
		seen[s.ID] = true
		if strings.HasPrefix(s.ID, FontStdPrefix) || s.ID == "" {
			t.Errorf("stack id %q is not a bare id", s.ID)
		}
		// A stack is concatenated into the stylesheet verbatim, so nothing
		// that could break out of a font-family value may appear in it.
		if strings.ContainsFunc(s.Stack, func(r rune) bool {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
				return false
			case r == ' ', r == ',', r == '-', r == '.', r == '"':
				return false
			}
			return true
		}) {
			t.Errorf("stack %q is not a plain family list: %q", s.ID, s.Stack)
		}
		last := s.Stack[strings.LastIndexByte(s.Stack, ',')+1:]
		last = strings.TrimSpace(last)
		if last != "sans-serif" && last != "serif" && last != "monospace" {
			t.Errorf("stack %q ends with %q, want a generic family", s.ID, last)
		}
	}
	for _, id := range []string{"system", "arial", "georgia", "times", "courier", "mono"} {
		if _, ok := StdFontStackByID(id); !ok {
			t.Errorf("StdFontStackByID(%q) not found", id)
		}
	}
	if _, ok := StdFontStackByID("comic"); ok {
		t.Error("an unknown stack id resolved")
	}
}

func TestStdID(t *testing.T) {
	if id, ok := StdID("std:georgia"); !ok || id != "georgia" {
		t.Errorf(`StdID("std:georgia") = %q/%v, want georgia/true`, id, ok)
	}
	if id, ok := StdID(uuid.NewString()); ok || id != "" {
		t.Errorf("a bare family id was read as a std slot: %q/%v", id, ok)
	}
	if id, ok := StdID(""); ok || id != "" {
		t.Errorf(`StdID("") = %q/%v, want empty/false`, id, ok)
	}
}

func TestFamilyByID(t *testing.T) {
	fam := fontTestFamily("Inter")
	fonts := SiteFonts{Families: []FontFamily{fam}}
	got, ok := fonts.FamilyByID(fam.ID.String())
	if !ok || got == nil || got.Name != "Inter" {
		t.Fatalf("FamilyByID = %+v/%v, want the family", got, ok)
	}
	if _, ok := fonts.FamilyByID(uuid.NewString()); ok {
		t.Error("an id the collection does not have was found")
	}
	if _, ok := fonts.FamilyByID("not-a-uuid"); ok {
		t.Error("a malformed id was found")
	}
}

func TestSiteFontsHasFonts(t *testing.T) {
	if (SiteFonts{Families: []FontFamily{fontTestFamily("Inter")}}).HasFonts() {
		t.Error("a collection with no chosen slot must not trigger the font section")
	}
	if !(SiteFonts{Mono: "std:mono"}).HasFonts() {
		t.Error("a chosen slot was read as no fonts")
	}
}

func TestIsFontExt(t *testing.T) {
	for _, ext := range []string{".woff2", ".woff", ".ttf", ".otf", ".WOFF2"} {
		if !IsFontExt(ext) {
			t.Errorf("IsFontExt(%q) = false, want true", ext)
		}
	}
	for _, ext := range []string{".eot", ".svg", ".ttc", "", "woff2"} {
		if IsFontExt(ext) {
			t.Errorf("IsFontExt(%q) = true, want false", ext)
		}
	}
}

func TestFontFileExt(t *testing.T) {
	if got := fontFileExt("Paca-Inter-A.woff2"); got != ".woff2" {
		t.Errorf("fontFileExt = %q, want .woff2", got)
	}
	if got := fontFileExt("noextension"); got != "" {
		t.Errorf("fontFileExt = %q, want empty", got)
	}
}

func TestSiteFontsValidateAcceptsRealShapes(t *testing.T) {
	fam := fontTestFamily("Play Display")
	with := func(mut func(*SiteFonts)) SiteFonts {
		fonts := SiteFonts{Families: []FontFamily{fam}}
		mut(&fonts)
		return fonts
	}
	cases := []SiteFonts{
		{}, // nothing chosen
		with(func(f *SiteFonts) { f.Body = "std:system" }),                                // a built-in stack
		with(func(f *SiteFonts) { f.Body = fam.ID.String() }),                             // a collected family
		with(func(f *SiteFonts) { f.Headings = "std:courier"; f.Mono = fam.ID.String() }), // mixed shapes
		with(func(f *SiteFonts) {}),                                                       // a family nobody uses
	}
	for i, fonts := range cases {
		if err := fonts.Validate(); err != nil {
			t.Errorf("case %d (%+v): err = %v, want nil", i, fonts, err)
		}
	}
	// The weight band is the CSS one, 950 included (variable families ship it).
	wide := fontTestFamily("Wide")
	wide.Files[0].Weight = 950
	if err := (SiteFonts{Families: []FontFamily{wide}, Body: wide.ID.String()}).Validate(); err != nil {
		t.Errorf("weight 950 rejected: %v", err)
	}
}

func TestSiteFontsValidateRefusesBadShapes(t *testing.T) {
	base := func(mut func(*SiteFonts)) SiteFonts {
		fonts := SiteFonts{Families: []FontFamily{fontTestFamily("Inter")}}
		mut(&fonts)
		return fonts
	}
	cases := []struct {
		name  string
		fonts SiteFonts
	}{
		{"unknown std stack", base(func(f *SiteFonts) { f.Body = "std:comic" })},
		{"slot names a missing family", base(func(f *SiteFonts) { f.Body = uuid.NewString() })},
		{"slot is junk", base(func(f *SiteFonts) { f.Headings = "Georgia" })},
		{"family id missing", base(func(f *SiteFonts) { f.Families[0].ID = uuid.Nil })},
		{"family name with quotes", base(func(f *SiteFonts) { f.Families[0].Name = `Inter"` })},
		{"family name with a slash", base(func(f *SiteFonts) { f.Families[0].Name = "Inter/ Bold" })},
		{"family name starts with a space", base(func(f *SiteFonts) { f.Families[0].Name = " Inter" })},
		{"family name too long", base(func(f *SiteFonts) { f.Families[0].Name = strings.Repeat("A", 65) })},
		{"family name empty", base(func(f *SiteFonts) { f.Families[0].Name = "" })},
		{"unknown source", base(func(f *SiteFonts) { f.Families[0].Source = "ftp" })},
		{"no faces", base(func(f *SiteFonts) { f.Families[0].Files = nil })},
		{"face without a key", base(func(f *SiteFonts) { f.Families[0].Files[0].Key = "" })},
		{"face name with a path", base(func(f *SiteFonts) { f.Families[0].Files[0].Name = "../paca-a.woff2" })},
		{"face name not lowercase", base(func(f *SiteFonts) { f.Families[0].Files[0].Name = "Paca-A.woff2" })},
		{"face extension not a font", base(func(f *SiteFonts) { f.Families[0].Files[0].Name = "paca-a.eot" })},
		{"face weight off the band", base(func(f *SiteFonts) { f.Families[0].Files[0].Weight = 460 })},
		{"face weight above the band", base(func(f *SiteFonts) { f.Families[0].Files[0].Weight = 1000 })},
		{"face weight zero", base(func(f *SiteFonts) { f.Families[0].Files[0].Weight = 0 })},
		{"face style oblique", base(func(f *SiteFonts) { f.Families[0].Files[0].Style = "oblique" })},
		{"face style empty", base(func(f *SiteFonts) { f.Families[0].Files[0].Style = "" })},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.fonts.Validate(); err != ErrSiteFontInvalid {
				t.Errorf("err = %v, want ErrSiteFontInvalid", err)
			}
		})
	}
}

func TestSiteFontsValidateEnforcesLimits(t *testing.T) {
	tooMany := SiteFonts{}
	for i := 0; i <= MaxSiteFontFamilies; i++ {
		tooMany.Families = append(tooMany.Families, fontTestFamily("F"+uuid.NewString()[:4]))
	}
	if err := tooMany.Validate(); err != ErrSiteFontLimit {
		t.Errorf("%d families: err = %v, want ErrSiteFontLimit", len(tooMany.Families), err)
	}

	exact := SiteFonts{}
	for i := 0; i < MaxSiteFontFamilies; i++ {
		exact.Families = append(exact.Families, fontTestFamily("E"+uuid.NewString()[:4]))
	}
	if err := exact.Validate(); err != nil {
		t.Errorf("%d families: err = %v, want nil", len(exact.Families), err)
	}

	// One family may hold 24 faces (a full variable/static pack) and no more.
	crowded := fontTestFamily("Crowded")
	for i := 1; i < MaxSiteFontFamilyFiles; i++ {
		crowded.Files = append(crowded.Files, crowded.Files[0])
	}
	if err := (SiteFonts{Families: []FontFamily{crowded}}).Validate(); err != nil {
		t.Errorf("%d faces: err = %v, want nil", len(crowded.Files), err)
	}
	for i := 0; i < 2; i++ {
		crowded.Files = append(crowded.Files, crowded.Files[0])
	}
	if err := (SiteFonts{Families: []FontFamily{crowded}}).Validate(); err != ErrSiteFontInvalid {
		t.Errorf("%d faces: err = %v, want ErrSiteFontInvalid", len(crowded.Files), err)
	}

	// The whole collection is capped in bytes, not in entries.
	fat := SiteFonts{}
	for i := 0; i < 2; i++ {
		f := fontTestFamily("F" + uuid.NewString()[:4])
		f.Files[0].Size = MaxSiteFontsTotalBytes/2 + 1
		fat.Families = append(fat.Families, f)
	}
	if err := fat.Validate(); err != ErrSiteFontLimit {
		t.Errorf("oversized collection: err = %v, want ErrSiteFontLimit", err)
	}
}
