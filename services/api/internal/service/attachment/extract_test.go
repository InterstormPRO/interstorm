package attachmentsvc

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// The extractor is the only reason a chat turn without a sandbox can say
// anything about a file, so its contract matters: every format answers with a
// status, and no format is ever allowed to fail an upload.

// fakePDF drives the doc-worker path. delay makes the ctx deadline observable
// without waiting out the real fifteen seconds.
type fakePDF struct {
	configured bool
	text       string
	err        error
	ocrText    string
	ocrErr     error
	delay      time.Duration
	pdfCalls   int
	ocrCalls   int
}

func (f *fakePDF) Configured() bool { return f.configured }

func (f *fakePDF) PDFWords(ctx context.Context, _ []byte) (platformdocauto.OCRResult, error) {
	f.pdfCalls++
	if err := f.wait(ctx); err != nil {
		return platformdocauto.OCRResult{}, err
	}
	if f.err != nil {
		return platformdocauto.OCRResult{}, f.err
	}
	return platformdocauto.OCRResult{Text: f.text}, nil
}

func (f *fakePDF) Recognize(ctx context.Context, _ []byte, _ string) (platformdocauto.OCRResult, error) {
	f.ocrCalls++
	if err := f.wait(ctx); err != nil {
		return platformdocauto.OCRResult{}, err
	}
	if f.ocrErr != nil {
		return platformdocauto.OCRResult{}, f.ocrErr
	}
	return platformdocauto.OCRResult{Text: f.ocrText}, nil
}

func (f *fakePDF) wait(ctx context.Context) error {
	if f.delay <= 0 {
		return nil
	}
	timer := time.NewTimer(f.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// fakeVision drives the picture-transcription path.
type fakeVision struct {
	available bool
	text      string
	err       error
	delay     time.Duration
	calls     int
}

func (f *fakeVision) Available() bool { return f.available }

func (f *fakeVision) Transcribe(ctx context.Context, _ []byte, _ string) (string, error) {
	f.calls++
	if f.delay > 0 {
		timer := time.NewTimer(f.delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-timer.C:
		}
	}
	if f.err != nil {
		return "", f.err
	}
	return f.text, nil
}

func TestExtractTextLikeFormats(t *testing.T) {
	e := NewExtractor(nil, nil)

	cases := []struct {
		fileName string
		data     string
		want     string
	}{
		{fileName: "notes.txt", data: "hello\r\nworld", want: "hello\nworld"},
		{fileName: "README.md", data: "# Title\n\tindented", want: "# Title\n    indented"},
		{fileName: "export.csv", data: "a,b\r\nc,d", want: "a,b\nc,d"},
		{fileName: "events.jsonl", data: `{"k":1}` + "\n", want: `{"k":1}` + "\n"},
		{fileName: "config.yaml", data: "key: value", want: "key: value"},
		{fileName: "UPPER.SQL", data: "SELECT 1", want: "SELECT 1"},
		// A tracker export dumped from a Windows console arrives with invalid
		// bytes; each one becomes a space rather than U+FFFD litter in the prompt.
		{fileName: "log.txt", data: "ok \xff\xfe end", want: "ok    end"},
		// Nul bytes would truncate the value at the database and in every tool
		// downstream, so they are dropped outright.
		{fileName: "clean.txt", data: "a\x00b", want: "ab"},
	}

	for _, tc := range cases {
		t.Run(tc.fileName, func(t *testing.T) {
			text, status := e.Extract(t.Context(), tc.fileName, "text/plain", []byte(tc.data))
			if status != attachmentdom.ExtractReady {
				t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractReady)
			}
			if text != tc.want {
				t.Fatalf("text = %q, want %q", text, tc.want)
			}
		})
	}
}

func TestExtractCapsStoredText(t *testing.T) {
	e := NewExtractor(nil, nil)
	// The full text is stored, the runner trims it to the turn budget; only this
	// column's own bound is checked here.
	text, status := e.Extract(t.Context(), "big.txt", "text/plain", []byte(strings.Repeat("пк", attachmentdom.MaxStoredExtractChars)))
	if status != attachmentdom.ExtractReady {
		t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractReady)
	}
	if got := len([]rune(text)); got != attachmentdom.MaxStoredExtractChars+1 {
		t.Fatalf("stored %d runes, want the cap plus the ellipsis", got)
	}
	if !strings.HasSuffix(text, "…") {
		t.Fatal("a clamped text must read as clamped")
	}
	// Cutting on a byte boundary would leave half a character behind.
	if strings.ContainsRune(text, utf8.RuneError) {
		t.Fatal("clamping must not split a rune")
	}
}

func TestExtractHTML(t *testing.T) {
	e := NewExtractor(nil, nil)

	text, status := e.Extract(t.Context(), "page.html", "text/html",
		[]byte("<html><head><title>Vendor terms</title></head><body><p>Payment is net 30.</p></body></html>"))
	if status != attachmentdom.ExtractReady || !strings.Contains(text, "Payment is net 30.") {
		t.Fatalf("got (%q, %q), want the visible paragraph", text, status)
	}

	// A page with no prose is a genuine failure to read it, not an unsupported
	// format: the chip says "could not extract".
	if _, status := e.Extract(t.Context(), "empty.htm", "text/html", []byte("<html></html>")); status != attachmentdom.ExtractFailed {
		t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractFailed)
	}
}

// zipWith builds the smallest archive the readers under test accept.
func zipWith(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestExtractOfficeDocuments(t *testing.T) {
	e := NewExtractor(nil, nil)

	// A real DOCX, built by the same code that writes the protocol reports, so
	// the test reads what a user would upload rather than a fixture nobody has.
	docx, err := platformdocauto.BuildReportDOCX("Purchase order", []string{"Vendor: Acme"},
		[]platformdocauto.ReportRow{{Field: "Total", Value: "120 EUR", Problem: "missing PO"}}, "Signed")
	if err != nil {
		t.Fatalf("BuildReportDOCX: %v", err)
	}
	text, status := e.Extract(t.Context(), "order.docx", "", docx)
	if status != attachmentdom.ExtractReady {
		t.Fatalf("docx status = %q, want %q", status, attachmentdom.ExtractReady)
	}
	for _, want := range []string{"Purchase order", "Vendor: Acme", "120 EUR"} {
		if !strings.Contains(text, want) {
			t.Fatalf("docx text %q lacks %q", text, want)
		}
	}

	xlsx := zipWith(t, map[string]string{
		"xl/sharedStrings.xml":     `<?xml version="1.0"?><sst><si><t>Invoice number</t></si><si><t>INV-2041</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet/>`,
		"docProps/thumbnail.jpeg":  "not text",
		"[Content_Types].xml":      `<Types/>`,
	})
	text, status = e.Extract(t.Context(), "tracker.xlsx", "", xlsx)
	if status != attachmentdom.ExtractReady || !strings.Contains(text, "INV-2041") {
		t.Fatalf("xlsx got (%q, %q)", text, status)
	}
	if strings.Contains(text, "not text") {
		t.Fatal("only the text parts of a workbook belong in the extraction")
	}

	// A file that claims an Office extension but is not an archive: reported as
	// a failure to read, and the upload still stands.
	for _, name := range []string{"broken.docx", "broken.xlsx"} {
		if _, status := e.Extract(t.Context(), name, "", []byte("this is not a zip")); status != attachmentdom.ExtractFailed {
			t.Errorf("%s status = %q, want %q", name, status, attachmentdom.ExtractFailed)
		}
	}
}

func TestExtractPDF(t *testing.T) {
	t.Run("no worker configured", func(t *testing.T) {
		e := NewExtractor(&fakePDF{configured: false}, nil)
		if _, status := e.Extract(t.Context(), "spec.pdf", "application/pdf", []byte("%PDF")); status != attachmentdom.ExtractSkipped {
			t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractSkipped)
		}
	})

	t.Run("digital text layer", func(t *testing.T) {
		pdf := &fakePDF{configured: true, text: "Chapter one\r\ntext"}
		e := NewExtractor(pdf, nil)
		text, status := e.Extract(t.Context(), "spec.pdf", "application/pdf", []byte("%PDF"))
		if status != attachmentdom.ExtractReady || text != "Chapter one\ntext" {
			t.Fatalf("got (%q, %q)", text, status)
		}
		// OCR is the fallback, so a PDF that already has text must not pay for
		// a second round trip.
		if pdf.ocrCalls != 0 {
			t.Fatalf("Recognize called %d times for a digital PDF", pdf.ocrCalls)
		}
	})

	t.Run("scan falls back to OCR", func(t *testing.T) {
		pdf := &fakePDF{configured: true, text: "   ", ocrText: "scanned amount: 120"}
		e := NewExtractor(pdf, nil)
		text, status := e.Extract(t.Context(), "scan.pdf", "application/pdf", []byte("%PDF"))
		if status != attachmentdom.ExtractReady || text != "scanned amount: 120" {
			t.Fatalf("got (%q, %q)", text, status)
		}
	})

	t.Run("scan with no words at all", func(t *testing.T) {
		pdf := &fakePDF{configured: true, text: "", ocrText: ""}
		e := NewExtractor(pdf, nil)
		if _, status := e.Extract(t.Context(), "blank.pdf", "application/pdf", []byte("%PDF")); status != attachmentdom.ExtractFailed {
			t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractFailed)
		}
	})

	t.Run("worker unreachable is not the user's fault", func(t *testing.T) {
		pdf := &fakePDF{configured: true, err: errors.New("dial tcp: connection refused"), ocrErr: docautodom.ErrProviderNotConfigured}
		e := NewExtractor(pdf, nil)
		if _, status := e.Extract(t.Context(), "spec.pdf", "application/pdf", []byte("%PDF")); status != attachmentdom.ExtractSkipped {
			t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractSkipped)
		}
	})

	t.Run("deadline bounds the call", func(t *testing.T) {
		pdf := &fakePDF{configured: true, text: "too slow", delay: 2 * time.Second}
		e := NewExtractor(pdf, nil).WithTimeout(10 * time.Millisecond)
		start := time.Now()
		text, status := e.Extract(t.Context(), "slow.pdf", "application/pdf", []byte("%PDF"))
		if status != attachmentdom.ExtractFailed || text != "" {
			t.Fatalf("got (%q, %q), want a failed read", text, status)
		}
		// The point of the timeout is that the upload response never waits for
		// a stalled worker.
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("extraction took %v, the timeout did not bound it", elapsed)
		}
	})
}

// pngBytes is a 2x1 image, decodable by image.Decode so the size fallback can
// measure it.
func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 1))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

func TestExtractImages(t *testing.T) {
	data := pngBytes(t)

	t.Run("no vision provider", func(t *testing.T) {
		e := NewExtractor(nil, &fakeVision{available: false})
		if _, status := e.Extract(t.Context(), "shot.png", "image/png", data); status != attachmentdom.ExtractSkipped {
			t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractSkipped)
		}
	})

	t.Run("transcribed", func(t *testing.T) {
		e := NewExtractor(nil, &fakeVision{available: true, text: "\"Total 120 EUR\"\r\n"})
		text, status := e.Extract(t.Context(), "shot.png", "image/png", data)
		if status != attachmentdom.ExtractReady || text != "\"Total 120 EUR\"\n" {
			t.Fatalf("got (%q, %q)", text, status)
		}
	})

	// A picture with no words still gets something true about it: the turn must
	// not claim the file was empty when it was a screenshot.
	t.Run("picture without text", func(t *testing.T) {
		e := NewExtractor(nil, &fakeVision{available: true, text: "  "})
		text, status := e.Extract(t.Context(), "diagram.png", "image/png", data)
		if status != attachmentdom.ExtractReady {
			t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractReady)
		}
		if text != "[image 2x1 image/png]" {
			t.Fatalf("text = %q, want the measured description", text)
		}
	})

	t.Run("model error", func(t *testing.T) {
		e := NewExtractor(nil, &fakeVision{available: true, err: errors.New("upstream 503")})
		if _, status := e.Extract(t.Context(), "shot.jpg", "image/jpeg", data); status != attachmentdom.ExtractFailed {
			t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractFailed)
		}
	})

	t.Run("no model on this instance", func(t *testing.T) {
		e := NewExtractor(nil, &fakeVision{available: true, err: fmt.Errorf("vision: %w", docautodom.ErrProviderNotConfigured)})
		if _, status := e.Extract(t.Context(), "shot.webp", "image/webp", data); status != attachmentdom.ExtractSkipped {
			t.Fatalf("status = %q, want %q", status, attachmentdom.ExtractSkipped)
		}
	})

	// Files pasted into the composer sometimes arrive with no name at all; the
	// declared MIME type is then what identifies them.
	t.Run("identified by content type alone", func(t *testing.T) {
		vision := &fakeVision{available: true, text: "a screenshot"}
		e := NewExtractor(nil, vision)
		text, status := e.Extract(t.Context(), "", "image/png", data)
		if status != attachmentdom.ExtractReady || text != "a screenshot" || vision.calls != 1 {
			t.Fatalf("got (%q, %q) after %d calls", text, status, vision.calls)
		}
	})
}

func TestExtractRefusesNothingButSaysSo(t *testing.T) {
	e := NewExtractor(nil, nil)

	cases := []struct {
		name       string
		fileName   string
		content    []byte
		wantStatus attachmentdom.ExtractStatus
	}{
		{name: "empty body", fileName: "a.txt", wantStatus: attachmentdom.ExtractSkipped},
		// Nothing on this deployment reads a pptx, which is a different message
		// to the user than "the extraction failed".
		{name: "no reader for the format", fileName: "deck.pptx", content: []byte("binary"), wantStatus: attachmentdom.ExtractSkipped},
		{name: "unknown extension", fileName: "data.qqq", content: []byte("x"), wantStatus: attachmentdom.ExtractSkipped},
		// Past the inline ceiling there is no point buffering bytes into an
		// extractor; the sandbox still gets the file.
		{
			name:       "too large to inline",
			fileName:   "huge.txt",
			content:    make([]byte, attachmentdom.MaxAttachmentContentSize+1),
			wantStatus: attachmentdom.ExtractTooLarge,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, status := e.Extract(t.Context(), tc.fileName, "", tc.content)
			if status != tc.wantStatus {
				t.Fatalf("status = %q, want %q", status, tc.wantStatus)
			}
			// None of these read the file, so none of them may claim text.
			if text != "" {
				t.Fatalf("text = %q, want none", text)
			}
		})
	}

	// An extractor that was never wired (a nil *Extractor is a valid receiver)
	// must not panic: the upload path checks it, but Extract is exported.
	var missing *Extractor
	if _, status := missing.Extract(t.Context(), "a.txt", "text/plain", []byte("x")); status != attachmentdom.ExtractSkipped {
		t.Fatalf("nil extractor status = %q, want %q", status, attachmentdom.ExtractSkipped)
	}
	if missing.Configured() {
		t.Fatal("a nil extractor is not configured")
	}
}

func TestExtractorConfigured(t *testing.T) {
	if NewExtractor(nil, nil).Configured() {
		t.Fatal("no dependencies means no extraction beyond plain text")
	}
	// Plain-text formats still work with nothing wired, so the service may store
	// a ready status either way; Configured only speaks for the external paths.
	if got := NewExtractor(&fakePDF{}, nil).Configured(); got {
		t.Fatal("an unconfigured worker must not count as configured")
	}
	if !NewExtractor(&fakePDF{configured: true}, nil).Configured() {
		t.Fatal("a PDF reader is enough")
	}
	if !NewExtractor(nil, &fakeVision{available: true}).Configured() {
		t.Fatal("a vision model is enough")
	}
}

func TestExtensionFromContentType(t *testing.T) {
	// Only the types this helper special-cases are pinned to an exact
	// extension: anything else is answered by the standard library's own
	// mapping, whose pick among several extensions is not this package's
	// business.
	cases := map[string]string{
		"application/pdf":        ".pdf",
		"application/pdf; q=0.9": ".pdf",
		"  TEXT/HTML  ":          ".html",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":       ".xlsx",
		"application/x-made-up": "",
		"":                      "",
	}
	for contentType, want := range cases {
		if got := extensionFromContentType(contentType); got != want {
			t.Errorf("extensionFromContentType(%q) = %q, want %q", contentType, got, want)
		}
	}
	if got := extensionFromContentType("image/png"); !strings.HasPrefix(got, ".") {
		t.Errorf("extensionFromContentType(\"image/png\") = %q, want a standard-library extension", got)
	}
}

func TestDigitalCoversFilesThatCarryTheirOwnText(t *testing.T) {
	// Wired or not makes no difference: the predicate describes what Extract
	// decodes locally, and the docauto parse block relies on that to keep a
	// Word file away from an OCR endpoint.
	e := NewExtractor(&fakePDF{configured: true}, &fakeVision{available: true})

	yes := []string{"contract.docx", "sheet.xlsx", "notes.txt", "dump.csv", "readme.md", "page.html", "cfg.yaml", "query.sql"}
	for _, name := range yes {
		if !e.Digital(name, "") {
			t.Errorf("Digital(%q) = false, want true", name)
		}
	}
	// A PDF and a picture do carry words, but only an engine can get them, and
	// whoever serves them keeps its own tier order.
	no := []string{"scan.pdf", "photo.png", "photo.jpg", "archive.zip", "mystery"}
	for _, name := range no {
		if e.Digital(name, "") {
			t.Errorf("Digital(%q) = true, want false", name)
		}
	}
	// With no name to read an extension from, the content type decides.
	if !e.Digital("upload", "application/vnd.openxmlformats-officedocument.wordprocessingml.document") {
		t.Error("a docx content type with no file name should still be digital")
	}
	if e.Digital("upload", "application/pdf") {
		t.Error("a PDF is the doc-worker's, not the digital branch's")
	}
	if missing := (*Extractor)(nil); missing.Digital("a.docx", "") {
		t.Error("a nil extractor reads nothing")
	}
}
