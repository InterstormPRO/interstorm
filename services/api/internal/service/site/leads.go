package sitesvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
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

// leadTargetProject is the project the site's leads land in — the routing
// target when set, the site's own project otherwise (slice H's default).
func leadTargetProject(site *sitedom.Site) uuid.UUID {
	if site.LeadProjectID != nil {
		return *site.LeadProjectID
	}
	return site.ProjectID
}

// leadTagsOrEmpty keeps the intake's tag list a JSON array even when the
// site routes no extra tags: the web client joins intake.tags
// unconditionally, so a null there crashes the site detail page.
func leadTagsOrEmpty(tags []string) []string {
	if tags == nil {
		return []string{}
	}
	return tags
}

// leadTaskTags is the tag set every lead task carries: the site-lead marker
// plus whatever the site's routing adds.
func leadTaskTags(site *sitedom.Site) []string {
	tags := make([]string, 0, len(site.LeadTags)+1)
	tags = append(tags, leadTaskTag)
	tags = append(tags, site.LeadTags...)
	return tags
}

// LeadIntake returns the site's lead intake, provisioning it on first call.
func (s *Service) LeadIntake(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteLeadIntake, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.LeadAutomationID != nil && site.IngestNodeID != nil {
		target := leadTargetProject(site)
		intake := &sitedom.SiteLeadIntake{
			AutomationID:    *site.LeadAutomationID,
			NodeID:          *site.IngestNodeID,
			WebhookPath:     leadWebhookPathPrefix + site.IngestNodeID.String(),
			TargetProjectID: target,
			Tags:            leadTagsOrEmpty(site.LeadTags),
			AssigneeID:      site.LeadAssigneeID,
		}
		if site.LeadSealedToken != nil && *site.LeadSealedToken != "" {
			plain, err := s.decryptSecret(*site.LeadSealedToken)
			if err != nil {
				return nil, err
			}
			intake.Token = plain
			intake.HasToken = true
		}
		// Best effort: the inbox task lives in the trigger node's config, so
		// a graph the engine cannot read back costs the UI its link, never
		// the intake itself.
		intake.InboxTaskID = s.inboxTaskIDFor(ctx, target, intake.AutomationID)
		return intake, nil
	}
	return s.provisionLeadIntake(ctx, site)
}

// RegenerateLeadToken revokes the site's current webhook token and mints a
// new one, returning its plaintext — the only time it is available. The
// intake is provisioned first when it does not exist yet; provisioning
// already mints the first token, so this call only adds one more.
func (s *Service) RegenerateLeadToken(ctx context.Context, projectID, siteID uuid.UUID) (string, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return "", err
	}
	if site.LeadAutomationID == nil || site.IngestNodeID == nil {
		intake, err := s.provisionLeadIntake(ctx, site)
		if err != nil {
			return "", err
		}
		return intake.Token, nil
	}
	return s.mintLeadToken(ctx, site, leadTargetProject(site), *site.LeadAutomationID, *site.IngestNodeID)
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
// decision 8). The routing is baked into the provisioned graph (tags and
// assignee are create_task fields, the receiver project owns the whole
// automation), so any routing change re-provisions the intake: the new
// graph goes live first, the previous automation is deactivated afterwards —
// a deactivation failure can never leave a dead form. The returned intake
// carries the fresh plaintext token.
func (s *Service) UpdateLeadRouting(ctx context.Context, projectID, siteID, actorID uuid.UUID, in sitedom.SiteLeadRoutingInput) (*sitedom.SiteLeadIntake, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	target := leadTargetProject(site)
	if in.ProjectID != nil {
		target = *in.ProjectID
	}

	// Cross-project routing: the caller must be a member of the receiver —
	// leads from this site would otherwise land in a project they cannot see.
	if target != site.ProjectID {
		if s.leadsMembers == nil {
			return nil, sitedom.ErrLeadIntakeUnavailable
		}
		if _, err := s.leadsMembers.FindMember(ctx, target, actorID); err != nil {
			if errors.Is(err, projectdom.ErrMemberNotFound) {
				return nil, sitedom.ErrLeadRoutingTargetForbidden
			}
			return nil, err
		}
	}
	// The assignee must exist in the receiver too, or the lead task could
	// never be assigned there.
	if in.AssigneeID != nil {
		if s.leadsMembers == nil {
			return nil, sitedom.ErrLeadIntakeUnavailable
		}
		if _, err := s.leadsMembers.FindMember(ctx, target, *in.AssigneeID); err != nil {
			if errors.Is(err, projectdom.ErrMemberNotFound) {
				return nil, sitedom.ErrLeadAssigneeInvalid
			}
			return nil, err
		}
	}

	oldProject := leadTargetProject(site)
	oldAutomation := site.LeadAutomationID

	// Normalize: routing back into the site's own project stores nil — the
	// default routing — rather than a redundant copy of the project id.
	var storedProject *uuid.UUID
	if in.ProjectID != nil && *in.ProjectID != site.ProjectID {
		storedProject = in.ProjectID
	}
	if err := s.repo.SetSiteLeadRouting(ctx, site.ID, storedProject, in.Tags, in.AssigneeID); err != nil {
		return nil, err
	}
	site.LeadProjectID = storedProject
	site.LeadTags = in.Tags
	site.LeadAssigneeID = in.AssigneeID

	intake, err := s.provisionLeadIntake(ctx, site)
	if err != nil {
		return nil, err
	}
	// The old intake is superseded — best effort. The new graph already
	// carries the routing, so a failed deactivation only leaves a draft the
	// builder can delete.
	if oldAutomation != nil {
		_, _ = s.leadsAutomations.Deactivate(ctx, oldProject, *oldAutomation)
	}
	return intake, nil
}

// provisionLeadIntake builds the site's lead intake from scratch: the inbox
// task, the api_trigger → honeypot → timing → create_task → notify
// automation, its activation and the first webhook token — all inside the
// site's current routing target. Every step goes through the owning services
// so the graph stays valid by construction (activation re-validates it).
func (s *Service) provisionLeadIntake(ctx context.Context, site *sitedom.Site) (*sitedom.SiteLeadIntake, error) {
	if s.leadsAutomations == nil || s.leadsTasks == nil {
		return nil, sitedom.ErrLeadIntakeUnavailable
	}
	target := leadTargetProject(site)

	// 1. The inbox task every lead becomes a child of. The api_trigger's
	// fixed target task is what lets the walk reach a create_task block at
	// all — a taskless trigger may only reach call_api and friends
	// (validateTaskReachability).
	inbox, err := s.leadsTasks.CreateTask(ctx, taskdom.CreateTaskInput{
		ProjectID: target,
		Title:     fmt.Sprintf("Leads — %s", site.Name),
	})
	if err != nil {
		return nil, err
	}

	// 2. The automation: activated right away so the webhook works the
	// moment the first form submission arrives.
	auto, err := s.leadsAutomations.CreateAutomation(ctx, automationdom.CreateAutomationInput{
		ProjectID: target,
		Name:      fmt.Sprintf("Site leads — %s", site.Name),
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
	// assignee (project_members ids — applyCreateTask never re-resolves).
	assigneeMemberIDs := s.resolveLeadAssignee(ctx, target, site)
	actionCfg, err := json.Marshal(automationdom.ActionConfig{
		Create: &automationdom.TaskCreate{
			Title:       leadTaskTitle,
			Tags:        leadTaskTags(site),
			AssigneeIDs: assigneeMemberIDs,
		},
	})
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
	notifyMemberIDs := s.resolveLeadNotifyMembers(ctx, target, site)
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
			SourceNodeID: action.ID,
			TargetNodeID: notify.ID,
		}); err != nil {
			return nil, err
		}
	}

	if _, err := s.leadsAutomations.Activate(ctx, target, auto.ID); err != nil {
		return nil, err
	}

	// 6. The webhook token — sealed and persisted like a publish target's
	// secret; the plaintext is returned to this caller only.
	token, err := s.mintLeadToken(ctx, site, target, auto.ID, trigger.ID)
	if err != nil {
		return nil, err
	}
	return &sitedom.SiteLeadIntake{
		AutomationID:    auto.ID,
		NodeID:          trigger.ID,
		WebhookPath:     leadWebhookPathPrefix + trigger.ID.String(),
		Token:           token,
		HasToken:        token != "",
		InboxTaskID:     &inbox.ID,
		TargetProjectID: target,
		Tags:            leadTagsOrEmpty(site.LeadTags),
		AssigneeID:      site.LeadAssigneeID,
	}, nil
}

// resolveLeadAssignee maps the routing's assignee account onto the target
// project's membership — the id TaskCreate.AssigneeIDs carries. Nil when
// the routing names no assignee or the account is not a member there (the
// routing write validates this up front; provisioning stays lenient so a
// removed member never breaks the graph).
func (s *Service) resolveLeadAssignee(ctx context.Context, target uuid.UUID, site *sitedom.Site) []uuid.UUID {
	if s.leadsMembers == nil || site.LeadAssigneeID == nil {
		return nil
	}
	member, err := s.leadsMembers.FindMember(ctx, target, *site.LeadAssigneeID)
	if err != nil || member == nil {
		return nil
	}
	return []uuid.UUID{member.ID}
}

// resolveLeadNotifyMembers builds the notification recipient list: the
// routing assignee's membership when present, otherwise the site's author's
// membership — decision 10's fallback. Empty when nobody resolves, which
// simply skips the notify node.
func (s *Service) resolveLeadNotifyMembers(ctx context.Context, target uuid.UUID, site *sitedom.Site) []uuid.UUID {
	if s.leadsMembers == nil {
		return nil
	}
	var accounts []uuid.UUID
	if site.LeadAssigneeID != nil {
		accounts = append(accounts, *site.LeadAssigneeID)
	}
	if site.CreatedBy != nil {
		accounts = append(accounts, *site.CreatedBy)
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

// mintLeadToken generates a webhook token for the site's ingest node in the
// intake's target project, seals it and persists the whole intake pointer
// set in one write. GenerateWebhookToken revokes whichever token preceded
// it, so a regeneration invalidates the old credential centrally.
func (s *Service) mintLeadToken(ctx context.Context, site *sitedom.Site, projectID, automationID, nodeID uuid.UUID) (string, error) {
	_, raw, err := s.leadsAutomations.GenerateWebhookToken(ctx, projectID, automationID, nodeID,
		automationdom.WebhookTokenActor{UserID: site.CreatedBy})
	if err != nil {
		return "", err
	}
	sealed, err := s.encryptSecret(raw)
	if err != nil {
		return "", err
	}
	if err := s.repo.SetSiteLeadIntake(ctx, site.ID, &automationID, &nodeID, &sealed); err != nil {
		return "", err
	}
	return raw, nil
}
