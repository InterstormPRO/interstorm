package automationsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/messaging"
)

// externalRunRepo is the slice of automationdom.Repository one external
// activation walks. The claim window the postgres implementation enforces in SQL
// (see its ClaimRun) is emulated here, because what these tests pin is what the
// service does with the answer — publish once, reuse the run on a redelivery —
// rather than whether a unique index works.
type externalRunRepo struct {
	automationdom.Repository
	automation *automationdom.Automation
	nodes      []*automationdom.Node
	tokenHash  string
	tokenID    uuid.UUID
	// completeOnClaim stands in for a graph the worker finished before the
	// caller's first poll — the only way awaitRun's outcome is testable without
	// a worker in the process.
	completeOnClaim bool
	runs            map[uuid.UUID]*automationdom.Run
	claims          map[string]*automationdom.Run
	usedTokenAt     time.Time
}

func claimKey(nodeID uuid.UUID, key string) string {
	return nodeID.String() + "|" + key
}

func (r *externalRunRepo) FindAutomationByID(_ context.Context, id uuid.UUID) (*automationdom.Automation, error) {
	if r.automation == nil || r.automation.ID != id {
		return nil, automationdom.ErrNotFound
	}
	return r.automation, nil
}

func (r *externalRunRepo) FindAutomationByNodeID(_ context.Context, nodeID uuid.UUID) (*automationdom.Automation, error) {
	if r.automation == nil {
		return nil, automationdom.ErrNotFound
	}
	for _, n := range r.nodes {
		if n.ID == nodeID {
			return r.automation, nil
		}
	}
	return nil, automationdom.ErrNotFound
}

func (r *externalRunRepo) FindNodeByID(_ context.Context, id uuid.UUID) (*automationdom.Node, error) {
	for _, n := range r.nodes {
		if n.ID == id {
			return n, nil
		}
	}
	return nil, automationdom.ErrNodeNotFound
}

func (r *externalRunRepo) ListNodesByAutomation(_ context.Context, _ uuid.UUID) ([]*automationdom.Node, error) {
	return r.nodes, nil
}

func (r *externalRunRepo) VerifyWebhookToken(_ context.Context, nodeID uuid.UUID, tokenHash string) (*automationdom.WebhookToken, error) {
	if r.tokenHash == "" || tokenHash != r.tokenHash {
		return nil, automationdom.ErrWebhookTokenInvalid
	}
	for _, n := range r.nodes {
		if n.ID == nodeID {
			return &automationdom.WebhookToken{ID: r.tokenID, NodeID: nodeID}, nil
		}
	}
	return nil, automationdom.ErrNotFound
}

func (r *externalRunRepo) RecordWebhookTokenUsed(_ context.Context, _ uuid.UUID, at time.Time) error {
	r.usedTokenAt = at
	return nil
}

func (r *externalRunRepo) ClaimRun(_ context.Context, run *automationdom.Run) (*automationdom.Run, bool, error) {
	if r.runs == nil {
		r.runs = map[uuid.UUID]*automationdom.Run{}
	}
	if run.ExternalKey != nil {
		if prev, ok := r.claims[claimKey(run.TriggerNodeID, *run.ExternalKey)]; ok &&
			prev.ExternalKeyExpiresAt != nil && prev.ExternalKeyExpiresAt.After(time.Now()) {
			return prev, false, nil
		}
		if r.claims == nil {
			r.claims = map[string]*automationdom.Run{}
		}
		r.claims[claimKey(run.TriggerNodeID, *run.ExternalKey)] = run
	}
	if r.completeOnClaim {
		finished := time.Now()
		run.Status = automationdom.RunStatusCompleted
		run.FinishedAt = &finished
	}
	r.runs[run.ID] = run
	return run, true, nil
}

func (r *externalRunRepo) UpdateRun(_ context.Context, run *automationdom.Run) error {
	r.runs[run.ID] = run
	return nil
}

func (r *externalRunRepo) FindRunByID(_ context.Context, id uuid.UUID) (*automationdom.Run, error) {
	if run, ok := r.runs[id]; ok {
		return run, nil
	}
	return nil, automationdom.ErrRunNotFound
}

func (r *externalRunRepo) ListRunStepsByRun(_ context.Context, runID uuid.UUID) ([]*automationdom.RunStep, error) {
	return []*automationdom.RunStep{{ID: uuid.New(), RunID: runID, NodeID: r.nodes[0].ID, Status: automationdom.RunStepCompleted}}, nil
}

// newExternalRunService wires a service against miniredis so the published
// events can be read back: whether a call started a walk is exactly the
// question these tests ask, and a nil publisher would answer it with an error.
func newExternalRunService(t *testing.T, nodeConfigs ...string) (*Service, *externalRunRepo, uuid.UUID, uuid.UUID, *redis.Client) {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis.Run: %v", err)
	}
	t.Cleanup(mr.Close)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	projectID, automationID := uuid.New(), uuid.New()
	repo := &externalRunRepo{
		automation: &automationdom.Automation{ID: automationID, ProjectID: projectID, Status: automationdom.StatusActive},
		tokenID:    uuid.New(),
	}
	for _, cfg := range nodeConfigs {
		repo.nodes = append(repo.nodes, &automationdom.Node{
			ID: uuid.New(), AutomationID: automationID,
			Kind: automationdom.KindTrigger, Type: string(automationdom.TriggerAPITrigger),
			Config: json.RawMessage(cfg),
		})
	}
	svc := &Service{
		repo:      repo,
		publisher: messaging.NewPublisher(client, slog.New(slog.NewTextHandler(io.Discard, nil))),
	}
	return svc, repo, projectID, automationID, client
}

// externalTriggerPayloads returns the payload of every event appended to the
// external-trigger stream, which is the walk queue the consumer reads.
func externalTriggerPayloads(t *testing.T, client *redis.Client) []map[string]any {
	t.Helper()
	msgs, err := client.XRange(context.Background(), events.StreamAutomationExternalTriggers, "-", "+").Result()
	if err != nil {
		t.Fatalf("reading %s: %v", events.StreamAutomationExternalTriggers, err)
	}
	out := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		raw, _ := m.Values["payload"].(string)
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatalf("stream event %s is not JSON: %v", m.ID, err)
		}
		out = append(out, payload)
	}
	return out
}

func TestRunAutomation_RejectsBrokenFieldContractWithoutPublishing(t *testing.T) {
	const cfg = `{"input_fields":[{"key":"order_id","type":"string","required":true},{"key":"amount","type":"number"},{"key":"kind","type":"string","enum":["a","b"]}]}`

	cases := []struct {
		name string
		body string
	}{
		{"required field missing", `{"amount":1}`},
		{"required field null", `{"order_id":null}`},
		{"required field blank", `{"order_id":"  "}`},
		{"number field given text", `{"order_id":"A1","amount":"many"}`},
		{"value outside the enum", `{"order_id":"A1","kind":"c"}`},
		{"empty body", ``},
		{"body is not an object", `[1,2]`},
	}
	for _, c := range cases {
		svc, repo, projectID, automationID, client := newExternalRunService(t, cfg)
		_, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
			ProjectID: projectID, AutomationID: automationID, Body: json.RawMessage(c.body),
		})
		if !errors.Is(err, automationdom.ErrInputInvalid) {
			t.Fatalf("%s: expected ErrInputInvalid, got %v", c.name, err)
		}
		// The contract is refused before a run exists, so a caller that sends a
		// typo cannot leave a failed run in the history for every attempt.
		if len(repo.runs) != 0 {
			t.Fatalf("%s: no run may be created, got %d", c.name, len(repo.runs))
		}
		if n := len(externalTriggerPayloads(t, client)); n != 0 {
			t.Fatalf("%s: nothing may be published, got %d events", c.name, n)
		}
	}
}

func TestRunAutomation_UndeclaredFieldsReachTheWalk(t *testing.T) {
	svc, _, projectID, automationID, client := newExternalRunService(t,
		`{"input_fields":[{"key":"order_id","type":"string","required":true}]}`)

	outcome, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID,
		Body: json.RawMessage(`{"order_id":"A1","channel":"email","meta":{"thread":"t-9"}}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	payloads := externalTriggerPayloads(t, client)
	if len(payloads) != 1 {
		t.Fatalf("expected exactly one published event, got %d", len(payloads))
	}
	// The id the caller was answered with is the id the walk must record steps
	// against — otherwise the history is unreachable by the run_id API.
	if payloads[0]["run_id"] != outcome.RunID.String() {
		t.Fatalf("payload run_id = %v, want %s", payloads[0]["run_id"], outcome.RunID)
	}
	vars, _ := payloads[0]["event_vars"].(map[string]any)
	if vars == nil {
		t.Fatalf("event_vars missing from %v", payloads[0])
	}
	if vars["order_id"] != "A1" || vars["channel"] != "email" {
		t.Fatalf("undeclared scalars must still arrive as {{event.*}}, got %v", vars)
	}
	// A nested object has no text form to substitute on its own; it survives
	// inside the verbatim body, which is what {{event.raw}} is for.
	if _, ok := vars["meta"]; ok {
		t.Fatal("a structured value must not become a bare event var")
	}
	raw, _ := vars[automationdom.RawEventVarKey].(string)
	if !strings.Contains(raw, `"thread":"t-9"`) {
		t.Fatalf("{{event.raw}} must carry the whole body, got %q", raw)
	}
}

func TestRunAutomation_RepeatKeyReusesTheRunWithoutASecondPublish(t *testing.T) {
	svc, _, projectID, automationID, client := newExternalRunService(t,
		`{"input_fields":[{"key":"order_id","type":"string"}],"idempotency_field":"order_id"}`)
	body := json.RawMessage(`{"order_id":"A1"}`)

	first, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: body,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Duplicate {
		t.Fatal("the first call owns the claim")
	}

	second, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: body,
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.RunID != first.RunID || !second.Duplicate {
		t.Fatalf("a redelivery must return the run it started: got %+v, want duplicate of %s", second, first.RunID)
	}
	// Two events would mean the graph runs twice — the whole point of the key.
	if n := len(externalTriggerPayloads(t, client)); n != 1 {
		t.Fatalf("expected one published event for two identical calls, got %d", n)
	}
}

func TestRunAutomation_ExpiredClaimWindowStartsAFreshRun(t *testing.T) {
	svc, repo, projectID, automationID, client := newExternalRunService(t,
		`{"input_fields":[{"key":"order_id","type":"string"}],"idempotency_field":"order_id"}`)
	body := json.RawMessage(`{"order_id":"A1"}`)

	first, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: body,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Rewind the window the way a day of real time would: the next call is a
	// new occurrence of the same business case, not a retry of this one.
	released := repo.runs[first.RunID]
	expired := time.Now().Add(-time.Minute)
	released.ExternalKeyExpiresAt = &expired

	second, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: body,
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.RunID == first.RunID || second.Duplicate {
		t.Fatalf("an expired claim must not block a new run, got %+v", second)
	}
	if n := len(externalTriggerPayloads(t, client)); n != 2 {
		t.Fatalf("expected a second published event, got %d", n)
	}
}

func TestRunAutomation_WaitReturnsTheTerminalStatusAndSteps(t *testing.T) {
	svc, repo, projectID, automationID, _ := newExternalRunService(t, `{}`)
	repo.completeOnClaim = true

	outcome, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: json.RawMessage(`{}`),
		Wait: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Status != automationdom.RunStatusCompleted {
		t.Fatalf("status = %q, want completed", outcome.Status)
	}
	if len(outcome.Steps) != 1 {
		t.Fatalf("expected the step trace of a finished walk, got %d steps", len(outcome.Steps))
	}
}

func TestRunAutomation_WaitlessCallReturnsImmediatelyWhileRunning(t *testing.T) {
	svc, _, projectID, automationID, _ := newExternalRunService(t, `{}`)

	// No wait, no worker: the answer is "it started", and the caller keeps the
	// run_id to poll with. This is the async path a queue-driven integrator uses.
	outcome, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Status != automationdom.RunStatusRunning {
		t.Fatalf("status = %q, want running", outcome.Status)
	}
	if outcome.RunID == uuid.Nil {
		t.Fatal("a caller that did not wait still needs the run id")
	}
}

func TestExternalRunKey_HeaderWinsOverTheDeclaredField(t *testing.T) {
	cfg := automationdom.TriggerConfig{IdempotencyField: "order_id"}
	body := []byte(`{"order_id":"A1","attempt":7}`)

	header := "retry-of-A1"
	if got := externalRunKey(cfg, &header, body); got == nil || *got != header {
		t.Fatalf("the caller's own header is the more specific claim, got %v", got)
	}
	// Whitespace is "no header", not "a claim named ''".
	blank := "   "
	if got := externalRunKey(cfg, &blank, body); got == nil || *got != "A1" {
		t.Fatalf("expected the declared field's value, got %v", got)
	}
	if got := externalRunKey(cfg, nil, body); got == nil || *got != "A1" {
		t.Fatalf("expected A1, got %v", got)
	}
	// Numbers identify a case too, in their text form.
	if got := externalRunKey(automationdom.TriggerConfig{IdempotencyField: "attempt"}, nil, body); got == nil || *got != "7" {
		t.Fatalf("expected 7, got %v", got)
	}
	// Nothing declared, or the declared key absent, means no deduplication.
	if got := externalRunKey(automationdom.TriggerConfig{}, nil, body); got != nil {
		t.Fatalf("expected no key, got %q", *got)
	}
	if got := externalRunKey(automationdom.TriggerConfig{IdempotencyField: "missing"}, nil, body); got != nil {
		t.Fatalf("expected no key for an absent field, got %q", *got)
	}
	// A key is indexed and compared per retry, so it is bounded rather than
	// whatever the caller happened to put in the field.
	long := externalRunKey(automationdom.TriggerConfig{IdempotencyField: "order_id"}, nil,
		[]byte(`{"order_id":"`+strings.Repeat("k", automationdom.MaxEventVarValueBytes+100)+`"}`))
	if long == nil || len(*long) != automationdom.MaxEventVarValueBytes {
		t.Fatalf("expected the key truncated to the event-value cap, got %d chars", len(*long))
	}
}

func TestBuildEventVars_ScalarFormsCapsAndReservedRaw(t *testing.T) {
	declared := []automationdom.TriggerInputField{{Key: "order_id"}}

	vars, err := buildEventVars(declared, []byte(`{"order_id":"A1","amount":10,"flag":true,"gone":null,"list":[1,2]}`))
	if err != nil {
		t.Fatal(err)
	}
	if vars["order_id"] != "A1" || vars["flag"] != "true" {
		t.Fatalf("unexpected vars: %v", vars)
	}
	// 10.0 must not arrive as "10.000000" — a template that forwards the value
	// to another API would break on the formatting, not the number.
	if vars["amount"] != "10" {
		t.Fatalf("amount = %q, want 10", vars["amount"])
	}
	if _, ok := vars["gone"]; ok {
		t.Fatal("a null value carries nothing")
	}
	if _, ok := vars["list"]; ok {
		t.Fatal("a list carries nothing on its own")
	}

	// The body wins over a caller-supplied "raw" key: otherwise a payload could
	// hide itself from {{event.raw}}.
	vars, err = buildEventVars(declared, []byte(`{"raw":"forged"}`))
	if err != nil {
		t.Fatal(err)
	}
	if vars[automationdom.RawEventVarKey] != `{"raw":"forged"}` {
		t.Fatalf("raw = %q, want the verbatim body", vars[automationdom.RawEventVarKey])
	}

	// Both caps are the entry's, so they are applied here rather than trusted
	// to the transport on the one entry that happens to bound the body.
	vars, err = buildEventVars(nil, []byte(`{"big":"`+strings.Repeat("x", automationdom.MaxEventVarValueBytes+10)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(vars["big"]) != automationdom.MaxEventVarValueBytes {
		t.Fatalf("value length = %d, want the cap %d", len(vars["big"]), automationdom.MaxEventVarValueBytes)
	}
	vars, err = buildEventVars(nil, []byte(`{"raw":"`+strings.Repeat("y", automationdom.MaxRawEventVarBytes)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(vars[automationdom.RawEventVarKey]) != automationdom.MaxRawEventVarBytes {
		t.Fatalf("raw length = %d, want the cap %d", len(vars[automationdom.RawEventVarKey]), automationdom.MaxRawEventVarBytes)
	}
}

func TestBuildEventVars_NoBodyNoDeclaredFieldsYieldsNoVars(t *testing.T) {
	// A node that declares nothing accepts an empty call and the walk runs with
	// no event variables at all — exactly today's webhook, which must keep working.
	vars, err := buildEventVars(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if vars != nil {
		t.Fatalf("expected no vars, got %v", vars)
	}
	// Declared-but-optional is equally quiet: absent fields are not invented.
	vars, err = buildEventVars([]automationdom.TriggerInputField{{Key: "order_id"}}, []byte(""))
	if err != nil {
		t.Fatal(err)
	}
	if vars != nil {
		t.Fatalf("expected no vars for an empty body, got %v", vars)
	}
}

func TestHandleWebhookTrigger_TokenIsCheckedBeforeTheBody(t *testing.T) {
	svc, repo, _, _, client := newExternalRunService(t,
		`{"input_fields":[{"key":"order_id","type":"string","required":true}]}`)
	nodeID := repo.nodes[0].ID
	sum := sha256.Sum256([]byte("secret-token"))
	repo.tokenHash = hex.EncodeToString(sum[:])

	// A wrong token with a body that would also fail validation must not report
	// the validation error: that would let an unauthenticated caller map a
	// node's field contract by watching which 400 comes back.
	if _, err := svc.HandleWebhookTrigger(context.Background(), nodeID, "wrong", []byte(`{}`)); !errors.Is(err, automationdom.ErrWebhookTokenInvalid) {
		t.Fatalf("expected the token error first, got %v", err)
	}
	if len(repo.runs) != 0 {
		t.Fatal("a rejected token must not create a run")
	}

	outcomeRun, err := svc.HandleWebhookTrigger(context.Background(), nodeID, "secret-token", []byte(`{"order_id":"A1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if outcomeRun == uuid.Nil {
		t.Fatal("expected the run id the caller can poll")
	}
	payloads := externalTriggerPayloads(t, client)
	if len(payloads) != 1 || payloads[0]["run_id"] != outcomeRun.String() {
		t.Fatalf("expected one event for run %s, got %v", outcomeRun, payloads)
	}
	// A webhook never waits, so the event is queued and the call returns.
	if payloads[0]["task_id"] != nil {
		t.Fatalf("the node declares no target task, got %v", payloads[0]["task_id"])
	}
	if repo.usedTokenAt.IsZero() {
		t.Fatal("a successful call must timestamp the token")
	}
}

func TestRunAutomation_NodeSelectionAndOwnership(t *testing.T) {
	svc, _, projectID, automationID, _ := newExternalRunService(t, `{}`, `{}`)
	ctx := context.Background()

	// Two triggers and no node named: refusing beats guessing which graph fires.
	if _, err := svc.RunAutomation(ctx, automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: json.RawMessage(`{}`),
	}); !errors.Is(err, automationdom.ErrAmbiguousAPITrigger) {
		t.Fatalf("expected ErrAmbiguousAPITrigger, got %v", err)
	}

	// Naming one works, and a node from another automation is not a node.
	nodes, _ := svc.repo.ListNodesByAutomation(ctx, automationID)
	_, err := svc.RunAutomation(ctx, automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, NodeID: &nodes[0].ID, Body: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	foreign := uuid.New()
	if _, err := svc.RunAutomation(ctx, automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, NodeID: &foreign, Body: json.RawMessage(`{}`),
	}); !errors.Is(err, automationdom.ErrNodeNotFound) {
		t.Fatalf("expected a foreign node to be not found, got %v", err)
	}
	if _, err := svc.RunAutomation(ctx, automationdom.RunAutomationInput{
		ProjectID: uuid.New(), AutomationID: automationID, Body: json.RawMessage(`{}`),
	}); !errors.Is(err, automationdom.ErrNotFound) {
		t.Fatalf("expected a foreign project to be not found, got %v", err)
	}
}

func TestRunAutomation_InactiveAutomationIsReportedAsSuch(t *testing.T) {
	svc, repo, projectID, automationID, client := newExternalRunService(t, `{}`)
	repo.automation.Status = automationdom.StatusInactive

	// The authenticated caller owns this graph, so "activate it first" is
	// actionable — unlike the webhook, which stays mute about what exists.
	if _, err := svc.RunAutomation(context.Background(), automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: json.RawMessage(`{}`),
	}); !errors.Is(err, automationdom.ErrAutomationInactive) {
		t.Fatalf("expected ErrAutomationInactive, got %v", err)
	}
	if len(repo.runs) != 0 || len(externalTriggerPayloads(t, client)) != 0 {
		t.Fatal("an inactive automation must not start or queue a run")
	}
}

func TestGetRun_ServesOnlyRunsOfThatAutomation(t *testing.T) {
	svc, _, projectID, automationID, _ := newExternalRunService(t, `{}`)
	ctx := context.Background()

	outcome, err := svc.RunAutomation(ctx, automationdom.RunAutomationInput{
		ProjectID: projectID, AutomationID: automationID, Body: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := svc.GetRun(ctx, projectID, automationID, outcome.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if run.ID != outcome.RunID {
		t.Fatalf("GetRun returned %s, want %s", run.ID, outcome.RunID)
	}
	if _, err := svc.GetRun(ctx, projectID, uuid.New(), outcome.RunID); !errors.Is(err, automationdom.ErrNotFound) {
		t.Fatalf("a run must not be readable through another automation, got %v", err)
	}
}

func TestValidateInputFieldDeclarations(t *testing.T) {
	field := func(key, kind string) automationdom.TriggerInputField {
		return automationdom.TriggerInputField{Key: key, Type: kind}
	}
	ok := func(name string, fields []automationdom.TriggerInputField, idempotency string) {
		if err := validateInputFieldDeclarations(fields, idempotency); err != nil {
			t.Fatalf("%s: expected the contract to be accepted, got %v", name, err)
		}
	}
	bad := func(name string, fields []automationdom.TriggerInputField, idempotency string) {
		if err := validateInputFieldDeclarations(fields, idempotency); err == nil {
			t.Fatalf("%s: expected the contract to be rejected", name)
		} else if !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
			t.Fatalf("%s: expected ErrNodeConfigInvalid, got %v", name, err)
		}
	}

	ok("no fields declared", nil, "")
	ok("plain keys", []automationdom.TriggerInputField{field("order_id", "string"), field("n", "number")}, "")
	ok("idempotency names a declared key", []automationdom.TriggerInputField{field("order_id", "string")}, "order_id")
	bad("empty key", []automationdom.TriggerInputField{field("  ", "string")}, "")
	bad("key the template cannot substitute", []automationdom.TriggerInputField{field("order id", "string")}, "")
	bad("key with a dot", []automationdom.TriggerInputField{field("a.b", "string")}, "")
	bad("key the renderer has no character class for", []automationdom.TriggerInputField{field("order-id", "string")}, "")
	bad("reserved raw", []automationdom.TriggerInputField{field("raw", "string")}, "")
	bad("duplicate key", []automationdom.TriggerInputField{field("a", "string"), field("a", "string")}, "")
	bad("unknown type", []automationdom.TriggerInputField{field("a", "money")}, "")
	bad("options on a number", []automationdom.TriggerInputField{{Key: "a", Type: "number", Enum: []string{"1"}}}, "")
	bad("empty option", []automationdom.TriggerInputField{{Key: "a", Type: "string", Enum: []string{"x", " "}}}, "")
	bad("idempotency names an undeclared key", []automationdom.TriggerInputField{field("a", "string")}, "b")

	overCap := make([]automationdom.TriggerInputField, automationdom.MaxInputFields+1)
	for i := range overCap {
		overCap[i] = field(fmt.Sprintf("f%d", i), "string")
	}
	bad("more fields than the cap", overCap, "")

	// The same contract is enforced where it is authored, so a builder cannot
	// save a node whose first call would 400.
	svc := &Service{}
	if err := svc.validateTriggerConfig(context.Background(), uuid.Nil, automationdom.TriggerAPITrigger,
		json.RawMessage(`{"input_fields":[{"key":"order id"}]}`), true); err == nil {
		t.Fatal("validateTriggerConfig must reject an unusable key at save time")
	}
	if err := svc.validateTriggerConfig(context.Background(), uuid.Nil, automationdom.TriggerAPITrigger,
		json.RawMessage(`{"input_fields":[{"key":"order_id","type":"string"}],"idempotency_field":"order_id"}`), true); err != nil {
		t.Fatalf("a coherent contract should save: %v", err)
	}
}
