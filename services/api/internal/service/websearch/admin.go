package websearchsvc

// The admin settings surface: read the row, write the row, and prove a provider
// works before it is saved.
//
// The three methods follow the document-automation provider service on purpose —
// same shape of key handling (nil keeps, "" clears), same rule that a stored
// ciphertext never leaves this layer, same "a provider-side failure comes back as
// a value rather than an error" behaviour for the probe. An administrator who has
// configured one provider in this product finds the second form familiar.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/config"
	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
	"github.com/InterstormPRO/interstorm/services/api/internal/websearch"
)

// probeQuery is the shortest query that still proves an engine answers. It is a
// real word rather than a random string so a paid index is not billed for
// something an engine would refuse anyway, and it is about the product so nobody
// mistakes the traffic for a user's question.
const probeQuery = "Interstorm PRO AI"

// Settings returns the effective row: the stored values with the environment's
// filled in under them, and the key reduced to a flag.
//
// "Effective" rather than "stored" is deliberate. A form that shows an empty base
// URL while WEB_SEARCH_PROVIDER=searxng is working from the environment teaches
// the administrator that something is broken; showing what will actually be used
// is the only honest read.
func (s *Service) Settings(ctx context.Context) (*websearchdom.Settings, error) {
	settings, _, err := s.resolve(ctx)
	// A row this instance cannot fully use is still the row the administrator
	// came to look at: resolve answers it alongside the error, and refusing to
	// render the form would leave no way to fix what the error describes. The
	// agent-facing tools do fail on it, which is where the distinction belongs.
	if settings == nil {
		return nil, err
	}
	return hideSecret(settings), nil
}

// UpdateSettings validates and stores the form.
func (s *Service) UpdateSettings(ctx context.Context, in websearchdom.SettingsInput, actorID uuid.UUID) (*websearchdom.Settings, error) {
	stored, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	updated := *stored
	if in.Enabled != nil {
		updated.Enabled = *in.Enabled
	}
	if provider := strings.TrimSpace(in.Provider); provider != "" {
		updated.Provider = provider
	}
	if in.DDGLocale != nil {
		updated.DDGLocale = strings.TrimSpace(*in.DDGLocale)
	}
	if in.SearXNGBaseURL != nil {
		updated.SearXNGBaseURL = strings.TrimSpace(*in.SearXNGBaseURL)
	}
	if in.SearXNGLanguages != nil {
		updated.SearXNGLanguages = strings.TrimSpace(*in.SearXNGLanguages)
	}
	if index := strings.TrimSpace(in.YandexIndex); index != "" {
		updated.YandexIndex = index
	}
	if in.YandexFolderID != nil {
		updated.YandexFolderID = strings.TrimSpace(*in.YandexFolderID)
	}
	if in.SearchPerMinute != nil {
		updated.SearchPerMinute = *in.SearchPerMinute
	}
	if in.FetchPerMinute != nil {
		updated.FetchPerMinute = *in.FetchPerMinute
	}
	if in.SavePerDay != nil {
		updated.SavePerDay = *in.SavePerDay
	}
	if in.FallbackToDDG != nil {
		updated.FallbackToDDG = *in.FallbackToDDG
	}

	if err := validateSettings(&updated, in.APIKey, stored, s.env); err != nil {
		return nil, err
	}
	sealed, err := s.sealKey(in.APIKey, stored.APIKeyCiphertext)
	if err != nil {
		return nil, err
	}
	updated.APIKeyCiphertext = sealed
	updated.UpdatedBy = &actorID

	if s.repo == nil {
		return nil, errors.New("websearch: no settings store is wired")
	}
	if err := s.repo.SaveSettings(ctx, &updated); err != nil {
		return nil, err
	}
	// A saved row that changes the engine must not be hidden behind the old
	// engine's cached answers.
	s.cache.invalidate()

	effective, _, err := s.resolve(ctx)
	if effective == nil {
		return nil, err
	}
	return hideSecret(effective), nil
}

// TestSettings runs one real search with the form's values, unsaved ones included,
// so an administrator can check a key before committing it. A provider-side
// refusal comes back as OK=false rather than an error, because the value the
// administrator needs is what the engine said.
func (s *Service) TestSettings(ctx context.Context, in websearchdom.SettingsInput) (*websearchdom.TestResult, error) {
	stored, err := s.current(ctx)
	if err != nil {
		return nil, err
	}
	candidate := *stored
	if provider := strings.TrimSpace(in.Provider); provider != "" {
		candidate.Provider = provider
	}
	if in.DDGLocale != nil {
		candidate.DDGLocale = strings.TrimSpace(*in.DDGLocale)
	}
	if in.SearXNGBaseURL != nil {
		candidate.SearXNGBaseURL = strings.TrimSpace(*in.SearXNGBaseURL)
	}
	if in.SearXNGLanguages != nil {
		candidate.SearXNGLanguages = strings.TrimSpace(*in.SearXNGLanguages)
	}
	if index := strings.TrimSpace(in.YandexIndex); index != "" {
		candidate.YandexIndex = index
	}
	if in.YandexFolderID != nil {
		candidate.YandexFolderID = strings.TrimSpace(*in.YandexFolderID)
	}
	if err := validateSettings(&candidate, in.APIKey, stored, s.env); err != nil {
		return nil, err
	}

	effective, storedKey, err := s.resolve(ctx)
	if effective == nil {
		return nil, err
	}
	if err != nil && (in.APIKey == nil || strings.TrimSpace(*in.APIKey) == "") {
		// Nothing to probe with: the row names a stored key this instance cannot
		// open. That is the diagnostic, so it is reported as the probe's answer
		// rather than as a request the administrator never got to run.
		status, detail := statusFor(err)
		return &websearchdom.TestResult{OK: false, Status: status, Detail: detail}, nil
	}
	apiKey := storedKey
	if in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "" {
		apiKey = strings.TrimSpace(*in.APIKey)
	}
	candidate.Enabled = effective.Enabled

	engine, err := s.buildEngine(&candidate)
	if err != nil {
		return nil, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, websearchdom.RequestTimeout+5*time.Second)
	defer cancel()
	started := time.Now()
	results, provider, searchErr := engine.Search(probeCtx, websearch.Query{
		Text:     probeQuery,
		Limit:    websearchdom.DefaultResults,
		Settings: &candidate,
		APIKey:   apiKey,
	})
	latency := time.Since(started).Milliseconds()
	if searchErr != nil {
		status, detail := statusFor(searchErr)
		return &websearchdom.TestResult{OK: false, Status: status, Detail: detail, LatencyMS: latency}, nil
	}
	return &websearchdom.TestResult{
		OK:        true,
		Status:    websearchdom.StatusOK,
		Detail:    fmt.Sprintf("%s answered %d result(s) in %dms", provider, len(results), latency),
		LatencyMS: latency,
	}, nil
}

// current reads the raw row without merging the environment, so a save that
// changes one field leaves the other fields as the administrator left them rather
// than freezing values that only the environment supplied.
func (s *Service) current(ctx context.Context) (*websearchdom.Settings, error) {
	if s.repo == nil {
		return websearchdom.NewDefaultSettings(), nil
	}
	row, err := s.repo.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return websearchdom.NewDefaultSettings(), nil
	}
	return row, nil
}

// buildEngine returns the client a probe should use: the running one when the row
// needs no address the current client has never dialed, a fresh guarded one
// otherwise.
func (s *Service) buildEngine(settings *websearchdom.Settings) (Engine, error) {
	if s.engine == nil {
		return nil, errors.New("websearch: no search engine is wired")
	}
	if settings.Provider != websearchdom.ProviderSearXNG {
		return s.engine, nil
	}
	// A base URL typed into the form and never saved is not in the running
	// client's allowlist decision either way, so a probe gets its own client.
	return s.newEngine(s.env.AllowedHosts, s.env.ProxyURL)
}

// sealKey follows the docauto, image and meetings convention: nil keeps the stored
// key, "" clears it, anything else replaces it — sealed, or refused when this
// instance has no ENCRYPTION_KEY.
func (s *Service) sealKey(input *string, stored *string) (*string, error) {
	switch {
	case input != nil && strings.TrimSpace(*input) != "":
		if s.enc == nil {
			return nil, fmt.Errorf("%w: this instance has no ENCRYPTION_KEY, so a provider key cannot be stored", websearchdom.ErrInvalidInput)
		}
		sealed, err := s.enc.Encrypt(strings.TrimSpace(*input))
		if err != nil {
			return nil, fmt.Errorf("websearch: encrypt the provider key: %w", err)
		}
		return &sealed, nil
	case input != nil:
		return nil, nil
	default:
		return stored, nil
	}
}

// validateSettings refuses a form that cannot work, rather than storing it and
// letting every agent discover the mistake as a failed search.
func validateSettings(s *websearchdom.Settings, apiKey *string, stored *websearchdom.Settings, env config.WebSearchConfig) error {
	if s.Provider != "" {
		if _, ok := websearchdom.RequirementsFor(s.Provider); !ok {
			return fmt.Errorf("%w: unknown search provider %q", websearchdom.ErrInvalidInput, s.Provider)
		}
	}
	if s.SearchPerMinute < 1 || s.SearchPerMinute > 120 {
		return fmt.Errorf("%w: search_per_minute must be between 1 and 120", websearchdom.ErrInvalidInput)
	}
	if s.FetchPerMinute < 1 || s.FetchPerMinute > 120 {
		return fmt.Errorf("%w: fetch_per_minute must be between 1 and 120", websearchdom.ErrInvalidInput)
	}
	if s.SavePerDay < 0 || s.SavePerDay > 200 {
		return fmt.Errorf("%w: save_per_day must be between 0 and 200", websearchdom.ErrInvalidInput)
	}
	if s.DDGLocale != "" && !isLocaleToken(s.DDGLocale) {
		return fmt.Errorf("%w: the DuckDuckGo locale must look like a region code, for example ru-ru", websearchdom.ErrInvalidInput)
	}
	if s.SearXNGLanguages != "" && !isLanguageList(s.SearXNGLanguages) {
		return fmt.Errorf("%w: the language list must be comma-separated language codes, for example ru,en", websearchdom.ErrInvalidInput)
	}
	switch s.YandexIndex {
	case "", "ru", "tr", "world":
	default:
		return fmt.Errorf("%w: the Yandex index must be ru, tr or world", websearchdom.ErrInvalidInput)
	}

	switch s.Provider {
	case websearchdom.ProviderSearXNG:
		base := firstSet(s.SearXNGBaseURL, env.SearXNGBaseURL)
		if base == "" {
			return fmt.Errorf("%w: SearXNG needs the address of your instance", websearchdom.ErrInvalidInput)
		}
		if err := checkEngineURL(base); err != nil {
			return err
		}
	case websearchdom.ProviderYandex:
		hasStored := stored != nil && stored.APIKeyCiphertext != nil && strings.TrimSpace(*stored.APIKeyCiphertext) != ""
		hasForm := apiKey != nil && strings.TrimSpace(*apiKey) != ""
		if !hasStored && !hasForm && strings.TrimSpace(env.YandexAPIKey) == "" {
			return fmt.Errorf("%w: the Yandex Search API needs an API key", websearchdom.ErrInvalidInput)
		}
	}
	return nil
}

// checkEngineURL is the shape rule for an operator-supplied engine address. It may
// legitimately point at a private host — that is the point of a self-hosted
// SearXNG — so the address itself is not judged here; netguard judges it at dial
// time, against the operator's allowlist. A query or fragment is refused so the
// mistake is caught on the form rather than by every agent's search.
func checkEngineURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("%w: the instance address must be an absolute http(s) URL", websearchdom.ErrInvalidInput)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%w: the instance address is a URL without a query, for example http://searxng.corp:8080", websearchdom.ErrInvalidInput)
	}
	return nil
}

// isLocaleToken accepts "ru", "ru-ru" and "us-en", and refuses anything that would
// be percent-encoded into a query parameter anyway.
func isLocaleToken(v string) bool {
	for _, r := range v {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && r != '-' && r != '_' {
			return false
		}
	}
	return strings.TrimSpace(v) != ""
}

func isLanguageList(v string) bool {
	for _, r := range v {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && r != ',' && r != '-' && r != '_' && r != ' ' {
			return false
		}
	}
	return strings.TrimSpace(v) != ""
}

// hideSecret drops the ciphertext and keeps only the flag that a key is stored.
func hideSecret(s *websearchdom.Settings) *websearchdom.Settings {
	if s == nil {
		return nil
	}
	out := *s
	out.APIKeySet = s.HasAPIKey()
	out.APIKeyCiphertext = nil
	return &out
}

func firstSet(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
