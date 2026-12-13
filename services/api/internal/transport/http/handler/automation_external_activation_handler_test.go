package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
)

// externalActivationSvc is the whole world these handlers touch: the three
// methods an external activation reaches, plus a record of what arrived. The
// embedded interface stands in for the rest of automationdom.Service, so a
// handler that wandered into another use case would panic loudly instead of
// silently answering 200.
type externalActivationSvc struct {
	automationdom.Service

	runID    uuid.UUID
	outcome  *automationdom.RunOutcome
	run      *automationdom.Run
	webhook  webhookCall
	ran      runCall
	gotRun   runRead
	runErr   error
	webhookE error
	ranE     error
}

// webhookCall records one HandleWebhookTrigger.
type webhookCall struct {
	calls int
	node  uuid.UUID
	token string
	body  []byte
}

// runCall records one RunAutomation.
type runCall struct {
	calls int
	in    automationdom.RunAutomationInput
}

type runRead struct {
	calls int
}

func (s *externalActivationSvc) HandleWebhookTrigger(_ context.Context, nodeID uuid.UUID, rawToken string, body []byte) (uuid.UUID, error) {
	s.webhook.calls++
	s.webhook.node = nodeID
	s.webhook.token = rawToken
	s.webhook.body = body
	if s.webhookE != nil {
		return uuid.Nil, s.webhookE
	}
	return s.runID, nil
}

func (s *externalActivationSvc) RunAutomation(_ context.Context, in automationdom.RunAutomationInput) (*automationdom.RunOutcome, error) {
	s.ran.calls++
	s.ran.in = in
	if s.ranE != nil {
		return nil, s.ranE
	}
	if s.outcome != nil {
		return s.outcome, nil
	}
	return &automationdom.RunOutcome{RunID: s.runID, Status: automationdom.RunStatusRunning, StartedAt: time.Now().UTC()}, nil
}

func (s *externalActivationSvc) GetRun(_ context.Context, projectID, automationID, runID uuid.UUID) (*automationdom.Run, error) {
	s.gotRun.calls++
	if s.runErr != nil {
		return nil, s.runErr
	}
	if s.run == nil || s.run.ID != runID || s.run.AutomationID != automationID {
		return nil, automationdom.ErrRunNotFound
	}
	return s.run, nil
}

func newExternalActivationRouter(svc *externalActivationSvc) chi.Router {
	h := NewAutomationHandler(svc)
	r := chi.NewRouter()
	r.Post("/webhooks/automations/{nodeId}", h.ReceiveWebhook)
	r.Route("/projects/{projectId}/automations/{automationId}", func(r chi.Router) {
		r.Post("/run", h.RunAutomation)
		r.Get("/runs/{runId}", h.GetAutomationRun)
	})
	return r
}

// rawRequest sends a byte-exact body, because the shapes worth pinning here
// ("[]", 1 MiB + 1 byte, an absent body) cannot be produced by marshaling a map.
func rawRequest(t *testing.T, r chi.Router, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	reader := strings.NewReader(body)
	req := httptest.NewRequestWithContext(context.Background(), method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func envelopeData(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var env struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope %q: %v", w.Body.String(), err)
	}
	if !env.Success {
		t.Fatalf("expected a success envelope, got %s", w.Body.String())
	}
	return env.Data
}

// --- Webhook entry ------------------------------------------------------------

func TestReceiveWebhook_AcceptsAndHandsBackTheRunID(t *testing.T) {
	svc := &externalActivationSvc{runID: uuid.New()}
	r := newExternalActivationRouter(svc)
	nodeID := uuid.New()

	w := rawRequest(t, r, http.MethodPost, "/webhooks/automations/"+nodeID.String(),
		`{"order_id":"A-1"}`, map[string]string{"X-Webhook-Token": "tok_secret"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (%s)", w.Code, w.Body.String())
	}
	if got := envelopeData(t, w)["run_id"]; got != svc.runID.String() {
		t.Fatalf("run_id = %v, want the pre-generated %s", got, svc.runID)
	}
	if svc.webhook.calls != 1 || svc.webhook.node != nodeID || svc.webhook.token != "tok_secret" {
		t.Fatalf("service call = %+v", svc.webhook)
	}
	// The body has to arrive whole — it is the caller's fields, not a receipt.
	if string(svc.webhook.body) != `{"order_id":"A-1"}` {
		t.Fatalf("body = %q", svc.webhook.body)
	}
}

// TestReceiveWebhook_MissingTokenNeverReadsTheBody is the unauthenticated-route
// ordering: rejecting on the secret first means an attacker cannot make the
// server buffer a megabyte per guess.
func TestReceiveWebhook_MissingTokenNeverReadsTheBody(t *testing.T) {
	svc := &externalActivationSvc{}
	r := newExternalActivationRouter(svc)

	w := rawRequest(t, r, http.MethodPost, "/webhooks/automations/"+uuid.NewString(),
		strings.Repeat("a", 4096), nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (%s)", w.Code, w.Body.String())
	}
	if code := envelopeCode(t, w); code != "AUTOMATION_WEBHOOK_TOKEN_INVALID" {
		t.Fatalf("error_code = %q", code)
	}
	if svc.webhook.calls != 0 {
		t.Fatal("a request without a token must not reach the service")
	}
}

func TestReceiveWebhook_BodyOverTheCapIsRejected(t *testing.T) {
	svc := &externalActivationSvc{}
	r := newExternalActivationRouter(svc)

	oversized := `{"blob":"` + strings.Repeat("x", automationdom.MaxEventBodyBytes+1) + `"}`
	w := rawRequest(t, r, http.MethodPost, "/webhooks/automations/"+uuid.NewString(),
		oversized, map[string]string{"X-Webhook-Token": "tok"})
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", w.Code)
	}
	if code := envelopeCode(t, w); code != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("error_code = %q, want PAYLOAD_TOO_LARGE", code)
	}
	if svc.webhook.calls != 0 {
		t.Fatal("an oversized body must not start a run")
	}
}

// TestReceiveWebhook_FieldContractFailureIsReported keeps a broken payload's
// 400 distinct from a token problem's 401: the caller fixed something or broke
// something, and a retry should know which.
func TestReceiveWebhook_FieldContractFailureIsReported(t *testing.T) {
	svc := &externalActivationSvc{webhookE: automationdom.ErrInputInvalid}
	r := newExternalActivationRouter(svc)

	w := rawRequest(t, r, http.MethodPost, "/webhooks/automations/"+uuid.NewString(),
		`{}`, map[string]string{"X-Webhook-Token": "tok"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", w.Code, w.Body.String())
	}
	if code := envelopeCode(t, w); code != "AUTOMATION_INPUT_INVALID" {
		t.Fatalf("error_code = %q, want AUTOMATION_INPUT_INVALID", code)
	}
}

func TestReceiveWebhook_InvalidNodeIDIsBadRequest(t *testing.T) {
	svc := &externalActivationSvc{}
	r := newExternalActivationRouter(svc)

	w := rawRequest(t, r, http.MethodPost, "/webhooks/automations/not-a-uuid",
		`{}`, map[string]string{"X-Webhook-Token": "tok"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", w.Code, w.Body.String())
	}
	if svc.webhook.calls != 0 {
		t.Fatal("an unparseable node id must not reach the service")
	}
}

// --- Authenticated run entry ---------------------------------------------------

// TestRunAutomation_ClampsTheWaitWindow is the cap's reason for existing: a
// caller may ask to hold a connection, but not for longer than the worker can
// plausibly answer in.
func TestRunAutomation_ClampsTheWaitWindow(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want time.Duration
	}{
		{"no wait requested", `{"fields":{"a":1}}`, 0},
		{"within the cap", `{"wait_ms":1200}`, 1200 * time.Millisecond},
		{"above the cap", `{"wait_ms":90000}`, time.Duration(maxRunWaitMS) * time.Millisecond},
		{"negative", `{"wait_ms":-5}`, 0},
	} {
		svc := &externalActivationSvc{runID: uuid.New()}
		w := rawRequest(t, newExternalActivationRouter(svc), http.MethodPost,
			"/projects/"+uuid.NewString()+"/automations/"+uuid.NewString()+"/run", tc.body, nil)
		if w.Code != http.StatusAccepted {
			t.Fatalf("%s: status = %d, want 202 (%s)", tc.name, w.Code, w.Body.String())
		}
		if got := svc.ran.in.Wait; got != tc.want {
			t.Fatalf("%s: wait = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRunAutomation_HeaderIdempotencyKeyWinsOverTheBody(t *testing.T) {
	svc := &externalActivationSvc{runID: uuid.New()}
	w := rawRequest(t, newExternalActivationRouter(svc), http.MethodPost,
		"/projects/"+uuid.NewString()+"/automations/"+uuid.NewString()+"/run",
		`{"idempotency_key":"from-body"}`, map[string]string{"Idempotency-Key": "from-header"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (%s)", w.Code, w.Body.String())
	}
	key := svc.ran.in.IdempotencyKey
	if key == nil || *key != "from-header" {
		t.Fatalf("idempotency key = %v, want the header's value", key)
	}
}

func TestRunAutomation_ForwardsScopeNodeAndFields(t *testing.T) {
	project, automation, node, run := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	svc := &externalActivationSvc{runID: run}
	r := newExternalActivationRouter(svc)

	w := rawRequest(t, r, http.MethodPost,
		"/projects/"+project.String()+"/automations/"+automation.String()+"/run",
		`{"node_id":"`+node.String()+`","fields":{"order_id":"A-1","amount":15000}}`, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (%s)", w.Code, w.Body.String())
	}
	in := svc.ran.in
	if in.ProjectID != project || in.AutomationID != automation {
		t.Fatalf("scope = %+v, want the ids from the path", in)
	}
	if in.NodeID == nil || *in.NodeID != node {
		t.Fatalf("node id = %v, want %s", in.NodeID, node)
	}
	if string(in.Body) != `{"order_id":"A-1","amount":15000}` {
		t.Fatalf("fields = %q, want them passed through untouched", in.Body)
	}
	if svc.ran.calls != 1 {
		t.Fatalf("service calls = %d, want 1", svc.ran.calls)
	}
	// The answer is the run handle plus what was known when the window closed.
	data := envelopeData(t, w)
	if data["run_id"] != run.String() || data["status"] != "running" {
		t.Fatalf("response = %v", data)
	}
}

// TestRunAutomation_AbsentBodyIsAFieldlessRun mirrors the trigger node that
// declared no input fields: pressing Run has to keep working.
func TestRunAutomation_AbsentBodyIsAFieldlessRun(t *testing.T) {
	svc := &externalActivationSvc{runID: uuid.New()}
	w := rawRequest(t, newExternalActivationRouter(svc), http.MethodPost,
		"/projects/"+uuid.NewString()+"/automations/"+uuid.NewString()+"/run", "", nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 (%s)", w.Code, w.Body.String())
	}
	if svc.ran.calls != 1 || len(svc.ran.in.Body) != 0 {
		t.Fatalf("service call = %+v", svc.ran)
	}
	if svc.ran.in.Wait != 0 {
		t.Fatalf("wait = %v, want 0", svc.ran.in.Wait)
	}
}

func TestRunAutomation_RejectsABodyThatIsNotAnObject(t *testing.T) {
	svc := &externalActivationSvc{}
	w := rawRequest(t, newExternalActivationRouter(svc), http.MethodPost,
		"/projects/"+uuid.NewString()+"/automations/"+uuid.NewString()+"/run", `[]`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "JSON object") {
		t.Fatalf("the error must say what the body should have been, got %s", w.Body.String())
	}
	if svc.ran.calls != 0 {
		t.Fatal("a body the handler cannot read must not start a run")
	}
}

func TestRunAutomation_ReportsTheContractsTheServiceEnforces(t *testing.T) {
	for _, tc := range []struct {
		err       error
		status    int
		code      string
		selection string
	}{
		{automationdom.ErrInputInvalid, http.StatusBadRequest, "AUTOMATION_INPUT_INVALID", "the fields broke the node's contract"},
		{automationdom.ErrAutomationInactive, http.StatusConflict, "AUTOMATION_NOT_ACTIVE", "the automation is switched off"},
		{automationdom.ErrNoAPITrigger, http.StatusBadRequest, "AUTOMATION_NO_API_TRIGGER", "the graph has no api_trigger"},
		{automationdom.ErrAmbiguousAPITrigger, http.StatusBadRequest, "AUTOMATION_AMBIGUOUS_API_TRIGGER", "several triggers, none named"},
	} {
		svc := &externalActivationSvc{ranE: tc.err}
		w := rawRequest(t, newExternalActivationRouter(svc), http.MethodPost,
			"/projects/"+uuid.NewString()+"/automations/"+uuid.NewString()+"/run", `{"fields":{}}`, nil)
		if w.Code != tc.status {
			t.Fatalf("%s: status = %d, want %d (%s)", tc.selection, w.Code, tc.status, w.Body.String())
		}
		if code := envelopeCode(t, w); code != tc.code {
			t.Fatalf("%s: error_code = %q, want %q", tc.selection, code, tc.code)
		}
	}
}

// TestRunAutomation_WaitReportsTerminalStatusAndSteps covers the response the
// builder's run dialog reads back.
func TestRunAutomation_WaitReportsTerminalStatusAndSteps(t *testing.T) {
	run := uuid.New()
	node := uuid.New()
	svc := &externalActivationSvc{runID: run, outcome: &automationdom.RunOutcome{
		RunID:     run,
		Status:    automationdom.RunStatusCompleted,
		StartedAt: time.Now().UTC().Add(-time.Second),
		Steps: []*automationdom.RunStep{{
			ID: uuid.New(), RunID: run, NodeID: node, Status: automationdom.RunStepCompleted,
			InputSnapshot:  json.RawMessage(`{}`),
			OutputSnapshot: json.RawMessage(`{}`),
			ExecutedAt:     time.Now().UTC(),
		}},
	}}
	w := rawRequest(t, newExternalActivationRouter(svc), http.MethodPost,
		"/projects/"+uuid.NewString()+"/automations/"+uuid.NewString()+"/run", `{"wait_ms":3000}`, nil)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202 even after a finished walk (%s)", w.Code, w.Body.String())
	}
	data := envelopeData(t, w)
	if data["status"] != "completed" {
		t.Fatalf("status = %v, want completed", data["status"])
	}
	steps, ok := data["steps"].([]any)
	if !ok || len(steps) != 1 {
		t.Fatalf("steps = %v, want the one-node trace", data["steps"])
	}
}

// --- Single-run read -----------------------------------------------------------

// TestGetAutomationRun_ServesTheHandleAWebhookCallerGot closes the loop: the
// webhook answers 202 with nothing but an id, so that id has to be readable.
func TestGetAutomationRun_ServesTheHandleAWebhookCallerGot(t *testing.T) {
	project, automation, run := uuid.New(), uuid.New(), uuid.New()
	key := "order-4711"
	svc := &externalActivationSvc{run: &automationdom.Run{
		ID: run, AutomationID: automation, TriggerNodeID: uuid.New(),
		Status: automationdom.RunStatusCompleted, StartedAt: time.Now().UTC(), ExternalKey: &key,
	}}
	w := rawRequest(t, newExternalActivationRouter(svc), http.MethodGet,
		"/projects/"+project.String()+"/automations/"+automation.String()+"/runs/"+run.String(), "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	data := envelopeData(t, w)
	if data["id"] != run.String() || data["status"] != "completed" {
		t.Fatalf("response = %v", data)
	}
	if data["external_key"] != key {
		t.Fatalf("external_key = %v, want %q — it is what makes a redelivered call visible", data["external_key"], key)
	}
	if svc.gotRun.calls != 1 {
		t.Fatalf("service calls = %d, want 1", svc.gotRun.calls)
	}
}

func TestGetAutomationRun_UnknownRunIsNotFound(t *testing.T) {
	project, automation := uuid.New(), uuid.New()
	svc := &externalActivationSvc{}
	w := rawRequest(t, newExternalActivationRouter(svc), http.MethodGet,
		"/projects/"+project.String()+"/automations/"+automation.String()+"/runs/"+uuid.NewString(), "", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", w.Code, w.Body.String())
	}
}

func TestGetAutomationRun_RejectsGarbageIDs(t *testing.T) {
	project, automation, run := uuid.New(), uuid.New(), uuid.New()
	for _, path := range []string{
		"/projects/not-a-uuid/automations/" + automation.String() + "/runs/" + run.String(),
		"/projects/" + project.String() + "/automations/not-a-uuid/runs/" + run.String(),
		"/projects/" + project.String() + "/automations/" + automation.String() + "/runs/not-a-uuid",
	} {
		svc := &externalActivationSvc{}
		w := rawRequest(t, newExternalActivationRouter(svc), http.MethodGet, path, "", nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (%s)", path, w.Code, w.Body.String())
		}
		if svc.gotRun.calls != 0 {
			t.Fatalf("%s: an unparseable id must not read the store", path)
		}
	}
}
