package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// journalLedger is the APICallHandler's whole world: three reads and one write.
// It records what each call was asked for, which is how these tests can assert
// that a metadata read never reaches for the stored body.
type journalLedger struct {
	row      *automationdom.APICall
	rows     []*automationdom.APICall
	getErr   error
	resetErr error

	filter    automationdom.APICallFilter
	bodyReads int
	body      string
	bodyUntil *time.Time
	resetNote string
}

func (l *journalLedger) ListCalls(_ context.Context, f automationdom.APICallFilter) ([]*automationdom.APICall, error) {
	l.filter = f
	return l.rows, nil
}

func (l *journalLedger) GetCall(_ context.Context, projectID, id uuid.UUID) (*automationdom.APICall, error) {
	if l.getErr != nil {
		return nil, l.getErr
	}
	if l.row == nil || l.row.ID != id || l.row.ProjectID != projectID {
		return nil, automationdom.ErrAPICallNotFound
	}
	return l.row, nil
}

func (l *journalLedger) GetCallBody(_ context.Context, projectID, id uuid.UUID) (string, *time.Time, error) {
	l.bodyReads++
	if l.row == nil || l.row.ID != id || l.row.ProjectID != projectID {
		return "", nil, automationdom.ErrAPICallNotFound
	}
	return l.body, l.bodyUntil, nil
}

func (l *journalLedger) Reset(_ context.Context, projectID, id uuid.UUID, reason string) (*automationdom.APICall, error) {
	l.resetNote = reason
	if l.resetErr != nil {
		return nil, l.resetErr
	}
	return l.row, nil
}

// journaledCall is a row whose node opted in to keeping the answer, which is the
// only shape that can leak one through a metadata read.
func journaledCall(projectID, automationID uuid.UUID) *automationdom.APICall {
	until := time.Now().UTC().Add(time.Hour)
	status := 500
	runID := uuid.New()
	return &automationdom.APICall{
		ID: uuid.New(), ProjectID: projectID, AutomationID: automationID, NodeID: uuid.New(),
		Kind: automationdom.APICallKindCallAPI, DedupKey: "order-4711", RunID: &runID,
		Status: automationdom.APICallUnknown, Attempts: 2, Duplicates: 1,
		Method: "POST", Host: "edo.example.com", Path: "/documents",
		ResponseStatus: &status, ResponseBody: `{"patient":"Иванова","token":"tok_live"}`,
		LastError: "docauto_send_document: the callee did not answer",
		ExpiresAt: until, BodyExpiresAt: &until, HasBody: true,
	}
}

func newJournalRouter(ledger *journalLedger) chi.Router {
	h := NewAPICallHandler(ledger)
	r := chi.NewRouter()
	r.Route("/projects/{projectId}/automations/{automationId}", func(r chi.Router) {
		r.Get("/api-calls", h.List)
		r.Get("/api-calls/{callId}", h.Get)
		r.Get("/api-calls/{callId}/body", h.Body)
		r.Post("/api-calls/{callId}/reset", h.Reset)
	})
	return r
}

func journalRequest(t *testing.T, r chi.Router, method, path string, body any, actor uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	var buf *bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewBuffer(b)
	} else {
		buf = bytes.NewBuffer(nil)
	}
	ctx := context.Background()
	if actor != uuid.Nil {
		ctx = middleware.WithActorID(ctx, actor)
	}
	req := httptest.NewRequestWithContext(ctx, method, path, buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func envelopeCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var env struct {
		Success   bool   `json:"success"`
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", w.Body.String(), err)
	}
	return env.ErrorCode
}

func TestAPICallHandler_ListForwardsEveryFilter(t *testing.T) {
	project, automation, node, run := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	ledger := &journalLedger{}
	r := newJournalRouter(ledger)

	w := journalRequest(t, r, http.MethodGet,
		"/projects/"+project.String()+"/automations/"+automation.String()+
			"/api-calls?status=unknown&kind=docauto_send&node="+node.String()+
			"&run="+run.String()+"&page=3&page_size=25", nil, uuid.Nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	f := ledger.filter
	if f.ProjectID != project || f.AutomationID != automation {
		t.Fatalf("filter scope = %+v, want the ids from the path", f)
	}
	if f.Status != automationdom.APICallUnknown || f.Kind != automationdom.APICallKindDocautoSend {
		t.Fatalf("filter enums = %+v", f)
	}
	if f.NodeID != node || f.RunID != run {
		t.Fatalf("filter narrowings = %+v, want the node and run from the query", f)
	}
	// page_size 25 and page 3 have to arrive as a limit and an offset, or the
	// journal's paging silently repeats rows.
	if f.Limit != 25 || f.Offset != 50 {
		t.Fatalf("limit/offset = %d/%d, want 25/50", f.Limit, f.Offset)
	}
}

// TestAPICallHandler_ListRejectsWhatItCannotFilterBy is the difference between an
// empty table and a broken query: a typo'd status must say so instead of listing
// nothing, because "this automation never called anyone" is a decision-quality
// answer.
func TestAPICallHandler_ListRejectsWhatItCannotFilterBy(t *testing.T) {
	project, automation := uuid.New(), uuid.New()
	base := "/projects/" + project.String() + "/automations/" + automation.String() + "/api-calls"

	for _, tc := range []struct{ query, fragment string }{
		{"?status=send", "status"},
		{"?kind=call_task", "kind"},
		{"?node=not-a-uuid", "node"},
		{"?run=not-a-uuid", "run"},
		{"?page_size=9999", "page_size"},
	} {
		ledger := &journalLedger{}
		w := journalRequest(t, newJournalRouter(ledger), http.MethodGet, base+tc.query, nil, uuid.Nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (%s)", tc.query, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), tc.fragment) {
			t.Fatalf("%s: the error must name the parameter, got %s", tc.query, w.Body.String())
		}
		if ledger.rows != nil || ledger.filter.AutomationID != uuid.Nil {
			t.Fatalf("%s: a rejected query must not read the journal", tc.query)
		}
	}
}

// TestAPICallHandler_MetadataReadsCarryNoBody is the visibility split at the
// edge of the system: the body exists on the domain row this handler received,
// and the response must still not contain it.
func TestAPICallHandler_MetadataReadsCarryNoBody(t *testing.T) {
	project, automation := uuid.New(), uuid.New()
	call := journaledCall(project, automation)
	ledger := &journalLedger{
		row: call, rows: []*automationdom.APICall{call},
		body: call.ResponseBody, bodyUntil: call.BodyExpiresAt,
	}
	r := newJournalRouter(ledger)
	base := "/projects/" + project.String() + "/automations/" + automation.String() + "/api-calls"

	for _, path := range []string{base, base + "/" + call.ID.String()} {
		w := journalRequest(t, r, http.MethodGet, path, nil, uuid.Nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "response_body") || strings.Contains(w.Body.String(), "Иванова") {
			t.Fatalf("%s leaked the callee's answer: %s", path, w.Body.String())
		}
		// has_body is the only thing the journal screen may learn about it.
		if !strings.Contains(w.Body.String(), `"has_body":true`) {
			t.Fatalf("%s must advertise that a body exists to fetch, got %s", path, w.Body.String())
		}
	}
	// The metadata reads must not even ask for the body column: a compromised
	// authorization middleware would then find nothing to return.
	if ledger.bodyReads != 0 {
		t.Fatalf("body reads = %d from metadata routes", ledger.bodyReads)
	}
}

// TestAPICallHandler_BodyRouteIsWhereTheAnswerLives.
func TestAPICallHandler_BodyRouteIsWhereTheAnswerLives(t *testing.T) {
	project, automation := uuid.New(), uuid.New()
	call := journaledCall(project, automation)
	until := *call.BodyExpiresAt
	ledger := &journalLedger{row: call, body: call.ResponseBody, bodyUntil: &until}
	r := newJournalRouter(ledger)

	w := journalRequest(t, r, http.MethodGet,
		"/projects/"+project.String()+"/automations/"+automation.String()+"/api-calls/"+call.ID.String()+"/body", nil, uuid.Nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Иванова") {
		t.Fatalf("the body route withheld the body: %s", w.Body.String())
	}
	if ledger.bodyReads != 1 {
		t.Fatalf("body reads = %d, want 1", ledger.bodyReads)
	}

	// A row whose copy aged out answers empty rather than 404: the metadata read
	// already told the screen whether a body exists.
	expired := &journalLedger{row: call}
	w = journalRequest(t, newJournalRouter(expired), http.MethodGet,
		"/projects/"+project.String()+"/automations/"+automation.String()+"/api-calls/"+call.ID.String()+"/body", nil, uuid.Nil)
	if w.Code != http.StatusOK {
		t.Fatalf("an absent body should still answer 200, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "Иванова") {
		t.Fatalf("an expired body came back: %s", w.Body.String())
	}
}

// TestAPICallHandler_RowMustBelongToTheAutomationInThePath keeps one
// automation's journal from being a window onto another's, which matters because
// workflows:read may be granted per automation while the row is resolved by id.
func TestAPICallHandler_RowMustBelongToTheAutomationInThePath(t *testing.T) {
	project := uuid.New()
	call := journaledCall(project, uuid.New())
	ledger := &journalLedger{row: call, body: call.ResponseBody, bodyUntil: call.BodyExpiresAt}
	r := newJournalRouter(ledger)
	path := "/projects/" + project.String() + "/automations/" + uuid.New().String() + "/api-calls/" + call.ID.String()

	w := journalRequest(t, r, http.MethodGet, path, nil, uuid.Nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if envelopeCode(t, w) != string(apierr.CodeAPICallNotFound) {
		t.Fatalf("error code = %q, want %s", envelopeCode(t, w), apierr.CodeAPICallNotFound)
	}
	if ledger.bodyReads != 0 {
		t.Fatal("a foreign automation's row was read past its metadata")
	}
}

// TestAPICallHandler_ResetAttributesTheOperator: the ledger lets a call through
// twice on this request, so it has to be able to say who authorized it.
func TestAPICallHandler_ResetAttributesTheOperator(t *testing.T) {
	project, automation, actor := uuid.New(), uuid.New(), uuid.New()
	call := journaledCall(project, automation)
	ledger := &journalLedger{row: call}
	r := newJournalRouter(ledger)
	path := "/projects/" + project.String() + "/automations/" + automation.String() + "/api-calls/" + call.ID.String() + "/reset"

	w := journalRequest(t, r, http.MethodPost, path, map[string]string{"reason": "проверили в ЭДО"}, actor)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if ledger.resetNote != "reset by "+actor.String()+": проверили в ЭДО" {
		t.Fatalf("note = %q, want the actor and their reason", ledger.resetNote)
	}

	// No note is allowed; attribution is not optional.
	quiet := &journalLedger{row: call}
	if w := journalRequest(t, newJournalRouter(quiet), http.MethodPost, path, map[string]string{}, actor); w.Code != http.StatusOK {
		t.Fatalf("an empty note: status = %d: %s", w.Code, w.Body.String())
	}
	if quiet.resetNote != "reset by "+actor.String() {
		t.Fatalf("note = %q", quiet.resetNote)
	}

	// Unauthenticated callers cannot reach this route through the router, so the
	// handler's own check is the last line and must not write.
	anonymous := &journalLedger{row: call}
	w = journalRequest(t, newJournalRouter(anonymous), http.MethodPost, path, map[string]string{"reason": "x"}, uuid.Nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous reset: status = %d, want 401", w.Code)
	}
	if anonymous.resetNote != "" {
		t.Fatal("an unauthenticated request reopened a key")
	}

	// The row says the call went out; the refusal is the operator's information,
	// not a server error.
	alreadySent := &journalLedger{row: call, resetErr: automationdom.ErrAPICallResetRefused}
	w = journalRequest(t, newJournalRouter(alreadySent), http.MethodPost, path, nil, actor)
	if w.Code != http.StatusConflict {
		t.Fatalf("resetting a sent call: status = %d, want 409", w.Code)
	}
}

// trimAPICallNote's job is to leave room for the attribution inside the column,
// cutting on a rune boundary so a Cyrillic note does not end in mojibake.
func TestTrimAPICallNoteLeavesRoomForAttribution(t *testing.T) {
	if got := trimAPICallNote("  \n готово  "); got != "готово" {
		t.Fatalf("trimmed = %q", got)
	}
	long := strings.Repeat("э", 500)
	got := trimAPICallNote(long)
	if len(got) > 400 || got == "" {
		t.Fatalf("length = %d, want the note bounded", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatal("the cut split a rune")
	}
}
