// Package ingest turns uploaded files into the plain text the knowledge base
// chunker splits. It owns MIME detection, per-format text extraction and the
// whitespace normalisation every format funnels through, and deliberately has
// no database, storage or HTTP dependencies so each rule is unit-testable
// without infrastructure.
//
// Supported formats (see the customer's phase-4 spec):
//
//	text/plain, text/markdown, text/csv, application/json — read directly
//	text/html                                            — tags stripped, entities decoded
//	application/pdf                                      — pure-Go text extraction
//	.docx (OOXML wordprocessing)                         — zip + word/document.xml
//
// PDF parsing uses github.com/ledongthuc/pdf (MIT). It extracts embedded text
// only: a scanned PDF has no text layer and fails with ErrNoText rather than
// returning an empty document. OCR is explicitly out of scope.
package ingest

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// ErrUnsupported marks a file whose type the ingest pipeline cannot parse.
// Ingestion maps it to a document status of "failed" with a readable message
// instead of retrying, because retrying cannot change the outcome.
var ErrUnsupported = errors.New("ingest: unsupported file type")

// ErrNoText means the format was recognised but no text could be extracted —
// a scanned PDF, an empty document, or a corrupt archive.
var ErrNoText = errors.New("ingest: document contains no extractable text")

// MaxInputBytes bounds what Parse will look at. Uploads are checked against
// the same limit by the knowledge service before any bytes are read.
const MaxInputBytes = 20 << 20 // 20 MiB

// Result is the outcome of parsing one file.
type Result struct {
	// Text is normalised plain text: "\n\n" between paragraphs, no CRLF, no
	// trailing spaces, no runs of three or more blank lines.
	Text string
	// Title is the document's human name: the file name without its
	// extension, or the first Markdown/HTML heading when it has one.
	Title string
	// MIME is the resolved media type after sniffing, e.g. "application/pdf".
	MIME string
}

// Parse detects the format of one file and extracts its text.
//
// name is the original file name (used for the extension fallback and the
// title), contentType is whatever the upload declared (often empty or
// "application/octet-stream"; both fall back to sniffing and the extension).
func Parse(name, contentType string, data []byte) (*Result, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: file is empty", ErrNoText)
	}
	if len(data) > MaxInputBytes {
		return nil, fmt.Errorf("%w: %d bytes exceeds the %d byte limit", ErrUnsupported, len(data), MaxInputBytes)
	}

	mimeType := resolveMIME(name, contentType, data)
	var (
		text string
		err  error
	)
	switch mimeType {
	case "application/pdf":
		text, err = parsePDF(data)
	case docxMIME:
		text, err = parseDOCX(data)
	case "text/html", "application/xhtml+xml":
		text, err = parseHTML(data)
	case "text/plain", "text/markdown", "text/x-markdown", "text/csv", "text/tab-separated-values", "application/json":
		text, err = parseText(data)
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, mimeType)
	}
	if err != nil {
		return nil, err
	}

	text = NormalizeText(text)
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) {
		return nil, ErrNoText
	}
	return &Result{Text: text, Title: documentTitle(name, text), MIME: mimeType}, nil
}

// SupportedMIME reports whether an upload will be ingested, so handlers and
// the UI can reject a file before uploading it.
func SupportedMIME(name, contentType string, sniff []byte) bool {
	switch resolveMIME(name, contentType, sniff) {
	case "application/pdf", docxMIME, "text/html", "application/xhtml+xml",
		"text/plain", "text/markdown", "text/x-markdown", "text/csv",
		"text/tab-separated-values", "application/json":
		return true
	}
	return false
}

const docxMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

// resolveMIME prefers a declared, specific media type, then content sniffing,
// then the file extension. Browsers commonly send "" or octet-stream for
// documents, so neither is trusted on its own.
func resolveMIME(name, contentType string, data []byte) string {
	declared := ""
	if contentType != "" {
		if mt, _, err := mime.ParseMediaType(contentType); err == nil {
			declared = strings.ToLower(mt)
		}
	}
	if declared != "" && declared != "application/octet-stream" {
		return declared
	}

	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".md", ".markdown":
		return "text/markdown"
	case ".txt", ".log", ".csv", ".tsv", ".json", ".yaml", ".yml":
		// Sniffed text/plain is fine for these; keep the concrete type for
		// CSV/JSON so the stored document records what it really was.
		switch ext {
		case ".csv":
			return "text/csv"
		case ".tsv":
			return "text/tab-separated-values"
		case ".json":
			return "application/json"
		}
		return "text/plain"
	case ".html", ".htm":
		return "text/html"
	case ".pdf":
		return "application/pdf"
	case ".docx":
		return docxMIME
	}

	sniffed := http.DetectContentType(data)
	if mt, _, err := mime.ParseMediaType(sniffed); err == nil {
		if mt == "application/zip" && isDOCX(data) {
			return docxMIME
		}
		return mt
	}
	return sniffed
}

func parseText(data []byte) (string, error) {
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%w: not valid UTF-8", ErrUnsupported)
	}
	return string(data), nil
}

// parseHTML drops script/style content and tags, keeps block boundaries as
// line breaks, and decodes character references. The result is plain text for
// chunking; the original HTML is irrelevant to retrieval.
func parseHTML(data []byte) (string, error) {
	s := string(data)
	// RE2 has no backreferences, so script and style are stripped separately.
	for _, re := range scriptStyleRes {
		s = re.ReplaceAllString(s, " ")
	}
	s = blockTagRe.ReplaceAllString(s, "\n")
	s = tagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return s, nil
}

var (
	scriptStyleRes = []*regexp.Regexp{
		regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>`),
		regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style\s*>`),
	}
	blockTagRe = regexp.MustCompile(`(?i)</?(p|div|br|li|ul|ol|tr|table|section|article|header|footer|h[1-6]|blockquote|pre)\b[^>]*>`)
	tagRe      = regexp.MustCompile(`(?s)<[^>]*>`)
)

// parseDOCX reads word/document.xml and reconstructs paragraphs: w:p and w:br
// end a line, w:tab is a tab, and text lives in w:t. Heading styles become
// Markdown-style "#" prefixes, which the chunker uses as section boundaries.
// No third-party OOXML dependency is involved — a ZIP plus encoding/xml is
// enough for text extraction.
func parseDOCX(data []byte) (string, error) {
	// Entries are matched by their exact, constant name and read in memory;
	// nothing is ever written to disk, so archive paths cannot escape a
	// destination directory.
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("%w: not a valid .docx archive: %v", ErrNoText, err)
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrNoText, err)
		}
		defer rc.Close()
		return docxText(rc)
	}
	return "", fmt.Errorf("%w: word/document.xml is missing", ErrNoText)
}

// isDOCX distinguishes a .docx from any other ZIP archive (a renamed .zip, an
// .xlsx) by the presence of the main wordprocessing part.
func isDOCX(data []byte) bool {
	if len(data) < 4 || data[0] != 'P' || data[1] != 'K' {
		return false
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			return true
		}
	}
	return false
}

func docxText(r io.Reader) (string, error) {
	dec := xml.NewDecoder(r)
	var (
		b        strings.Builder
		heading  string
		inText   bool
		paraText strings.Builder
	)
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrNoText, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				inText = true
			case "tab":
				paraText.WriteByte('\t')
			case "br":
				paraText.WriteByte('\n')
			case "pStyle":
				heading = docxHeading(t)
			case "p":
				heading = ""
				paraText.Reset()
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				text := strings.TrimSpace(paraText.String())
				if text != "" {
					if heading != "" {
						b.WriteString(strings.Repeat("#", int(heading[0]-'0')) + " ")
					}
					b.WriteString(text)
					b.WriteString("\n\n")
				}
				heading = ""
				paraText.Reset()
			}
		case xml.CharData:
			if inText {
				paraText.Write(t)
			}
		}
	}
	return b.String(), nil
}

// docxHeading maps a paragraph style to a Markdown heading level (0 = body).
func docxHeading(t xml.StartElement) string {
	for _, a := range t.Attr {
		if a.Name.Local != "val" {
			continue
		}
		v := strings.ToLower(a.Value)
		v = strings.TrimPrefix(v, "heading")
		v = strings.TrimSpace(v)
		switch v {
		case "1", "2", "3", "4", "5", "6":
			return v
		}
	}
	return ""
}

// parsePDF extracts the text layer of every page, in page order. It is
// defensive about malformed files: the library panics on some broken
// cross-reference tables, and a panic in one document must never take the
// ingestion worker down.
func parsePDF(data []byte) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			text = ""
			err = fmt.Errorf("%w: malformed PDF: %v", ErrNoText, r)
		}
	}()

	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNoText, err)
	}
	var b strings.Builder
	for i := 1; i <= reader.NumPage(); i++ {
		page := reader.Page(i)
		if page.V.Kind() == pdf.Null {
			continue
		}
		pageText, pageErr := page.GetPlainText(nil)
		if pageErr != nil {
			// One unreadable page should not discard the rest of the file.
			continue
		}
		if strings.TrimSpace(pageText) == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(pageText)
	}
	return b.String(), nil
}

// NormalizeText canonicalises line endings and whitespace so chunk boundaries
// do not depend on the source format's conventions.
func NormalizeText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		line = strings.TrimRight(line, " \t")
		if line == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// documentTitle prefers a leading Markdown/HTML heading, falling back to the
// file name without its extension.
func documentTitle(name, text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if h := headingText(line); h != "" {
			return h
		}
		if line != "" {
			break
		}
	}
	base := filepath.Base(name)
	if ext := filepath.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	if base == "" || base == "." {
		return "document"
	}
	return base
}
