package docauto

import "testing"

func TestDeriveRepeatsReadsTheGroupsOffTheFields(t *testing.T) {
	form := &Form{
		Fields: []Field{
			{Key: "number", Path: "invoice.number"},
			{Key: "item_name", Path: "items[].name", Repeat: "items"},
			{Key: "item_net", Path: "lines[].totals.net", Repeat: "lines"},
			{Key: "row_note", Repeat: "rows"},
		},
	}
	form.DeriveRepeats()
	if len(form.Repeats) != 3 {
		t.Fatalf("groups = %+v, want three", form.Repeats)
	}
	byName := make(map[string]Repeat, len(form.Repeats))
	for _, rep := range form.Repeats {
		byName[rep.Name] = rep
	}
	if got := byName["items"].JSONPath; got != "items[]" {
		t.Fatalf("items path = %q, want items[]", got)
	}
	if got := byName["lines"].JSONPath; got != "lines[]" {
		t.Fatalf("lines path = %q, want lines[]", got)
	}
	// A docx row group has no array path, but it is still a group.
	if got := byName["rows"].JSONPath; got != "" {
		t.Fatalf("rows path = %q, want none", got)
	}
	if byName["items"].Label != "items" {
		t.Fatalf("items label = %q, want the name until renamed", byName["items"].Label)
	}
}

func TestDeriveRepeatsKeepsARenamedGroup(t *testing.T) {
	form := &Form{
		Repeats: []Repeat{{Name: "items", Label: "Позиции", JSONPath: "items[]"}},
		Fields:  []Field{{Key: "item_name", Path: "items[].name", Repeat: "items"}},
	}
	form.DeriveRepeats()
	if len(form.Repeats) != 1 || form.Repeats[0].Label != "Позиции" {
		t.Fatalf("groups = %+v, want the renamed group kept once", form.Repeats)
	}
}

func TestDeriveRepeatsIsEmptyWithoutGroups(t *testing.T) {
	form := &Form{Fields: []Field{{Key: "number", Path: "invoice.number"}}}
	form.DeriveRepeats()
	if len(form.Repeats) != 0 {
		t.Fatalf("groups = %+v, want none", form.Repeats)
	}
}

func TestRepeatGroupPath(t *testing.T) {
	cases := map[string]string{
		"items[].price":       "items[]",
		"lines[].totals.net":  "lines[]",
		"outer[].inner[].net": "outer[].inner[]",
		"document.items[]":    "",
		"invoice.number":      "",
		"number":              "",
		"items[]":             "",
	}
	for path, want := range cases {
		if got := RepeatGroupPath(path); got != want {
			t.Errorf("RepeatGroupPath(%q) = %q, want %q", path, got, want)
		}
	}
}
