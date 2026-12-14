// Package imagegensvc resolves the admin-managed image generation provider
// from the singleton settings row, falling back to the IMAGE_PROVIDER_*
// environment for installations configured before that row existed. It also
// owns the settings probe and the generation call the agent-facing endpoint
// makes.
package imagegensvc

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/imagegen"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

const (
	// fallbackSize is used when neither the row nor the environment names a
	// size. It is the one size every OpenAI-compatible image model accepts.
	fallbackSize = "1024x1024"
	// maxPromptRunes bounds what is forwarded to the provider: an agent's
	// prompt is user text, and an unbounded one would be rejected by the
	// provider anyway, only after the request was paid for.
	maxPromptRunes = 4000
	// probePrompt is the smallest request that still proves the key, URL and
	// model work together. The probe deliberately uses the configured size:
	// dall-e-3 rejects anything but its own three sizes, so a fixed "tiny"
	// size would fail a perfectly valid provider.
	probePrompt = "A single flat red square on a white background."
)

// sizePattern matches the WxH form every compatible provider accepts.
var sizePattern = regexp.MustCompile(`^[0-9]{2,5}x[0-9]{2,5}$`)

// Service implements imagegendom.Service over the settings repository.
//
// The base URL is administrator-supplied and may legitimately point at
// loopback or a private network (a self-hosted Stable Diffusion gateway), so
// it is validated for shape only. Its writers are gated by settings:write, a
// root-equivalent instance permission, so no lower-privileged caller can use
// it as an SSRF pivot.
type Service struct {
	repo     imagegendom.Repository
	enc      *secret.Encryptor
	fallback config.ImageGenConfig
	// newClient is a seam for tests.
	newClient func(imagegen.Config) *imagegen.Client
}

// New returns the provider service over the settings repository.
func New(repo imagegendom.Repository, enc *secret.Encryptor, fallback config.ImageGenConfig) *Service {
	return &Service{repo: repo, enc: enc, fallback: fallback, newClient: imagegen.New}
}

// Settings returns the stored row with the key reduced to an APIKeySet flag.
func (p *Service) Settings(ctx context.Context) (*imagegendom.Settings, error) {
	stored, err := p.repo.GetImageProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	return hideSecret(stored), nil
}

func hideSecret(s *imagegendom.Settings) *imagegendom.Settings {
	out := *s
	// The flag is the only trace of a stored key left in the response, so it
	// has to be taken before the ciphertext is dropped.
	out.APIKeySet = s.HasAPIKey()
	out.APIKeyCiphertext = nil
	return &out
}

// UpdateSettings validates and stores the whole provider form.
func (p *Service) UpdateSettings(ctx context.Context, in imagegendom.SettingsInput, actorID uuid.UUID) (*imagegendom.Settings, error) {
	stored, err := p.repo.GetImageProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	baseURL, err := mergeBaseURL(in.BaseURL, stored.BaseURL)
	if err != nil {
		return nil, err
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = strings.TrimSpace(stored.Model)
	}
	if model == "" {
		return nil, fmt.Errorf("%w: model is required", imagegendom.ErrInvalidSettings)
	}
	size, err := resolveSize(firstNonEmpty(in.DefaultSize, stored.DefaultSize, p.fallback.DefaultSize, fallbackSize))
	if err != nil {
		return nil, err
	}
	keyCiphertext, err := p.resolveKey(in.APIKey, stored.APIKeyCiphertext)
	if err != nil {
		return nil, err
	}
	updated := *stored
	updated.BaseURL, updated.Model, updated.DefaultSize = baseURL, model, size
	updated.APIKeyCiphertext, updated.UpdatedBy = keyCiphertext, &actorID
	if err := p.repo.SaveImageProviderSettings(ctx, &updated); err != nil {
		return nil, err
	}
	return hideSecret(&updated), nil
}

// Effective merges the stored row over the environment fallback.
func (p *Service) Effective(ctx context.Context) (imagegen.Config, error) {
	stored, err := p.repo.GetImageProviderSettings(ctx)
	if err != nil {
		return imagegen.Config{}, err
	}
	cfg := imagegen.Config{
		BaseURL: firstNonEmpty(stored.BaseURL, p.fallback.BaseURL),
		Model:   firstNonEmpty(stored.Model, p.fallback.Model),
		Size:    firstNonEmpty(stored.DefaultSize, p.fallback.DefaultSize, fallbackSize),
		Timeout: p.fallback.Timeout,
	}
	cfg.APIKey, err = p.decryptKey(stored.APIKeyCiphertext)
	if err != nil {
		return imagegen.Config{}, err
	}
	if cfg.APIKey == "" {
		cfg.APIKey = p.fallback.APIKey
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return imagegen.Config{}, imagegendom.ErrNotConfigured
	}
	return cfg, nil
}

// TestSettings runs one real generation with either the form's values or the
// effective ones. A provider-side failure is returned as OK=false, not as an
// error, so the settings page can render the diagnostic inline.
func (p *Service) TestSettings(ctx context.Context, in imagegendom.SettingsInput) (*imagegendom.TestResult, error) {
	stored, err := p.repo.GetImageProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	cfg := imagegen.Config{
		BaseURL: firstNonEmpty(in.BaseURL, stored.BaseURL, p.fallback.BaseURL),
		Model:   firstNonEmpty(in.Model, stored.Model, p.fallback.Model),
		Size:    firstNonEmpty(in.DefaultSize, stored.DefaultSize, p.fallback.DefaultSize, fallbackSize),
		Timeout: p.fallback.Timeout,
	}
	if cfg.BaseURL != "" {
		if cfg.BaseURL, err = validateBaseURL(cfg.BaseURL); err != nil {
			return nil, err
		}
	}
	if cfg.Size, err = resolveSize(cfg.Size); err != nil {
		return nil, err
	}
	switch {
	case in.APIKey != nil:
		cfg.APIKey = strings.TrimSpace(*in.APIKey)
	default:
		if cfg.APIKey, err = p.decryptKey(stored.APIKeyCiphertext); err != nil {
			return nil, err
		}
		if cfg.APIKey == "" {
			cfg.APIKey = p.fallback.APIKey
		}
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return nil, fmt.Errorf("%w: base URL and model are required", imagegendom.ErrInvalidSettings)
	}

	started := time.Now()
	img, err := p.newClient(cfg).Generate(ctx, probePrompt, cfg.Size)
	if err != nil {
		return &imagegendom.TestResult{OK: false, Detail: err.Error(), LatencyMS: time.Since(started).Milliseconds()}, nil
	}
	return &imagegendom.TestResult{
		OK:        true,
		Detail:    fmt.Sprintf("generated one %s image (%d KiB)", img.ContentType, len(img.Data)>>10),
		LatencyMS: time.Since(started).Milliseconds(),
	}, nil
}

// Generate performs one image generation for an agent turn.
func (p *Service) Generate(ctx context.Context, in imagegendom.GenerateInput) (*imagegendom.GeneratedImage, error) {
	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("%w: the prompt is empty", imagegendom.ErrPromptInvalid)
	}
	if len([]rune(prompt)) > maxPromptRunes {
		return nil, fmt.Errorf("%w: the prompt is longer than %d characters", imagegendom.ErrPromptInvalid, maxPromptRunes)
	}
	cfg, err := p.Effective(ctx)
	if err != nil {
		return nil, err
	}
	size, err := resolveSize(firstNonEmpty(in.Size, cfg.Size))
	if err != nil {
		return nil, err
	}
	img, err := p.newClient(cfg).Generate(ctx, prompt, size)
	if err != nil {
		return nil, err
	}
	return img, nil
}

func (p *Service) resolveKey(input *string, stored *string) (*string, error) {
	switch {
	case input != nil && strings.TrimSpace(*input) != "":
		if p.enc == nil {
			return nil, imagegendom.ErrEncryptionUnavailable
		}
		enc, err := p.enc.Encrypt(strings.TrimSpace(*input))
		if err != nil {
			return nil, fmt.Errorf("image provider: encrypt api key: %w", err)
		}
		return &enc, nil
	case input != nil:
		return nil, nil
	default:
		return stored, nil
	}
}

func (p *Service) decryptKey(ciphertext *string) (string, error) {
	if ciphertext == nil || p.enc == nil {
		return "", nil
	}
	plain, err := p.enc.Decrypt(*ciphertext)
	if err != nil {
		return "", fmt.Errorf("image provider: decrypt stored api key: %w", err)
	}
	return plain, nil
}

func mergeBaseURL(given, stored string) (string, error) {
	value := firstNonEmpty(given, stored)
	if value == "" {
		return "", fmt.Errorf("%w: base URL is required", imagegendom.ErrInvalidSettings)
	}
	return validateBaseURL(value)
}

func validateBaseURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%w: base URL must be an absolute http(s) URL", imagegendom.ErrInvalidSettings)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// resolveSize accepts the WxH form and the "auto" keyword gpt-image-1 added.
func resolveSize(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return fallbackSize, nil
	}
	if value != "auto" && !sizePattern.MatchString(value) {
		return "", fmt.Errorf("%w: size must look like 1024x1024", imagegendom.ErrInvalidSettings)
	}
	return value, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
