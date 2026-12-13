package docauto

import (
	"strings"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// verifyFields is a small form shaped like the ones the block sees first: a
// masked plate, a free-text owner and a VIN that OCR reads with lookalikes.
func verifyFields() []docautodom.Field {
	return []docautodom.Field{
		{Key: "plate", Label: "Гос. номер", Required: true, Mask: plate},
		{Key: "owner", Label: "Владелец"},
		{Key: "vin"},
	}
}

func TestCompareDocument(t *testing.T) {
	values := map[string]string{
		"plate": "А 111 АА 777",
		"owner": "Иванов Иван",
		"vin":   "XTA2109900001",
	}
	const source = "Транспортное средство A111AA777\nВладелец: Иванов Иван Иванович\nVIN XTA2109900001"
	const filled = "А 111 АА 777\nИванов Иван\nXTA2109900001"

	cases := []struct {
		name     string
		values   map[string]string
		source   string
		document string
		want     []string // "field:code", in the order they are reported
	}{
		{
			name:     "clean document",
			values:   values,
			source:   source,
			document: filled,
		},
		{
			name:     "value absent from the scan",
			values:   map[string]string{"plate": "В 222 ВВ 777", "owner": "Иванов Иван", "vin": "XTA2109900001"},
			source:   source,
			document: "В 222 ВВ 777\nИванов Иван\nXTA2109900001",
			want:     []string{"plate:" + docautodom.DisagreementNotInSource},
		},
		{
			name:     "value never reached the file",
			values:   values,
			source:   source,
			document: "А 111 АА 777\nXTA2109900001",
			want:     []string{"owner:" + docautodom.DisagreementNotInDocument},
		},
		{
			name:     "placeholder survived filling",
			values:   values,
			source:   source,
			document: filled + "\n{{owner}}",
			want:     []string{"owner:" + docautodom.DisagreementPlaceholderLeft},
		},
		{
			name:     "required field is empty",
			values:   map[string]string{"plate": "", "owner": "Иванов Иван", "vin": "XTA2109900001"},
			source:   source,
			document: filled,
			want:     []string{"plate:" + docautodom.DisagreementMissingValue},
		},
		{
			// Documents parsed before source_text existed have no scan to
			// compare with; only the file half can run.
			name:     "no recognised text keeps the file check",
			values:   values,
			source:   "",
			document: "А 111 АА 777",
			want: []string{
				"owner:" + docautodom.DisagreementNotInDocument,
				"vin:" + docautodom.DisagreementNotInDocument,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CompareDocument(verifyFields(), tc.values, tc.source, tc.document)
			gotKeys := make([]string, 0, len(got))
			for _, dis := range got {
				gotKeys = append(gotKeys, dis.Field+":"+dis.Code)
			}
			if strings.Join(gotKeys, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("CompareDocument findings = %v, want %v", gotKeys, tc.want)
			}
			for _, dis := range got {
				if dis.Message == "" {
					t.Fatalf("%s:%s has no message — the protocol would print an empty cell", dis.Field, dis.Code)
				}
			}
		})
	}
}

// A value written with Latin letters and a scan read in Cyrillic (or the other
// way round) must not be reported: the plate the user typed as "A111AA777" is
// the plate the scanner read as "А111АА777".
func TestCompareDocumentFoldsLookalikes(t *testing.T) {
	values := map[string]string{"plate": "A111AA777"}
	fields := []docautodom.Field{{Key: "plate", Required: true}}
	got := CompareDocument(fields, values, "автомобиль А111АА777", "A111AA777")
	if len(got) != 0 {
		t.Fatalf("lookalike spelling reported as %v, want no findings", got)
	}
}

// Whitespace differences (a value wrapped across lines in the template) must
// not be reported either.
func TestCompareDocumentIgnoresWhitespace(t *testing.T) {
	values := map[string]string{"owner": "Иванов Иван Иванович"}
	fields := []docautodom.Field{{Key: "owner"}}
	got := CompareDocument(fields, values, "Владелец:\nИванов\nИван\nИванович", "Иванов Иван\nИванович")
	if len(got) != 0 {
		t.Fatalf("wrapped value reported as %v, want no findings", got)
	}
}
