package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	settingsdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/settings"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
)

// ---------------------------------------------------------------------------
// Minimal fake settings service
// ---------------------------------------------------------------------------

type fakeSettingsSvc struct {
	ws              *settingsdom.WorkspaceSettings
	updateColorsErr error
	// costErr makes the service reject a cost-display write the way the real
	// validation does, so the handler's error mapping is covered.
	costErr error

	// The cost-display PUT the handler forwarded, verbatim.
	lastCostCurrency  settingsdom.CostCurrency
	lastCostFactor    float64
	lastCostRub       *float64
	lastCostUpdatedBy uuid.UUID

	// lastCompleteUpdatedBy/lastRemoveUpdatedBy record the updatedBy the
	// handler passed through, so tests can assert the acting user's ID
	// actually reaches the service rather than being silently dropped.
	lastCompleteUpdatedBy uuid.UUID
	lastRemoveUpdatedBy   uuid.UUID

	// attachmentErr makes the service reject an attachment-limit write the way
	// the real validation does, so the handler's error mapping is covered.
	attachmentErr error

	// The attachment-limit PUT the handler forwarded, verbatim.
	lastAttachmentBlocked        []string
	lastAttachmentFileBytes      int64
	lastAttachmentFiles          int
	lastAttachmentTurnBytes      int64
	lastAttachmentPresigned      bool
	lastAttachmentPresignedBytes int64
	lastAttachmentUpdatedBy      uuid.UUID
}

func (f *fakeSettingsSvc) Get(context.Context) (*settingsdom.WorkspaceSettings, error) {
	if f.ws != nil {
		return f.ws, nil
	}
	return &settingsdom.WorkspaceSettings{}, nil
}

func (f *fakeSettingsSvc) InitiateImageUpload(context.Context, settingsdom.ImageSlot, string, string, int64, uuid.UUID) (*attachmentdom.UploadSession, error) {
	return &attachmentdom.UploadSession{FileID: uuid.New(), UploadURL: "https://fake/upload"}, nil
}

func (f *fakeSettingsSvc) CompleteImageUpload(_ context.Context, _ settingsdom.ImageSlot, _ uuid.UUID, updatedBy uuid.UUID) (*settingsdom.WorkspaceSettings, error) {
	f.lastCompleteUpdatedBy = updatedBy
	return &settingsdom.WorkspaceSettings{}, nil
}

func (f *fakeSettingsSvc) RemoveImage(_ context.Context, _ settingsdom.ImageSlot, updatedBy uuid.UUID) (*settingsdom.WorkspaceSettings, error) {
	f.lastRemoveUpdatedBy = updatedBy
	return &settingsdom.WorkspaceSettings{}, nil
}

func (f *fakeSettingsSvc) UpdateSettings(_ context.Context, brandName, light, dark *string, feedbackEnabled *bool, _ uuid.UUID) (*settingsdom.WorkspaceSettings, error) {
	if f.updateColorsErr != nil {
		return nil, f.updateColorsErr
	}
	return &settingsdom.WorkspaceSettings{BrandName: brandName, PrimaryColorLight: light, PrimaryColorDark: dark, FeedbackEnabled: feedbackEnabled == nil || *feedbackEnabled}, nil
}

func (f *fakeSettingsSvc) UpdateCostDisplay(_ context.Context, currency settingsdom.CostCurrency, factor float64, rub *float64, updatedBy uuid.UUID) (*settingsdom.WorkspaceSettings, error) {
	if f.costErr != nil {
		return nil, f.costErr
	}
	f.lastCostCurrency, f.lastCostFactor, f.lastCostRub = currency, factor, rub
	f.lastCostUpdatedBy = updatedBy
	return &settingsdom.WorkspaceSettings{CostCurrency: currency, CostUSDFactor: factor, CostRubPerUSD: rub}, nil
}

func (f *fakeSettingsSvc) UpdateAttachmentLimits(_ context.Context, in settingsdom.AttachmentLimitsInput, updatedBy uuid.UUID) (*settingsdom.WorkspaceSettings, error) {
	if f.attachmentErr != nil {
		return nil, f.attachmentErr
	}
	f.lastAttachmentBlocked, f.lastAttachmentFileBytes = in.BlockedExtensions, in.MaxFileBytes
	f.lastAttachmentFiles, f.lastAttachmentTurnBytes = in.MaxFilesPerTurn, in.MaxTurnBytes
	f.lastAttachmentPresigned, f.lastAttachmentPresignedBytes = in.PresignedEnabled, in.PresignedMaxFileBytes
	f.lastAttachmentUpdatedBy = updatedBy
	return &settingsdom.WorkspaceSettings{
		AttachmentBlockedExtensions:     in.BlockedExtensions,
		AttachmentMaxFileBytes:          in.MaxFileBytes,
		AttachmentMaxFilesPerTurn:       in.MaxFilesPerTurn,
		AttachmentMaxTurnBytes:          in.MaxTurnBytes,
		AttachmentPresignedEnabled:      in.PresignedEnabled,
		AttachmentPresignedMaxFileBytes: in.PresignedMaxFileBytes,
	}, nil
}

var _ settingsdom.Service = (*fakeSettingsSvc)(nil)

// ---------------------------------------------------------------------------
// Router helper
// ---------------------------------------------------------------------------

// newSettingsRouter mounts GetBranding unauthenticated (as router.go does,
// under the public /v1 routes) and the admin write endpoints behind
// injectAuthClaimsMiddleware (reused from attachment_handler_test.go) only
// when authed is true — mirroring how router.go always gates them with
// httpmw.Authn + RequireActions(settings:write), never reachable
// unauthenticated in the real app.
func newSettingsRouter(svc settingsdom.Service, authed bool) chi.Router {
	h := handler.NewSettingsHandler(svc)
	r := chi.NewRouter()
	r.Get("/branding", h.GetBranding)

	r.Route("/admin/settings", func(r chi.Router) {
		if authed {
			r.Use(injectAuthClaimsMiddleware(uuid.New().String()))
		}
		r.Patch("/", h.UpdateSettings)
		r.Post("/logo/avatar/initiate-upload", h.InitiateLogoUpload)
		r.Post("/logo/avatar/complete-upload", h.CompleteLogoUpload)
		r.Delete("/logo/avatar", h.DeleteLogo)
		r.Post("/favicon/avatar/initiate-upload", h.InitiateFaviconUpload)
		r.Post("/favicon/avatar/complete-upload", h.CompleteFaviconUpload)
		r.Delete("/favicon/avatar", h.DeleteFavicon)
		r.Get("/cost-display", h.GetCostDisplay)
		r.Put("/cost-display", h.UpdateCostDisplay)
		r.Get("/attachment-limits", h.GetAttachmentLimits)
		r.Put("/attachment-limits", h.UpdateAttachmentLimits)
	})
	return r
}

func doSettingsRequest(t *testing.T, r chi.Router, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf *bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewBuffer(b)
	} else {
		buf = bytes.NewBuffer(nil)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// ---------------------------------------------------------------------------
// GetBranding — public
// ---------------------------------------------------------------------------

func TestGetBranding_NoAuthRequired_ReturnsOK(t *testing.T) {
	light := "#5a9e1c"
	r := newSettingsRouter(&fakeSettingsSvc{ws: &settingsdom.WorkspaceSettings{PrimaryColorLight: &light}}, false)

	w := doSettingsRequest(t, r, http.MethodGet, "/branding", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for public branding read, got %d: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte(light)) {
		t.Errorf("expected response to contain primary color %q, got %s", light, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// UpdateSettings
// ---------------------------------------------------------------------------

func TestUpdateSettings_NoAuth_Returns401(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{}, false)

	w := doSettingsRequest(t, r, http.MethodPatch, "/admin/settings/", map[string]any{"primary_color_light": "#5a9e1c"})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without claims, got %d: %s", w.Code, w.Body.String())
	}
}

func TestUpdateSettings_InvalidHex_Returns400(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{updateColorsErr: settingsdom.ErrInvalidColor}, true)

	w := doSettingsRequest(t, r, http.MethodPatch, "/admin/settings/", map[string]any{"primary_color_light": "not-a-color"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid color, got %d: %s", w.Code, w.Body.String())
	}
}

func TestUpdateSettings_Valid_ReturnsOK(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{}, true)

	w := doSettingsRequest(t, r, http.MethodPatch, "/admin/settings/", map[string]any{
		"primary_color_light": "#5a9e1c",
		"primary_color_dark":  "#9ed957",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestUpdateSettings_BrandName_ReturnsOK(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{}, true)

	w := doSettingsRequest(t, r, http.MethodPatch, "/admin/settings/", map[string]any{
		"brand_name": "My Workspace",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("My Workspace")) {
		t.Errorf("expected response to contain brand_name, got %s", w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// Logo/favicon upload — auth + body validation
// ---------------------------------------------------------------------------

func TestInitiateLogoUpload_NoAuth_Returns401(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{}, false)

	w := doSettingsRequest(t, r, http.MethodPost, "/admin/settings/logo/avatar/initiate-upload",
		map[string]any{"file_name": "logo.png", "content_type": "image/png", "file_size": 1024})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without claims, got %d: %s", w.Code, w.Body.String())
	}
}

// SettingsHandler doesn't re-validate InitiateUploadRequest/
// CompleteAvatarUploadRequest fields itself (matching UserHandler's avatar
// endpoints, not AttachmentHandler's, which does inline-validate) — a blank
// file_name or absent file_id decodes fine and is left to the real
// attachment service to reject. What BindJSON does reject is a body that
// fails to decode at all, e.g. a non-UUID file_id.
func TestCompleteLogoUpload_MalformedFileID_Returns400(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{}, true)

	w := doSettingsRequest(t, r, http.MethodPost, "/admin/settings/logo/avatar/complete-upload",
		map[string]any{"file_id": "not-a-uuid"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed file_id, got %d: %s", w.Code, w.Body.String())
	}
}

func TestInitiateFaviconUpload_ValidBody_Returns201(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{}, true)

	w := doSettingsRequest(t, r, http.MethodPost, "/admin/settings/favicon/avatar/initiate-upload",
		map[string]any{"file_name": "favicon.png", "content_type": "image/png", "file_size": 1024})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
}

func TestDeleteFavicon_Authed_ReturnsOK(t *testing.T) {
	r := newSettingsRouter(&fakeSettingsSvc{}, true)

	w := doSettingsRequest(t, r, http.MethodDelete, "/admin/settings/favicon/avatar", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// newSettingsRouterWithSubject is like newSettingsRouter(svc, true) but lets
// the test control the injected claims subject, so it can assert the
// service received that exact user ID as updatedBy.
func newSettingsRouterWithSubject(svc settingsdom.Service, sub string) chi.Router {
	h := handler.NewSettingsHandler(svc)
	r := chi.NewRouter()
	r.Route("/admin/settings", func(r chi.Router) {
		r.Use(injectAuthClaimsMiddleware(sub))
		r.Post("/logo/avatar/complete-upload", h.CompleteLogoUpload)
		r.Delete("/favicon/avatar", h.DeleteFavicon)
		r.Put("/cost-display", h.UpdateCostDisplay)
		r.Put("/attachment-limits", h.UpdateAttachmentLimits)
	})
	return r
}

// TestCompleteLogoUpload_PassesActingUserIDToService guards against the bug
// flagged in review: the handler extracted the acting user ID but never
// forwarded it to CompleteImageUpload, so uploaded logos/favicons never
// recorded who uploaded them (UpdatedBy stayed nil/stale).
func TestCompleteLogoUpload_PassesActingUserIDToService(t *testing.T) {
	svc := &fakeSettingsSvc{}
	userID := uuid.New()
	r := newSettingsRouterWithSubject(svc, userID.String())

	w := doSettingsRequest(t, r, http.MethodPost, "/admin/settings/logo/avatar/complete-upload",
		map[string]any{"file_id": uuid.New().String()})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastCompleteUpdatedBy != userID {
		t.Errorf("expected CompleteImageUpload to receive acting user %s, got %s", userID, svc.lastCompleteUpdatedBy)
	}
}

// TestDeleteFavicon_PassesActingUserIDToService is RemoveImage's counterpart
// to TestCompleteLogoUpload_PassesActingUserIDToService above.
func TestDeleteFavicon_PassesActingUserIDToService(t *testing.T) {
	svc := &fakeSettingsSvc{}
	userID := uuid.New()
	r := newSettingsRouterWithSubject(svc, userID.String())

	w := doSettingsRequest(t, r, http.MethodDelete, "/admin/settings/favicon/avatar", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastRemoveUpdatedBy != userID {
		t.Errorf("expected RemoveImage to receive acting user %s, got %s", userID, svc.lastRemoveUpdatedBy)
	}
}

// ---------------------------------------------------------------------------
// Cost display — the superadmin's modifiers
// ---------------------------------------------------------------------------

// TestGetCostDisplay_ReturnsSavedModifiers pins the shape the admin form reads:
// both numbers and the currency, so reopening the section shows what is in
// force rather than the defaults.
func TestGetCostDisplay_ReturnsSavedModifiers(t *testing.T) {
	rate := 90.5
	svc := &fakeSettingsSvc{ws: &settingsdom.WorkspaceSettings{
		CostCurrency:  settingsdom.CostCurrencyRUB,
		CostUSDFactor: 1.25,
		CostRubPerUSD: &rate,
	}}
	r := newSettingsRouter(svc, true)

	w := doSettingsRequest(t, r, http.MethodGet, "/admin/settings/cost-display", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var envelope struct {
		Data dto.CostDisplayResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("unmarshal response: %v (%s)", err, w.Body.String())
	}
	resp := envelope.Data
	if resp.CostCurrency != "RUB" || resp.CostUSDFactor != 1.25 {
		t.Errorf("expected RUB/1.25 back, got %q/%g", resp.CostCurrency, resp.CostUSDFactor)
	}
	if resp.CostRubPerUSD == nil || *resp.CostRubPerUSD != rate {
		t.Errorf("expected rate %v back, got %v", rate, resp.CostRubPerUSD)
	}
	// No user repo is wired in this router, so the name stays absent instead of
	// the handler inventing one.
	if resp.UpdatedByName != nil {
		t.Errorf("expected no updated_by_name without a user repo, got %q", *resp.UpdatedByName)
	}
}

// The read is gated in router.go exactly like the write (the response carries
// the rate); TestEveryRouteIsGuarded in the router package is what pins that,
// because this test router has no authentication middleware to be rejected by.

// cost_usd_factor is required rather than defaulting to 1: a body that omits it
// would silently drop a configured markup back to plain dollars.
func TestUpdateCostDisplay_MissingFactor_Returns400AndSkipsService(t *testing.T) {
	svc := &fakeSettingsSvc{}
	r := newSettingsRouterWithSubject(svc, uuid.NewString())

	w := doSettingsRequest(t, r, http.MethodPut, "/admin/settings/cost-display",
		map[string]any{"cost_currency": "USD"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a missing cost_usd_factor, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastCostCurrency != "" {
		t.Errorf("expected the service not to be called, got currency %q", svc.lastCostCurrency)
	}
}

// The service owns the range and RUB-without-rate rules; whatever it rejects has
// to reach the client as its own error, not as a saved section.
func TestUpdateCostDisplay_ServiceRejects_ReturnsError(t *testing.T) {
	svc := &fakeSettingsSvc{costErr: apierr.New(apierr.CodeBadRequest, "cost_usd_factor must be between 0.1 and 10")}
	r := newSettingsRouter(svc, true)

	factor := 50.0
	w := doSettingsRequest(t, r, http.MethodPut, "/admin/settings/cost-display",
		map[string]any{"cost_currency": "USD", "cost_usd_factor": factor})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected the service error to surface as 400, got %d: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("between 0.1 and 10")) {
		t.Errorf("expected the validation message in the body, got %s", w.Body.String())
	}
}

// TestUpdateCostDisplay_PassesActingUserAndNormalizesCurrency covers the two
// things easy to lose: the row has to record who changed the rate (the form
// shows that name), and a lowercase payload must still land as the domain's
// uppercase value.
func TestUpdateCostDisplay_PassesActingUserAndNormalizesCurrency(t *testing.T) {
	svc := &fakeSettingsSvc{}
	userID := uuid.New()
	r := newSettingsRouterWithSubject(svc, userID.String())

	w := doSettingsRequest(t, r, http.MethodPut, "/admin/settings/cost-display",
		map[string]any{"cost_currency": " rub ", "cost_usd_factor": 1.0, "cost_rub_per_usd": 92.5})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastCostCurrency != settingsdom.CostCurrencyRUB {
		t.Errorf("expected currency normalized to RUB, got %q", svc.lastCostCurrency)
	}
	if svc.lastCostRub == nil || *svc.lastCostRub != 92.5 {
		t.Errorf("expected rate 92.5 forwarded, got %v", svc.lastCostRub)
	}
	if svc.lastCostUpdatedBy != userID {
		t.Errorf("expected UpdateCostDisplay to receive acting user %s, got %s", userID, svc.lastCostUpdatedBy)
	}
}

// ---------------------------------------------------------------------------
// Attachment limits
// ---------------------------------------------------------------------------

// The composer reads this before it uploads anything, so the read must not ask
// for a privilege the ordinary member does not hold — while still answering the
// two numbers that decide which transport a file goes through.
func TestGetAttachmentLimits_ReturnsBothTransports(t *testing.T) {
	svc := &fakeSettingsSvc{ws: &settingsdom.WorkspaceSettings{
		AttachmentBlockedExtensions:     []string{"exe", "zip"},
		AttachmentMaxFileBytes:          8 << 20,
		AttachmentMaxFilesPerTurn:       4,
		AttachmentMaxTurnBytes:          20 << 20,
		AttachmentPresignedEnabled:      true,
		AttachmentPresignedMaxFileBytes: 30 << 20,
	}}
	r := newSettingsRouter(svc, true)

	w := doSettingsRequest(t, r, http.MethodGet, "/admin/settings/attachment-limits", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Data struct {
			BlockedExtensions     []string `json:"blocked_extensions"`
			MaxFileBytes          int64    `json:"max_file_bytes"`
			MaxFilesPerTurn       int      `json:"max_files_per_turn"`
			MaxTurnBytes          int64    `json:"max_turn_bytes"`
			PresignedEnabled      bool     `json:"presigned_enabled"`
			PresignedMaxFileBytes int64    `json:"presigned_max_file_bytes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body)
	}
	if len(body.Data.BlockedExtensions) != 2 || body.Data.MaxFileBytes != 8<<20 ||
		body.Data.MaxFilesPerTurn != 4 || body.Data.MaxTurnBytes != 20<<20 {
		t.Fatalf("multipart limits = %+v", body.Data)
	}
	if !body.Data.PresignedEnabled || body.Data.PresignedMaxFileBytes != 30<<20 {
		t.Fatalf("direct limits = %+v", body.Data)
	}
}

// Every field is required: the body is the whole new state of the section, so a
// half-filled PUT must not silently reset the rest of it.
func TestUpdateAttachmentLimits_RequiresEveryField(t *testing.T) {
	full := map[string]any{
		"blocked_extensions":       []string{"exe"},
		"max_file_bytes":           int64(10 << 20),
		"max_files_per_turn":       10,
		"max_turn_bytes":           int64(40 << 20),
		"presigned_enabled":        true,
		"presigned_max_file_bytes": int64(50 << 20),
	}

	for _, drop := range []string{"max_file_bytes", "max_files_per_turn", "max_turn_bytes", "presigned_enabled", "presigned_max_file_bytes"} {
		svc := &fakeSettingsSvc{}
		r := newSettingsRouter(svc, true)

		body := map[string]any{}
		for k, v := range full {
			if k != drop {
				body[k] = v
			}
		}
		w := doSettingsRequest(t, r, http.MethodPut, "/admin/settings/attachment-limits", body)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("dropping %q: status = %d, want 400 (%s)", drop, w.Code, w.Body)
		}
		if svc.lastAttachmentUpdatedBy != uuid.Nil {
			t.Fatalf("dropping %q still reached the service", drop)
		}
	}
}

// The five limits are three byte counts, a count and a flag — all forwarded in
// one struct precisely so they cannot be transposed by a positional call, and
// the acting user has to arrive for the "changed by" line in the form.
func TestUpdateAttachmentLimits_ForwardsTheWholeSection(t *testing.T) {
	svc := &fakeSettingsSvc{}
	userID := uuid.New()
	r := newSettingsRouterWithSubject(svc, userID.String())

	w := doSettingsRequest(t, r, http.MethodPut, "/admin/settings/attachment-limits", map[string]any{
		"blocked_extensions":       []string{"exe", "7z"},
		"max_file_bytes":           int64(6 << 20),
		"max_files_per_turn":       3,
		"max_turn_bytes":           int64(18 << 20),
		"presigned_enabled":        false,
		"presigned_max_file_bytes": int64(44 << 20),
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if len(svc.lastAttachmentBlocked) != 2 || svc.lastAttachmentFileBytes != 6<<20 ||
		svc.lastAttachmentFiles != 3 || svc.lastAttachmentTurnBytes != 18<<20 {
		t.Fatalf("multipart limits = %v %d %d %d",
			svc.lastAttachmentBlocked, svc.lastAttachmentFileBytes, svc.lastAttachmentFiles, svc.lastAttachmentTurnBytes)
	}
	if svc.lastAttachmentPresigned || svc.lastAttachmentPresignedBytes != 44<<20 {
		t.Fatalf("direct limits = %v %d", svc.lastAttachmentPresigned, svc.lastAttachmentPresignedBytes)
	}
	if svc.lastAttachmentUpdatedBy != userID {
		t.Fatalf("acting user = %s, want %s", svc.lastAttachmentUpdatedBy, userID)
	}
	// An off switch is reported back as off: the composer reads the same shape the
	// admin wrote, so a save that loses the flag would re-open the big path.
	if !bytes.Contains(w.Body.Bytes(), []byte(`"presigned_enabled":false`)) {
		t.Fatalf("response lost the switch: %s", w.Body)
	}
}

// A rejected value must reach the form as the service's own message, not as a
// saved section.
func TestUpdateAttachmentLimits_ServiceRejects_ReturnsError(t *testing.T) {
	svc := &fakeSettingsSvc{attachmentErr: apierr.New(apierr.CodeBadRequest,
		"presigned_max_file_bytes must be between 1048576 and 52428800")}
	r := newSettingsRouter(svc, true)

	w := doSettingsRequest(t, r, http.MethodPut, "/admin/settings/attachment-limits", map[string]any{
		"blocked_extensions":       []string{},
		"max_file_bytes":           int64(10 << 20),
		"max_files_per_turn":       10,
		"max_turn_bytes":           int64(40 << 20),
		"presigned_enabled":        true,
		"presigned_max_file_bytes": int64(256 << 20),
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("between 1048576 and 52428800")) {
		t.Fatalf("the service message did not surface: %s", w.Body)
	}
}
