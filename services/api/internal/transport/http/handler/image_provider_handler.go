package handler

import (
	"errors"
	"net/http"

	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// ImageProviderHandler serves the admin image generation provider tab and its
// connection probe. Every route is gated by settings:write in the router,
// exactly like the embedding and meeting providers: the base URL is
// administrator-supplied, so only a root-equivalent instance permission may
// point it anywhere.
type ImageProviderHandler struct {
	svc imagegendom.Service
}

// NewImageProviderHandler returns the handler over the image provider service.
func NewImageProviderHandler(svc imagegendom.Service) *ImageProviderHandler {
	return &ImageProviderHandler{svc: svc}
}

// GetSettings handles GET /admin/settings/image-provider.
func (h *ImageProviderHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	stored, err := h.svc.Settings(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ImageProviderSettingsFromEntity(stored))
}

// UpdateSettings handles PUT /admin/settings/image-provider.
func (h *ImageProviderHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateImageProviderSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	stored, err := h.svc.UpdateSettings(r.Context(), req.ToInput(), accountID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ImageProviderSettingsFromEntity(stored))
}

// TestSettings handles POST /admin/settings/image-provider/test.
//
// A provider refusal is reported as 200 {ok: false, detail}: the form shows
// the diagnostic inline. A malformed form (bad URL shape, no model) stays a
// 400 through the presenter.
func (h *ImageProviderHandler) TestSettings(w http.ResponseWriter, r *http.Request) {
	var req dto.UpdateImageProviderSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.TestSettings(r.Context(), req.ToInput())
	if err != nil {
		if isImageProviderValidationError(err) {
			presenter.Error(w, r, err)
			return
		}
		presenter.OK(w, r, dto.ImageProviderTestResponse{OK: false, Detail: err.Error()})
		return
	}
	presenter.OK(w, r, dto.ImageProviderTestFromEntity(result))
}

// isImageProviderValidationError reports whether err is a rejected form rather
// than a provider-side failure.
func isImageProviderValidationError(err error) bool {
	return errors.Is(err, imagegendom.ErrInvalidSettings) || errors.Is(err, imagegendom.ErrEncryptionUnavailable)
}
