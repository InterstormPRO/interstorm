package docauto

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// The reading tiers decide whether a scan becomes text at all, so the rules pinned
// here are the ones an administrator pays for: which source wins, what "switched off"
// means to the pipeline, that a tier's secret stays that tier's, and that the test
// button never puts a real document on the wire.

// envFallback names every environment default at once, so a test that asserts the row
// won can see that the environment said something different. The durations are written
// in nanoseconds because time.Duration literals in a table read as nothing.
func envFallback() config.DocautoConfig {
	return config.DocautoConfig{
		WorkerURL: "http://env-worker:8080", WorkerToken: "env-token", WorkerTimeout: 71_000 * time.Millisecond,
		OCREndpoint: "https://env-ocr.example", OCRAPIKey: "env-ocr-key", OCRFolderID: "env-folder",
		OCRModel: "env-ocr-model", OCRTimeout: 72_000 * time.Millisecond,
		LLMBaseURL: "https://env-llm.example/v1", LLMAPIKey: "env-llm-key", LLMModel: "env-model",
		LLMTimeout: 73_000 * time.Millisecond, VisionModel: "env-vision-model", VisionTimeout: 74_000 * time.Millisecond,
	}
}

// testEncryptor is the service's seal path. A row built without it would hold
// plaintext in a ciphertext column, and the resolver's read would not be the one a
// real installation takes.
func testEncryptor(t *testing.T) *secret.Encryptor {
	t.Helper()
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatalf("encryptor: %v", err)
	}
	return enc
}

func seal(t *testing.T, enc *secret.Encryptor, plain string) *string {
	t.Helper()
	sealed, err := enc.Encrypt(plain)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	return &sealed
}

func TestRecognitionResolvesEachTierOnItsOwn(t *testing.T) {
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		ExtractSource: docautodom.ProviderSourceOwn, ExtractBaseURL: "https://gateway.example/v1", ExtractModel: "text-model",
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: "http://worker.internal:8080",
		// The paid engine switched off by hand: the row's word, not an empty field.
		OCRSource:    docautodom.ProviderSourceOff,
		VisionSource: docautodom.ProviderSourceExtraction, VisionModel: "vl-model",
		MinAvgConfidence: 0.700, MaxLowConfidenceShare: 0.200, MinWordCount: 12,
	}}
	p := NewProviders(repo, nil, envFallback())

	cfg, err := p.Recognition(context.Background())
	if err != nil {
		t.Fatalf("Recognition: %v", err)
	}
	// An 'own' tier reads its own columns and never the environment's: a scan must
	// not end up on the account the deployment happened to start with.
	if cfg.WorkerURL != "http://worker.internal:8080" {
		t.Fatalf("worker url = %q, want the row's", cfg.WorkerURL)
	}
	if cfg.WorkerToken != "" {
		t.Fatalf("worker token = %q, want the env secret kept out of a tier that did not ask for it", cfg.WorkerToken)
	}
	// Off is not "fall through to the next engine": the tier reads as nothing, and
	// the pipeline reports it as switched off rather than unavailable.
	if cfg.OCRSource != docautodom.ProviderSourceOff || cfg.OCREndpoint != "" || cfg.OCRAPIKey != "" || cfg.OCRModel != "" {
		t.Fatalf("ocr = %+v, want an off tier resolved to nothing", cfg)
	}
	// Vision on 'extraction' borrows the endpoint the row chose for the model, key
	// included, and keeps its own model name — that is the whole source.
	if cfg.VisionBaseURL != "https://gateway.example/v1" || cfg.VisionAPIKey != "" || cfg.VisionModel != "vl-model" {
		t.Fatalf("vision = %+v, want the extraction endpoint with this tier's model", cfg)
	}
	if cfg.MinAvgConfidence != 0.700 || cfg.MaxLowConfidenceShare != 0.200 || cfg.MinWordCount != 12 {
		t.Fatalf("thresholds = %v/%v/%d, want the row's", cfg.MinAvgConfidence, cfg.MaxLowConfidenceShare, cfg.MinWordCount)
	}
	// An off tier does not promote anything: the worker stayed first and the vision
	// tier did not inherit the OCR engine's place in the chain.
	if cfg.WorkerSource != docautodom.ProviderSourceOwn {
		t.Fatalf("worker source = %q, want the switched-off OCR to move nothing", cfg.WorkerSource)
	}
}

func TestRecognitionOnAnUntouchedRowKeepsTheEnvironment(t *testing.T) {
	// The state every existing installation is in after migration 000126: the row
	// exists and says nothing, so the chain is the one the container was started
	// with, down to the timeouts.
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		MinAvgConfidence:      docautodom.DefaultMinAvgConfidence,
		MaxLowConfidenceShare: docautodom.DefaultMaxLowConfidenceShare,
		MinWordCount:          docautodom.DefaultMinWordCount,
	}}
	p := NewProviders(repo, nil, envFallback())

	cfg, err := p.Recognition(context.Background())
	if err != nil {
		t.Fatalf("Recognition: %v", err)
	}
	want := []struct {
		name, source, url, key string
	}{
		{docautodom.TierWorker, docautodom.ProviderSourceEnv, "http://env-worker:8080", "env-token"},
		{docautodom.TierOCR, docautodom.ProviderSourceEnv, "https://env-ocr.example", "env-ocr-key"},
		{docautodom.TierVision, docautodom.ProviderSourceEnv, "https://env-llm.example/v1", "env-llm-key"},
	}
	got := map[string][3]string{
		docautodom.TierWorker: {cfg.WorkerSource, cfg.WorkerURL, cfg.WorkerToken},
		docautodom.TierOCR:    {cfg.OCRSource, cfg.OCREndpoint, cfg.OCRAPIKey},
		docautodom.TierVision: {cfg.VisionSource, cfg.VisionBaseURL, cfg.VisionAPIKey},
	}
	for _, w := range want {
		if g := got[w.name]; g[0] != w.source || g[1] != w.url || g[2] != w.key {
			t.Fatalf("%s = %v, want %v from the environment", w.name, g, []string{w.source, w.url, w.key})
		}
	}
	if cfg.OCRModel != "env-ocr-model" || cfg.VisionModel != "env-vision-model" {
		t.Fatalf("models = %q/%q, want the environment's", cfg.OCRModel, cfg.VisionModel)
	}
	// Timeouts: 0 in the column means the deployment's value, which is what keeps a
	// restarted container's DOC_WORKER_TIMEOUT working after an upgrade.
	if cfg.WorkerTimeout.String() != "1m11s" || cfg.OCRTimeout.String() != "1m12s" || cfg.VisionTimeout.String() != "1m14s" {
		t.Fatalf("timeouts = %v/%v/%v, want the environment's", cfg.WorkerTimeout, cfg.OCRTimeout, cfg.VisionTimeout)
	}
	if cfg.ExtractTimeout.String() != "1m13s" {
		t.Fatalf("extract timeout = %v, want DOCAUTO_LLM_TIMEOUT", cfg.ExtractTimeout)
	}
	if cfg.MinAvgConfidence != docautodom.DefaultMinAvgConfidence || cfg.MinWordCount != docautodom.DefaultMinWordCount {
		t.Fatalf("thresholds = %v/%d, want the shipped gate", cfg.MinAvgConfidence, cfg.MinWordCount)
	}
}

func TestRecognitionTimeoutsOverrideTheEnvironment(t *testing.T) {
	seconds := 5
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		WorkerSource: docautodom.ProviderSourceEnv, WorkerTimeoutSeconds: 90, OCRTimeoutSeconds: 30,
	}}
	p := NewProviders(repo, nil, envFallback())

	cfg, err := p.Recognition(context.Background())
	if err != nil {
		t.Fatalf("Recognition: %v", err)
	}
	if cfg.WorkerTimeout.String() != "1m30s" || cfg.OCRTimeout.String() != "30s" {
		t.Fatalf("timeouts = %v/%v, want the row's seconds", cfg.WorkerTimeout, cfg.OCRTimeout)
	}
	// A column that stayed 0 falls back; a column the panel wrote wins. The two paths
	// have to stay distinguishable or the page cannot un-set what it set.
	if cfg.VisionTimeout.String() != "1m14s" {
		t.Fatalf("vision timeout = %v, want the environment's for an unwritten column", cfg.VisionTimeout)
	}
	if cfg.ExtractTimeout.String() != "1m13s" {
		t.Fatalf("extract timeout = %v, want DOCAUTO_LLM_TIMEOUT while the box is empty", cfg.ExtractTimeout)
	}

	// The same row with a form on top answers about the screen: the administrator
	// pressed Test before saving.
	fromForm, err := p.recognition(context.Background(), &repo.stored, &docautodom.ProviderSettingsInput{
		ExtractTimeoutSeconds: &seconds,
	})
	if err != nil {
		t.Fatalf("recognition with a form: %v", err)
	}
	if fromForm.ExtractTimeout.String() != "5s" {
		t.Fatalf("extract timeout = %v, want the unsaved 5 seconds", fromForm.ExtractTimeout)
	}
	// A form that named a switched-off tier wins over the row that had it on: the
	// probe answers about what is on the screen, including what was never saved.
	off, err := p.recognition(context.Background(), &repo.stored, &docautodom.ProviderSettingsInput{
		WorkerSource: docautodom.ProviderSourceOff,
	})
	if err != nil {
		t.Fatalf("recognition with an off form: %v", err)
	}
	if off.WorkerSource != docautodom.ProviderSourceOff || off.WorkerURL != "" {
		t.Fatalf("worker = %+v, want the unsaved off honoured", off)
	}
}

func TestRecognitionAcceptsWhatATierReported(t *testing.T) {
	// The gate commit C drives: a reading is accepted unless a reported metric says
	// otherwise, and a provider that reports nothing is not treated as a bad one.
	cfg := docautodom.RecognitionConfig{MinAvgConfidence: 0.6, MaxLowConfidenceShare: 0.35, MinWordCount: 8}
	if !cfg.Accepts(docautodom.ReadingStats{Words: 40, AvgConfidence: 0.9, UnsureShare: 0.05}) {
		t.Fatal("a clean reading was refused")
	}
	if cfg.Accepts(docautodom.ReadingStats{Words: 40, AvgConfidence: 0.4, UnsureShare: 0.05}) {
		t.Fatal("a low-confidence reading was accepted")
	}
	if cfg.Accepts(docautodom.ReadingStats{Words: 40, AvgConfidence: 0.9, UnsureShare: 0.9}) {
		t.Fatal("a reading made of unsure words was accepted")
	}
	if cfg.Accepts(docautodom.ReadingStats{Words: 3, AvgConfidence: 0.99}) {
		t.Fatal("a three-word reading cleared the word floor")
	}
	// Yandex reports no per-word score and a vision model returns no boxes: -1 is
	// "unknown", and escalating on unknown buys a second opinion that cannot be
	// compared with the first.
	if !cfg.Accepts(docautodom.ReadingStats{Words: 40, AvgConfidence: -1}) {
		t.Fatal("a reading without a reported score was refused")
	}
	if cfg.Accepts(docautodom.ReadingStats{}) {
		t.Fatal("no words at all cleared the gate")
	}
	// A gate switched off is a stored 0, not a missing column.
	off := docautodom.RecognitionConfig{MinAvgConfidence: 0, MaxLowConfidenceShare: 0, MinWordCount: 0}
	if !off.Accepts(docautodom.ReadingStats{Words: 1, AvgConfidence: 0.01, UnsureShare: 1}) {
		t.Fatal("a zeroed gate still escalated, want the administrator's off switch honoured")
	}

	// ReadingStatsOf is the measurement itself: negatives are left out of both the
	// mean and the denominator rather than averaged in as zeroes.
	stats := docautodom.ReadingStatsOf(4, []float64{0.9, -1, 0.5, 0.2})
	if stats.Words != 4 || stats.AvgConfidence != (0.9+0.5+0.2)/3 {
		t.Fatalf("stats = %+v, want the scored words only", stats)
	}
	if stats.UnsureShare != 1.0/3.0 {
		t.Fatalf("unsure share = %v, want one word of three under the line", stats.UnsureShare)
	}
	if all := docautodom.ReadingStatsOf(2, []float64{-1, -1}); all.AvgConfidence != -1 || all.UnsureShare != 0 {
		t.Fatalf("stats = %+v, want an unscored reading reported as unknown", all)
	}
}

func TestUpdateSettingsStoresEveryTierAndSealsItsOwnKey(t *testing.T) {
	enc := testEncryptor(t)
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		// The row a migrated installation holds: the shipped gate, and two timeouts
		// somebody set before this save.
		MinAvgConfidence: docautodom.DefaultMinAvgConfidence, MaxLowConfidenceShare: docautodom.DefaultMaxLowConfidenceShare,
		MinWordCount: docautodom.DefaultMinWordCount, WorkerTimeoutSeconds: 40, OCRTimeoutSeconds: 33,
	}}
	p := NewProviders(repo, enc, envFallback())
	workerToken, ocrKey, visionKey := "worker-shared", "sk-ocr", "sk-vision"
	zero := 0
	saved, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: "http://127.0.0.1:8080/", WorkerToken: &workerToken,
		WorkerTimeoutSeconds: &zero,
		OCRSource:            docautodom.ProviderSourceOwn, OCREndpoint: "https://ocr.example/v1", OCRAPIKey: &ocrKey,
		OCRFolderID: "folder-2", OCRModel: "page",
		VisionSource: docautodom.ProviderSourceOwn, VisionBaseURL: "https://vision.example/v1", VisionAPIKey: &visionKey,
		VisionModel: "gpt-vision",
	}, uuid.New())
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	// The worker lives on the same docker network as the API, so loopback and the
	// service name are legitimate targets — unlike an extraction gateway, which an
	// administrator could otherwise point at a metadata endpoint.
	if saved.WorkerURL != "http://127.0.0.1:8080" {
		t.Fatalf("worker url = %q, want the trailing slash trimmed and loopback kept", saved.WorkerURL)
	}
	if !saved.WorkerKeySet || !saved.OCRKeySet || !saved.VisionKeySet || saved.HasAPIKey() {
		t.Fatalf("flags = %+v, want the three tier keys reported and no extraction key", saved)
	}
	if saved.WorkerTokenCiphertext != nil || saved.OCRAPIKeyCiphertext != nil || saved.VisionAPIKeyCiphertext != nil {
		t.Fatal("the settings view carried a ciphertext")
	}
	stored := repo.saved
	if stored.WorkerTokenCiphertext == nil || *stored.WorkerTokenCiphertext == workerToken ||
		*stored.WorkerTokenCiphertext == *stored.OCRAPIKeyCiphertext ||
		*stored.WorkerTokenCiphertext == *stored.VisionAPIKeyCiphertext {
		t.Fatal("tier secrets were not sealed apart from each other")
	}
	// The opened secrets go to the tier they belong to and nowhere else: clearing one
	// key cannot unauthenticate a container.
	cfg, err := p.Recognition(context.Background())
	if err != nil {
		t.Fatalf("Recognition: %v", err)
	}
	if cfg.WorkerToken != workerToken || cfg.OCRAPIKey != ocrKey || cfg.VisionAPIKey != visionKey {
		t.Fatal("a tier opened another tier's secret")
	}
	// A box the form carried replaces the row — and the carried 0 means "back to the
	// environment". A box the form did not carry keeps what is stored.
	if stored.WorkerTimeoutSeconds != 0 {
		t.Fatalf("worker timeout = %d, want the typed zero to override the stored 40", stored.WorkerTimeoutSeconds)
	}
	if stored.OCRTimeoutSeconds != 33 {
		t.Fatalf("ocr timeout = %d, want an omitted field to keep the stored value", stored.OCRTimeoutSeconds)
	}
	// The thresholds were absent from this request, and a partial save must not zero
	// the gate: they are pointers for exactly that reason.
	if saved.MinAvgConfidence != docautodom.DefaultMinAvgConfidence || saved.MinWordCount != docautodom.DefaultMinWordCount {
		t.Fatalf("thresholds = %v/%d, want an omitted section to leave the gate alone",
			saved.MinAvgConfidence, saved.MinWordCount)
	}

	// Erasing one key says nothing about the other two.
	blank := ""
	again, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		WorkerSource: docautodom.ProviderSourceOwn,
		OCRSource:    docautodom.ProviderSourceOwn,
		OCRAPIKey:    &blank,
		VisionSource: docautodom.ProviderSourceOwn,
	}, uuid.New())
	if err != nil {
		t.Fatalf("UpdateSettings clearing one key: %v", err)
	}
	if again.OCRKeySet {
		t.Fatal("ocr key = set, want the cleared field honoured")
	}
	if !again.WorkerKeySet || !again.VisionKeySet {
		t.Fatalf("flags = %+v, want the two keys this save said nothing about kept", again)
	}
}

func TestUpdateSettingsRefusesWhatCannotReadAScan(t *testing.T) {
	p, _ := providerService(&fakeProviderRepo{}, config.DocautoConfig{}, nil)
	own, env, model := docautodom.ProviderSourceOwn, docautodom.ProviderSourceEnv, "m"
	cases := []struct {
		name string
		in   docautodom.ProviderSettingsInput
	}{
		{"unknown tier source", docautodom.ProviderSettingsInput{WorkerSource: "whichever"}},
		{"worker on its own with no url", docautodom.ProviderSettingsInput{WorkerSource: own}},
		{"worker url that is not one", docautodom.ProviderSettingsInput{WorkerSource: own, WorkerURL: "not a url"}},
		{"worker asked to borrow the extraction provider", docautodom.ProviderSettingsInput{WorkerSource: docautodom.ProviderSourceExtraction}},
		{"ocr asked to borrow the extraction provider", docautodom.ProviderSettingsInput{OCRSource: docautodom.ProviderSourceExtraction}},
		{"vision own with no url", docautodom.ProviderSettingsInput{VisionSource: own, VisionModel: model}},
		{"vision own with no model", docautodom.ProviderSettingsInput{VisionSource: own, VisionBaseURL: "https://v.example/v1"}},
		{"vision url that is not one", docautodom.ProviderSettingsInput{VisionSource: own, VisionBaseURL: "v.example", VisionModel: model}},
		{"ocr endpoint that is not one", docautodom.ProviderSettingsInput{OCRSource: own, OCREndpoint: "ocr.example"}},
		{"a timeout past any request", docautodom.ProviderSettingsInput{WorkerSource: env, WorkerTimeoutSeconds: intPtr(maxTimeoutSeconds + 1)}},
		{"a confidence out of range", docautodom.ProviderSettingsInput{WorkerSource: env, MinAvgConfidence: floatPtr(1.5)}},
		{"a share out of range", docautodom.ProviderSettingsInput{WorkerSource: env, MaxLowConfidenceShare: floatPtr(-0.1)}},
		{"a word floor nobody meant", docautodom.ProviderSettingsInput{WorkerSource: env, MinWordCount: intPtr(maxMinWordCount + 1)}},
	}
	for _, tc := range cases {
		if _, err := p.UpdateSettings(context.Background(), tc.in, uuid.New()); !errors.Is(err, docautodom.ErrInvalidInput) {
			t.Fatalf("%s: err = %v, want the form refused rather than stored", tc.name, err)
		}
	}
	// Off needs nothing besides the word for it: the state an installation with no
	// OCR account at all is in.
	off, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		WorkerSource: docautodom.ProviderSourceOff, OCRSource: docautodom.ProviderSourceOff,
		VisionSource: docautodom.ProviderSourceOff,
	}, uuid.New())
	if err != nil {
		t.Fatalf("switching every tier off: %v", err)
	}
	if off.WorkerSource != docautodom.ProviderSourceOff || off.OCRSource != docautodom.ProviderSourceOff || off.VisionSource != docautodom.ProviderSourceOff {
		t.Fatalf("saved = %+v, want all three tiers off", off)
	}
	tiers, err := p.RecognitionStatus(context.Background())
	if err != nil {
		t.Fatalf("RecognitionStatus: %v", err)
	}
	for _, tier := range tiers {
		if tier.Name == docautodom.TierDigital {
			continue
		}
		if tier.State != docautodom.TierStateOff || tier.Configured {
			t.Fatalf("tier %s = %+v, want off reported as a choice and not as a problem", tier.Name, tier)
		}
		if tier.Note != "" {
			t.Fatalf("tier %s note = %q, want no variables named for a tier nobody will call", tier.Name, tier.Note)
		}
	}
}

// stubWorker answers /health the way the container does.
func stubWorker(t *testing.T, wantAuth string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Errorf("worker probe path = %q, want /health", r.URL.Path)
		}
		if r.Method != http.MethodGet {
			t.Errorf("worker probe method = %s, want GET — /health is the cheapest answer it has", r.Method)
		}
		if wantAuth != "" && r.Header.Get("Authorization") != wantAuth {
			t.Errorf("worker probe auth = %q, want %q", r.Header.Get("Authorization"), wantAuth)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","engine":"tesseract","version":"5.3.4"}`))
	}))
}

func TestRecognitionTestPingsTheWorkerAndReportsTheEngine(t *testing.T) {
	enc := testEncryptor(t)
	srv := stubWorker(t, "Bearer worker-shared")
	defer srv.Close()

	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: srv.URL,
		WorkerTokenCiphertext: seal(t, enc, "worker-shared"),
	}}
	p := NewProviders(repo, enc, config.DocautoConfig{})
	result, err := p.TestRecognition(context.Background(), docautodom.TierWorker, docautodom.ProviderSettingsInput{
		WorkerSource: docautodom.ProviderSourceOwn,
	})
	if err != nil {
		t.Fatalf("TestRecognition: %v", err)
	}
	if !result.OK || !strings.Contains(result.Detail, "5.3.4") {
		t.Fatalf("result = %+v, want the tesseract build the image carries", result)
	}

	// An unreachable container is an answer, not a failure of the request: the page
	// shows the reason beside the field that caused it.
	down := NewProviders(&fakeProviderRepo{stored: docautodom.ProviderSettings{
		WorkerSource: docautodom.ProviderSourceOwn, WorkerURL: "http://127.0.0.1:1",
	}}, nil, config.DocautoConfig{})
	bad, err := down.TestRecognition(context.Background(), docautodom.TierWorker, docautodom.ProviderSettingsInput{})
	if err != nil {
		t.Fatalf("TestRecognition against a stopped worker: %v", err)
	}
	if bad.OK || bad.Detail == "" {
		t.Fatalf("result = %+v, want ok:false naming why the worker is not there", bad)
	}

	// A tier the administrator switched off is not pinged at all, and an 'env' tier on
	// an installation with no DOC_WORKER_URL says so rather than dialling nothing.
	off := NewProviders(&fakeProviderRepo{stored: docautodom.ProviderSettings{
		WorkerSource: docautodom.ProviderSourceOff, WorkerURL: srv.URL,
	}}, nil, config.DocautoConfig{})
	offResult, err := off.TestRecognition(context.Background(), docautodom.TierWorker, docautodom.ProviderSettingsInput{})
	if err != nil || offResult.OK || !strings.Contains(offResult.Detail, "switched off") {
		t.Fatalf("result = %+v/%v, want the off answer instead of a request", offResult, err)
	}
	envOnly := NewProviders(&fakeProviderRepo{}, nil, config.DocautoConfig{})
	envResult, err := envOnly.TestRecognition(context.Background(), docautodom.TierWorker, docautodom.ProviderSettingsInput{})
	if err != nil || envResult.OK || !strings.Contains(envResult.Detail, "DOC_WORKER_URL") {
		t.Fatalf("result = %+v/%v, want the missing variable named", envResult, err)
	}

	if _, err := p.TestRecognition(context.Background(), "thumbnail", docautodom.ProviderSettingsInput{}); !errors.Is(err, docautodom.ErrInvalidInput) {
		t.Fatalf("unknown tier err = %v, want ErrInvalidInput", err)
	}
}

// ocrStub answers like Vision OCR's recogniseText, recording what it was sent.
func ocrStub(t *testing.T, fullText string, status int) (*httptest.Server, *bytes.Buffer, *map[string]string) {
	t.Helper()
	body := new(bytes.Buffer)
	headers := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = body.ReadFrom(r.Body)
		headers["auth"] = r.Header.Get("Authorization")
		headers["folder"] = r.Header.Get("x-folder-id")
		w.Header().Set("Content-Type", "application/json")
		if status != 0 && status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"fault":{"code":"UNAUTHENTICATED"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"result": map[string]any{"textAnnotation": map[string]any{"fullText": fullText}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, body, &headers
}

func TestRecognitionTestSendsOnlyTheImageTheServerDrew(t *testing.T) {
	// The guarantee the whole probe design exists for: pressing Test against an
	// endpoint somebody just typed must not put a user's document on the wire. What
	// leaves is a PNG this process drew, the same bytes every time.
	srv, body, headers := ocrStub(t, "PROBE 1234", http.StatusOK)
	enc := testEncryptor(t)
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: srv.URL,
		OCRAPIKeyCiphertext: seal(t, enc, "sk-ocr"), OCRFolderID: "folder-2",
	}}
	p := NewProviders(repo, enc, config.DocautoConfig{})
	result, err := p.TestRecognition(context.Background(), docautodom.TierOCR, docautodom.ProviderSettingsInput{})
	if err != nil {
		t.Fatalf("TestRecognition: %v", err)
	}
	if !result.OK || !strings.Contains(result.Detail, "PROBE 1234") {
		t.Fatalf("result = %+v, want the probe text the mock read", result)
	}
	if (*headers)["auth"] != "Api-Key sk-ocr" || (*headers)["folder"] != "folder-2" {
		t.Fatalf("headers = %v, want the tier's own key and folder", *headers)
	}

	var sent struct {
		MimeType string `json:"mimeType"`
		Content  string `json:"content"`
	}
	if err := json.Unmarshal(body.Bytes(), &sent); err != nil {
		t.Fatalf("the probe is not the OCR request shape: %v", err)
	}
	if sent.MimeType != "image/png" {
		t.Fatalf("probe mime = %q, want a png this server encoded", sent.MimeType)
	}
	raw, err := base64.StdEncoding.DecodeString(sent.Content)
	if err != nil {
		t.Fatalf("probe content: %v", err)
	}
	if !looksLikeProbePNG(raw) {
		t.Fatalf("probe bytes = %d of something else, want the drawn image", len(raw))
	}
}

// looksLikeProbePNG checks the uploaded bytes are the synthetic probe: a decodable png
// of the size probeImage draws. Anything else means a document went out.
func looksLikeProbePNG(raw []byte) bool {
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	bounds := img.Bounds()
	return bounds.Dx() == 480 && bounds.Dy() == 120
}

func TestRecognitionTestReadsWhatTheTierSaw(t *testing.T) {
	answers := []struct {
		name, fullText, wantDetail string
		wantOK                     bool
	}{
		{"a clean read", "PROBE 1234", "PROBE 1234", true},
		{"a misread of the same picture", "PB0DE 1234", "PB0DE", true},
		{"an empty answer", "", "no text", false},
		{"noise instead of words", "|||--~~~", "characters nobody can read", false},
	}
	key := "sk-from-the-form"
	for _, tc := range answers {
		srv, _, _ := ocrStub(t, tc.fullText, http.StatusOK)
		// The key arrives on the form rather than the row: the probe has to answer
		// about what is on the screen before anything was saved or sealed.
		repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
			OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: srv.URL,
		}}
		p := NewProviders(repo, nil, config.DocautoConfig{})
		result, err := p.TestRecognition(context.Background(), docautodom.TierOCR, docautodom.ProviderSettingsInput{
			OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: srv.URL, OCRAPIKey: &key,
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if result.OK != tc.wantOK {
			t.Fatalf("%s: ok = %v with %q, want %v", tc.name, result.OK, result.Detail, tc.wantOK)
		}
		if !strings.Contains(result.Detail, tc.wantDetail) {
			t.Fatalf("%s: detail = %q, want it to carry %q", tc.name, result.Detail, tc.wantDetail)
		}
	}

	// A refused key comes back as the provider's answer, not as a 400 from this API:
	// the administrator needs to see which of the two said no.
	srv, _, _ := ocrStub(t, "", http.StatusUnauthorized)
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		OCRSource: docautodom.ProviderSourceOwn, OCREndpoint: srv.URL,
	}}
	p := NewProviders(repo, nil, config.DocautoConfig{})
	result, err := p.TestRecognition(context.Background(), docautodom.TierOCR, docautodom.ProviderSettingsInput{
		OCRAPIKey: &key,
	})
	if err != nil {
		t.Fatalf("a refused key must not fail the request: %v", err)
	}
	if result.OK || !strings.Contains(result.Detail, "401") {
		t.Fatalf("result = %+v, want the status the endpoint answered with", result)
	}
}

func TestRecognitionTestVisionBorrowsTheExtractionEndpoint(t *testing.T) {
	var got struct{ path, auth, body string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		got.auth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		got.body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"PROBE 1234"}}]}`))
	}))
	defer srv.Close()

	enc := testEncryptor(t)
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		ExtractSource: docautodom.ProviderSourceOwn, ExtractBaseURL: srv.URL, ExtractModel: "text-model",
		ExtractAPIKeyCiphertext: seal(t, enc, "sk-extraction"),
		VisionSource:            docautodom.ProviderSourceExtraction, VisionModel: "vl-model",
	}}
	p := NewProviders(repo, enc, config.DocautoConfig{})
	result, err := p.TestRecognition(context.Background(), docautodom.TierVision, docautodom.ProviderSettingsInput{})
	if err != nil {
		t.Fatalf("TestRecognition: %v", err)
	}
	// One gateway, two model names: the tier asked the extraction endpoint for a
	// vision call and paid for the model it named, not the one the row stores.
	if !result.OK || got.path != "/chat/completions" || got.auth != "Bearer sk-extraction" {
		t.Fatalf("result = %+v, path = %q, auth = %q, want the borrowed gateway", result, got.path, got.auth)
	}
	if !strings.Contains(got.body, "vl-model") || strings.Contains(got.body, "text-model") {
		t.Fatalf("body = %.200s, want the vision model and not the extraction one", got.body)
	}
	if !strings.Contains(got.body, "image_url") {
		t.Fatalf("body = %.200s, want an image content part", got.body)
	}
}

func TestProbeImageIsTheSamePictureEveryTime(t *testing.T) {
	first, err := probeImage()
	if err != nil {
		t.Fatalf("probeImage: %v", err)
	}
	second, err := probeImage()
	if err != nil {
		t.Fatalf("probeImage: %v", err)
	}
	// Two providers probed a minute apart must be compared against the same bytes,
	// and a failure has to be reproducible from a bug report.
	if !bytes.Equal(first, second) {
		t.Fatal("the probe image changed between calls, want fixed bytes")
	}
	img, err := png.Decode(bytes.NewReader(first))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != 480 || bounds.Dy() != 120 {
		t.Fatalf("probe image = %dx%d, want the enlarged 7x13 bitmap", bounds.Dx(), bounds.Dy())
	}
	// White paper, black ink: an all-white image would prove the encoder works and
	// nothing about whether a provider can read.
	ink := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r < 0x8000 && g < 0x8000 && b < 0x8000 {
				ink++
			}
		}
	}
	if ink == 0 || ink > bounds.Dx()*bounds.Dy()/4 {
		t.Fatalf("ink pixels = %d of %d, want glyphs and not a filled page", ink, bounds.Dx()*bounds.Dy())
	}
}

func intPtr(v int) *int           { return &v }
func floatPtr(v float64) *float64 { return &v }
