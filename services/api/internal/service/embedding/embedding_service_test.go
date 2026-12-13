package embeddingsvc

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	embeddingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/embedding"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/embedding"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// fakeRepo is an in-memory embeddingdom.Repository.
type fakeRepo struct {
	s embeddingdom.Settings
}

func (f *fakeRepo) Get(context.Context) (*embeddingdom.Settings, error) {
	out := f.s
	return &out, nil
}

func (f *fakeRepo) Update(_ context.Context, s *embeddingdom.Settings) (*embeddingdom.Settings, error) {
	f.s = *s
	f.s.HasAPIKey = s.APIKeyCiphertext != nil
	out := f.s
	return &out, nil
}

// fakeEmbedder records the config it was built with and returns unit-norm
// vectors of the configured width.
type fakeEmbedder struct {
	cfg  embedding.Config
	seen []string
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	f.seen = append([]string(nil), texts...)
	out := make([][]float32, len(texts))
	for i := range texts {
		v := make([]float32, f.cfg.Dimension)
		v[0] = 1
		out[i] = v
	}
	return out, nil
}

func testEncryptor(t *testing.T) *secret.Encryptor {
	t.Helper()
	enc, err := secret.NewEncryptor(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatalf("NewEncryptor: %v", err)
	}
	return enc
}

func newTestService(t *testing.T, enc *secret.Encryptor) (*Service, *fakeRepo) {
	t.Helper()
	repo := &fakeRepo{s: embeddingdom.Settings{
		Provider:  embeddingdom.ProviderNative,
		Model:     "interstorm-hash-v1",
		Dimension: 1536,
	}}
	svc, err := New(repo, enc)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return svc, repo
}

func TestUpdateDerivesDimensionFromCatalogAndTrimsBaseURL(t *testing.T) {
	svc, repo := newTestService(t, nil)
	got, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOllama,
		BaseURL:  "http://ollama.internal:11434/",
		Model:    "bge-m3",
	}, uuid.New())
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got.Dimension != 1024 {
		t.Fatalf("dimension = %d, want 1024 from the catalog", got.Dimension)
	}
	if repo.s.BaseURL != "http://ollama.internal:11434" {
		t.Fatalf("base url = %q, want the trailing slash trimmed", repo.s.BaseURL)
	}
}

func TestUpdateRejectsUnknownProviderAndModel(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{Provider: "cohere", Model: "x"}, uuid.New()); !errors.Is(err, embeddingdom.ErrUnknownProvider) {
		t.Fatalf("unknown provider error = %v", err)
	}
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOllama,
		BaseURL:  "http://localhost:11434",
		Model:    "text-embedding-3-small",
	}, uuid.New()); !errors.Is(err, embeddingdom.ErrUnknownModel) {
		t.Fatalf("unknown model error = %v", err)
	}
}

func TestUpdateRequiresBaseURLAndAPIKey(t *testing.T) {
	svc, _ := newTestService(t, testEncryptor(t))
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOpenAICompatible,
		Model:    "text-embedding-3-small",
	}, uuid.New()); !errors.Is(err, embeddingdom.ErrBaseURLRequired) {
		t.Fatalf("missing base url error = %v", err)
	}
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOpenAICompatible,
		BaseURL:  "ftp://api.openai.com/v1",
		Model:    "text-embedding-3-small",
	}, uuid.New()); !errors.Is(err, embeddingdom.ErrInvalidBaseURL) {
		t.Fatalf("invalid scheme error = %v", err)
	}
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOpenAICompatible,
		BaseURL:  "https://api.openai.com/v1",
		Model:    "text-embedding-3-small",
	}, uuid.New()); !errors.Is(err, embeddingdom.ErrAPIKeyRequired) {
		t.Fatalf("missing key error = %v", err)
	}
}

func TestUpdateEncryptsKeyAndNeverReturnsIt(t *testing.T) {
	svc, repo := newTestService(t, testEncryptor(t))
	key := "sk-live-secret"
	got, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOpenAICompatible,
		BaseURL:  "https://api.openai.com/v1",
		Model:    "text-embedding-3-small",
		APIKey:   &key,
	}, uuid.New())
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if repo.s.APIKeyCiphertext == nil || *repo.s.APIKeyCiphertext == key {
		t.Fatal("the key was not encrypted before it reached the repository")
	}
	if got.APIKeyCiphertext != nil {
		t.Fatal("Update leaked the ciphertext to its caller")
	}
	if !got.HasAPIKey {
		t.Fatal("HasAPIKey should be true")
	}

	read, err := svc.Get(context.Background())
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if read.APIKeyCiphertext != nil {
		t.Fatal("Get leaked the ciphertext")
	}
	if !read.HasAPIKey {
		t.Fatal("Get should report HasAPIKey")
	}
}

func TestUpdateKeepsStoredKeyWhileProviderIsUnchanged(t *testing.T) {
	svc, repo := newTestService(t, testEncryptor(t))
	key := "sk-live-secret"
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOpenAICompatible,
		BaseURL:  "https://api.openai.com/v1",
		Model:    "text-embedding-3-small",
		APIKey:   &key,
	}, uuid.New()); err != nil {
		t.Fatalf("first Update: %v", err)
	}
	stored := *repo.s.APIKeyCiphertext

	// Model change, no key in the body: the stored key must survive.
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOpenAICompatible,
		BaseURL:  "https://api.openai.com/v1",
		Model:    "text-embedding-3-large",
	}, uuid.New()); err != nil {
		t.Fatalf("second Update: %v", err)
	}
	if repo.s.APIKeyCiphertext == nil || *repo.s.APIKeyCiphertext != stored {
		t.Fatal("stored key was dropped by a model-only update")
	}
	if repo.s.Dimension != 3072 {
		t.Fatalf("dimension = %d, want 3072", repo.s.Dimension)
	}
}

func TestUpdateRejectsKeyWithoutEncryptor(t *testing.T) {
	svc, _ := newTestService(t, nil)
	key := "sk-live-secret"
	_, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOpenAICompatible,
		BaseURL:  "https://api.openai.com/v1",
		Model:    "text-embedding-3-small",
		APIKey:   &key,
	}, uuid.New())
	if !errors.Is(err, embeddingdom.ErrEncryptionUnavailable) {
		t.Fatalf("error = %v, want ErrEncryptionUnavailable", err)
	}
}

func TestUpdateClearsKeyWhenSwitchingToKeylessProvider(t *testing.T) {
	svc, repo := newTestService(t, testEncryptor(t))
	key := "sk-live-secret"
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOpenAICompatible,
		BaseURL:  "https://api.openai.com/v1",
		Model:    "text-embedding-3-small",
		APIKey:   &key,
	}, uuid.New()); err != nil {
		t.Fatalf("first Update: %v", err)
	}
	if _, err := svc.Update(context.Background(), embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderNative,
		Model:    "interstorm-hash-v1",
	}, uuid.New()); err != nil {
		t.Fatalf("switch to native: %v", err)
	}
	if repo.s.APIKeyCiphertext != nil {
		t.Fatal("an unused key must not outlive the provider that needed it")
	}
	if repo.s.BaseURL != "" {
		t.Fatalf("base url = %q, want it cleared for the built-in provider", repo.s.BaseURL)
	}
}

func TestTestRunsTheOverrideWithoutPersistingIt(t *testing.T) {
	svc, repo := newTestService(t, testEncryptor(t))
	before := repo.s

	var used embedding.Config
	svc.newEmbedder = func(cfg embedding.Config) (embedding.Embedder, error) {
		used = cfg
		return &fakeEmbedder{cfg: cfg}, nil
	}

	result, err := svc.Test(context.Background(), &embeddingdom.UpdateInput{
		Provider: embeddingdom.ProviderOllama,
		BaseURL:  "http://localhost:11434",
		Model:    "nomic-embed-text",
	})
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if used.Provider != embeddingdom.ProviderOllama || used.Dimension != 768 {
		t.Fatalf("embedder config = %+v, want ollama/768", used)
	}
	if result.Dimension != 768 || result.ExpectedDimension != 768 {
		t.Fatalf("result dims = %d/%d, want 768/768", result.Dimension, result.ExpectedDimension)
	}
	if len(result.Preview) == 0 {
		t.Fatal("the result should carry a preview of the vector")
	}
	if repo.s != before {
		t.Fatalf("Test persisted its override (before %+v, after %+v)", before, repo.s)
	}
}

func TestTestWithoutOverrideUsesStoredSettings(t *testing.T) {
	svc, _ := newTestService(t, nil)
	var used embedding.Config
	svc.newEmbedder = func(cfg embedding.Config) (embedding.Embedder, error) {
		used = cfg
		return &fakeEmbedder{cfg: cfg}, nil
	}
	if _, err := svc.Test(context.Background(), nil); err != nil {
		t.Fatalf("Test: %v", err)
	}
	if used.Provider != embeddingdom.ProviderNative || used.Model != "interstorm-hash-v1" {
		t.Fatalf("embedder config = %+v, want the stored native default", used)
	}
}

func TestEmbedRejectsEmptyInput(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if _, err := svc.Embed(context.Background(), nil); !errors.Is(err, embeddingdom.ErrEmptyInput) {
		t.Fatalf("error = %v, want ErrEmptyInput", err)
	}
}

func TestEmbedUsesStoredDimension(t *testing.T) {
	svc, _ := newTestService(t, nil)
	svc.newEmbedder = func(cfg embedding.Config) (embedding.Embedder, error) {
		return &fakeEmbedder{cfg: cfg}, nil
	}
	vecs, err := svc.Embed(context.Background(), []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(vecs) != 3 || len(vecs[0]) != 1536 {
		t.Fatalf("got %d vectors of %d dims, want 3 of 1536", len(vecs), len(vecs[0]))
	}
}
