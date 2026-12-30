package sitesvc

// The named forms' service half (migration 000152). What these tests own is one
// form's life: the lazy 'main' row and what it adopts, a form's own destination
// and the credential it carries, the caps and the slug's immutability, and the
// rule that keeps the site's primary form alive because /leads is served from it.
//
// The graph builder itself is leads_test.go's; here it is only ever reached
// through a form, and the fake engine records what a form's write did to it.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// newForm is one form's payload: the shortest set the validator accepts.
func newForm(slug string) sitedom.SiteFormInput {
	return sitedom.SiteFormInput{
		Slug:   slug,
		Name:   "Callback",
		Fields: []sitedom.SiteFormField{{Key: "phone", Label: "Phone", Type: sitedom.FormFieldTel, Required: true}},
	}
}

// createForm adds one form to the site and returns its id.
func createForm(t *testing.T, svc *Service, projectID, siteID uuid.UUID, slug string) uuid.UUID {
	t.Helper()
	read, err := svc.CreateSiteForm(context.Background(), projectID, siteID, newForm(slug))
	if err != nil {
		t.Fatalf("CreateSiteForm(%q): %v", slug, err)
	}
	return read.Form.ID
}

// automationGraph is the engine's answer for an existing automation: its own
// identity plus the nodes the destination picker would offer.
func automationGraph(auto *automationdom.Automation, nodes ...*automationdom.Node) *automationdom.Graph {
	return &automationdom.Graph{Automation: auto, Nodes: nodes}
}

func webhookNode(id uuid.UUID, automationID uuid.UUID) *automationdom.Node {
	return &automationdom.Node{
		ID:           id,
		AutomationID: automationID,
		Kind:         automationdom.KindTrigger,
		Type:         string(automationdom.TriggerAPITrigger),
		Config:       []byte("{}"),
	}
}

// -------------------------------------------------------------------------
// The site's primary form
// -------------------------------------------------------------------------

func TestListSiteFormsCreatesTheMainFormOnFirstRead(t *testing.T) {
	svc, repo, auto, tasks, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	forms, err := svc.ListSiteForms(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("ListSiteForms: %v", err)
	}
	if len(forms) != 1 {
		t.Fatalf("forms = %d, want the site's primary form alone", len(forms))
	}
	read := forms[0]
	if read.Form.Slug != mainFormSlug {
		t.Errorf("slug = %q, want %q", read.Form.Slug, mainFormSlug)
	}
	if read.Form.Name == "" {
		t.Error("the primary form carries no label")
	}
	if len(read.Form.Fields) != 3 {
		t.Errorf("fields = %+v, want the intake's three inputs", read.Form.Fields)
	}
	if read.Form.DestinationKind != sitedom.DestinationLeadTask {
		t.Errorf("destination kind = %q, want %q", read.Form.DestinationKind, sitedom.DestinationLeadTask)
	}
	if read.TargetProjectID != projectID {
		t.Errorf("target project = %s, want the site's own %s", read.TargetProjectID, projectID)
	}
	// A read creates no graph: the destination is a write of its own, and a
	// listing must never provision behind the caller's back.
	if read.Form.AutomationID != nil || read.Form.NodeID != nil || read.WebhookPath != "" {
		t.Errorf("the read provisioned something: %+v", read.Form)
	}
	if len(auto.createdAutos) != 0 || len(tasks.created) != 0 {
		t.Errorf("a read built a graph: autos=%d tasks=%d", len(auto.createdAutos), len(tasks.created))
	}

	// A second read answers with the same row rather than a second one.
	again, err := svc.ListSiteForms(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("second ListSiteForms: %v", err)
	}
	if len(again) != 1 || again[0].Form.ID != read.Form.ID {
		t.Errorf("second read = %+v, want the same single row", again)
	}
}

func TestListSiteFormsAdoptsTheLegacyIntake(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	s := repo.sites[siteID]
	projectID := s.ProjectID
	autoID, nodeID := uuid.New(), uuid.New()
	sealed := "old-seal"
	// A site whose graph predates the form rows: the migration's backfill (or,
	// here, the first read) hands it to the primary form untouched.
	s.LeadAutomationID = &autoID
	s.IngestNodeID = &nodeID
	s.LeadSealedToken = &sealed
	s.LeadTags = []string{"vip"}

	forms, err := svc.ListSiteForms(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("ListSiteForms: %v", err)
	}
	form := forms[0].Form
	if form.AutomationID == nil || *form.AutomationID != autoID {
		t.Errorf("adopted automation = %v, want %s", form.AutomationID, autoID)
	}
	if form.NodeID == nil || *form.NodeID != nodeID {
		t.Errorf("adopted node = %v, want %s", form.NodeID, nodeID)
	}
	if form.SealedToken == nil || *form.SealedToken != sealed {
		t.Errorf("adopted seal = %v, want %q", form.SealedToken, sealed)
	}
	if len(form.LeadTags) != 1 || form.LeadTags[0] != "vip" {
		t.Errorf("adopted tags = %v, want [vip]", form.LeadTags)
	}
	// The read answers with the intake the row already had, credential included.
	read := forms[0]
	if want := leadWebhookPathPrefix + nodeID.String(); read.WebhookPath != want {
		t.Errorf("webhook path = %q, want %q", read.WebhookPath, want)
	}
	if !read.HasToken || read.Token != sealed {
		t.Errorf("token = %q (has_token=%v), want the adopted secret unsealed", read.Token, read.HasToken)
	}
}

// -------------------------------------------------------------------------
// Create, update, delete
// -------------------------------------------------------------------------

func TestCreateSiteFormRefusesABadPayload(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	for _, tc := range []struct {
		name string
		in   sitedom.SiteFormInput
		want error
	}{
		{"no slug", sitedom.SiteFormInput{Fields: []sitedom.SiteFormField{{Key: "a", Label: "A", Type: sitedom.FormFieldText}}}, sitedom.ErrSiteFormSlugInvalid},
		{"uppercase slug", newForm("Callback"), sitedom.ErrSiteFormSlugInvalid},
		{"no fields", sitedom.SiteFormInput{Slug: "callback"}, sitedom.ErrSiteFormFieldInvalid},
		{"reserved key", sitedom.SiteFormInput{Slug: "callback", Fields: []sitedom.SiteFormField{{Key: "honeypot", Label: "H", Type: sitedom.FormFieldText}}}, sitedom.ErrSiteFormFieldInvalid},
		{"duplicate key", sitedom.SiteFormInput{Slug: "callback", Fields: []sitedom.SiteFormField{
			{Key: "a", Label: "A", Type: sitedom.FormFieldText},
			{Key: "a", Label: "B", Type: sitedom.FormFieldText},
		}}, sitedom.ErrSiteFormFieldInvalid},
		{"select without options", sitedom.SiteFormInput{Slug: "callback", Fields: []sitedom.SiteFormField{{Key: "plan", Label: "Plan", Type: sitedom.FormFieldSelect}}}, sitedom.ErrSiteFormFieldInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateSiteForm(context.Background(), projectID, siteID, tc.in)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
	// Nothing was written by any of the refusals.
	count, err := svc.repo.CountSiteForms(context.Background(), siteID)
	if err != nil {
		t.Fatalf("CountSiteForms: %v", err)
	}
	if count != 0 {
		t.Errorf("forms created = %d, want none", count)
	}
}

func TestCreateSiteFormRefusesATakenSlugAndTheCap(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	if _, err := svc.ListSiteForms(context.Background(), projectID, siteID); err != nil {
		t.Fatalf("ListSiteForms: %v", err)
	}
	if _, err := svc.CreateSiteForm(context.Background(), projectID, siteID, newForm(mainFormSlug)); !errors.Is(err, sitedom.ErrSiteFormSlugTaken) {
		t.Errorf("err = %v, want ErrSiteFormSlugTaken", err)
	}

	// The primary form plus nine more reach the cap; the eleventh is refused.
	for i := 0; i < sitedom.MaxSiteForms-1; i++ {
		slug := "form-" + string(rune('a'+i))
		if _, err := svc.CreateSiteForm(context.Background(), projectID, siteID, newForm(slug)); err != nil {
			t.Fatalf("CreateSiteForm(%q): %v", slug, err)
		}
	}
	if _, err := svc.CreateSiteForm(context.Background(), projectID, siteID, newForm("one-too-many")); !errors.Is(err, sitedom.ErrSiteFormLimitReached) {
		t.Errorf("err = %v, want ErrSiteFormLimitReached", err)
	}
	count, err := svc.repo.CountSiteForms(context.Background(), siteID)
	if err != nil {
		t.Fatalf("CountSiteForms: %v", err)
	}
	if count != int64(sitedom.MaxSiteForms) {
		t.Errorf("forms = %d, want the cap %d", count, sitedom.MaxSiteForms)
	}
}

func TestUpdateSiteFormRewritesTheLabelsAndKeepsTheSlug(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")

	in := newForm("callback")
	in.Name = "Заказать звонок"
	in.SubmitLabel = "Отправить"
	in.SuccessText = "Спасибо!"
	in.Fields = []sitedom.SiteFormField{
		{Key: "name", Label: "Name", Type: sitedom.FormFieldText, Required: true},
		{Key: "phone", Label: "Phone", Type: sitedom.FormFieldTel, Required: true},
	}
	read, err := svc.UpdateSiteForm(context.Background(), projectID, siteID, formID, in)
	if err != nil {
		t.Fatalf("UpdateSiteForm: %v", err)
	}
	if read.Form.Slug != "callback" {
		t.Errorf("slug = %q, want it unchanged", read.Form.Slug)
	}
	if read.Form.Name != in.Name || read.Form.SubmitLabel != in.SubmitLabel || read.Form.SuccessText != in.SuccessText {
		t.Errorf("labels = %q/%q/%q, want the payload's", read.Form.Name, read.Form.SubmitLabel, read.Form.SuccessText)
	}
	if len(read.Form.Fields) != 2 {
		t.Errorf("fields = %+v, want the payload's two", read.Form.Fields)
	}

	// A payload that tries to rename the form is refused rather than ignored:
	// the caller believes it renamed, and a page already names the old slug.
	renamed := newForm("callback-v2")
	if _, err := svc.UpdateSiteForm(context.Background(), projectID, siteID, formID, renamed); !errors.Is(err, sitedom.ErrSiteFormSlugInvalid) {
		t.Errorf("err = %v, want ErrSiteFormSlugInvalid", err)
	}
}

func TestDeleteSiteFormProtectsThePrimaryAndDropsTheGraph(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	if _, err := svc.ListSiteForms(context.Background(), projectID, siteID); err != nil {
		t.Fatalf("ListSiteForms: %v", err)
	}
	mainID := mainFormOf(repo, siteID).ID
	formID := createForm(t, svc, projectID, siteID, "callback")

	// The primary form cannot be deleted: /leads is served from it.
	if err := svc.DeleteSiteForm(context.Background(), projectID, siteID, mainID); !errors.Is(err, sitedom.ErrSiteFormMainProtected) {
		t.Errorf("err = %v, want ErrSiteFormMainProtected", err)
	}
	if mainFormOf(repo, siteID) == nil {
		t.Error("the primary form was deleted despite the refusal")
	}

	// A named form takes its provisioned graph down with it.
	if _, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind: sitedom.DestinationLeadTask,
	}); err != nil {
		t.Fatalf("SetFormDestination: %v", err)
	}
	automationID := *repo.forms[formID].AutomationID
	auto.deactivated = nil
	if err := svc.DeleteSiteForm(context.Background(), projectID, siteID, formID); err != nil {
		t.Fatalf("DeleteSiteForm: %v", err)
	}
	if len(auto.deactivated) != 1 || auto.deactivated[0] != automationID {
		t.Errorf("deactivations = %v, want the form's own automation %s", auto.deactivated, automationID)
	}
	count, err := svc.repo.CountSiteForms(context.Background(), siteID)
	if err != nil {
		t.Fatalf("CountSiteForms: %v", err)
	}
	if count != 1 {
		t.Errorf("forms left = %d, want the primary form alone", count)
	}
	if err := svc.DeleteSiteForm(context.Background(), projectID, siteID, formID); !errors.Is(err, sitedom.ErrSiteFormNotFound) {
		t.Errorf("err = %v, want ErrSiteFormNotFound", err)
	}
}

// -------------------------------------------------------------------------
// A lead_task destination
// -------------------------------------------------------------------------

func TestSetFormDestinationLeadTaskProvisionsAndRoutes(t *testing.T) {
	svc, repo, auto, tasks, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	s := repo.sites[siteID]
	projectID := s.ProjectID
	assignee := uuid.New()
	member := members.addMember(projectID, assignee)
	formID := createForm(t, svc, projectID, siteID, "callback")

	read, token, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind:       sitedom.DestinationLeadTask,
		Tags:       []string{"vip"},
		AssigneeID: &assignee,
	})
	if err != nil {
		t.Fatalf("SetFormDestination: %v", err)
	}
	if token == "" {
		t.Error("no plaintext token came back")
	}
	if read.Form.DestinationKind != sitedom.DestinationLeadTask {
		t.Errorf("destination kind = %q", read.Form.DestinationKind)
	}
	// The site's own project is the default, so the row stores nil rather than a
	// redundant copy of the project id.
	if read.Form.LeadProjectID != nil {
		t.Errorf("stored routing project = %s, want nil", read.Form.LeadProjectID)
	}
	if len(read.Form.LeadTags) != 1 || read.Form.LeadTags[0] != "vip" {
		t.Errorf("stored tags = %v, want [vip]", read.Form.LeadTags)
	}
	if read.Form.LeadAssigneeID == nil || *read.Form.LeadAssigneeID != assignee {
		t.Errorf("stored assignee = %v, want %s", read.Form.LeadAssigneeID, assignee)
	}
	if read.WebhookPath == "" || !read.HasToken || read.Token != token {
		t.Errorf("read = %+v, want the fresh credential on the row", read)
	}
	if read.TargetProjectID != projectID {
		t.Errorf("target project = %s, want %s", read.TargetProjectID, projectID)
	}
	// The graph is named after the form, so two forms of one site stay
	// distinguishable in the builder's list.
	if len(auto.createdAutos) != 1 {
		t.Fatalf("automations = %d, want 1", len(auto.createdAutos))
	}
	if name := auto.createdAutos[0].Name; !strings.Contains(name, "Callback") {
		t.Errorf("automation name = %q, want it to carry the form's label", name)
	}
	if len(tasks.created) != 1 || !strings.Contains(tasks.created[0].Title, "Callback") {
		t.Errorf("inbox task = %+v, want it to carry the form's label", tasks.created)
	}
	// The routing is baked into the graph: the tag set and the assignee's
	// membership, exactly as the site-level intake has always done.
	var action automationdom.ActionConfig
	if err := unmarshalNode(t, auto.nodes[3], &action); err != nil {
		t.Fatalf("action config: %v", err)
	}
	if action.Create == nil || len(action.Create.Tags) != 2 || action.Create.Tags[0] != leadTaskTag || action.Create.Tags[1] != "vip" {
		t.Errorf("task payload = %+v, want the lead tag plus the routing's", action.Create)
	}
	if len(action.Create.AssigneeIDs) != 1 || action.Create.AssigneeIDs[0] != member.ID {
		t.Errorf("task assignees = %v, want the membership %s", action.Create.AssigneeIDs, member.ID)
	}
}

func TestSetFormDestinationLeadTaskCrossProjectDeactivatesTheOldOne(t *testing.T) {
	svc, repo, auto, tasks, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	target := uuid.New()
	actor := uuid.New()
	members.addMember(target, actor)
	formID := createForm(t, svc, projectID, siteID, "callback")

	if _, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, actor, formID, sitedom.SiteFormDestinationInput{
		Kind: sitedom.DestinationLeadTask,
	}); err != nil {
		t.Fatalf("first SetFormDestination: %v", err)
	}
	old := *repo.forms[formID].AutomationID
	auto.deactivated = nil

	read, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, actor, formID, sitedom.SiteFormDestinationInput{
		Kind:      sitedom.DestinationLeadTask,
		ProjectID: &target,
	})
	if err != nil {
		t.Fatalf("second SetFormDestination: %v", err)
	}
	if read.Form.LeadProjectID == nil || *read.Form.LeadProjectID != target {
		t.Errorf("stored routing project = %v, want %s", read.Form.LeadProjectID, target)
	}
	if read.TargetProjectID != target {
		t.Errorf("target project = %s, want %s", read.TargetProjectID, target)
	}
	if len(auto.createdAutos) != 2 || auto.createdAutos[1].ProjectID != target {
		t.Errorf("automation projects = %+v, want the second one in %s", auto.createdAutos, target)
	}
	if len(tasks.created) != 2 || tasks.created[1].ProjectID != target {
		t.Errorf("inbox task projects = %+v, want the second one in %s", tasks.created, target)
	}
	if len(auto.deactivated) != 1 || auto.deactivated[0] != old {
		t.Errorf("deactivations = %v, want the replaced automation %s", auto.deactivated, old)
	}
}

func TestSetFormDestinationLeadTaskRefusesAForeignTarget(t *testing.T) {
	svc, repo, _, _, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	target := uuid.New()
	// The actor is a member of the site's project only.
	members.addMember(projectID, uuid.New())
	formID := createForm(t, svc, projectID, siteID, "callback")

	_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind:      sitedom.DestinationLeadTask,
		ProjectID: &target,
	})
	if !errors.Is(err, sitedom.ErrLeadRoutingTargetForbidden) {
		t.Fatalf("err = %v, want ErrLeadRoutingTargetForbidden", err)
	}
	if got := repo.forms[formID]; got.LeadProjectID != nil || got.AutomationID != nil {
		t.Errorf("the refusal still wrote a destination: %+v", got)
	}
}

// A member of the receiver is not enough: the site's project has to hold the
// grant, and a refusal must not provision the graph in the target either.
func TestSetFormDestinationLeadTaskRefusesAnUngrantedTarget(t *testing.T) {
	svc, repo, auto, tasks, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	target := uuid.New()
	actor := uuid.New()
	members.addMember(target, actor)
	svc.leadsCross = &fakeLeadCross{deny: true}
	formID := createForm(t, svc, projectID, siteID, "callback")

	_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, actor, formID, sitedom.SiteFormDestinationInput{
		Kind:      sitedom.DestinationLeadTask,
		ProjectID: &target,
	})
	if !errors.Is(err, sitedom.ErrLeadRoutingTargetNotAllowed) {
		t.Fatalf("err = %v, want ErrLeadRoutingTargetNotAllowed", err)
	}
	if len(auto.createdAutos) != 0 || len(tasks.created) != 0 {
		t.Fatalf("the refusal still provisioned: autos=%+v tasks=%+v", auto.createdAutos, tasks.created)
	}
	if got := repo.forms[formID]; got.LeadProjectID != nil {
		t.Errorf("stored routing = %v, want the refusal to leave it unset", got.LeadProjectID)
	}
}

// Without the gate wired the service cannot tell an allowed target from a
// forbidden one, so it refuses rather than trusting the caller's membership.
func TestSetFormDestinationLeadTaskRefusesWithoutTheGate(t *testing.T) {
	svc, repo, auto, _, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	target := uuid.New()
	actor := uuid.New()
	members.addMember(target, actor)
	svc.leadsCross = nil
	formID := createForm(t, svc, projectID, siteID, "callback")

	_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, actor, formID, sitedom.SiteFormDestinationInput{
		Kind:      sitedom.DestinationLeadTask,
		ProjectID: &target,
	})
	if !errors.Is(err, sitedom.ErrLeadRoutingTargetNotAllowed) {
		t.Fatalf("err = %v, want ErrLeadRoutingTargetNotAllowed", err)
	}
	if len(auto.createdAutos) != 0 {
		t.Fatalf("automations = %+v, want none provisioned", auto.createdAutos)
	}
}

// Routing into the site's own project is not a cross-project write, so the list
// is never consulted and the form keeps working with no grants at all.
func TestSetFormDestinationLeadTaskAsksTheGateOnlyForAnotherProject(t *testing.T) {
	svc, repo, _, _, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	actor := uuid.New()
	members.addMember(projectID, actor)
	cross := svc.leadsCross.(*fakeLeadCross)
	formID := createForm(t, svc, projectID, siteID, "callback")

	if _, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, actor, formID, sitedom.SiteFormDestinationInput{
		Kind: sitedom.DestinationLeadTask,
	}); err != nil {
		t.Fatalf("SetFormDestination(home): %v", err)
	}
	if len(cross.asked) != 0 {
		t.Fatalf("gate calls = %v, want none for the site's own project", cross.asked)
	}
}

func TestSetFormDestinationLeadTaskRefusesAnUnknownAssignee(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")
	stranger := uuid.New()

	_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind:       sitedom.DestinationLeadTask,
		AssigneeID: &stranger,
	})
	if !errors.Is(err, sitedom.ErrLeadAssigneeInvalid) {
		t.Fatalf("err = %v, want ErrLeadAssigneeInvalid", err)
	}
	if got := repo.forms[formID]; got.LeadAssigneeID != nil {
		t.Errorf("the refusal still wrote an assignee: %+v", got)
	}
}

func TestSetFormDestinationLeadTaskCarriesTaskTypeDueAndEmail(t *testing.T) {
	svc, repo, auto, _, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	target := uuid.New()
	actor := uuid.New()
	members.addMember(target, actor)
	formID := createForm(t, svc, projectID, siteID, "callback")

	taskType := &taskdom.TaskType{ID: uuid.New(), ProjectID: target, Name: "Epic"}
	svc.WithLeadTaskTypes(&fakeLeadTaskTypes{byProject: map[uuid.UUID][]*taskdom.TaskType{
		target: {taskType},
	}})
	// The catalog mirrors the mail service: the target's own sendable boxes, a
	// read-only one and a frozen one, a workspace-wide box and another
	// project's. Only the first group is a candidate, and "Alpha" wins over
	// "zeta" regardless of order because the pick is by address.
	alpha := &maildom.Mailbox{ID: uuid.New(), ProjectID: &target, Email: "Alpha@target.ru", AllowSend: true, Status: maildom.MailboxActive}
	zeta := &maildom.Mailbox{ID: uuid.New(), ProjectID: &target, Email: "zeta@target.ru", AllowSend: true, Status: maildom.MailboxActive}
	otherProject := uuid.New()
	svc.WithLeadMailboxes(&fakeLeadMailboxes{boxes: []*maildom.Mailbox{
		zeta,
		{ID: uuid.New(), ProjectID: &target, Email: "aaa@target.ru", AllowSend: false, Status: maildom.MailboxActive},
		{ID: uuid.New(), ProjectID: &target, Email: "frozen@target.ru", AllowSend: true, Status: maildom.MailboxFrozen},
		{ID: uuid.New(), Email: "000@shared.ru", AllowSend: true, Status: maildom.MailboxActive},
		{ID: uuid.New(), ProjectID: &otherProject, Email: "000@other.ru", AllowSend: true, Status: maildom.MailboxActive},
		alpha,
	}})

	due := 0
	read, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, actor, formID, sitedom.SiteFormDestinationInput{
		Kind:         sitedom.DestinationLeadTask,
		ProjectID:    &target,
		TaskTypeID:   &taskType.ID,
		DueDays:      &due,
		NotifyEmails: []string{" sales@example.com ", "SALES@example.com", "owner@example.com"},
	})
	if err != nil {
		t.Fatalf("SetFormDestination: %v", err)
	}
	if read.Form.LeadTaskTypeID == nil || *read.Form.LeadTaskTypeID != taskType.ID {
		t.Errorf("stored task type = %v, want %s", read.Form.LeadTaskTypeID, taskType.ID)
	}
	if read.Form.LeadDueDays == nil || *read.Form.LeadDueDays != 0 {
		t.Errorf("stored due days = %v, want 0", read.Form.LeadDueDays)
	}
	wantEmails := []string{"sales@example.com", "owner@example.com"}
	if len(read.Form.LeadNotifyEmails) != len(wantEmails) {
		t.Fatalf("stored notify emails = %v, want %v", read.Form.LeadNotifyEmails, wantEmails)
	}
	for i, want := range wantEmails {
		if read.Form.LeadNotifyEmails[i] != want {
			t.Errorf("stored notify emails = %v, want %v", read.Form.LeadNotifyEmails, wantEmails)
		}
	}
	// The routing is baked into the graph: five nodes (no in-app notify — nobody
	// resolves), the create_task carries the type and the arrival-relative due
	// date, and the mail_send writes through the picked mailbox.
	if len(auto.nodes) != 5 {
		t.Fatalf("nodes added = %d, want 5 (with the mail_send node)", len(auto.nodes))
	}
	var action automationdom.ActionConfig
	if err := unmarshalNode(t, auto.nodes[3], &action); err != nil {
		t.Fatalf("action config: %v", err)
	}
	if action.Create == nil || action.Create.TaskTypeID == nil || *action.Create.TaskTypeID != taskType.ID {
		t.Errorf("task type = %+v, want %s", action.Create, taskType.ID)
	}
	dueValue, ok := action.Create.Dynamic["due_date"]
	if !ok || dueValue.Source != automationdom.DynamicSourceNow || dueValue.OffsetDays == nil || *dueValue.OffsetDays != 0 {
		t.Errorf("dynamic due_date = %+v, want now+0", dueValue)
	}
	mailNode := auto.nodes[4]
	if mailNode.Kind != automationdom.KindAction || automationdom.ActionType(mailNode.Type) != automationdom.ActionSendMail {
		t.Fatalf("fifth node = %s/%s, want action/mail_send", mailNode.Kind, mailNode.Type)
	}
	var mailCfg automationdom.ActionConfig
	if err := unmarshalNode(t, mailNode, &mailCfg); err != nil {
		t.Fatalf("mail config: %v", err)
	}
	if mailCfg.Mail == nil || mailCfg.Mail.MailboxID == nil || *mailCfg.Mail.MailboxID != alpha.ID {
		t.Errorf("mail mailbox = %+v, want %s", mailCfg.Mail, alpha.ID)
	}
	if len(mailCfg.Mail.To) != 2 || mailCfg.Mail.To[0] != "sales@example.com" || mailCfg.Mail.To[1] != "owner@example.com" {
		t.Errorf("mail recipients = %v, want the normalized list", mailCfg.Mail.To)
	}
	if !strings.Contains(mailCfg.Mail.Subject, "Marketing site") || !strings.Contains(mailCfg.Mail.Subject, "{{event.name}}") {
		t.Errorf("mail subject = %q, want the site name and the submission template", mailCfg.Mail.Subject)
	}
	if !strings.Contains(mailCfg.Mail.Text, "{{event.email}}") || !strings.Contains(mailCfg.Mail.Text, "{{event.message}}") {
		t.Errorf("mail text = %q, want the submission templates", mailCfg.Mail.Text)
	}
	if len(auto.edges) != 5 || auto.edges[4].SourceNodeID != auto.nodes[3].ID || auto.edges[4].TargetNodeID != mailNode.ID {
		t.Errorf("edges = %+v, want the mail node chained after create_task", auto.edges)
	}
}

func TestSetFormDestinationLeadTaskChainsMailAfterNotify(t *testing.T) {
	svc, repo, auto, _, members := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	assignee := uuid.New()
	members.addMember(projectID, assignee)
	formID := createForm(t, svc, projectID, siteID, "callback")
	box := &maildom.Mailbox{ID: uuid.New(), ProjectID: &projectID, Email: "noreply@example.com", AllowSend: true, Status: maildom.MailboxActive}
	svc.WithLeadMailboxes(&fakeLeadMailboxes{boxes: []*maildom.Mailbox{box}})

	if _, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind:         sitedom.DestinationLeadTask,
		AssigneeID:   &assignee,
		NotifyEmails: []string{"sales@example.com"},
	}); err != nil {
		t.Fatalf("SetFormDestination: %v", err)
	}
	// The in-app notify stays where it was, and the e-mail node follows it
	// rather than branching off create_task.
	if len(auto.nodes) != 6 {
		t.Fatalf("nodes added = %d, want 6 (create_task, notify, mail_send)", len(auto.nodes))
	}
	notify, mailNode := auto.nodes[4], auto.nodes[5]
	if automationdom.ActionType(notify.Type) != automationdom.ActionNotify {
		t.Fatalf("fifth node = %s, want action/notify", notify.Type)
	}
	if automationdom.ActionType(mailNode.Type) != automationdom.ActionSendMail {
		t.Fatalf("sixth node = %s, want action/mail_send", mailNode.Type)
	}
	if len(auto.edges) != 6 {
		t.Fatalf("edges = %d, want 6", len(auto.edges))
	}
	if last := auto.edges[5]; last.SourceNodeID != notify.ID || last.TargetNodeID != mailNode.ID {
		t.Errorf("last edge = %s → %s, want notify → mail_send", last.SourceNodeID, last.TargetNodeID)
	}
}

func TestSetFormDestinationLeadTaskRefusesABadTaskType(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")
	foreignType := uuid.New()
	svc.WithLeadTaskTypes(&fakeLeadTaskTypes{byProject: map[uuid.UUID][]*taskdom.TaskType{
		projectID: {{ID: uuid.New(), ProjectID: projectID}},
	}})

	_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind:       sitedom.DestinationLeadTask,
		TaskTypeID: &foreignType,
	})
	if !errors.Is(err, sitedom.ErrLeadTaskTypeInvalid) {
		t.Fatalf("err = %v, want ErrLeadTaskTypeInvalid", err)
	}
	if got := repo.forms[formID]; got.LeadTaskTypeID != nil {
		t.Errorf("the refusal still wrote a task type: %+v", got)
	}

	// With no catalog wired a named type cannot be checked, so the write is
	// refused as unavailable rather than trusting an unverified id.
	svc2, repo2, _, _, _ := newLeadsService(t)
	site2 := firstSiteID(repo2)
	project2 := repo2.sites[site2].ProjectID
	form2 := createForm(t, svc2, project2, site2, "callback")
	_, _, err = svc2.SetFormDestination(context.Background(), project2, site2, uuid.New(), form2, sitedom.SiteFormDestinationInput{
		Kind:       sitedom.DestinationLeadTask,
		TaskTypeID: &foreignType,
	})
	if !errors.Is(err, sitedom.ErrLeadIntakeUnavailable) {
		t.Fatalf("unwired err = %v, want ErrLeadIntakeUnavailable", err)
	}
}

func TestSetFormDestinationLeadTaskRefusesBadDueDays(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")

	for _, days := range []int{-1, sitedom.MaxLeadDueDays + 1} {
		bad := days
		_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
			Kind:    sitedom.DestinationLeadTask,
			DueDays: &bad,
		})
		if !errors.Is(err, sitedom.ErrLeadDueDaysInvalid) {
			t.Fatalf("due days %d: err = %v, want ErrLeadDueDaysInvalid", days, err)
		}
	}
	if got := repo.forms[formID]; got.LeadDueDays != nil {
		t.Errorf("the refusal still wrote due days: %+v", got)
	}
}

func TestSetFormDestinationLeadTaskRefusesBadNotifyEmails(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")
	box := &maildom.Mailbox{ID: uuid.New(), ProjectID: &projectID, Email: "noreply@example.com", AllowSend: true, Status: maildom.MailboxActive}
	svc.WithLeadMailboxes(&fakeLeadMailboxes{boxes: []*maildom.Mailbox{box}})

	tooMany := make([]string, 0, sitedom.MaxLeadNotifyEmails+1)
	for i := 0; i <= sitedom.MaxLeadNotifyEmails; i++ {
		tooMany = append(tooMany, "user"+string(rune('a'+i))+"@example.com")
	}
	cases := [][]string{
		{"not-an-email"},
		{"a@b"},
		{"Name <sales@example.com>"},
		tooMany,
	}
	for _, emails := range cases {
		_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
			Kind:         sitedom.DestinationLeadTask,
			NotifyEmails: emails,
		})
		if !errors.Is(err, sitedom.ErrLeadNotifyEmailsInvalid) {
			t.Fatalf("emails %v: err = %v, want ErrLeadNotifyEmailsInvalid", emails, err)
		}
	}
	if got := repo.forms[formID]; got.LeadNotifyEmails != nil {
		t.Errorf("the refusal still wrote notify emails: %+v", got)
	}
}

func TestSetFormDestinationLeadTaskRefusesNotifyWithoutMailbox(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")
	otherProject := uuid.New()
	// Workspace-wide, another project's, read-only and frozen: none is a
	// sendable mailbox of this project.
	svc.WithLeadMailboxes(&fakeLeadMailboxes{boxes: []*maildom.Mailbox{
		{ID: uuid.New(), Email: "shared@example.com", AllowSend: true, Status: maildom.MailboxActive},
		{ID: uuid.New(), ProjectID: &otherProject, Email: "other@example.com", AllowSend: true, Status: maildom.MailboxActive},
		{ID: uuid.New(), ProjectID: &projectID, Email: "ro@example.com", AllowSend: false, Status: maildom.MailboxActive},
		{ID: uuid.New(), ProjectID: &projectID, Email: "frozen@example.com", AllowSend: true, Status: maildom.MailboxFrozen},
	}})

	_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind:         sitedom.DestinationLeadTask,
		NotifyEmails: []string{"sales@example.com"},
	})
	if !errors.Is(err, sitedom.ErrLeadNotifyMailboxMissing) {
		t.Fatalf("err = %v, want ErrLeadNotifyMailboxMissing", err)
	}
	if got := repo.forms[formID]; got.LeadNotifyEmails != nil || got.AutomationID != nil || got.NodeID != nil {
		t.Errorf("the refusal still wrote the form: %+v", got)
	}
}

// -------------------------------------------------------------------------
// An automation destination
// -------------------------------------------------------------------------

func TestSetFormDestinationAutomationActivatesAndAddsAWebhookNode(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")

	autoID := uuid.New()
	crm := &automationdom.Automation{ID: autoID, ProjectID: projectID, Name: "CRM sync", Status: automationdom.StatusInactive}
	auto.autos = []*automationdom.Automation{crm}
	auto.Graph = automationGraph(crm)

	read, token, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind:         sitedom.DestinationAutomation,
		AutomationID: &autoID,
	})
	if err != nil {
		t.Fatalf("SetFormDestination: %v", err)
	}
	// A graph the engine has not activated would never fire its webhook, so the
	// write activates it.
	if auto.activated != 1 {
		t.Errorf("activations = %d, want 1", auto.activated)
	}
	if len(auto.nodes) != 1 {
		t.Fatalf("nodes added = %d, want the webhook node the automation lacked", len(auto.nodes))
	}
	node := auto.nodes[0]
	if node.Kind != automationdom.KindTrigger || automationdom.TriggerType(node.Type) != automationdom.TriggerAPITrigger {
		t.Errorf("node = %s/%s, want trigger/api_trigger", node.Kind, node.Type)
	}
	// An empty config, not none: the worker unmarshals the trigger's config. An
	// automation destination owns no inbox task, so the trigger points nowhere.
	var cfg automationdom.TriggerConfig
	if err := unmarshalNode(t, node, &cfg); err != nil {
		t.Fatalf("trigger config: %v", err)
	}
	if cfg.TargetTaskID != nil {
		t.Errorf("trigger target task = %v, want none for an automation destination", cfg.TargetTaskID)
	}
	if node.AutomationID != autoID {
		t.Errorf("node belongs to %s, want %s", node.AutomationID, autoID)
	}
	if read.Form.DestinationKind != sitedom.DestinationAutomation {
		t.Errorf("destination kind = %q", read.Form.DestinationKind)
	}
	if read.Form.AutomationID == nil || *read.Form.AutomationID != autoID {
		t.Errorf("automation = %v, want %s", read.Form.AutomationID, autoID)
	}
	if read.WebhookPath != leadWebhookPathPrefix+node.ID.String() {
		t.Errorf("webhook path = %q, want the new node's", read.WebhookPath)
	}
	if token == "" || read.Token != token || !read.HasToken {
		t.Errorf("token = %q (has_token=%v), want the minted credential", read.Token, read.HasToken)
	}
	// An automation destination owns no lead task, so no inbox link is offered.
	if read.InboxTaskID != nil {
		t.Errorf("inbox task = %v, want none for an automation destination", read.InboxTaskID)
	}
	// The lead routing is gone: the form no longer posts into a Paca board.
	if read.Form.LeadProjectID != nil || read.Form.LeadTags != nil || read.Form.LeadAssigneeID != nil {
		t.Errorf("lead routing survived: %+v", read.Form)
	}
}

func TestSetFormDestinationAutomationClearsLeadTaskFields(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")

	// A row that once carried the lead_task 2.0 routing (migration 000156).
	form := repo.forms[formID]
	typeID := uuid.New()
	due := 3
	form.LeadTaskTypeID = &typeID
	form.LeadDueDays = &due
	form.LeadNotifyEmails = []string{"sales@example.com"}

	autoID := uuid.New()
	crm := &automationdom.Automation{ID: autoID, ProjectID: projectID, Name: "CRM sync", Status: automationdom.StatusActive}
	auto.Graph = automationGraph(crm)

	read, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind:         sitedom.DestinationAutomation,
		AutomationID: &autoID,
	})
	if err != nil {
		t.Fatalf("SetFormDestination: %v", err)
	}
	if read.Form.LeadTaskTypeID != nil || read.Form.LeadDueDays != nil || read.Form.LeadNotifyEmails != nil {
		t.Errorf("lead_task 2.0 routing survived an automation destination: %+v", read.Form)
	}
	if stored := repo.forms[formID]; stored.LeadTaskTypeID != nil || stored.LeadDueDays != nil || stored.LeadNotifyEmails != nil {
		t.Errorf("lead_task 2.0 routing survived in the row: %+v", stored)
	}
}

func TestSetFormDestinationAutomationUsesANamedNodeAndKeepsItsToken(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")

	autoID := uuid.New()
	nodeID := uuid.New()
	crm := &automationdom.Automation{ID: autoID, ProjectID: projectID, Name: "CRM sync", Status: automationdom.StatusActive}
	auto.autos = []*automationdom.Automation{crm}
	auto.Graph = automationGraph(crm,
		webhookNode(nodeID, autoID),
		&automationdom.Node{ID: uuid.New(), AutomationID: autoID, Kind: automationdom.KindAction, Type: string(automationdom.ActionCreateTask)},
	)

	in := sitedom.SiteFormDestinationInput{Kind: sitedom.DestinationAutomation, AutomationID: &autoID, NodeID: &nodeID}
	first, token, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, in)
	if err != nil {
		t.Fatalf("SetFormDestination: %v", err)
	}
	if token == "" || first.WebhookPath != leadWebhookPathPrefix+nodeID.String() {
		t.Fatalf("first write = %q/%q, want the named node's path", token, first.WebhookPath)
	}
	// The node already existed, so nothing was added and the active automation
	// was left alone.
	if len(auto.nodes) != 0 || auto.activated != 0 {
		t.Errorf("nodes=%d activations=%d, want the existing graph untouched", len(auto.nodes), auto.activated)
	}
	calls := auto.tokenCalls

	// Pointing the form at the node it already posts to keeps the credential:
	// minting would revoke a token the live page may be using.
	again, kept, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, in)
	if err != nil {
		t.Fatalf("second SetFormDestination: %v", err)
	}
	if kept != "" {
		t.Errorf("token = %q, want the existing credential kept", kept)
	}
	if again.Token != first.Token || !again.HasToken {
		t.Errorf("token = %q, want %q", again.Token, first.Token)
	}
	if auto.tokenCalls != calls {
		t.Errorf("token generations = %d, want no new one", auto.tokenCalls)
	}
}

func TestSetFormDestinationAutomationRefusesWhatItCannotUse(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")
	autoID := uuid.New()

	t.Run("a foreign automation", func(t *testing.T) {
		// The engine scopes a graph read by project, so anything it cannot answer
		// with is one the site's owner may not see.
		auto.Graph = nil
		auto.getAutomationErr = errors.New("automation not found")
		_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
			Kind:         sitedom.DestinationAutomation,
			AutomationID: &autoID,
		})
		if !errors.Is(err, sitedom.ErrSiteFormAutomationForbidden) {
			t.Errorf("err = %v, want ErrSiteFormAutomationForbidden", err)
		}
		auto.getAutomationErr = nil
	})

	t.Run("a node that is not a webhook", func(t *testing.T) {
		crm := &automationdom.Automation{ID: autoID, ProjectID: projectID, Name: "CRM sync", Status: automationdom.StatusActive}
		action := &automationdom.Node{ID: uuid.New(), AutomationID: autoID, Kind: automationdom.KindAction, Type: string(automationdom.ActionCreateTask)}
		auto.Graph = automationGraph(crm, action)
		_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
			Kind:         sitedom.DestinationAutomation,
			AutomationID: &autoID,
			NodeID:       &action.ID,
		})
		if !errors.Is(err, sitedom.ErrSiteFormNodeInvalid) {
			t.Errorf("err = %v, want ErrSiteFormNodeInvalid", err)
		}
	})

	t.Run("no automation named", func(t *testing.T) {
		_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
			Kind: sitedom.DestinationAutomation,
		})
		if !errors.Is(err, sitedom.ErrSiteFormDestinationInvalid) {
			t.Errorf("err = %v, want ErrSiteFormDestinationInvalid", err)
		}
	})

	t.Run("an unknown kind", func(t *testing.T) {
		_, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
			Kind: "email",
		})
		if !errors.Is(err, sitedom.ErrSiteFormDestinationInvalid) {
			t.Errorf("err = %v, want ErrSiteFormDestinationInvalid", err)
		}
	})
}

// -------------------------------------------------------------------------
// The credential, the runs and the picker
// -------------------------------------------------------------------------

func TestRegenerateFormTokenMintsAndSeals(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")

	// A form with no destination yet is provisioned first, so the call always
	// ends with a credential the form can post under.
	first, err := svc.RegenerateFormToken(context.Background(), projectID, siteID, formID)
	if err != nil {
		t.Fatalf("first RegenerateFormToken: %v", err)
	}
	if first == "" || auto.tokenCalls != 1 {
		t.Fatalf("token = %q, generations = %d, want one minted token", first, auto.tokenCalls)
	}
	form := repo.forms[formID]
	if form.SealedToken == nil || *form.SealedToken != first {
		t.Errorf("sealed = %v, want the plaintext (no encryptor = passthrough)", form.SealedToken)
	}

	second, err := svc.RegenerateFormToken(context.Background(), projectID, siteID, formID)
	if err != nil {
		t.Fatalf("second RegenerateFormToken: %v", err)
	}
	if first == second {
		t.Errorf("the token was not revoked: both calls returned %q", first)
	}
	if form.SealedToken == nil || *form.SealedToken != second {
		t.Errorf("sealed = %v, want the latest plaintext", form.SealedToken)
	}
}

func TestListFormRunsNeedsADestination(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	formID := createForm(t, svc, projectID, siteID, "callback")

	if _, err := svc.ListFormRuns(context.Background(), projectID, siteID, formID, 10); !errors.Is(err, sitedom.ErrSiteFormNoDestination) {
		t.Errorf("err = %v, want ErrSiteFormNoDestination", err)
	}

	if _, _, err := svc.SetFormDestination(context.Background(), projectID, siteID, uuid.New(), formID, sitedom.SiteFormDestinationInput{
		Kind: sitedom.DestinationLeadTask,
	}); err != nil {
		t.Fatalf("SetFormDestination: %v", err)
	}
	auto.runs = []*automationdom.Run{{ID: uuid.New(), Status: automationdom.RunStatusCompleted}}

	runs, err := svc.ListFormRuns(context.Background(), projectID, siteID, formID, 0)
	if err != nil {
		t.Fatalf("ListFormRuns: %v", err)
	}
	if len(runs) != 1 {
		t.Errorf("runs = %d, want 1", len(runs))
	}
	if auto.lastLimit != 20 {
		t.Errorf("limit passed to the engine = %d, want the default 20", auto.lastLimit)
	}
	if _, err := svc.ListFormRuns(context.Background(), projectID, siteID, formID, 500); err != nil {
		t.Fatalf("ListFormRuns over cap: %v", err)
	}
	if auto.lastLimit != 20 {
		t.Errorf("limit passed to the engine = %d, want the clamped 20", auto.lastLimit)
	}
}

func TestListFormDestinationsOffersTheProjectsWebhookNodes(t *testing.T) {
	svc, repo, auto, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID

	crm := &automationdom.Automation{ID: uuid.New(), ProjectID: projectID, Name: "CRM sync", Status: automationdom.StatusActive}
	draft := &automationdom.Automation{ID: uuid.New(), ProjectID: projectID, Name: "Newsletter", Status: automationdom.StatusInactive}
	auto.autos = []*automationdom.Automation{crm, draft}
	nodeID := uuid.New()
	auto.Graph = automationGraph(crm,
		webhookNode(nodeID, crm.ID),
		&automationdom.Node{ID: uuid.New(), AutomationID: crm.ID, Kind: automationdom.KindAction, Type: string(automationdom.ActionCreateTask)},
	)

	opts, err := svc.ListFormDestinations(context.Background(), projectID, siteID)
	if err != nil {
		t.Fatalf("ListFormDestinations: %v", err)
	}
	if len(opts) != 2 {
		t.Fatalf("options = %d, want the project's two automations", len(opts))
	}
	if opts[0].Name != "CRM sync" || opts[0].Status != string(automationdom.StatusActive) {
		t.Errorf("first option = %+v, want the active CRM automation", opts[0])
	}
	if opts[1].Name != "Newsletter" || opts[1].Status != string(automationdom.StatusInactive) {
		t.Errorf("second option = %+v, want the inactive one with its state", opts[1])
	}
	// Only api_trigger nodes are entry points; the action node is not one.
	if len(opts[0].WebhookNodes) != 1 || opts[0].WebhookNodes[0].NodeID != nodeID {
		t.Errorf("webhook nodes = %+v, want the trigger alone", opts[0].WebhookNodes)
	}

	// A failed listing is the picker's error, not an empty list.
	auto.listAutosErr = errors.New("engine down")
	if _, err := svc.ListFormDestinations(context.Background(), projectID, siteID); err == nil {
		t.Error("err = nil, want the engine's failure carried out")
	}
}

func TestSiteFormReadsRefuseAnotherSitesForm(t *testing.T) {
	svc, repo, _, _, _ := newLeadsService(t)
	siteID := firstSiteID(repo)
	projectID := repo.sites[siteID].ProjectID
	foreign := createForm(t, svc, projectID, siteID, "callback")

	// A second site in the same project: the form belongs to the first one.
	other := &sitedom.Site{ID: uuid.New(), ProjectID: projectID, Name: "Docs", Slug: "docs", Status: sitedom.StatusReady}
	repo.sites[other.ID] = other

	if err := svc.DeleteSiteForm(context.Background(), projectID, other.ID, foreign); !errors.Is(err, sitedom.ErrSiteFormNotFound) {
		t.Errorf("err = %v, want ErrSiteFormNotFound", err)
	}
	if _, _, err := svc.SetFormDestination(context.Background(), projectID, other.ID, uuid.New(), foreign, sitedom.SiteFormDestinationInput{
		Kind: sitedom.DestinationLeadTask,
	}); !errors.Is(err, sitedom.ErrSiteFormNotFound) {
		t.Errorf("err = %v, want ErrSiteFormNotFound", err)
	}
	if _, err := svc.ListFormRuns(context.Background(), projectID, other.ID, foreign, 10); !errors.Is(err, sitedom.ErrSiteFormNotFound) {
		t.Errorf("err = %v, want ErrSiteFormNotFound", err)
	}
}

// -------------------------------------------------------------------------
// Helpers
// -------------------------------------------------------------------------

// unmarshalNode reads one node's config into out.
func unmarshalNode(t *testing.T, node *automationdom.Node, out any) error {
	t.Helper()
	return json.Unmarshal(node.Config, out)
}
