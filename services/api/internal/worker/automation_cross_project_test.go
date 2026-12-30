package worker

// The run-time half of the cross-project boundary. A block carries the system's
// authority rather than a member's IAM rights, so these tests pin that the
// allow-list is what decides a write abroad, that it is asked again on every run
// (a grant revoked after activation must stop biting today), and that a create
// filed abroad keeps the repeat guard the same-project create has always had.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// fakeCrossGate is the allow-list the walk consults; asked records every
// (acting, target) pair so a test can show a home write never reaches it.
type fakeCrossGate struct {
	granted map[uuid.UUID]bool
	asked   [][2]uuid.UUID
}

func (g *fakeCrossGate) CanCrossProject(_ context.Context, projectID, target uuid.UUID, op string) (bool, error) {
	g.asked = append(g.asked, [2]uuid.UUID{projectID, target})
	if op != projectdom.CrossOpTasks {
		return false, nil
	}
	return g.granted[target], nil
}

// fakeTaskSearcher is the destination project's title index create_task reads when
// its new task has no parent to be deduped among.
type fakeTaskSearcher struct {
	byProject map[uuid.UUID][]*taskdom.Task
	asked     []uuid.UUID
	lastQuery *string
}

func (f *fakeTaskSearcher) ListTasks(_ context.Context, projectID uuid.UUID, filter taskdom.TaskFilter, _ int, _ taskdom.TaskSort) ([]*taskdom.Task, bool, error) {
	f.asked = append(f.asked, projectID)
	f.lastQuery = filter.Search
	return f.byProject[projectID], false, nil
}

// activityOf picks one recorded entry out of the harness by type, so a test can
// assert where a write reported itself.
func activityOf(rec *fakeActivityRec, kind taskdom.ActivityType) (taskdom.RecordActivityInput, bool) {
	for _, in := range rec.recorded {
		if in.ActivityType == kind {
			return in, true
		}
	}
	return taskdom.RecordActivityInput{}, false
}

// A task filed into another project has no parent there, lands in that project's
// own records, and still leaves the run's mark on the board the automation ran on.
func TestApplyCreateTask_ForeignDestinationFilesAtTheTopLevel(t *testing.T) {
	projectID, dest := uuid.New(), uuid.New()
	walkTask := &taskdom.Task{ID: uuid.New(), ProjectID: projectID, Title: "Заявка"}
	creator := &fakeTaskCreator{}
	searcher := &fakeTaskSearcher{byProject: map[uuid.UUID][]*taskdom.Task{}}
	rec := &fakeActivityRec{}
	gate := &fakeCrossGate{granted: map[uuid.UUID]bool{dest: true}}
	c := &AutomationConsumer{
		taskRepo:      &fakeAutomationTaskReader{},
		taskCreator:   creator,
		taskSearch:    searcher,
		activityRec:   rec,
		crossProjects: gate,
		log:           discardLogger(),
	}

	applied, err := c.applyCreateTask(context.Background(), projectID, walkTask, walkTask,
		&automationdom.TaskCreate{Title: "lead", ProjectID: &dest}, "auto", nil)
	if err != nil || !applied {
		t.Fatalf("expected the create to run, got applied=%v err=%v", applied, err)
	}
	if len(creator.created) != 1 {
		t.Fatalf("created = %d, want one task", len(creator.created))
	}
	in := creator.created[0]
	if in.ProjectID != dest {
		t.Fatalf("create landed in %s, want the granted project %s", in.ProjectID, dest)
	}
	if in.ParentTaskID != nil {
		t.Fatalf("parent = %s, want none: a task cannot be a child across projects", *in.ParentTaskID)
	}
	if len(gate.asked) != 1 || gate.asked[0] != [2]uuid.UUID{projectID, dest} {
		t.Fatalf("asked = %v, want exactly the (acting, destination) pair", gate.asked)
	}
	createdEntry, ok := activityOf(rec, taskdom.ActivityTypeTaskCreated)
	if !ok || createdEntry.ProjectID != dest {
		t.Fatalf("task.created entry = %+v, want it filed in the destination project", createdEntry)
	}
	appliedEntry, ok := activityOf(rec, taskdom.ActivityTypeAutomationApplied)
	if !ok || appliedEntry.ProjectID != projectID || appliedEntry.TaskID != walkTask.ID {
		t.Fatalf("automation.applied entry = %+v, want it on the walk task in the automation's project", appliedEntry)
	}
	// The repeat guard had no children to read, so it searched the destination.
	if len(searcher.asked) != 1 || searcher.asked[0] != dest {
		t.Fatalf("search asked = %v, want the destination project", searcher.asked)
	}
	if searcher.lastQuery == nil || *searcher.lastQuery != "lead" {
		t.Fatalf("search query = %v, want the rendered title", searcher.lastQuery)
	}
}

// The same title already filed in the receiver is the duplicate a redelivered
// event would otherwise create.
func TestApplyCreateTask_ForeignDestinationSkipsAnAlreadyFiledTitle(t *testing.T) {
	projectID, dest := uuid.New(), uuid.New()
	walkTask := &taskdom.Task{ID: uuid.New(), ProjectID: projectID}
	creator := &fakeTaskCreator{}
	c := &AutomationConsumer{
		taskRepo:      &fakeAutomationTaskReader{},
		taskCreator:   creator,
		taskSearch:    &fakeTaskSearcher{byProject: map[uuid.UUID][]*taskdom.Task{dest: {{ID: uuid.New(), Title: "lead"}}}},
		crossProjects: &fakeCrossGate{granted: map[uuid.UUID]bool{dest: true}},
		log:           discardLogger(),
	}

	applied, err := c.applyCreateTask(context.Background(), projectID, walkTask, walkTask,
		&automationdom.TaskCreate{Title: "lead", ProjectID: &dest}, "auto", nil)
	if err != nil || applied {
		t.Fatalf("expected a no-op, got applied=%v err=%v", applied, err)
	}
	if len(creator.created) != 0 {
		t.Fatalf("created = %d, want none", len(creator.created))
	}
}

// Without the search the guard cannot run, and a lead-spamming automation is worse
// for the receiver than a refused step the operator can see.
func TestApplyCreateTask_ForeignDestinationWithoutTheSearchRefuses(t *testing.T) {
	projectID, dest := uuid.New(), uuid.New()
	creator := &fakeTaskCreator{}
	c := &AutomationConsumer{
		taskRepo:      &fakeAutomationTaskReader{},
		taskCreator:   creator,
		crossProjects: &fakeCrossGate{granted: map[uuid.UUID]bool{dest: true}},
		log:           discardLogger(),
	}
	if _, err := c.applyCreateTask(context.Background(), projectID, &taskdom.Task{ID: uuid.New(), ProjectID: projectID}, &taskdom.Task{ID: uuid.New(), ProjectID: projectID},
		&automationdom.TaskCreate{Title: "lead", ProjectID: &dest}, "auto", nil); err == nil {
		t.Fatal("expected a refusal when the duplicate guard has nothing to read")
	}
	if len(creator.created) != 0 {
		t.Fatalf("created = %d, want none", len(creator.created))
	}
}

// A destination that names the target task's own project keeps the parent, and the
// guard stays the cheap one: that parent's children.
func TestApplyCreateTask_ForeignParentIsKept(t *testing.T) {
	projectID, dest := uuid.New(), uuid.New()
	walkTask := &taskdom.Task{ID: uuid.New(), ProjectID: projectID}
	parent := &taskdom.Task{ID: uuid.New(), ProjectID: dest, Title: "Контур"}
	creator := &fakeTaskCreator{}
	c := &AutomationConsumer{
		taskRepo:      &fakeAutomationTaskReader{children: map[uuid.UUID][]*taskdom.Task{parent.ID: {{ID: uuid.New(), Title: "other"}}}},
		taskCreator:   creator,
		crossProjects: &fakeCrossGate{granted: map[uuid.UUID]bool{dest: true}},
		log:           discardLogger(),
	}

	applied, err := c.applyCreateTask(context.Background(), projectID, walkTask, parent,
		&automationdom.TaskCreate{Title: "lead", ProjectID: &dest}, "auto", nil)
	if err != nil || !applied {
		t.Fatalf("expected the create to run, got applied=%v err=%v", applied, err)
	}
	if len(creator.created) != 1 || creator.created[0].ParentTaskID == nil || *creator.created[0].ParentTaskID != parent.ID {
		t.Fatalf("created = %+v, want the destination's own task as parent", creator.created)
	}
}

// An ungranted destination stops before anything is filed, and so does a build that
// never wired the gate at all.
func TestApplyCreateTask_UngrantedDestinationRefuses(t *testing.T) {
	projectID, dest := uuid.New(), uuid.New()
	walkTask := &taskdom.Task{ID: uuid.New(), ProjectID: projectID}
	for name, gate := range map[string]automationCrossGate{"ungranted": &fakeCrossGate{}, "unwired": nil} {
		creator := &fakeTaskCreator{}
		c := &AutomationConsumer{
			taskRepo:      &fakeAutomationTaskReader{},
			taskCreator:   creator,
			taskSearch:    &fakeTaskSearcher{byProject: map[uuid.UUID][]*taskdom.Task{}},
			crossProjects: gate,
			log:           discardLogger(),
		}
		if _, err := c.applyCreateTask(context.Background(), projectID, walkTask, walkTask,
			&automationdom.TaskCreate{Title: "lead", ProjectID: &dest}, "auto", nil); err == nil {
			t.Fatalf("%s: expected a refusal", name)
		}
		if len(creator.created) != 0 {
			t.Fatalf("%s: created = %d, want none", name, len(creator.created))
		}
	}
}

// A create that stays home is not a cross-project write: the list is never read and
// the node behaves exactly as it did before the field existed.
func TestApplyCreateTask_HomeCreateNeverAsksTheList(t *testing.T) {
	projectID := uuid.New()
	parent := &taskdom.Task{ID: uuid.New(), ProjectID: projectID, Title: "Login page"}
	creator := &fakeTaskCreator{}
	gate := &fakeCrossGate{}
	home := projectID
	c := &AutomationConsumer{
		taskRepo:      &fakeAutomationTaskReader{},
		taskCreator:   creator,
		crossProjects: gate,
		log:           discardLogger(),
	}
	for name, target := range map[string]*uuid.UUID{"unset": nil, "own project": &home} {
		if _, err := c.applyCreateTask(context.Background(), projectID, parent, parent,
			&automationdom.TaskCreate{Title: "task", ProjectID: target}, "auto", nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(gate.asked) != 0 {
		t.Fatalf("asked = %v, want no list reads for a home create", gate.asked)
	}
	if len(creator.created) != 2 || creator.created[0].ProjectID != projectID || creator.created[1].ParentTaskID == nil {
		t.Fatalf("created = %+v, want both filed at home under the parent", creator.created)
	}
}

// A retargeted write is the second door, and the list is what opens it — again at
// run time, so a grant revoked after activation cannot keep writing.
func TestRunAction_RetargetAbroadNeedsTheGrant(t *testing.T) {
	projectID, foreign := uuid.New(), uuid.New()
	otherID := uuid.New()
	node, err := json.Marshal(automationdom.ActionConfig{
		Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &otherID},
		Update: &automationdom.TaskFieldUpdate{Tags: []string{"x"}},
	})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	run := func(t *testing.T, gate automationCrossGate) (*fakeTaskUpdater, *AutomationConsumer) {
		t.Helper()
		updater := &fakeTaskUpdater{}
		c := &AutomationConsumer{
			taskSvc: updater,
			taskRepo: &fakeAutomationTaskReader{
				byID: map[uuid.UUID]*taskdom.Task{otherID: {ID: otherID, ProjectID: foreign}},
			},
			crossProjects: gate,
			log:           discardLogger(),
		}
		return updater, c
	}

	updater, c := run(t, &fakeCrossGate{granted: map[uuid.UUID]bool{foreign: true}})
	applied, _, err := c.runAction(context.Background(), projectID, &automationdom.Node{Type: string(automationdom.ActionUpdateTask), Config: node},
		&taskdom.Task{ID: uuid.New(), ProjectID: projectID}, nil, nil, "test", uuid.New())
	if err != nil || !applied || updater.calls != 1 {
		t.Fatalf("expected the granted write to run, got applied=%v calls=%d err=%v", applied, updater.calls, err)
	}
	if asked := c.crossProjects.(*fakeCrossGate).asked; len(asked) != 1 || asked[0] != [2]uuid.UUID{projectID, foreign} {
		t.Fatalf("asked = %v, want the (acting, target) pair", asked)
	}

	updater, c = run(t, &fakeCrossGate{})
	_, _, err = c.runAction(context.Background(), projectID, &automationdom.Node{Type: string(automationdom.ActionUpdateTask), Config: node},
		&taskdom.Task{ID: uuid.New(), ProjectID: projectID}, nil, nil, "test", uuid.New())
	if err == nil {
		t.Fatal("expected an ungranted foreign target to fail the step")
	}
	if updater.calls != 0 {
		t.Fatalf("calls = %d, want the task untouched", updater.calls)
	}
}

// Several tasks of one receiver cost one list read, not one per task.
func TestRunAction_RetargetFanOutAsksTheListOncePerProject(t *testing.T) {
	projectID, foreign := uuid.New(), uuid.New()
	baseID := uuid.New()
	updater := &fakeTaskUpdater{}
	gate := &fakeCrossGate{granted: map[uuid.UUID]bool{foreign: true}}
	c := &AutomationConsumer{
		taskSvc: updater,
		taskRepo: &fakeAutomationTaskReader{
			children: map[uuid.UUID][]*taskdom.Task{baseID: {
				{ID: uuid.New(), ProjectID: foreign},
				{ID: uuid.New(), ProjectID: foreign},
			}},
		},
		crossProjects: gate,
		log:           discardLogger(),
	}
	cfg, err := json.Marshal(automationdom.ActionConfig{
		Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetChildren},
		Update: &automationdom.TaskFieldUpdate{Tags: []string{"x"}},
	})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if _, _, err := c.runAction(context.Background(), projectID, &automationdom.Node{Type: string(automationdom.ActionUpdateTask), Config: cfg},
		&taskdom.Task{ID: baseID, ProjectID: projectID}, nil, nil, "test", uuid.New()); err != nil {
		t.Fatalf("expected the granted writes to run, got %v", err)
	}
	if len(gate.asked) != 1 {
		t.Fatalf("asked = %v, want one read for two tasks of the same project", gate.asked)
	}
}

// A block that does not write task content may not reach abroad, grant or no grant:
// notify resolves its receivers from this project's members, and letting it point at
// another board would notify people the automation's project has no business there.
func TestRunAction_NonWritingBlockRefusesAForeignTarget(t *testing.T) {
	projectID, foreign := uuid.New(), uuid.New()
	otherID := uuid.New()
	cfg, err := json.Marshal(automationdom.ActionConfig{
		Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &otherID},
		Notify: &automationdom.NotifyAction{},
	})
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	c := &AutomationConsumer{
		taskRepo: &fakeAutomationTaskReader{
			byID: map[uuid.UUID]*taskdom.Task{otherID: {ID: otherID, ProjectID: foreign}},
		},
		crossProjects: &fakeCrossGate{granted: map[uuid.UUID]bool{foreign: true}},
		log:           discardLogger(),
	}
	_, _, err = c.runAction(context.Background(), projectID, &automationdom.Node{Type: string(automationdom.ActionNotify), Config: cfg},
		&taskdom.Task{ID: uuid.New(), ProjectID: projectID}, nil, nil, "test", uuid.New())
	if err == nil {
		t.Fatal("expected a block outside the writable set to refuse a foreign target")
	}
	if asked := c.crossProjects.(*fakeCrossGate).asked; len(asked) != 0 {
		t.Fatalf("asked = %v, want the list untouched by a block that may not write abroad anyway", asked)
	}
}
