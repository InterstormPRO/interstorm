package docauto

import (
	"context"
	"errors"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// fakeRecognizer stands in for one tier of the recognition chain and counts
// how often the chain asked it, which is what the ordering is judged by.
type fakeRecognizer struct {
	configured bool
	result     platformdocauto.OCRResult
	err        error
	calls      int
}

func (f *fakeRecognizer) Configured() bool { return f.configured }

func (f *fakeRecognizer) Recognize(context.Context, []byte, string) (platformdocauto.OCRResult, error) {
	f.calls++
	return f.result, f.err
}

type fakeTranscriber struct {
	available bool
	text      string
	calls     int
}

func (f *fakeTranscriber) Available() bool { return f.available }

func (f *fakeTranscriber) Transcribe(context.Context, []byte, string) (string, error) {
	f.calls++
	return f.text, nil
}

// readChain and readSource are the two recognition entry points in the shape the ordering
// tests read them: the text, the notices, the error. The parse step gets the run's reading
// instead, because after the fields come out it has to know which tier is still ahead —
// a question these tests never ask, and answering it here would mean the tests assert on
// a field they do not care about.
func readChain(s *Service, ctx context.Context, data []byte, contentType string) (platformdocauto.OCRResult, []docautodom.Warning, error) {
	rd, err := s.recogniseWithEscalation(ctx, data, contentType)
	return rd.result, rd.notices(), err
}

func readSource(s *Service, ctx context.Context, src *attachmentFile, data []byte) (platformdocauto.OCRResult, []docautodom.Warning, error) {
	rd, err := s.recogniseSource(ctx, src, data)
	return rd.result, rd.notices(), err
}

func TestRecogniseTriesWorkerFirst(t *testing.T) {
	worker := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{
		Text:  "worker text",
		Pages: 2,
		Words: []platformdocauto.Word{{Text: "worker", X: 1, Y: 2, W: 3, H: 4, Page: 2}},
	}}
	ocr := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "paid text", Pages: 1}}

	s := &Service{worker: worker, ocr: ocr}
	res, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "worker text" {
		t.Fatalf("text = %q, want the worker's", res.Text)
	}
	if len(res.Words) != 1 || res.Words[0].Page != 2 {
		t.Fatalf("words = %+v, want the boxes kept for anchors", res.Words)
	}
	if ocr.calls != 0 {
		t.Fatalf("paid engine called %d times, want 0 when the cheap tier read the scan", ocr.calls)
	}
}

func TestRecogniseFallsBackWhenWorkerReturnsNoText(t *testing.T) {
	worker := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{}}
	ocr := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "paid text", Pages: 1}}

	s := &Service{worker: worker, ocr: ocr}
	res, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "paid text" {
		t.Fatalf("text = %q, want the paid engine's", res.Text)
	}
	if worker.calls != 1 || ocr.calls != 1 {
		t.Fatalf("calls worker=%d ocr=%d, want one each", worker.calls, ocr.calls)
	}
}

func TestRecogniseFallsBackWhenWorkerFails(t *testing.T) {
	worker := &fakeRecognizer{configured: true, err: docautodom.ErrProviderFailed}
	ocr := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "paid text"}}

	s := &Service{worker: worker, ocr: ocr}
	res, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "paid text" {
		t.Fatalf("text = %q, want a broken worker not to fail the run", res.Text)
	}
}

func TestRecogniseReportsWorkerFailureWhenNothingElseIsConfigured(t *testing.T) {
	worker := &fakeRecognizer{configured: true, err: docautodom.ErrProviderFailed}

	s := &Service{worker: worker, ocr: &fakeRecognizer{configured: false}}
	_, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if !errors.Is(err, docautodom.ErrProviderFailed) {
		t.Fatalf("err = %v, want the worker's failure to surface", err)
	}
}

func TestRecogniseWithoutAnyTierReportsNotConfigured(t *testing.T) {
	s := &Service{}
	_, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if !errors.Is(err, docautodom.ErrProviderNotConfigured) {
		t.Fatalf("err = %v, want ErrProviderNotConfigured", err)
	}
}

func TestRecogniseUsesVisionOnlyForImages(t *testing.T) {
	vision := &fakeTranscriber{available: true, text: "vision text"}
	s := &Service{ocr: &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{}}, vision: vision}

	res, _, err := readChain(s, context.Background(), []byte("scan"), "image/png")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "vision text" {
		t.Fatalf("text = %q", res.Text)
	}

	if _, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf"); err == nil {
		t.Fatal("a PDF with nothing readable should fail rather than go to the vision model")
	}
	if vision.calls != 1 {
		t.Fatalf("vision calls = %d, want the PDF to be skipped", vision.calls)
	}
}
