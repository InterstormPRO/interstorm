package meetingsvc

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/llm"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/stt"
)

// probeWAV is one second of 16 kHz mono silence. A transcription endpoint
// accepts it and answers with an empty transcript, which is exactly the
// "key, URL and model are usable" signal the settings page needs.
var probeWAV = buildProbeWAV()

func buildProbeWAV() []byte {
	const (
		sampleRate    = 16000
		channels      = 1
		bitsPerSample = 16
		seconds       = 1
	)
	dataSize := sampleRate * channels * bitsPerSample / 8 * seconds
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataSize))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*channels*bitsPerSample/8))
	_ = binary.Write(buf, binary.LittleEndian, uint16(channels*bitsPerSample/8))
	_ = binary.Write(buf, binary.LittleEndian, uint16(bitsPerSample))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))
	buf.Write(make([]byte, dataSize))
	return buf.Bytes()
}

// ProviderService resolves the transcription and protocol providers from the
// admin-managed singleton row, falling back to the MEETING_STT_* environment
// for installations configured before that row existed. It also owns the two
// connection probes.
//
// Base URLs are administrator-supplied and may legitimately point at loopback
// or a private network (a local whisper.cpp or Ollama box), so they are
// validated for shape only. Both writers are gated by settings:write, a
// root-equivalent instance permission, so no lower-privileged caller can use
// them as an SSRF pivot.
type ProviderService struct {
	repo     meetingdom.ProviderSettingsRepository
	enc      *secret.Encryptor
	fallback config.MeetingsConfig
	// newLLM/newSTT are seams for tests.
	newLLM func(llm.Config) *llm.Client
	newSTT func(stt.Config) *stt.Client
}

// NewProviders returns the provider resolver over the meetings repository.
func NewProviders(repo meetingdom.ProviderSettingsRepository, enc *secret.Encryptor, fallback config.MeetingsConfig) *ProviderService {
	return &ProviderService{
		repo: repo, enc: enc, fallback: fallback,
		newLLM: llm.New,
		newSTT: stt.New,
	}
}

// Settings returns the stored row with both keys reduced to Has*Key flags.
func (p *ProviderService) Settings(ctx context.Context) (*meetingdom.ProviderSettings, error) {
	stored, err := p.repo.GetMeetingProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	return hideProviderSecrets(stored), nil
}

func hideProviderSecrets(s *meetingdom.ProviderSettings) *meetingdom.ProviderSettings {
	out := *s
	// The flags are the only trace of a stored key left in the response, so
	// they have to be taken before the ciphertexts are dropped.
	out.STTKeySet = s.HasSTTKey()
	out.LLMKeySet = s.HasLLMKey()
	out.STTAPIKeyCiphertext = nil
	out.LLMAPIKeyCiphertext = nil
	return &out
}

// UpdateSTT validates and stores the transcription block only.
func (p *ProviderService) UpdateSTT(ctx context.Context, in meetingdom.STTProviderInput, actorID uuid.UUID) (*meetingdom.ProviderSettings, error) {
	stored, err := p.repo.GetMeetingProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	baseURL, err := mergeBaseURL(in.BaseURL, stored.STTBaseURL)
	if err != nil {
		return nil, err
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = stored.STTModel
	}
	if model == "" {
		return nil, fmt.Errorf("%w: transcription model is required", meetingdom.ErrInvalidProviderSettings)
	}
	language := strings.TrimSpace(in.Language)
	if language == "" {
		language = stored.STTLanguage
	}
	if len(language) > 32 {
		return nil, fmt.Errorf("%w: language is too long", meetingdom.ErrInvalidProviderSettings)
	}
	keyCiphertext, err := p.resolveKey(in.APIKey, stored.STTAPIKeyCiphertext)
	if err != nil {
		return nil, err
	}
	updated := *stored
	updated.STTBaseURL, updated.STTModel, updated.STTLanguage = baseURL, model, language
	updated.STTAPIKeyCiphertext, updated.UpdatedBy = keyCiphertext, &actorID
	if err := p.repo.SaveMeetingSTTSettings(ctx, &updated); err != nil {
		return nil, err
	}
	return hideProviderSecrets(&updated), nil
}

// UpdateLLM validates and stores the protocol-provider block only.
func (p *ProviderService) UpdateLLM(ctx context.Context, in meetingdom.LLMProviderInput, actorID uuid.UUID) (*meetingdom.ProviderSettings, error) {
	stored, err := p.repo.GetMeetingProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	baseURL, err := mergeBaseURL(in.BaseURL, stored.LLMBaseURL)
	if err != nil {
		return nil, err
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = stored.LLMModel
	}
	if model == "" {
		return nil, fmt.Errorf("%w: protocol model is required", meetingdom.ErrInvalidProviderSettings)
	}
	keyCiphertext, err := p.resolveKey(in.APIKey, stored.LLMAPIKeyCiphertext)
	if err != nil {
		return nil, err
	}
	updated := *stored
	updated.LLMBaseURL, updated.LLMModel = baseURL, model
	updated.LLMAPIKeyCiphertext, updated.UpdatedBy = keyCiphertext, &actorID
	if err := p.repo.SaveMeetingLLMSettings(ctx, &updated); err != nil {
		return nil, err
	}
	return hideProviderSecrets(&updated), nil
}

// EffectiveSTT merges the stored row over the environment fallback.
func (p *ProviderService) EffectiveSTT(ctx context.Context) (stt.Config, error) {
	stored, err := p.repo.GetMeetingProviderSettings(ctx)
	if err != nil {
		return stt.Config{}, err
	}
	cfg := stt.Config{
		BaseURL:  firstNonEmpty(stored.STTBaseURL, p.fallback.STTBaseURL),
		Model:    firstNonEmpty(stored.STTModel, p.fallback.STTModel),
		Language: firstNonEmpty(stored.STTLanguage, p.fallback.STTLanguage),
	}
	cfg.APIKey, err = p.decryptKey(stored.STTAPIKeyCiphertext)
	if err != nil {
		return stt.Config{}, err
	}
	if cfg.APIKey == "" {
		cfg.APIKey = p.fallback.STTAPIKey
	}
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Model) == "" {
		return stt.Config{}, meetingdom.ErrSTTNotConfigured
	}
	return cfg, nil
}

// EffectiveLLM merges the stored protocol provider over the environment.
// MEETING_LLM_* is optional; there is no legacy block to fall back to, so an
// empty row means "protocols fall back to the built-in markdown".
func (p *ProviderService) EffectiveLLM(ctx context.Context) (llm.Config, error) {
	stored, err := p.repo.GetMeetingProviderSettings(ctx)
	if err != nil {
		return llm.Config{}, err
	}
	cfg := llm.Config{
		BaseURL: firstNonEmpty(stored.LLMBaseURL, p.fallback.LLMBaseURL),
		Model:   firstNonEmpty(stored.LLMModel, p.fallback.LLMModel),
	}
	cfg.APIKey, err = p.decryptKey(stored.LLMAPIKeyCiphertext)
	if err != nil {
		return llm.Config{}, err
	}
	if cfg.APIKey == "" {
		cfg.APIKey = p.fallback.LLMAPIKey
	}
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.Model) == "" {
		return llm.Config{}, meetingdom.ErrLLMNotConfigured
	}
	return cfg, nil
}

// STTReady reports whether transcription can run right now.
func (p *ProviderService) STTReady(ctx context.Context) bool {
	_, err := p.EffectiveSTT(ctx)
	return err == nil
}

// LLMReady reports whether AI protocol generation can run right now.
func (p *ProviderService) LLMReady(ctx context.Context) bool {
	_, err := p.EffectiveLLM(ctx)
	return err == nil
}

// ProtocolLanguage is the language hint handed to the protocol prompt. It is
// the effective transcription language, which is the best signal available
// about the language the meeting was held in; empty means "detect from the
// transcript".
func (p *ProviderService) ProtocolLanguage(ctx context.Context) string {
	cfg, err := p.EffectiveSTT(ctx)
	if err != nil {
		return ""
	}
	return cfg.Language
}

// Transcriber implements the processor's TranscriberProvider.
func (p *ProviderService) Transcriber(ctx context.Context) (Transcriber, error) {
	cfg, err := p.EffectiveSTT(ctx)
	if err != nil {
		return nil, err
	}
	return p.newSTT(cfg), nil
}

// Chat runs one completion with the effective protocol provider.
func (p *ProviderService) Chat(ctx context.Context, system, user string, maxTokens int) (string, error) {
	cfg, err := p.EffectiveLLM(ctx)
	if err != nil {
		return "", err
	}
	return p.newLLM(cfg).Chat(ctx, []llm.Message{{Role: "system", Content: system}, {Role: "user", Content: user}}, maxTokens)
}

// TestSTT sends the probe WAV with either the form's values or the effective
// ones. A provider-side failure is returned as OK=false, not as an error.
func (p *ProviderService) TestSTT(ctx context.Context, in meetingdom.STTProviderInput) (*meetingdom.ProviderTestResult, error) {
	cfg, err := p.EffectiveSTT(ctx)
	if err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(in.BaseURL); v != "" {
		if cfg.BaseURL, err = validateBaseURL(v); err != nil {
			return nil, err
		}
	}
	if v := strings.TrimSpace(in.Model); v != "" {
		cfg.Model = v
	}
	if v := strings.TrimSpace(in.Language); v != "" {
		cfg.Language = v
	}
	if in.APIKey != nil {
		cfg.APIKey = *in.APIKey
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return nil, fmt.Errorf("%w: base URL and model are required", meetingdom.ErrInvalidProviderSettings)
	}
	started := time.Now()
	if _, err := p.newSTT(cfg).Transcribe(ctx, "interstorm-probe.wav", "audio/wav", bytes.NewReader(probeWAV)); err != nil {
		return &meetingdom.ProviderTestResult{OK: false, Detail: err.Error(), LatencyMS: time.Since(started).Milliseconds()}, nil
	}
	return &meetingdom.ProviderTestResult{OK: true, Detail: "provider accepted the probe audio", LatencyMS: time.Since(started).Milliseconds()}, nil
}

// TestLLM sends a two-message completion with a tiny token budget.
func (p *ProviderService) TestLLM(ctx context.Context, in meetingdom.LLMProviderInput) (*meetingdom.ProviderTestResult, error) {
	cfg, err := p.EffectiveLLM(ctx)
	if err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(in.BaseURL); v != "" {
		if cfg.BaseURL, err = validateBaseURL(v); err != nil {
			return nil, err
		}
	}
	if v := strings.TrimSpace(in.Model); v != "" {
		cfg.Model = v
	}
	if in.APIKey != nil {
		cfg.APIKey = *in.APIKey
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return nil, fmt.Errorf("%w: base URL and model are required", meetingdom.ErrInvalidProviderSettings)
	}
	cfg.Timeout = 20 * time.Second
	started := time.Now()
	reply, err := p.newLLM(cfg).Chat(ctx, []llm.Message{
		{Role: "system", Content: "You are a connectivity probe. Reply with the single word OK."},
		{Role: "user", Content: "ping"},
	}, 8)
	if err != nil {
		return &meetingdom.ProviderTestResult{OK: false, Detail: err.Error(), LatencyMS: time.Since(started).Milliseconds()}, nil
	}
	return &meetingdom.ProviderTestResult{OK: true, Detail: truncateRunes(reply, 200), LatencyMS: time.Since(started).Milliseconds()}, nil
}

func (p *ProviderService) resolveKey(input *string, stored *string) (*string, error) {
	switch {
	case input != nil && strings.TrimSpace(*input) != "":
		if p.enc == nil {
			return nil, meetingdom.ErrProviderEncryptionUnavailable
		}
		enc, err := p.enc.Encrypt(strings.TrimSpace(*input))
		if err != nil {
			return nil, fmt.Errorf("meeting providers: encrypt api key: %w", err)
		}
		return &enc, nil
	case input != nil:
		return nil, nil
	default:
		return stored, nil
	}
}

func (p *ProviderService) decryptKey(ciphertext *string) (string, error) {
	if ciphertext == nil || p.enc == nil {
		return "", nil
	}
	plain, err := p.enc.Decrypt(*ciphertext)
	if err != nil {
		return "", fmt.Errorf("meeting providers: decrypt stored api key: %w", err)
	}
	return plain, nil
}

func mergeBaseURL(given, stored string) (string, error) {
	value := strings.TrimSpace(given)
	if value == "" {
		value = strings.TrimSpace(stored)
	}
	if value == "" {
		return "", fmt.Errorf("%w: base URL is required", meetingdom.ErrInvalidProviderSettings)
	}
	return validateBaseURL(value)
}

func validateBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%w: base URL must be an absolute http(s) URL", meetingdom.ErrInvalidProviderSettings)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func truncateRunes(s string, limit int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
