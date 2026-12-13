package docauto

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// The chain an administrator assembles on the settings page is only worth having if
// the run obeys it: a tier switched off is not dialed, a tier that cannot answer is
// reported without failing the step, and the sentence for "nobody read this scan"
// distinguishes a choice from a broken container. These tests hold the pipeline
// against a resolver answer, not against the real row — the resolution itself is
// pinned in recognition_providers_test.go.

// fakeRecognitionSource is the resolver as the pipeline sees it. calls is what proves
// the chain is read per run rather than remembered by the service.
type fakeRecognitionSource struct {
	cfg   docautodom.RecognitionConfig
	err   error
	calls int
}

func (f *fakeRecognitionSource) Recognition(context.Context) (docautodom.RecognitionConfig, error) {
	f.calls++
	return f.cfg, f.err
}

// stubCall is what a tier's endpoint saw.
type stubCall struct {
	count int
	auth  string
	path  string
}

// workerStub answers /ocr the way services/doc-worker does, so a test can tell "the
// client was built from the row" apart from "the client was built at all".
func workerStub(t *testing.T, text string, status int) (*httptest.Server, *stubCall) {
	t.Helper()
	seen := &stubCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.count++
		seen.auth = r.Header.Get("Authorization")
		seen.path = r.URL.Path
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"detail":"engine is busy"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"pages": 1, "text": text, "words": []any{}})
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

func TestRecognitionForTakesAnOffTierOutOfTheChain(t *testing.T) {
	// Every tier is switched off and every tier has a working address: what the row
	// says decides the chain, not what happens to be reachable. A switched-off tier
	// that is still dialed would keep paying for an engine the administrator turned
	// away, and one that is still listed as broken would send them to fix a thing
	// they meant.
	srv, called := workerStub(t, "worker text", http.StatusOK)
	s := &Service{recognition: &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOff, WorkerURL: srv.URL,
		OCRSource: docautodom.ProviderSourceOff, OCRAPIKey: "sk",
		VisionSource: docautodom.ProviderSourceOff, VisionBaseURL: srv.URL, VisionModel: "vl",
	}}}

	_, warnings, err := readChain(s, context.Background(), []byte("scan"), "image/png")
	if !errors.Is(err, docautodom.ErrProviderNotConfigured) {
		t.Fatalf("err = %v, want the step to fail with nothing switched on", err)
	}
	if called.count != 0 {
		t.Fatalf("worker calls = %d, want a tier switched off never dialed", called.count)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v, want a refusal reported as an error and not as a degradation", warnings)
	}
	if got := err.Error(); !strings.Contains(got, "switched off: document worker, classic OCR, vision model") {
		t.Fatalf("err = %q, want all three named as choices", got)
	}
	if strings.Contains(err.Error(), "cannot be called") {
		t.Fatalf("err = %q, want no tier listed as broken when nothing is", err)
	}
}

func TestRecognitionForDialsTheRowAndNotTheEnvironment(t *testing.T) {
	// The installation was started with a worker of its own; the panel names a second
	// one. A scan that ends up on the deployment's container after the administrator
	// pointed elsewhere is both a surprise bill and a data path nobody chose.
	row, called := workerStub(t, "row text", http.StatusOK)
	env := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "env text"}}
	src := &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: row.URL, WorkerToken: "row-token",
		OCRSource: docautodom.ProviderSourceOff, VisionSource: docautodom.ProviderSourceOff,
	}}
	s := &Service{recognition: src, worker: env, ocr: &fakeRecognizer{}, vision: &fakeTranscriber{}}

	res, warnings, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "row text" {
		t.Fatalf("text = %q, want the tier the row named", res.Text)
	}
	if env.calls != 0 {
		t.Fatalf("environment worker called %d times, want the row's client used instead", env.calls)
	}
	if called.auth != "Bearer row-token" {
		t.Fatalf("auth = %q, want the token this tier sealed for itself", called.auth)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v, want a chain that read the scan to report nothing", warnings)
	}

	// A row a second run will read differently has to be read again: the panel saves
	// and the next automation must obey it without a restart.
	if _, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf"); err != nil {
		t.Fatalf("second recognise: %v", err)
	}
	if src.calls != 2 {
		t.Fatalf("resolver calls = %d, want one per run rather than one per process", src.calls)
	}
}

func TestRecogniseReportsTheTierThatCouldNotAnswer(t *testing.T) {
	// The production case commit A is about: the worker container is down, the paid
	// engine reads the scan, and the document looks fine. Without the notice the run
	// history cannot tell a deployment that lost its local tier from one that never
	// had it, and the operator finds out from a queue of empty fields.
	worker := &fakeRecognizer{configured: true, err: docautodom.ErrProviderFailed}
	ocr := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "paid text"}}
	s := &Service{worker: worker, ocr: ocr}

	res, warnings, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if err != nil {
		t.Fatalf("a dead worker must not fail a run the next tier can read: %v", err)
	}
	if res.Text != "paid text" {
		t.Fatalf("text = %q, want the chain to go on", res.Text)
	}
	if len(warnings) != 1 || warnings[0].Code != docautodom.WarnTierUnavailable {
		t.Fatalf("warnings = %+v, want one tier_unavailable", warnings)
	}
	if !strings.Contains(warnings[0].Message, "document worker") || warnings[0].Message == warnings[0].Code {
		t.Fatalf("message = %q, want the notice to name the tier in words", warnings[0].Message)
	}
}

func TestRecogniseStaysQuietWhenATierSimplyFoundNoWords(t *testing.T) {
	// A blank page is the cheap tier working correctly, not a pipeline running short
	// of providers. Warning on it would teach an operator to ignore the one notice
	// that does mean something.
	worker := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{}}
	ocr := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "paid text"}}
	s := &Service{worker: worker, ocr: ocr}

	res, warnings, err := readChain(s, context.Background(), []byte("blank"), "application/pdf")
	if err != nil || res.Text != "paid text" {
		t.Fatalf("res = %+v err = %v, want the paid tier's text", res, err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v, want no notice for a tier that answered and found nothing", warnings)
	}
}

func TestRecogniseNamesEveryTierWhenNobodyReadsTheFile(t *testing.T) {
	// Two different states in one sentence: the worker was declined on the page, the
	// OCR tier was chosen there and left without a key. The first is a decision, the
	// second a hole, and an operator who is shown one list of "not configured" fixes
	// the wrong thing.
	s := &Service{recognition: &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOff,
		OCRSource:    docautodom.ProviderSourceOwn, OCREndpoint: "https://ocr.example/v1",
		VisionSource: docautodom.ProviderSourceEnv,
	}}}

	_, warnings, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if !errors.Is(err, docautodom.ErrProviderNotConfigured) {
		t.Fatalf("err = %v, want ErrProviderNotConfigured", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v, want the failure to carry the whole story", warnings)
	}
	got := err.Error()
	if !strings.Contains(got, "switched off: document worker") {
		t.Fatalf("err = %q, want the declined tier named as a choice", got)
	}
	if !strings.Contains(got, "cannot be called: classic OCR (Settings → Documents)") {
		t.Fatalf("err = %q, want the half-configured tier pointed at the page", got)
	}
	if !strings.Contains(got, "DOCAUTO_VISION_MODEL") {
		t.Fatalf("err = %q, want an env tier pointed at the variable that is missing", got)
	}
	if !strings.Contains(got, ".docx") {
		t.Fatalf("err = %q, want the answer that needs no provider at all", got)
	}
}

func TestRecogniseKeepsTheFailureOfTheTierThatRan(t *testing.T) {
	// "Worker unreachable: connection refused" is a different fix from "no tier is
	// configured", and the step reports the one the operator can act on while still
	// listing what else was out of the chain.
	srv, _ := workerStub(t, "", http.StatusServiceUnavailable)
	s := &Service{recognition: &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: srv.URL,
		OCRSource:    docautodom.ProviderSourceOwn,
		VisionSource: docautodom.ProviderSourceOff,
	}}}

	_, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if !errors.Is(err, docautodom.ErrProviderFailed) {
		t.Fatalf("err = %v, want the worker's own failure to survive", err)
	}
	got := err.Error()
	if !strings.Contains(got, "503") {
		t.Fatalf("err = %q, want the status the container answered with", got)
	}
	if !strings.Contains(got, "cannot be called: classic OCR") || !strings.Contains(got, "switched off: vision model") {
		t.Fatalf("err = %q, want the other two tiers listed with their reasons", got)
	}
}

func TestRecogniseFailsWhenTheRowCannotBeRead(t *testing.T) {
	// An installation whose settings this process cannot open is broken, and running on
	// a chain nobody chose would hide that behind a document of the wrong shape.
	boom := errors.New("database is closed")
	env := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "invented"}}
	s := &Service{recognition: &fakeRecognitionSource{err: boom}, worker: env}

	_, _, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the resolver's failure", err)
	}
	if !strings.Contains(err.Error(), "recognition provider settings") {
		t.Fatalf("err = %q, want it to say which settings could not be read", err)
	}
	if env.calls != 0 {
		t.Fatal("a chain this instance could not resolve must not run on the startup clients")
	}
}

func TestParseRunCarriesTheReadingNotice(t *testing.T) {
	// The notice has to survive the whole way to the step, and it has to arrive before
	// the extraction one: a reviewer reading the list top to bottom sees the reason
	// (a tier that could not read) before the consequence (a field that stayed empty).
	formID := uuid.New()
	repo := &fakeParseRepo{
		form:    &docautodom.Form{ID: formID, OutputFormat: docautodom.FormatDOCX},
		version: &docautodom.FormVersion{Fields: []docautodom.Field{{Key: "plate", Mask: plate}}},
	}
	files := &fakeFiles{}
	files.with(attachment("scan.pdf", "application/pdf", time.Minute), "%PDF-1.4", "application/pdf")
	worker := &fakeRecognizer{configured: true, err: docautodom.ErrProviderFailed}
	ocr := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "А111АА777"}}
	s := &Service{repo: repo, files: files, worker: worker, ocr: ocr}

	doc, err := s.ParseTaskDocument(context.Background(), docautodom.ParseInput{
		ProjectID: uuid.New(),
		FormID:    formID,
		TaskID:    uuid.New(),
	})
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v", err)
	}
	if len(doc.Warnings) != 1 || doc.Warnings[0].Code != docautodom.WarnTierUnavailable {
		t.Fatalf("warnings = %+v, want the tier notice on the run", doc.Warnings)
	}
	if doc.Values["plate"] != "А 111 АА 777" {
		t.Fatalf("plate = %q, want the paid tier's text to have filled the field", doc.Values["plate"])
	}
}
