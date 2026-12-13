package meetingsvc

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

type providerRepoStub struct {
	stored   *meetingdom.ProviderSettings
	savedSTT *meetingdom.ProviderSettings
	savedLLM *meetingdom.ProviderSettings
	getErr   error
}

func (r *providerRepoStub) GetMeetingProviderSettings(context.Context) (*meetingdom.ProviderSettings, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	if r.stored == nil {
		r.stored = &meetingdom.ProviderSettings{}
	}
	return r.stored, nil
}
func (r *providerRepoStub) SaveMeetingSTTSettings(_ context.Context, s *meetingdom.ProviderSettings) error {
	copied := *s
	r.savedSTT, r.stored = &copied, &copied
	return nil
}
func (r *providerRepoStub) SaveMeetingLLMSettings(_ context.Context, s *meetingdom.ProviderSettings) error {
	copied := *s
	r.savedLLM, r.stored = &copied, &copied
	return nil
}

func testEncryptor(t *testing.T) *secret.Encryptor {
	t.Helper()
	enc, err := secret.NewEncryptor([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	return enc
}

func encryptFor(t *testing.T, enc *secret.Encryptor, plain string) *string {
	t.Helper()
	ciphertext, err := enc.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	return &ciphertext
}

func TestEffectiveSTTUsesTheStoredRowOverTheEnvironment(t *testing.T) {
	enc := testEncryptor(t)
	repo := &providerRepoStub{stored: &meetingdom.ProviderSettings{
		STTBaseURL:          "https://stored.example/v1",
		STTModel:            "stored-model",
		STTLanguage:         "ru",
		STTAPIKeyCiphertext: encryptFor(t, enc, "stored-key"),
	}}
	resolver := NewProviders(repo, enc, config.MeetingsConfig{
		STTBaseURL: "https://env.example/v1", STTModel: "env-model", STTAPIKey: "env-key",
	})

	cfg, err := resolver.EffectiveSTT(context.Background())
	if err != nil {
		t.Fatalf("EffectiveSTT error = %v", err)
	}
	if cfg.BaseURL != "https://stored.example/v1" || cfg.Model != "stored-model" || cfg.Language != "ru" {
		t.Fatalf("cfg = %+v, want the stored row", cfg)
	}
	if cfg.APIKey != "stored-key" {
		t.Fatalf("api key = %q, want the decrypted stored key", cfg.APIKey)
	}
}

func TestEffectiveSTTFallsBackToTheEnvironment(t *testing.T) {
	repo := &providerRepoStub{}
	resolver := NewProviders(repo, testEncryptor(t), config.MeetingsConfig{
		STTBaseURL: "https://env.example/v1", STTModel: "env-model", STTAPIKey: "env-key", STTLanguage: "en",
	})

	cfg, err := resolver.EffectiveSTT(context.Background())
	if err != nil {
		t.Fatalf("EffectiveSTT error = %v", err)
	}
	if cfg.BaseURL != "https://env.example/v1" || cfg.Model != "env-model" || cfg.APIKey != "env-key" || cfg.Language != "en" {
		t.Fatalf("cfg = %+v, want the environment fallback", cfg)
	}
	if !resolver.STTReady(context.Background()) {
		t.Fatal("STTReady = false with a complete environment fallback")
	}
}

func TestEffectiveSTTReportsAnUnconfiguredProvider(t *testing.T) {
	resolver := NewProviders(&providerRepoStub{}, testEncryptor(t), config.MeetingsConfig{})
	if _, err := resolver.EffectiveSTT(context.Background()); !errors.Is(err, meetingdom.ErrSTTNotConfigured) {
		t.Fatalf("EffectiveSTT error = %v, want ErrSTTNotConfigured", err)
	}
	if resolver.STTReady(context.Background()) {
		t.Fatal("STTReady = true without any provider")
	}
	if _, err := resolver.Transcriber(context.Background()); !errors.Is(err, meetingdom.ErrSTTNotConfigured) {
		t.Fatalf("Transcriber error = %v, want ErrSTTNotConfigured", err)
	}
}

func TestEffectiveLLMReportsAnUnconfiguredProvider(t *testing.T) {
	repo := &providerRepoStub{stored: &meetingdom.ProviderSettings{LLMBaseURL: "https://llm.example/v1"}}
	resolver := NewProviders(repo, testEncryptor(t), config.MeetingsConfig{})
	if _, err := resolver.EffectiveLLM(context.Background()); !errors.Is(err, meetingdom.ErrLLMNotConfigured) {
		t.Fatalf("EffectiveLLM error = %v, want ErrLLMNotConfigured (the model is missing)", err)
	}
	repo.stored.LLMModel = "gpt-test"
	cfg, err := resolver.EffectiveLLM(context.Background())
	if err != nil {
		t.Fatalf("EffectiveLLM error = %v", err)
	}
	if cfg.Model != "gpt-test" || cfg.APIKey != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
	if !resolver.LLMReady(context.Background()) {
		t.Fatal("LLMReady = false with a complete stored row")
	}
}

func TestUpdateSTTKeepsOrClearsTheStoredKey(t *testing.T) {
	enc := testEncryptor(t)
	repo := &providerRepoStub{stored: &meetingdom.ProviderSettings{
		STTBaseURL: "https://stored.example/v1", STTModel: "whisper-1", STTAPIKeyCiphertext: encryptFor(t, enc, "stored-key"),
	}}
	resolver := NewProviders(repo, enc, config.MeetingsConfig{})
	actor := uuid.New()

	// nil keeps the stored key, which is what an untouched form field sends.
	view, err := resolver.UpdateSTT(context.Background(), meetingdom.STTProviderInput{
		BaseURL: "https://stored.example/v1", Model: "whisper-1",
	}, actor)
	if err != nil {
		t.Fatalf("UpdateSTT error = %v", err)
	}
	if !view.HasSTTKey() {
		t.Fatal("HasSTTKey = false after an update that omitted the key")
	}
	if view.STTAPIKeyCiphertext != nil {
		t.Fatal("the response carries the key ciphertext")
	}
	if repo.savedSTT.STTAPIKeyCiphertext == nil {
		t.Fatal("the stored key was dropped by an update that omitted it")
	}
	if repo.savedSTT.UpdatedBy == nil || *repo.savedSTT.UpdatedBy != actor {
		t.Fatal("updated_by was not recorded")
	}

	// "" clears it.
	cleared := ""
	if _, err := resolver.UpdateSTT(context.Background(), meetingdom.STTProviderInput{
		BaseURL: "https://stored.example/v1", Model: "whisper-1", APIKey: &cleared,
	}, actor); err != nil {
		t.Fatalf("UpdateSTT error = %v", err)
	}
	if repo.savedSTT.STTAPIKeyCiphertext != nil {
		t.Fatal("an empty key field did not clear the stored key")
	}

	// Any other value replaces it with a ciphertext that decrypts back.
	replacement := "new-key"
	if _, err := resolver.UpdateSTT(context.Background(), meetingdom.STTProviderInput{
		BaseURL: "https://stored.example/v1", Model: "whisper-1", APIKey: &replacement,
	}, actor); err != nil {
		t.Fatalf("UpdateSTT error = %v", err)
	}
	plain, err := enc.Decrypt(*repo.savedSTT.STTAPIKeyCiphertext)
	if err != nil || plain != "new-key" {
		t.Fatalf("stored key = %q (err %v), want the encrypted replacement", plain, err)
	}
	if repo.savedSTT.STTAPIKeyCiphertext != nil && *repo.savedSTT.STTAPIKeyCiphertext == "new-key" {
		t.Fatal("the key was stored in plaintext")
	}
}

func TestUpdateSTTRejectsAnIncompleteBlock(t *testing.T) {
	resolver := NewProviders(&providerRepoStub{}, testEncryptor(t), config.MeetingsConfig{})
	actor := uuid.New()

	if _, err := resolver.UpdateSTT(context.Background(), meetingdom.STTProviderInput{Model: "whisper-1"}, actor); !errors.Is(err, meetingdom.ErrInvalidProviderSettings) {
		t.Fatalf("missing base URL error = %v, want ErrInvalidProviderSettings", err)
	}
	if _, err := resolver.UpdateSTT(context.Background(), meetingdom.STTProviderInput{BaseURL: "https://example.test"}, actor); !errors.Is(err, meetingdom.ErrInvalidProviderSettings) {
		t.Fatalf("missing model error = %v, want ErrInvalidProviderSettings", err)
	}
	if _, err := resolver.UpdateSTT(context.Background(), meetingdom.STTProviderInput{BaseURL: "example.test", Model: "whisper-1"}, actor); !errors.Is(err, meetingdom.ErrInvalidProviderSettings) {
		t.Fatalf("relative base URL error = %v, want ErrInvalidProviderSettings", err)
	}
	if _, err := resolver.UpdateSTT(context.Background(), meetingdom.STTProviderInput{BaseURL: "https://example.test", Model: "  "}, actor); !errors.Is(err, meetingdom.ErrInvalidProviderSettings) {
		// Whitespace is not a model either, and there is no stored one to fall back to.
		t.Fatalf("blank model error = %v, want ErrInvalidProviderSettings", err)
	}
}

func TestUpdateSTTSavesATrimmedBaseURL(t *testing.T) {
	repo := &providerRepoStub{}
	resolver := NewProviders(repo, testEncryptor(t), config.MeetingsConfig{})
	if _, err := resolver.UpdateSTT(context.Background(), meetingdom.STTProviderInput{
		BaseURL: "  https://example.test/v1/  ", Model: " whisper-1 ",
	}, uuid.New()); err != nil {
		t.Fatalf("UpdateSTT error = %v", err)
	}
	if repo.savedSTT.STTBaseURL != "https://example.test/v1" {
		t.Fatalf("stored base URL = %q, want it trimmed of spaces and the trailing slash", repo.savedSTT.STTBaseURL)
	}
	if repo.savedSTT.STTModel != "whisper-1" {
		t.Fatalf("stored model = %q", repo.savedSTT.STTModel)
	}
}

func TestUpdateLLMLeavesTheTranscriptionBlockAlone(t *testing.T) {
	enc := testEncryptor(t)
	repo := &providerRepoStub{stored: &meetingdom.ProviderSettings{
		STTBaseURL: "https://stt.example/v1", STTModel: "whisper-1", STTAPIKeyCiphertext: encryptFor(t, enc, "stored-key"),
		LLMBaseURL: "https://llm.example/v1", LLMModel: "old-model",
	}}
	resolver := NewProviders(repo, enc, config.MeetingsConfig{})

	if _, err := resolver.UpdateLLM(context.Background(), meetingdom.LLMProviderInput{Model: "new-model"}, uuid.New()); err != nil {
		t.Fatalf("UpdateLLM error = %v", err)
	}
	if repo.savedLLM.LLMModel != "new-model" || repo.savedLLM.LLMBaseURL != "https://llm.example/v1" {
		t.Fatalf("stored LLM block = %+v", repo.savedLLM)
	}
	if repo.savedLLM.STTBaseURL != "https://stt.example/v1" || repo.savedLLM.STTModel != "whisper-1" {
		t.Fatalf("the transcription block was touched: %+v", repo.savedLLM)
	}
	if repo.savedLLM.STTAPIKeyCiphertext == nil {
		t.Fatal("the transcription key was dropped by an LLM save")
	}
}

func TestTestSTTSendsTheProbeWithTheFormValues(t *testing.T) {
	var (
		auth  string
		model string
		size  int64
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
		}
		model = r.FormValue("model")
		if file, _, err := r.FormFile("file"); err == nil {
			size, _ = file.Seek(0, 2)
			_ = file.Close()
		}
		_, _ = w.Write([]byte(`{"text":""}`))
	}))
	defer server.Close()

	enc := testEncryptor(t)
	repo := &providerRepoStub{stored: &meetingdom.ProviderSettings{
		STTBaseURL: server.URL, STTModel: "stored-model", STTAPIKeyCiphertext: encryptFor(t, enc, "stored-key"),
	}}
	resolver := NewProviders(repo, enc, config.MeetingsConfig{})

	key := "form-key"
	result, err := resolver.TestSTT(context.Background(), meetingdom.STTProviderInput{APIKey: &key})
	if err != nil {
		t.Fatalf("TestSTT error = %v", err)
	}
	if !result.OK {
		t.Fatalf("result = %+v, want OK", result)
	}
	if auth != "Bearer form-key" {
		t.Fatalf("authorization = %q, want the key typed into the form", auth)
	}
	if model != "stored-model" {
		t.Fatalf("model = %q, want the stored one when the form leaves it empty", model)
	}
	if size < 1000 {
		t.Fatalf("probe audio = %d bytes, want a real one-second WAV", size)
	}
	if result.LatencyMS < 0 {
		t.Fatalf("latency = %d", result.LatencyMS)
	}
}

func TestTestSTTReportsAProviderFailureWithoutAnError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad key", http.StatusUnauthorized)
	}))
	defer server.Close()

	resolver := NewProviders(&providerRepoStub{stored: &meetingdom.ProviderSettings{
		STTBaseURL: server.URL, STTModel: "whisper-1",
	}}, testEncryptor(t), config.MeetingsConfig{})

	result, err := resolver.TestSTT(context.Background(), meetingdom.STTProviderInput{})
	if err != nil {
		t.Fatalf("TestSTT error = %v, want the failure reported in the result", err)
	}
	if result.OK {
		t.Fatal("OK = true for a 401 provider")
	}
	if !strings.Contains(result.Detail, "401") {
		t.Fatalf("detail = %q, want the provider status", result.Detail)
	}
}

func TestTestLLMReportsTheReplyOrTheFailure(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer ok.Close()

	resolver := NewProviders(&providerRepoStub{stored: &meetingdom.ProviderSettings{
		LLMBaseURL: ok.URL, LLMModel: "gpt-test",
	}}, testEncryptor(t), config.MeetingsConfig{})
	result, err := resolver.TestLLM(context.Background(), meetingdom.LLMProviderInput{})
	if err != nil || !result.OK || result.Detail != "OK" {
		t.Fatalf("result = %+v (err %v), want the provider reply", result, err)
	}

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "model not found", http.StatusNotFound)
	}))
	defer failing.Close()
	resolver = NewProviders(&providerRepoStub{stored: &meetingdom.ProviderSettings{
		LLMBaseURL: failing.URL, LLMModel: "missing-model",
	}}, testEncryptor(t), config.MeetingsConfig{})
	result, err = resolver.TestLLM(context.Background(), meetingdom.LLMProviderInput{})
	if err != nil {
		t.Fatalf("TestLLM error = %v, want the failure in the result", err)
	}
	if result.OK || !strings.Contains(result.Detail, "model not found") {
		t.Fatalf("result = %+v, want OK=false with the provider body", result)
	}
}

func TestSettingsHidesBothKeys(t *testing.T) {
	enc := testEncryptor(t)
	repo := &providerRepoStub{stored: &meetingdom.ProviderSettings{
		STTBaseURL: "https://stt.example/v1", STTAPIKeyCiphertext: encryptFor(t, enc, "stt-key"),
		LLMBaseURL: "https://llm.example/v1", LLMAPIKeyCiphertext: encryptFor(t, enc, "llm-key"),
	}}
	view, err := NewProviders(repo, enc, config.MeetingsConfig{}).Settings(context.Background())
	if err != nil {
		t.Fatalf("Settings error = %v", err)
	}
	if view.STTAPIKeyCiphertext != nil || view.LLMAPIKeyCiphertext != nil {
		t.Fatal("Settings returned key ciphertext")
	}
	if !view.HasSTTKey() || !view.HasLLMKey() {
		t.Fatal("Has*Key = false for a row with both keys")
	}
}

func TestProtocolLanguageFollowsTheTranscriptionProvider(t *testing.T) {
	resolver := NewProviders(&providerRepoStub{stored: &meetingdom.ProviderSettings{
		STTBaseURL: "https://stt.example/v1", STTModel: "whisper-1", STTLanguage: "de",
	}}, testEncryptor(t), config.MeetingsConfig{})
	if got := resolver.ProtocolLanguage(context.Background()); got != "de" {
		t.Fatalf("ProtocolLanguage = %q, want the transcription language", got)
	}

	unconfigured := NewProviders(&providerRepoStub{}, testEncryptor(t), config.MeetingsConfig{})
	if got := unconfigured.ProtocolLanguage(context.Background()); got != "" {
		t.Fatalf("ProtocolLanguage = %q, want an empty hint when STT is unconfigured", got)
	}
}
