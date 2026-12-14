package ingest

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestParsePlainTextFormats(t *testing.T) {
	tests := []struct {
		name        string
		fileName    string
		contentType string
		data        string
		wantMIME    string
		wantText    string
	}{
		{
			name:     "txt by extension",
			fileName: "notes.txt",
			data:     "First line.\r\n\r\n\r\n\r\nSecond line.  \r\n",
			wantMIME: "text/plain",
			wantText: "First line.\n\nSecond line.",
		},
		{
			name:     "markdown keeps headings",
			fileName: "guide.md",
			data:     "# Guide\n\nIntro.\n\n## Setup\n\nSteps.",
			wantMIME: "text/markdown",
			wantText: "# Guide\n\nIntro.\n\n## Setup\n\nSteps.",
		},
		{
			name:        "csv keeps rows",
			fileName:    "data.csv",
			contentType: "text/csv; charset=utf-8",
			data:        "name,value\nalpha,1\n",
			wantMIME:    "text/csv",
			wantText:    "name,value\nalpha,1",
		},
		{
			name:     "json by extension",
			fileName: "config.json",
			data:     `{"key": "value"}`,
			wantMIME: "application/json",
			wantText: `{"key": "value"}`,
		},
		{
			name:        "html strips tags and decodes entities",
			fileName:    "page.html",
			contentType: "text/html",
			data:        `<html><head><style>p{}</style><script>alert(1)</script></head><body><h1>Title</h1><p>Tom &amp; Jerry</p><p>Second</p></body></html>`,
			wantMIME:    "text/html",
			wantText:    "Title\n\nTom & Jerry\n\nSecond",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := Parse(tt.fileName, tt.contentType, []byte(tt.data))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if res.MIME != tt.wantMIME {
				t.Fatalf("MIME = %q, want %q", res.MIME, tt.wantMIME)
			}
			if res.Text != tt.wantText {
				t.Fatalf("Text = %q, want %q", res.Text, tt.wantText)
			}
		})
	}
}

func TestParseTitleFromHeadingThenFileName(t *testing.T) {
	res, err := Parse("plan.md", "text/markdown", []byte("# Quarter plan\n\nBody."))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if res.Title != "Quarter plan" {
		t.Fatalf("Title = %q, want the heading", res.Title)
	}

	res, err = Parse("release-notes.txt", "text/plain", []byte("Plain body without a heading."))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if res.Title != "release-notes" {
		t.Fatalf("Title = %q, want the file name without extension", res.Title)
	}
}

func TestParseDOCX(t *testing.T) {
	data := buildDOCX(t, []docxPara{
		{text: "Architecture", heading: 1},
		{text: "The API owns all state changes."},
		{text: "Ingestion runs in a background worker."},
	})
	res, err := Parse("design.docx", "", data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if res.MIME != docxMIME {
		t.Fatalf("MIME = %q, want %q (sniffed without a declared type)", res.MIME, docxMIME)
	}
	for _, want := range []string{"# Architecture", "The API owns all state changes.", "Ingestion runs in a background worker."} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("text is missing %q:\n%s", want, res.Text)
		}
	}
	if res.Title != "Architecture" {
		t.Fatalf("Title = %q, want the heading", res.Title)
	}
}

func TestParsePDF(t *testing.T) {
	pages := []string{
		"Page one introduces the knowledge base.",
		"Page two describes ingestion.",
		"Page three covers chunking.",
		"Page four explains embeddings.",
		"Page five summarises retrieval.",
	}
	data := buildPDF(pages)
	res, err := Parse("handbook.pdf", "application/pdf", data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if res.MIME != "application/pdf" {
		t.Fatalf("MIME = %q, want application/pdf", res.MIME)
	}
	for _, page := range pages {
		if !strings.Contains(res.Text, page) {
			t.Fatalf("extracted text is missing %q:\n%s", page, res.Text)
		}
	}
	if res.Title != "handbook" {
		t.Fatalf("Title = %q, want the file name", res.Title)
	}
}

func TestParseRejects(t *testing.T) {
	t.Run("unsupported type", func(t *testing.T) {
		_, err := Parse("sheet.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", []byte("PK\x03\x04not really"))
		if !errors.Is(err, ErrUnsupported) {
			t.Fatalf("err = %v, want ErrUnsupported", err)
		}
	})
	t.Run("empty file", func(t *testing.T) {
		_, err := Parse("empty.txt", "text/plain", nil)
		if !errors.Is(err, ErrNoText) {
			t.Fatalf("err = %v, want ErrNoText", err)
		}
	})
	t.Run("blank file", func(t *testing.T) {
		_, err := Parse("blank.md", "text/markdown", []byte("\n\n   \n"))
		if !errors.Is(err, ErrNoText) {
			t.Fatalf("err = %v, want ErrNoText", err)
		}
	})
	t.Run("binary disguised as text", func(t *testing.T) {
		_, err := Parse("blob.txt", "text/plain", []byte{0xff, 0xfe, 0x00})
		if !errors.Is(err, ErrUnsupported) {
			t.Fatalf("err = %v, want ErrUnsupported", err)
		}
	})
	t.Run("corrupt zip declared as docx", func(t *testing.T) {
		_, err := Parse("broken.docx", docxMIME, []byte("PK\x03\x04nope"))
		if !errors.Is(err, ErrNoText) {
			t.Fatalf("err = %v, want ErrNoText", err)
		}
	})
	t.Run("oversize input", func(t *testing.T) {
		_, err := Parse("big.txt", "text/plain", make([]byte, MaxInputBytes+1))
		if !errors.Is(err, ErrUnsupported) {
			t.Fatalf("err = %v, want ErrUnsupported", err)
		}
	})
}

func TestSupportedMIME(t *testing.T) {
	cases := []struct {
		name, contentType string
		data              []byte
		want              bool
	}{
		{"a.pdf", "", []byte("%PDF-1.4"), true},
		{"a.md", "", []byte("# Title"), true},
		{"a.docx", docxMIME, []byte("PK"), true},
		{"a.png", "image/png", []byte("\x89PNG\r\n\x1a\n"), false},
		{"a.zip", "application/zip", []byte("PK\x03\x04"), false},
	}
	for _, c := range cases {
		if got := SupportedMIME(c.name, c.contentType, c.data); got != c.want {
			t.Fatalf("SupportedMIME(%q, %q) = %v, want %v", c.name, c.contentType, got, c.want)
		}
	}
}

func TestNormalizeText(t *testing.T) {
	got := NormalizeText("a  \r\n\r\n\r\n\r\nb\r\n")
	if got != "a\n\nb" {
		t.Fatalf("NormalizeText = %q", got)
	}
}

// docxPara is one paragraph of the synthetic .docx built below.
type docxPara struct {
	text    string
	heading int
}

// buildDOCX writes a minimal but valid wordprocessing document: one ZIP entry,
// word/document.xml, in the namespace Word itself uses.
func buildDOCX(t *testing.T, paras []docxPara) []byte {
	t.Helper()
	var body strings.Builder
	body.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	for _, p := range paras {
		body.WriteString("<w:p>")
		if p.heading > 0 {
			fmt.Fprintf(&body, `<w:pPr><w:pStyle w:val="Heading%d"/></w:pPr>`, p.heading)
		}
		fmt.Fprintf(&body, `<w:r><w:t xml:space="preserve">%s</w:t></w:r></w:p>`, xmlEscape(p.text))
	}
	body.WriteString("</w:body></w:document>")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := w.Write([]byte(body.String())); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

// buildPDF writes a minimal, standards-shaped PDF with one text line per page.
// The test suite needs a real multi-page PDF to prove extraction works; a
// checked-in binary fixture would be harder to review than this generator.
func buildPDF(pageTexts []string) []byte {
	var buf bytes.Buffer
	offsets := make(map[int]int, 4+2*len(pageTexts))
	writeObj := func(num int, body string) {
		offsets[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}

	buf.WriteString("%PDF-1.4\n")

	kids := make([]string, len(pageTexts))
	for i := range pageTexts {
		kids[i] = fmt.Sprintf("%d 0 R", 4+2*i)
	}
	writeObj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	writeObj(2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pageTexts)))
	writeObj(3, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")

	for i, text := range pageTexts {
		content := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", pdfEscape(text))
		writeObj(5+2*i, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
		writeObj(4+2*i, fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "+
				"/Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i))
	}

	maxObj := 3 + 2*len(pageTexts)
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", maxObj+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= maxObj; i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", maxObj+1, xref)
	return buf.Bytes()
}

func pdfEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(s)
}
