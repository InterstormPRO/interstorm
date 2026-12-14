package handler

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// apiCallLedger is the journal handler's view of the outbound-call ledger: the
// four reads and the one write the screen needs, and not the claim path the
// worker drives. Declared here rather than reusing automationdom.APICallLedger
// so a handler cannot accidentally grow into the write side of the guard.
type apiCallLedger interface {
	ListCalls(ctx context.Context, f automationdom.APICallFilter) ([]*automationdom.APICall, error)
	GetCall(ctx context.Context, projectID, id uuid.UUID) (*automationdom.APICall, error)
	GetCallBody(ctx context.Context, projectID, id uuid.UUID) (string, *time.Time, error)
	Reset(ctx context.Context, projectID, id uuid.UUID, reason string) (*automationdom.APICall, error)
}

// APICallHandler serves the journal of the two outbound automation blocks.
//
// The permission split is the point of this file. Run history is written for
// whoever builds and watches workflows, and a workflow's audience is broad; the
// answer a МИС or 1С gateway returned about a person is not for that audience. So
// the rows themselves — where a call went, which status came back, how many
// repeats the ledger stopped — read under workflows:read, while the stored
// response body has its own route under connections:read, the same permission
// that already covers the connector credentials a call is made with.
//
// Reset takes workflows:write: it is the operator's decision that the unresolved
// attempt did not take effect, and it reopens the key for the next run.
type APICallHandler struct {
	ledger apiCallLedger
}

// NewAPICallHandler returns a journal handler wired to the ledger.
func NewAPICallHandler(ledger apiCallLedger) *APICallHandler {
	return &APICallHandler{ledger: ledger}
}

// List handles GET /projects/{projectId}/automations/{automationId}/api-calls.
// Filters: status, kind, node, run, page, page_size.
func (h *APICallHandler) List(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	automationID, err := parseAutomationID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, 50, 200)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	page, err := parsePage(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	f := automationdom.APICallFilter{
		ProjectID:    projectID,
		AutomationID: automationID,
		Limit:        pageSize,
		Offset:       pageOffset(page, pageSize),
	}
	q := r.URL.Query()
	if raw := q.Get("status"); raw != "" {
		status := automationdom.APICallStatus(raw)
		switch status {
		case automationdom.APICallPending, automationdom.APICallSent,
			automationdom.APICallFailed, automationdom.APICallUnknown:
			f.Status = status
		default:
			// An unknown value answers 400 rather than an empty list: a typo in
			// a filter would otherwise read as "this automation sent nothing".
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "status must be pending, sent, failed or unknown"))
			return
		}
	}
	if raw := q.Get("kind"); raw != "" {
		kind := automationdom.APICallKind(raw)
		switch kind {
		case automationdom.APICallKindCallAPI, automationdom.APICallKindDocautoSend:
			f.Kind = kind
		default:
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "kind must be call_api or docauto_send"))
			return
		}
	}
	// Both are optional narrowings; an unparsable one is a caller mistake.
	if raw := q.Get("node"); raw != "" {
		if f.NodeID, err = uuid.Parse(raw); err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid node id"))
			return
		}
	}
	if raw := q.Get("run"); raw != "" {
		if f.RunID, err = uuid.Parse(raw); err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid run id"))
			return
		}
	}

	calls, err := h.ledger.ListCalls(r.Context(), f)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.APICallsResponse{Items: dto.NewAPICallsResponse(calls)})
}

// Get handles GET .../api-calls/{callId}: one row's metadata.
func (h *APICallHandler) Get(w http.ResponseWriter, r *http.Request) {
	_, call, ok := h.callInAutomation(w, r)
	if !ok {
		return
	}
	presenter.OK(w, r, dto.NewAPICallResponse(call))
}

// Body handles GET .../api-calls/{callId}/body, gated by connections:read.
//
// A row whose node never opted in to storing the answer, and one whose copy has
// already aged out, both answer with an empty body; has_body on the metadata read
// is what tells the screen which of the two it is showing, so this route never
// has to explain a retention decision it did not make.
func (h *APICallHandler) Body(w http.ResponseWriter, r *http.Request) {
	projectID, call, ok := h.callInAutomation(w, r)
	if !ok {
		return
	}
	body, expiresAt, err := h.ledger.GetCallBody(r.Context(), projectID, call.ID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.APICallBodyResponse{ID: call.ID, ResponseBody: body, BodyExpiresAt: expiresAt})
}

// Reset handles POST .../api-calls/{callId}/reset.
//
// The operator is attesting that they checked the receiving system. The account
// and the reason are written into last_error, which is what the row keeps for
// "who unblocked this": a ledger that lets a call through twice has to be able to
// say who authorized it.
func (h *APICallHandler) Reset(w http.ResponseWriter, r *http.Request) {
	projectID, call, ok := h.callInAutomation(w, r)
	if !ok {
		return
	}
	actorID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.ResetAPICallRequest
	// A body is optional — resetting without a note is allowed — so a malformed
	// or absent JSON body must not abort the request.
	if r.ContentLength > 0 {
		if !middleware.BindJSON(w, r, &req) {
			return
		}
	}
	reason := "reset by " + actorID.String()
	if note := trimAPICallNote(req.Reason); note != "" {
		reason += ": " + note
	}
	updated, err := h.ledger.Reset(r.Context(), projectID, call.ID, reason)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.NewAPICallResponse(updated))
}

// callInAutomation resolves {callId} for the route's project and checks it
// belongs to the route's automation, so a journal row cannot be read through a
// different automation's path. Both failures answer "not found".
func (h *APICallHandler) callInAutomation(w http.ResponseWriter, r *http.Request) (uuid.UUID, *automationdom.APICall, bool) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, nil, false
	}
	automationID, err := parseAutomationID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, nil, false
	}
	callID, err := uuid.Parse(chi.URLParam(r, "callId"))
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid call id"))
		return uuid.Nil, nil, false
	}
	call, err := h.ledger.GetCall(r.Context(), projectID, callID)
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, nil, false
	}
	if call.AutomationID != automationID {
		presenter.Error(w, r, automationdom.ErrAPICallNotFound)
		return uuid.Nil, nil, false
	}
	return projectID, call, true
}

// trimAPICallNote bounds the operator's own note before it is composed into
// last_error, whose column write truncates at 512 bytes: leaving room for the
// attribution prefix is what keeps the note from being the only thing stored.
func trimAPICallNote(s string) string {
	const maxLen = 400
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	cut := maxLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
