package handler

import (
	"errors"
	"net/http"

	feedbackdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/feedback"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// maxFeedbackReportBytes caps POST /feedback/reports: a report carries a
// short description and a recent-log slice, so a quarter of a megabyte is
// generous while still stopping a caller from streaming an unbounded body
// into memory.
const maxFeedbackReportBytes = 256 << 10

// FeedbackHandler serves the user-facing error-report intake and the
// superadmin feedback settings tab. The admin routes are gated by
// settings.feedback:write in the router; the intake route needs only a live
// session, because every member may report an error they hit.
type FeedbackHandler struct {
	svc feedbackdom.Service
}

// NewFeedbackHandler returns the handler over the feedback service.
func NewFeedbackHandler(svc feedbackdom.Service) *FeedbackHandler {
	return &FeedbackHandler{svc: svc}
}

// CreateReport handles POST /feedback/reports. The report is stored and
// delivered asynchronously, so a healthy request answers 202 with the queued
// id even while the mail server is slow.
func (h *FeedbackHandler) CreateReport(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFeedbackReportBytes)
	var req dto.CreateFeedbackReportRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	report, err := h.svc.CreateReport(r.Context(), req.ToInput(), accountID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Accepted(w, r, dto.CreateFeedbackReportResponse{ID: report.ID})
}

// GetSettings handles GET /admin/settings/feedback.
func (h *FeedbackHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	stored, err := h.svc.Settings(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.FeedbackSettingsFromEntity(stored))
}

// UpdateSettings handles PUT /admin/settings/feedback.
func (h *FeedbackHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	accountID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.UpdateFeedbackSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	stored, err := h.svc.UpdateSettings(r.Context(), req.ToInput(), accountID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.FeedbackSettingsFromEntity(stored))
}

// TestSettings handles POST /admin/settings/feedback/test.
//
// A mail-server refusal is reported as 200 {ok: false, detail}: the form
// shows the diagnostic inline. A malformed form stays a 400 through the
// presenter.
func (h *FeedbackHandler) TestSettings(w http.ResponseWriter, r *http.Request) {
	var req dto.UpdateFeedbackSettingsRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	result, err := h.svc.TestSettings(r.Context(), req.ToInput())
	if err != nil {
		if isFeedbackValidationError(err) {
			presenter.Error(w, r, err)
			return
		}
		presenter.OK(w, r, dto.FeedbackTestResponse{OK: false, Detail: err.Error()})
		return
	}
	presenter.OK(w, r, dto.FeedbackTestFromEntity(result))
}

// isFeedbackValidationError reports whether err is a rejected form rather
// than a mail-server failure.
func isFeedbackValidationError(err error) bool {
	return errors.Is(err, feedbackdom.ErrInvalidSettings) || errors.Is(err, feedbackdom.ErrEncryptionUnavailable)
}
