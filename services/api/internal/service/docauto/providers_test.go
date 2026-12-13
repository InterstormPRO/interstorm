package docauto

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/llm"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// The settings row is the only place an administrator can say which model the
// document blocks pay for, so the rules it follows have to be pinned: which
// source wins, what "no provider" means (a degradation, not an error), and that
// a stored key never leaves the building.

// fakeProviderRepo is the singleton row as the resolver sees it.
type fakeProviderRepo struct {
	stored docautodom.ProviderSettings
	err    error
	saved  *docautodom.ProviderSettings
}

func (f *fakeProviderRepo) GetProviderSettings(context.Context) (*docautodom.ProviderSettings, error) {
	if f.err != nil {
		return nil, f.err
	}
	stored := f.stored
	return &stored, nil
}

func (f *fakeProviderRepo) SaveProviderSettings(_ context.Context, s *docautodom.ProviderSettings) error {
	copied := *s
	f.saved = &copied
	f.stored = copied
	return nil
}

// stubCompleter records nothing itself; the factory below does, so a test can see
// exactly which endpoint the resolver chose.
type stubCompleter struct {
	answer string
	err    error
}

func (s stubCompleter) Chat(context.Context, string, string, int) (string, error) {
	return s.answer, s.err
}

type fakeMeetingLLM struct {
	cfg llm.Config
	err error
}

func (f fakeMeetingLLM) EffectiveLLM(context.Context) (llm.Config, error) { return f.cfg, f.err }

// providerService builds the resolver with a recording completer factory, so the
// assertions are about the configuration it selected rather than about a model.
func providerService(repo docautodom.ProviderRepository, fallback config.DocautoConfig, m MeetingLLM) (*ProviderService, *[]llm.Config) {
	var seen []llm.Config
	p := NewProviders(repo, nil, fallback)
	p.newCompleter = func(cfg llm.Config) TextCompleter {
		seen = append(seen, cfg)
		return stubCompleter{answer: `{"values":{}}`}
	}
	if m != nil {
		p.WithMeetings(m)
	}
	return p, &seen
}

func TestExtractionUsesTheStoredOwnProvider(t *testing.T) {
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		ExtractSource:  docautodom.ProviderSourceOwn,
		ExtractBaseURL: "https://llm.internal/v1",
		ExtractModel:   "row-model",
	}}
	// The environment names a different endpoint: the row must win, because that
	// is what the administrator's choice means.
	p, seen := providerService(repo, config.DocautoConfig{
		LLMBaseURL: "https://env.example/v1", LLMModel: "env-model",
	}, nil)

	extractor, source, err := p.Extraction(context.Background())
	if err != nil {
		t.Fatalf("Extraction: %v", err)
	}
	if extractor == nil || source != docautodom.ProviderSourceOwn {
		t.Fatalf("extraction = %v/%s, want an extractor from the own row", extractor, source)
	}
	if len(*seen) != 1 || (*seen)[0].BaseURL != "https://llm.internal/v1" || (*seen)[0].Model != "row-model" {
		t.Fatalf("configs = %+v, want the row's endpoint", *seen)
	}
}

func TestExtractionKeepsTheEnvironmentWhileTheRowSaysEnv(t *testing.T) {
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{ExtractSource: docautodom.ProviderSourceEnv}}
	p, seen := providerService(repo, config.DocautoConfig{
		LLMBaseURL: "https://env.example/v1", LLMAPIKey: "env-key", LLMModel: "env-model",
	}, nil)

	extractor, source, err := p.Extraction(context.Background())
	if err != nil {
		t.Fatalf("Extraction: %v", err)
	}
	if source != docautodom.ProviderSourceEnv || extractor == nil {
		t.Fatalf("extraction = %v/%s, want the env provider", extractor, source)
	}
	if (*seen)[0].APIKey != "env-key" {
		t.Fatalf("key = %q, want the environment one", (*seen)[0].APIKey)
	}
}

func TestExtractionWithNothingConfiguredIsNoneAndNoError(t *testing.T) {
	// This is the state the parse block degrades on. A resolver that returned an
	// error here would turn "nobody set a model yet" into a failed automation.
	p, seen := providerService(&fakeProviderRepo{}, config.DocautoConfig{}, nil)

	extractor, source, err := p.Extraction(context.Background())
	if err != nil {
		t.Fatalf("Extraction err = %v, want none", err)
	}
	if extractor != nil || source != docautodom.ProviderSourceNone {
		t.Fatalf("extraction = %v/%s, want a nil extractor and source none", extractor, source)
	}
	if len(*seen) != 0 {
		t.Fatalf("configs = %+v, want no client built for an empty provider", *seen)
	}
}

func TestExtractionBorrowedFromMeetings(t *testing.T) {
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{ExtractSource: docautodom.ProviderSourceMeetings}}
	meetings := fakeMeetingLLM{cfg: llm.Config{BaseURL: "https://meet.example/v1", Model: "protocol-model", APIKey: "meet-key"}}
	p, seen := providerService(repo, config.DocautoConfig{}, meetings)

	_, source, err := p.Extraction(context.Background())
	if err != nil {
		t.Fatalf("Extraction: %v", err)
	}
	if source != docautodom.ProviderSourceMeetings || (*seen)[0].APIKey != "meet-key" {
		t.Fatalf("source = %s with %+v, want the meetings provider reused verbatim", source, *seen)
	}

	// Meetings unconfigured is the same degradation as nothing configured: the
	// admin pointed the block at a provider that does not exist yet, and the run
	// still has its rules.
	failed, _ := providerService(repo, config.DocautoConfig{}, fakeMeetingLLM{err: errors.New("no protocol provider")})
	extractor, source, err := failed.Extraction(context.Background())
	if err != nil || extractor != nil || source != docautodom.ProviderSourceNone {
		t.Fatalf("extraction = %v/%s/%v, want a degraded none when the borrowed provider is missing", extractor, source, err)
	}
}

func TestProviderKeyIsSealedAndNeverDisplayed(t *testing.T) {
	enc, err := secret.NewEncryptor(make([]byte, 32))
	if err != nil {
		t.Fatalf("encryptor: %v", err)
	}
	repo := &fakeProviderRepo{}
	p := NewProviders(repo, enc, config.DocautoConfig{})
	key := "sk-row-secret"
	saved, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource:  docautodom.ProviderSourceOwn,
		ExtractBaseURL: "https://own.example/v1",
		ExtractModel:   "own-model",
		APIKey:         &key,
	}, uuid.New())
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if saved.ExtractAPIKeyCiphertext != nil {
		t.Fatal("the settings view carried a ciphertext")
	}
	if !saved.APIKeySet {
		t.Fatal("api_key_set = false, want the form told a key is stored")
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "sk-row") {
		t.Fatalf("settings view = %s, want no trace of the key", raw)
	}
	if repo.saved.ExtractAPIKeyCiphertext == nil || *repo.saved.ExtractAPIKeyCiphertext == key {
		t.Fatalf("stored key = %v, want sealed ciphertext", repo.saved.ExtractAPIKeyCiphertext)
	}

	// The one place the key is needed is the client built for a run.
	p.newCompleter = func(cfg llm.Config) TextCompleter { return stubCompleter{} }
	_, source, err := p.Extraction(context.Background())
	if err != nil || source != docautodom.ProviderSourceOwn {
		t.Fatalf("extraction = %s/%v", source, err)
	}

	// An omitted key in a later save keeps the stored one; "" clears it.
	again, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource: docautodom.ProviderSourceOwn,
	}, uuid.New())
	if err != nil {
		t.Fatalf("UpdateSettings without a key: %v", err)
	}
	if !again.APIKeySet {
		t.Fatal("api_key_set = false, want the stored key kept across a save")
	}
	blank := ""
	cleared, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource: docautodom.ProviderSourceOwn,
		APIKey:        &blank,
	}, uuid.New())
	if err != nil {
		t.Fatalf("UpdateSettings clearing the key: %v", err)
	}
	if cleared.APIKeySet {
		t.Fatal("api_key_set = true, want an explicit empty key to clear it")
	}

	// A source change that clears the key in the same save has to do both: the
	// form lets an administrator check "clear the key" and then pick another
	// source before pressing save, and a ciphertext kept for the provider nobody
	// selected is a secret that was already destroyed.
	rekeyed, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource: docautodom.ProviderSourceOwn,
		APIKey:        &key,
	}, uuid.New())
	if err != nil {
		t.Fatalf("UpdateSettings with a new key: %v", err)
	}
	if !rekeyed.APIKeySet {
		t.Fatal("api_key_set = false, want the key stored again")
	}
	offEnv, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource: docautodom.ProviderSourceEnv,
		APIKey:        &blank,
	}, uuid.New())
	if err != nil {
		t.Fatalf("UpdateSettings switching to env: %v", err)
	}
	if offEnv.APIKeySet || repo.saved.ExtractAPIKeyCiphertext != nil {
		t.Fatalf("api_key_set = %v with ciphertext %v, want the clear to survive a source change",
			offEnv.APIKeySet, repo.saved.ExtractAPIKeyCiphertext)
	}
}

func TestUpdateSettingsRefusesWhatCannotWork(t *testing.T) {
	p, _ := providerService(&fakeProviderRepo{}, config.DocautoConfig{}, nil)
	if _, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource: "anything",
	}, uuid.New()); !errors.Is(err, docautodom.ErrInvalidInput) {
		t.Fatalf("unknown source err = %v, want ErrInvalidInput", err)
	}
	if _, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource: docautodom.ProviderSourceOwn,
	}, uuid.New()); !errors.Is(err, docautodom.ErrInvalidInput) {
		t.Fatalf("empty own row err = %v, want the form refused rather than stored", err)
	}
	if _, err := p.UpdateSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource:  docautodom.ProviderSourceOwn,
		ExtractBaseURL: "not a url",
		ExtractModel:   "m",
	}, uuid.New()); !errors.Is(err, docautodom.ErrInvalidInput) {
		t.Fatalf("bad base URL err = %v, want ErrInvalidInput", err)
	}
}

func TestRecognitionStatusNamesTheVariableForEachOffTier(t *testing.T) {
	// An installation that never opened the tab follows the environment, and the
	// page's job is to say what is missing and where to set it.
	p, _ := providerService(&fakeProviderRepo{}, config.DocautoConfig{}, nil)
	tiers, err := p.RecognitionStatus(context.Background())
	if err != nil {
		t.Fatalf("RecognitionStatus: %v", err)
	}

	byName := map[string]docautodom.RecognitionTier{}
	for _, tier := range tiers {
		byName[tier.Name] = tier
	}
	if len(tiers) != 4 {
		t.Fatalf("tiers = %+v, want the three recognition engines plus digital", tiers)
	}
	if !byName["digital"].Configured {
		t.Fatal("digital = off, want a file with its own text always readable")
	}
	for _, name := range []string{"doc_worker", "ocr", "vision"} {
		tier, ok := byName[name]
		if !ok {
			t.Fatalf("no %q tier", name)
		}
		if tier.Configured {
			t.Fatalf("%s = configured, want off on an empty environment", name)
		}
		// Chosen by the environment and unusable is a different sentence from
		// switched off, and only the first one points an operator at a variable.
		if tier.Source != docautodom.ProviderSourceEnv {
			t.Fatalf("%s source = %q, want env on an untouched row", name, tier.Source)
		}
		if tier.State != docautodom.TierStateIncomplete {
			t.Fatalf("%s state = %q, want incomplete rather than an administrator's off", name, tier.State)
		}
		if !strings.Contains(tier.Note, "DOC") {
			t.Fatalf("%s note = %q, want the variable to set", name, tier.Note)
		}
	}

	on, _ := providerService(&fakeProviderRepo{}, config.DocautoConfig{
		WorkerURL: "http://doc-worker:8000", OCREndpoint: "https://vision.api.yclouds.com",
		OCRAPIKey: "k", LLMBaseURL: "https://llm.example/v1", VisionModel: "vision",
	}, nil)
	onTiers, err := on.RecognitionStatus(context.Background())
	if err != nil {
		t.Fatalf("RecognitionStatus: %v", err)
	}
	for _, tier := range onTiers {
		if tier.Name == docautodom.TierDigital {
			// Not a provider: nothing was configured anywhere, so there is no
			// variable to name and no probe to run.
			continue
		}
		if !tier.Configured {
			t.Fatalf("tier %s = off, want every engine reported on", tier.Name)
		}
		// An 'env' tier is configured on the command line, not on this page: the
		// note is the only place the operator learns where to look.
		if tier.Note == "" {
			t.Fatalf("tier %s = no note, want the variables named", tier.Name)
		}
	}
}

func TestProbeReportsAnUnconfiguredSourceInline(t *testing.T) {
	// "Nothing to check yet" is a form state, not a failure: the answer belongs in
	// ok:false so the page shows it beside the radio group instead of an error.
	p, _ := providerService(&fakeProviderRepo{}, config.DocautoConfig{}, nil)
	result, err := p.TestSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource: docautodom.ProviderSourceEnv,
	})
	if err != nil {
		t.Fatalf("TestSettings: %v", err)
	}
	if result.OK || !strings.Contains(result.Detail, "env") {
		t.Fatalf("result = %+v, want ok:false naming the source", result)
	}
}

func TestProbeSendsOneShortCompletion(t *testing.T) {
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		ExtractSource:  docautodom.ProviderSourceOwn,
		ExtractBaseURL: "https://own.example/v1",
		ExtractModel:   "own-model",
	}}
	p, seen := providerService(repo, config.DocautoConfig{}, nil)
	result, err := p.TestSettings(context.Background(), docautodom.ProviderSettingsInput{
		ExtractSource: docautodom.ProviderSourceOwn,
	})
	if err != nil {
		t.Fatalf("TestSettings: %v", err)
	}
	if !result.OK || len(*seen) != 1 {
		t.Fatalf("result = %+v with %+v, want one probe against the row's endpoint", result, *seen)
	}
	if !strings.Contains(result.Detail, "own-model") {
		t.Fatalf("detail = %q, want the model that answered named", result.Detail)
	}
}

func TestParseRunsOnTheResolversModel(t *testing.T) {
	// The seam the whole feature exists for: a run picks up the row the
	// administrator just saved, with no restart and no env edit.
	s, _, formID := parseService("Автомобиль А111АА777, водитель Петров И.И.")
	repo := &fakeProviderRepo{stored: docautodom.ProviderSettings{
		ExtractSource:  docautodom.ProviderSourceOwn,
		ExtractBaseURL: "https://own.example/v1",
		ExtractModel:   "own-model",
	}}
	provs, seen := providerService(repo, config.DocautoConfig{}, nil)
	provs.newCompleter = func(cfg llm.Config) TextCompleter {
		*seen = append(*seen, cfg)
		return stubCompleter{answer: `{"values":{"driver":{"value":"Петров И.И.","confidence":0.9}}}`}
	}
	s.providers = provs

	doc, err := s.ParseTaskDocument(context.Background(), docautodom.ParseInput{
		ProjectID: uuid.New(), FormID: formID, TaskID: uuid.New(),
	})
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v", err)
	}
	if len(*seen) == 0 {
		t.Fatal("the resolver was never asked for a client")
	}
	if doc.Values["driver"] != "Петров И.И." {
		t.Fatalf("driver = %q, want the resolver's model to have filled it", doc.Values["driver"])
	}
	if len(doc.Warnings) != 0 {
		t.Fatalf("warnings = %+v, want a run with a model to report no degradation", doc.Warnings)
	}
}

func TestUnreadableProviderSettingsFailsTheStep(t *testing.T) {
	// A row this instance cannot read is a broken installation, not an
	// unconfigured one: guessing a provider would spend money nobody chose.
	s, _, formID := parseService("Автомобиль А111АА777.")
	s.providers = &fakeFailingSource{err: errors.New("connection reset")}

	_, err := s.ParseTaskDocument(context.Background(), docautodom.ParseInput{
		ProjectID: uuid.New(), FormID: formID, TaskID: uuid.New(),
	})
	if err == nil || !strings.Contains(err.Error(), "provider settings") {
		t.Fatalf("err = %v, want the unreadable row reported", err)
	}
}

// fakeFailingSource is a resolver whose row cannot be read.
type fakeFailingSource struct{ err error }

func (f *fakeFailingSource) Extraction(context.Context) (Extractor, string, error) {
	return nil, "", f.err
}
