package dto

import (
	"time"

	settingsdom "github.com/Paca-AI/api/internal/domain/settings"
)

// BrandingResponse is the body for GET /branding (public) and reflects the
// current instance-wide logo, favicon, brand name, and primary colors. URL
// fields are presigned GET URLs resolved from the stored object-storage
// keys, nil when that slot has no image uploaded.
type BrandingResponse struct {
	LogoURL           *string `json:"logo_url,omitempty"`
	LogoThumbURL      *string `json:"logo_thumb_url,omitempty"`
	FaviconURL        *string `json:"favicon_url,omitempty"`
	FaviconThumbURL   *string `json:"favicon_thumb_url,omitempty"`
	BrandName         *string `json:"brand_name,omitempty"`
	PrimaryColorLight *string `json:"primary_color_light,omitempty"`
	PrimaryColorDark  *string `json:"primary_color_dark,omitempty"`
	// FeedbackEnabled gates the in-app feedback entry points.
	FeedbackEnabled bool `json:"feedback_enabled"`
}

// UpdateSettingsRequest is the body for PATCH /admin/settings. A nil or
// empty value clears that field's override.
type UpdateSettingsRequest struct {
	BrandName         *string `json:"brand_name"`
	PrimaryColorLight *string `json:"primary_color_light"`
	PrimaryColorDark  *string `json:"primary_color_dark"`
	// FeedbackEnabled is optional: omitted (null) leaves the setting unchanged.
	FeedbackEnabled *bool `json:"feedback_enabled"`
}

// CostDisplayResponse is the body of GET and PUT
// /admin/settings/cost-display — the superadmin's cost modifiers, which are
// deliberately NOT part of the public BrandingResponse: the purchase rate is
// the company's own number and /branding answers without any authentication.
// UpdatedByName resolves the acting account for the form's "обновил" line,
// nil when nobody is recorded or the account is gone.
type CostDisplayResponse struct {
	CostCurrency  string  `json:"cost_currency"`
	CostUSDFactor float64 `json:"cost_usd_factor"`
	// CostRubPerUSD is null until the admin supplies one, which is what keeps
	// the RUB choice refused on the way in.
	CostRubPerUSD *float64  `json:"cost_rub_per_usd"`
	UpdatedAt     time.Time `json:"updated_at"`
	UpdatedByName *string   `json:"updated_by_name,omitempty"`
}

// CostDisplayFromDomain maps the settings row to its admin-facing view.
func CostDisplayFromDomain(ws *settingsdom.WorkspaceSettings, updatedByName *string) CostDisplayResponse {
	return CostDisplayResponse{
		CostCurrency:  string(ws.CostCurrency),
		CostUSDFactor: ws.CostUSDFactor,
		CostRubPerUSD: ws.CostRubPerUSD,
		UpdatedAt:     ws.UpdatedAt,
		UpdatedByName: updatedByName,
	}
}

// UpdateCostDisplayRequest is the body for PUT /admin/settings/cost-display.
// The whole section is sent every time (this API's PUT shape): the three
// fields are the new state, so clearing cost_rub_per_usd means writing null
// while the currency stays USD.
type UpdateCostDisplayRequest struct {
	CostCurrency  string   `json:"cost_currency"`
	CostUSDFactor *float64 `json:"cost_usd_factor"`
	CostRubPerUSD *float64 `json:"cost_rub_per_usd"`
}

// AvatarShapedImageResponse is the response body for the logo/favicon
// initiate/complete/delete endpoints. It's deliberately shaped as
// {avatar_url, avatar_thumb_url} — the same generic shape every other
// avatar-bearing resource's complete/delete endpoint embeds — rather than
// {logo_url, ...}/{favicon_url, ...}, so the frontend can drive uploads for
// both slots through its existing generic avatar-upload client and
// <AvatarUpload> component unchanged. BrandingResponse (above) is the
// clearer shape used everywhere the app actually consumes branding.
type AvatarShapedImageResponse struct {
	AvatarURL      *string `json:"avatar_url,omitempty"`
	AvatarThumbURL *string `json:"avatar_thumb_url,omitempty"`
}
