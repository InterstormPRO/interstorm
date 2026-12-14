package dto

import (
	"time"

	"github.com/google/uuid"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// DocautoProviderSettingsResponse is the admin document-block provider form: the
// model that fills the fields, and the three tiers that read a scan.
//
// No secret is ever returned. Each section carries a *_set flag instead, which is what
// lets the page say "a key is stored" without the browser holding a copy of it, and
// what makes the difference between "leave the key alone" (omit the field) and "erase
// it" (send "") readable on the way back in.
type DocautoProviderSettingsResponse struct {
	ExtractSource  string `json:"extract_source"`
	ExtractBaseURL string `json:"extract_base_url"`
	ExtractModel   string `json:"extract_model"`
	HasAPIKey      bool   `json:"has_api_key"`
	// ExtractTimeoutSeconds is 0 when the installation keeps
	// DOCAUTO_LLM_TIMEOUT, which is what an untouched row means.
	ExtractTimeoutSeconds int                       `json:"extract_timeout_seconds"`
	Recognition           DocautoRecognitionSection `json:"recognition"`
	UpdatedAt             time.Time                 `json:"updated_at"`
	UpdatedBy             *uuid.UUID                `json:"updated_by,omitempty"`
}

// DocautoRecognitionSection is the first layer as the row describes it: the three
// tiers' stored settings, and the state the resolver makes of them. Tiers is the
// picture a run will act on; the per-tier sections below are the form that produces it.
type DocautoRecognitionSection struct {
	Tiers      []DocautoRecognitionTierResponse `json:"tiers"`
	Worker     DocautoWorkerTierResponse        `json:"worker"`
	OCR        DocautoOCRTierResponse           `json:"ocr"`
	Vision     DocautoVisionTierResponse        `json:"vision"`
	Escalation DocautoEscalationResponse        `json:"escalation"`
}

// DocautoRecognitionTierResponse is one recognition tier's state. Source is the
// administrator's choice, State is whether that choice is usable, and the two are
// reported apart on purpose: "own" with an empty URL was chosen and does not work,
// which is a different sentence to read than "off".
//
// Note names the environment variables behind an 'env' tier; it is technical text, not
// a sentence, so the client localises the explanation around it.
type DocautoRecognitionTierResponse struct {
	Name       string `json:"name"`
	Source     string `json:"source"`
	State      string `json:"state"`
	Configured bool   `json:"configured"`
	Note       string `json:"note,omitempty"`
}

type DocautoWorkerTierResponse struct {
	Source string `json:"source"`
	URL    string `json:"url"`
	// TokenSet reports a stored worker secret. The worker's token authenticates the
	// API to a container on the same network, but it is a secret in a row that leaves
	// the database, so it is sealed and hidden like the other two.
	TokenSet       bool `json:"token_set"`
	TimeoutSeconds int  `json:"timeout_seconds"`
}

type DocautoOCRTierResponse struct {
	Source         string `json:"source"`
	Endpoint       string `json:"endpoint"`
	APIKeySet      bool   `json:"api_key_set"`
	FolderID       string `json:"folder_id"`
	Model          string `json:"model"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

type DocautoVisionTierResponse struct {
	Source string `json:"source"`
	// BaseURL is empty for the 'extraction' source, which borrows the extraction
	// provider's URL and key and differs only in the model name.
	BaseURL        string `json:"base_url"`
	APIKeySet      bool   `json:"api_key_set"`
	Model          string `json:"model"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// DocautoEscalationResponse is the quality gate. Three numbers, each with a meaning the
// page spells out: 0 switches that one check off rather than clearing the setting.
type DocautoEscalationResponse struct {
	MinAvgConfidence      float64 `json:"min_avg_confidence"`
	MaxLowConfidenceShare float64 `json:"max_low_confidence_share"`
	MinWordCount          int     `json:"min_word_count"`
}

func DocautoProviderSettingsFromEntity(s *docautodom.ProviderSettings, tiers []docautodom.RecognitionTier) DocautoProviderSettingsResponse {
	if s == nil {
		s = &docautodom.ProviderSettings{}
	}
	out := DocautoProviderSettingsResponse{
		ExtractSource:         s.ExtractSource,
		ExtractBaseURL:        s.ExtractBaseURL,
		ExtractModel:          s.ExtractModel,
		HasAPIKey:             s.HasAPIKey(),
		ExtractTimeoutSeconds: s.ExtractTimeoutSeconds,
		UpdatedAt:             s.UpdatedAt,
		UpdatedBy:             s.UpdatedBy,
	}
	out.Recognition.Tiers = make([]DocautoRecognitionTierResponse, 0, len(tiers))
	for _, t := range tiers {
		out.Recognition.Tiers = append(out.Recognition.Tiers, DocautoRecognitionTierResponse{
			Name:       t.Name,
			Source:     t.Source,
			State:      t.State,
			Configured: t.Configured,
			Note:       t.Note,
		})
	}
	out.Recognition.Worker = DocautoWorkerTierResponse{
		Source:         s.WorkerSource,
		URL:            s.WorkerURL,
		TokenSet:       s.WorkerKeySet,
		TimeoutSeconds: s.WorkerTimeoutSeconds,
	}
	out.Recognition.OCR = DocautoOCRTierResponse{
		Source:         s.OCRSource,
		Endpoint:       s.OCREndpoint,
		APIKeySet:      s.OCRKeySet,
		FolderID:       s.OCRFolderID,
		Model:          s.OCRModel,
		TimeoutSeconds: s.OCRTimeoutSeconds,
	}
	out.Recognition.Vision = DocautoVisionTierResponse{
		Source:         s.VisionSource,
		BaseURL:        s.VisionBaseURL,
		APIKeySet:      s.VisionKeySet,
		Model:          s.VisionModel,
		TimeoutSeconds: s.VisionTimeoutSeconds,
	}
	out.Recognition.Escalation = DocautoEscalationResponse{
		MinAvgConfidence:      s.MinAvgConfidence,
		MaxLowConfidenceShare: s.MaxLowConfidenceShare,
		MinWordCount:          s.MinWordCount,
	}
	return out
}

// UpdateDocautoProviderSettingsRequest saves the whole form, both layers. An omitted
// secret keeps the stored one, "" clears it — per tier, so erasing the OCR key says
// nothing about the worker's or the vision model's.
type UpdateDocautoProviderSettingsRequest struct {
	ExtractSource         string                    `json:"extract_source"`
	ExtractBaseURL        string                    `json:"extract_base_url"`
	ExtractModel          string                    `json:"extract_model"`
	APIKey                *string                   `json:"api_key"`
	ExtractTimeoutSeconds *int                      `json:"extract_timeout_seconds"`
	Recognition           DocautoRecognitionRequest `json:"recognition"`
}

// DocautoRecognitionRequest is the writable half of the first layer. Every field is
// optional in the domain's sense: an absent timeout or threshold keeps the stored one,
// while a carried 0 is a request (back to the environment, or the check switched off).
type DocautoRecognitionRequest struct {
	Worker     DocautoWorkerTierRequest `json:"worker"`
	OCR        DocautoOCRTierRequest    `json:"ocr"`
	Vision     DocautoVisionTierRequest `json:"vision"`
	Escalation DocautoEscalationRequest `json:"escalation"`
}

type DocautoWorkerTierRequest struct {
	Source         string  `json:"source"`
	URL            string  `json:"url"`
	Token          *string `json:"token"`
	TimeoutSeconds *int    `json:"timeout_seconds"`
}

type DocautoOCRTierRequest struct {
	Source         string  `json:"source"`
	Endpoint       string  `json:"endpoint"`
	APIKey         *string `json:"api_key"`
	FolderID       string  `json:"folder_id"`
	Model          string  `json:"model"`
	TimeoutSeconds *int    `json:"timeout_seconds"`
}

type DocautoVisionTierRequest struct {
	Source         string  `json:"source"`
	BaseURL        string  `json:"base_url"`
	APIKey         *string `json:"api_key"`
	Model          string  `json:"model"`
	TimeoutSeconds *int    `json:"timeout_seconds"`
}

type DocautoEscalationRequest struct {
	MinAvgConfidence      *float64 `json:"min_avg_confidence"`
	MaxLowConfidenceShare *float64 `json:"max_low_confidence_share"`
	MinWordCount          *int     `json:"min_word_count"`
}

func (r UpdateDocautoProviderSettingsRequest) ToInput() docautodom.ProviderSettingsInput {
	in := docautodom.ProviderSettingsInput{
		ExtractSource:         r.ExtractSource,
		ExtractBaseURL:        r.ExtractBaseURL,
		ExtractModel:          r.ExtractModel,
		APIKey:                r.APIKey,
		ExtractTimeoutSeconds: r.ExtractTimeoutSeconds,
	}
	in.WorkerSource = r.Recognition.Worker.Source
	in.WorkerURL = r.Recognition.Worker.URL
	in.WorkerToken = r.Recognition.Worker.Token
	in.WorkerTimeoutSeconds = r.Recognition.Worker.TimeoutSeconds
	in.OCRSource = r.Recognition.OCR.Source
	in.OCREndpoint = r.Recognition.OCR.Endpoint
	in.OCRAPIKey = r.Recognition.OCR.APIKey
	in.OCRFolderID = r.Recognition.OCR.FolderID
	in.OCRModel = r.Recognition.OCR.Model
	in.OCRTimeoutSeconds = r.Recognition.OCR.TimeoutSeconds
	in.VisionSource = r.Recognition.Vision.Source
	in.VisionBaseURL = r.Recognition.Vision.BaseURL
	in.VisionAPIKey = r.Recognition.Vision.APIKey
	in.VisionModel = r.Recognition.Vision.Model
	in.VisionTimeoutSeconds = r.Recognition.Vision.TimeoutSeconds
	in.MinAvgConfidence = r.Recognition.Escalation.MinAvgConfidence
	in.MaxLowConfidenceShare = r.Recognition.Escalation.MaxLowConfidenceShare
	in.MinWordCount = r.Recognition.Escalation.MinWordCount
	return in
}

// TestDocautoRecognitionRequest names the tier to probe and carries the form it should
// answer about. The whole form travels because an administrator presses "Test" while
// typing: the probe has to speak about the URL on the screen, not about the row that
// was saved before it.
type TestDocautoRecognitionRequest struct {
	Tier string `json:"tier"`
	UpdateDocautoProviderSettingsRequest
}

// DocautoProviderTestResponse is one connection probe. Both probes share it: the
// extraction one runs a short completion, a recognition one pings the worker or reads
// an image this server drew.
type DocautoProviderTestResponse struct {
	OK        bool   `json:"ok"`
	Detail    string `json:"detail"`
	LatencyMS int64  `json:"latency_ms"`
}

func DocautoProviderTestFromEntity(r *docautodom.ProviderTestResult) DocautoProviderTestResponse {
	if r == nil {
		return DocautoProviderTestResponse{Detail: "no probe was run"}
	}
	return DocautoProviderTestResponse{OK: r.OK, Detail: r.Detail, LatencyMS: r.LatencyMS}
}
