package docauto

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/docworker"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/llm"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
)

// The second layer of document automation — the model that fills what masks and
// patterns could not — used to exist only as DOCAUTO_LLM_* read once at startup.
// That made an unconfigured installation fail every parse run with "provider is
// not configured" and gave nobody a place to fix it. This file is that place:
// one stored choice out of three sources for the model, and the same for the
// three tiers that read a scan at all.
//
// Nothing here fails over. A tier that was switched off is not tried, and a tier
// whose chosen source is empty reads as unusable rather than quietly borrowing the
// next one: a run billed against an account nobody picked is worse than a run that
// says which tier is missing.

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
			Timeout: p.extractTimeout(stored),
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
		// The form's timeout is an override, not a fallback: an administrator who
		// raised it because the protocol model answers slowly means it for every
		// source the block can be pointed at.
		if override := extractTimeoutSeconds(stored); override > 0 {
			cfg.Timeout = override
		} else if cfg.Timeout <= 0 {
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
		cfg := llm.Config{BaseURL: baseURL, Model: model, APIKey: key, Timeout: p.extractTimeout(stored)}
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
	// resolve is called with no form on the pipeline's path, where only the row
	// exists.
	var input *string
	if in != nil {
		input = in.APIKey
	}
	var ciphertext *string
	if stored != nil {
		ciphertext = stored.ExtractAPIKeyCiphertext
	}
	return p.openKey(ciphertext, input, "provider key")
}

// openKey is every secret column's read path, the extraction key included: the
// form's value when it carries one, the stored ciphertext opened otherwise, and
// nothing when neither exists. Four columns share one function because they must
// fail the same way — an installation that lost ENCRYPTION_KEY has to be told, on
// every tier, rather than silently sending unauthenticated work.
func (p *ProviderService) openKey(ciphertext *string, input *string, what string) (string, error) {
	if input != nil {
		return strings.TrimSpace(*input), nil
	}
	if ciphertext == nil {
		return "", nil
	}
	if p.enc == nil {
		// A stored ciphertext this instance cannot open means ENCRYPTION_KEY
		// went away since it was saved. Saying so is better than quietly
		// spending against an unauthenticated endpoint.
		return "", fmt.Errorf("%w: a %s is stored, but this instance has no ENCRYPTION_KEY to read it", docautodom.ErrInvalidInput, what)
	}
	plain, err := p.enc.Decrypt(*ciphertext)
	if err != nil {
		return "", fmt.Errorf("docauto providers: decrypt stored %s: %w", what, err)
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
	// The flags are the only trace of a stored secret left in the response, so
	// they have to be taken before the ciphertexts are dropped.
	out.APIKeySet = s.HasAPIKey()
	out.WorkerKeySet = s.WorkerTokenCiphertext != nil
	out.OCRKeySet = s.OCRAPIKeyCiphertext != nil
	out.VisionKeySet = s.VisionAPIKeyCiphertext != nil
	out.ExtractAPIKeyCiphertext = nil
	out.WorkerTokenCiphertext = nil
	out.OCRAPIKeyCiphertext = nil
	out.VisionAPIKeyCiphertext = nil
	if strings.TrimSpace(out.ExtractSource) == "" {
		out.ExtractSource = docautodom.ProviderSourceEnv
	}
	// A row written before migration 000126 ran on a database that kept its
	// defaults reads as the same choice the column ships with; saying so here
	// keeps every consumer from having to treat "" as a fifth source. The
	// thresholds are left exactly as stored — a 0 there is an administrator
	// switching a check off, not a missing value, and rewriting it in the
	// response would make the page disagree with the runs.
	for _, field := range []*string{&out.WorkerSource, &out.OCRSource, &out.VisionSource} {
		if strings.TrimSpace(*field) == "" {
			*field = docautodom.ProviderSourceEnv
		}
	}
	return &out
}

// RecognitionStatus reports the first layer — how a scan gets read at all — as the
// stored row says it is configured. Nothing here opens a connection: the row states
// what the next run will do, and the only thing a live probe adds is a way for a
// page read to hang. The notes name the environment variables an operator sets when
// a tier follows the environment; the prose around them belongs to the client.
func (p *ProviderService) RecognitionStatus(ctx context.Context) ([]docautodom.RecognitionTier, error) {
	stored, err := p.repo.GetProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := p.recognition(ctx, stored, nil)
	if err != nil {
		// A ciphertext this instance cannot open is worth showing as a tier that
		// is not ready rather than hiding: the run would fail on it anyway.
		if !isProviderValidationError(err) {
			return nil, err
		}
	}
	tiers := []docautodom.RecognitionTier{
		{
			Name:       docautodom.TierWorker,
			Source:     cfg.WorkerSource,
			State:      workerTierState(cfg),
			Configured: workerTierState(cfg) == docautodom.TierStateReady,
			Note:       tierNote(cfg.WorkerSource, "DOC_WORKER_URL"),
		},
		{
			Name:       docautodom.TierOCR,
			Source:     cfg.OCRSource,
			State:      ocrTierState(cfg),
			Configured: ocrTierState(cfg) == docautodom.TierStateReady,
			Note:       tierNote(cfg.OCRSource, "DOCAUTO_OCR_ENDPOINT, DOCAUTO_OCR_API_KEY"),
		},
		{
			Name:       docautodom.TierVision,
			Source:     cfg.VisionSource,
			State:      visionTierState(cfg),
			Configured: visionTierState(cfg) == docautodom.TierStateReady,
			Note:       tierNote(cfg.VisionSource, "DOCAUTO_LLM_BASE_URL, DOCAUTO_VISION_MODEL"),
		},
		{
			// Not a provider: a file that carries its own text needs nothing
			// switched on, which is worth stating because it is the answer to
			// "why did this .docx work with everything off?".
			Name:       docautodom.TierDigital,
			State:      docautodom.TierStateReady,
			Configured: true,
		},
	}
	return tiers, nil
}

// tierNote only names variables for a tier that actually follows them. An 'own' tier
// is configured on this page, and pointing at an environment variable would send an
// administrator to the wrong place.
func tierNote(source, vars string) string {
	if source == docautodom.ProviderSourceEnv {
		return vars
	}
	return ""
}

// The three predicates below are the same test the pipeline applies when it decides
// whether to call a tier, which is what makes the page's green dot and the run's
// behaviour agree. Duplicating the shape of the check is fine; inventing a second
// definition of "usable" is not.
func workerTierState(cfg docautodom.RecognitionConfig) string {
	switch {
	case docautodom.TierOff(cfg.WorkerSource):
		return docautodom.TierStateOff
	case strings.TrimSpace(cfg.WorkerURL) == "":
		return docautodom.TierStateIncomplete
	default:
		return docautodom.TierStateReady
	}
}

// ocrTierState: the endpoint may stay empty because the classic engine has a public
// default; the key is what makes the tier callable at all.
func ocrTierState(cfg docautodom.RecognitionConfig) string {
	switch {
	case docautodom.TierOff(cfg.OCRSource):
		return docautodom.TierStateOff
	case strings.TrimSpace(cfg.OCRAPIKey) == "":
		return docautodom.TierStateIncomplete
	default:
		return docautodom.TierStateReady
	}
}

func visionTierState(cfg docautodom.RecognitionConfig) string {
	switch {
	case docautodom.TierOff(cfg.VisionSource):
		return docautodom.TierStateOff
	case strings.TrimSpace(cfg.VisionBaseURL) == "" || strings.TrimSpace(cfg.VisionModel) == "":
		return docautodom.TierStateIncomplete
	default:
		return docautodom.TierStateReady
	}
}

// Recognition answers how a scan may be read on one run: the stored row, with every
// tier falling back to the environment the installation started with. Resolution is
// per tier and independent — an 'off' worker does not promote the OCR engine, and an
// 'env' vision tier does not inherit an 'own' extraction endpoint.
//
// This is read on every parse step rather than cached on the service: a setting the
// superadmin saved has to take effect on the next automation, and rebuilding three
// HTTP clients costs one struct and no connections.
func (p *ProviderService) Recognition(ctx context.Context) (docautodom.RecognitionConfig, error) {
	stored, err := p.repo.GetProviderSettings(ctx)
	if err != nil {
		return docautodom.RecognitionConfig{}, err
	}
	return p.recognition(ctx, stored, nil)
}

// recognition turns a row (plus an unsaved form, for the probe) into the resolved
// chain. The form wins wherever it says something, so "Test" answers about what is
// on the screen and not about what was saved last.
func (p *ProviderService) recognition(ctx context.Context, stored *docautodom.ProviderSettings, in *docautodom.ProviderSettingsInput) (docautodom.RecognitionConfig, error) {
	if stored == nil {
		stored = &docautodom.ProviderSettings{}
	}
	if in == nil {
		// The pipeline's path: only the row exists, so nothing overrides it and
		// every secret below is read from its ciphertext.
		in = &docautodom.ProviderSettingsInput{}
	}

	// row is the settings every tier is read from: the stored columns with the
	// unsaved form laid on top. Secrets are deliberately left out of the copy —
	// openKey distinguishes "the administrator typed nothing" from "the
	// administrator cleared the field", and flattening that into a string would
	// lose it.
	row := *stored
	row.WorkerSource = tierSource(stored.WorkerSource, in.WorkerSource)
	row.OCRSource = tierSource(stored.OCRSource, in.OCRSource)
	row.VisionSource = tierSource(stored.VisionSource, in.VisionSource)
	row.WorkerURL = firstNonEmpty(in.WorkerURL, row.WorkerURL)
	row.OCREndpoint = firstNonEmpty(in.OCREndpoint, row.OCREndpoint)
	row.OCRFolderID = firstNonEmpty(in.OCRFolderID, row.OCRFolderID)
	row.OCRModel = firstNonEmpty(in.OCRModel, row.OCRModel)
	row.VisionBaseURL = firstNonEmpty(in.VisionBaseURL, row.VisionBaseURL)
	row.VisionModel = firstNonEmpty(in.VisionModel, row.VisionModel)
	// A timeout the form carries replaces the row, 0 included: 0 is how the form
	// says "back to the environment", and a probe run on a cleared box should wait
	// what the next run will wait. An absent field keeps the stored number.
	for _, pair := range []struct {
		dst  *int
		from *int
	}{
		{&row.ExtractTimeoutSeconds, in.ExtractTimeoutSeconds},
		{&row.WorkerTimeoutSeconds, in.WorkerTimeoutSeconds},
		{&row.OCRTimeoutSeconds, in.OCRTimeoutSeconds},
		{&row.VisionTimeoutSeconds, in.VisionTimeoutSeconds},
	} {
		if pair.from != nil {
			*pair.dst = *pair.from
		}
	}
	if in.MinAvgConfidence != nil {
		row.MinAvgConfidence = *in.MinAvgConfidence
	}
	if in.MaxLowConfidenceShare != nil {
		row.MaxLowConfidenceShare = *in.MaxLowConfidenceShare
	}
	if in.MinWordCount != nil {
		row.MinWordCount = *in.MinWordCount
	}

	cfg := docautodom.RecognitionConfig{
		WorkerSource: row.WorkerSource,
		OCRSource:    row.OCRSource,
		VisionSource: row.VisionSource,
		// A timeout of 0 in the row means "the environment's", which is what keeps
		// an untouched installation on the values it was deployed with.
		WorkerTimeout:  p.tierTimeout(row.WorkerTimeoutSeconds, p.fallback.WorkerTimeout),
		OCRTimeout:     p.tierTimeout(row.OCRTimeoutSeconds, p.fallback.OCRTimeout),
		VisionTimeout:  p.tierTimeout(row.VisionTimeoutSeconds, p.fallback.VisionTimeout),
		ExtractTimeout: p.extractTimeout(&row),
		// The thresholds are taken exactly as merged. A 0 is an administrator
		// switching a check off rather than an unwritten column: the row is
		// created with the shipped numbers — migration 000126 for an existing
		// database, the repository's default for a missing row — so a 0 here was
		// typed on purpose.
		MinAvgConfidence:      row.MinAvgConfidence,
		MaxLowConfidenceShare: row.MaxLowConfidenceShare,
		MinWordCount:          row.MinWordCount,
	}

	// --- worker: the local tier ---
	// An off tier resolves to an empty URL, which is how the pipeline reads "this
	// tier is not in the chain" without a second flag.
	if cfg.WorkerSource == docautodom.ProviderSourceOwn {
		cfg.WorkerURL = row.WorkerURL
		token, err := p.openKey(stored.WorkerTokenCiphertext, in.WorkerToken, "document worker token")
		if err != nil {
			return cfg, err
		}
		cfg.WorkerToken = token
	} else if !docautodom.TierOff(cfg.WorkerSource) {
		cfg.WorkerURL = p.fallback.WorkerURL
		cfg.WorkerToken = p.fallback.WorkerToken
	}

	// --- classic OCR: the paid tier ---
	if cfg.OCRSource == docautodom.ProviderSourceOwn {
		cfg.OCREndpoint = row.OCREndpoint
		cfg.OCRFolderID = row.OCRFolderID
		cfg.OCRModel = row.OCRModel
		key, err := p.openKey(stored.OCRAPIKeyCiphertext, in.OCRAPIKey, "OCR api key")
		if err != nil {
			return cfg, err
		}
		cfg.OCRAPIKey = key
	} else if !docautodom.TierOff(cfg.OCRSource) {
		// An empty endpoint is a working answer: the client fills in the public
		// Yandex URL, which is what an installation that only set the key gets.
		cfg.OCREndpoint = p.fallback.OCREndpoint
		cfg.OCRFolderID = p.fallback.OCRFolderID
		cfg.OCRModel = p.fallback.OCRModel
		cfg.OCRAPIKey = p.fallback.OCRAPIKey
	}

	// --- vision: the last tier, and the only one with a fourth source ---
	switch cfg.VisionSource {
	case docautodom.ProviderSourceOff:
		// Nothing to resolve. The tier is out of the chain and gets named in the
		// error when no other tier read the scan.
	case docautodom.ProviderSourceExtraction:
		// Same gateway as the extraction model, different model name: the URL and
		// key come from whatever the extraction layer resolved to, the meetings
		// provider included.
		extract, _, err := p.resolve(ctx, stored, in)
		if err != nil {
			return cfg, err
		}
		cfg.VisionBaseURL = extract.BaseURL
		cfg.VisionAPIKey = extract.APIKey
		cfg.VisionModel = firstNonEmpty(row.VisionModel, p.fallback.VisionModel)
	case docautodom.ProviderSourceOwn:
		cfg.VisionBaseURL = row.VisionBaseURL
		cfg.VisionModel = row.VisionModel
		key, err := p.openKey(stored.VisionAPIKeyCiphertext, in.VisionAPIKey, "vision api key")
		if err != nil {
			return cfg, err
		}
		cfg.VisionAPIKey = key
	default:
		// env, and anything an older row left blank: the three DOCAUTO_* variables
		// this installation started with, unchanged.
		cfg.VisionBaseURL = p.fallback.LLMBaseURL
		cfg.VisionAPIKey = p.fallback.LLMAPIKey
		cfg.VisionModel = p.fallback.VisionModel
	}
	return cfg, nil
}

// tierSource is the form's choice, then the row's, then the environment — the same
// precedence the extraction resolver uses, so one untouched row means one unchanged
// installation. A tier's own default is passed by the caller because 'off' is a
// legal stored value that must not be read as "unwritten".
func tierSource(stored, fromInput string) string {
	if strings.TrimSpace(fromInput) != "" {
		return strings.TrimSpace(fromInput)
	}
	if strings.TrimSpace(stored) != "" {
		return strings.TrimSpace(stored)
	}
	return docautodom.ProviderSourceEnv
}

func (p *ProviderService) tierTimeout(storedSeconds int, fallback time.Duration) time.Duration {
	if storedSeconds > 0 {
		return time.Duration(storedSeconds) * time.Second
	}
	return fallback
}

// extractTimeoutSeconds is the stored override in Go units; 0 means the column was
// never written, which is how an untouched row keeps the environment's timeout.
func extractTimeoutSeconds(stored *docautodom.ProviderSettings) time.Duration {
	if stored == nil || stored.ExtractTimeoutSeconds <= 0 {
		return 0
	}
	return time.Duration(stored.ExtractTimeoutSeconds) * time.Second
}

// extractTimeout is how long one model call may take: the row's override when it has
// one, DOCAUTO_LLM_TIMEOUT otherwise.
func (p *ProviderService) extractTimeout(stored *docautodom.ProviderSettings) time.Duration {
	if override := extractTimeoutSeconds(stored); override > 0 {
		return override
	}
	return p.fallback.LLMTimeout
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

	// --- the reading tiers -------------------------------------------------
	// One PUT carries the whole form, so every tier is written on every save. The
	// rules are the extraction block's: the source must be one this tier offers, an
	// 'own' tier must say what it points at, and a secret is sealed or the save is
	// refused. sealKey already keeps a stored key when the form sends nothing and
	// clears it when the form sends "", which is what lets three independent tiers
	// share one request without one tier's blank box erasing another's key.
	if updated.WorkerSource, err = tierChoice(docautodom.TierWorker, in.WorkerSource, stored.WorkerSource); err != nil {
		return nil, err
	}
	if updated.WorkerSource == docautodom.ProviderSourceOwn {
		raw := firstNonEmpty(in.WorkerURL, stored.WorkerURL)
		if raw == "" {
			return nil, fmt.Errorf("%w: the document worker tier needs its URL", docautodom.ErrInvalidInput)
		}
		if updated.WorkerURL, err = validateBaseURL(raw); err != nil {
			return nil, err
		}
	}
	workerToken, err := p.sealKey(in.WorkerToken, stored.WorkerTokenCiphertext)
	if err != nil {
		return nil, err
	}
	updated.WorkerTokenCiphertext = workerToken

	if updated.OCRSource, err = tierChoice(docautodom.TierOCR, in.OCRSource, stored.OCRSource); err != nil {
		return nil, err
	}
	if updated.OCRSource == docautodom.ProviderSourceOwn {
		// The endpoint may stay blank on purpose: the client fills in the public
		// Yandex URL, and a key alone is a working configuration.
		if raw := strings.TrimSpace(in.OCREndpoint); raw != "" {
			if updated.OCREndpoint, err = validateBaseURL(raw); err != nil {
				return nil, err
			}
		} else {
			updated.OCREndpoint = stored.OCREndpoint
		}
		updated.OCRFolderID = firstNonEmpty(in.OCRFolderID, stored.OCRFolderID)
		updated.OCRModel = firstNonEmpty(in.OCRModel, stored.OCRModel)
	}
	ocrKey, err := p.sealKey(in.OCRAPIKey, stored.OCRAPIKeyCiphertext)
	if err != nil {
		return nil, err
	}
	updated.OCRAPIKeyCiphertext = ocrKey

	if updated.VisionSource, err = tierChoice(docautodom.TierVision, in.VisionSource, stored.VisionSource); err != nil {
		return nil, err
	}
	if updated.VisionSource == docautodom.ProviderSourceOwn {
		raw := firstNonEmpty(in.VisionBaseURL, stored.VisionBaseURL)
		if raw == "" {
			return nil, fmt.Errorf("%w: the vision tier on its own provider needs a base URL", docautodom.ErrInvalidInput)
		}
		if updated.VisionBaseURL, err = validateBaseURL(raw); err != nil {
			return nil, err
		}
		// The model name is what separates a vision-capable endpoint from a text
		// one that will answer 400 on the first image, so an empty one is refused
		// rather than discovered at two in the morning by a parse run.
		model := firstNonEmpty(in.VisionModel, stored.VisionModel)
		if model == "" {
			return nil, fmt.Errorf("%w: the vision tier needs a model name", docautodom.ErrInvalidInput)
		}
		updated.VisionModel = model
	} else {
		// 'extraction' borrows the URL and the key, so a value left in those columns
		// is simply not read — and the model stays this tier's own, which is the
		// whole point of the source. It may stay blank to keep reading
		// DOCAUTO_VISION_MODEL.
		updated.VisionModel = firstNonEmpty(in.VisionModel, stored.VisionModel)
	}
	// Every tier's secret follows the extraction rule: the form's value replaces,
	// "" clears, nothing keeps. Dropping a key because the source changed would be
	// a surprise — the same administrator who moved to 'env' to try it moves back,
	// and the page has a checkbox that says what erasing a key means.
	visionKey, err := p.sealKey(in.VisionAPIKey, stored.VisionAPIKeyCiphertext)
	if err != nil {
		return nil, err
	}
	updated.VisionAPIKeyCiphertext = visionKey

	// Timeouts and thresholds are written only when the form carries them, and a
	// carried 0 is an answer rather than a blank: it means "fall back to the
	// environment" for a timeout and "this check is switched off" for a threshold.
	if updated.WorkerTimeoutSeconds, err = storedSeconds(stored.WorkerTimeoutSeconds, in.WorkerTimeoutSeconds, "document worker"); err != nil {
		return nil, err
	}
	if updated.OCRTimeoutSeconds, err = storedSeconds(stored.OCRTimeoutSeconds, in.OCRTimeoutSeconds, "OCR"); err != nil {
		return nil, err
	}
	if updated.VisionTimeoutSeconds, err = storedSeconds(stored.VisionTimeoutSeconds, in.VisionTimeoutSeconds, "vision"); err != nil {
		return nil, err
	}
	if updated.ExtractTimeoutSeconds, err = storedSeconds(stored.ExtractTimeoutSeconds, in.ExtractTimeoutSeconds, "extraction"); err != nil {
		return nil, err
	}
	if err := storeConfidence(&updated, in); err != nil {
		return nil, err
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

// TestRecognition asks one tier the cheapest question it can answer, about a picture
// this server drew. The synthetic image is the point: a button that reads a real
// document has already sent a contract to an endpoint somebody typed a minute ago,
// with a key that may belong to another account, before anyone notices the typo.
//
// Like the extraction probe, a provider-side failure comes back as OK=false with the
// provider's own words in Detail, because "the endpoint answered 403" is information
// the administrator needs on the screen rather than a 400 from this API.
func (p *ProviderService) TestRecognition(ctx context.Context, tier string, in docautodom.ProviderSettingsInput) (*docautodom.ProviderTestResult, error) {
	stored, err := p.repo.GetProviderSettings(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := p.recognition(ctx, stored, &in)
	if err != nil {
		// A rejected form is the handler's problem; a ciphertext this instance
		// cannot open is something the administrator can read on the tier itself.
		if isProviderValidationError(err) {
			return nil, err
		}
		return &docautodom.ProviderTestResult{OK: false, Detail: err.Error()}, nil
	}
	switch tier {
	case docautodom.TierWorker:
		return p.probeWorker(ctx, cfg), nil
	case docautodom.TierOCR:
		return p.probeOCR(ctx, cfg), nil
	case docautodom.TierVision:
		return p.probeVision(ctx, cfg), nil
	default:
		return nil, fmt.Errorf("%w: unknown recognition tier %q", docautodom.ErrInvalidInput, tier)
	}
}

// probeWorker pings the container. /health carries no document and needs no key, so
// this is the one tier whose probe costs nothing and risks nothing at all.
func (p *ProviderService) probeWorker(ctx context.Context, cfg docautodom.RecognitionConfig) *docautodom.ProviderTestResult {
	if docautodom.TierOff(cfg.WorkerSource) {
		return &docautodom.ProviderTestResult{OK: false, Detail: "the tier is switched off for this installation"}
	}
	client := docworker.New(docworker.Config{BaseURL: cfg.WorkerURL, Token: cfg.WorkerToken, Timeout: cfg.WorkerTimeout})
	if !client.Configured() {
		return &docautodom.ProviderTestResult{OK: false, Detail: "no document worker URL: the environment has no DOC_WORKER_URL and this row has no own URL"}
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout(cfg.WorkerTimeout))
	defer cancel()
	started := time.Now()
	engine, err := client.Health(probeCtx)
	latency := time.Since(started).Milliseconds()
	if err != nil {
		return &docautodom.ProviderTestResult{OK: false, Detail: err.Error(), LatencyMS: latency}
	}
	return &docautodom.ProviderTestResult{OK: true, Detail: engine, LatencyMS: latency}
}

// probeOCR reads the probe image with the classic engine.
func (p *ProviderService) probeOCR(ctx context.Context, cfg docautodom.RecognitionConfig) *docautodom.ProviderTestResult {
	if docautodom.TierOff(cfg.OCRSource) {
		return &docautodom.ProviderTestResult{OK: false, Detail: "the tier is switched off for this installation"}
	}
	recognizer := platformdocauto.NewYandexRecognizer(platformdocauto.YandexConfig{
		Endpoint: cfg.OCREndpoint,
		APIKey:   cfg.OCRAPIKey,
		FolderID: cfg.OCRFolderID,
		Model:    cfg.OCRModel,
		Timeout:  cfg.OCRTimeout,
	})
	if !recognizer.Configured() {
		return &docautodom.ProviderTestResult{OK: false, Detail: "the OCR tier has no api key, so nothing can be asked of it"}
	}
	picture, err := probeImage()
	if err != nil {
		return &docautodom.ProviderTestResult{OK: false, Detail: err.Error()}
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout(cfg.OCRTimeout))
	defer cancel()
	started := time.Now()
	res, err := recognizer.Recognize(probeCtx, picture, "image/png")
	return readProbe(res.Text, err, time.Since(started).Milliseconds())
}

// probeVision asks a multimodal model to transcribe the probe image. Its answer is
// prose, so a model that ignores the picture and returns a greeting still fails the
// check below rather than passing as configured.
func (p *ProviderService) probeVision(ctx context.Context, cfg docautodom.RecognitionConfig) *docautodom.ProviderTestResult {
	if docautodom.TierOff(cfg.VisionSource) {
		return &docautodom.ProviderTestResult{OK: false, Detail: "the tier is switched off for this installation"}
	}
	client := platformdocauto.NewVisionClient(platformdocauto.VisionConfig{
		BaseURL: cfg.VisionBaseURL,
		APIKey:  cfg.VisionAPIKey,
		Model:   cfg.VisionModel,
		Timeout: cfg.VisionTimeout,
	})
	if !client.Available() {
		return &docautodom.ProviderTestResult{OK: false, Detail: "the vision tier needs a base URL and a model name"}
	}
	picture, err := probeImage()
	if err != nil {
		return &docautodom.ProviderTestResult{OK: false, Detail: err.Error()}
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout(cfg.VisionTimeout))
	defer cancel()
	started := time.Now()
	text, err := client.Transcribe(probeCtx, picture, "image/png")
	return readProbe(text, err, time.Since(started).Milliseconds())
}

// probeText is what the drawn picture says. The digits matter: an endpoint that
// answers with boilerplate about "a scanned document" instead of reading it fails the
// probe, which is exactly the difference between a configured tier and a working one.
const probeText = "PROBE 1234"

// readProbe turns one tier's answer into the row the settings page shows.
//
// Text that came back without the probe string is still OK: a 5x7 bitmap font is not
// what these engines were tuned for, and marking a real reading as a failure would
// teach administrators to ignore the badge. What is never OK is an empty answer or
// one with no letters in it — that tier cannot read a scan, however politely it
// replied.
func readProbe(text string, err error, latency int64) *docautodom.ProviderTestResult {
	if err != nil {
		return &docautodom.ProviderTestResult{OK: false, Detail: err.Error(), LatencyMS: latency}
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return &docautodom.ProviderTestResult{OK: false, Detail: "the provider answered with no text at all", LatencyMS: latency}
	}
	if !strings.ContainsFunc(trimmed, isProbeLetter) {
		return &docautodom.ProviderTestResult{OK: false, Detail: "the provider answered in characters nobody can read: " + clip(trimmed, 160), LatencyMS: latency}
	}
	detail := "read: " + clip(firstLine(trimmed), 160)
	if !strings.Contains(strings.ToUpper(trimmed), probeText) {
		detail += " (not the probe text exactly)"
	}
	return &docautodom.ProviderTestResult{OK: true, Detail: detail, LatencyMS: latency}
}

// isProbeLetter is the barest sign of a reading: a Latin letter or a digit. Cyrillic
// counts too, because the worker and Yandex are set up for Russian documents and a
// probe that read "ПРОБЕ" is a probe that works.
func isProbeLetter(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
		(r >= 'а' && r <= 'я') || (r >= 'А' && r <= 'Я') || r == 'ё' || r == 'Ё'
}

func clip(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

// probeImage draws the one picture the paid tiers are asked to read: white paper,
// black glyphs, the same bytes on every probe so two providers can be compared and a
// failure can be reproduced. Nothing of a user's ever passes through here.
func probeImage() ([]byte, error) {
	const scale = 3
	small := image.NewRGBA(image.Rect(0, 0, 160, 40))
	draw.Draw(small, small.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	drawer := &font.Drawer{
		Dst:  small,
		Src:  image.NewUniform(color.Black),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(10, 26),
	}
	drawer.DrawString(probeText)

	// basicfont is 7x13 pixels, below what an engine reads off a scan; the bitmap is
	// enlarged by whole pixels. Nearest neighbour rather than resampling, because a
	// blurred stem reads as a different letter and the probe would then be measuring
	// the scaler.
	big := image.NewRGBA(image.Rect(0, 0, 160*scale, 40*scale))
	draw.Draw(big, big.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	for y := 0; y < small.Bounds().Dy(); y++ {
		for x := 0; x < small.Bounds().Dx(); x++ {
			c := small.At(x, y)
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					big.Set(x*scale+dx, y*scale+dy, c)
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, big); err != nil {
		return nil, fmt.Errorf("docauto providers: draw the probe image: %w", err)
	}
	return buf.Bytes(), nil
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

// tierChoice is one tier's source column: the form's when it says something, the row's
// otherwise, and always a choice that tier can actually make. 'extraction' is refused
// for the two tiers that have no model to borrow, because a stored value the resolver
// would ignore is a lie the page tells back.
func tierChoice(tier, fromForm, fromRow string) (string, error) {
	source := strings.TrimSpace(fromForm)
	if source == "" {
		source = strings.TrimSpace(fromRow)
	}
	if source == "" {
		source = docautodom.ProviderSourceEnv
	}
	switch source {
	case docautodom.ProviderSourceEnv, docautodom.ProviderSourceOwn, docautodom.ProviderSourceOff:
		return source, nil
	case docautodom.ProviderSourceExtraction:
		if tier == docautodom.TierVision {
			return source, nil
		}
	}
	return "", fmt.Errorf("%w: %s source must be %s", docautodom.ErrInvalidInput, tier, tierChoices(tier))
}

// tierChoices writes the allowed list into the message rather than trusting the reader
// to remember which of the three tiers has a fourth source.
func tierChoices(tier string) string {
	if tier == docautodom.TierVision {
		return "env, extraction, own or off"
	}
	return "env, own or off"
}

// maxTimeoutSeconds bounds a timeout box. A day-long OCR call is not a setting anyone
// meant to type, and the queue behind it is the failure mode.
const maxTimeoutSeconds = 3600

// storedSeconds is one timeout box: an absent field keeps what the row holds, a number
// replaces it, and 0 is the number that means "fall back to the environment". The
// ceiling keeps a mistyped 90000 from outliving the request it was meant to bound.
func storedSeconds(stored int, fromForm *int, what string) (int, error) {
	if fromForm == nil {
		return stored, nil
	}
	if *fromForm < 0 || *fromForm > maxTimeoutSeconds {
		return 0, fmt.Errorf("%w: %s timeout must be between 0 and %d seconds", docautodom.ErrInvalidInput, what, maxTimeoutSeconds)
	}
	return *fromForm, nil
}

// maxMinWordCount bounds the word floor. The number is compared against what one page
// yields, so anything past a few hundred is a typo rather than a threshold.
const maxMinWordCount = 1000

// storeConfidence writes the escalation gate. Fields the form left out keep their
// stored value — unlike the strings and ints above, these arrive as pointers, because
// a form that sends only the extraction section must not zero the thresholds on the
// way to saving a URL.
func storeConfidence(updated *docautodom.ProviderSettings, in docautodom.ProviderSettingsInput) error {
	if in.MinAvgConfidence != nil {
		v := *in.MinAvgConfidence
		if v < 0 || v > 1 {
			return fmt.Errorf("%w: min average confidence must be between 0 and 1", docautodom.ErrInvalidInput)
		}
		updated.MinAvgConfidence = v
	}
	if in.MaxLowConfidenceShare != nil {
		v := *in.MaxLowConfidenceShare
		if v < 0 || v > 1 {
			return fmt.Errorf("%w: max low confidence share must be between 0 and 1", docautodom.ErrInvalidInput)
		}
		updated.MaxLowConfidenceShare = v
	}
	if in.MinWordCount != nil {
		v := *in.MinWordCount
		if v < 0 || v > maxMinWordCount {
			return fmt.Errorf("%w: min word count must be between 0 and %d", docautodom.ErrInvalidInput, maxMinWordCount)
		}
		updated.MinWordCount = v
	}
	return nil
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
