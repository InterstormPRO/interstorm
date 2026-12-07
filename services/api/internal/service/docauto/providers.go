package docauto

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/config"
	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	"github.com/Paca-AI/api/internal/platform/llm"
	"github.com/Paca-AI/api/internal/platform/secret"
)

// The second layer of document automation — the model that fills what masks and
// patterns could not — used to exist only as DOCAUTO_LLM_* read once at startup.
// That made an unconfigured installation fail every parse run with "provider is
// not configured" and gave nobody a place to fix it. This file is that place:
// one stored choice out of three sources, plus the read-only picture of the
// recognition tiers that stay environment-only.

// probePrompt is the shortest request that still proves URL, key and model work
// together. A completion, not a chat about the form: the probe must not cost an
// administrator a real extraction price.
const probePrompt = "reply with the single word ok"

// MeetingLLM is the slice of the meetings provider service this resolver needs
// for the "same provider as meeting protocols" choice. It is an interface rather
// than the concrete service so the docauto package does not depend on meetings.
type MeetingLLM interface {
	EffectiveLLM(ctx context.Context) (llm.Config, error)
}

// ProviderService resolves the extraction model per run and serves the admin
// settings tab. It satisfies docautodom.ProviderAdmin and the pipeline's
// ExtractorSource.
//
// The base URL is administrator-supplied and may legitimately point at loopback
// or a private network (a self-hosted gateway), so it is validated for shape
// only. Its writers are gated by settings.llm:write, a root-equivalent instance
// permission, so no lower-privileged caller can use it as an SSRF pivot.
type ProviderService struct {
	repo     docautodom.ProviderRepository
	enc      *secret.Encryptor
	fallback config.DocautoConfig
	meetings MeetingLLM
	// newCompleter is a seam for tests.
	newCompleter func(llm.Config) TextCompleter
}

// NewProviders builds the resolver over the settings row. A nil encryptor only
// forbids storing a key; a nil meetings provider makes that source read as
// "nothing configured", which the pipeline degrades on.
func NewProviders(repo docautodom.ProviderRepository, enc *secret.Encryptor, fallback config.DocautoConfig) *ProviderService {
	return &ProviderService{
		repo:     repo,
		enc:      enc,
		fallback: fallback,
		newCompleter: func(cfg llm.Config) TextCompleter {
			return NewLLMCompleter(llm.New(cfg))
		},
	}
}

// WithMeetings wires the meetings provider service after construction: bootstrap
// builds the docauto service early (the automation engine needs it) and the
// meetings providers later, so the dependency is attached rather than passed in.
func (p *ProviderService) WithMeetings(m MeetingLLM) *ProviderService {
	p.meetings = m
	return p
}

// resolve answers where the extraction model comes from for one run. A
// ProviderSourceNone result with a nil error means "nothing usable in the chosen
// source": the caller has no model, and the parse block degrades to rules only.
// Only an unreadable row or an undecryptable key is an error, because those are
// broken installations rather than unconfigured ones.
func (p *ProviderService) resolve(ctx context.Context, stored *docautodom.ProviderSettings, in *docautodom.ProviderSettingsInput) (llm.Config, string, error) {
	if stored == nil {
		stored = &docautodom.ProviderSettings{}
	}
	switch source := p.source(stored, in); source {
	case docautodom.ProviderSourceEnv:
		cfg := llm.Config{
			BaseURL: p.fallback.LLMBaseURL,
			APIKey:  p.fallback.LLMAPIKey,
			Model:   p.fallback.LLMModel,
			Timeout: p.fallback.LLMTimeout,
		}
		if !usable(cfg) {
			return llm.Config{}, docautodom.ProviderSourceNone, nil
		}
		return cfg, source, nil
	case docautodom.ProviderSourceMeetings:
		if p.meetings == nil {
			return llm.Config{}, docautodom.ProviderSourceNone, nil
		}
		cfg, err := p.meetings.EffectiveLLM(ctx)
		if err != nil {
			// Meetings has no protocol provider of its own yet. That is the same
			// situation as an empty one: the block degrades, and the settings
			// page's probe is where the administrator reads why.
			return llm.Config{}, docautodom.ProviderSourceNone, nil
		}
		if !usable(cfg) {
			return llm.Config{}, docautodom.ProviderSourceNone, nil
		}
		if cfg.Timeout <= 0 {
			cfg.Timeout = p.fallback.LLMTimeout
		}
		return cfg, source, nil
	case docautodom.ProviderSourceOwn:
		baseURL, model := stored.ExtractBaseURL, stored.ExtractModel
		if in != nil {
			baseURL = firstNonEmpty(in.ExtractBaseURL, baseURL)
			model = firstNonEmpty(in.ExtractModel, model)
		}
		key, err := p.key(stored, in)
		if err != nil {
			return llm.Config{}, source, err
		}
		cfg := llm.Config{BaseURL: baseURL, Model: model, APIKey: key, Timeout: p.fallback.LLMTimeout}
		if !usable(cfg) {
			return llm.Config{}, docautodom.ProviderSourceNone, nil
		}
		return cfg, source, nil
	default:
		return llm.Config{}, source, fmt.Errorf("%w: unknown extraction source %q", docautodom.ErrInvalidInput, source)
	}
}

// source is the form's choice when present, otherwise the stored one, otherwise
// the environment — a row written before this table existed reads as the
// behaviour it always had.
func (p *ProviderService) source(stored *docautodom.ProviderSettings, in *docautodom.ProviderSettingsInput) string {
	if in != nil && strings.TrimSpace(in.ExtractSource) != "" {
		return strings.TrimSpace(in.ExtractSource)
	}
	if stored != nil && strings.TrimSpace(stored.ExtractSource) != "" {
		return strings.TrimSpace(stored.ExtractSource)
	}
	return docautodom.ProviderSourceEnv
}

// key is the plaintext provider key for the "own" source: the form's when it
// carries one, otherwise the stored ciphertext opened, otherwise nothing.
func (p *ProviderService) key(stored *docautodom.ProviderSettings, in *docautodom.ProviderSettingsInput) (string, error) {
	if in != nil && in.APIKey != nil {
		return strings.TrimSpace(*in.APIKey), nil
	}
	if stored == nil || stored.ExtractAPIKeyCiphertext == nil {
		return "", nil
	}
	if p.enc == nil {
		// A stored ciphertext this instance cannot open means ENCRYPTION_KEY
		// went away since it was saved. Saying so is better than quietly
		// spending against an unauthenticated endpoint.
		return "", fmt.Errorf("%w: a provider key is stored, but this instance has no ENCRYPTION_KEY to read it", docautodom.ErrInvalidInput)
	}
	plain, err := p.enc.Decrypt(*stored.ExtractAPIKeyCiphertext)
	if err != nil {
		return "", fmt.Errorf("docauto providers: decrypt stored api key: %w", err)
	}
	return plain, nil
}

// Extraction is the pipeline's view of the resolver: the model to use for one
// run, and which source it came from. A nil extractor with a nil error is the
// degraded case the parse block turns into a warning.
func (p *ProviderService) Extraction(ctx context.Context) (Extractor, string, error) {
	stored, err := p.repo.GetProviderSettings(ctx)
	if err != nil {
		return nil, "", err
	}
	cfg, source, err := p.resolve(ctx, stored, nil)
	if err != nil {
		return nil, source, err
	}
	if source == docautodom.ProviderSourceNone {
		return nil, source, nil
	}
	return NewLLMExtractor(p.newCompleter(cfg)), source, nil
}

// Settings returns the stored row with the key reduced to an APIKeySet flag.
func (p *ProviderService) Settings(ctx context.Context) (*docautodom.ProviderSettings, error) {
	stored, err := p.repo.GetProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	if stored == nil {
		stored = &docautodom.ProviderSettings{}
	}
	return hideProviderSecret(stored), nil
}

func hideProviderSecret(s *docautodom.ProviderSettings) *docautodom.ProviderSettings {
	out := *s
	// The flag is the only trace of a stored key left in the response, so it has
	// to be taken before the ciphertext is dropped.
	out.APIKeySet = s.HasAPIKey()
	out.ExtractAPIKeyCiphertext = nil
	if strings.TrimSpace(out.ExtractSource) == "" {
		out.ExtractSource = docautodom.ProviderSourceEnv
	}
	return &out
}

// RecognitionStatus reports the first layer — how a scan gets read at all — as
// it stands. Nothing here opens a connection: the row says what is configured,
// and the only thing a live probe can fail for is out of scope for a page read.
// The notes name the environment variables an operator sets, which are the same
// in every language; the prose around them belongs to the client.
func (p *ProviderService) RecognitionStatus(_ context.Context) []docautodom.RecognitionTier {
	tiers := []docautodom.RecognitionTier{
		{
			Name:       "doc_worker",
			Configured: strings.TrimSpace(p.fallback.WorkerURL) != "",
			Note:       "DOC_WORKER_URL",
		},
		{
			Name:       "ocr",
			Configured: strings.TrimSpace(p.fallback.OCREndpoint) != "" && strings.TrimSpace(p.fallback.OCRAPIKey) != "",
			Note:       "DOCAUTO_OCR_ENDPOINT, DOCAUTO_OCR_API_KEY",
		},
		{
			Name:       "vision",
			Configured: strings.TrimSpace(p.fallback.LLMBaseURL) != "" && strings.TrimSpace(p.fallback.VisionModel) != "",
			Note:       "DOCAUTO_LLM_BASE_URL, DOCAUTO_VISION_MODEL",
		},
		{
			// Not a provider: a file that carries its own text needs nothing
			// switched on, which is worth stating because it is the answer to
			// "why did this .docx work with everything off?".
			Name:       "digital",
			Configured: true,
		},
	}
	return tiers
}

// UpdateSettings validates and stores the whole provider form.
func (p *ProviderService) UpdateSettings(ctx context.Context, in docautodom.ProviderSettingsInput, actorID uuid.UUID) (*docautodom.ProviderSettings, error) {
	stored, err := p.repo.GetProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	if stored == nil {
		stored = &docautodom.ProviderSettings{ExtractSource: docautodom.ProviderSourceEnv}
	}
	source := p.source(stored, &in)
	if !knownSource(source) {
		return nil, fmt.Errorf("%w: extraction source must be env, meetings or own", docautodom.ErrInvalidInput)
	}
	updated := *stored
	updated.ExtractSource = source
	if source == docautodom.ProviderSourceOwn {
		baseURL := firstNonEmpty(in.ExtractBaseURL, stored.ExtractBaseURL)
		if baseURL == "" {
			return nil, fmt.Errorf("%w: base URL is required for the block's own provider", docautodom.ErrInvalidInput)
		}
		if updated.ExtractBaseURL, err = validateBaseURL(baseURL); err != nil {
			return nil, err
		}
		model := firstNonEmpty(in.ExtractModel, stored.ExtractModel)
		if model == "" {
			return nil, fmt.Errorf("%w: model is required for the block's own provider", docautodom.ErrInvalidInput)
		}
		updated.ExtractModel = model
		ciphertext, err := p.sealKey(in.APIKey, stored.ExtractAPIKeyCiphertext)
		if err != nil {
			return nil, err
		}
		updated.ExtractAPIKeyCiphertext = ciphertext
	} else if in.APIKey != nil && strings.TrimSpace(*in.APIKey) == "" {
		// Changing source and clearing the key in one save has to do both. A
		// ciphertext kept for the provider nobody selected is a secret the
		// administrator already destroyed, and the form's "clear the key"
		// checkbox is exactly that request.
		updated.ExtractAPIKeyCiphertext = nil
	}
	updated.UpdatedBy = &actorID
	if err := p.repo.SaveProviderSettings(ctx, &updated); err != nil {
		return nil, err
	}
	return hideProviderSecret(&updated), nil
}

// TestSettings runs one short completion against the source the form selects —
// unsaved values included, so an administrator can check a provider before
// committing it. A provider-side failure comes back as OK=false rather than an
// error, so the form can show what the endpoint answered.
func (p *ProviderService) TestSettings(ctx context.Context, in docautodom.ProviderSettingsInput) (*docautodom.ProviderTestResult, error) {
	stored, err := p.repo.GetProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	source := p.source(stored, &in)
	if !knownSource(source) {
		return nil, fmt.Errorf("%w: extraction source must be env, meetings or own", docautodom.ErrInvalidInput)
	}
	if source == docautodom.ProviderSourceOwn && strings.TrimSpace(in.ExtractBaseURL) != "" {
		if _, err := validateBaseURL(in.ExtractBaseURL); err != nil {
			return nil, err
		}
	}
	cfg, resolved, err := p.resolve(ctx, stored, &in)
	if err != nil {
		if isProviderValidationError(err) {
			return nil, err
		}
		return &docautodom.ProviderTestResult{OK: false, Detail: err.Error()}, nil
	}
	if resolved == docautodom.ProviderSourceNone {
		return &docautodom.ProviderTestResult{
			OK:     false,
			Detail: fmt.Sprintf("the %s source has no endpoint and model filled in yet", source),
		}, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout(p.fallback.LLMTimeout))
	defer cancel()
	started := time.Now()
	answer, err := p.newCompleter(cfg).Chat(probeCtx, "You are a connection probe. Answer with one word.", probePrompt, 8)
	if err != nil {
		return &docautodom.ProviderTestResult{OK: false, Detail: err.Error(), LatencyMS: time.Since(started).Milliseconds()}, nil
	}
	detail := fmt.Sprintf("%s answered in %dms", cfg.Model, time.Since(started).Milliseconds())
	if trimmed := strings.TrimSpace(answer); trimmed != "" {
		detail += ": " + firstLine(trimmed)
	}
	return &docautodom.ProviderTestResult{OK: true, Detail: detail, LatencyMS: time.Since(started).Milliseconds()}, nil
}

// sealKey follows the meetings and image convention: nil keeps the stored key,
// "" clears it, anything else replaces it — sealed, or refused when this
// instance cannot seal.
func (p *ProviderService) sealKey(input *string, stored *string) (*string, error) {
	switch {
	case input != nil && strings.TrimSpace(*input) != "":
		if p.enc == nil {
			return nil, fmt.Errorf("%w: this instance has no ENCRYPTION_KEY, so a provider key cannot be stored", docautodom.ErrInvalidInput)
		}
		enc, err := p.enc.Encrypt(strings.TrimSpace(*input))
		if err != nil {
			return nil, fmt.Errorf("docauto providers: encrypt api key: %w", err)
		}
		return &enc, nil
	case input != nil:
		return nil, nil
	default:
		return stored, nil
	}
}

func knownSource(source string) bool {
	switch source {
	case docautodom.ProviderSourceEnv, docautodom.ProviderSourceMeetings, docautodom.ProviderSourceOwn:
		return true
	default:
		return false
	}
}

// isProviderValidationError reports whether err is a rejected form rather than a
// provider-side failure.
func isProviderValidationError(err error) bool {
	return errors.Is(err, docautodom.ErrInvalidInput)
}

// usable is the minimum an OpenAI-compatible endpoint needs to be asked for an
// extraction: somewhere to send it and something to call.
func usable(cfg llm.Config) bool {
	return strings.TrimSpace(cfg.BaseURL) != "" && strings.TrimSpace(cfg.Model) != ""
}

func validateBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%w: base URL must be an absolute http(s) URL", docautodom.ErrInvalidInput)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// probeTimeout bounds the settings probe only: a model that needs longer than
// this to answer "ok" is not one an administrator wants to wait on.
func probeTimeout(configured time.Duration) time.Duration {
	if configured > 0 && configured < 30*time.Second {
		return configured
	}
	return 30 * time.Second
}

func firstLine(text string) string {
	if idx := strings.IndexByte(text, '\n'); idx > 0 {
		return text[:idx]
	}
	return text
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
