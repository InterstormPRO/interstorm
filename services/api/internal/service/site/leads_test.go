package sitesvc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// -------------------------------------------------------------------------
// Fake collaborators for the lead intake (slice D)
// -------------------------------------------------------------------------

// fakeLeadAutomations implements leadAutomations, recording what the intake
// provisioned. Errors abort provisioning at the stage they are set on.
type fakeLeadAutomations struct {
	// Graph is what GetAutomation returns — nil makes inboxTaskIDFor fall
	// back to "no inbox link", never an error.
	Graph *automationdom.Graph

	runs        []*automationdom.Run
	lastLimit   int
	nodes       []*automationdom.Node
	activated   int
	tokenCalls  int
	mintedToken string

	createAutoErr    error
	addNodeErr       error
	addEdgeErr       error
	activateErr      error
	tokenErr         error
	listRunsErr      error
	getAutomationErr error
}

func (f *fakeLeadAutomations) CreateAutomation(_ context.Context, in automationdom.CreateAutomationInput) (*automationdom.Automation, error) {
	if f.createAutoErr != nil {
		return nil, f.createAutoErr
	}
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
	return &automationdom.Edge{ID: uuid.New(), SourceNodeID: in.SourceNodeID, TargetNodeID: in.TargetNodeID}, nil
}

func (f *fakeLeadAutomations) Activate(_ context.Context, _, automationID uuid.UUID) (*automationdom.Automation, error) {
	if f.activateErr != nil {
		return nil, f.activateErr
	}
	f.activated++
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

// firstSiteID returns the single site's ID from the fake repo — every test
// above builds its service with exactly one site.
func firstSiteID(repo *fakeSiteRepo) uuid.UUID {
	for id := range repo.sites {
		return id
	}
	return uuid.Nil
}

// newLeadsService returns a site service over fake repos with the lead
// collaborators wired, plus the fakes themselves for assertions.
func newLeadsService(t *testing.T) (*Service, *fakeSiteRepo, *fakeLeadAutomations, *fakeLeadTasks) {
	t.Helper()
	repo := newFakeSiteRepo()
	auto := &fakeLeadAutomations{mintedToken: "raw-token"}
	tasks := &fakeLeadTasks{}
	svc := New(repo, nil).WithLeads(auto, tasks)
	site := &sitedom.Site{
		ID:        uuid.New(),
		ProjectID: uuid.New(),
		Name:      "Marketing site",
		Status:    sitedom.StatusReady,
	}
	repo.sites[site.ID] = site
	return svc, repo, auto, tasks
}

// -------------------------------------------------------------------------
// Provisioning
// -------------------------------------------------------------------------

func TestLeadIntake_ProvisionsOnFirstCall(t *testing.T) {
	svc, repo, auto, tasks := newLeadsService(t)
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

	// The graph is api_trigger (fixed on the inbox) → create_task, wired
	// and activated.
	if len(auto.nodes) != 2 {
		t.Fatalf("nodes added = %d, want 2", len(auto.nodes))
	}
	trigger, action := auto.nodes[0], auto.nodes[1]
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
	if action.Kind != automationdom.KindAction || automationdom.ActionType(action.Type) != automationdom.ActionCreateTask {
		t.Errorf("second node = %s/%s, want action/create_task", action.Kind, action.Type)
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

	// The intake pointers and the sealed token landed on the site row; the
	// plaintext goes back to this caller only.
	s := repo.sites[siteID]
	if s.LeadAutomationID == nil || s.IngestNodeID == nil || s.LeadSealedToken == nil {
		t.Fatalf("site intake pointers not persisted: %+v", s)
	}
	if *s.LeadSealedToken != auto.mintedToken {
		t.Errorf("sealed token = %q, want the raw plaintext (no encryptor = passthrough)", *s.LeadSealedToken)
	}
	if intake.AutomationID != *s.LeadAutomationID || intake.NodeID != *s.IngestNodeID {
		t.Errorf("intake IDs do not match the persisted pointers")
	}
	if intake.WebhookPath != leadWebhookPathPrefix+s.IngestNodeID.String() {
		t.Errorf("webhook path = %q", intake.WebhookPath)
	}
	if intake.Token != auto.mintedToken || !intake.HasToken {
		t.Errorf("intake token = %q (has_token=%v)", intake.Token, intake.HasToken)
	}
	if intake.InboxTaskID == nil || *intake.InboxTaskID == uuid.Nil {
		t.Errorf("intake has no inbox task link")
	}
}

func TestLeadIntake_SecondCallDoesNotReprovision(t *testing.T) {
	svc, repo, auto, tasks := newLeadsService(t)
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
	svc, repo, auto, _ := newLeadsService(t)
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

// -------------------------------------------------------------------------
// Token regeneration and the runs ledger
// -------------------------------------------------------------------------

func TestRegenerateLeadToken_MintsAndPersists(t *testing.T) {
	svc, repo, auto, _ := newLeadsService(t)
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
	if *repo.sites[siteID].LeadSealedToken != second {
		t.Errorf("the sealed token does not match the latest plaintext")
	}
}

func TestListLeadRuns_ClampsLimit(t *testing.T) {
	svc, repo, auto, _ := newLeadsService(t)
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
