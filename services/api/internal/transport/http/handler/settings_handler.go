package handler

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	settingsdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/settings"
	userdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/user"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// SettingsHandler handles workspace branding endpoints: the public branding
// read and the admin-only logo/favicon/primary-color writes.
type SettingsHandler struct {
	svc       settingsdom.Service
	avatarSvc attachmentdom.AvatarService
	// userRepo names the account that last saved the cost modifiers. Optional:
	// without it the admin form simply shows no "обновил" line.
	userRepo userdom.Repository
	// feedbackReady reports whether the error-report module has a working SMTP
	// configuration. Optional: without it the public branding answer says
	// delivery is not ready, which is also the truthful default.
	feedbackReady func(context.Context) bool
}

// NewSettingsHandler returns a SettingsHandler wired to the provided settings service.
func NewSettingsHandler(svc settingsdom.Service) *SettingsHandler {
	return &SettingsHandler{svc: svc}
}

// WithAvatarService configures logo/favicon URL resolution.
func (h *SettingsHandler) WithAvatarService(svc attachmentdom.AvatarService) *SettingsHandler {
	h.avatarSvc = svc
	return h
}

// WithUserRepo configures the "обновил" name on the cost-display section.
func (h *SettingsHandler) WithUserRepo(repo userdom.Repository) *SettingsHandler {
	h.userRepo = repo
	return h
}

// WithFeedbackReady configures the error-report delivery readiness flag that
// GET /branding publishes as feedback_delivery_ready.
func (h *SettingsHandler) WithFeedbackReady(fn func(context.Context) bool) *SettingsHandler {
	h.feedbackReady = fn
	return h
}

// toBrandingResponse maps ws to a BrandingResponse and, if an AvatarService
// is configured, resolves its image keys into presigned display URLs.
func (h *SettingsHandler) toBrandingResponse(ctx context.Context, ws *settingsdom.WorkspaceSettings) dto.BrandingResponse {
	resp := dto.BrandingResponse{
		BrandName:         ws.BrandName,
		PrimaryColorLight: ws.PrimaryColorLight,
		PrimaryColorDark:  ws.PrimaryColorDark,
		FeedbackEnabled:   ws.FeedbackEnabled,
	}
	if h.feedbackReady != nil {
		resp.FeedbackDeliveryReady = h.feedbackReady(ctx)
	}
	if h.avatarSvc != nil {
		resp.LogoURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ws.LogoKey)
		resp.LogoThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ws.LogoThumbKey)
		resp.FaviconURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ws.FaviconKey)
		resp.FaviconThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, ws.FaviconThumbKey)
	}
	return resp
}

// toImageResponse resolves just the given slot's keys, shaped to match the
// generic AvatarResult contract the frontend's shared avatar-upload client
// expects — see dto.AvatarShapedImageResponse.
func (h *SettingsHandler) toImageResponse(ctx context.Context, ws *settingsdom.WorkspaceSettings, slot settingsdom.ImageSlot) dto.AvatarShapedImageResponse {
	key, thumbKey := ws.LogoKey, ws.LogoThumbKey
	if slot == settingsdom.SlotFavicon {
		key, thumbKey = ws.FaviconKey, ws.FaviconThumbKey
	}
	var resp dto.AvatarShapedImageResponse
	if h.avatarSvc != nil {
		resp.AvatarURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, key)
		resp.AvatarThumbURL, _ = h.avatarSvc.ResolveAvatarURL(ctx, thumbKey)
	}
	return resp
}

// GetBranding handles GET /branding. Public — no auth required, called
// pre-login and on every page load.
func (h *SettingsHandler) GetBranding(w http.ResponseWriter, r *http.Request) {
	ws, err := h.svc.Get(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toBrandingResponse(r.Context(), ws))
}

func (h *SettingsHandler) initiateUpload(w http.ResponseWriter, r *http.Request, slot settingsdom.ImageSlot) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.InitiateUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	session, err := h.svc.InitiateImageUpload(r.Context(), slot, req.FileName, req.ContentType, req.FileSize, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.UploadSessionFromDomain(session))
}

func (h *SettingsHandler) completeUpload(w http.ResponseWriter, r *http.Request, slot settingsdom.ImageSlot) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.CompleteAvatarUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	ws, err := h.svc.CompleteImageUpload(r.Context(), slot, req.FileID, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toImageResponse(r.Context(), ws, slot))
}

func (h *SettingsHandler) deleteImage(w http.ResponseWriter, r *http.Request, slot settingsdom.ImageSlot) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	ws, err := h.svc.RemoveImage(r.Context(), slot, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toImageResponse(r.Context(), ws, slot))
}

// InitiateLogoUpload handles POST /admin/settings/logo/avatar/initiate-upload.
func (h *SettingsHandler) InitiateLogoUpload(w http.ResponseWriter, r *http.Request) {
	h.initiateUpload(w, r, settingsdom.SlotLogo)
}

// CompleteLogoUpload handles POST /admin/settings/logo/avatar/complete-upload.
func (h *SettingsHandler) CompleteLogoUpload(w http.ResponseWriter, r *http.Request) {
	h.completeUpload(w, r, settingsdom.SlotLogo)
}

// DeleteLogo handles DELETE /admin/settings/logo/avatar.
func (h *SettingsHandler) DeleteLogo(w http.ResponseWriter, r *http.Request) {
	h.deleteImage(w, r, settingsdom.SlotLogo)
}

// InitiateFaviconUpload handles POST /admin/settings/favicon/avatar/initiate-upload.
func (h *SettingsHandler) InitiateFaviconUpload(w http.ResponseWriter, r *http.Request) {
	h.initiateUpload(w, r, settingsdom.SlotFavicon)
}

// CompleteFaviconUpload handles POST /admin/settings/favicon/avatar/complete-upload.
func (h *SettingsHandler) CompleteFaviconUpload(w http.ResponseWriter, r *http.Request) {
	h.completeUpload(w, r, settingsdom.SlotFavicon)
}

// DeleteFavicon handles DELETE /admin/settings/favicon/avatar.
func (h *SettingsHandler) DeleteFavicon(w http.ResponseWriter, r *http.Request) {
	h.deleteImage(w, r, settingsdom.SlotFavicon)
}

// UpdateSettings handles PATCH /admin/settings.
func (h *SettingsHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}

	var req dto.UpdateSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	ws, err := h.svc.UpdateSettings(r.Context(), req.BrandName, req.PrimaryColorLight, req.PrimaryColorDark, req.FeedbackEnabled, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, h.toBrandingResponse(r.Context(), ws))
}

// GetCostDisplay handles GET /admin/settings/cost-display. Gated by
// settings.cost:write so only the superadmin form can read the purchase rate.
func (h *SettingsHandler) GetCostDisplay(w http.ResponseWriter, r *http.Request) {
	ws, err := h.svc.Get(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.CostDisplayFromDomain(ws, h.updaterName(r.Context(), ws.UpdatedBy)))
}

// UpdateCostDisplay handles PUT /admin/settings/cost-display.
func (h *SettingsHandler) UpdateCostDisplay(w http.ResponseWriter, r *http.Request) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateCostDisplayRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.CostUSDFactor == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "cost_usd_factor is required"))
		return
	}
	currency := settingsdom.CostCurrency(strings.ToUpper(strings.TrimSpace(req.CostCurrency)))
	ws, err := h.svc.UpdateCostDisplay(r.Context(), currency, *req.CostUSDFactor, req.CostRubPerUSD, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.CostDisplayFromDomain(ws, h.updaterName(r.Context(), ws.UpdatedBy)))
}

// GetAttachmentLimits handles GET /admin/settings/attachment-limits. It needs no
// permission beyond a live session: the chat composer reads the limits to refuse
// a blocked extension or an oversized file before the upload goes out, so the
// user gets an inline message instead of a failed request. The numbers are not a
// secret — anyone can learn them by trying — while writing them is root-equivalent.
func (h *SettingsHandler) GetAttachmentLimits(w http.ResponseWriter, r *http.Request) {
	ws, err := h.svc.Get(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.AttachmentLimitsFromDomain(ws, h.updaterName(r.Context(), ws.UpdatedBy)))
}

// UpdateAttachmentLimits handles PUT /admin/settings/attachment-limits, gated by
// settings.security:write — the same privilege as the rest of the security
// section, because what may be uploaded into a sandbox that runs code is a
// login-and-execution boundary question, not a branding one.
func (h *SettingsHandler) UpdateAttachmentLimits(w http.ResponseWriter, r *http.Request) {
	id, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateAttachmentLimitsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.MaxFileBytes == nil || req.MaxFilesPerTurn == nil || req.MaxTurnBytes == nil ||
		req.PresignedEnabled == nil || req.PresignedMaxFileBytes == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest,
			"max_file_bytes, max_files_per_turn, max_turn_bytes, presigned_enabled and presigned_max_file_bytes are all required"))
		return
	}
	ws, err := h.svc.UpdateAttachmentLimits(r.Context(), settingsdom.AttachmentLimitsInput{
		BlockedExtensions:     req.BlockedExtensions,
		MaxFileBytes:          *req.MaxFileBytes,
		MaxFilesPerTurn:       *req.MaxFilesPerTurn,
		MaxTurnBytes:          *req.MaxTurnBytes,
		PresignedEnabled:      *req.PresignedEnabled,
		PresignedMaxFileBytes: *req.PresignedMaxFileBytes,
	}, id)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.AttachmentLimitsFromDomain(ws, h.updaterName(r.Context(), ws.UpdatedBy)))
}

// updaterName resolves the updated_by uuid to a display name via userRepo.
// Returns nil when userRepo is unconfigured or the account is unreachable.
func (h *SettingsHandler) updaterName(ctx context.Context, updatedBy *uuid.UUID) *string {
	if updatedBy == nil || h.userRepo == nil {
		return nil
	}
	u, err := h.userRepo.FindByID(ctx, *updatedBy)
	if err != nil || u == nil {
		return nil
	}
	name := strings.TrimSpace(u.FullName)
	if name == "" {
		name = strings.TrimSpace(u.Username)
	}
	if name == "" {
		return nil
	}
	return &name
}
