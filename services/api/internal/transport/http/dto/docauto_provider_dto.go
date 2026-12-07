package dto

import (
	"time"

	"github.com/google/uuid"

	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
)

// DocautoProviderSettingsResponse is the admin document-block provider form. The
// stored key is never returned: has_api_key tells the form one is there.
// Recognition is the read-only picture of the first layer (how a scan gets read
// at all), which this release can report but not configure.
type DocautoProviderSettingsResponse struct {
	ExtractSource  string                           `json:"extract_source"`
	ExtractBaseURL string                           `json:"extract_base_url"`
	ExtractModel   string                           `json:"extract_model"`
	HasAPIKey      bool                             `json:"has_api_key"`
	UpdatedAt      time.Time                        `json:"updated_at"`
	UpdatedBy      *uuid.UUID                       `json:"updated_by,omitempty"`
	Recognition    []DocautoRecognitionTierResponse `json:"recognition"`
}

// DocautoRecognitionTierResponse is one recognition tier's status. Note names the
// environment variables that switch it on; it is technical text, not a sentence,
// so the client localises the explanation around it.
type DocautoRecognitionTierResponse struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
	Note       string `json:"note,omitempty"`
}

func DocautoProviderSettingsFromEntity(s *docautodom.ProviderSettings, tiers []docautodom.RecognitionTier) DocautoProviderSettingsResponse {
	out := DocautoProviderSettingsResponse{
		ExtractSource:  s.ExtractSource,
		ExtractBaseURL: s.ExtractBaseURL,
		ExtractModel:   s.ExtractModel,
		HasAPIKey:      s.HasAPIKey(),
		UpdatedAt:      s.UpdatedAt,
		UpdatedBy:      s.UpdatedBy,
		Recognition:    make([]DocautoRecognitionTierResponse, 0, len(tiers)),
	}
	for _, t := range tiers {
		out.Recognition = append(out.Recognition, DocautoRecognitionTierResponse{
			Name:       t.Name,
			Configured: t.Configured,
			Note:       t.Note,
		})
	}
	return out
}

// UpdateDocautoProviderSettingsRequest saves the whole form. An omitted api_key
// keeps the stored one, "" clears it.
type UpdateDocautoProviderSettingsRequest struct {
	ExtractSource  string  `json:"extract_source"`
	ExtractBaseURL string  `json:"extract_base_url"`
	ExtractModel   string  `json:"extract_model"`
	APIKey         *string `json:"api_key"`
}

func (r UpdateDocautoProviderSettingsRequest) ToInput() docautodom.ProviderSettingsInput {
	return docautodom.ProviderSettingsInput{
		ExtractSource:  r.ExtractSource,
		ExtractBaseURL: r.ExtractBaseURL,
		ExtractModel:   r.ExtractModel,
		APIKey:         r.APIKey,
	}
}

// DocautoProviderTestResponse is one connection probe.
type DocautoProviderTestResponse struct {
	OK        bool   `json:"ok"`
	Detail    string `json:"detail"`
	LatencyMS int64  `json:"latency_ms"`
}

func DocautoProviderTestFromEntity(r *docautodom.ProviderTestResult) DocautoProviderTestResponse {
	return DocautoProviderTestResponse{OK: r.OK, Detail: r.Detail, LatencyMS: r.LatencyMS}
}
