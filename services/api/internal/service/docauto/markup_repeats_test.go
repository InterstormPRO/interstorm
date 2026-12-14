package docauto

import (
	"encoding/json"
	"strings"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// A form read back from storage carries no repeat groups of its own: the read
// derives them from the fields, so publishing a stored json form must not call
// a field's own group unknown.
func TestStoredJSONFormKeepsItsRepeatGroups(t *testing.T) {
	template := json.RawMessage(`{"contract":{"number":""},"items":[{"name":"","price":0}]}`)
	form := &docautodom.Form{
		OutputFormat: docautodom.FormatJSON,
		JSONTemplate: template,
		Fields: []docautodom.Field{
			{Key: "contract_number", Type: docautodom.FieldText, Path: "contract.number"},
			{Key: "item_name", Type: docautodom.FieldText, Path: "items[].name", Repeat: "items"},
			{Key: "item_price", Type: docautodom.FieldNumber, Path: "items[].price", Repeat: "items"},
		},
	}
	if err := validateDefinition(form, false); err != nil {
		t.Fatalf("validateDefinition: %v", err)
	}
	if len(form.Repeats) != 1 || form.Repeats[0].Name != "items" {
		t.Fatalf("groups = %+v, want one named items", form.Repeats)
	}
	if form.Repeats[0].JSONPath != "items[]" {
		t.Fatalf("group path = %q, want items[]", form.Repeats[0].JSONPath)
	}
	if gaps := (&Service{}).jsonMarkupGaps(form); len(gaps) != 0 {
		t.Fatalf("gaps = %v, want none", gaps)
	}
}

// A field of a group has to read that group's array: a field marked as part of
// "items" but pointing at the contract would repeat the wrong row.
func TestJSONFieldOutsideItsGroupIsAPublishGap(t *testing.T) {
	template := json.RawMessage(`{"contract":{"number":""},"items":[{"name":""}]}`)
	form := &docautodom.Form{
		OutputFormat: docautodom.FormatJSON,
		JSONTemplate: template,
		Fields: []docautodom.Field{
			{Key: "contract_number", Type: docautodom.FieldText, Path: "contract.number", Repeat: "items"},
		},
	}
	gaps := (&Service{}).jsonMarkupGaps(form)
	if len(gaps) != 1 {
		t.Fatalf("gaps = %v, want one about the group", gaps)
	}
	if !strings.Contains(gaps[0], `of group "items"`) {
		t.Fatalf("gap = %q", gaps[0])
	}
}

// Groups marked on a template row but not yet used by any field still show in
// the editor: the marked row is the half of the answer storage cannot hold.
func TestTemplateRepeatsSurviveWithoutFields(t *testing.T) {
	blocks := []platformdocauto.Block{
		{ID: "tbl:1/r:0/c:0/p:0", Text: "Позиция"},
		{ID: "tbl:1/r:1/c:0/p:0", Text: "{{item_name}}", Repeat: "items"},
		{ID: "tbl:1/r:1/c:1/p:0", Text: "{{item_price}}", Repeat: "items"},
	}
	got := templateRepeats(nil, blocks)
	if len(got) != 1 || got[0].Name != "items" {
		t.Fatalf("groups = %+v, want one named items", got)
	}
	// A group the fields already named keeps its label.
	got = templateRepeats([]docautodom.Repeat{{Name: "items", Label: "Позиции"}}, blocks)
	if len(got) != 1 || got[0].Label != "Позиции" {
		t.Fatalf("groups = %+v, want the stored label kept", got)
	}
}
