package worker

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// externalTriggerRepo adds the one lookup fakePauseResumeRepo lacks — resolving
// the trigger node an external message names, which is how handleExternalTrigger
// starts. Everything else (graph, runs, steps, pauses) it inherits.
type externalTriggerRepo struct {
	*fakePauseResumeRepo
	node *automationdom.Node
}

func (f *externalTriggerRepo) FindNodeByID(context.Context, uuid.UUID) (*automationdom.Node, error) {
	return f.node, nil
}

// newExternalTriggerFixture wires a trigger -> update_task graph whose action
// stamps the activation's own order field onto the task, so a test can tell
// whether the run adopted the caller's id and whether {{event.*}} survived to the
// templates that needed them.
func newExternalTriggerFixture(t *testing.T) (c *AutomationConsumer, repo *externalTriggerRepo, updater *fakeTaskUpdater, trigger *automationdom.Node, task *taskdom.Task) {
	t.Helper()
	automationID := uuid.New()
	trigger = &automationdom.Node{
		ID: uuid.New(), AutomationID: automationID,
		Kind: automationdom.KindTrigger, Type: string(automationdom.TriggerAPITrigger),
	}
	updateCfg, err := json.Marshal(automationdom.ActionConfig{Update: &automationdom.TaskFieldUpdate{
		Title: "order {{event.order_id}}",
	}})
	if err != nil {
		t.Fatal(err)
	}
	action := &automationdom.Node{
		ID: uuid.New(), AutomationID: automationID,
		Kind: automationdom.KindAction, Type: string(automationdom.ActionUpdateTask), Config: updateCfg,
	}
	edge := &automationdom.Edge{ID: uuid.New(), AutomationID: automationID, SourceNodeID: trigger.ID, TargetNodeID: action.ID}

	repo = &externalTriggerRepo{
		fakePauseResumeRepo: &fakePauseResumeRepo{
			automation: &automationdom.Automation{ID: automationID, Status: automationdom.StatusActive},
			nodes:      []*automationdom.Node{trigger, action},
			edges:      []*automationdom.Edge{edge},
		},
		node: trigger,
	}
	task = &taskdom.Task{ID: uuid.New()}
	taskReader := &fakeAutomationTaskReader{byID: map[uuid.UUID]*taskdom.Task{task.ID: task}}
	c, client := newTestConsumerWithRedis(t, repo, taskReader, nil)
	t.Cleanup(func() { _ = client.Close() })
	updater = &fakeTaskUpdater{}
	c.taskSvc = updater
	return c, repo, updater, trigger, task
}

func externalTriggerMessage(payload map[string]any) redis.XMessage {
	raw, _ := json.Marshal(payload)
	return redis.XMessage{ID: "1-1", Values: map[string]any{
		"type":    "automation.api_trigger.fired",
		"payload": string(raw),
	}}
}

// TestHandleExternalTrigger_AdoptsTheRunTheEntryCreated is the reason the run row
// moved to the entry point: the id returned to the caller has to be the id the
// walk writes its steps under, or the history the caller polls is empty.
func TestHandleExternalTrigger_AdoptsTheRunTheEntryCreated(t *testing.T) {
	c, repo, updater, trigger, task := newExternalTriggerFixture(t)
	runID := uuid.New()
	if err := repo.CreateRun(context.Background(), &automationdom.Run{
		ID: runID, AutomationID: trigger.AutomationID, TriggerNodeID: trigger.ID,
		Status: automationdom.RunStatusRunning, StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	c.handleExternalTrigger(externalTriggerMessage(map[string]any{
		"node_id": trigger.ID.String(), "automation_id": trigger.AutomationID.String(),
		"project_id": uuid.New().String(), "task_id": task.ID.String(),
		"run_id":     runID.String(),
		"event_vars": map[string]string{"order_id": "A1", automationdom.RawEventVarKey: `{"order_id":"A1"}`},
	}))

	if len(repo.runs) != 1 {
		t.Fatalf("the walk must reuse the row the entry point claimed, got %d rows", len(repo.runs))
	}
	if run := repo.runs[runID]; run == nil || run.Status != automationdom.RunStatusCompleted {
		t.Fatalf("expected the caller's run to finalize, got %+v", run)
	}
	if len(repo.runSteps) == 0 {
		t.Fatal("expected the walk to record its steps")
	}
	for _, s := range repo.runSteps {
		if s.RunID != runID {
			t.Fatalf("step %s recorded against run %s, want %s", s.ID, s.RunID, runID)
		}
	}
	// The activation's fields reached the block that consumed them.
	if updater.calls != 1 || updater.lastInput.Title != "order A1" {
		t.Fatalf("{{event.order_id}} must substitute into the action's template, got %q", updater.lastInput.Title)
	}
}

// TestHandleExternalTrigger_MessageWithoutRunIDKeepsTheOldShape is the rollout
// compatibility case: a message queued by an earlier API version carries no
// run_id, and the walk must still run — minting its own row rather than dropping
// the activation over a missing field.
func TestHandleExternalTrigger_MessageWithoutRunIDKeepsTheOldShape(t *testing.T) {
	c, repo, updater, trigger, task := newExternalTriggerFixture(t)

	c.handleExternalTrigger(externalTriggerMessage(map[string]any{
		"node_id": trigger.ID.String(), "automation_id": trigger.AutomationID.String(),
		"project_id": uuid.New().String(), "task_id": task.ID.String(),
	}))

	if len(repo.runs) != 1 {
		t.Fatalf("expected the walk to create the row itself, got %d", len(repo.runs))
	}
	var created *automationdom.Run
	for _, r := range repo.runs {
		created = r
	}
	if created.Status != automationdom.RunStatusCompleted {
		t.Fatalf("expected the self-created run to finalize, got %q", created.Status)
	}
	if updater.calls != 1 {
		t.Fatalf("expected the action to run with no event vars, got %d calls", updater.calls)
	}
	// With nothing substituted, the placeholder stays visible rather than
	// silently becoming an empty title.
	if updater.lastInput.Title != "order {{event.order_id}}" {
		t.Fatalf("an unsubstituted template must stay literal, got %q", updater.lastInput.Title)
	}
}

// TestHandleExternalTrigger_UnparseableRunIDFallsBackToANewRow keeps a malformed
// field from costing an activation: the caller's id was already answered with, so
// this run becomes unreachable by id — but the work still happens.
func TestHandleExternalTrigger_UnparseableRunIDFallsBackToANewRow(t *testing.T) {
	c, repo, updater, trigger, task := newExternalTriggerFixture(t)

	c.handleExternalTrigger(externalTriggerMessage(map[string]any{
		"node_id": trigger.ID.String(), "automation_id": trigger.AutomationID.String(),
		"project_id": uuid.New().String(), "task_id": task.ID.String(),
		"run_id": "not-a-uuid",
	}))

	if len(repo.runs) != 1 || updater.calls != 1 {
		t.Fatalf("expected one fresh run and one action, got %d runs, %d calls", len(repo.runs), updater.calls)
	}
}

// TestExecuteExternalRun_SettlesARowItWillNeverUse is the other half of handing
// the caller an id: when the graph turns out not to run (deactivated mid-flight),
// the row the entry point created must not stay "running" forever.
func TestExecuteExternalRun_SettlesARowItWillNeverUse(t *testing.T) {
	c, repo, _, trigger, task := newExternalTriggerFixture(t)
	repo.automation.Status = automationdom.StatusInactive
	runID := uuid.New()
	if err := repo.CreateRun(context.Background(), &automationdom.Run{
		ID: runID, Status: automationdom.RunStatusRunning, StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	if err := c.executeExternalRun(context.Background(), uuid.New(), trigger, task, nil, &runID); err != nil {
		t.Fatal(err)
	}
	if run := repo.runs[runID]; run.Status != automationdom.RunStatusCompleted || run.FinishedAt == nil {
		t.Fatalf("an unused claimed run must be closed out, got %+v", run)
	}
}

func TestTemplateVarsCarriesActivationFieldsAndRawBody(t *testing.T) {
	runID := uuid.New()
	body := `{"order_id":"A1","nested":{"a":1}}`
	w := &walker{
		automationName: "intake",
		runID:          runID,
		eventVars:      map[string]string{"order_id": "A1", automationdom.RawEventVarKey: body},
	}

	vars := w.templateVars(context.Background())
	if vars["event.order_id"] != "A1" {
		t.Fatalf("event.order_id = %q", vars["event.order_id"])
	}
	// A payload whose shape nobody declared still reaches a block that forwards
	// the whole message, because the raw body is one of the vars.
	if vars["event.raw"] != body {
		t.Fatalf("event.raw = %q, want the verbatim body", vars["event.raw"])
	}
	if vars["automation.run_id"] != runID.String() {
		t.Fatalf("automation.run_id = %q, want the adopted %s", vars["automation.run_id"], runID)
	}
}

// TestEvaluateLeaf_EventFieldReadsActivationFields covers the third run-scoped
// condition group. The consumer is nil on purpose: an event leaf may never fall
// back to reading a task, Target included.
func TestEvaluateLeaf_EventFieldReadsActivationFields(t *testing.T) {
	w := &walker{eventVars: map[string]string{"order_id": "A1", "amount": "15000"}}

	ok, err := w.evaluateLeaf(context.Background(), &automationdom.ConditionLeaf{
		Field: automationdom.FieldEvent, FieldKey: "order_id",
		Operator: automationdom.OpEquals, Value: "A1",
		Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetChildren},
	})
	if err != nil || !ok {
		t.Fatalf("expected order_id == A1 to match without consulting a task, got %v, %v", ok, err)
	}

	ok, err = w.evaluateLeaf(context.Background(), &automationdom.ConditionLeaf{
		Field: automationdom.FieldEvent, FieldKey: "amount",
		Operator: automationdom.OpGreaterThan, Value: float64(10000),
	})
	if err != nil || !ok {
		t.Fatalf("expected the numeric branch to compare as a number, got %v, %v", ok, err)
	}

	ok, err = w.evaluateLeaf(context.Background(), &automationdom.ConditionLeaf{
		Field: automationdom.FieldEvent, FieldKey: "coupon", Operator: automationdom.OpIsEmpty,
	})
	if err != nil || !ok {
		t.Fatalf("a field nobody sent must satisfy is_empty, got %v, %v", ok, err)
	}
}

// TestWalk_ConditionRoutesOnAnActivationField is the business case the third
// group exists for: one webhook serving several kinds of message, the graph
// choosing which branch to run from what the caller sent.
func TestWalk_ConditionRoutesOnAnActivationField(t *testing.T) {
	updater := &fakeTaskUpdater{}
	c := &AutomationConsumer{repo: &fakeCronRepo{}, taskSvc: updater, log: discardLogger()}

	condCfg, _ := json.Marshal(automationdom.ConditionConfig{Branches: []automationdom.ConditionBranch{
		{Handle: "big", Tree: &automationdom.ConditionLeaf{
			Field: automationdom.FieldEvent, FieldKey: "amount", Operator: automationdom.OpGreaterThan, Value: float64(10000),
		}},
		{Handle: "small", Tree: &automationdom.ConditionLeaf{
			Field: automationdom.FieldEvent, FieldKey: "amount", Operator: automationdom.OpLessThan, Value: float64(10000),
		}},
	}})
	condition := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindCondition, Type: automationdom.ConditionNodeType, Config: condCfg}

	bigCfg, _ := json.Marshal(automationdom.ActionConfig{Update: &automationdom.TaskFieldUpdate{Tags: []string{"vip"}}})
	big := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionUpdateTask), Config: bigCfg}
	smallCfg, _ := json.Marshal(automationdom.ActionConfig{Update: &automationdom.TaskFieldUpdate{Tags: []string{"standard"}}})
	small := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionUpdateTask), Config: smallCfg}

	bigHandle, smallHandle := "big", "small"
	w := &walker{
		consumer:  c,
		task:      &taskdom.Task{ID: uuid.New()},
		eventVars: map[string]string{"amount": "15000"},
		runID:     uuid.New(),
		nodesByID: map[uuid.UUID]*automationdom.Node{condition.ID: condition, big.ID: big, small.ID: small},
		outgoing: map[uuid.UUID][]*automationdom.Edge{condition.ID: {
			{ID: uuid.New(), SourceNodeID: condition.ID, SourceHandle: &bigHandle, TargetNodeID: big.ID},
			{ID: uuid.New(), SourceNodeID: condition.ID, SourceHandle: &smallHandle, TargetNodeID: small.ID},
		}},
		visited: map[uuid.UUID]bool{},
	}
	w.walk(context.Background(), condition.ID)

	if updater.calls != 1 {
		t.Fatalf("expected exactly one branch to apply, got %d", updater.calls)
	}
	if updater.lastInput.Tags == nil || !slices.Equal(*updater.lastInput.Tags, []string{"vip"}) {
		t.Fatalf("a 15000 order must take the big branch, got tags %v", updater.lastInput.Tags)
	}
}

// TestWalkContext_SurvivesAPauseWithTheActivationFields keeps the promise the
// activation fields make across a wait or an agent conversation: the walk
// snapshots them into the stored context, and a walker rebuilt from it templates
// them again.
func TestWalkContext_SurvivesAPauseWithTheActivationFields(t *testing.T) {
	task := &taskdom.Task{ID: uuid.New()}
	w := &walker{
		task:      task,
		eventVars: map[string]string{"order_id": "A1", automationdom.RawEventVarKey: `{"order_id":"A1"}`},
		runID:     uuid.New(),
		visited:   map[uuid.UUID]bool{},
	}

	ctx := w.walkContext()
	if ctx.TaskID == nil || *ctx.TaskID != task.ID {
		t.Fatalf("the snapshot lost its task, got %+v", ctx.TaskID)
	}
	if ctx.EventVars["order_id"] != "A1" || !strings.Contains(ctx.EventVars[automationdom.RawEventVarKey], "A1") {
		t.Fatalf("a paused walk must store the activation fields, got %v", ctx.EventVars)
	}
	restored := &walker{eventVars: ctx.EventVars}
	if got := restored.templateVars(context.Background())["event.order_id"]; got != "A1" {
		t.Fatalf("resuming from the stored context lost the fields, got %q", got)
	}
}
