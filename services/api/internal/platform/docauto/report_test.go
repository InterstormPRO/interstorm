package docauto

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// The protocol is read back with the same text extractor the verification
// block itself uses, so a file Word could not open would fail here too.
func TestBuildReportDOCX(t *testing.T) {
	rows := []ReportRow{
		{Field: "Гос. номер (plate)", Value: "В 222 ВВ 777", Problem: "значение отсутствует в распознанном тексте скана"},
		{Field: "Владелец (owner)", Value: "Иванов <Иван>", Problem: "значение не попало в заполненный документ"},
	}
	data, err := BuildReportDOCX(ReportTitle,
		[]string{"Форма: Заявление (версия 3)", "Проверено: 02.12.2026 10:30", "Расхождений: 2"},
		rows, "Требуется ручная сверка.")
	if err != nil {
		t.Fatalf("BuildReportDOCX: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("report is not a zip archive: %v", err)
	}
	names := make(map[string]bool, len(zr.File))
	for _, f := range zr.File {
		// The report is handed to a user and may be unzipped by them, so
		// every entry name goes through the filler's own path check.
		if !safeArchiveName(f.Name) {
			t.Fatalf("report has an unsafe entry name %q", f.Name)
		}
		names[f.Name] = true
	}
	for _, want := range []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml"} {
		if !names[want] {
			t.Fatalf("report lacks the %s part, has %v", want, names)
		}
	}

	text, err := ExtractText(docautodom.FormatDOCX, data)
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	for _, want := range []string{
		ReportTitle,
		"Форма: Заявление (версия 3)",
		"Гос. номер (plate)",
		"В 222 ВВ 777",
		"Иванов <Иван>",
		"значение не попало в заполненный документ",
		"Требуется ручная сверка.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("report text lacks %q:\n%s", want, text)
		}
	}
}

// A JSON form has no template, but its filled file is still checkable: the
// extractor returns the body and the comparison runs over it.
func TestExtractTextJSON(t *testing.T) {
	body := []byte("{\n  \"plate\": \"А 111 АА 777\"\n}")
	text, err := ExtractText(docautodom.FormatJSON, body)
	if err != nil {
		t.Fatalf("ExtractText: %v", err)
	}
	if !strings.Contains(text, "А 111 АА 777") {
		t.Fatalf("ExtractText(json) = %q, want the body", text)
	}
}
