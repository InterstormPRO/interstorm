package docauto

import (
	"encoding/json"
	"strings"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

const jsonTemplateFixture = `{
  "invoice": {"number": "", "date": "", "total": 0},
  "items": [{"name": "", "price": 0, "unit": "шт"}],
  "note": "нет"
}`

func TestParseJSONTemplateKeepsOrderAndPaths(t *testing.T) {
	template, err := ParseJSONTemplate([]byte(jsonTemplateFixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	paths := []string{}
	for _, leaf := range template.ListPaths() {
		paths = append(paths, leaf.Path)
	}
	want := []string{"invoice.number", "invoice.date", "invoice.total", "items[].name", "items[].price", "items[].unit", "note"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	encoded, err := template.Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if i, j := strings.Index(string(encoded), `"invoice"`), strings.Index(string(encoded), `"items"`); i < 0 || j < 0 || i > j {
		t.Fatalf("key order was not preserved: %s", encoded)
	}
}

func TestParseJSONTemplateRejectsScalarRootAndTrailingData(t *testing.T) {
	if _, err := ParseJSONTemplate([]byte(`42`)); err == nil {
		t.Fatal("a scalar root should be rejected")
	}
	if _, err := ParseJSONTemplate([]byte(`{"a":1} {"b":2}`)); err == nil {
		t.Fatal("trailing data should be rejected")
	}
}

func TestValidateJSONPath(t *testing.T) {
	valid := []string{"a", "a.b", "items[].price", "lines[].totals[].net"}
	for _, path := range valid {
		if err := ValidateJSONPath(path); err != nil {
			t.Errorf("%q should be valid: %v", path, err)
		}
	}
	invalid := []string{"", " a", "a..b", "a[].", "a b", "[]"}
	for _, path := range invalid {
		if err := ValidateJSONPath(path); err == nil {
			t.Errorf("%q should be rejected", path)
		}
	}
}

func TestJSONBindKeepsTypeAndContainer(t *testing.T) {
	template, err := ParseJSONTemplate([]byte(jsonTemplateFixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := template.Bind("invoice.total", "1500"); err != nil {
		t.Fatalf("bind number: %v", err)
	}
	if err := template.Bind("invoice.number", "СЧ-7"); err != nil {
		t.Fatalf("bind string: %v", err)
	}
	encoded, err := template.Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.Contains(string(encoded), `"total": 1500`) {
		t.Fatalf("number lost its type: %s", encoded)
	}
	if !strings.Contains(string(encoded), `"number": "СЧ-7"`) {
		t.Fatalf("string not written: %s", encoded)
	}
	if err := template.Bind("invoice", "x"); err == nil {
		t.Fatal("binding a container should fail")
	}
	if err := template.Bind("invoice.missing", "x"); err == nil {
		t.Fatal("binding an unknown path should fail")
	}
}

func TestBuildFromTemplateFillsPathsAndRepeats(t *testing.T) {
	fields := []docautodom.Field{
		{Key: "number", Path: "invoice.number"},
		{Key: "total", Path: "invoice.total", Type: docautodom.FieldNumber},
		{Key: "name", Path: "items[].name", Repeat: "items"},
		{Key: "price", Path: "items[].price", Repeat: "items", Type: docautodom.FieldNumber},
	}
	out, err := BuildFromTemplate([]byte(jsonTemplateFixture), fields,
		map[string]string{"number": "СЧ-7", "total": "3000"},
		map[string][]map[string]string{
			"items": {{"name": "Гвозди", "price": "150"}, {"name": "Шурупы", "price": "250"}},
		})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var decoded struct {
		Invoice struct {
			Number string  `json:"number"`
			Total  float64 `json:"total"`
		} `json:"invoice"`
		Items []struct {
			Name  string  `json:"name"`
			Price float64 `json:"price"`
			Unit  string  `json:"unit"`
		} `json:"items"`
	}
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("decode output: %v (%s)", err, out)
	}
	if decoded.Invoice.Number != "СЧ-7" || decoded.Invoice.Total != 3000 {
		t.Fatalf("scalars not filled: %+v", decoded.Invoice)
	}
	if len(decoded.Items) != 2 {
		t.Fatalf("items = %d, want 2: %s", len(decoded.Items), out)
	}
	if decoded.Items[1].Name != "Шурупы" || decoded.Items[1].Price != 250 {
		t.Fatalf("second row = %+v", decoded.Items[1])
	}
	if decoded.Items[0].Unit != "шт" {
		t.Fatalf("the template's untouched member was lost: %+v", decoded.Items[0])
	}
}

func TestBuildFromTemplateDropsRepeatWithoutRows(t *testing.T) {
	fields := []docautodom.Field{{Key: "name", Path: "items[].name", Repeat: "items"}}
	out, err := BuildFromTemplate([]byte(jsonTemplateFixture), fields, nil, map[string][]map[string]string{"items": {}})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(string(out), `"items": []`) {
		t.Fatalf("an empty group should produce an empty array: %s", out)
	}
}

func TestMissingJSONPathsReportsUnboundPaths(t *testing.T) {
	fields := []docautodom.Field{
		{Key: "number", Path: "invoice.number"},
		{Key: "typo", Path: "invoice.nomber"},
		{Key: "name", Path: "items[].name", Repeat: "items"},
		{Key: "unbound"},
	}
	missing, err := MissingJSONPaths([]byte(jsonTemplateFixture), fields)
	if err != nil {
		t.Fatalf("missing paths: %v", err)
	}
	if len(missing) != 1 || missing[0] != "typo" {
		t.Fatalf("missing = %v, want [typo]", missing)
	}
}

func TestJSONGroupPath(t *testing.T) {
	cases := map[string]string{
		"items[].price":      "items[]",
		"lines[].totals.net": "lines[]",
		"invoice.number":     "",
		"flat":               "",
	}
	for path, want := range cases {
		if got := JSONGroupPath(path); got != want {
			t.Errorf("JSONGroupPath(%q) = %q, want %q", path, got, want)
		}
	}
}
