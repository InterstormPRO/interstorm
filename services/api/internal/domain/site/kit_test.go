package sitedom

// The kit manifest's field contract (studio stage 3). What the studio asks the
// manifest for is a name it can show and a kind it can render an editor for, and
// both have to survive an incomplete answer: a field the kit labels in one
// language only, a region tag the site's locale carries, a path the manifest has
// never heard of.

import "testing"

func TestKitFieldLabelForFallsBackThroughTheLocale(t *testing.T) {
	field := KitField{Label: map[string]string{"ru": "Заголовок", "en": "Title"}}

	cases := []struct {
		locale string
		want   string
	}{
		{"ru", "Заголовок"},
		{"ru-RU", "Заголовок"}, // a region tag reaches the base language
		{"en", "Title"},
		{"de", "Title"}, // an unlabeled language takes English
		{"", "Title"},   // no locale at all still names the field
	}
	for _, c := range cases {
		if got := field.LabelFor(c.locale); got != c.want {
			t.Errorf("LabelFor(%q) = %q, want %q", c.locale, got, c.want)
		}
	}

	// A field with no label is not an error: the caller shows the path, and the
	// manifest stays honest about having nothing to say.
	if got := (KitField{}).LabelFor("ru"); got != "" {
		t.Errorf("unlabeled field: LabelFor = %q, want empty", got)
	}
	if got := (KitField{Label: map[string]string{"ru": "  "}}).LabelFor("ru"); got != "" {
		t.Errorf("blank label: LabelFor = %q, want empty", got)
	}
}

func TestKitManifestLookupAndEmptiness(t *testing.T) {
	var missing *KitManifest
	if !missing.Empty() {
		t.Error("nil manifest reports as present")
	}
	if _, ok := missing.Field("pages/home/hero.title"); ok {
		t.Error("a nil manifest answered a field")
	}

	empty := &KitManifest{Version: 1, Fields: map[string]KitField{}}
	if !empty.Empty() {
		t.Error("a manifest with no fields is not empty")
	}

	full := &KitManifest{Version: 1, Fields: map[string]KitField{
		"pages/home/hero.title": {Kind: KitFieldText},
	}}
	if full.Empty() {
		t.Fatal("a manifest with a field reads as empty")
	}
	if field, ok := full.Field("pages/home/hero.title"); !ok || field.Kind != KitFieldText {
		t.Errorf("hero.title = %+v %v, want the text field", field, ok)
	}
	if _, ok := full.Field("pages/home/hero.image"); ok {
		t.Error("an unlisted field answered")
	}
}
