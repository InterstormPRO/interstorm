package worker

// Task-less walks: a trigger with no target task_id (api_trigger, cron,
// predecessor_done) can branch on event/document fields, create a top-level
// task in this or another project, and notify explicit members — none of
// which needs a task anchor. These tests pin both the walk's behavior and the
// defensive guard that still refuses nodes that really need a task.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// tasklessWalkFixture builds a taskless walk over condition → create_task →
// notify, with everything the handlers touch faked.
type tasklessWalkFixture struct {
	projectID uuid.UUID
	dest      uuid.UUID
	memberID  uuid.UUID
	repo      *fakeCronRepo
	creator   *fakeTaskCreator
	searcher  *fakeTaskSearcher
	notifier  *fakeNotifier
	gate      *fakeCrossGate
	condition *automationdom.Node
	create    *automationdom.Node
	notify    *automationdom.Node
}

func newTasklessWalkFixture(t *testing.T) *tasklessWalkFixture {
	t.Helper()
	f := &tasklessWalkFixture{
		projectID: uuid.New(),
		dest:      uuid.New(),
		memberID:  uuid.New(),
		repo:      &fakeCronRepo{},
		creator:   &fakeTaskCreator{},
		searcher:  &fakeTaskSearcher{byProject: map[uuid.UUID][]*taskdom.Task{}},
		notifier:  &fakeNotifier{},
		gate:      &fakeCrossGate{granted: map[uuid.UUID]bool{}},
	}
	f.gate.granted[f.dest] = true

	condCfg, err := json.Marshal(automationdom.ConditionConfig{Branches: []automationdom.ConditionBranch{
		{Handle: "lead", Tree: &automationdom.ConditionLeaf{
			Field: automationdom.FieldEvent, FieldKey: "kind", Operator: automationdom.OpEquals, Value: "lead",
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.condition = &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindCondition, Type: automationdom.ConditionNodeType, Config: condCfg}

	dueCfg, err := json.Marshal(automationdom.ActionConfig{Create: &automationdom.TaskCreate{
		Title:     "{{event.name}} — заявка",
		ProjectID: &f.dest,
		Dynamic:   map[string]automationdom.DynamicValue{"due_date": {Source: automationdom.DynamicSourceNow, OffsetDays: ptr(0)}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.create = &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionCreateTask), Config: dueCfg}

	notifyCfg, err := json.Marshal(automationdom.ActionConfig{Notify: &automationdom.NotifyAction{
		MemberIDs: []uuid.UUID{f.memberID},
		Message:   "Новая заявка: {{event.name}}",
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.notify = &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionNotify), Config: notifyCfg}
	return f
}

func (f *tasklessWalkFixture) walk(t *testing.T, eventVars map[string]string) {
	t.Helper()
	c := &AutomationConsumer{
		repo:          f.repo,
		taskRepo:      &fakeAutomationTaskReader{},
		taskCreator:   f.creator,
		taskSearch:    f.searcher,
		notifier:      f.notifier,
		crossProjects: f.gate,
		log:           discardLogger(),
	}
	matchHandle := "lead"
	w := &walker{
		consumer:       c,
		projectID:      f.projectID,
		automationName: "auto",
		runID:          uuid.New(),
		task:           nil,
		eventVars:      eventVars,
		nodesByID: map[uuid.UUID]*automationdom.Node{
			f.condition.ID: f.condition,
			f.create.ID:    f.create,
			f.notify.ID:    f.notify,
		},
		outgoing: map[uuid.UUID][]*automationdom.Edge{
			f.condition.ID: {{ID: uuid.New(), SourceNodeID: f.condition.ID, SourceHandle: &matchHandle, TargetNodeID: f.create.ID}},
			f.create.ID:    {{ID: uuid.New(), SourceNodeID: f.create.ID, TargetNodeID: f.notify.ID}},
		},
		visited: map[uuid.UUID]bool{},
	}
	w.walk(context.Background(), f.condition.ID)
}

func TestWalk_TasklessEventConditionCreatesTopLevelTaskAndNotifiesMembers(t *testing.T) {
	f := newTasklessWalkFixture(t)
	f.walk(t, map[string]string{"kind": "lead", "name": "Иван"})

	if len(f.creator.created) != 1 {
		t.Fatalf("created = %d, want one task", len(f.creator.created))
	}
	in := f.creator.created[0]
	if in.ProjectID != f.dest {
		t.Fatalf("create landed in %s, want the granted destination %s", in.ProjectID, f.dest)
	}
	if in.ParentTaskID != nil {
		t.Fatalf("parent = %s, want none in a taskless walk", *in.ParentTaskID)
	}
	if in.Title != "Иван — заявка" {
		t.Fatalf("title = %q, want the rendered event name", in.Title)
	}
	if in.DueDate == nil {
		t.Fatal("expected due_date to be materialised from source \"now\"")
	}
	today := time.Now()
	if in.DueDate.Year() != today.Year() || in.DueDate.YearDay() != today.YearDay() {
		t.Fatalf("due_date = %v, want today (%v)", in.DueDate, today)
	}
	if len(f.gate.asked) != 1 || f.gate.asked[0] != [2]uuid.UUID{f.projectID, f.dest} {
		t.Fatalf("allow-list asked = %v, want (acting, destination)", f.gate.asked)
	}

	if len(f.notifier.got) != 1 {
		t.Fatalf("notified = %d, want one member", len(f.notifier.got))
	}
	got := f.notifier.got[0]
	if got.RecipientMemberID != f.memberID || got.ProjectID != f.projectID {
		t.Fatalf("notify = %+v, want the explicit member in the automation's project", got)
	}
	if got.Message != "Новая заявка: Иван" {
		t.Fatalf("message = %q, want the rendered template", got.Message)
	}
	if got.TaskID != uuid.Nil {
		t.Fatalf("task_id = %s, want none on a taskless notify", got.TaskID)
	}

	if len(f.repo.createdRunSteps) != 3 {
		t.Fatalf("run steps = %d, want condition, create_task and notify", len(f.repo.createdRunSteps))
	}
	for _, step := range f.repo.createdRunSteps {
		if step.Status != automationdom.RunStepCompleted {
			t.Fatalf("step %s status = %s, want completed (err %q)", step.NodeID, step.Status, step.Error)
		}
	}
}

func TestWalk_TasklessCreateTaskIsGuardedAgainstDuplicates(t *testing.T) {
	f := newTasklessWalkFixture(t)
	f.searcher.byProject[f.dest] = []*taskdom.Task{{ID: uuid.New(), Title: "Иван — заявка"}}
	f.walk(t, map[string]string{"kind": "lead", "name": "Иван"})

	if len(f.creator.created) != 0 {
		t.Fatalf("created = %d, want none: the destination already has the exact title", len(f.creator.created))
	}
	sawSkippedCreate := false
	for _, step := range f.repo.createdRunSteps {
		if step.NodeID == f.create.ID && step.Status == automationdom.RunStepSkipped {
			sawSkippedCreate = true
		}
	}
	if !sawSkippedCreate {
		t.Fatal("expected the create_task step to be recorded as skipped")
	}
	// The walk continues past the skipped create to the notify node.
	if len(f.notifier.got) != 1 {
		t.Fatalf("notified = %d, want the notify node to still run", len(f.notifier.got))
	}
}

func TestWalk_TasklessNotifyWithRoleRecipientsFailsStepInsteadOfPanicking(t *testing.T) {
	cfg, _ := json.Marshal(automationdom.ActionConfig{Notify: &automationdom.NotifyAction{
		Recipients: []string{automationdom.RecipientAssignees},
		Message:    "done",
	}})
	notify := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionNotify), Config: cfg}
	repo := &fakeCronRepo{}
	w := &walker{
		consumer:  &AutomationConsumer{repo: repo, log: discardLogger()},
		task:      nil,
		nodesByID: map[uuid.UUID]*automationdom.Node{notify.ID: notify},
		outgoing:  map[uuid.UUID][]*automationdom.Edge{},
		visited:   map[uuid.UUID]bool{},
	}
	w.walk(context.Background(), notify.ID)
	if len(repo.createdRunSteps) != 1 || repo.createdRunSteps[0].Status != automationdom.RunStepFailed {
		t.Fatal("expected a taskless walk reaching notify with role recipients to fail its step")
	}
}

func TestWalk_TasklessCreateTaskWithLinkFailsStep(t *testing.T) {
	cfg, _ := json.Marshal(automationdom.ActionConfig{Create: &automationdom.TaskCreate{
		Title: "lead",
		Link:  "blocks",
	}})
	create := &automationdom.Node{ID: uuid.New(), Kind: automationdom.KindAction, Type: string(automationdom.ActionCreateTask), Config: cfg}
	repo := &fakeCronRepo{}
	w := &walker{
		consumer:  &AutomationConsumer{repo: repo, log: discardLogger()},
		task:      nil,
		nodesByID: map[uuid.UUID]*automationdom.Node{create.ID: create},
		outgoing:  map[uuid.UUID][]*automationdom.Edge{},
		visited:   map[uuid.UUID]bool{},
	}
	w.walk(context.Background(), create.ID)
	if len(repo.createdRunSteps) != 1 || repo.createdRunSteps[0].Status != automationdom.RunStepFailed {
		t.Fatal("expected a taskless walk reaching create_task with a link to fail its step")
	}
}

func TestApplyNotify_TasklessUsesOnlyMemberIDs(t *testing.T) {
	f := newTasklessWalkFixture(t)
	c := &AutomationConsumer{notifier: f.notifier, taskRepo: &fakeAutomationTaskReader{}}
	applied, err := c.applyNotify(context.Background(), f.projectID, nil, &automationdom.NotifyAction{
		MemberIDs: []uuid.UUID{f.memberID},
		Message:   "hello",
	}, nil)
	if err != nil || !applied {
		t.Fatalf("expected taskless notify applied, got %v, %v", applied, err)
	}
	if len(f.notifier.got) != 1 || f.notifier.got[0].TaskID != uuid.Nil {
		t.Fatalf("notify = %+v, want one notification with no task id", f.notifier.got)
	}

	applied, err = c.applyNotify(context.Background(), f.projectID, nil, &automationdom.NotifyAction{
		Recipients: []string{automationdom.RecipientReporter},
		Message:    "hello",
	}, nil)
	if err == nil || applied {
		t.Fatalf("expected a role recipient with no task to be refused, got %v, %v", applied, err)
	}
}

func TestMaterializeFields_TasklessDynamicTaskAndParentAreUnset(t *testing.T) {
	c := &AutomationConsumer{taskRepo: &fakeAutomationTaskReader{}}
	fu, err := c.materializeFields(context.Background(), nil, nil, &automationdom.TaskFieldUpdate{
		Dynamic: map[string]automationdom.DynamicValue{
			"due_date":     {Source: automationdom.DynamicSourceNow, OffsetDays: ptr(0)},
			"assignee_ids": {Source: automationdom.DynamicSourceTask},
			"tags":         {Source: automationdom.DynamicSourceParent},
		},
	}, nil)
	if err != nil {
		t.Fatalf("materializeFields: %v", err)
	}
	if fu.DueDate == nil {
		t.Fatal("expected due_date from source \"now\" to be set")
	}
	if len(fu.AssigneeIDs) != 0 || len(fu.Tags) != 0 {
		t.Fatalf("assignee_ids = %v, tags = %v, want both unset when there is no task or parent", fu.AssigneeIDs, fu.Tags)
	}
}
