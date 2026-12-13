package docauto

import (
	"strings"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// plate is the mask users ask for first: a Russian licence plate written with
// spaces, while scans carry it without them and often in Latin lookalikes.
const plate = "@ ### @@ ###"

func TestNormalizeMask(t *testing.T) {
	cases := []struct {
		name string
		mask string
		raw  string
		want string
		ok   bool
	}{
		{name: "inserts separators", mask: plate, raw: "А111АА777", want: "А 111 АА 777", ok: true},
		{name: "keeps separators", mask: plate, raw: "А 111 АА 777", want: "А 111 АА 777", ok: true},
		{name: "replaces foreign separators", mask: plate, raw: "А-111-АА-777", want: "А 111 АА 777", ok: true},
		{name: "folds latin lookalikes", mask: plate, raw: "A111AA777", want: "А 111 АА 777", ok: true},
		{name: "folds case", mask: plate, raw: "а111аа777", want: "А 111 АА 777", ok: true},
		{name: "drops trailing noise", mask: plate, raw: "А111АА777 (регион 77)", want: "А 111 АА 777", ok: true},
		{name: "too few characters", mask: plate, raw: "А111АА77", want: "", ok: false},
		{name: "digit slot rejects letters", mask: "####", raw: "12ab34", want: "1234", ok: true},
		{name: "digit slot without digits", mask: "####", raw: "abcd", want: "", ok: false},
		{name: "latin slot folds cyrillic", mask: "&######", raw: "Х123456", want: "X123456", ok: true},
		{name: "no placeholders only trims", mask: "", raw: "  Иванов  ", want: "Иванов", ok: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := NormalizeMask(tc.mask, tc.raw)
			if ok != tc.ok {
				t.Fatalf("NormalizeMask(%q, %q) ok = %v, want %v", tc.mask, tc.raw, ok, tc.ok)
			}
			if got != tc.want {
				t.Fatalf("NormalizeMask(%q, %q) = %q, want %q", tc.mask, tc.raw, got, tc.want)
			}
		})
	}
}

func TestMaskSearchRegexp(t *testing.T) {
	re, err := maskSearchRegexp(plate)
	if err != nil {
		t.Fatalf("maskSearchRegexp: %v", err)
	}
	for _, text := range []string{
		"Автомобиль А111АА777 задержан",
		"Автомобиль А 111 АА 777 задержан",
		"Автомобиль A-111-AA-777 задержан",
		"Автомобиль а 111 аа 777 задержан",
	} {
		raw, ok := matchValue(re, text)
		if !ok {
			t.Fatalf("pattern did not match %q", text)
		}
		if got, ok := NormalizeMask(plate, raw); !ok || got != "А 111 АА 777" {
			t.Fatalf("match %q normalised to %q (ok=%v)", raw, got, ok)
		}
	}
	if _, ok := matchValue(re, "Автомобиль Б111ББ777 задержан"); !ok {
		t.Fatal("any Cyrillic letter must fill a @ slot")
	}
	if _, ok := matchValue(re, "Автомобиль 111111 777"); ok {
		t.Fatal("a letter slot must not accept digits")
	}
	if _, err := maskSearchRegexp("без масок"); err == nil {
		t.Fatal("a mask without placeholders must be rejected")
	}
}

func TestExtractByRules(t *testing.T) {
	fields := []docautodom.Field{
		{Key: "plate", Label: "Госномер", Mask: plate},
		{Key: "case_no", Label: "Номер дела", Search: `Дело\s+№\s*([\p{L}\d/-]+)`},
		{Key: "driver", Label: "Водитель"},
	}
	text := "Дело № А40-12/2026. Изъят автомобиль A111AA777. Водитель Иванов И.И."

	hits := extractByRules(fields, text)
	if got := hits["plate"].Value; got != "А 111 АА 777" {
		t.Fatalf("plate = %q", got)
	}
	if got := hits["case_no"].Value; got != "А40-12/2026" {
		t.Fatalf("case_no = %q (capture group must win over the whole match)", got)
	}
	if _, ok := hits["driver"]; ok {
		t.Fatal("a field without mask or search must not be resolved by rules")
	}
	if hits["plate"].Evidence == "" {
		t.Fatal("a rule hit must keep its evidence")
	}

	pending := missingFields(fields, hits)
	if len(pending) != 1 || pending[0].Key != "driver" {
		t.Fatalf("pending = %+v, want only the driver", pending)
	}

	if hits := extractByRules(fields, "   "); len(hits) != 0 {
		t.Fatalf("empty text resolved %d fields", len(hits))
	}
}

func TestExtractByRulesAllResolved(t *testing.T) {
	// The point of the rules pass: when every field is deterministic and the
	// scan carries all of them, nothing is left for a model to do.
	fields := []docautodom.Field{
		{Key: "plate", Mask: plate},
		{Key: "vin", Search: `VIN\s*[:№]?\s*([A-Z0-9]{17})`},
	}
	text := "Госномер А111АА777, VIN XTA21150053981234."
	hits := extractByRules(fields, text)
	if len(missingFields(fields, hits)) != 0 {
		t.Fatalf("hits = %+v, want every field resolved", hits)
	}
	if hits["vin"].Value != "XTA21150053981234" {
		t.Fatalf("vin = %q", hits["vin"].Value)
	}
}

func TestNormalizeValues(t *testing.T) {
	fields := []docautodom.Field{
		{Key: "plate", Label: "Госномер", Mask: plate},
		{Key: "comment"},
		{Key: "empty", Mask: plate},
	}
	values, issues := normalizeValues(fields, map[string]string{
		"plate":   " A111AA777 ",
		"comment": "  без изменений  ",
		"empty":   "",
	})
	if values["plate"] != "А 111 АА 777" {
		t.Fatalf("plate = %q", values["plate"])
	}
	if values["comment"] != "  без изменений  " {
		t.Fatalf("a field without a mask must be copied as is, got %q", values["comment"])
	}
	if values["empty"] != "" {
		t.Fatalf("empty = %q, want empty", values["empty"])
	}
	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %+v", issues)
	}

	_, issues = normalizeValues(fields, map[string]string{"plate": "А111"})
	if len(issues) != 1 {
		t.Fatalf("issues = %+v, want one mask_mismatch", issues)
	}
	if issues[0].Code != "mask_mismatch" || issues[0].Field != "plate" {
		t.Fatalf("issue = %+v", issues[0])
	}
	if issues[0].EffectiveSeverity() != docautodom.SeverityBlocking {
		t.Fatalf("severity = %q, want blocking", issues[0].Severity)
	}
	if !strings.Contains(issues[0].Message, plate) {
		t.Fatalf("message %q must name the mask", issues[0].Message)
	}
}
