package automationsvc

// A block writes with the system's authority, so the super admin's allow-list is
// the whole of its cross-project boundary. These tests pin the save-time half:
// which config the list has to bless, which it never is asked about, and which
// nodes it never opens no matter what it says.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// crossGate is the allow-list the validation consults. asked records every
// (acting, target) pair it was queried about, so a test can prove a config that
// stays home never reaches the table.
type crossGate struct {
	granted map[uuid.UUID]bool
	asked   [][2]uuid.UUID
	err     error
}

func (g *crossGate) CanCrossProject(_ context.Context, projectID, target uuid.UUID, op string) (bool, error) {
	if op != projectdom.CrossOpTasks {
		return false, nil
	}
	g.asked = append(g.asked, [2]uuid.UUID{projectID, target})
	if g.err != nil {
		return false, g.err
	}
	return g.granted[target], nil
}

// crossTaskLookup answers the two reads a node config can trigger.
type crossTaskLookup struct {
	tasks    map[uuid.UUID]*taskdom.Task
	statuses map[uuid.UUID]*taskdom.TaskStatus
}

func (f *crossTaskLookup) FindTaskByID(_ context.Context, id uuid.UUID) (*taskdom.Task, error) {
	t, ok := f.tasks[id]
	if !ok {
		return nil, automationdom.ErrNotFound
	}
	return t, nil
}

func (f *crossTaskLookup) FindTaskStatusByID(_ context.Context, id uuid.UUID) (*taskdom.TaskStatus, error) {
	s, ok := f.statuses[id]
	if !ok {
		return nil, automationdom.ErrNotFound
	}
	return s, nil
}

// crossMemberLookup resolves project_members ids to their project.
type crossMemberLookup struct {
	members map[uuid.UUID]*projectdom.ProjectMember
}

func (f *crossMemberLookup) FindMemberByID(_ context.Context, id uuid.UUID) (*projectdom.ProjectMember, error) {
	m, ok := f.members[id]
	if !ok {
		return nil, projectdom.ErrMemberNotFound
	}
	return m, nil
}

func (f *crossMemberLookup) FindMember(context.Context, uuid.UUID, uuid.UUID) (*projectdom.ProjectMember, error) {
	return nil, projectdom.ErrMemberNotFound
}

// createConfig marshals a create_task node's config.
func createConfig(t *testing.T, cfg automationdom.ActionConfig) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal action config: %v", err)
	}
	return raw
}

// A destination that is the automation's own project is not a cross-project write:
// the list is never consulted, so an unwired build keeps working graphs unchanged.
func TestValidateCreateTask_HomeDestinationNeverAsksTheList(t *testing.T) {
	projectID := uuid.New()
	home := projectID
	svc := &Service{
		taskRepo:      &crossTaskLookup{tasks: map[uuid.UUID]*taskdom.Task{}, statuses: map[uuid.UUID]*taskdom.TaskStatus{}},
		memberRepo:    &crossMemberLookup{},
		crossProjects: &crossGate{},
	}
	for _, target := range []*uuid.UUID{nil, &home} {
		raw := createConfig(t, automationdom.ActionConfig{Create: &automationdom.TaskCreate{Title: "lead", ProjectID: target}})
		if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, raw, true); err != nil {
			t.Fatalf("project_id %v: %v", target, err)
		}
	}
	if asked := svc.crossProjects.(*crossGate).asked; len(asked) != 0 {
		t.Fatalf("list was asked %v, want no calls for a home destination", asked)
	}
}

// A foreign destination is decided by the grant and nothing else: an ungranted
// project is refused, and so is a build that never wired the gate.
func TestValidateCreateTask_ForeignDestinationNeedsTheGrant(t *testing.T) {
	projectID := uuid.New()
	target := uuid.New()
	raw := createConfig(t, automationdom.ActionConfig{Create: &automationdom.TaskCreate{Title: "lead", ProjectID: &target}})

	svc := &Service{
		taskRepo:      &crossTaskLookup{tasks: map[uuid.UUID]*taskdom.Task{}, statuses: map[uuid.UUID]*taskdom.TaskStatus{}},
		memberRepo:    &crossMemberLookup{},
		crossProjects: &crossGate{granted: map[uuid.UUID]bool{target: true}},
	}
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, raw, true); err != nil {
		t.Fatalf("expected a granted destination to save, got %v", err)
	}
	if asked := svc.crossProjects.(*crossGate).asked; len(asked) != 1 || asked[0] != [2]uuid.UUID{projectID, target} {
		t.Fatalf("asked = %v, want exactly the (acting, target) pair", asked)
	}

	svc.crossProjects = &crossGate{granted: map[uuid.UUID]bool{}}
	err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, raw, true)
	if !errors.Is(err, automationdom.ErrNodeCrossProject) {
		t.Fatalf("err = %v, want ErrNodeCrossProject for an ungranted destination", err)
	}

	svc.crossProjects = nil
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, raw, true); !errors.Is(err, automationdom.ErrNodeCrossProject) {
		t.Fatalf("err = %v, want an unwired gate to refuse", err)
	}
}

// A lookup failure is a refusal: a node saved while the list was unreadable must
// not be a node that can write anywhere.
func TestValidateCreateTask_ListFailureRefuses(t *testing.T) {
	projectID, target := uuid.New(), uuid.New()
	raw := createConfig(t, automationdom.ActionConfig{Create: &automationdom.TaskCreate{Title: "lead", ProjectID: &target}})
	svc := &Service{
		taskRepo:      &crossTaskLookup{tasks: map[uuid.UUID]*taskdom.Task{}, statuses: map[uuid.UUID]*taskdom.TaskStatus{}},
		memberRepo:    &crossMemberLookup{},
		crossProjects: &crossGate{err: errors.New("db down")},
	}
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, raw, true); err == nil {
		t.Fatal("expected a list read failure to refuse the config")
	}
}

// The destination project owns the task, so every project-scoped field the node
// names has to come from there — a status or an assignee of the acting project
// would be filed into a board that has neither.
func TestValidateCreateTask_FieldsComeFromTheDestination(t *testing.T) {
	projectID, target := uuid.New(), uuid.New()
	remoteStatus, homeStatus := uuid.New(), uuid.New()
	remoteMember, homeMember := uuid.New(), uuid.New()
	svc := &Service{
		taskRepo: &crossTaskLookup{
			tasks: map[uuid.UUID]*taskdom.Task{},
			statuses: map[uuid.UUID]*taskdom.TaskStatus{
				remoteStatus: {ID: remoteStatus, ProjectID: target},
				homeStatus:   {ID: homeStatus, ProjectID: projectID},
			},
		},
		memberRepo: &crossMemberLookup{members: map[uuid.UUID]*projectdom.ProjectMember{
			remoteMember: {ID: remoteMember, ProjectID: target},
			homeMember:   {ID: homeMember, ProjectID: projectID},
		}},
		crossProjects: &crossGate{granted: map[uuid.UUID]bool{target: true}},
	}

	ok := createConfig(t, automationdom.ActionConfig{Create: &automationdom.TaskCreate{
		Title: "lead", ProjectID: &target, StatusID: &remoteStatus, AssigneeIDs: []uuid.UUID{remoteMember},
	}})
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, ok, true); err != nil {
		t.Fatalf("expected the receiver's own status and member to validate, got %v", err)
	}

	mixed := createConfig(t, automationdom.ActionConfig{Create: &automationdom.TaskCreate{
		Title: "lead", ProjectID: &target, StatusID: &homeStatus,
	}})
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, mixed, true); !errors.Is(err, automationdom.ErrNodeCrossProject) {
		t.Fatalf("err = %v, want the acting project's status rejected in the receiver", err)
	}

	member := createConfig(t, automationdom.ActionConfig{Create: &automationdom.TaskCreate{
		Title: "lead", ProjectID: &target, ReporterID: &homeMember,
	}})
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, member, true); !errors.Is(err, automationdom.ErrNodeCrossProject) {
		t.Fatalf("err = %v, want the acting project's member rejected in the receiver", err)
	}
}

// The node cannot name two foreign projects at once: a target task in B and a
// destination of C would silently drop the parent the builder is showing.
func TestValidateCreateTask_TargetInAThirdProjectIsAConfigError(t *testing.T) {
	projectID, targetB, targetC := uuid.New(), uuid.New(), uuid.New()
	otherID := uuid.New()
	svc := &Service{
		taskRepo: &crossTaskLookup{
			tasks:    map[uuid.UUID]*taskdom.Task{otherID: {ID: otherID, ProjectID: targetB}},
			statuses: map[uuid.UUID]*taskdom.TaskStatus{},
		},
		memberRepo:    &crossMemberLookup{},
		crossProjects: &crossGate{granted: map[uuid.UUID]bool{targetB: true, targetC: true}},
	}
	raw := createConfig(t, automationdom.ActionConfig{
		Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &otherID},
		Create: &automationdom.TaskCreate{Title: "lead", ProjectID: &targetC},
	})
	err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, raw, true)
	if !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("err = %v, want ErrNodeConfigInvalid for a target and a destination in different projects", err)
	}

	// The same pair lined up is the one case where the new task does get a parent
	// abroad, so it saves.
	aligned := createConfig(t, automationdom.ActionConfig{
		Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &otherID},
		Create: &automationdom.TaskCreate{Title: "lead", ProjectID: &targetB},
	})
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, aligned, true); err != nil {
		t.Fatalf("expected a destination equal to the target's project to save, got %v", err)
	}
}

// Linking the new task to its parent needs both in one project; a top-level
// cross-project task has nothing to link to.
func TestValidateCreateTask_LinkNeedsItsParent(t *testing.T) {
	projectID, target := uuid.New(), uuid.New()
	raw := createConfig(t, automationdom.ActionConfig{Create: &automationdom.TaskCreate{
		Title: "lead", ProjectID: &target, Link: "relates_to",
	}})
	svc := &Service{
		taskRepo:      &crossTaskLookup{tasks: map[uuid.UUID]*taskdom.Task{}, statuses: map[uuid.UUID]*taskdom.TaskStatus{}},
		memberRepo:    &crossMemberLookup{},
		crossProjects: &crossGate{granted: map[uuid.UUID]bool{target: true}},
	}
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, raw, true); !errors.Is(err, automationdom.ErrNodeConfigInvalid) {
		t.Fatalf("err = %v, want the link rejected without a parent in the destination", err)
	}
	// Draft saves stay open: the builder may hold half a node while it is being
	// assembled, and the worker refuses to link at run time anyway.
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionCreateTask, raw, false); err != nil {
		t.Fatalf("expected non-strict validation to accept the node, got %v", err)
	}
}

// A write action retargeted onto a foreign task is the other door the list opens,
// and its own fields are then read from the receiver as well.
func TestValidateUpdateTask_RetargetAbroadNeedsTheGrant(t *testing.T) {
	projectID, foreign := uuid.New(), uuid.New()
	otherID, remoteStatus := uuid.New(), uuid.New()
	svc := &Service{
		taskRepo: &crossTaskLookup{
			tasks:    map[uuid.UUID]*taskdom.Task{otherID: {ID: otherID, ProjectID: foreign}},
			statuses: map[uuid.UUID]*taskdom.TaskStatus{remoteStatus: {ID: remoteStatus, ProjectID: foreign}},
		},
		memberRepo:    &crossMemberLookup{},
		crossProjects: &crossGate{granted: map[uuid.UUID]bool{foreign: true}},
	}
	raw := createConfig(t, automationdom.ActionConfig{
		Target: &automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &otherID},
		Update: &automationdom.TaskFieldUpdate{StatusID: &remoteStatus},
	})
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionUpdateTask, raw, true); err != nil {
		t.Fatalf("expected a granted foreign target to save, got %v", err)
	}
	if asked := svc.crossProjects.(*crossGate).asked; len(asked) != 1 {
		t.Fatalf("asked = %v, want exactly one list read for the pair", asked)
	}

	svc.crossProjects = &crossGate{}
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionUpdateTask, raw, true); !errors.Is(err, automationdom.ErrNodeCrossProject) {
		t.Fatalf("err = %v, want an ungranted foreign target refused", err)
	}
}

// A grant says work may be sent to another project, not that anything there may be
// read: a condition leaf keeps seeing only its own project's tasks.
func TestValidateConditionTarget_GrantDoesNotOpenARead(t *testing.T) {
	projectID, foreign := uuid.New(), uuid.New()
	otherID := uuid.New()
	svc := &Service{
		taskRepo: &crossTaskLookup{
			tasks:    map[uuid.UUID]*taskdom.Task{otherID: {ID: otherID, ProjectID: foreign}},
			statuses: map[uuid.UUID]*taskdom.TaskStatus{},
		},
		crossProjects: &crossGate{granted: map[uuid.UUID]bool{foreign: true}},
	}
	cfg, err := json.Marshal(automationdom.ConditionConfig{Branches: []automationdom.ConditionBranch{{
		Handle: "a",
		Tree: &automationdom.ConditionLeaf{
			Field:    automationdom.FieldStatus,
			Operator: automationdom.OpIsEmpty,
			Target:   &automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &otherID},
		},
	}}})
	if err != nil {
		t.Fatalf("marshal condition config: %v", err)
	}
	if err := svc.validateConditionConfig(context.Background(), projectID, cfg, true); !errors.Is(err, automationdom.ErrNodeCrossProject) {
		t.Fatalf("err = %v, want a condition leaf refused abroad even with a grant", err)
	}
	if asked := svc.crossProjects.(*crossGate).asked; len(asked) != 0 {
		t.Fatalf("asked = %v, want the list untouched by a read", asked)
	}
}

// link_task joins two tasks of one project — the task service itself says so — so
// its far end is not something a grant can move.
func TestValidateLinkAction_TargetStaysInsideTheProject(t *testing.T) {
	projectID, foreign := uuid.New(), uuid.New()
	otherID := uuid.New()
	svc := &Service{
		taskRepo: &crossTaskLookup{
			tasks:    map[uuid.UUID]*taskdom.Task{otherID: {ID: otherID, ProjectID: foreign}},
			statuses: map[uuid.UUID]*taskdom.TaskStatus{},
		},
		crossProjects: &crossGate{granted: map[uuid.UUID]bool{foreign: true}},
	}
	raw := createConfig(t, automationdom.ActionConfig{Link: &automationdom.LinkAction{
		Type: "relates_to",
		To:   automationdom.TaskTarget{Kind: automationdom.TaskTargetOther, OtherTaskID: &otherID},
	}})
	if err := svc.validateActionConfig(context.Background(), projectID, automationdom.ActionLinkTask, raw, true); !errors.Is(err, automationdom.ErrNodeCrossProject) {
		t.Fatalf("err = %v, want a foreign link target refused", err)
	}
}
