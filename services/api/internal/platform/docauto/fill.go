// Package docauto implements the format-level work behind the docauto blocks:
// filling a user's DOCX/XLSX template with extracted values, building the JSON
// variant, and calling the OCR/vision providers. It knows nothing about
// projects, permissions or the automation engine — the service layer owns
// those.
package docauto

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// FillRequest is everything one fill needs. Repeats carries the rows extracted
// per repeating group ("items" → one map per row); a form without repeats fills
// exactly like before.
type FillRequest struct {
	Format       docautodom.OutputFormat
	Template     []byte
	JSONTemplate []byte
	Fields       []docautodom.Field
	Values       map[string]string
	Repeats      map[string][]map[string]string
}

// Fill writes values into a template of the given format. DOCX and XLSX are
// edited in place (placeholders become text, the rest of the file — styles,
// tables, headers, footers — stays byte-identical); JSON is built from the
// uploaded structure when the form has one, and from the field list otherwise,
// so a form created before templates were stored keeps working.
func Fill(req FillRequest) ([]byte, error) {
	switch req.Format {
	case docautodom.FormatDOCX:
		template := req.Template
		if len(req.Repeats) > 0 {
			expanded, err := rewriteArchivePart(template, docxBodyPart, func(part []byte) ([]byte, error) {
				return docxExpandRepeats(part, req.Fields, req.Repeats), nil
			})
			if err != nil {
				return nil, err
			}
			template = expanded
		}
		return fillDOCX(template, req.Values)
	case docautodom.FormatXLSX:
		template := req.Template
		if len(req.Repeats) > 0 {
			expanded, err := xlsxExpandRepeats(template, req.Fields, req.Repeats)
			if err != nil {
				return nil, err
			}
			template = expanded
		}
		return fillXLSX(template, req.Values)
	case docautodom.FormatJSON:
		if len(req.JSONTemplate) > 0 {
			return BuildFromTemplate(req.JSONTemplate, req.Fields, req.Values, req.Repeats)
		}
		return buildJSON(req.Fields, req.Values)
	default:
		return nil, fmt.Errorf("%w: unsupported output format %q", docautodom.ErrInvalidInput, req.Format)
	}
}

// expandRecordValues merges one repeat record with the fields' custom
// placeholders, so a template row that uses {{custom}} receives the row's value
// exactly like a scalar token does.
func expandRecordValues(fields []docautodom.Field, record map[string]string) map[string]string {
	out := make(map[string]string, len(record)*2)
	for key, value := range record {
		out[key] = value
	}
	for _, f := range fields {
		if f.Placeholder == "" {
			continue
		}
		if value, ok := record[f.Key]; ok {
			out[f.Placeholder] = value
		}
	}
	return out
}

// MissingTokens reports which of the given tokens do not occur anywhere in the
// template's text parts. Tokens are the placeholder strings Fill replaces
// ("{{key}}" or a field's custom placeholder): a template that lacks one fills
// silently without that value, so the form editor warns about it before a
// version is published. A JSON form has no template and reports none.
func MissingTokens(format docautodom.OutputFormat, template []byte, tokens []string) ([]string, error) {
	if !format.NeedsTemplate() || len(template) == 0 || len(tokens) == 0 {
		return nil, nil
	}
	text, err := templateText(format, template)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, token := range tokens {
		if !strings.Contains(text, token) {
			missing = append(missing, token)
		}
	}
	return missing, nil
}

// templateText joins the visible text of every part Fill would rewrite, one
// paragraph or cell per line, so a placeholder split across runs still reads
// as one token here like it does to the filler.
func templateText(format docautodom.OutputFormat, template []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(template), int64(len(template)))
	if err != nil {
		return "", fmt.Errorf("%w: not a %s archive: %w", docautodom.ErrInvalidInput, format, err)
	}
	var out strings.Builder
	for _, f := range zr.File {
		isText := false
		switch format {
		case docautodom.FormatDOCX:
			isText = isWordTextPart(f.Name)
		case docautodom.FormatXLSX:
			isText = isXLSXTextPart(f.Name)
		}
		if !isText {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("docauto: open %s: %w", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return "", fmt.Errorf("docauto: read %s: %w", f.Name, err)
		}
		if format == docautodom.FormatDOCX {
			for _, p := range docxParagraphRE.FindAll(data, -1) {
				for _, m := range docxTextRE.FindAllSubmatch(p, -1) {
					out.WriteString(unescapeXML(string(m[1])))
				}
				out.WriteByte('\n')
			}
			continue
		}
		for _, m := range xlsxTextRE.FindAllSubmatch(data, -1) {
			out.WriteString(unescapeXML(string(m[1])))
			out.WriteByte('\n')
		}
	}
	return out.String(), nil
}

// --- DOCX ---------------------------------------------------------------------

// Word splits a typed placeholder across runs when the user edited the text
// ({{fi|eld}} as two <w:t>). The paragraph-level rewrite below joins the runs'
// text, substitutes, and writes the result into the first run: formatting of
// that run is kept, later runs in the paragraph become empty. This is the same
// trade-off every lightweight OOXML filler makes; it keeps the document valid
// and does not touch anything outside the paragraph.
var (
	docxParagraphRE = regexp.MustCompile(`(?s)<w:p(?:\s[^>]*)?>.*?</w:p>`)
	docxTextRE      = regexp.MustCompile(`(?s)<w:t(?:\s[^>]*)?>(.*?)</w:t>`)
)

func fillDOCX(template []byte, values map[string]string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(template), int64(len(template)))
	if err != nil {
		return nil, fmt.Errorf("%w: not a docx archive: %w", docautodom.ErrInvalidInput, err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range zr.File {
		if !safeArchiveName(f.Name) {
			return nil, fmt.Errorf("%w: docx entry %q has an unsafe path", docautodom.ErrInvalidInput, f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("docx: open %s: %w", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("docx: read %s: %w", f.Name, err)
		}
		if isWordTextPart(f.Name) {
			data = replaceDOCXPart(data, values)
		}
		hdr := f.FileHeader
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(&hdr)
		if err != nil {
			return nil, fmt.Errorf("docx: write %s: %w", f.Name, err)
		}
		if _, err := w.Write(data); err != nil {
			return nil, fmt.Errorf("docx: write %s: %w", f.Name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("docx: close archive: %w", err)
	}
	return out.Bytes(), nil
}

// isWordTextPart limits substitution to the XML parts that carry visible text.
func isWordTextPart(name string) bool {
	if !strings.HasPrefix(name, "word/") || !strings.HasSuffix(name, ".xml") {
		return false
	}
	base := path.Base(name)
	return base == "document.xml" || base == "footnotes.xml" || base == "endnotes.xml" ||
		strings.HasPrefix(base, "header") || strings.HasPrefix(base, "footer")
}

func replaceDOCXPart(data []byte, values map[string]string) []byte {
	return docxParagraphRE.ReplaceAllFunc(data, func(p []byte) []byte {
		return replaceDOCXParagraph(p, values)
	})
}

func replaceDOCXParagraph(p []byte, values map[string]string) []byte {
	matches := docxTextRE.FindAllSubmatchIndex(p, -1)
	if len(matches) == 0 {
		return p
	}
	var joined strings.Builder
	for _, m := range matches {
		joined.WriteString(unescapeXML(string(p[m[2]:m[3]])))
	}
	plain := joined.String()
	if !strings.Contains(plain, "{{") {
		return p
	}
	replaced := substituteTokens(plain, values)
	if replaced == plain {
		return p
	}
	out := p
	// Rewrite back-to-front so earlier indices stay valid.
	for i := len(matches) - 1; i >= 0; i-- {
		start, end := matches[i][2], matches[i][3]
		value := ""
		if i == 0 {
			value = escapeXML(replaced)
		}
		next := make([]byte, 0, len(out)-(end-start)+len(value))
		next = append(next, out[:start]...)
		next = append(next, value...)
		next = append(next, out[end:]...)
		out = next
	}
	return out
}

// --- XLSX ---------------------------------------------------------------------

var xlsxTextRE = regexp.MustCompile(`(?s)<t(?:\s[^>]*)?>(.*?)</t>`)

func fillXLSX(template []byte, values map[string]string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(template), int64(len(template)))
	if err != nil {
		return nil, fmt.Errorf("%w: not an xlsx archive: %w", docautodom.ErrInvalidInput, err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range zr.File {
		if !safeArchiveName(f.Name) {
			return nil, fmt.Errorf("%w: xlsx entry %q has an unsafe path", docautodom.ErrInvalidInput, f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("xlsx: open %s: %w", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("xlsx: read %s: %w", f.Name, err)
		}
		if isXLSXTextPart(f.Name) {
			data = replaceXLSXPart(data, values)
		}
		hdr := f.FileHeader
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(&hdr)
		if err != nil {
			return nil, fmt.Errorf("xlsx: write %s: %w", f.Name, err)
		}
		if _, err := w.Write(data); err != nil {
			return nil, fmt.Errorf("xlsx: write %s: %w", f.Name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("xlsx: close archive: %w", err)
	}
	return out.Bytes(), nil
}

// isXLSXTextPart covers shared strings and the inline-string cells of every
// sheet. Numbers live in <v> cells and never hold a placeholder.
func isXLSXTextPart(name string) bool {
	if name == "xl/sharedStrings.xml" {
		return true
	}
	return strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml")
}

func replaceXLSXPart(data []byte, values map[string]string) []byte {
	return xlsxTextRE.ReplaceAllFunc(data, func(raw []byte) []byte {
		m := xlsxTextRE.FindSubmatch(raw)
		if len(m) < 2 {
			return raw
		}
		text := unescapeXML(string(m[1]))
		if !strings.Contains(text, "{{") {
			return raw
		}
		replaced := substituteTokens(text, values)
		if replaced == text {
			return raw
		}
		open := raw[:bytes.IndexByte(raw, '>')+1]
		return append(append(open, escapeXML(replaced)...), []byte("</t>")...)
	})
}

// --- JSON ---------------------------------------------------------------------

// buildJSON emits one object per form, in the form's field order, with numbers
// and booleans typed so downstream consumers do not have to re-parse strings.
func buildJSON(fields []docautodom.Field, values map[string]string) ([]byte, error) {
	obj := make(map[string]any, len(fields))
	for _, f := range fields {
		v := strings.TrimSpace(values[f.Key])
		switch f.Type {
		case docautodom.FieldNumber:
			if n, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64); err == nil && v != "" {
				obj[f.Key] = n
				continue
			}
		case docautodom.FieldBool:
			if b, err := strconv.ParseBool(v); err == nil && v != "" {
				obj[f.Key] = b
				continue
			}
		}
		obj[f.Key] = v
	}
	return json.MarshalIndent(obj, "", "  ")
}

// --- helpers ------------------------------------------------------------------

// substituteTokens replaces every {{key}} present in values. Unknown tokens
// are left untouched on purpose: a typo in a template should be visible in the
// output, not silently blanked.
func substituteTokens(text string, values map[string]string) string {
	if !strings.Contains(text, "{{") {
		return text
	}
	out := text
	for key, value := range values {
		out = strings.ReplaceAll(out, "{{"+key+"}}", value)
	}
	return out
}

var xmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&apos;",
)

var xmlUnescaper = strings.NewReplacer(
	"&lt;", "<",
	"&gt;", ">",
	"&quot;", `"`,
	"&apos;", "'",
	"&#39;", "'",
	"&amp;", "&",
)

func escapeXML(s string) string   { return xmlEscaper.Replace(s) }
func unescapeXML(s string) string { return xmlUnescaper.Replace(s) }

// safeArchiveName rejects entry names that could escape an extraction root:
// absolute paths, backslashes and .. segments. The filler never touches the
// filesystem itself, but the produced document is handed back to callers that
// may unzip it.
func safeArchiveName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}
