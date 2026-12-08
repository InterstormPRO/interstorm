package docauto

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Where the extraction model comes from. An administrator picks exactly one,
// and the pipeline never hops between them on its own: a block that was told to
// use the meetings provider does not silently start spending on a different
// account because the first one was unreachable.
const (
	// ProviderSourceEnv keeps the installation on its DOCAUTO_LLM_* variables.
	// It is the stored default, so an untouched row changes nothing.
	ProviderSourceEnv = "env"
	// ProviderSourceMeetings reuses the protocol provider configured under
	// Admin → Settings → Встречи, key included.
	ProviderSourceMeetings = "meetings"
	// ProviderSourceOwn is the block's own endpoint: base URL, model and key
	// live in this row and go nowhere else.
	ProviderSourceOwn = "own"
	// ProviderSourceOff switches a tier out for this installation. It is only
	// offered for the reading tiers: an extraction run without a model degrades
	// to rules, while a scan nobody is allowed to read has no fallback to fall
	// back on, so turning a tier off has to be an explicit choice the pipeline
	// reports rather than an empty field.
	ProviderSourceOff = "off"
	// ProviderSourceExtraction is vision-only: the model reads the image through
	// the endpoint the extraction layer already uses, and only the model name
	// differs. A self-hosted OpenAI-compatible gateway usually serves both, and
	// making an administrator type the same URL and key twice invites a typo and
	// a second secret to rotate.
	ProviderSourceExtraction = "extraction"
	// ProviderSourceNone is not a choice an administrator makes. The resolver
	// reports it when the chosen source has nothing usable in it, which is the
	// state the parse block degrades on instead of failing on.
	ProviderSourceNone = "none"
)

// The reading tiers, named the way the settings row, the API response and the run
// history all name them. A tier is identified by these strings rather than by an
// index, because the probe endpoint and the escalation warning both have to say
// which one they mean.
const (
	TierWorker = "doc_worker"
	TierOCR    = "ocr"
	TierVision = "vision"
	// TierDigital is not a provider: a file that carries its own text needs
	// nothing switched on. It is reported so "why did this .docx work with
	// everything off?" has an answer on the page rather than in the code.
	TierDigital = "digital"
)

// Where a tier's state is reported from. Ready and Off come straight from the
// source column; Incomplete is what an 'own' tier with a field still missing reads
// as, and is the one state the pipeline treats as "this tier will not run" without
// it being an administrator's decision.
const (
	TierStateReady      = "ready"
	TierStateOff        = "off"
	TierStateIncomplete = "incomplete"
)

// The escalation thresholds' starting values. They are defaults rather than
// constants the code insists on: migration 000126 stores them, and the panel edits
// them, because the right numbers depend on the scanners an installation actually
// feeds and on the OCR language.
const (
	DefaultMinAvgConfidence      = 0.60
	DefaultMaxLowConfidenceShare = 0.35
	DefaultMinWordCount          = 8
)

// minConfidenceShare is the per-word line under which a word counts as unsure. It
// is deliberately not configurable: the panel tunes how much uncertainty is
// tolerable overall (MaxLowConfidenceShare), and what "one unsure word" means has
// to stay fixed for that ratio to mean anything across installations.
const minConfidenceShare = 0.50

// ProviderSettings is the singleton admin-managed provider row: the extraction
// model plus the three reading tiers. Every *Ciphertext field holds ciphertext,
// never plaintext, and none of them is ever mapped into an API response: the
// sanitised copy carries the *KeySet flags instead.
type ProviderSettings struct {
	ExtractSource           string
	ExtractBaseURL          string
	ExtractModel            string
	ExtractAPIKeyCiphertext *string
	UpdatedAt               time.Time
	UpdatedBy               *uuid.UUID
	// APIKeySet survives the sanitising step that drops the ciphertext, so a
	// response can still say "a key is stored" without carrying it.
	APIKeySet bool

	// --- The reading tiers -------------------------------------------------
	// One source column per tier, so switching the paid engine off cannot
	// switch the local worker off with it.
	WorkerSource string
	WorkerURL    string
	// WorkerTokenCiphertext is the worker's shared secret, not a provider key:
	// it authenticates the API to a container on the same network. It is sealed
	// like the others because the row must not hold a usable secret in clear.
	WorkerTokenCiphertext *string
	WorkerKeySet          bool

	OCRSource           string
	OCREndpoint         string
	OCRAPIKeyCiphertext *string
	OCRFolderID         string
	OCRModel            string
	OCRKeySet           bool

	VisionSource           string
	VisionBaseURL          string
	VisionAPIKeyCiphertext *string
	VisionModel            string
	VisionKeySet           bool

	// Timeouts in seconds, where 0 means "not set — use the environment value".
	// Storing seconds rather than a duration keeps the column honest: a Go
	// duration string in a text column is a format only this service speaks.
	ExtractTimeoutSeconds int
	WorkerTimeoutSeconds  int
	OCRTimeoutSeconds     int
	VisionTimeoutSeconds  int

	// The escalation gate. Global rather than per form: the quality of a scan
	// comes from the scanner, not from the document being filled in.
	MinAvgConfidence      float64
	MaxLowConfidenceShare float64
	MinWordCount          int
}

// HasAPIKey reports whether a provider key is stored.
func (s *ProviderSettings) HasAPIKey() bool {
	return s != nil && (s.APIKeySet || s.ExtractAPIKeyCiphertext != nil)
}

// ProviderSettingsInput is the writable provider form. APIKey follows the
// embedding, meetings and image convention: nil keeps the stored key, ""
// clears it, any other value replaces it. The tier keys follow it exactly —
// WorkerToken, OCRAPIKey and VisionAPIKey are three separate secrets on three
// separate accounts, and clearing one says nothing about the others.
type ProviderSettingsInput struct {
	ExtractSource  string
	ExtractBaseURL string
	ExtractModel   string
	APIKey         *string

	WorkerSource string
	WorkerURL    string
	WorkerToken  *string

	OCRSource   string
	OCREndpoint string
	OCRAPIKey   *string
	OCRFolderID string
	OCRModel    string

	VisionSource  string
	VisionBaseURL string
	VisionAPIKey  *string
	VisionModel   string

	// Timeouts in seconds. The form's are pointers for the reason the thresholds'
	// are: an absent field and a cleared box are different requests, and a cleared
	// box means "go back to the environment" — the stored column's 0. A form that
	// could not say that would leave an installation permanently overridden by a
	// number somebody typed once.
	ExtractTimeoutSeconds *int
	WorkerTimeoutSeconds  *int
	OCRTimeoutSeconds     *int
	VisionTimeoutSeconds  *int

	// Pointers, so "the administrator left the box alone" and "typed 0" are
	// different requests. A threshold of 0 switches that one check off, and the form
	// has to be able to ask for that rather than silently keep the stored value.
	MinAvgConfidence      *float64
	MaxLowConfidenceShare *float64
	MinWordCount          *int
}

// ProviderTestResult is the outcome of one real short completion. OK=false is a
// provider-side failure and is shown inline in the form rather than becoming a
// 4xx, so the administrator can read what the endpoint answered.
type ProviderTestResult struct {
	OK        bool
	Detail    string
	LatencyMS int64
}

// RecognitionTier is one of the ways a scan gets read, as the settings row says it
// is configured right now. Source is the stored choice, State is what the resolver
// makes of it — an 'own' tier with a blank URL is chosen but unusable, and saying so
// is the difference between a page that lies and one that explains a failed run.
// Note names the environment variables behind an 'env' tier; it is technical text,
// not a sentence, so the client localises the explanation around it.
type RecognitionTier struct {
	Name   string `json:"name"`
	Source string `json:"source"`
	State  string `json:"state"`
	// Configured is State == ready, kept because the run history and the older
	// client read a boolean rather than a three-way state.
	Configured bool   `json:"configured"`
	Note       string `json:"note,omitempty"`
}

// RecognitionConfig is one run's reading chain, fully resolved: what each tier
// points at, what it costs, and the thresholds that decide whether a reading is
// good enough to stop at. The pipeline builds its clients from this and never
// touches the settings row itself, so the row stays the administrator's words and
// this stays the machine's.
type RecognitionConfig struct {
	WorkerSource  string
	WorkerURL     string
	WorkerToken   string
	WorkerTimeout time.Duration

	OCRSource   string
	OCREndpoint string
	OCRAPIKey   string
	OCRFolderID string
	OCRModel    string
	OCRTimeout  time.Duration

	VisionSource  string
	VisionBaseURL string
	VisionAPIKey  string
	VisionModel   string
	VisionTimeout time.Duration

	// ExtractTimeout bounds the model that fills the fields. It sits here rather
	// than in the extraction resolver's own config because the panel edits it
	// alongside the tiers: one form, one place to read what a run will wait for.
	ExtractTimeout time.Duration

	MinAvgConfidence      float64
	MaxLowConfidenceShare float64
	MinWordCount          int
}

// TierOff reports whether an administrator excluded this tier from the chain. An
// off tier is not tried, not reported as unavailable, and named in the failure when
// nothing else could read the file.
func TierOff(source string) bool {
	return source == ProviderSourceOff
}

// ReadingStats is the measurement one tier's answer gives about itself. The
// pipeline computes it from the provider's words — the domain never sees the OCR
// result type, which would point the domain at the HTTP clients that import it.
type ReadingStats struct {
	// AvgConfidence is the mean per-word score, or -1 when the provider reports
	// none at all. Yandex Vision OCR is such a provider, and a vision model
	// returns no boxes whatsoever.
	AvgConfidence float64
	// UnsureShare is the fraction of words scoring under minConfidenceShare.
	UnsureShare float64
	// Words is how many the provider found, which decides whether the shares
	// above mean anything yet.
	Words int
}

// ReadingStatsOf measures one tier's answer. words is how many the tier produced —
// from its boxes where it has them, from its text where it does not — because a
// vision model returns prose without ever returning a score. Negative scores mean
// "this provider does not report confidence" and are left out of both the mean and
// the denominator, so the reading comes back with AvgConfidence -1 rather than as a
// page of zeroes.
func ReadingStatsOf(words int, confidences []float64) ReadingStats {
	stats := ReadingStats{Words: words, AvgConfidence: -1}
	var sum, unsure float64
	scored := 0
	for _, c := range confidences {
		if c < 0 {
			continue
		}
		scored++
		sum += c
		if c < minConfidenceShare {
			unsure++
		}
	}
	if scored == 0 {
		return stats
	}
	stats.AvgConfidence = sum / float64(scored)
	stats.UnsureShare = unsure / float64(scored)
	return stats
}

// Accepts reports whether a reading is good enough to stop the chain at.
//
// A metric the provider did not report is read as unknown, not as bad: escalating
// every Yandex answer because that engine is silent about word scores would pay for
// a second opinion that cannot be compared with the first. An empty reading is the
// opposite case — no words is not "unknown", it is nothing — and a reading that
// found fewer words than min_word_count is too thin to judge either way, so it is
// escalated while a tier remains.
//
// Each of the three numbers is also the switch for its own check: 0 was typed on
// purpose by an administrator who wants this gate off, so it never refuses.
func (r RecognitionConfig) Accepts(stats ReadingStats) bool {
	if stats.Words == 0 {
		return false
	}
	if r.MinWordCount > 0 && stats.Words < r.MinWordCount {
		return false
	}
	if r.MinAvgConfidence > 0 && stats.AvgConfidence >= 0 && stats.AvgConfidence < r.MinAvgConfidence {
		return false
	}
	if r.MaxLowConfidenceShare > 0 && stats.AvgConfidence >= 0 && stats.UnsureShare > r.MaxLowConfidenceShare {
		return false
	}
	return true
}

// ProviderRepository is implemented by the Postgres repository. It is separate
// from Repository on purpose: the document repository is the pipeline's seam,
// faked in a dozen tests, and a settings row has nothing to do with it.
type ProviderRepository interface {
	GetProviderSettings(ctx context.Context) (*ProviderSettings, error)
	SaveProviderSettings(ctx context.Context, s *ProviderSettings) error
}

// ProviderAdmin is what the HTTP layer depends on: the settings tab, its connection
// probes, and the recognition picture the same page edits. RecognitionStatus now
// reads the row rather than only the environment, so it can fail the way any read of
// the database can.
type ProviderAdmin interface {
	Settings(ctx context.Context) (*ProviderSettings, error)
	RecognitionStatus(ctx context.Context) ([]RecognitionTier, error)
	UpdateSettings(ctx context.Context, in ProviderSettingsInput, actorID uuid.UUID) (*ProviderSettings, error)
	TestSettings(ctx context.Context, in ProviderSettingsInput) (*ProviderTestResult, error)
	// TestRecognition asks one tier the question it can answer cheapest: the
	// worker is pinged, the paid tiers read an image this server drew. Never a
	// user's document — a probe that ships a contract to a new endpoint has
	// leaked it before the administrator finishes typing the URL.
	TestRecognition(ctx context.Context, tier string, in ProviderSettingsInput) (*ProviderTestResult, error)
}
