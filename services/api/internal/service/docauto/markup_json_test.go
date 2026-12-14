package docauto

import (
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

func TestJSONRepeatName(t *testing.T) {
	cases := map[string]string{
		"items[]":          "items",
		"lines[].totals":   "totals",
		"lines[].totals[]": "totals",
		"outer[].inner[]":  "inner",
		"document.items[]": "items",
		"invoice.number":   "number",
		"[]":               "",
	}
	for groupPath, want := range cases {
		if got := jsonRepeatName(groupPath); got != want {
			t.Errorf("jsonRepeatName(%q) = %q, want %q", groupPath, got, want)
		}
	}
}

func TestRegisterJSONRepeatKeepsOneGroupPerName(t *testing.T) {
	form := &docautodom.Form{}
	registerJSONRepeat(form, "items", "items[]")
	registerJSONRepeat(form, "items", "items[]")
	if len(form.Repeats) != 1 {
		t.Fatalf("repeats = %d, want 1: %+v", len(form.Repeats), form.Repeats)
	}
	if form.Repeats[0].Label != "items" || form.Repeats[0].JSONPath != "items[]" {
		t.Fatalf("group not filled: %+v", form.Repeats[0])
	}

	// A label someone wrote is not overwritten, and a second array is a second
	// group.
	form.Repeats[0].Label = "Позиции"
	registerJSONRepeat(form, "items", "items[]")
	if form.Repeats[0].Label != "Позиции" {
		t.Fatalf("the label was overwritten: %+v", form.Repeats[0])
	}
	registerJSONRepeat(form, "lines", "lines[]")
	if len(form.Repeats) != 2 {
		t.Fatalf("repeats = %d, want 2: %+v", len(form.Repeats), form.Repeats)
	}
}
