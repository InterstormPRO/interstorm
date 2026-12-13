package dto

import (
	"time"

	"github.com/google/uuid"

	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
)

// ImageProviderSettingsResponse is the admin image-provider form. The stored
// key is never returned: APIKeySet tells the form to keep it.
type ImageProviderSettingsResponse struct {
	BaseURL     string     `json:"base_url"`
	Model       string     `json:"model"`
	DefaultSize string     `json:"default_size"`
	APIKeySet   bool       `json:"api_key_set"`
	UpdatedAt   time.Time  `json:"updated_at"`
	UpdatedBy   *uuid.UUID `json:"updated_by,omitempty"`
}

func ImageProviderSettingsFromEntity(s *imagegendom.Settings) ImageProviderSettingsResponse {
	return ImageProviderSettingsResponse{
		BaseURL:     s.BaseURL,
		Model:       s.Model,
		DefaultSize: s.DefaultSize,
		APIKeySet:   s.HasAPIKey(),
		UpdatedAt:   s.UpdatedAt,
		UpdatedBy:   s.UpdatedBy,
	}
}

// UpdateImageProviderSettingsRequest saves the whole form. An omitted api_key
// keeps the stored one, "" clears it.
type UpdateImageProviderSettingsRequest struct {
	BaseURL     string  `json:"base_url"`
	Model       string  `json:"model"`
	DefaultSize string  `json:"default_size"`
	APIKey      *string `json:"api_key"`
}

func (r UpdateImageProviderSettingsRequest) ToInput() imagegendom.SettingsInput {
	return imagegendom.SettingsInput{
		BaseURL:     r.BaseURL,
		Model:       r.Model,
		DefaultSize: r.DefaultSize,
		APIKey:      r.APIKey,
	}
}

type ImageProviderTestResponse struct {
	OK        bool   `json:"ok"`
	Detail    string `json:"detail"`
	LatencyMS int64  `json:"latency_ms"`
}

func ImageProviderTestFromEntity(r *imagegendom.TestResult) ImageProviderTestResponse {
	return ImageProviderTestResponse{OK: r.OK, Detail: r.Detail, LatencyMS: r.LatencyMS}
}

// GenerateConversationImageRequest is the agent's one-image request. Size is
// optional: it defaults to the provider's configured size.
type GenerateConversationImageRequest struct {
	Prompt   string `json:"prompt"`
	Size     string `json:"size"`
	FileName string `json:"file_name"`
}

// GenerateConversationImageResponse returns the stored conversation
// attachment so the caller can report the file name and id; the thread card
// itself comes from the runner's attachment event, exactly as for any other
// artifact.
type GenerateConversationImageResponse struct {
	Attachment ConversationAttachmentResponse `json:"attachment"`
	Model      string                         `json:"model"`
	Size       string                         `json:"size"`
}
