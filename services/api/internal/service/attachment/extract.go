package attachmentsvc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"mime"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	_ "image/gif" // registered so image.Decode can measure a GIF
	_ "image/jpeg"
	_ "image/png"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/webfetch"
)

// This file holds the text extraction a human upload runs synchronously,
// before the response goes back. The reason it exists at all is that a
// chat-loop turn has no filesystem: the model is handed a prompt, so the only
// way it can read the file the user just dropped in is if the API turned the
// bytes into text on the way past. Delivery to a sandbox is the other half,
// and it needs nothing here.
//
// Everything expensive is out of this path on purpose: no new worker, no
// queue, no lazy read at turn time. The cheap formats decode in Go in
// microseconds; the two that aren't cheap (a PDF's text layer, a picture's
// transcription) are single HTTP calls behind a short timeout, and a timeout
// or an unconfigured provider is a status on the row, never a failed upload.

// extractionTimeout bounds the external calls one upload may make. It sits
// well inside the gateway's own request deadline, so a slow doc-worker costs
// the user a "not extracted" chip rather than a failed request.
const extractionTimeout = 15 * time.Second

// maxExtractBytes skips extraction for bytes too big to run through an
// extractor in one request. The file still stores, previews and reaches the
// sandbox; only the prompt-side text is absent.
const maxExtractBytes = attachmentdom.MaxAttachmentContentSize

// pdfTextReader is doc-worker's digital-PDF and OCR path — the same interface
// the docauto pipeline drives. A nil *docworker.Client satisfies it and
// answers Configured() == false.
type pdfTextReader interface {
	Configured() bool
	PDFWords(ctx context.Context, data []byte) (platformdocauto.OCRResult, error)
	Recognize(ctx context.Context, data []byte, mimeType string) (platformdocauto.OCRResult, error)
}

// imageTranscriber is the vision fallback, the same client docauto uses when a
// scan has no text layer. A nil *docauto.VisionClient answers Available() ==
// false.
type imageTranscriber interface {
	Available() bool
	Transcribe(ctx context.Context, data []byte, mimeType string) (string, error)
}

// Extractor turns uploaded bytes into the text a prompt can carry.
type Extractor struct {
	pdf     pdfTextReader
	vision  imageTranscriber
	timeout time.Duration
}

// NewExtractor builds the extractor over the two optional external readers.
// Either may be nil: the formats that need it then report ExtractSkipped,
// which is what lets an instance without a doc-worker or a vision model still
// accept uploads.
func NewExtractor(pdf pdfTextReader, vision imageTranscriber) *Extractor {
	return &Extractor{pdf: pdf, vision: vision, timeout: extractionTimeout}
}

// WithTimeout shortens the external-call budget; tests use it so a timeout
// case does not wait out fifteen seconds.
func (e *Extractor) WithTimeout(d time.Duration) *Extractor {
	e.timeout = d
	return e
}

// plainTextExtensions are read as text directly. These are the formats a
// tracker export, a log or a notes file actually arrives in, and all of them
// are UTF-8 by construction.
var plainTextExtensions = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".log": true,
	".csv": true, ".tsv": true, ".json": true, ".jsonl": true,
	".yaml": true, ".yml": true, ".xml": true, ".toml": true, ".ini": true,
	".sql": true,
}

// imageExtensions are transcribed by the vision model. tiff and bmp are
// deliberately absent: neither the browser's clipboard nor a typical provider
// handles them cleanly.
var imageExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".avif": true,
}

// Digital reports whether Extract reads the file's own text, without calling
// anything: a Word contract, a workbook or a CSV export already carries the
// words. PDFs and pictures are deliberately excluded — their text comes from the
// doc-worker or a vision model, and whoever serves them keeps its own tier
// order. The docauto parse block asks this before it asks an engine, so a
// document that arrived as bytes never gets shipped to an OCR endpoint.
func (e *Extractor) Digital(fileName, contentType string) bool {
	if e == nil {
		return false
	}
	ext := strings.ToLower(path.Ext(fileName))
	if ext == "" {
		ext = extensionFromContentType(contentType)
	}
	return plainTextExtensions[ext] || ext == ".html" || ext == ".htm" ||
		ext == ".docx" || ext == ".xlsx"
}

// Extract returns the file's text and the status to store with it. It never
// returns an error: a failure is a status, because the bytes are already
// stored by the time this runs and there is nothing a caller could retry.
func (e *Extractor) Extract(ctx context.Context, fileName, contentType string, data []byte) (string, attachmentdom.ExtractStatus) {
	if e == nil || len(data) == 0 {
		return "", attachmentdom.ExtractSkipped
	}
	if len(data) > maxExtractBytes {
		return "", attachmentdom.ExtractTooLarge
	}
	ext := strings.ToLower(path.Ext(fileName))
	if ext == "" {
		ext = extensionFromContentType(contentType)
	}

	switch {
	case plainTextExtensions[ext]:
		return normaliseText(string(data)), attachmentdom.ExtractReady
	case ext == ".html" || ext == ".htm":
		if _, text, err := webfetch.ExtractText(bytes.NewReader(data)); err == nil && strings.TrimSpace(text) != "" {
			return normaliseText(text), attachmentdom.ExtractReady
		}
		return "", attachmentdom.ExtractFailed
	case ext == ".docx":
		if text, err := platformdocauto.ExtractText(docautodom.FormatDOCX, data); err == nil && strings.TrimSpace(text) != "" {
			return normaliseText(text), attachmentdom.ExtractReady
		}
		return "", attachmentdom.ExtractFailed
	case ext == ".xlsx":
		if text, err := platformdocauto.ExtractText(docautodom.FormatXLSX, data); err == nil && strings.TrimSpace(text) != "" {
			return normaliseText(text), attachmentdom.ExtractReady
		}
		return "", attachmentdom.ExtractFailed
	case ext == ".pdf":
		return e.extractPDF(ctx, data)
	case imageExtensions[ext] || strings.HasPrefix(strings.ToLower(contentType), "image/"):
		return e.transcribeImage(ctx, data, contentType)
	}
	// Everything else — pptx/doc/xls binaries, files whose extension says
	// nothing (the blacklist already refuses the common archives): stored and
	// delivered as-is, with no text.
	return "", attachmentdom.ExtractSkipped
}

// extractPDF reads a digital PDF's own text layer and falls back to OCR only
// when the page carries none, the same order docauto's markup path uses. A
// scanned PDF with no worker is "skipped", not "failed": nothing went wrong,
// this instance just cannot read scans.
func (e *Extractor) extractPDF(ctx context.Context, data []byte) (string, attachmentdom.ExtractStatus) {
	if !e.hasPDFReader() {
		return "", attachmentdom.ExtractSkipped
	}
	callCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	if res, err := e.pdf.PDFWords(callCtx, data); err == nil && strings.TrimSpace(res.Text) != "" {
		return normaliseText(res.Text), attachmentdom.ExtractReady
	}
	res, err := e.pdf.Recognize(callCtx, data, "application/pdf")
	if err == nil {
		if strings.TrimSpace(res.Text) != "" {
			return normaliseText(res.Text), attachmentdom.ExtractReady
		}
		// The worker read the file and found no text at all.
		return "", attachmentdom.ExtractFailed
	}
	if isNotConfigured(err) {
		return "", attachmentdom.ExtractSkipped
	}
	return "", attachmentdom.ExtractFailed
}

// transcribeImage asks the vision model what is in the picture. The original
// bytes are what the current turn sends as an image part when the agent's
// model is multimodal; this text is what older turns keep, so a two-hundred-
// message thread does not re-ship every screenshot.
func (e *Extractor) transcribeImage(ctx context.Context, data []byte, contentType string) (string, attachmentdom.ExtractStatus) {
	if !e.hasVision() {
		return "", attachmentdom.ExtractSkipped
	}
	callCtx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	text, err := e.vision.Transcribe(callCtx, data, contentType)
	if err != nil {
		if isNotConfigured(err) {
			return "", attachmentdom.ExtractSkipped
		}
		return "", attachmentdom.ExtractFailed
	}
	if strings.TrimSpace(text) == "" {
		// A picture with no words in it. An empty "ready" would let the turn
		// claim it read the file, so the model gets what is provably true
		// about it instead.
		return describeImage(data, contentType), attachmentdom.ExtractReady
	}
	return normaliseText(text), attachmentdom.ExtractReady
}

// describeImage is the fallback line for a picture nobody can read: its
// dimensions and type, still information the model can act on ("a 1920×1080
// PNG screenshot").
func describeImage(data []byte, contentType string) string {
	mimeType := strings.TrimSpace(strings.SplitN(strings.ToLower(contentType), ";", 2)[0])
	if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
		bounds := img.Bounds()
		return fmt.Sprintf("[image %dx%d %s]", bounds.Dx(), bounds.Dy(), mimeType)
	}
	return fmt.Sprintf("[image %s]", mimeType)
}

// normaliseText makes stored text safe and predictable for a prompt: line
// endings and tabs collapse, nul bytes go, invalid UTF-8 becomes spaces, and
// the result is capped on a rune boundary so half a character never lands in
// the column.
func normaliseText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\t", "    ")

	var b strings.Builder
	b.Grow(len(s))
	for i, r := range s {
		// Ranging replaces each invalid byte with U+FFFD and advances one
		// byte, so a RuneError of width 1 is a bad byte rather than a
		// legitimate one the source contained.
		if r == utf8.RuneError && len(s)-i >= 3 && s[i] == 0xef && s[i+1] == 0xbf && s[i+2] == 0xbd {
			b.WriteRune(r)
			continue
		}
		if r == utf8.RuneError {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return clampRunes(b.String(), attachmentdom.MaxStoredExtractChars)
}

// clampRunes cuts s to n runes, marking the cut with the same ellipsis the
// runner's own truncation uses so a trimmed tail reads as a trim and not as
// the document's end.
func clampRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// hasPDFReader/hasVision answer for both an unset dependency and a typed-nil
// client, so a bootstrap that never configured a provider needs no extra
// plumbing.
func (e *Extractor) hasPDFReader() bool {
	return e.pdf != nil && e.pdf.Configured()
}

func (e *Extractor) hasVision() bool {
	return e.vision != nil && e.vision.Available()
}

// Configured reports whether any extraction is possible at all. The service
// uses it to store ExtractSkipped without pretending a format was tried.
func (e *Extractor) Configured() bool {
	return e != nil && (e.hasPDFReader() || e.hasVision())
}

// isNotConfigured reports the "this instance has no such provider" error,
// which must be recorded as skipped rather than failed. Both the doc-worker and
// the vision client return that sentinel directly, but a transport wrapper may
// have wrapped it, so the check goes through errors.Is.
func isNotConfigured(err error) bool {
	return errors.Is(err, docautodom.ErrProviderNotConfigured)
}

// extensionFromContentType recovers a usable extension when the upload carries
// no file name to read one from.
func extensionFromContentType(contentType string) string {
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch base {
	case "application/pdf":
		return ".pdf"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return ".docx"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return ".xlsx"
	case "text/html":
		return ".html"
	}
	if exts, err := mime.ExtensionsByType(base); err == nil && len(exts) > 0 {
		return strings.ToLower(exts[0])
	}
	return ""
}
