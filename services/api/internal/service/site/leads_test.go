package sitesvc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// -------------------------------------------------------------------------
// Fake collaborators for the lead intake (slices D/H)
// -------------------------------------------------------------------------

// fakeLeadAutomations implements leadAutomations, recording what the intake
// provisioned. Errors abort provisioning at the stage they are set on.
type fakeLeadAutomations struct {
	// Graph is what GetAutomation returns — nil makes inboxTaskIDFor fall
	// back to "no inbox link", never an error.
	Graph *automationdom.Graph

	createdAutos []automationdom.CreateAutomationInput
	runs         []*automationdom.Run
	lastLimit    int
	nodes        []*automationdom.Node
	edges        []*automationdom.Edge
	activated    int
	deactivated  []uuid.UUID
	tokenCalls   int
	mintedToken  string
	// autos is what ListAutomations answers — the destination picker's feed.
	autos []*automationdom.Automation

	createAutoErr    error
	addNodeErr       error
	addEdgeErr       error
	activateErr      error
	deactivateErr    error
	tokenErr         error
	listRunsErr      error
	listAutosErr     error
	getAutomationErr error
}

func (f *fakeLeadAutomations) CreateAutomation(_ context.Context, in automationdom.CreateAutomationInput) (*automationdom.Automation, error) {
	if f.createAutoErr != nil {
		return nil, f.createAutoErr
	}
	f.createdAutos = append(f.createdAutos, in)
	return &automationdom.Automation{ID: uuid.New(), ProjectID: in.ProjectID, Name: in.Name}, nil
}

func (f *fakeLeadAutomations) AddNode(_ context.Context, _, automationID uuid.UUID, in automationdom.AddNodeInput) (*automationdom.Node, error) {
	if f.addNodeErr != nil {
		return nil, f.addNodeErr
	}
	n := &automationdom.Node{
		ID:           uuid.New(),
		AutomationID: automationID,
		Kind:         in.Kind,
		Type:         in.Type,
		Config:       in.Config,
	}
	f.nodes = append(f.nodes, n)
	return n, nil
}

func (f *fakeLeadAutomations) AddEdge(_ context.Context, _, _ uuid.UUID, in automationdom.AddEdgeInput) (*automationdom.Edge, error) {
	if f.addEdgeErr != nil {
		return nil, f.addEdgeErr
	}
	e := &automationdom.Edge{
		ID:           uuid.New(),
		SourceNodeID: in.SourceNodeID,
		SourceHandle: in.SourceHandle,
		TargetNodeID: in.TargetNodeID,
	}
	f.edges = append(f.edges, e)
	return e, nil
}

func (f *fakeLeadAutomations) Activate(_ context.Context, _, automationID uuid.UUID) (*automationdom.Automation, error) {
	if f.activateErr != nil {
		return nil, f.activateErr
	}
	f.activated++
	return &automationdom.Automation{ID: automationID}, nil
}

func (f *fakeLeadAutomations) Deactivate(_ context.Context, _, automationID uuid.UUID) (*automationdom.Automation, error) {
	if f.deactivateErr != nil {
		return nil, f.deactivateErr
	}
	f.deactivated = append(f.deactivated, automationID)
	return &automationdom.Automation{ID: automationID}, nil
}

func (f *fakeLeadAutomations) GetAutomation(_ context.Context, _ uuid.UUID, _ uuid.UUID) (*automationdom.Graph, error) {
	if f.getAutomationErr != nil {
		return nil, f.getAutomationErr
	}
	return f.Graph, nil
}

func (f *fakeLeadAutomations) GenerateWebhookToken(_ context.Context, _, _, nodeID uuid.UUID, _ automationdom.WebhookTokenActor) (*automationdom.WebhookToken, string, error) {
	if f.tokenErr != nil {
		return nil, "", f.tokenErr
	}
	f.tokenCalls++
	f.mintedToken = "tok-" + uuid.NewString()
	return &automationdom.WebhookToken{ID: uuid.New(), NodeID: nodeID}, f.mintedToken, nil
}

func (f *fakeLeadAutomations) ListAutomations(_ context.Context, _ uuid.UUID, _ *automationdom.Status, _ *string, _ *string, _ int) ([]*automationdom.Automation, bool, error) {
	if f.listAutosErr != nil {
		return nil, false, f.listAutosErr
	}
	return f.autos, false, nil
}

func (f *fakeLeadAutomations) ListRuns(_ context.Context, _ uuid.UUID, _ uuid.UUID, _ *string, limit int) ([]*automationdom.Run, bool, error) {
	if f.listRunsErr != nil {
		return nil, false, f.listRunsErr
	}
	f.lastLimit = limit
	return f.runs, false, nil
}

// fakeLeadTasks records the inbox task creation.
type fakeLeadTasks struct {
	created []taskdom.CreateTaskInput
	err     error
}

func (f *fakeLeadTasks) CreateTask(_ context.Context, in taskdom.CreateTaskInput) (*taskdom.Task, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.created = append(f.created, in)
	return &taskdom.Task{ID: uuid.New(), ProjectID: in.ProjectID, Title: in.Title}, nil
}

// memberKey indexes fakeLeadMembers by (project, account).
type memberKey struct {
	projectID uuid.UUID
	accountID uuid.UUID
}

// fakeLeadMembers implements leadMembers over an explicit membership map —
// an account missing from the map is not a member (ErrMemberNotFound).
type fakeLeadMembers struct {
	members map[memberKey]*projectdom.ProjectMember
	err     error
}

func (f *fakeLeadMembers) addMember(projectID, accountID uuid.UUID) *projectdom.ProjectMember {
	m := &projectdom.ProjectMember{ID: uuid.New(), ProjectID: projectID, AccountID: accountID}
	f.members[memberKey{projectID: projectID, accountID: accountID}] = m
	return m
}

func (f *fakeLeadMembers) FindMember(_ context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error) {
	if f.err != nil {
		return nil, f.err
	}
	if m, ok := f.members[memberKey{projectID: projectID, accountID: accountID}]; ok {
		return m, nil
	}
	return nil, projectdom.ErrMemberNotFound
}

// fakeLeadCross is the cross-project allow-list the routing consults. A test that
// wants the refusal replaces svc.leadsCross; the harness wires an allowing one so
// the lead tests keep testing leads.
type fakeLeadCross struct {
	// deny answers ErrCrossProjectNotAllowed for a target instead of granting it.
	deny bool
	// asked records the (project, target) pairs the routing checked, so a test can
	// prove the same-project write never reaches the list.
	asked [][2]uuid.UUID
}

func (f *fakeLeadCross) EnsureCrossProject(_ context.Context, projectID, targetProjectID uuid.UUID, _ string) error {
	f.asked = append(f.asked, [2]uuid.UUID{projectID, targetProjectID})
	if f.deny {
		return projectdom.ErrCrossProjectNotAllowed
	}
	return nil
}

// fakeLeadTaskTypes implements leadTaskTypes over an explicit catalog per
// project, so a test can say which types a receiver owns.
type fakeLeadTaskTypes struct {
	byProject map[uuid.UUID][]*taskdom.TaskType
	err       error
}

func (f *fakeLeadTaskTypes) ListTaskTypes(_ context.Context, projectID uuid.UUID) ([]*taskdom.TaskType, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.byProject[projectID], nil
}

// fakeLeadMailboxes implements leadMailboxes over an explicit list. Like the
// real service it answers with the project's own mailboxes plus the
// workspace-wide ones, leaving the caller's project filter to decide.
type fakeLeadMailboxes struct {
	boxes []*maildom.Mailbox
	err   error
}

func (f *fakeLeadMailboxes) ListMailboxes(_ context.Context, projectID uuid.UUID) ([]*maildom.Mailbox, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []*maildom.Mailbox
	for _, box := range f.boxes {
		if box == nil {
			continue
		}
		if box.ProjectID == nil || *box.ProjectID == projectID {
			out = append(out, box)
		}
	}
	return out, nil
}

// firstSiteID returns the single site's ID from the fake repo — every test
// above builds its service with exactly one site.
func firstSiteID(repo *fakeSiteRepo) uuid.UUID {
	for id := range repo.sites {
		return id
	}
	return uuid.Nil
}

// mainFormOf returns the site's 'main' form — the row the /leads wrappers have
// served since migration 000152. Nil when nothing has provisioned it yet.
func mainFormOf(repo *fakeSiteRepo, siteID uuid.UUID) *sitedom.SiteForm {
	for _, id := range repo.formOrder[siteID] {
		if form := repo.forms[id]; form.Slug == mainFormSlug {
			return form
		}
	}
	return nil
}

// newLeadsService returns a site service over fake repos with the lead
// collaborators wired, plus the fakes themselves for assertions.
func newLeadsService(t *testing.T) (*Service, *fakeSiteRepo, *fakeLeadAutomations, *fakeLeadTasks, *fakeLeadMembers) {
	t.Helper()
	repo := newFakeSiteRepo()
	auto := &fakeLeadAutomations{mintedToken: "raw-token"}
	tasks := &fakeLeadTasks{}
	members := &fakeLeadMembers{members: map[memberKey]*projectdom.ProjectMember{}}
	// The allow-list is wired allowing: routing to another project is what the
	// gate is for, and the tests that check the gate replace it.
	svc := New(repo, nil).WithLeads(auto, tasks, members).WithCrossProjectGate(&fakeLeadCross{})
	site := &sitedom.Site{
		ID:        uuid.New(),
		ProjectID: uuid.New(),
		Name:      "Marketing site",
		Status:    sitedom.StatusReady,
	}
	repo.sites[site.ID] = site
	return svc, repo, auto, tasks, members
}

// -------------------------------------------------------------------------
// Provisioning
// -------------------------------------------------------------------------

func TestLeadIntake_ProvisionsOnFirstCall(t *testing.T) {
	svc, repo, auto, tasks, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	intake, err := svc.LeadIntake(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("LeadIntake: %v", err)
	}

	// The inbox task exists and is named after the site.
	if len(tasks.created) != 1 {
		t.Fatalf("inbox tasks created = %d, want 1", len(tasks.created))
	}
	if !strings.Contains(tasks.created[0].Title, "Marketing site") {
		t.Errorf("inbox title %q does not mention the site name", tasks.created[0].Title)
	}

	// The graph is api_trigger → honeypot condition → timing condition →
	// create_task, wired and activated. No notify node: the site resolves no
	// members (no assignee, no author).
	if len(auto.nodes) != 4 {
		t.Fatalf("nodes added = %d, want 4", len(auto.nodes))
	}
	trigger, honeypot, timing, action := auto.nodes[0], auto.nodes[1], auto.nodes[2], auto.nodes[3]
	if trigger.Kind != automationdom.KindTrigger || automationdom.TriggerType(trigger.Type) != automationdom.TriggerAPITrigger {
		t.Errorf("first node = %s/%s, want trigger/api_trigger", trigger.Kind, trigger.Type)
	}
	var trigCfg automationdom.TriggerConfig
	if err := json.Unmarshal(trigger.Config, &trigCfg); err != nil {
		t.Fatalf("trigger config: %v", err)
	}
	if trigCfg.TargetTaskID == nil || *trigCfg.TargetTaskID == uuid.Nil {
		t.Errorf("trigger has no fixed target task")
	}
	if honeypot.Kind != automationdom.KindCondition || honeypot.Type != automationdom.ConditionNodeType {
		t.Errorf("second node = %s/%s, want condition/condition", honeypot.Kind, honeypot.Type)
	}
	if timing.Kind != automationdom.KindCondition || timing.Type != automationdom.ConditionNodeType {
		t.Errorf("third node = %s/%s, want condition/condition", timing.Kind, timing.Type)
	}
	if action.Kind != automationdom.KindAction || automationdom.ActionType(action.Type) != automationdom.ActionCreateTask {
		t.Errorf("fourth node = %s/%s, want action/create_task", action.Kind, action.Type)
	}
	var actCfg automationdom.ActionConfig
	if err := json.Unmarshal(action.Config, &actCfg); err != nil {
		t.Fatalf("action config: %v", err)
	}
	if actCfg.Create == nil || actCfg.Create.Title != leadTaskTitle || len(actCfg.Create.Tags) != 1 || actCfg.Create.Tags[0] != leadTaskTag {
		t.Errorf("create_task config = %+v, want the lead template and tag", actCfg.Create)
	}
	if auto.activated != 1 {
		t.Errorf("activations = %d, want 1", auto.activated)
	}

	// The intake pointers and the sealed token landed on the site's 'main'
	// form — the row the /leads wrappers read since migration 000152. The
	// plaintext goes back to this caller only, and the legacy columns on the
	// site row stay untouched: one source of truth.
	form := mainFormOf(repo, siteID)
	if form == nil {
		t.Fatalf("the site's main form was never created")
	}
	if form.AutomationID == nil || form.NodeID == nil || form.SealedToken == nil {
		t.Fatalf("form intake pointers not persisted: %+v", form)
	}
	if *form.SealedToken != auto.mintedToken {
		t.Errorf("sealed token = %q, want the raw plaintext (no encryptor = passthrough)", *form.SealedToken)
	}
	if s := repo.sites[siteID]; s.LeadAutomationID != nil || s.IngestNodeID != nil || s.LeadSealedToken != nil {
		t.Errorf("the legacy site columns were written: %+v", s)
	}
	if intake.AutomationID != *form.AutomationID || intake.NodeID != *form.NodeID {
		t.Errorf("intake IDs do not match the persisted pointers")
	}
	if intake.WebhookPath != leadWebhookPathPrefix+form.NodeID.String() {
		t.Errorf("webhook path = %q", intake.WebhookPath)
	}
	if intake.Token != auto.mintedToken || !intake.HasToken {
		t.Errorf("intake token = %q (has_token=%v)", intake.Token, intake.HasToken)
	}
	if intake.InboxTaskID == nil || *intake.InboxTaskID == uuid.Nil {
		t.Errorf("intake has no inbox task link")
	}
	if intake.TargetProjectID != projectID {
		t.Errorf("target project = %s, want the site's own %s", intake.TargetProjectID, projectID)
	}
}

func TestLeadIntake_AntiSpamConditionsAndEdges(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	if _, err := svc.LeadIntake(context.Background(), projectID, siteID); err != nil {
		t.Fatalf("LeadIntake: %v", err)
	}
	trigger, honeypot, timing, action := auto.nodes[0], auto.nodes[1], auto.nodes[2], auto.nodes[3]

	// Honeypot: a single "clean" branch over an empty event.honeypot.
	var honeypotCfg automationdom.ConditionConfig
	if err := json.Unmarshal(honeypot.Config, &honeypotCfg); err != nil {
		t.Fatalf("honeypot config: %v", err)
	}
	if len(honeypotCfg.Branches) != 1 {
		t.Fatalf("honeypot branches = %d, want 1", len(honeypotCfg.Branches))
	}
	b := honeypotCfg.Branches[0]
	if b.Handle != leadHandleClean || b.Tree == nil {
		t.Fatalf("honeypot branch = %+v, want handle %q", b, leadHandleClean)
	}
	if b.Tree.Field != automationdom.FieldEvent || b.Tree.FieldKey != leadHoneypotField || b.Tree.Operator != automationdom.OpIsEmpty {
		t.Errorf("honeypot leaf = %+v, want event/%s is_empty", *b.Tree, leadHoneypotField)
	}

	// Timing: "no timing field" (is_empty) and "filled slowly"
	// (greater_than leadTimingSlowSeconds) branches.
	var timingCfg automationdom.ConditionConfig
	if err := json.Unmarshal(timing.Config, &timingCfg); err != nil {
		t.Fatalf("timing config: %v", err)
	}
	if len(timingCfg.Branches) != 2 {
		t.Fatalf("timing branches = %d, want 2", len(timingCfg.Branches))
	}
	if timingCfg.Branches[0].Handle != leadHandleNoTiming ||
		timingCfg.Branches[0].Tree.FieldKey != leadTimingField ||
		timingCfg.Branches[0].Tree.Operator != automationdom.OpIsEmpty {
		t.Errorf("timing branch 0 = %+v, want %s is_empty over %s", timingCfg.Branches[0], leadHandleNoTiming, leadTimingField)
	}
	if timingCfg.Branches[1].Handle != leadHandleSlow ||
		timingCfg.Branches[1].Tree.FieldKey != leadTimingField ||
		timingCfg.Branches[1].Tree.Operator != automationdom.OpGreaterThan {
		t.Errorf("timing branch 1 = %+v, want %s greater_than over %s", timingCfg.Branches[1], leadHandleSlow, leadTimingField)
	}

	// Edges: trigger → honeypot (plain), honeypot → timing on "clean",
	// timing → create_task on both passing branches. No "else" wire exists —
	// that is what ends a suspicious run without a task.
	if len(auto.edges) != 4 {
		t.Fatalf("edges = %d, want 4", len(auto.edges))
	}
	if auto.edges[0].SourceNodeID != trigger.ID || auto.edges[0].TargetNodeID != honeypot.ID || auto.edges[0].SourceHandle != nil {
		t.Errorf("edge 0 = %+v, want trigger → honeypot without a handle", auto.edges[0])
	}
	if auto.edges[1].SourceNodeID != honeypot.ID || auto.edges[1].TargetNodeID != timing.ID ||
		auto.edges[1].SourceHandle == nil || *auto.edges[1].SourceHandle != leadHandleClean {
		t.Errorf("edge 1 = %+v, want honeypot → timing on %q", auto.edges[1], leadHandleClean)
	}
	if auto.edges[2].SourceNodeID != timing.ID || auto.edges[2].TargetNodeID != action.ID ||
		auto.edges[2].SourceHandle == nil || *auto.edges[2].SourceHandle != leadHandleNoTiming {
		t.Errorf("edge 2 = %+v, want timing → create_task on %q", auto.edges[2], leadHandleNoTiming)
	}
	if auto.edges[3].SourceNodeID != timing.ID || auto.edges[3].TargetNodeID != action.ID ||
		auto.edges[3].SourceHandle == nil || *auto.edges[3].SourceHandle != leadHandleSlow {
		t.Errorf("edge 3 = %+v, want timing → create_task on %q", auto.edges[3], leadHandleSlow)
	}
	for _, e := range auto.edges {
		if e.SourceHandle != nil && *e.SourceHandle == automationdom.ElseHandle {
			t.Errorf("an else edge exists — a suspicious run would not be dropped")
		}
	}
}

func TestLeadIntake_SecondCallDoesNotReprovision(t *testing.T) {
	svc, repo, auto, tasks, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	if _, err := svc.LeadIntake(context.Background(), projectID, siteID); err != nil {
		t.Fatalf("first LeadIntake: %v", err)
	}
	second, err := svc.LeadIntake(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("second LeadIntake: %v", err)
	}
	if len(tasks.created) != 1 || auto.tokenCalls != 1 {
		t.Errorf("second read re-provisioned: tasks=%d tokens=%d", len(tasks.created), auto.tokenCalls)
	}
	// No Graph on the fake — the inbox link is best effort and stays nil.
	if second.InboxTaskID != nil {
		t.Errorf("inbox link = %v, want nil without a readable graph", second.InboxTaskID)
	}
	if second.WebhookPath != leadWebhookPathPrefix+second.NodeID.String() {
		t.Errorf("webhook path = %q", second.WebhookPath)
	}
}

func TestLeadIntake_UnavailableWithoutCollaborators(t *testing.T) {
	repo := newFakeSiteRepo()
	svc := New(repo, nil)
	site := &sitedom.Site{ID: uuid.New(), ProjectID: uuid.New(), Name: "X", Status: sitedom.StatusReady}
	repo.sites[site.ID] = site

	_, err := svc.LeadIntake(context.Background(), site.ProjectID, site.ID)
	if !errors.Is(err, sitedom.ErrLeadIntakeUnavailable) {
		t.Fatalf("err = %v, want ErrLeadIntakeUnavailable", err)
	}
}

func TestLeadIntake_PersistsInboxLinkFromGraph(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	inboxID := uuid.New()
	trigCfg, err := json.Marshal(automationdom.TriggerConfig{TargetTaskID: &inboxID})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	intake, err := svc.LeadIntake(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("LeadIntake: %v", err)
	}
	auto.Graph = &automationdom.Graph{
		Nodes: []*automationdom.Node{{
			ID:     intake.NodeID,
			Kind:   automationdom.KindTrigger,
			Type:   string(automationdom.TriggerAPITrigger),
			Config: trigCfg,
		}},
	}

	again, err := svc.LeadIntake(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("second LeadIntake: %v", err)
	}
	if again.InboxTaskID == nil || *again.InboxTaskID != inboxID {
		t.Errorf("inbox link = %v, want %s from the trigger config", again.InboxTaskID, inboxID)
	}
}

func TestLeadIntake_NotifiesResolvedMembers(t *testing.T) {
	svc, repo, auto, _, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	s := repo.sites[siteID]
	projectID := s.ProjectID
	// The site's author is a member — the notification fallback (decision 10).
	author := uuid.New()
	s.CreatedBy = &author
	member := members.addMember(projectID, author)

	if _, err := svc.LeadIntake(context.Background(), projectID, siteID); err != nil {
		t.Fatalf("LeadIntake: %v", err)
	}
	if len(auto.nodes) != 5 {
		t.Fatalf("nodes added = %d, want 5 (with the notify node)", len(auto.nodes))
	}
	notify := auto.nodes[4]
	if notify.Kind != automationdom.KindAction || automationdom.ActionType(notify.Type) != automationdom.ActionNotify {
		t.Fatalf("fifth node = %s/%s, want action/notify", notify.Kind, notify.Type)
	}
	var cfg automationdom.ActionConfig
	if err := json.Unmarshal(notify.Config, &cfg); err != nil {
		t.Fatalf("notify config: %v", err)
	}
	if cfg.Notify == nil || len(cfg.Notify.MemberIDs) != 1 || cfg.Notify.MemberIDs[0] != member.ID {
		t.Errorf("notify recipients = %+v, want the author's membership %s", cfg.Notify, member.ID)
	}
	if cfg.Notify.Message == "" || !strings.Contains(cfg.Notify.Message, "Marketing site") {
		t.Errorf("notify message = %q, want it to mention the site", cfg.Notify.Message)
	}
}

func TestLeadIntake_RefusesNotifyWithoutProjectMailbox(t *testing.T) {
	svc, repo, auto, tasks, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	// A stored routing that asks for e-mail, and a mailbox catalog holding only
	// a workspace-wide box and another project's: neither is the target's own,
	// so lazy provisioning must refuse before creating anything.
	otherProject := uuid.New()
	svc.WithLeadMailboxes(&fakeLeadMailboxes{boxes: []*maildom.Mailbox{
		{ID: uuid.New(), Email: "shared@example.com", AllowSend: true, Status: maildom.MailboxActive},
		{ID: uuid.New(), ProjectID: &otherProject, Email: "other@example.com", AllowSend: true, Status: maildom.MailboxActive},
	}})
	_, form, err := svc.mainForm(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("mainForm: %v", err)
	}
	form.LeadNotifyEmails = []string{"sales@example.com"}

	if _, err := svc.LeadIntake(context.Background(), projectID, siteID); !errors.Is(err, sitedom.ErrLeadNotifyMailboxMissing) {
		t.Fatalf("LeadIntake err = %v, want ErrLeadNotifyMailboxMissing", err)
	}
	if len(auto.createdAutos) != 0 || len(auto.nodes) != 0 || len(tasks.created) != 0 {
		t.Errorf("a refused provisioning still created resources: autos=%d nodes=%d tasks=%d",
			len(auto.createdAutos), len(auto.nodes), len(tasks.created))
	}
	if form.AutomationID != nil || form.NodeID != nil {
		t.Errorf("the refused provisioning wrote pointers on the form: %+v", form)
	}
}

// -------------------------------------------------------------------------
// Token regeneration and the runs ledger
// -------------------------------------------------------------------------

func TestRegenerateLeadToken_MintsAndPersists(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	first, err := svc.RegenerateLeadToken(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("first RegenerateLeadToken: %v", err)
	}
	if first == "" {
		t.Fatalf("empty token")
	}
	second, err := svc.RegenerateLeadToken(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("second RegenerateLeadToken: %v", err)
	}
	if first == second {
		t.Errorf("the token was not revoked: both reads returned %q", first)
	}
	if auto.tokenCalls != 2 {
		t.Errorf("token generations = %d, want 2", auto.tokenCalls)
	}
	form := mainFormOf(repo, siteID)
	if form == nil || form.SealedToken == nil || *form.SealedToken != second {
		t.Errorf("the sealed token on the main form does not match the latest plaintext")
	}
	if repo.sites[siteID].LeadSealedToken != nil {
		t.Errorf("the legacy site column was written on regeneration")
	}
}

func TestListLeadRuns_ClampsLimit(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	auto.runs = []*automationdom.Run{
		{ID: uuid.New(), Status: automationdom.RunStatusCompleted},
	}

	runs, err := svc.ListLeadRuns(context.Background(), projectID, siteID, 0)
	if err != nil {
		t.Fatalf("ListLeadRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Errorf("runs = %d, want 1", len(runs))
	}
	if auto.lastLimit != 20 {
		t.Errorf("limit passed to the engine = %d, want the default 20", auto.lastLimit)
	}

	if _, err := svc.ListLeadRuns(context.Background(), projectID, siteID, 500); err != nil {
		t.Fatalf("ListLeadRuns over cap: %v", err)
	}
	if auto.lastLimit != 20 {
		t.Errorf("limit passed to the engine = %d, want the clamped 20", auto.lastLimit)
	}
}

// -------------------------------------------------------------------------
// Lead routing (slice H, decision 8)
// -------------------------------------------------------------------------

func TestUpdateLeadRouting_SameProjectCarriesTagsAndAssignee(t *testing.T) {
	svc, repo, auto, _, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	s := repo.sites[siteID]
	projectID := s.ProjectID
	assignee := uuid.New()
	member := members.addMember(projectID, assignee)

	intake, err := svc.UpdateLeadRouting(context.Background(), projectID, siteID, uuid.New(), sitedom.SiteLeadRoutingInput{
		Tags:       []string{"vip", "web"},
		AssigneeID: &assignee,
	})
	if err != nil {
		t.Fatalf("UpdateLeadRouting: %v", err)
	}
	if intake.TargetProjectID != projectID {
		t.Errorf("target project = %s, want the site's own %s", intake.TargetProjectID, projectID)
	}
	if len(intake.Tags) != 2 || intake.Tags[0] != "vip" || intake.Tags[1] != "web" {
		t.Errorf("intake tags = %v, want [vip web]", intake.Tags)
	}
	if intake.AssigneeID == nil || *intake.AssigneeID != assignee {
		t.Errorf("intake assignee = %v, want %s", intake.AssigneeID, assignee)
	}
	form := mainFormOf(repo, siteID)
	if form == nil {
		t.Fatalf("the site's main form is missing")
	}
	if form.LeadProjectID != nil {
		t.Errorf("stored routing project = %s, want nil (the default)", form.LeadProjectID)
	}
	if s.LeadProjectID != nil {
		t.Errorf("the legacy site routing column was written")
	}
	if len(auto.deactivated) != 0 {
		t.Errorf("deactivations = %d, want none — no prior intake", len(auto.deactivated))
	}

	// The rebuilt graph carries the routing: the lead task gets the tag set
	// and the assignee's membership, and the notify node rings the assignee.
	var action automationdom.ActionConfig
	if err := json.Unmarshal(auto.nodes[3].Config, &action); err != nil {
		t.Fatalf("action config: %v", err)
	}
	if action.Create == nil {
		t.Fatalf("create_task payload missing")
	}
	wantTags := []string{leadTaskTag, "vip", "web"}
	if len(action.Create.Tags) != len(wantTags) {
		t.Fatalf("task tags = %v, want %v", action.Create.Tags, wantTags)
	}
	for i := range wantTags {
		if action.Create.Tags[i] != wantTags[i] {
			t.Fatalf("task tags = %v, want %v", action.Create.Tags, wantTags)
		}
	}
	if len(action.Create.AssigneeIDs) != 1 || action.Create.AssigneeIDs[0] != member.ID {
		t.Errorf("task assignees = %v, want the membership %s", action.Create.AssigneeIDs, member.ID)
	}
	if len(auto.nodes) != 5 {
		t.Fatalf("nodes added = %d, want 5 (with the notify node)", len(auto.nodes))
	}
	var notifyCfg automationdom.ActionConfig
	if err := json.Unmarshal(auto.nodes[4].Config, &notifyCfg); err != nil {
		t.Fatalf("notify config: %v", err)
	}
	if notifyCfg.Notify == nil || len(notifyCfg.Notify.MemberIDs) != 1 || notifyCfg.Notify.MemberIDs[0] != member.ID {
		t.Errorf("notify recipients = %+v, want the assignee's membership", notifyCfg.Notify)
	}
}

func TestUpdateLeadRouting_CrossProjectReprovisionsAndDeactivates(t *testing.T) {
	svc, repo, auto, tasks, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	s := repo.sites[siteID]
	siteProject := s.ProjectID
	target := uuid.New()
	actor := uuid.New()
	members.addMember(target, actor)

	// Provision the first intake in the site's own project.
	if _, err := svc.LeadIntake(context.Background(), siteProject, siteID); err != nil {
		t.Fatalf("first LeadIntake: %v", err)
	}
	oldAutomationID := *mainFormOf(repo, siteID).AutomationID

	intake, err := svc.UpdateLeadRouting(context.Background(), siteProject, siteID, actor, sitedom.SiteLeadRoutingInput{
		ProjectID: &target,
	})
	if err != nil {
		t.Fatalf("UpdateLeadRouting: %v", err)
	}
	if intake.TargetProjectID != target {
		t.Errorf("target project = %s, want %s", intake.TargetProjectID, target)
	}
	form := mainFormOf(repo, siteID)
	if form.LeadProjectID == nil || *form.LeadProjectID != target {
		t.Errorf("stored routing project = %v, want %s", form.LeadProjectID, target)
	}
	// The new automation and its inbox task live in the receiver project.
	if len(auto.createdAutos) != 2 || auto.createdAutos[1].ProjectID != target {
		t.Errorf("automation projects = %+v, want the second one in %s", auto.createdAutos, target)
	}
	if len(tasks.created) != 2 || tasks.created[1].ProjectID != target {
		t.Errorf("inbox task projects = %v/%v, want the second one in %s",
			tasks.created[0].ProjectID, tasks.created[1].ProjectID, target)
	}
	// The old intake is deactivated — after the new graph is live.
	if len(auto.deactivated) != 1 || auto.deactivated[0] != oldAutomationID {
		t.Errorf("deactivations = %v, want the old automation %s", auto.deactivated, oldAutomationID)
	}
	// The form row points at the new intake — the site row is not written.
	if form.AutomationID == nil || *form.AutomationID != intake.AutomationID {
		t.Errorf("main form automation = %v, want the new intake %s", form.AutomationID, intake.AutomationID)
	}
	if s.LeadAutomationID != nil {
		t.Errorf("the legacy site column was written on re-routing")
	}
}

func TestUpdateLeadRouting_TargetForbidden(t *testing.T) {
	svc, repo, _, _, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	s := repo.sites[siteID]
	target := uuid.New()
	// The actor is NOT a member of the target.
	members.addMember(s.ProjectID, uuid.New())

	_, err := svc.UpdateLeadRouting(context.Background(), s.ProjectID, siteID, uuid.New(), sitedom.SiteLeadRoutingInput{
		ProjectID: &target,
	})
	if !errors.Is(err, sitedom.ErrLeadRoutingTargetForbidden) {
		t.Fatalf("err = %v, want ErrLeadRoutingTargetForbidden", err)
	}
	if form := mainFormOf(repo, siteID); form != nil && form.LeadProjectID != nil {
		t.Errorf("routing was persisted despite the forbidden target")
	}
}

func TestUpdateLeadRouting_AssigneeInvalid(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	s := repo.sites[siteID]
	stranger := uuid.New()

	_, err := svc.UpdateLeadRouting(context.Background(), s.ProjectID, siteID, uuid.New(), sitedom.SiteLeadRoutingInput{
		AssigneeID: &stranger,
	})
	if !errors.Is(err, sitedom.ErrLeadAssigneeInvalid) {
		t.Fatalf("err = %v, want ErrLeadAssigneeInvalid", err)
	}
	if form := mainFormOf(repo, siteID); form != nil && form.LeadAssigneeID != nil {
		t.Errorf("routing was persisted despite the invalid assignee")
	}
}
