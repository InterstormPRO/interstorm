package sitesvc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// Lead intake (slice D of the Astro Sites architecture plan): a lead is a
// task. The site's form posts to the site's webhook node — the existing
// public automation entry POST /api/v1/webhooks/automations/{nodeId} — and
// the provisioned automation walks the event's fields ({{event.*}}) into a
// create_task block under the site's "Leads" inbox task.
//
// The intake is provisioned lazily on the first leads read (or token
// request): the inbox task, an api_trigger → create_task automation, its
// activation and the webhook token, sealed like a publish target's secret.
// Two concurrent first-reads could provision two automations — the window
// is one user click on a fresh site and the loser is a draft the builder can
// delete, so no lock is taken for an MVP.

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
// task, no CRM subsystem).
const leadTaskTag = "site-lead"

// leadAutomations is the slice of the automation engine the intake needs —
// the full automationdom.Service satisfies it structurally, and the tests
// fake only this surface.
type leadAutomations interface {
	CreateAutomation(ctx context.Context, in automationdom.CreateAutomationInput) (*automationdom.Automation, error)
	AddNode(ctx context.Context, projectID, automationID uuid.UUID, in automationdom.AddNodeInput) (*automationdom.Node, error)
	AddEdge(ctx context.Context, projectID, automationID uuid.UUID, in automationdom.AddEdgeInput) (*automationdom.Edge, error)
	Activate(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Automation, error)
	GetAutomation(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Graph, error)
	GenerateWebhookToken(ctx context.Context, projectID, automationID, nodeID uuid.UUID, actor automationdom.WebhookTokenActor) (*automationdom.WebhookToken, string, error)
	ListRuns(ctx context.Context, projectID, automationID uuid.UUID, cursorAfter *string, limit int) ([]*automationdom.Run, bool, error)
}

// leadTasks is the slice of the task service the intake needs — the inbox
// task creation. The full taskdom.Service satisfies it structurally.
type leadTasks interface {
	CreateTask(ctx context.Context, in taskdom.CreateTaskInput) (*taskdom.Task, error)
}

// WithLeads wires the lead intake's collaborators — the automation engine
// that owns the webhook node and the task service the inbox task is created
// through. The parameters are the narrow slices above, so the full
// automationdom/taskdom services satisfy them structurally and the tests
// fake only what the intake actually calls. Optional: without them every
// leads method fails with ErrLeadIntakeUnavailable instead of provisioning.
func (s *Service) WithLeads(automations leadAutomations, tasks leadTasks) *Service {
	s.leadsAutomations = automations
	s.leadsTasks = tasks
	return s
}

// LeadIntake returns the site's lead intake, provisioning it on first call.
func (s *Service) LeadIntake(ctx context.Context, projectID, siteID uuid.UUID) (*sitedom.SiteLeadIntake, error) {
	site, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID)
	if err != nil {
		return nil, err
	}
	if site.LeadAutomationID != nil && site.IngestNodeID != nil {
		intake := &sitedom.SiteLeadIntake{
			AutomationID: *site.LeadAutomationID,
			NodeID:       *site.IngestNodeID,
			WebhookPath:  leadWebhookPathPrefix + site.IngestNodeID.String(),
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
		intake.InboxTaskID = s.inboxTaskIDFor(ctx, projectID, intake.AutomationID)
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
	return s.mintLeadToken(ctx, site, *site.LeadAutomationID, *site.IngestNodeID)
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
	runs, _, err := s.leadsAutomations.ListRuns(ctx, projectID, intake.AutomationID, nil, limit)
	return runs, err
}

// provisionLeadIntake builds the site's lead intake from scratch: the inbox
// task, the api_trigger → create_task automation, its activation and the
// first webhook token. Every step goes through the owning services so the
// graph stays valid by construction (activation re-validates it).
func (s *Service) provisionLeadIntake(ctx context.Context, site *sitedom.Site) (*sitedom.SiteLeadIntake, error) {
	if s.leadsAutomations == nil || s.leadsTasks == nil {
		return nil, sitedom.ErrLeadIntakeUnavailable
	}

	// 1. The inbox task every lead becomes a child of. The api_trigger's
	// fixed target task is what lets the walk reach a create_task block at
	// all — a taskless trigger may only reach call_api and friends
	// (validateTaskReachability).
	inbox, err := s.leadsTasks.CreateTask(ctx, taskdom.CreateTaskInput{
		ProjectID: site.ProjectID,
		Title:     fmt.Sprintf("Leads — %s", site.Name),
	})
	if err != nil {
		return nil, err
	}

	// 2. The automation: api_trigger → create_task, activated right away so
	// the webhook works the moment the first form submission arrives.
	auto, err := s.leadsAutomations.CreateAutomation(ctx, automationdom.CreateAutomationInput{
		ProjectID: site.ProjectID,
		Name:      fmt.Sprintf("Site leads — %s", site.Name),
		Description: fmt.Sprintf(
			"Submissions from the %s site's form become tasks under the site's Leads inbox. Provisioned automatically by the Sites section.",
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
	trigger, err := s.leadsAutomations.AddNode(ctx, site.ProjectID, auto.ID, automationdom.AddNodeInput{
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

	actionCfg, err := json.Marshal(automationdom.ActionConfig{
		Create: &automationdom.TaskCreate{
			Title: leadTaskTitle,
			Tags:  []string{leadTaskTag},
		},
	})
	if err != nil {
		return nil, err
	}
	action, err := s.leadsAutomations.AddNode(ctx, site.ProjectID, auto.ID, automationdom.AddNodeInput{
		Kind:   automationdom.KindAction,
		Type:   string(automationdom.ActionCreateTask),
		Config: actionCfg,
	})
	if err != nil {
		return nil, err
	}

	if _, err := s.leadsAutomations.AddEdge(ctx, site.ProjectID, auto.ID, automationdom.AddEdgeInput{
		SourceNodeID: trigger.ID,
		TargetNodeID: action.ID,
	}); err != nil {
		return nil, err
	}
	if _, err := s.leadsAutomations.Activate(ctx, site.ProjectID, auto.ID); err != nil {
		return nil, err
	}

	// 3. The webhook token — sealed and persisted like a publish target's
	// secret; the plaintext is returned to this caller only.
	token, err := s.mintLeadToken(ctx, site, auto.ID, trigger.ID)
	if err != nil {
		return nil, err
	}
	return &sitedom.SiteLeadIntake{
		AutomationID: auto.ID,
		NodeID:       trigger.ID,
		WebhookPath:  leadWebhookPathPrefix + trigger.ID.String(),
		Token:        token,
		HasToken:     token != "",
		InboxTaskID:  &inbox.ID,
	}, nil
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

// mintLeadToken generates a webhook token for the site's ingest node, seals
// it and persists the whole intake pointer set in one write. GenerateWebhookToken
// revokes whichever token preceded it, so a regeneration invalidates the old
// credential centrally.
func (s *Service) mintLeadToken(ctx context.Context, site *sitedom.Site, automationID, nodeID uuid.UUID) (string, error) {
	_, raw, err := s.leadsAutomations.GenerateWebhookToken(ctx, site.ProjectID, automationID, nodeID,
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
