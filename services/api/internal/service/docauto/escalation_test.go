package docauto

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// The escalation commit C adds is a promise with a price tag on it: a scan that reads
// badly is read once more by a more expensive engine, and never more than once more.
// These tests hold both halves of that promise — the thresholds an administrator typed
// on the settings page, which judge what an engine said about its own reading, and the
// form's coverage threshold, which judges what the finished document says about it.
//
// The tiers are stubbed over HTTP rather than with the in-process fakes because the
// thresholds only ever arrive with a resolver, and a resolver's chain is built from the
// row it returned. That is the arrangement the settings page produces in production, so
// it is the one these tests exercise.

// scoredWorkerStub is the document worker as a tier that reports per-word confidence,
// which is the only reading the quality gate can form an opinion about. workerStub's
// empty word list says something different: "this engine keeps silent about its score".
func scoredWorkerStub(t *testing.T, text string, confidence float64) (*httptest.Server, *stubCall) {
	t.Helper()
	seen := &stubCall{}
	words := make([]map[string]any, 0, len(strings.Fields(text)))
	for _, w := range strings.Fields(text) {
		words = append(words, map[string]any{"text": w, "confidence": confidence, "page": 1})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.count++
		seen.path = r.URL.Path
		_ = json.NewEncoder(w).Encode(map[string]any{"pages": 1, "text": text, "words": words})
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

// ocrTierStub answers the classic engine's endpoint in the shape it uses. The reading
// comes back without per-word scores, because that is what the real engine does: the
// chain has to work for a tier that reports nothing about its own confidence.
func ocrTierStub(t *testing.T, text string, status int) (*httptest.Server, *stubCall) {
	t.Helper()
	seen := &stubCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.count++
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"detail":"quota exceeded"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{
			"textAnnotation": map[string]any{"fullText": text},
		}})
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

// visionStub is the multimodal tier: a transcription, so text without a single box.
func visionStub(t *testing.T, text string) (*httptest.Server, *stubCall) {
	t.Helper()
	seen := &stubCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.count++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": text}}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, seen
}

// escalatedMessage returns the run's one escalation notice, failing when the run
// reported none or more than one: two lines saying "escalated" read to an operator like
// a counter that broke, which is why the reasons ride together.
func escalatedMessage(t *testing.T, warnings []docautodom.Warning) string {
	t.Helper()
	var got []string
	for _, w := range warnings {
		if w.Code == docautodom.WarnRecognitionEscalated {
			got = append(got, w.Message)
		}
	}
	if len(got) != 1 {
		t.Fatalf("escalation notices = %+v, want exactly one", warnings)
	}
	return got[0]
}

func TestQualityEscalationDialsTheTierAfterThePoorReading(t *testing.T) {
	// The production shape of the problem: Tesseract returns two words it is barely
	// sure of, the chain stops there by design, and the document that goes to review
	// holds a guess. The thresholds are what turn "the cheap tier spoke" into "the
	// cheap tier spoke well enough".
	worker, workerSeen := scoredWorkerStub(t, "акт 12", 0.15)
	ocr, ocrSeen := ocrTierStub(t, "Акт сверки взаимных расчётов за июль 2026 года", 0)
	s := &Service{recognition: &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource:     docautodom.ProviderSourceOff,
		MinAvgConfidence: 0.6, MinWordCount: 8,
	}}}

	res, warnings, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "Акт сверки взаимных расчётов за июль 2026 года" {
		t.Fatalf("text = %q, want the escalated tier's reading to be the answer", res.Text)
	}
	if workerSeen.count != 1 || ocrSeen.count != 1 {
		t.Fatalf("calls worker=%d ocr=%d, want the poor tier once and the next tier once", workerSeen.count, ocrSeen.count)
	}
	msg := escalatedMessage(t, warnings)
	if !strings.Contains(msg, "document worker") || !strings.Contains(msg, "classic OCR") {
		t.Fatalf("message = %q, want both tiers named so the operator knows what was paid for", msg)
	}
}

func TestQualityEscalationSpendsOneRepeatPerStep(t *testing.T) {
	// The escalated reading is not handed back to the gate. A page of bad paper would
	// otherwise walk the whole chain, three engines deep, and arrive at review with the
	// same empty fields and a bill for all three: one tier further is the whole budget.
	worker, workerSeen := scoredWorkerStub(t, "акт 12", 0.1)
	ocr, ocrSeen := ocrTierStub(t, "акт 12", 0)
	vision, visionSeen := visionStub(t, "a transcription nobody checked")
	s := &Service{recognition: &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource: docautodom.ProviderSourceOwn, VisionBaseURL: vision.URL, VisionModel: "vl",
		MinAvgConfidence: 0.6, MinWordCount: 8,
	}}}

	res, _, err := readChain(s, context.Background(), []byte("scan"), "image/png")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "акт 12" {
		t.Fatalf("text = %q, want the escalated reading kept even though it is still poor", res.Text)
	}
	if workerSeen.count != 1 || ocrSeen.count != 1 {
		t.Fatalf("calls worker=%d ocr=%d, want one read each", workerSeen.count, ocrSeen.count)
	}
	if visionSeen.count != 0 {
		t.Fatalf("vision calls = %d, want the third tier left alone once the repeat is spent", visionSeen.count)
	}
}

func TestQualityEscalationKeepsTheReadingWhenTheNextTierStaysSilent(t *testing.T) {
	// An escalation that cannot be honoured is not a failure: the run already has text,
	// and throwing it away because a paid endpoint is down would turn one bad scan into
	// no scan. The two notices together are the honest report — the step read the paper
	// twice and the second reader is the one that broke.
	worker, workerSeen := scoredWorkerStub(t, "акт 12", 0.1)
	ocr, ocrSeen := ocrTierStub(t, "", http.StatusServiceUnavailable)
	s := &Service{recognition: &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource:     docautodom.ProviderSourceOff,
		MinAvgConfidence: 0.6, MinWordCount: 8,
	}}}

	res, warnings, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if err != nil {
		t.Fatalf("recognise: %v, want a dead second tier to leave the run an answer", err)
	}
	if res.Text != "акт 12" {
		t.Fatalf("text = %q, want the worker's reading to stand", res.Text)
	}
	if workerSeen.count != 1 || ocrSeen.count != 1 {
		t.Fatalf("calls worker=%d ocr=%d, want the escalation attempted once", workerSeen.count, ocrSeen.count)
	}
	if len(warnings) != 2 || warnings[0].Code != docautodom.WarnTierUnavailable {
		t.Fatalf("warnings = %+v, want the silent tier reported and then the escalation", warnings)
	}
	if msg := escalatedMessage(t, warnings); !strings.Contains(msg, "текста не дал") {
		t.Fatalf("message = %q, want it to say the next tier gave no text rather than that it read the scan", msg)
	}
}

func TestPoorReadingStandsWhenNoOtherTierIsSwitchedOn(t *testing.T) {
	// The thresholds are not a veto. An administrator who switched the paid tiers off
	// said what they want to spend, so a reading under every threshold is still the
	// document's text — with the notice saying the numbers were poor and there was
	// nobody else to ask.
	worker, workerSeen := scoredWorkerStub(t, "акт 12", 0.1)
	s := &Service{recognition: &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOff, VisionSource: docautodom.ProviderSourceOff,
		MinAvgConfidence: 0.9, MinWordCount: 8,
	}}}

	res, warnings, err := readChain(s, context.Background(), []byte("scan"), "application/pdf")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "акт 12" {
		t.Fatalf("text = %q", res.Text)
	}
	if workerSeen.count != 1 {
		t.Fatalf("worker calls = %d, want the only tier in the chain read once", workerSeen.count)
	}
	for _, w := range warnings {
		if w.Code == docautodom.WarnTierUnavailable {
			t.Fatalf("warnings = %+v, want no tier reported unavailable when the others are choices", warnings)
		}
	}
	if msg := escalatedMessage(t, warnings); !strings.Contains(msg, "других включённых ярусов нет") {
		t.Fatalf("message = %q, want it to say there was nobody else to ask", msg)
	}
}

func TestUnmeasurableReadingIsNotTreatedAsABadOne(t *testing.T) {
	// A tier that reports no scores at all is the ordinary state of the classic engine,
	// and escalating from it would mean every Yandex answer pays for a vision model that
	// cannot be compared with it. Unknown reads as unknown.
	ocr, ocrSeen := ocrTierStub(t, "Акт сверки взаимных расчётов за июль 2026 года", 0)
	vision, visionSeen := visionStub(t, "a second opinion nobody asked for")
	s := &Service{recognition: &fakeRecognitionSource{cfg: docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOff,
		OCRSource:    docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource: docautodom.ProviderSourceOwn, VisionBaseURL: vision.URL, VisionModel: "vl",
		MinAvgConfidence: 0.6, MinWordCount: 8,
	}}}

	res, warnings, err := readChain(s, context.Background(), []byte("scan"), "image/png")
	if err != nil {
		t.Fatalf("recognise: %v", err)
	}
	if res.Text != "Акт сверки взаимных расчётов за июль 2026 года" {
		t.Fatalf("text = %q, want the engine that answered to be the answer", res.Text)
	}
	if ocrSeen.count != 1 || visionSeen.count != 0 {
		t.Fatalf("calls ocr=%d vision=%d, want a silent score to stop the chain", ocrSeen.count, visionSeen.count)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %+v, want no notice for a reading the gate knows nothing about", warnings)
	}
}

// readingExtractor is the model as a coverage test needs it: it answers a field only when
// the text it was handed actually holds the word, so a better reading fills a better form
// instead of the same one twice.
type readingExtractor struct {
	calls  int
	byWord map[string]string
	value  string
}

func (e *readingExtractor) Extract(_ context.Context, version *docautodom.FormVersion, text string) (Extraction, error) {
	e.calls++
	out := Extraction{
		Values:     make(map[string]string, len(version.Fields)),
		Confidence: make(map[string]float64, len(version.Fields)),
	}
	for _, f := range version.Fields {
		if word, ok := e.byWord[f.Key]; ok && strings.Contains(text, word) {
			out.Values[f.Key] = e.value
			out.Confidence[f.Key] = 0.8
		}
	}
	return out, nil
}

// scanParseService is the parse pipeline around one scan: a form whose plate a mask
// reaches and whose driver only a model can, the tier endpoints the row names, and the
// model that reads the fields out of whatever text the tiers produced.
func scanParseService(t *testing.T, contentType string, cfg docautodom.RecognitionConfig, extractor Extractor) (*Service, *fakeParseRepo, uuid.UUID) {
	t.Helper()
	formID := uuid.New()
	repo := &fakeParseRepo{
		form: &docautodom.Form{ID: formID, OutputFormat: docautodom.FormatDOCX},
		version: &docautodom.FormVersion{Fields: []docautodom.Field{
			{Key: "plate", Mask: plate},
			{Key: "driver"},
		}},
	}
	// The file name and its content type have to tell the same story: readScan accepts a
	// scan by either, and the vision tier only joins the chain for an image.
	name := "scan.pdf"
	if strings.HasPrefix(contentType, "image/") {
		name = "scan.png"
	}
	files := &fakeFiles{}
	files.with(attachment(name, contentType, time.Minute), "%PDF-1.4 scan bytes", contentType)
	s := &Service{
		repo:        repo,
		files:       files,
		recognition: &fakeRecognitionSource{cfg: cfg},
		extractor:   extractor,
	}
	return s, repo, formID
}

func parseScan(s *Service, formID uuid.UUID, strategy docautodom.ExtractionStrategy) (*docautodom.Document, error) {
	return s.ParseTaskDocument(context.Background(), docautodom.ParseInput{
		ProjectID: uuid.New(),
		FormID:    formID,
		TaskID:    uuid.New(),
		Strategy:  strategy,
	})
}

func TestCoverageEscalationKeepsTheReadingThatFilledMoreFields(t *testing.T) {
	// The thresholds can be satisfied by the wrong paper: a scan of someone's receipt
	// reads crisply and fills none of the act's fields. The empty form is the measurement
	// the engine cannot make, and the one tier still ahead is the way to answer it.
	worker, workerSeen := scoredWorkerStub(t, "А111АА777", 0.99)
	ocr, ocrSeen := ocrTierStub(t, "А111АА777 водитель Петров И.И.", 0)
	model := &readingExtractor{byWord: map[string]string{"driver": "водитель"}, value: "Петров И.И."}
	s, repo, formID := scanParseService(t, "application/pdf", docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource: docautodom.ProviderSourceOff,
	}, model)

	doc, err := parseScan(s, formID, "")
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v", err)
	}
	if doc.Values["plate"] != "А 111 АА 777" || doc.Values["driver"] != "Петров И.И." {
		t.Fatalf("values = %+v, want the re-read that filled the form to be the answer", doc.Values)
	}
	// The snapshot rather than the row the call returns: this fake hands back fewer
	// columns than the real repository writes, and source_text is one of them.
	if repo.received.SourceText != "А111АА777 водитель Петров И.И." {
		t.Fatalf("source text = %q, want the escalated reading to be what the review block compares against", repo.received.SourceText)
	}
	if workerSeen.count != 1 || ocrSeen.count != 1 || model.calls != 2 {
		t.Fatalf("calls worker=%d ocr=%d model=%d, want one repeat of the read and of the extraction",
			workerSeen.count, ocrSeen.count, model.calls)
	}
	msg := escalatedMessage(t, doc.Warnings)
	if !strings.Contains(msg, "полей заполнено 1 из 2") || !strings.Contains(msg, "дало 2") {
		t.Fatalf("message = %q, want the numbers that made the run re-read the scan", msg)
	}
}

func TestCoverageEscalationKeepsTheFirstReadingWhenTheRepeatFillsLess(t *testing.T) {
	// A re-read that filled fewer fields is not an improvement anyone could defend to a
	// reviewer, so the first answer stands and the notice says so — the operator still
	// learns the tier ahead was tried and what both attempts produced.
	worker, workerSeen := scoredWorkerStub(t, "А111АА777", 0.99)
	ocr, ocrSeen := ocrTierStub(t, "машина стоит во дворе", 0)
	model := &readingExtractor{byWord: map[string]string{"driver": "водитель"}, value: "Петров И.И."}
	s, repo, formID := scanParseService(t, "application/pdf", docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource: docautodom.ProviderSourceOff,
	}, model)

	doc, err := parseScan(s, formID, "")
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v", err)
	}
	if doc.Values["plate"] != "А 111 АА 777" {
		t.Fatalf("values = %+v, want the first reading's answer kept", doc.Values)
	}
	if repo.received.SourceText != "А111АА777" {
		t.Fatalf("source text = %q, want nothing rolled back onto the worse reading", repo.received.SourceText)
	}
	if workerSeen.count != 1 || ocrSeen.count != 1 {
		t.Fatalf("calls worker=%d ocr=%d, want the repeat attempted once and not retried", workerSeen.count, ocrSeen.count)
	}
	if msg := escalatedMessage(t, doc.Warnings); !strings.Contains(msg, "оставлен первый вариант") {
		t.Fatalf("message = %q, want it to say which answer the run settled on", msg)
	}
}

func TestCoverageEscalationLeavesRulesStrategyAlone(t *testing.T) {
	// An empty field under "rules only" is the author's choice answering, not a scan read
	// badly. Re-reading the paper would pay for a second answer to a question the
	// strategy refused to ask.
	worker, _ := scoredWorkerStub(t, "А111АА777", 0.99)
	ocr, ocrSeen := ocrTierStub(t, "А111АА777 водитель Петров И.И.", 0)
	model := &readingExtractor{byWord: map[string]string{"driver": "водитель"}, value: "Петров И.И."}
	s, repo, formID := scanParseService(t, "application/pdf", docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource: docautodom.ProviderSourceOff,
	}, model)

	doc, err := parseScan(s, formID, docautodom.StrategyRules)
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v", err)
	}
	if doc.Values["plate"] != "А 111 АА 777" || doc.Values["driver"] != "" {
		t.Fatalf("values = %+v, want exactly the fields the masks reached", doc.Values)
	}
	if repo.received.SourceText != "А111АА777" {
		t.Fatalf("source text = %q, want the scan read once, by the tier that spoke first", repo.received.SourceText)
	}
	if ocrSeen.count != 0 {
		t.Fatalf("ocr calls = %d, want a rules run never to enter the escalation branch", ocrSeen.count)
	}
	if model.calls != 0 {
		t.Fatalf("model calls = %d, want the strategy to have asked it nothing", model.calls)
	}
	if len(doc.Warnings) != 0 {
		t.Fatalf("warnings = %+v, want no escalation notice for a strategy that cannot be short of fields", doc.Warnings)
	}
}

func TestCoverageEscalationStaysHomeWhenTheModelIsMissing(t *testing.T) {
	// Without an extraction model the empty fields are the missing provider, and a second
	// read of the scan returns the same blanks from it. The run pays for nothing and says
	// once what is actually wrong.
	worker, _ := scoredWorkerStub(t, "А111АА777", 0.99)
	ocr, ocrSeen := ocrTierStub(t, "А111АА777 водитель Петров И.И.", 0)
	s, repo, formID := scanParseService(t, "application/pdf", docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource: docautodom.ProviderSourceOff,
	}, nil)

	doc, err := parseScan(s, formID, "")
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v", err)
	}
	if ocrSeen.count != 0 {
		t.Fatalf("ocr calls = %d, want no repeat bought for an extraction that cannot use it", ocrSeen.count)
	}
	if repo.received.SourceText != "А111АА777" {
		t.Fatalf("source text = %q, want the run to have stopped at the tier that answered", repo.received.SourceText)
	}
	if len(doc.Warnings) != 1 || doc.Warnings[0].Code != docautodom.WarnExtractionProviderMissing {
		t.Fatalf("warnings = %+v, want only the missing model reported", doc.Warnings)
	}
}

func TestQualityRepeatLeavesNoBudgetForCoverage(t *testing.T) {
	// Both gates can complain about one scan, and the scan is still one scan. After the
	// quality gate has moved the run to the next tier, the short form is the same bad
	// paper counted twice — so the third tier stays undialed and the notice tells what
	// the first two produced.
	worker, workerSeen := scoredWorkerStub(t, "мусор", 0.05)
	ocr, ocrSeen := ocrTierStub(t, "А111АА777", 0)
	vision, visionSeen := visionStub(t, "А111АА777 водитель Петров И.И.")
	model := &readingExtractor{byWord: map[string]string{"driver": "водитель"}, value: "Петров И.И."}
	s, repo, formID := scanParseService(t, "image/png", docautodom.RecognitionConfig{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: worker.URL,
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: ocr.URL, OCRAPIKey: "sk",
		VisionSource: docautodom.ProviderSourceOwn, VisionBaseURL: vision.URL, VisionModel: "vl",
		MinAvgConfidence: 0.6, MinWordCount: 8,
	}, model)

	doc, err := parseScan(s, formID, "")
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v", err)
	}
	if workerSeen.count != 1 || ocrSeen.count != 1 || visionSeen.count != 0 {
		t.Fatalf("calls worker=%d ocr=%d vision=%d, want one repeat in total across both gates",
			workerSeen.count, ocrSeen.count, visionSeen.count)
	}
	if doc.Values["driver"] != "" {
		t.Fatalf("values = %+v, want the form left as the second tier filled it", doc.Values)
	}
	if repo.received.SourceText != "А111АА777" {
		t.Fatalf("source text = %q, want the quality repeat to have landed on the classic tier", repo.received.SourceText)
	}
	msg := escalatedMessage(t, doc.Warnings)
	if !strings.Contains(msg, "прочитал ниже порогов качества") || strings.Contains(msg, "полей заполнено") {
		t.Fatalf("message = %q, want the quality escalation alone reported", msg)
	}
}
