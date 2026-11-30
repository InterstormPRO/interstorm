package docauto

import (
	"context"
	"errors"
	"testing"

	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	platformdocauto "github.com/Paca-AI/api/internal/platform/docauto"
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

func TestRecogniseTriesWorkerFirst(t *testing.T) {
	worker := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{
		Text:  "worker text",
		Pages: 2,
		Words: []platformdocauto.Word{{Text: "worker", X: 1, Y: 2, W: 3, H: 4, Page: 2}},
	}}
	ocr := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "paid text", Pages: 1}}

	s := &Service{worker: worker, ocr: ocr}
	res, err := s.recognise(context.Background(), []byte("scan"), "application/pdf")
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
	res, err := s.recognise(context.Background(), []byte("scan"), "application/pdf")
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
	res, err := s.recognise(context.Background(), []byte("scan"), "application/pdf")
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
	_, err := s.recognise(context.Background(), []byte("scan"), "application/pdf")
	if !errors.Is(err, docautodom.ErrProviderFailed) {
		t.Fatalf("err = %v, want the worker's failure to surface", err)
	}
}

func TestRecogniseWithoutAnyTierReportsNotConfigured(t *testing.T) {
	s := &Service{}
	_, err := s.recognise(context.Background(), []byte("scan"), "application/pdf")
	if !errors.Is(err, docautodom.ErrProviderNotConfigured) {
		t.Fatalf("err = %v, want ErrProviderNotConfigured", err)
	}
}

func TestRecogniseUsesVisionOnlyForImages(t *testing.T) {
	vision := &fakeTranscriber{available: true, text: "vision text"}
	s := &Service{ocr: &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{}}, vision: vision}

	res, err := s.recognise(context.Background(), []byte("scan"), "image/png")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "vision text" {
		t.Fatalf("text = %q", res.Text)
	}

	if _, err := s.recognise(context.Background(), []byte("scan"), "application/pdf"); err == nil {
		t.Fatal("a PDF with nothing readable should fail rather than go to the vision model")
	}
	if vision.calls != 1 {
		t.Fatalf("vision calls = %d, want the PDF to be skipped", vision.calls)
	}
}
