package sitesvc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"strings"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// Lead intake (slice D of the Astro Sites architecture plan, extended by
// slice H of the growth plan): a lead is a task. The site's form posts to
// the site's webhook node — the existing public automation entry POST
// /api/v1/webhooks/automations/{nodeId} — and the provisioned automation
// walks the event's fields ({{event.*}}) through two anti-spam conditions
// into a create_task block under the site's "Leads" inbox task.
//
// The intake is provisioned lazily on the first leads read (or token
// request): the inbox task, the api_trigger → honeypot → timing →
// create_task → notify automation, its activation and the webhook token,
// sealed like a publish target's secret. Two concurrent first-reads could
// provision two automations — the window is one user click on a fresh site
// and the loser is a draft the builder can delete, so no lock is taken for
// an MVP.
//
// Since migration 000152 the intake is one of the site's named forms — its
// 'main' row — and the graph builder below is shared with every other form.
// The methods here are therefore the legacy /leads shape over that row: what
// they answer and the endpoints they serve have not changed.
//
// Routing (slice H, decision 8): the intake lives in the site's own project
// by default; routing a site's leads into another project re-provisions the
// whole graph in the receiver project (create_task can never cross project
// boundaries), mints a fresh webhook token there and deactivates the old
// intake afterwards.

// leadWebhookPathPrefix is the public route the site form posts to; the web
// layer builds the absolute URL from its own origin, the same way the
// automation builder shows a node's webhook.
const leadWebhookPathPrefix = "/api/v1/webhooks/automations/"

// leadTaskTitle is the create_task title template. The run id keeps every
// lead distinct: create_task deduplicates on parent+title, and an unresolved
// {{event.name}} stays verbatim (vartemplate leaves unknown keys alone), so
// a form that sends no name would otherwise collapse every lead onto one
// task.
const leadTaskTitle = "{{event.name}} — {{automation.run_id}}"

// leadTaskTag marks the tasks the intake creates, so the project can filter
// leads out of its board without a dedicated entity (decision: a lead is a
// task, no CRM subsystem). Routing adds the site-configured tags on top.
const leadTaskTag = "site-lead"

// Anti-spam event fields (slice H, decision 9): the form snippet carries a
// hidden honeypot input and the seconds the form took to fill. Both ride the
// webhook body as ordinary {{event.*}} fields; the provisioned graph's
// condition nodes read them.
const (
	leadHoneypotField = "honeypot"
	leadTimingField   = "lead_seconds"
	// leadTimingSlowSeconds is the fill-time floor: a submission faster than
	// this is a bot replaying the form, a slower one is a human.
	leadTimingSlowSeconds = 3
)

// Condition edge handles of the intake graph. A condition branch's handle is
// the only wire the walk may follow from that node (walkCondition matches
// edges by SourceHandle); a branch without an edge ends the run — which is
// exactly how a suspicious submission is dropped without a task.
const (
	leadHandleClean    = "clean"     // honeypot empty → the submission is human-shaped
	leadHandleNoTiming = "no_timing" // the form sent no timing field → trust it
	leadHandleSlow     = "slow"      // the form took at least leadTimingSlowSeconds
)

// leadAutomations is the slice of the automation engine the intake needs —
// the full automationdom.Service satisfies it structurally, and the tests
// fake only this surface.
type leadAutomations interface {
	CreateAutomation(ctx context.Context, in automationdom.CreateAutomationInput) (*automationdom.Automation, error)
	AddNode(ctx context.Context, projectID, automationID uuid.UUID, in automationdom.AddNodeInput) (*automationdom.Node, error)
	AddEdge(ctx context.Context, projectID, automationID uuid.UUID, in automationdom.AddEdgeInput) (*automationdom.Edge, error)
	Activate(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Automation, error)
	Deactivate(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Automation, error)
	GetAutomation(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Graph, error)
	GenerateWebhookToken(ctx context.Context, projectID, automationID, nodeID uuid.UUID, actor automationdom.WebhookTokenActor) (*automationdom.WebhookToken, string, error)
	ListAutomations(ctx context.Context, projectID uuid.UUID, status *automationdom.Status, search *string, cursor *string, limit int) ([]*automationdom.Automation, bool, error)
	ListRuns(ctx context.Context, projectID, automationID uuid.UUID, cursorAfter *string, limit int) ([]*automationdom.Run, bool, error)
}

// leadTasks is the slice of the task service the intake needs — the inbox
// task creation. The full taskdom.Service satisfies it structurally.
type leadTasks interface {
	CreateTask(ctx context.Context, in taskdom.CreateTaskInput) (*taskdom.Task, error)
}

// leadMembers is the slice of the project domain the intake needs — the
// account → project-member resolution the routing's assignee and the lead
// notification both ride on (NotifyAction.MemberIDs and TaskCreate.AssigneeIDs
// are project_members ids, never account ids).
type leadMembers interface {
	FindMember(ctx context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error)
}

// leadCrossGate is the slice of the project domain the routing asks before it
// writes anywhere but at home: may the acting project perform the operation in
// that target. Membership answers "this person could file the task by hand"; the
// allow-list answers "this site is allowed to file tasks there", and the second
// one is a super admin's decision (migration 000155).
type leadCrossGate interface {
	EnsureCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error
}

// leadTaskTypes is the slice of the task service a lead task's type is
// validated against (migration 000156): a type named on the routing has to
// exist in the target project, or the created task would carry a type from
// somebody else's scheme. The full taskdom.Service satisfies it structurally.
type leadTaskTypes interface {
	ListTaskTypes(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskType, error)
}

// leadMailboxes is the slice of the mail service a lead notification's mailbox
// is picked through (migration 000156): the sendable mailbox the target
// project owns. The full maildom.Service satisfies it structurally.
type leadMailboxes interface {
	ListMailboxes(ctx context.Context, projectID uuid.UUID) ([]*maildom.Mailbox, error)
}

// WithLeads wires the lead intake's collaborators — the automation engine
// that owns the webhook node, the task service the inbox task is created
// through and the project member repository the routing resolves through.
// The parameters are the narrow slices above, so the full
// automationdom/taskdom services and the project member repository satisfy
// them structurally and the tests fake only what the intake actually calls.
// Optional: without automations/tasks every leads method fails with
// ErrLeadIntakeUnavailable instead of provisioning; without members the
// intake still provisions, it just resolves no assignee and skips the
// notify node.
func (s *Service) WithLeads(automations leadAutomations, tasks leadTasks, members leadMembers) *Service {
	s.leadsAutomations = automations
	s.leadsTasks = tasks
	s.leadsMembers = members
	return s
}

// WithCrossProjectGate wires the allow-list a lead routing reads before it
// provisions anything in another project. Required for that one case: an unwired
// gate refuses the write rather than letting it through, so a build that forgets
// the option cannot open the hole the list exists to close. Routing into the site's
// own project never asks it.
func (s *Service) WithCrossProjectGate(gate leadCrossGate) *Service {
	s.leadsCross = gate
	return s
}

// WithLeadTaskTypes wires the task catalog a lead task's type is validated
// against (migration 000156). Optional: without it a destination that names a
// task type fails with ErrLeadIntakeUnavailable, while a destination without
// one provisions exactly as before.
func (s *Service) WithLeadTaskTypes(types leadTaskTypes) *Service {
	s.leadTaskTypes = types
	return s
}

// WithLeadMailboxes wires the mail service a lead notification picks its
// sending mailbox through (migration 000156). Optional: without it a
// destination that asks for an e-mail notification fails with
// ErrLeadNotifyMailboxMissing rather than provisioning a graph whose mail_send
// node could never send.
func (s *Service) WithLeadMailboxes(mailboxes leadMailboxes) *Service {
	s.leadMailboxes = mailboxes
	return s
}

// leadRouting is where one graph sends its leads: the project the task lands
// in, the extra tags the task carries and the default assignee. The legacy
// site-level intake reads all three off the site row; a named form reads them
// off its own row (migration 000152), so the graph builder takes them as a
// value rather than reaching into a site.
type leadRouting struct {
	// Target is the project the intake lives in: the receiver when routing
	// points elsewhere, the site's own project otherwise (slice H's default).
	Target uuid.UUID
	Tags   []string
	// Assignee is the account the lead task is assigned to by default; nil
	// leaves it unassigned.
	Assignee *uuid.UUID
	// Label names the graph inside the builder: empty for the site-level
	// intake, the form's display name for a named one, so two forms of one
	// site stay distinguishable in the automation list.
	Label string
	// TaskTypeID is the task type of the created task in the target project;
	// nil keeps the project's default type (migration 000156).
	TaskTypeID *uuid.UUID
	// DueDays is the created task's due date relative to arrival: 0 is today,
	// N is N days after the submission; nil leaves the due date unset.
	DueDays *int
	// NotifyEmails are the explicit e-mail recipients of the lead
	// notification. Non-empty adds a mail_send node after the in-app notify.
	NotifyEmails []string
	// MailboxID is the sendable mailbox the notification goes out through; nil
	// lets provisioning pick the target project's own.
	MailboxID *uuid.UUID
}

// leadRoutingForForm is the routing a named form carries: its own target when
// the form routes elsewhere, the site's own project otherwise.
func leadRoutingForForm(site *sitedom.Site, form *sitedom.SiteForm) leadRouting {
	target := site.ProjectID
	if form.LeadProjectID != nil {
		target = *form.LeadProjectID
	}
	return leadRouting{
		Target:       target,
		Tags:         form.LeadTags,
		Assignee:     form.LeadAssigneeID,
		Label:        formDisplayName(form),
		TaskTypeID:   form.LeadTaskTypeID,
		DueDays:      form.LeadDueDays,
		NotifyEmails: form.LeadNotifyEmails,
	}
}

// normalizeLeadNotifyEmails trims, de-duplicates and validates the lead
// notification's explicit recipient list. Blanks are dropped; an entry that is
// not a deliverable address (the mail service's own rule: a bare path with a
// dotted domain, nothing longer than RFC 5321 allows) or a list over the cap
// refuses the whole write, because a half-delivered notification list is worse
// than a clear refusal. An empty result means "no e-mail notification".
func normalizeLeadNotifyEmails(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		addr := strings.TrimSpace(raw)
		if addr == "" {
			continue
		}
		if len(addr) > sitedom.MaxLeadNotifyEmailLength {
			return nil, sitedom.ErrLeadNotifyEmailsInvalid
		}
		parsed, err := mail.ParseAddress(addr)
		if err != nil || parsed.Address != addr || !strings.Contains(parsed.Address, "@") {
			return nil, sitedom.ErrLeadNotifyEmailsInvalid
		}
		if _, after, found := strings.Cut(parsed.Address, "@"); !found || !strings.Contains(after, ".") {
			return nil, sitedom.ErrLeadNotifyEmailsInvalid
		}
		key := strings.ToLower(addr)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, addr)
	}
	if len(out) > sitedom.MaxLeadNotifyEmails {
		return nil, sitedom.ErrLeadNotifyEmailsInvalid
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// resolveLeadMailbox picks the mailbox a lead notification writes through: the
// first sendable mailbox the target project itself owns, by address — the
// worker's mail_send refuses a workspace-wide mailbox or one of another
// project, so neither is a candidate. Nil when the project has none; the
// caller decides whether that is a refusal (destination write) or an error
// (provisioning).
func (s *Service) resolveLeadMailbox(ctx context.Context, target uuid.UUID) (*uuid.UUID, error) {
	if s.leadMailboxes == nil {
		return nil, nil
	}
	boxes, err := s.leadMailboxes.ListMailboxes(ctx, target)
	if err != nil {
		return nil, err
	}
	var picked *maildom.Mailbox
	for _, box := range boxes {
		if box == nil || box.ProjectID == nil || *box.ProjectID != target || !box.Sendable() {
			continue
		}
		if picked == nil ||
			strings.ToLower(box.Email) < strings.ToLower(picked.Email) ||
			(strings.ToLower(box.Email) == strings.ToLower(picked.Email) && box.ID.String() < picked.ID.String()) {
			picked = box
		}
	}
	if picked == nil {
		return nil, nil
	}
	id := picked.ID
	return &id, nil
}

// leadMailSubject and leadMailText are the fixed notification template the
// provisioned graph carries: the site is baked in at provisioning, the
// submission's own fields stay {{event.*}} templates rendered at run time.
func leadMailSubject(site *sitedom.Site) string {
	return fmt.Sprintf("New lead from the %s site — {{event.name}}", site.Name)
}

func leadMailText(site *sitedom.Site) string {
	return fmt.Sprintf(
		"A new submission arrived through the %s site's form.\n\nName: {{event.name}}\nEmail: {{event.email}}\nMessage: {{event.message}}",
		site.Name,
	)
}

// leadTagsOrEmpty keeps the intake's tag list a JSON array even when the
// routing adds no tags: the web client joins intake.tags unconditionally, so a
// null there crashes the site detail page.
func leadTagsOrEmpty(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

// leadTaskTags is the tag set every lead task carries: the site-lead marker
// plus whatever the routing adds.
func leadTaskTags(tags []string) []string {
	out := make([]string, 0, len(tags)+1)
	out = append(out, leadTaskTag)
	return append(out, tags...)
}

// leadInboxTitle and leadAutomationName name one graph after the site, with the
// form's label appended once a site carries named forms. The site-level intake
// keeps the names it has always had.
func leadInboxTitle(site *sitedom.Site, r leadRouting) string {
	if r.Label == "" {
		return fmt.Sprintf("Leads — %s", site.Name)
	}
	return fmt.Sprintf("Leads — %s · %s", site.Name, r.Label)
}

func leadAutomationName(site *sitedom.Site, r leadRouting) string {
	if r.Label == "" {
		return fmt.Sprintf("Site leads — %s", site.Name)
	}
	return fmt.Sprintf("Site leads — %s · %s", site.Name, r.Label)
}

// LeadIntake returns the site's lead intake, provisioning it on first call.
// Since migration 000152 the intake lives on the site's 'main' form, so this is
// that form's answer in the shape the /leads endpoints have always returned.
func (s *Service) LeadIntake(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteLeadIntake, error) {
	site, form, err := s.mainForm(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if form.AutomationID == nil || form.NodeID == nil {
		res, err := s.provisionFormGraph(ctx, site, form, leadRoutingForForm(site, form), form.LeadProjectID)
		if err != nil {
			return nil, err
		}
		s.syncFormsFile(ctx, site)
		return s.leadIntakeOf(ctx, site, form, res)
	}
	return s.leadIntakeOf(ctx, site, form, nil)
}

// leadIntakeOf assembles the legacy answer from a form's row. res is the graph
// this call just built — nil on a read, where the credential comes from the
// row's sealed copy and the inbox task has to be dug out of the trigger's
// config.
func (s *Service) leadIntakeOf(ctx context.Context, site *sitedom.Site, form *sitedom.SiteForm, res *leadGraphResult) (*sitedom.SiteLeadIntake, error) {
	if form.AutomationID == nil || form.NodeID == nil {
		return nil, sitedom.ErrLeadIntakeUnavailable
	}
	token := ""
	if res != nil {
		token = res.Token
	}
	intake := &sitedom.SiteLeadIntake{
		AutomationID:    *form.AutomationID,
		NodeID:          *form.NodeID,
		WebhookPath:     leadWebhookPathPrefix + form.NodeID.String(),
		Token:           token,
		HasToken:        token != "",
		TargetProjectID: formLeadTarget(site, form),
		Tags:            leadTagsOrEmpty(form.LeadTags),
		AssigneeID:      form.LeadAssigneeID,
	}
	if token == "" && form.SealedToken != nil && *form.SealedToken != "" {
		plain, err := s.decryptSecret(*form.SealedToken)
		if err != nil {
			return nil, err
		}
		intake.Token = plain
		intake.HasToken = true
	}
	if res != nil {
		// A graph built here knows the task it posts under; no read-back.
		inboxID := res.InboxTaskID
		intake.InboxTaskID = &inboxID
		return intake, nil
	}
	// Best effort: the inbox task lives in the trigger node's config, so
	// a graph the engine cannot read back costs the UI its link, never
	// the intake itself.
	intake.InboxTaskID = s.inboxTaskIDFor(ctx, intake.TargetProjectID, intake.AutomationID)
	return intake, nil
}

// RegenerateLeadToken revokes the site's current webhook token and mints a
// new one on its 'main' form, returning the plaintext — the only time it
// is available. The intake is provisioned first when it does not exist yet.
func (s *Service) RegenerateLeadToken(ctx context.Context, projectID, siteID uuid.UUID) (string, error) {
	site, form, err := s.mainForm(ctx, projectID, siteID)
	if err != nil {
		return "", err
	}
	return s.mintFormToken(ctx, site, form)
}

// ListLeadRuns returns the newest page of the intake automation's runs.
func (s *Service) ListLeadRuns(ctx context.Context, projectID, siteID uuid.UUID, limit int) ([]*automationdom.Run, error) {
	intake, err := s.LeadIntake(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	runs, _, err := s.leadsAutomations.ListRuns(ctx, intake.TargetProjectID, intake.AutomationID, nil, limit)
	return runs, err
}

// UpdateLeadRouting reconfigures where the site's leads land (slice H,
// decision 8). The routing is baked into the provisioned graph, so any change
// re-provisions the intake: the new graph goes live first and the previous
// automation is deactivated afterwards — a deactivation failure can never
// leave a dead form. The returned intake carries the fresh plaintext token.
func (s *Service) UpdateLeadRouting(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SiteLeadRoutingInput) (*sitedom.SiteLeadIntake, error) {
	site, form, err := s.mainForm(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	read, res, err := s.setFormDestination(ctx, site, form, actorID, sitedom.SiteFormDestinationInput{
		Kind:       sitedom.DestinationLeadTask,
		ProjectID:  in.ProjectID,
		Tags:       in.Tags,
		AssigneeID: in.AssigneeID,
	})
	if err != nil {
		return nil, err
	}
	return s.leadIntakeOf(ctx, site, read.Form, res)
}

// leadGraphResult is what one built graph leaves behind: the pointers the
// caller records, the project it lives in and the plaintext credential.
type leadGraphResult struct {
	AutomationID uuid.UUID
	NodeID       uuid.UUID
	// InboxTaskID is the task every lead becomes a child of.
	InboxTaskID uuid.UUID
	Target      uuid.UUID
	// Token is the plaintext webhook credential.
	Token string
}

// provisionGraph builds one lead graph from scratch: the inbox task, the
// api_trigger -> honeypot -> timing -> create_task -> notify automation, its
// activation and the webhook token minted for its trigger node. persist runs
// once the graph is live, with the automation and node it must record and the
// sealed token; the plaintext goes back to the caller.
//
// Every step goes through the owning services so the graph stays valid by
// construction (activation re-validates it). Two concurrent builds of one form
// could produce two automations — the window is a single click on a form
// that has none yet and the loser is a draft the builder can delete, so no lock
// is taken for an MVP.
func (s *Service) provisionGraph(ctx context.Context, site *sitedom.Site, r leadRouting, persist func(context.Context, uuid.UUID, uuid.UUID, string) error) (*leadGraphResult, error) {
	if s.leadsAutomations == nil || s.leadsTasks == nil {
		return nil, sitedom.ErrLeadIntakeUnavailable
	}
	target := r.Target

	// The notification's mailbox is resolved before anything is created: a
	// routing that asks for e-mail but has no sendable mailbox in the target
	// must not leave a half-provisioned graph behind.
	var mailboxID *uuid.UUID
	if len(r.NotifyEmails) > 0 {
		mailboxID = r.MailboxID
		if mailboxID == nil {
			resolved, err := s.resolveLeadMailbox(ctx, target)
			if err != nil {
				return nil, err
			}
			mailboxID = resolved
		}
		if mailboxID == nil {
			return nil, sitedom.ErrLeadNotifyMailboxMissing
		}
	}

	// 1. The inbox task every lead becomes a child of. The api_trigger's
	// fixed target task is what lets the walk reach a create_task block at
	// all — a taskless trigger may only reach call_api and friends
	// (validateTaskReachability).
	inbox, err := s.leadsTasks.CreateTask(ctx, taskdom.CreateTaskInput{
		ProjectID: target,
		Title:     leadInboxTitle(site, r),
	})
	if err != nil {
		return nil, err
	}

	// 2. The automation: activated right away so the webhook works the
	// moment the first form submission arrives.
	auto, err := s.leadsAutomations.CreateAutomation(ctx, automationdom.CreateAutomationInput{
		ProjectID: target,
		Name:      leadAutomationName(site, r),
		Description: fmt.Sprintf(
			"Submissions from the %s site's form become tasks under the site's Leads inbox, behind honeypot and fill-time anti-spam checks. Provisioned automatically by the Sites section.",
			site.Name,
		),
		CreatedBy: site.CreatedBy,
	})
	if err != nil {
		return nil, err
	}

	triggerCfg, err := json.Marshal(automationdom.TriggerConfig{TargetTaskID: &inbox.ID})
	if err != nil {
		return nil, err
	}
	trigger, err := s.leadsAutomations.AddNode(ctx, target, auto.ID, automationdom.AddNodeInput{
		Kind:   automationdom.KindTrigger,
		Type:   string(automationdom.TriggerAPITrigger),
		Config: triggerCfg,
		// No InputFields declared: the site's form is built by the agent
		// against its own schema, so the node accepts any JSON object body
		// and publishes whatever it carries as {{event.*}}.
	})
	if err != nil {
		return nil, err
	}

	// 3. Anti-spam conditions (slice H, decision 9). The honeypot check: a
	// filled honeypot matches no branch and no else edge exists, so the walk
	// ends and no task is created. The timing check: a missing lead_seconds
	// is trusted (only is_empty matches a missing field), a slow fill passes,
	// a fast one ends the run the same way.
	honeypotCfg, err := json.Marshal(automationdom.ConditionConfig{
		Branches: []automationdom.ConditionBranch{
			{
				Handle: leadHandleClean,
				Label:  "Honeypot empty",
				Tree: &automationdom.ConditionLeaf{
					Field:    automationdom.FieldEvent,
					FieldKey: leadHoneypotField,
					Operator: automationdom.OpIsEmpty,
				},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	honeypot, err := s.leadsAutomations.AddNode(ctx, target, auto.ID, automationdom.AddNodeInput{
		Kind:   automationdom.KindCondition,
		Type:   automationdom.ConditionNodeType,
		Config: honeypotCfg,
	})
	if err != nil {
		return nil, err
	}

	timingCfg, err := json.Marshal(automationdom.ConditionConfig{
		Branches: []automationdom.ConditionBranch{
			{
				Handle: leadHandleNoTiming,
				Label:  "No timing field",
				Tree: &automationdom.ConditionLeaf{
					Field:    automationdom.FieldEvent,
					FieldKey: leadTimingField,
					Operator: automationdom.OpIsEmpty,
				},
			},
			{
				Handle: leadHandleSlow,
				Label:  "Filled slowly",
				Tree: &automationdom.ConditionLeaf{
					Field:    automationdom.FieldEvent,
					FieldKey: leadTimingField,
					Operator: automationdom.OpGreaterThan,
					Value:    float64(leadTimingSlowSeconds),
				},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	timing, err := s.leadsAutomations.AddNode(ctx, target, auto.ID, automationdom.AddNodeInput{
		Kind:   automationdom.KindCondition,
		Type:   automationdom.ConditionNodeType,
		Config: timingCfg,
	})
	if err != nil {
		return nil, err
	}

	// 4. The lead task itself: routed tags and, when the routing names an
	// assignee who is a member of the target, that member as the task's
	// assignee (project_members ids — applyCreateTask never re-resolves). The
	// task type and the due offset (0 is today, computed from the arrival) are
	// the routing's own fields (migration 000156).
	assigneeMemberIDs := s.resolveLeadAssigneeMember(ctx, target, r.Assignee)
	create := &automationdom.TaskCreate{
		Title:       leadTaskTitle,
		Tags:        leadTaskTags(r.Tags),
		AssigneeIDs: assigneeMemberIDs,
		TaskTypeID:  r.TaskTypeID,
	}
	if r.DueDays != nil {
		offset := *r.DueDays
		create.Dynamic = map[string]automationdom.DynamicValue{
			"due_date": {Source: automationdom.DynamicSourceNow, OffsetDays: &offset},
		}
	}
	actionCfg, err := json.Marshal(automationdom.ActionConfig{Create: create})
	if err != nil {
		return nil, err
	}
	action, err := s.leadsAutomations.AddNode(ctx, target, auto.ID, automationdom.AddNodeInput{
		Kind:   automationdom.KindAction,
		Type:   string(automationdom.ActionCreateTask),
		Config: actionCfg,
	})
	if err != nil {
		return nil, err
	}

	cleanHandle, noTimingHandle, slowHandle := leadHandleClean, leadHandleNoTiming, leadHandleSlow
	if _, err := s.leadsAutomations.AddEdge(ctx, target, auto.ID, automationdom.AddEdgeInput{
		SourceNodeID: trigger.ID,
		TargetNodeID: honeypot.ID,
	}); err != nil {
		return nil, err
	}
	if _, err := s.leadsAutomations.AddEdge(ctx, target, auto.ID, automationdom.AddEdgeInput{
		SourceNodeID: honeypot.ID,
		SourceHandle: &cleanHandle,
		TargetNodeID: timing.ID,
	}); err != nil {
		return nil, err
	}
	if _, err := s.leadsAutomations.AddEdge(ctx, target, auto.ID, automationdom.AddEdgeInput{
		SourceNodeID: timing.ID,
		SourceHandle: &noTimingHandle,
		TargetNodeID: action.ID,
	}); err != nil {
		return nil, err
	}
	if _, err := s.leadsAutomations.AddEdge(ctx, target, auto.ID, automationdom.AddEdgeInput{
		SourceNodeID: timing.ID,
		SourceHandle: &slowHandle,
		TargetNodeID: action.ID,
	}); err != nil {
		return nil, err
	}

	// 5. The lead notification (slice H, decision 10): when a member could be
	// resolved — the routing assignee, falling back to the site's author —
	// notify them by membership id. The message is static text: template
	// placeholders over the run's vars would render at run time, but the
	// site name is already baked in at provisioning.
	lastNodeID := action.ID
	notifyMemberIDs := s.resolveLeadNotifyMembersFor(ctx, target, r.Assignee, site.CreatedBy)
	if len(notifyMemberIDs) > 0 {
		notifyCfg, err := json.Marshal(automationdom.ActionConfig{
			Notify: &automationdom.NotifyAction{
				MemberIDs: notifyMemberIDs,
				Message:   fmt.Sprintf("New lead from the %s site", site.Name),
			},
		})
		if err != nil {
			return nil, err
		}
		notify, err := s.leadsAutomations.AddNode(ctx, target, auto.ID, automationdom.AddNodeInput{
			Kind:   automationdom.KindAction,
			Type:   string(automationdom.ActionNotify),
			Config: notifyCfg,
		})
		if err != nil {
			return nil, err
		}
		if _, err := s.leadsAutomations.AddEdge(ctx, target, auto.ID, automationdom.AddEdgeInput{
			SourceNodeID: lastNodeID,
			TargetNodeID: notify.ID,
		}); err != nil {
			return nil, err
		}
		lastNodeID = notify.ID
	}

	// 5b. The e-mail notification (migration 000156): an explicit recipient
	// list turns into a mail_send node behind the task, writing through the
	// target project's sendable mailbox. It is a plain send with its own
	// outbox, retries and per-run idempotency — nothing new on the worker.
	if len(r.NotifyEmails) > 0 && mailboxID != nil {
		mailCfg, err := json.Marshal(automationdom.ActionConfig{
			Mail: &automationdom.MailAction{
				MailboxID: mailboxID,
				To:        r.NotifyEmails,
				Subject:   leadMailSubject(site),
				Text:      leadMailText(site),
			},
		})
		if err != nil {
			return nil, err
		}
		mailNode, err := s.leadsAutomations.AddNode(ctx, target, auto.ID, automationdom.AddNodeInput{
			Kind:   automationdom.KindAction,
			Type:   string(automationdom.ActionSendMail),
			Config: mailCfg,
		})
		if err != nil {
			return nil, err
		}
		if _, err := s.leadsAutomations.AddEdge(ctx, target, auto.ID, automationdom.AddEdgeInput{
			SourceNodeID: lastNodeID,
			TargetNodeID: mailNode.ID,
		}); err != nil {
			return nil, err
		}
	}

	if _, err := s.leadsAutomations.Activate(ctx, target, auto.ID); err != nil {
		return nil, err
	}

	// 6. The webhook token, sealed like a publish target's secret. The
	// plaintext goes back to this caller only; persist records the sealed copy
	// beside the pointers the graph lives under.
	raw, sealed, err := s.mintWebhookToken(ctx, target, auto.ID, trigger.ID, site.CreatedBy)
	if err != nil {
		return nil, err
	}
	if err := persist(ctx, auto.ID, trigger.ID, sealed); err != nil {
		return nil, err
	}
	return &leadGraphResult{
		AutomationID: auto.ID,
		NodeID:       trigger.ID,
		InboxTaskID:  inbox.ID,
		Target:       target,
		Token:        raw,
	}, nil
}

// resolveLeadAssigneeMember maps the routing's assignee account onto the target
// project's membership — the id TaskCreate.AssigneeIDs carries. Nil when
// the routing names no assignee or the account is not a member there: the
// destination write validates this up front, while provisioning stays lenient
// so a removed member never breaks the graph.
func (s *Service) resolveLeadAssigneeMember(ctx context.Context, target uuid.UUID, account *uuid.UUID) []uuid.UUID {
	if s.leadsMembers == nil || account == nil {
		return nil
	}
	member, err := s.leadsMembers.FindMember(ctx, target, *account)
	if err != nil || member == nil {
		return nil
	}
	return []uuid.UUID{member.ID}
}

// resolveLeadNotifyMembersFor builds the notification recipient list: the
// routing assignee's membership when present, otherwise the site author's
// membership — decision 10's fallback. Empty when nobody resolves, which
// simply skips the notify node.
func (s *Service) resolveLeadNotifyMembersFor(ctx context.Context, target uuid.UUID, assignee, author *uuid.UUID) []uuid.UUID {
	if s.leadsMembers == nil {
		return nil
	}
	var accounts []uuid.UUID
	if assignee != nil {
		accounts = append(accounts, *assignee)
	}
	if author != nil {
		accounts = append(accounts, *author)
	}
	var out []uuid.UUID
	for _, accountID := range accounts {
		member, err := s.leadsMembers.FindMember(ctx, target, accountID)
		if err != nil || member == nil {
			continue
		}
		if !containsUUID(out, member.ID) {
			out = append(out, member.ID)
		}
	}
	return out
}

func containsUUID(list []uuid.UUID, id uuid.UUID) bool {
	for _, v := range list {
		if v == id {
			return true
		}
	}
	return false
}

// inboxTaskIDFor reads the api_trigger node's fixed target task out of the
// intake automation's graph. Best effort — nil whenever the graph cannot be
// read or the config does not carry the target.
func (s *Service) inboxTaskIDFor(ctx context.Context, projectID, automationID uuid.UUID) *uuid.UUID {
	graph, err := s.leadsAutomations.GetAutomation(ctx, projectID, automationID)
	if err != nil || graph == nil {
		return nil
	}
	for _, n := range graph.Nodes {
		if n.Kind != automationdom.KindTrigger || automationdom.TriggerType(n.Type) != automationdom.TriggerAPITrigger {
			continue
		}
		var cfg automationdom.TriggerConfig
		if err := json.Unmarshal(n.Config, &cfg); err != nil {
			return nil
		}
		return cfg.TargetTaskID
	}
	return nil
}

// mintWebhookToken generates a webhook token for one node and seals it.
// GenerateWebhookToken revokes whichever token preceded it, so a regeneration
// invalidates the old credential centrally. Persisting the sealed copy is the
// caller's business: a form row keeps its own, and nothing writes the legacy
// columns on the site row any more.
func (s *Service) mintWebhookToken(ctx context.Context, projectID, automationID, nodeID uuid.UUID, actor *uuid.UUID) (string, string, error) {
	_, raw, err := s.leadsAutomations.GenerateWebhookToken(ctx, projectID, automationID, nodeID,
		automationdom.WebhookTokenActor{UserID: actor})
	if err != nil {
		return "", "", err
	}
	sealed, err := s.encryptSecret(raw)
	if err != nil {
		return "", "", err
	}
	return raw, sealed, nil
}
