package docauto

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"time"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// ExtractText returns the visible text of a document the fill block produced.
// DOCX and XLSX are read exactly the way the filler reads a template (one
// paragraph or cell per line, so a value split across runs still reads as one
// string); a JSON document is its own text.
func ExtractText(format docautodom.OutputFormat, data []byte) (string, error) {
	if format == docautodom.FormatJSON {
		return string(data), nil
	}
	if !format.NeedsTemplate() {
		return "", fmt.Errorf("%w: unsupported output format %q", docautodom.ErrInvalidInput, format)
	}
	return templateText(format, data)
}

// ReportRow is one line of the протокол разногласий: which field, the value in
// question and what is wrong with it.
type ReportRow struct {
	Field   string
	Value   string
	Problem string
}

// BuildReportDOCX renders the протокол разногласий as a minimal DOCX: a title,
// the header lines, a three-column table and a closing note. It is built from
// scratch rather than from the form's template, so a JSON form — which has no
// template at all — gets the same protocol as a docx one.
func BuildReportDOCX(title string, header []string, rows []ReportRow, footer string) ([]byte, error) {
	var body strings.Builder
	body.WriteString(docxParagraphXML(title, true, 32))
	for _, line := range header {
		body.WriteString(docxParagraphXML(line, false, 20))
	}
	body.WriteString(docxTable(rows))
	if footer != "" {
		body.WriteString(docxParagraphXML(footer, false, 20))
	}
	// Word wants the body to end with a paragraph once a table has been
	// written; an empty one keeps the table from touching the section mark.
	body.WriteString("<w:p/>")

	document := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		body.String() + docxSectPr + `</w:body></w:document>`

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, part := range []struct{ name, body string }{
		{"[Content_Types].xml", docxContentTypesXML},
		{"_rels/.rels", docxRootRelsXML},
		{"word/document.xml", document},
	} {
		w, err := zw.Create(part.name)
		if err != nil {
			return nil, fmt.Errorf("docauto: build report: %w", err)
		}
		if _, err := w.Write([]byte(part.body)); err != nil {
			return nil, fmt.Errorf("docauto: build report: %w", err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("docauto: build report: %w", err)
	}
	return out.Bytes(), nil
}

const docxSectPr = `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/>` +
	`<w:pgMar w:top="1134" w:right="850" w:bottom="1134" w:left="1701" w:header="708" w:footer="708" w:gutter="0"/>` +
	`</w:sectPr>`

const docxContentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
	`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
	`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
	`<Default Extension="xml" ContentType="application/xml"/>` +
	`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>` +
	`</Types>`

const docxRootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
	`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>` +
	`</Relationships>`

func docxParagraphXML(text string, bold bool, size int) string {
	if strings.TrimSpace(text) == "" {
		return "<w:p/>"
	}
	var props strings.Builder
	props.WriteString("<w:rPr>")
	if bold {
		props.WriteString("<w:b/>")
	}
	fmt.Fprintf(&props, `<w:sz w:val="%d"/><w:szCs w:val="%d"/>`, size, size)
	props.WriteString("</w:rPr>")
	return `<w:p><w:pPr><w:spacing w:after="120"/></w:pPr><w:r>` + props.String() +
		`<w:t xml:space="preserve">` + escapeXML(text) + `</w:t></w:r></w:p>`
}

func docxTable(rows []ReportRow) string {
	var b strings.Builder
	b.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="0" w:type="auto"/><w:tblBorders>` +
		`<w:top w:val="single" w:sz="4" w:space="0" w:color="808080"/>` +
		`<w:left w:val="single" w:sz="4" w:space="0" w:color="808080"/>` +
		`<w:bottom w:val="single" w:sz="4" w:space="0" w:color="808080"/>` +
		`<w:right w:val="single" w:sz="4" w:space="0" w:color="808080"/>` +
		`<w:insideH w:val="single" w:sz="4" w:space="0" w:color="808080"/>` +
		`<w:insideV w:val="single" w:sz="4" w:space="0" w:color="808080"/>` +
		`</w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="3200"/><w:gridCol w:w="3200"/><w:gridCol w:w="4600"/></w:tblGrid>`)
	b.WriteString(docxTableRow([]string{"Поле", "Значение", "Замечание"}, true))
	for _, row := range rows {
		b.WriteString(docxTableRow([]string{row.Field, row.Value, row.Problem}, false))
	}
	b.WriteString(`</w:tbl>`)
	return b.String()
}

func docxTableRow(cells []string, header bool) string {
	var b strings.Builder
	b.WriteString("<w:tr>")
	for _, cell := range cells {
		b.WriteString(`<w:tc><w:tcPr><w:tcW w:w="0" w:type="auto"/></w:tcPr>`)
		b.WriteString(docxParagraphXML(cell, header, 18))
		b.WriteString("</w:tc>")
	}
	b.WriteString("</w:tr>")
	return b.String()
}

// ReportTitle is the protocol's heading.
const ReportTitle = "Протокол разногласий"

// ReportFileName is the DOCX protocol's attachment name.
const ReportFileName = "docauto-disagreements.docx"

// VerificationFileName is the JSON check record's attachment name. It is
// written on every run, including a clean one.
const VerificationFileName = "docauto-verification.json"

// ReportCheckedAt formats the check time the protocol header shows.
func ReportCheckedAt(at time.Time) string {
	return at.Format("02.01.2006 15:04")
}
