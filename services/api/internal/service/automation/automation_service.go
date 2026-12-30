// Package automationsvc implements automationdom.Service.
package automationsvc

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"context"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	httpsecretdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/httpsecret"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	sprintdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/sprint"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/messaging"
	activitysvc "github.com/InterstormPRO/interstorm/services/api/internal/service/activity"
)

// taskLookup is the minimal task-domain surface the automation service needs.
type taskLookup interface {
	FindTaskByID(ctx context.Context, id uuid.UUID) (*taskdom.Task, error)
	FindTaskStatusByID(ctx context.Context, id uuid.UUID) (*taskdom.TaskStatus, error)
}

// memberLookup is the minimal project-domain surface the automation service needs.
type memberLookup interface {
	FindMemberByID(ctx context.Context, memberID uuid.UUID) (*projectdom.ProjectMember, error)
	FindMember(ctx context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error)
}

// secretAvailability is the validation's view of the secret store: the one
// question a node config can ask about a reference, which is whether this
// project may use it. It cannot read a value, so no validation path — including
// an error message a builder renders — can ever carry a credential.
type secretAvailability interface {
	Available(ctx context.Context, projectID, id uuid.UUID) error
}

// Service implements automationdom.Service.
type Service struct {
	repo           automationdom.Repository
	taskRepo       taskLookup
	memberRepo     memberLookup
	publisher      *messaging.Publisher
	activity       activitysvc.Recorder
	pluginResolver automationdom.PluginNodeResolver
	blocks         automationdom.BlockSettingsService
	// secrets resolves secret: references at activation time. Without it (as in
	// tests) a reference's shape is still checked and its scope is not, which is
	// the same degradation the plugin resolver documents.
	secrets secretAvailability
	// crossProjects is the super admin's cross-project allow-list, consulted when a
	// node reaches outside its own project: create_task's destination project, a
	// write action's retargeted task. An unwired gate binds nothing — every
	// cross-project config is refused, which is the state the list was invented
	// to guarantee rather than a hole to fall through.
	crossProjects crossProjectGate
}

// crossProjectGate is the slice of the project domain a node config asks before it
// is allowed to reach another project. CanCrossProject and not EnsureCrossProject:
// the allow-list binds a project of the site kind only, and a block runs with the
// system's authority rather than a member's IAM rights, so there is no second
// barrier to lean on. A project outside the site kind therefore keeps exactly the
// reach it had before the list existed — which for a block is none.
type crossProjectGate interface {
	CanCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) (bool, error)
}

// New returns a Service backed by repo, taskRepo, and memberRepo.
// publisher may be nil; real-time events are then skipped silently.
func New(repo automationdom.Repository, taskRepo taskLookup, memberRepo memberLookup, publisher *messaging.Publisher) *Service {
	return &Service{repo: repo, taskRepo: taskRepo, memberRepo: memberRepo, publisher: publisher, activity: activitysvc.NewRecorder(publisher)}
}

// WithPluginNodeResolver configures a fallback checked whenever a node's
// type isn't one of the built-ins, so plugin-contributed trigger/condition/
// action types validate successfully. Without it, only built-in types
// validate (e.g. in tests).
func (s *Service) WithPluginNodeResolver(resolver automationdom.PluginNodeResolver) *Service {
	s.pluginResolver = resolver
	return s
}

// WithBlockSettings configures the superadmin block registry. Without it (as
// in tests) every built-in block is accepted.
func (s *Service) WithBlockSettings(blocks automationdom.BlockSettingsService) *Service {
	s.blocks = blocks
	return s
}

// WithHTTPSecrets configures the secret store the outbound blocks reference, so
// activation can say "this project cannot use that secret" before a run finds it
// out one step at a time. Without it a reference is still checked for shape, but
// not for scope.
func (s *Service) WithHTTPSecrets(secrets secretAvailability) *Service {
	s.secrets = secrets
	return s
}

// WithCrossProjectGate wires the allow-list a node config consults before it is
// allowed to name another project — create_task's destination and a write action's
// retargeted task. Optional: without it every such config is refused, so a build
// that forgets the option cannot open the hole the list exists to close. Configs
// that stay inside their own project never ask it.
func (s *Service) WithCrossProjectGate(gate crossProjectGate) *Service {
	s.crossProjects = gate
	return s
}

// mayWriteAcross answers the one question a cross-project node config asks: may
// this project write tasks in that one. An unwired gate answers no rather than
// trusting the caller, and a lookup failure is a refusal too — a node saved while
// the database was unreachable is a node that could write anywhere.
func (s *Service) mayWriteAcross(ctx context.Context, projectID, target uuid.UUID) (bool, error) {
	if s.crossProjects == nil || projectID == target {
		return projectID == target, nil
	}
	return s.crossProjects.CanCrossProject(ctx, projectID, target, projectdom.CrossOpTasks)
}

// publish fans an automation change out to realtime and the activity log.
// Errors are swallowed inside Fanout so a messaging failure never blocks the
// primary HTTP response. Node edits stay realtime-only: the builder saves a
// node on every drag and keystroke, which is not something anyone audits —
// adding or removing a node or edge is.
func (s *Service) publish(ctx context.Context, a *automationdom.Automation, topic string, payload map[string]any) {
	if s.publisher == nil {
		return
	}
	if topic == events.TopicAutomationNodeUpdated {
		events.PublishRealtime(ctx, s.publisher, events.Event{
			Topic:      topic,
			Payload:    payload,
			ProjectID:  a.ProjectID,
			EntityType: events.EntityAutomation,
			EntityID:   &a.ID,
		})
		return
	}
	payload["name"] = a.Name
	s.activity.Record(ctx, activitysvc.Entry{
		ProjectID:  a.ProjectID,
		EntityType: events.EntityAutomation,
		EntityID:   a.ID,
		Topic:      topic,
		Payload:    payload,
	})
}

// --- Automation lifecycle ------------------------------------------------------

// ListAutomations returns a project's automations, optionally filtered by
// status and/or a case-insensitive name search.
func (s *Service) ListAutomations(ctx context.Context, projectID uuid.UUID, status *automationdom.Status, search *string, cursor *string, limit int) ([]*automationdom.Automation, bool, error) {
	return s.repo.ListAutomations(ctx, projectID, status, search, cursor, limit)
}

// GetAutomation returns one automation together with its full node/edge graph.
func (s *Service) GetAutomation(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Graph, error) {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return nil, err
	}
	graph, err := s.repo.LoadGraph(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	graph.Automation = a
	return graph, nil
}

// CreateAutomation creates a new draft automation.
func (s *Service) CreateAutomation(ctx context.Context, in automationdom.CreateAutomationInput) (*automationdom.Automation, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, automationdom.ErrNameInvalid
	}
	now := time.Now()
	a := &automationdom.Automation{
		ID:          uuid.New(),
		ProjectID:   in.ProjectID,
		Name:        name,
		Description: strings.TrimSpace(in.Description),
		Status:      automationdom.StatusInactive,
		CreatedBy:   s.resolveMember(ctx, in.CreatedBy, in.ProjectID),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreateAutomation(ctx, a); err != nil {
		return nil, err
	}
	s.publish(ctx, a, events.TopicAutomationCreated, map[string]any{
		"project_id":    a.ProjectID.String(),
		"automation_id": a.ID.String(),
	})
	return a, nil
}

// UpdateAutomation updates an automation's name/description.
func (s *Service) UpdateAutomation(ctx context.Context, projectID, automationID uuid.UUID, in automationdom.UpdateAutomationInput) (*automationdom.Automation, error) {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, automationdom.ErrNameInvalid
		}
		a.Name = name
	}
	if in.Description != nil {
		a.Description = strings.TrimSpace(*in.Description)
	}
	a.UpdatedAt = time.Now()
	if err := s.repo.UpdateAutomation(ctx, a); err != nil {
		return nil, err
	}
	s.publish(ctx, a, events.TopicAutomationUpdated, map[string]any{
		"project_id":    projectID.String(),
		"automation_id": a.ID.String(),
	})
	return a, nil
}

// DeleteAutomation soft-deletes an automation and its graph.
func (s *Service) DeleteAutomation(ctx context.Context, projectID, automationID uuid.UUID) error {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteAutomation(ctx, a.ID); err != nil {
		return err
	}
	s.publish(ctx, a, events.TopicAutomationDeleted, map[string]any{
		"project_id":    projectID.String(),
		"automation_id": a.ID.String(),
	})
	return nil
}

// Activate transitions an automation to active, after validating the graph
// is safe to run: at least one trigger node, at least one action node, and
// the graph remains a DAG. Always re-validates and re-confirms active even
// if already active, so re-invoking it is a harmless idempotent no-op.
func (s *Service) Activate(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Automation, error) {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return nil, err
	}

	nodes, err := s.repo.ListNodesByAutomation(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	hasTrigger, hasAction := false, false
	for _, n := range nodes {
		switch n.Kind {
		case automationdom.KindTrigger:
			hasTrigger = true
		case automationdom.KindAction:
			hasAction = true
		case automationdom.KindCondition:
			// Neither required nor sufficient on its own; nothing to record.
		}
	}
	if !hasTrigger {
		return nil, automationdom.ErrActivateNoTrigger
	}
	if !hasAction {
		return nil, automationdom.ErrActivateNoAction
	}
	for _, n := range nodes {
		if err := s.validateNodeTypeAndConfig(ctx, projectID, n.Kind, n.Type, n.Config, true); err != nil {
			return nil, fmt.Errorf("node %s: %w", n.ID, err)
		}
	}

	edges, err := s.repo.ListEdgesByAutomation(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	if hasCycle(nodes, edges) {
		return nil, automationdom.ErrEdgeCycle
	}
	if err := s.validateTaskReachability(nodes, edges); err != nil {
		return nil, err
	}
	if err := validateNoSelfParent(nodes, edges); err != nil {
		return nil, err
	}

	a.Status = automationdom.StatusActive
	a.UpdatedAt = time.Now()
	if err := s.repo.UpdateAutomation(ctx, a); err != nil {
		return nil, err
	}
	s.publish(ctx, a, events.TopicAutomationActivated, map[string]any{
		"project_id":    projectID.String(),
		"automation_id": a.ID.String(),
	})
	return a, nil
}

// Deactivate transitions an automation to inactive, stopping it from firing
// without deleting its graph — the graph stays fully editable either way.
// Always sets inactive unconditionally, so re-invoking it (or calling it on
// an already-inactive automation) is a harmless idempotent no-op.
func (s *Service) Deactivate(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Automation, error) {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return nil, err
	}
	a.Status = automationdom.StatusInactive
	a.UpdatedAt = time.Now()
	if err := s.repo.UpdateAutomation(ctx, a); err != nil {
		return nil, err
	}
	s.publish(ctx, a, events.TopicAutomationDeactivated, map[string]any{
		"project_id":    projectID.String(),
		"automation_id": a.ID.String(),
	})
	return a, nil
}

// --- Nodes --------------------------------------------------------------------

// AddNode adds a new Trigger/Condition/Action node to an editable automation.
func (s *Service) AddNode(ctx context.Context, projectID, automationID uuid.UUID, in automationdom.AddNodeInput) (*automationdom.Node, error) {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return nil, err
	}
	if err := s.validateNodeTypeAndConfig(ctx, projectID, in.Kind, in.Type, in.Config, false); err != nil {
		return nil, err
	}

	now := time.Now()
	n := &automationdom.Node{
		ID:           uuid.New(),
		AutomationID: a.ID,
		Kind:         in.Kind,
		Type:         in.Type,
		Config:       normalizeConfig(in.Config),
		PosX:         in.PosX,
		PosY:         in.PosY,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateNode(ctx, n); err != nil {
		return nil, err
	}
	s.publish(ctx, a, events.TopicAutomationNodeAdded, map[string]any{
		"project_id":    projectID.String(),
		"automation_id": a.ID.String(),
		"node_id":       n.ID.String(),
	})
	return n, nil
}

// UpdateNode updates a node's config and/or canvas position.
func (s *Service) UpdateNode(ctx context.Context, projectID, automationID, nodeID uuid.UUID, in automationdom.UpdateNodeInput) (*automationdom.Node, error) {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return nil, err
	}
	n, err := s.findOwnedNode(ctx, a.ID, nodeID)
	if err != nil {
		return nil, err
	}

	if in.Config != nil {
		if err := s.validateNodeTypeAndConfig(ctx, projectID, n.Kind, n.Type, *in.Config, true); err != nil {
			return nil, err
		}
		newConfig := normalizeConfig(*in.Config)
		// A trigger's TargetTaskID can change here (e.g. cleared to nil), and
		// an update_task node's parent can change into the triggered task —
		// either way, re-check the whole graph, not just this node's own
		// config, since that can retroactively invalidate (or newly violate)
		// an invariant downstream (see validateTaskReachability and
		// validateNoSelfParent).
		if n.Kind == automationdom.KindTrigger || (n.Kind == automationdom.KindAction && automationdom.ActionType(n.Type) == automationdom.ActionUpdateTask) {
			nodes, err := s.repo.ListNodesByAutomation(ctx, a.ID)
			if err != nil {
				return nil, err
			}
			edges, err := s.repo.ListEdgesByAutomation(ctx, a.ID)
			if err != nil {
				return nil, err
			}
			tentativeNodes := make([]*automationdom.Node, len(nodes))
			for i, existing := range nodes {
				if existing.ID == n.ID {
					clone := *existing
					clone.Config = newConfig
					tentativeNodes[i] = &clone
				} else {
					tentativeNodes[i] = existing
				}
			}
			if err := s.validateTaskReachability(tentativeNodes, edges); err != nil {
				return nil, err
			}
			if err := validateNoSelfParent(tentativeNodes, edges); err != nil {
				return nil, err
			}
		}
		n.Config = newConfig
	}
	if in.PosX != nil {
		n.PosX = *in.PosX
	}
	if in.PosY != nil {
		n.PosY = *in.PosY
	}
	n.UpdatedAt = time.Now()
	if err := s.repo.UpdateNode(ctx, n); err != nil {
		return nil, err
	}
	s.publish(ctx, a, events.TopicAutomationNodeUpdated, map[string]any{
		"project_id":    projectID.String(),
		"automation_id": a.ID.String(),
		"node_id":       n.ID.String(),
	})
	return n, nil
}

// RemoveNode deletes a node and its connected edges from an editable automation.
func (s *Service) RemoveNode(ctx context.Context, projectID, automationID, nodeID uuid.UUID) error {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return err
	}
	n, err := s.findOwnedNode(ctx, a.ID, nodeID)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteNode(ctx, n.ID); err != nil {
		return err
	}
	s.publish(ctx, a, events.TopicAutomationNodeRemoved, map[string]any{
		"project_id":    projectID.String(),
		"automation_id": a.ID.String(),
		"node_id":       n.ID.String(),
	})
	return nil
}

// --- Edges ----------------------------------------------------------------

// AddEdge connects two nodes in an editable automation, rejecting self-loops,
// cycles, duplicates, edges into a Trigger, and edges that would make a
// downstream node unreachable from a task.
func (s *Service) AddEdge(ctx context.Context, projectID, automationID uuid.UUID, in automationdom.AddEdgeInput) (*automationdom.Edge, error) {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return nil, err
	}
	if in.SourceNodeID == in.TargetNodeID {
		return nil, automationdom.ErrEdgeSelfLoop
	}
	source, err := s.findOwnedNode(ctx, a.ID, in.SourceNodeID)
	if err != nil {
		return nil, err
	}
	target, err := s.findOwnedNode(ctx, a.ID, in.TargetNodeID)
	if err != nil {
		return nil, err
	}
	if target.Kind == automationdom.KindTrigger {
		return nil, automationdom.ErrEdgeIntoTrigger
	}
	if err := validateEdgeHandle(source, in.SourceHandle); err != nil {
		return nil, err
	}

	edges, err := s.repo.ListEdgesByAutomation(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	if wouldCreateCycle(edges, source.ID, target.ID) {
		return nil, automationdom.ErrEdgeCycle
	}
	for _, e := range edges {
		if e.SourceNodeID == source.ID && e.TargetNodeID == target.ID && handlesEqual(e.SourceHandle, in.SourceHandle) {
			return nil, automationdom.ErrEdgeDuplicate
		}
	}

	nodes, err := s.repo.ListNodesByAutomation(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	tentativeEdges := make([]*automationdom.Edge, len(edges), len(edges)+1)
	copy(tentativeEdges, edges)
	tentativeEdges = append(tentativeEdges, &automationdom.Edge{SourceNodeID: source.ID, TargetNodeID: target.ID})
	if err := s.validateTaskReachability(nodes, tentativeEdges); err != nil {
		return nil, err
	}
	if err := validateNoSelfParent(nodes, tentativeEdges); err != nil {
		return nil, err
	}

	e := &automationdom.Edge{
		ID:           uuid.New(),
		AutomationID: a.ID,
		SourceNodeID: source.ID,
		SourceHandle: in.SourceHandle,
		TargetNodeID: target.ID,
		CreatedAt:    time.Now(),
	}
	if err := s.repo.CreateEdge(ctx, e); err != nil {
		return nil, err
	}
	s.publish(ctx, a, events.TopicAutomationEdgeAdded, map[string]any{
		"project_id":     projectID.String(),
		"automation_id":  a.ID.String(),
		"edge_id":        e.ID.String(),
		"source_node_id": e.SourceNodeID.String(),
		"target_node_id": e.TargetNodeID.String(),
	})
	return e, nil
}

// RemoveEdge deletes one edge from an editable automation.
func (s *Service) RemoveEdge(ctx context.Context, projectID, automationID, edgeID uuid.UUID) error {
	a, err := s.findOwnedAutomation(ctx, projectID, automationID)
	if err != nil {
		return err
	}
	e, err := s.repo.FindEdgeByID(ctx, edgeID)
	if err != nil {
		return err
	}
	if e.AutomationID != a.ID {
		return automationdom.ErrEdgeNotFound
	}
	if err := s.repo.DeleteEdge(ctx, e.ID); err != nil {
		return err
	}
	s.publish(ctx, a, events.TopicAutomationEdgeRemoved, map[string]any{
		"project_id":    projectID.String(),
		"automation_id": a.ID.String(),
		"edge_id":       e.ID.String(),
	})
	return nil
}

// --- Runs -------------------------------------------------------------------

// ListRuns returns one page of an automation's executions, newest first.
func (s *Service) ListRuns(ctx context.Context, projectID, automationID uuid.UUID, cursorAfter *string, limit int) ([]*automationdom.Run, bool, error) {
	if _, err := s.findOwnedAutomation(ctx, projectID, automationID); err != nil {
		return nil, false, err
	}
	return s.repo.ListRunsByAutomation(ctx, automationID, cursorAfter, limit)
}

// ListRunSteps returns every node visited during one run, in execution order.
func (s *Service) ListRunSteps(ctx context.Context, projectID, automationID, runID uuid.UUID) ([]*automationdom.RunStep, error) {
	if _, err := s.findOwnedAutomation(ctx, projectID, automationID); err != nil {
		return nil, err
	}
	if _, err := s.findOwnedRun(ctx, automationID, runID); err != nil {
		return nil, err
	}
	return s.repo.ListRunStepsByRun(ctx, runID)
}

// --- Dependency map ---------------------------------------------------------

// DependencyMap surfaces every active automation's predecessor_done trigger
// configs in projectID, for the read-only, auto-generated dependency view.
func (s *Service) DependencyMap(ctx context.Context, projectID uuid.UUID) ([]automationdom.DependencyMapEntry, error) {
	active := automationdom.StatusActive
	automations, err := s.repo.ListAllAutomations(ctx, projectID, &active)
	if err != nil {
		return nil, err
	}
	var entries []automationdom.DependencyMapEntry
	for _, a := range automations {
		nodes, err := s.repo.ListNodesByAutomation(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		for _, n := range nodes {
			if n.Kind != automationdom.KindTrigger || automationdom.TriggerType(n.Type) != automationdom.TriggerPredecessorDone {
				continue
			}
			var cfg automationdom.TriggerConfig
			if err := json.Unmarshal(n.Config, &cfg); err != nil || len(cfg.WatchedTaskIDs) == 0 || cfg.TargetTaskID == nil {
				continue
			}
			entries = append(entries, automationdom.DependencyMapEntry{
				AutomationID:   a.ID,
				AutomationName: a.Name,
				NodeID:         n.ID,
				TargetTaskID:   *cfg.TargetTaskID,
				WatchedTaskIDs: cfg.WatchedTaskIDs,
			})
		}
	}
	return entries, nil
}

const (
	webhookTokenPrefix     = "pacahk_" // distinct from apikeysvc's "paca_" so the two can't be confused
	webhookTokenDisplayLen = 8         // first N hex chars stored for display
)

func (s *Service) findOwnedWebhookTrigger(ctx context.Context, projectID, automationID, nodeID uuid.UUID) (*automationdom.Node, error) {
	if _, err := s.findOwnedAutomation(ctx, projectID, automationID); err != nil {
		return nil, err
	}
	node, err := s.findOwnedNode(ctx, automationID, nodeID)
	if err != nil {
		return nil, err
	}
	if node.Kind != automationdom.KindTrigger || automationdom.TriggerType(node.Type) != automationdom.TriggerAPITrigger {
		return nil, automationdom.ErrNodeInvalidType
	}
	return node, nil
}

// GetWebhookToken returns the active token's display metadata. The raw token
// is hashed before storage and is never returned by this read path.
func (s *Service) GetWebhookToken(ctx context.Context, projectID, automationID, nodeID uuid.UUID) (*automationdom.WebhookToken, error) {
	if _, err := s.findOwnedWebhookTrigger(ctx, projectID, automationID, nodeID); err != nil {
		return nil, err
	}
	return s.repo.FindActiveWebhookTokenByNodeID(ctx, nodeID)
}

// GenerateWebhookToken (re)generates the secret token for an api_trigger
// node. The raw token is returned only here — it's hashed before storage
// and never persisted or retrievable again afterward, same pattern as
// apikeysvc.Create.
func (s *Service) GenerateWebhookToken(ctx context.Context, projectID, automationID, nodeID uuid.UUID, actor automationdom.WebhookTokenActor) (*automationdom.WebhookToken, string, error) {
	if _, err := s.findOwnedWebhookTrigger(ctx, projectID, automationID, nodeID); err != nil {
		return nil, "", err
	}

	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return nil, "", fmt.Errorf("automation: generate webhook token: %w", err)
	}
	rawHex := hex.EncodeToString(rawBytes)
	rawToken := webhookTokenPrefix + rawHex

	hash := sha256.Sum256([]byte(rawToken))
	tokenHash := hex.EncodeToString(hash[:])

	tok := &automationdom.WebhookToken{
		ID:           uuid.New(),
		NodeID:       nodeID,
		AutomationID: automationID,
		TokenPrefix:  rawHex[:webhookTokenDisplayLen],
		CreatedBy:    s.resolveMember(ctx, actor.UserID, projectID),
	}
	created, err := s.repo.CreateOrRotateWebhookToken(ctx, tok, tokenHash)
	if err != nil {
		return nil, "", err
	}
	return created, rawToken, nil
}

// HandleWebhookTrigger verifies rawToken against nodeID's active webhook
// token and, if valid, dispatches an async graph-walk run against the
// node's configured target task, carrying body's declared fields into the
// walk as {{event.*}}. It returns the id of the run that started, which is
// the same id an idempotent retry returns.
//
// Every authentication failure path deliberately returns the same class of
// error (ErrNotFound or ErrWebhookTokenInvalid) regardless of which specific
// thing was wrong — an unauthenticated caller can't use this to probe whether
// a webhook exists, or is just misconfigured. A body that breaks the node's
// declared field contract is the caller's mistake and is reported as
// ErrInputInvalid, but only once the token has already been accepted: the
// token check comes first so an unauthenticated caller cannot use validation
// detail to explore a node's configuration.
func (s *Service) HandleWebhookTrigger(ctx context.Context, nodeID uuid.UUID, rawToken string, body []byte) (uuid.UUID, error) {
	node, err := s.repo.FindNodeByID(ctx, nodeID)
	if err != nil {
		return uuid.Nil, err
	}
	if node.Kind != automationdom.KindTrigger || automationdom.TriggerType(node.Type) != automationdom.TriggerAPITrigger {
		return uuid.Nil, automationdom.ErrNotFound
	}
	automation, err := s.repo.FindAutomationByNodeID(ctx, nodeID)
	if err != nil {
		return uuid.Nil, err
	}
	if automation.Status != automationdom.StatusActive {
		return uuid.Nil, automationdom.ErrNotFound
	}

	hash := sha256.Sum256([]byte(rawToken))
	tokenHash := hex.EncodeToString(hash[:])
	tok, err := s.repo.VerifyWebhookToken(ctx, nodeID, tokenHash)
	if err != nil {
		return uuid.Nil, err
	}

	// Best-effort — a failure to record usage shouldn't block the trigger.
	_ = s.repo.RecordWebhookTokenUsed(ctx, tok.ID, time.Now())

	// A webhook never waits: it is the entry an integrator calls from a queue
	// or another service's retry loop, and holding that connection open for a
	// graph that may pause on an agent conversation is not what it is for.
	outcome, err := s.startExternalRun(ctx, automation, node, body, nil, 0)
	if err != nil {
		return uuid.Nil, err
	}
	return outcome.RunID, nil
}

// RunAutomation starts a run from an authenticated caller. It is the same
// activation as the webhook, reached through the session/API-key instead of a
// node token, so it reuses startExternalRun entirely; what differs is only who
// may call it and that it can wait for the outcome.
func (s *Service) RunAutomation(ctx context.Context, in automationdom.RunAutomationInput) (*automationdom.RunOutcome, error) {
	automation, err := s.findOwnedAutomation(ctx, in.ProjectID, in.AutomationID)
	if err != nil {
		return nil, err
	}
	// Unlike the webhook, an inactive automation is reported as such rather
	// than as "not found": the caller is authenticated and owns this graph, so
	// "activate it first" is actionable information instead of a leak.
	if automation.Status != automationdom.StatusActive {
		return nil, automationdom.ErrAutomationInactive
	}

	node, err := s.resolveAPITriggerNode(ctx, automation.ID, in.NodeID)
	if err != nil {
		return nil, err
	}
	return s.startExternalRun(ctx, automation, node, in.Body, in.IdempotencyKey, in.Wait)
}

// GetRun returns one run of an automation, for a caller that was handed a
// run_id and timed out waiting for it.
func (s *Service) GetRun(ctx context.Context, projectID, automationID, runID uuid.UUID) (*automationdom.Run, error) {
	if _, err := s.findOwnedAutomation(ctx, projectID, automationID); err != nil {
		return nil, err
	}
	return s.findOwnedRun(ctx, automationID, runID)
}

// resolveAPITriggerNode picks the api_trigger node an authenticated run
// request should execute: the one it named, or the graph's only such node when
// it named none. Naming a node that isn't an api_trigger is rejected the same
// way the webhook-path lookups reject it.
func (s *Service) resolveAPITriggerNode(ctx context.Context, automationID uuid.UUID, nodeID *uuid.UUID) (*automationdom.Node, error) {
	if nodeID != nil {
		node, err := s.findOwnedNode(ctx, automationID, *nodeID)
		if err != nil {
			return nil, err
		}
		if node.Kind != automationdom.KindTrigger || automationdom.TriggerType(node.Type) != automationdom.TriggerAPITrigger {
			return nil, automationdom.ErrNodeInvalidType
		}
		return node, nil
	}

	nodes, err := s.repo.ListNodesByAutomation(ctx, automationID)
	if err != nil {
		return nil, err
	}
	var found *automationdom.Node
	for _, n := range nodes {
		if n.Kind == automationdom.KindTrigger && automationdom.TriggerType(n.Type) == automationdom.TriggerAPITrigger {
			if found != nil {
				return nil, automationdom.ErrAmbiguousAPITrigger
			}
			found = n
		}
	}
	if found == nil {
		return nil, automationdom.ErrNoAPITrigger
	}
	return found, nil
}

// startExternalRun is the single mechanism behind both external entries. It
// validates the caller's body against the node's declared fields, turns it
// into the {{event.*}} variables the walk will read, claims the run row (which
// is what makes a retried call reuse a run instead of starting a second one)
// and publishes the walk event carrying all of that.
//
// The run row is created here rather than by the worker precisely because the
// caller is handed its id before the walk has been picked up.
func (s *Service) startExternalRun(ctx context.Context, automation *automationdom.Automation, node *automationdom.Node, body []byte, idempotencyKey *string, wait time.Duration) (*automationdom.RunOutcome, error) {
	var cfg automationdom.TriggerConfig
	if err := json.Unmarshal(node.Config, &cfg); err != nil {
		// Not the caller's fault, so don't leak it as a 4xx.
		return nil, fmt.Errorf("automation: api_trigger node %s has invalid config: %w", node.ID, err)
	}

	eventVars, err := buildEventVars(cfg.InputFields, body)
	if err != nil {
		return nil, err
	}

	key := externalRunKey(cfg, idempotencyKey, body)
	now := time.Now()
	run := &automationdom.Run{
		ID:            uuid.New(),
		AutomationID:  automation.ID,
		TriggerNodeID: node.ID,
		TaskID:        cfg.TargetTaskID,
		Status:        automationdom.RunStatusRunning,
		StartedAt:     now,
		ExternalKey:   key,
	}
	if key != nil {
		expires := now.Add(time.Duration(automationdom.DefaultIdempotencyWindowHours) * time.Hour)
		run.ExternalKeyExpiresAt = &expires
	}

	claimed, won, err := s.repo.ClaimRun(ctx, run)
	if err != nil {
		return nil, err
	}
	outcome := &automationdom.RunOutcome{RunID: claimed.ID, Status: claimed.Status, StartedAt: claimed.StartedAt}
	if !won {
		// A redelivery of a call that already started this work. Publishing
		// again would run the whole graph twice, which is the exact thing the
		// key exists to prevent.
		outcome.Duplicate = true
		if wait > 0 {
			s.awaitRun(ctx, outcome, claimed.ID, wait)
		}
		return outcome, nil
	}

	// task_id is optional — TargetTaskID may be unset (validateTaskReachability
	// guarantees that's only possible when this node has no downstream nodes
	// other than call_api actions), in which case the consumer runs the walk
	// with no task at all.
	payload := map[string]any{
		"node_id":       node.ID.String(),
		"automation_id": automation.ID.String(),
		"project_id":    automation.ProjectID.String(),
		"run_id":        claimed.ID.String(),
	}
	if cfg.TargetTaskID != nil {
		payload["task_id"] = cfg.TargetTaskID.String()
	}
	if len(eventVars) > 0 {
		payload["event_vars"] = eventVars
	}
	if err := s.publisher.Append(ctx, events.StreamAutomationExternalTriggers, events.TopicAutomationAPITriggerFired, payload); err != nil {
		// The run row exists and will never be walked. Marking it failed keeps
		// the history honest and, more practically, stops a caller that is
		// polling its run_id from waiting on a "running" row forever.
		failed := *claimed
		failed.Status = automationdom.RunStatusFailed
		finished := time.Now()
		failed.FinishedAt = &finished
		_ = s.repo.UpdateRun(ctx, &failed)
		return nil, err
	}
	outcome.Status = automationdom.RunStatusRunning
	if wait > 0 {
		s.awaitRun(ctx, outcome, claimed.ID, wait)
	}
	return outcome, nil
}

// awaitRun polls a run until it reaches a terminal status or wait elapses,
// whichever comes first. There is no callback from the worker back to this
// request, so polling is how "I clicked and want to see the result" is served
// without turning the walk synchronous: a graph that pauses on a wait node or
// an agent conversation simply returns while still running, and the caller
// keeps the run_id it was given.
func (s *Service) awaitRun(ctx context.Context, outcome *automationdom.RunOutcome, runID uuid.UUID, wait time.Duration) {
	deadline := time.Now().Add(wait)
	for {
		run, err := s.repo.FindRunByID(ctx, runID)
		if err == nil && run.Status != automationdom.RunStatusRunning {
			outcome.Status = run.Status
			if steps, stepErr := s.repo.ListRunStepsByRun(ctx, runID); stepErr == nil {
				outcome.Steps = steps
			}
			return
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			if err == nil {
				outcome.Status = run.Status
			}
			return
		}
		if remaining > runPollInterval {
			remaining = runPollInterval
		}
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// runPollInterval is how often awaitRun re-reads the run. Comfortable for a
// single integrator's page and cheap enough that the wait a caller can ask for
// (capped at the transport) stays a handful of queries.
const runPollInterval = 150 * time.Millisecond

// externalRunKey decides the business key a run is claimed under: an explicit
// Idempotency-Key from the caller wins over the value of the field the node
// declared as its key, because the header is the more specific statement of
// "this is the same case" — the caller may be retrying a request whose body it
// is no longer sure about. Nil from both means no deduplication at all.
func externalRunKey(cfg automationdom.TriggerConfig, idempotencyKey *string, body []byte) *string {
	if idempotencyKey != nil {
		if trimmed := strings.TrimSpace(*idempotencyKey); trimmed != "" {
			return &trimmed
		}
	}
	if cfg.IdempotencyField == "" {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil
	}
	raw, ok := fields[cfg.IdempotencyField]
	if !ok {
		return nil
	}
	// Numbers and booleans identify a case just as well as strings; the
	// variable's own text form is what the key becomes.
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		s = strings.TrimSpace(string(raw))
	}
	if s == "" || s == "null" {
		return nil
	}
	// Bounded so a caller can't claim a run under a whole paragraph: the key is
	// stored in an indexed column and compared on every retry.
	if len(s) > automationdom.MaxEventVarValueBytes {
		s = strings.ToValidUTF8(s[:automationdom.MaxEventVarValueBytes], "")
	}
	return &s
}

// buildEventVars validates body against the node's declared fields and renders
// the variables the walk will substitute.
//
// Declared fields are a contract, not a filter: an undeclared key is never
// rejected (integrators add fields; the graph shouldn't break because of it),
// it just isn't type-checked. Every scalar key of the body becomes
// {{event.<key>}} whether it was declared or not, and the body verbatim becomes
// {{event.raw}}, so a block can forward a payload whose shape the author never
// anticipated.
func buildEventVars(declared []automationdom.TriggerInputField, body []byte) (map[string]string, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		if len(declared) > 0 {
			for _, f := range declared {
				if f.Required {
					return nil, fmt.Errorf("%w: field %q is required", automationdom.ErrInputInvalid, f.Key)
				}
			}
		}
		return nil, nil
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, fmt.Errorf("%w: body must be a JSON object", automationdom.ErrInputInvalid)
	}

	for _, f := range declared {
		raw, ok := fields[f.Key]
		if err := validateInputValue(f, raw, ok); err != nil {
			return nil, err
		}
	}

	vars := make(map[string]string, len(fields)+1)
	for k, raw := range fields {
		v, ok := scalarEventVar(raw)
		if !ok {
			continue
		}
		if len(v) > automationdom.MaxEventVarValueBytes {
			v = strings.ToValidUTF8(v[:automationdom.MaxEventVarValueBytes], "") // drops a rune cut in half
		}
		vars[k] = v
	}
	// Set last and unconditionally: a body that happens to carry its own "raw"
	// key must not be able to hide the verbatim body from a {{event.raw}}
	// template, and a key nobody declared named "raw" is not worth refusing a
	// whole call over.
	raw := strings.ToValidUTF8(string(body), "")
	if len(raw) > automationdom.MaxRawEventVarBytes {
		raw = strings.ToValidUTF8(raw[:automationdom.MaxRawEventVarBytes], "")
	}
	vars[automationdom.RawEventVarKey] = raw
	return vars, nil
}

// validateInputValue reports whether one declared field's submitted value
// satisfies its type and options. ok is false when the key was absent.
func validateInputValue(f automationdom.TriggerInputField, raw json.RawMessage, ok bool) error {
	missing := !ok || string(bytes.TrimSpace(raw)) == "null"
	if missing {
		if f.Required {
			return fmt.Errorf("%w: field %q is required", automationdom.ErrInputInvalid, f.Key)
		}
		return nil
	}

	switch f.EffectiveType() {
	case automationdom.InputTypeNumber:
		var n float64
		if err := json.Unmarshal(raw, &n); err != nil {
			return fmt.Errorf("%w: field %q must be a number", automationdom.ErrInputInvalid, f.Key)
		}
		return nil
	case automationdom.InputTypeBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return fmt.Errorf("%w: field %q must be a boolean", automationdom.ErrInputInvalid, f.Key)
		}
		return nil
	default:
		var str string
		if err := json.Unmarshal(raw, &str); err != nil {
			return fmt.Errorf("%w: field %q must be a string", automationdom.ErrInputInvalid, f.Key)
		}
		if f.Required && strings.TrimSpace(str) == "" {
			return fmt.Errorf("%w: field %q is required", automationdom.ErrInputInvalid, f.Key)
		}
		if len(f.Enum) > 0 && !slices.Contains(f.Enum, str) {
			return fmt.Errorf("%w: field %q must be one of %s", automationdom.ErrInputInvalid, f.Key, strings.Join(f.Enum, ", "))
		}
		return nil
	}
}

// scalarEventVar renders one JSON value as the text a template substitutes,
// reporting false for anything structured — those values reach a template only
// inside {{event.raw}}.
func scalarEventVar(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return "", false
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", false
		}
		return s, true
	case 't', 'f':
		var b bool
		if err := json.Unmarshal(trimmed, &b); err != nil {
			return "", false
		}
		return strconv.FormatBool(b), true
	case '{', '[':
		return "", false
	default:
		var n float64
		if err := json.Unmarshal(trimmed, &n); err != nil {
			return "", false
		}
		return strconv.FormatFloat(n, 'f', -1, 64), true
	}
}

// validateInputFieldDeclarations checks an api_trigger node's field contract is
// itself coherent, at the moment its author saves it rather than at the first
// caller to trip over it. Keys must be usable as {{event.<key>}} variables, so
// they are restricted to the identifier shape the template matcher recognises —
// a key with a space or a dot in it would declare a field nothing could ever
// substitute.
func validateInputFieldDeclarations(fields []automationdom.TriggerInputField, idempotencyField string) error {
	if len(fields) > automationdom.MaxInputFields {
		return fmt.Errorf("%w: at most %d input fields per trigger", automationdom.ErrNodeConfigInvalid, automationdom.MaxInputFields)
	}
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		key := strings.TrimSpace(f.Key)
		if key == "" {
			return fmt.Errorf("%w: an input field has no key", automationdom.ErrNodeConfigInvalid)
		}
		if !isEventVarKey(key) {
			return fmt.Errorf("%w: input field key %q must use letters, digits and underscores", automationdom.ErrNodeConfigInvalid, f.Key)
		}
		if key == automationdom.RawEventVarKey {
			// {{event.raw}} is reserved for the verbatim body; a declared field
			// of that name could never reach a template.
			return fmt.Errorf("%w: %q is reserved for the request body", automationdom.ErrNodeConfigInvalid, automationdom.RawEventVarKey)
		}
		if seen[key] {
			return fmt.Errorf("%w: input field %q is declared twice", automationdom.ErrNodeConfigInvalid, key)
		}
		seen[key] = true
		if !automationdom.ValidInputTypes[f.EffectiveType()] {
			return fmt.Errorf("%w: input field %q has unknown type %q", automationdom.ErrNodeConfigInvalid, key, f.Type)
		}
		if len(f.Enum) > 0 && f.EffectiveType() != automationdom.InputTypeString {
			return fmt.Errorf("%w: only string input fields can list options", automationdom.ErrNodeConfigInvalid)
		}
		for _, option := range f.Enum {
			if strings.TrimSpace(option) == "" {
				return fmt.Errorf("%w: input field %q has an empty option", automationdom.ErrNodeConfigInvalid, key)
			}
		}
	}
	if idempotencyField != "" && !seen[strings.TrimSpace(idempotencyField)] {
		return fmt.Errorf("%w: idempotency field %q is not one of the declared input fields", automationdom.ErrNodeConfigInvalid, idempotencyField)
	}
	return nil
}

// isEventVarKey reports whether key is something the template renderer can
// substitute: vartemplate.placeholderPattern accepts [\w.], and a dot would make
// "{{event.a.b}}" read as a nested path, so what survives is letters, digits and
// underscores. A hyphen is deliberately excluded — the renderer's own character
// class has none, so a key carrying one could be declared and never substituted.
func isEventVarKey(key string) bool {
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return len(key) > 0
}

// --- helpers ----------------------------------------------------------------

func (s *Service) findOwnedAutomation(ctx context.Context, projectID, automationID uuid.UUID) (*automationdom.Automation, error) {
	a, err := s.repo.FindAutomationByID(ctx, automationID)
	if err != nil {
		return nil, err
	}
	if a.ProjectID != projectID {
		return nil, automationdom.ErrNotFound
	}
	return a, nil
}

func (s *Service) findOwnedNode(ctx context.Context, automationID, nodeID uuid.UUID) (*automationdom.Node, error) {
	n, err := s.repo.FindNodeByID(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	if n.AutomationID != automationID {
		return nil, automationdom.ErrNodeNotFound
	}
	return n, nil
}

func (s *Service) findOwnedRun(ctx context.Context, automationID, runID uuid.UUID) (*automationdom.Run, error) {
	run, err := s.repo.FindRunByID(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.AutomationID != automationID {
		return nil, automationdom.ErrRunNotFound
	}
	return run, nil
}

// resolveMember resolves an authenticated actor to their project_members.id
// for storage in Automation.CreatedBy. Returns nil (no error) when accountID is
// nil or the actor can't be resolved as a member of this project —
// CreatedBy is purely informational.
func (s *Service) resolveMember(ctx context.Context, accountID *uuid.UUID, projectID uuid.UUID) *uuid.UUID {
	if accountID == nil {
		return nil
	}
	member, err := s.memberRepo.FindMember(ctx, projectID, *accountID)
	if err != nil {
		return nil
	}
	return &member.ID
}

func normalizeConfig(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	return raw
}

// validateNodeTypeAndConfig checks that kind/type is a recognized
// combination and that config unmarshals into the right shape with
// cross-project references (status IDs, member IDs, watched task IDs) all
// belonging to projectID. Plugin-contributed node types are validated
// elsewhere (see the plugin automation bridge) — this only recognizes
// built-ins.
//
// strict controls whether a type's required fields (e.g. add_tag's tag,
// assign's member_id) must already be present. Nodes are always created with
// an empty config and configured afterward via UpdateNode, so AddNode calls
// this with strict=false — only structural checks (JSON shape, cross-project
// references for whatever fields are present) apply. UpdateNode and Activate
// call it with strict=true, since those are the points where a config is
// expected to be complete.
func (s *Service) validateNodeTypeAndConfig(ctx context.Context, projectID uuid.UUID, kind automationdom.Kind, nodeType string, config json.RawMessage, strict bool) error {
	if !automationdom.ValidKinds[kind] {
		return automationdom.ErrNodeInvalidKind
	}
	// The registry gates every kind, not just actions: a superadmin retires a
	// trigger or a condition the same way as an action. Plugin blocks have no
	// row and are therefore always enabled here (see BlockSettings.Enabled).
	if s.blocks != nil {
		enabled, err := s.blocks.Enabled(ctx, nodeType)
		if err != nil {
			return err
		}
		if !enabled {
			return fmt.Errorf("%w: %s", automationdom.ErrBlockDisabled, nodeType)
		}
	}
	switch kind {
	case automationdom.KindTrigger:
		return s.validateTriggerConfig(ctx, projectID, automationdom.TriggerType(nodeType), config, strict)
	case automationdom.KindCondition:
		if nodeType != automationdom.ConditionNodeType {
			if nodeType == automationdom.JevConditionNodeType {
				return s.validateJevConditionConfig(config, strict)
			}
			// Not the built-in N-branch switch or a Jev condition — this
			// must be a plugin-contributed condition node instead (its own
			// node type, evaluated via the plugin runtime's
			// EvaluateCondition bridge rather than the built-in leaf-tree
			// DSL). Config is opaque to this service; the plugin owns its
			// own validation.
			if s.pluginResolver != nil && s.pluginResolver.IsPluginCondition(nodeType) {
				return nil
			}
			return automationdom.ErrNodeInvalidType
		}
		return s.validateConditionConfig(ctx, projectID, config, strict)
	case automationdom.KindAction:
		return s.validateActionConfig(ctx, projectID, automationdom.ActionType(nodeType), config, strict)
	default:
		return automationdom.ErrNodeInvalidKind
	}
}

func (s *Service) validateTriggerConfig(ctx context.Context, projectID uuid.UUID, t automationdom.TriggerType, raw json.RawMessage, strict bool) error {
	if !automationdom.ValidBuiltinTriggerTypes[t] {
		// A plugin-contributed trigger type: config is opaque here — the
		// plugin's declared EventTopic is what the engine actually matches
		// on, not anything in this config blob.
		if s.pluginResolver != nil && s.pluginResolver.IsPluginTrigger(string(t)) {
			return nil
		}
		return automationdom.ErrNodeInvalidType
	}
	var cfg automationdom.TriggerConfig
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("%w: %v", automationdom.ErrNodeConfigInvalid, err)
		}
	}
	if cfg.StatusID != nil {
		if err := s.assertStatusInProject(ctx, projectID, *cfg.StatusID); err != nil {
			return err
		}
	}
	if t == automationdom.TriggerAPITrigger {
		if err := validateInputFieldDeclarations(cfg.InputFields, cfg.IdempotencyField); err != nil {
			return err
		}
	}
	if t == automationdom.TriggerPredecessorDone {
		if strict && len(cfg.WatchedTaskIDs) == 0 {
			return fmt.Errorf("%w: predecessor_done requires at least one watched task", automationdom.ErrNodeConfigInvalid)
		}
		// TargetTaskID is optional — left nil, this trigger may only
		// connect to taskless-runnable nodes downstream (validateTaskReachability
		// enforces that at edge-creation/node-update/activate time).
		for _, taskID := range cfg.WatchedTaskIDs {
			task, err := s.taskRepo.FindTaskByID(ctx, taskID)
			if err != nil {
				return err
			}
			if task.ProjectID != projectID {
				return automationdom.ErrNodeCrossProject
			}
		}
	}
	if t == automationdom.TriggerFieldChanged {
		if cfg.Field != "" && !automationdom.ValidChangedFields[cfg.Field] {
			return fmt.Errorf("%w: field_changed cannot watch %q", automationdom.ErrNodeConfigInvalid, cfg.Field)
		}
		if strict && cfg.Field == "" {
			return fmt.Errorf("%w: field_changed requires a field", automationdom.ErrNodeConfigInvalid)
		}
	}
	if t == automationdom.TriggerCron {
		switch {
		case cfg.Schedule != nil && cfg.CronExpression != "":
			// One schedule, one source of truth: a node that kept both would
			// fire on whichever the engine happened to prefer, which is
			// exactly the kind of ambiguity the builder is meant to remove.
			return fmt.Errorf("%w: cron accepts either a schedule or a cron_expression, not both", automationdom.ErrNodeConfigInvalid)
		case cfg.Schedule != nil:
			if err := cfg.Schedule.Validate(); err != nil {
				return fmt.Errorf("%w: %v", automationdom.ErrNodeConfigInvalid, err)
			}
		case cfg.CronExpression != "":
			if _, err := cron.ParseStandard(cfg.CronExpression); err != nil {
				return fmt.Errorf("%w: invalid cron_expression: %v", automationdom.ErrNodeConfigInvalid, err)
			}
		case strict:
			return fmt.Errorf("%w: cron requires a schedule or a cron_expression", automationdom.ErrNodeConfigInvalid)
		}
		// TargetTaskID is optional — see the predecessor_done branch above.
	}
	// api_trigger has no fields of its own beyond the shared TargetTaskID
	// (optional, see above).
	// Shared across every trigger type that carries a TargetTaskID
	// (predecessor_done, cron, api_trigger): whatever task is set must
	// belong to the same project.
	if cfg.TargetTaskID != nil {
		targetTask, err := s.taskRepo.FindTaskByID(ctx, *cfg.TargetTaskID)
		if err != nil {
			return err
		}
		if targetTask.ProjectID != projectID {
			return automationdom.ErrNodeCrossProject
		}
	}
	return nil
}

func (s *Service) validateConditionConfig(ctx context.Context, projectID uuid.UUID, raw json.RawMessage, strict bool) error {
	var cfg automationdom.ConditionConfig
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("%w: %v", automationdom.ErrNodeConfigInvalid, err)
		}
	}
	seen := map[string]bool{}
	for _, b := range cfg.Branches {
		if b.Handle == "" || b.Handle == automationdom.ElseHandle {
			return fmt.Errorf("%w: branch handle must be non-empty and not the reserved %q value", automationdom.ErrNodeConfigInvalid, automationdom.ElseHandle)
		}
		if seen[b.Handle] {
			return fmt.Errorf("%w: duplicate branch handle %q", automationdom.ErrNodeConfigInvalid, b.Handle)
		}
		seen[b.Handle] = true
		if err := b.Tree.Validate(); err != nil {
			return fmt.Errorf("%w: %v", automationdom.ErrNodeConfigInvalid, err)
		}
		if b.Tree != nil {
			if b.Tree.MatchMode != "" && b.Tree.MatchMode != "any" && b.Tree.MatchMode != "all" {
				return fmt.Errorf("%w: match_mode must be \"any\" or \"all\"", automationdom.ErrNodeConfigInvalid)
			}
			// A condition reads, it does not write: a grant never lets a leaf
			// look at another project's task.
			if _, err := s.validateTaskTarget(ctx, projectID, b.Tree.Target, strict, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateJevConditionConfig validates a Jev condition node's config —
// structural only (this service has no way to judge whether a Jev question
// is well-formed beyond its shape; Jev itself rejects a malformed question
// at call time with a 422, which the worker treats as a graceful else-route
// rather than surfacing here). strict follows validateNodeTypeAndConfig's
// contract — see JevConditionConfig.Validate.
func (s *Service) validateJevConditionConfig(raw json.RawMessage, strict bool) error {
	var cfg automationdom.JevConditionConfig
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("%w: %v", automationdom.ErrNodeConfigInvalid, err)
		}
	}
	return cfg.Validate(strict)
}

// validateTaskTarget validates a condition leaf's or action's TaskTarget and
// answers where the target lives: the returned project is the one every field
// the node writes has to belong to. The kind is recognized, and — only for
// TaskTargetOther, the one kind that carries its own task reference — that task
// exists. Every other kind (parent/children/each link type) is resolved relative
// to whatever task the walk is bound to at runtime, so it stays inside
// projectID and there's nothing further to check here.
//
// A target task from another project is refused unless allowForeign — the set of
// nodes allowed to reach outside (see automationdom.CrossProjectReachableActions) —
// and then only with the super admin's grant. That asymmetry is deliberate: a grant
// says tasks may be written there, not that anything there may be read, so a
// condition leaf still sees only its own project's tasks.
func (s *Service) validateTaskTarget(ctx context.Context, projectID uuid.UUID, target *automationdom.TaskTarget, strict, allowForeign bool) (uuid.UUID, error) {
	if target == nil || target.Kind == "" {
		return projectID, nil
	}
	if !automationdom.ValidTaskTargetKinds[target.Kind] {
		return projectID, fmt.Errorf("%w: unknown target kind %q", automationdom.ErrNodeConfigInvalid, target.Kind)
	}
	if target.Kind != automationdom.TaskTargetOther {
		return projectID, nil
	}
	if target.OtherTaskID == nil {
		if strict {
			return projectID, fmt.Errorf("%w: target kind \"other\" requires other_task_id", automationdom.ErrNodeConfigInvalid)
		}
		return projectID, nil
	}
	otherTask, err := s.taskRepo.FindTaskByID(ctx, *target.OtherTaskID)
	if err != nil {
		return projectID, err
	}
	if otherTask.ProjectID == projectID {
		return projectID, nil
	}
	if !allowForeign {
		return projectID, automationdom.ErrNodeCrossProject
	}
	ok, err := s.mayWriteAcross(ctx, projectID, otherTask.ProjectID)
	if err != nil {
		return projectID, err
	}
	if !ok {
		return projectID, automationdom.ErrNodeCrossProject
	}
	return otherTask.ProjectID, nil
}

func (s *Service) validateActionConfig(ctx context.Context, projectID uuid.UUID, t automationdom.ActionType, raw json.RawMessage, strict bool) error {
	if !automationdom.ValidBuiltinActionTypes[t] {
		// A plugin-contributed action type: config is opaque to this
		// service — the plugin validates its own config when RunAction
		// executes.
		if s.pluginResolver != nil && s.pluginResolver.IsPluginAction(string(t)) {
			return nil
		}
		return automationdom.ErrNodeInvalidType
	}
	var cfg automationdom.ActionConfig
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("%w: %v", automationdom.ErrNodeConfigInvalid, err)
		}
	}
	// dest is the project the node writes into: the resolved target task's own,
	// which for a granted cross-project target is not the automation's. Every
	// project-scoped field the node names (a status, an assignee, a parent) has to
	// come from there rather than from home.
	dest := projectID
	if t == automationdom.ActionCallAPI || t == automationdom.ActionWait || t == automationdom.ActionUpdateSprint || t == automationdom.ActionCompleteSprint || t == automationdom.ActionWaitMailReply || t == automationdom.ActionSendMail {
		if cfg.Target != nil {
			return fmt.Errorf("%w: %s does not support a target — it resolves its own sprint/nothing from context instead", automationdom.ErrNodeConfigInvalid, t)
		}
	} else {
		var err error
		dest, err = s.validateTaskTarget(ctx, projectID, cfg.Target, strict, automationdom.CrossProjectReachableActions[t])
		if err != nil {
			return err
		}
	}
	switch t {
	case automationdom.ActionUpdateTask:
		return s.validateTaskFieldUpdate(ctx, dest, cfg.Update, strict)
	case automationdom.ActionCreateTask:
		return s.validateTaskCreate(ctx, projectID, dest, cfg.Create, strict)
	case automationdom.ActionAddComment:
		if strict && (cfg.Comment == nil || strings.TrimSpace(cfg.Comment.Text) == "") {
			return fmt.Errorf("%w: add_comment requires text", automationdom.ErrNodeConfigInvalid)
		}
	case automationdom.ActionNotify:
		return s.validateNotify(ctx, projectID, cfg.Notify, strict)
	case automationdom.ActionLinkTask:
		return s.validateLinkAction(ctx, projectID, cfg.Link, strict)
	case automationdom.ActionTriggerAIAgent:
		if cfg.MemberID == nil {
			if strict {
				return fmt.Errorf("%w: trigger_ai_agent requires member_id", automationdom.ErrNodeConfigInvalid)
			}
			return nil
		}
		return s.assertMemberInProject(ctx, projectID, *cfg.MemberID)
	case automationdom.ActionCallAPI:
		if cfg.Method != "" && !validCallAPIMethods[strings.ToUpper(cfg.Method)] {
			return fmt.Errorf("%w: call_api method must be one of GET, POST, PUT, PATCH, DELETE", automationdom.ErrNodeConfigInvalid)
		}
		if cfg.URL != "" {
			u, err := url.ParseRequestURI(cfg.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
				return fmt.Errorf("%w: call_api url must be a valid http(s) URL", automationdom.ErrNodeConfigInvalid)
			}
		}
		if strict {
			if cfg.Method == "" {
				return fmt.Errorf("%w: call_api requires method", automationdom.ErrNodeConfigInvalid)
			}
			if cfg.URL == "" {
				return fmt.Errorf("%w: call_api requires url", automationdom.ErrNodeConfigInvalid)
			}
		}
		return s.validateOutbound(ctx, projectID, string(t), cfg.OutboundPolicy, cfg.URL, cfg.Headers, cfg.Body, strict)
	case automationdom.ActionWait:
		if cfg.WaitMinutes != nil && *cfg.WaitMinutes <= 0 {
			return fmt.Errorf("%w: wait_minutes must be greater than 0", automationdom.ErrNodeConfigInvalid)
		}
		if strict && cfg.WaitMinutes == nil {
			return fmt.Errorf("%w: wait requires wait_minutes", automationdom.ErrNodeConfigInvalid)
		}
	case automationdom.ActionUpdateSprint:
		return s.validateSprintFieldUpdate(cfg.SprintUpdate, strict)
	case automationdom.ActionCompleteSprint:
		// MoveToSprintID is optional (nil = move to backlog, mirroring
		// sprintdom.CompleteSprintInput) — nothing to require.
	case automationdom.ActionDocautoParseScan, automationdom.ActionDocautoFillForm,
		automationdom.ActionDocautoVerifyDocument:
		// The parse and fill blocks need the form they work on. The
		// verification block reads it from the document it checks, so a
		// pinned form is optional there.
		if cfg.Docauto != nil {
			switch cfg.Docauto.Strategy {
			case "", "auto", "rules", "llm":
			default:
				return fmt.Errorf("%w: unknown docauto extraction strategy %q", automationdom.ErrNodeConfigInvalid, cfg.Docauto.Strategy)
			}
		}
		if t == automationdom.ActionDocautoVerifyDocument {
			return nil
		}
		if cfg.Docauto == nil || cfg.Docauto.FormID == nil {
			if strict {
				return fmt.Errorf("%w: %s requires a form", automationdom.ErrNodeConfigInvalid, t)
			}
			return nil
		}
	case automationdom.ActionDriveFolderFiles:
		return validateDriveAction(cfg.Drive, strict)
	case automationdom.ActionDocautoSendDocument:
		if err := validateDocautoSendAction(cfg.DocautoSend, strict); err != nil {
			return err
		}
		if cfg.DocautoSend == nil {
			return nil
		}
		return s.validateOutbound(ctx, projectID, string(t), cfg.DocautoSend.OutboundPolicy,
			cfg.DocautoSend.URL, cfg.DocautoSend.Headers, cfg.DocautoSend.Body, strict)
	case automationdom.ActionWaitMailReply, automationdom.ActionSendMail:
		return validateMailAction(t, cfg.Mail, strict)
	}
	return nil
}

// validateMailAction checks a mail block's config. Both mail blocks name the
// request they work on through a template rather than through a stored id, so
// nothing here can be resolved against the database at save time — what can be
// checked is that the node describes something deliverable: a pause that is
// capable of ending, a letter capable of arriving. A mail_send's recipients and
// thread are deliberately not resolved further: an automation is routinely drawn
// before the letter it will answer exists, so a template is a complete answer at
// save time and only the walk can say whether it renders.
func validateMailAction(t automationdom.ActionType, cfg *automationdom.MailAction, strict bool) error {
	if cfg == nil {
		if strict {
			return fmt.Errorf("%w: %s requires its configuration", automationdom.ErrNodeConfigInvalid, t)
		}
		return nil
	}
	if t != automationdom.ActionSendMail {
		if cfg.WaitMinutes != nil && (*cfg.WaitMinutes <= 0 || *cfg.WaitMinutes > maxMailWaitMinutes) {
			return fmt.Errorf("%w: %s wait_minutes must be between 1 and %d", automationdom.ErrNodeConfigInvalid, t, maxMailWaitMinutes)
		}
		if strict && cfg.WaitMinutes == nil {
			return fmt.Errorf("%w: %s requires wait_minutes — a pause with no deadline never ends", automationdom.ErrNodeConfigInvalid, t)
		}
		return nil
	}
	// mail_send: who receives it and what is in it.
	if len(cfg.To)+len(cfg.Cc) == 0 && cfg.ThreadID == nil && strict {
		return fmt.Errorf("%w: %s needs recipients or a request to answer", automationdom.ErrNodeConfigInvalid, t)
	}
	for _, addr := range append(append([]string{}, cfg.To...), cfg.Cc...) {
		if len(strings.TrimSpace(addr)) > maildom.MaxEmailLength {
			return fmt.Errorf("%w: %s lists a recipient longer than %d characters", automationdom.ErrNodeConfigInvalid, t, maildom.MaxEmailLength)
		}
	}
	if len(strings.TrimSpace(cfg.Subject)) > maildom.MaxSubjectLength {
		return fmt.Errorf("%w: %s's subject is longer than %d characters", automationdom.ErrNodeConfigInvalid, t, maildom.MaxSubjectLength)
	}
	if strict && strings.TrimSpace(cfg.Text) == "" && strings.TrimSpace(cfg.HTML) == "" {
		return fmt.Errorf("%w: %s needs a body — text or html", automationdom.ErrNodeConfigInvalid, t)
	}
	// The key is bounded by the mail service that stores it, not by the API call
	// ledger's wider cap, so a node accepted here cannot fail at send time.
	if len(strings.TrimSpace(cfg.IdempotencyKey)) > maildom.MaxIdempotencyKeyLength {
		return fmt.Errorf("%w: %s's idempotency key is longer than %d characters", automationdom.ErrNodeConfigInvalid, t, maildom.MaxIdempotencyKeyLength)
	}
	return nil
}

// maxMailWaitMinutes bounds a mail pause's deadline. A graph may chase a
// requester for weeks, but an unbounded number would be a run row that no
// operator reviewing the ledger can tell an end to.
const maxMailWaitMinutes = 43200 // 30 days

// validateDocautoSendAction checks the "Отправить документ" block's shape:
// where the payload goes and which document file it is. The URL is required
// only at strict (activate) time, like every other action's config, so a node
// can be placed in a draft before its endpoint exists.
func validateDocautoSendAction(cfg *automationdom.DocautoSendAction, strict bool) error {
	if cfg == nil {
		if strict {
			return fmt.Errorf("%w: %s requires a url", automationdom.ErrNodeConfigInvalid, automationdom.ActionDocautoSendDocument)
		}
		return nil
	}
	switch cfg.Source {
	case "", automationdom.DocautoSendJSON, automationdom.DocautoSendFilled:
	default:
		return fmt.Errorf("%w: unknown docauto send source %q", automationdom.ErrNodeConfigInvalid, cfg.Source)
	}
	switch strings.ToUpper(cfg.Method) {
	case "", "POST", "PUT", "PATCH":
	default:
		return fmt.Errorf("%w: unsupported docauto send method %q", automationdom.ErrNodeConfigInvalid, cfg.Method)
	}
	if cfg.FieldName != "" && strings.ContainsAny(cfg.FieldName, "\r\n") {
		return fmt.Errorf("%w: the multipart field name must be a single line", automationdom.ErrNodeConfigInvalid)
	}
	if strict && strings.TrimSpace(cfg.URL) == "" {
		return fmt.Errorf("%w: %s requires a url", automationdom.ErrNodeConfigInvalid, automationdom.ActionDocautoSendDocument)
	}
	return nil
}

// literalCredentialHeaders are the header names whose value is a credential, so a
// literal (non-referenced, non-templated) one is a secret sitting in a config the
// builder round-trips to everyone with workflows:read. Names are matched
// case-insensitively; the list is deliberately narrow, because a wrong guess turns
// a working integration into an activation error.
var literalCredentialHeaders = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"x-api-key":           true,
	"x-apikey":            true,
	"api-key":             true,
	"apikey":              true,
	"x-token":             true,
	"token":               true,
	"x-auth-token":        true,
}

// validateOutbound checks what the two outbound blocks have in common: the
// secret references in the fields that reach the wire, and the ledger key.
//
// It is strict-mode only for the same reason the rest of the validation is — a
// node is saved on every keystroke while its author is still writing it, and a
// half-typed integration must not be unsavable. Activation is where a graph
// promises it can actually run, so that is where a missing or foreign secret
// stops it. The worker enforces the same rules again at send time (see
// internal/worker/outbound.go), because a node on a live automation can be
// edited without re-running Activate.
func (s *Service) validateOutbound(ctx context.Context, projectID uuid.UUID, label string, policy automationdom.OutboundPolicy, rawURL string, headers map[string]string, body string, strict bool) error {
	if !strict {
		return nil
	}
	if err := s.validateSecretRefs(ctx, projectID, label, "url", rawURL); err != nil {
		return err
	}
	// Sorted so a config with two bad headers reports the same problem on the
	// same request, instead of a message that changes between saves.
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		value := headers[name]
		if err := s.validateSecretRefs(ctx, projectID, label, "header "+name, value); err != nil {
			return err
		}
		if literalCredentialHeaders[strings.ToLower(strings.TrimSpace(name))] && looksLikeLiteralCredential(value) {
			return fmt.Errorf("%w: %s header %q holds a credential in the node config, where everyone who can read the workflow can see it — store it as a secret and reference it",
				httpsecretdom.ErrValueInConfig, label, name)
		}
	}
	if err := s.validateSecretRefs(ctx, projectID, label, "body", body); err != nil {
		return err
	}
	// A business key is stored rendered and listed to workflows:read, so a
	// reference in it would put the credential itself in the journal — which is
	// the leak this whole change exists to close. Rejected rather than resolved.
	if strings.Contains(policy.IdempotencyKey, httpsecretdom.RefPrefix) {
		return fmt.Errorf("%w: %s idempotency_key must not reference a secret: the journal stores the rendered key",
			automationdom.ErrNodeConfigInvalid, label)
	}
	if len(strings.TrimSpace(policy.IdempotencyKey)) > automationdom.MaxDedupKeyLength {
		return fmt.Errorf("%w: %s idempotency_key is longer than %d characters",
			automationdom.ErrNodeConfigInvalid, label, automationdom.MaxDedupKeyLength)
	}
	return nil
}

// validateSecretRefs checks the secret: references of one config field: each one
// has to name a real secret id, and (when the store is wired) one this project may
// use. It runs before the {{variable}} render at send time for exactly the same
// reason it runs here: a reference is part of the node's configuration, never
// something a task value can bring with it.
func (s *Service) validateSecretRefs(ctx context.Context, projectID uuid.UUID, label, field, raw string) error {
	for strings.Contains(raw, httpsecretdom.RefPrefix) {
		tail := raw[strings.Index(raw, httpsecretdom.RefPrefix)+len(httpsecretdom.RefPrefix):]
		const idLen = 36 // a canonical UUID string, which is all a reference may hold
		if len(tail) < idLen {
			return fmt.Errorf("%w: %s %s holds an incomplete secret reference", automationdom.ErrNodeConfigInvalid, label, field)
		}
		id, err := uuid.Parse(tail[:idLen])
		if err != nil {
			return fmt.Errorf("%w: %s %s has a secret reference that is not a secret id", automationdom.ErrNodeConfigInvalid, label, field)
		}
		if s.secrets != nil {
			if err := s.secrets.Available(ctx, projectID, id); err != nil {
				return fmt.Errorf("%w: %s %s references a secret that does not exist in this project", automationdom.ErrNodeConfigInvalid, label, field)
			}
		}
		raw = tail[idLen:]
	}
	return nil
}

// looksLikeLiteralCredential reports a header value that carries a secret in
// plain text: non-empty, not a reference, and not a template that will supply the
// real value at run time. A static non-secret ("application/json") under one of
// the credential header names is possible but rare enough to be worth the error,
// which names the fix instead of guessing at it.
func looksLikeLiteralCredential(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, httpsecretdom.RefPrefix) {
		return false
	}
	return !strings.Contains(value, "{{")
}

// validateDriveAction validates the "Файлы из папки" block's config. It checks
// the shape only — which folder, whose access, how much — because whether a
// connector or a personal account actually belongs to this project and this
// caller is settled by the drive service when the node reads (the panel always
// picks from lists it was given) and the credential itself is verified against
// the provider when it is stored. strict mode is activation/create time, where
// a node without a folder is certainly a mistake.
func validateDriveAction(cfg *automationdom.DriveAction, strict bool) error {
	if cfg == nil {
		if strict {
			return fmt.Errorf("%w: drive_folder_files requires a folder", automationdom.ErrNodeConfigInvalid)
		}
		return nil
	}
	mode := drivedom.AccessMode(strings.TrimSpace(cfg.Access.Mode))
	if !mode.Valid() {
		if strict || cfg.Access.Mode != "" {
			return fmt.Errorf("%w: drive access mode must be public, connection or personal", automationdom.ErrNodeConfigInvalid)
		}
		return nil
	}
	switch mode {
	case drivedom.AccessPublic:
		key := strings.TrimSpace(cfg.Access.PublicKey)
		if key == "" {
			if strict {
				return fmt.Errorf("%w: a public folder requires its share link", automationdom.ErrNodeConfigInvalid)
			}
		} else if len(key) > drivedom.MaxPublicKeyLength {
			return fmt.Errorf("%w: the share link is longer than %d characters", automationdom.ErrNodeConfigInvalid, drivedom.MaxPublicKeyLength)
		}
	case drivedom.AccessConnection:
		if cfg.Access.ConnectionID == nil && strict {
			return fmt.Errorf("%w: the connector access mode requires a connection", automationdom.ErrNodeConfigInvalid)
		}
	case drivedom.AccessPersonal:
		if cfg.Access.UserAccountID == nil && strict {
			return fmt.Errorf("%w: the personal access mode requires an account", automationdom.ErrNodeConfigInvalid)
		}
	}
	if len(cfg.Path) > drivedom.MaxPathLength {
		return fmt.Errorf("%w: the folder path is longer than %d characters", automationdom.ErrNodeConfigInvalid, drivedom.MaxPathLength)
	}
	if cfg.Portion < 0 || cfg.Portion > drivedom.MaxPortion {
		return fmt.Errorf("%w: portion must be between 1 and %d files", automationdom.ErrNodeConfigInvalid, drivedom.MaxPortion)
	}
	if cfg.MaxFileMB < 0 || cfg.MaxFileMB > 1024 {
		return fmt.Errorf("%w: the file size cap must be between 1 and 1024 MB", automationdom.ErrNodeConfigInvalid)
	}
	if len(cfg.Extensions) > 20 {
		return fmt.Errorf("%w: at most 20 file types can be listed", automationdom.ErrNodeConfigInvalid)
	}
	return nil
}

// validateSprintFieldUpdate validates ActionUpdateSprint's config: in strict
// mode at least one field must actually be set (same "config-less node is
// almost certainly a mistake" reasoning as validateTaskFieldUpdate), and a
// set Status must be a recognized sprintdom.SprintStatus value. No FK/
// cross-project check for anything here — same precedent
// validateTaskFieldUpdate already established for sprint_id: an invalid
// reference just fails later at the sprint service's own lookup when the
// action actually runs.
func (s *Service) validateSprintFieldUpdate(upd *automationdom.SprintFieldUpdate, strict bool) error {
	if upd == nil {
		if strict {
			return fmt.Errorf("%w: update_sprint requires at least one field to update", automationdom.ErrNodeConfigInvalid)
		}
		return nil
	}
	if strict && !sprintFieldUpdateHasAnyField(upd) {
		return fmt.Errorf("%w: update_sprint requires at least one field to update", automationdom.ErrNodeConfigInvalid)
	}
	if upd.Status != nil && !sprintdom.ValidSprintStatuses[*upd.Status] {
		return fmt.Errorf("%w: invalid sprint status %q", automationdom.ErrNodeConfigInvalid, *upd.Status)
	}
	return nil
}

// sprintFieldUpdateHasAnyField reports whether upd sets at least one field —
// used only to reject a config-less update_sprint node in strict mode.
func sprintFieldUpdateHasAnyField(upd *automationdom.SprintFieldUpdate) bool {
	return upd.Name != "" ||
		upd.StartDate != nil ||
		upd.EndDate != nil ||
		upd.Goal != nil ||
		upd.Status != nil
}

// validateTaskFieldUpdate validates ActionUpdateTask's config: a
// referenced status/reporter/assignee/parent-task must exist and belong to
// projectID, and in strict mode at least one field must actually be set —
// an update_task node with nothing to update is almost certainly an
// author mistake (no built-in action before this one could be created
// config-less and silently do nothing). task_type_id and sprint_id aren't
// FK-checked here, matching this package's existing precedent (e.g.
// validateTriggerConfig never checks a trigger's task_type_id either) —
// an invalid ID just fails later at the task service's own FK layer when
// the action actually runs.
func (s *Service) validateTaskFieldUpdate(ctx context.Context, projectID uuid.UUID, upd *automationdom.TaskFieldUpdate, strict bool) error {
	if upd == nil {
		if strict {
			return fmt.Errorf("%w: update_task requires at least one field to update", automationdom.ErrNodeConfigInvalid)
		}
		return nil
	}
	if strict && !taskFieldUpdateHasAnyField(upd) {
		return fmt.Errorf("%w: update_task requires at least one field to update", automationdom.ErrNodeConfigInvalid)
	}
	if err := validateListModes(upd.TagsMode, upd.AssigneesMode); err != nil {
		return err
	}
	for _, f := range upd.Clear {
		if !automationdom.ClearableFields[f] {
			return fmt.Errorf("%w: cannot clear field %q", automationdom.ErrNodeConfigInvalid, f)
		}
	}
	if err := validateDynamic(upd.Dynamic); err != nil {
		return err
	}
	if upd.StatusID != nil {
		if err := s.assertStatusInProject(ctx, projectID, *upd.StatusID); err != nil {
			return err
		}
	}
	for _, memberID := range upd.AssigneeIDs {
		if err := s.assertMemberInProject(ctx, projectID, memberID); err != nil {
			return err
		}
	}
	if upd.ReporterID != nil {
		if err := s.assertMemberInProject(ctx, projectID, *upd.ReporterID); err != nil {
			return err
		}
	}
	if upd.ParentTaskID != nil {
		parent, err := s.taskRepo.FindTaskByID(ctx, *upd.ParentTaskID)
		if err != nil {
			return err
		}
		if parent.ProjectID != projectID {
			return automationdom.ErrNodeCrossProject
		}
	}
	return nil
}

// validateTaskCreate validates ActionCreateTask's config: in strict mode a
// non-blank title template is required; a referenced status or assignee must
// belong to the destination project. Task type existence is left to the task
// service when the action runs (same precedent as update_task's task_type_id).
//
// targetProject is where the node's resolved target task lives (projectID for
// every target kind but a granted foreign "other"), c.ProjectID overrides it, and
// the pair decides what the node is allowed to do — see the body.
func (s *Service) validateTaskCreate(ctx context.Context, projectID, targetProject uuid.UUID, c *automationdom.TaskCreate, strict bool) error {
	if c == nil {
		if strict {
			return fmt.Errorf("%w: create_task requires a title", automationdom.ErrNodeConfigInvalid)
		}
		return nil
	}
	if strict && strings.TrimSpace(c.Title) == "" {
		return fmt.Errorf("%w: create_task requires a title", automationdom.ErrNodeConfigInvalid)
	}
	dest := targetProject
	if c.ProjectID != nil {
		dest = *c.ProjectID
	}
	// The allow-list decides a cross-project destination, and it is asked once: a
	// target task in another project has already been granted by
	// validateTaskTarget, so dest == targetProject needs no second read, and dest
	// == projectID is an ordinary write at home.
	if dest != projectID && dest != targetProject {
		ok, err := s.mayWriteAcross(ctx, projectID, dest)
		if err != nil {
			return err
		}
		if !ok {
			return automationdom.ErrNodeCrossProject
		}
	}
	if strict && dest != targetProject && targetProject != projectID {
		return fmt.Errorf("%w: create_task's project_id must be the project its target task lives in", automationdom.ErrNodeConfigInvalid)
	}
	if c.StatusID != nil {
		if err := s.assertStatusInProject(ctx, dest, *c.StatusID); err != nil {
			return err
		}
	}
	for _, memberID := range c.AssigneeIDs {
		if err := s.assertMemberInProject(ctx, dest, memberID); err != nil {
			return err
		}
	}
	if c.ReporterID != nil {
		if err := s.assertMemberInProject(ctx, dest, *c.ReporterID); err != nil {
			return err
		}
	}
	if c.Link != "" {
		if !automationdom.ValidLinkActionTypes[c.Link] {
			return fmt.Errorf("%w: unknown link type %q", automationdom.ErrNodeConfigInvalid, c.Link)
		}
		// The link joins the new task to its parent, and a task whose parent is in
		// another project has no parent at all — so there is nothing to link.
		if strict && dest != targetProject {
			return fmt.Errorf("%w: create_task's link needs its parent in the same project", automationdom.ErrNodeConfigInvalid)
		}
	}
	return validateDynamic(c.Dynamic)
}

// taskFieldUpdateHasAnyField reports whether upd sets at least one field —
// used only to reject a config-less update_task node in strict mode.
func taskFieldUpdateHasAnyField(upd *automationdom.TaskFieldUpdate) bool {
	return upd.TaskTypeID != nil ||
		upd.StatusID != nil ||
		upd.SprintID != nil ||
		upd.ParentTaskID != nil ||
		upd.Title != "" ||
		len(upd.Description) > 0 ||
		upd.Importance != nil ||
		upd.StoryPoints != nil ||
		len(upd.AssigneeIDs) > 0 ||
		upd.ReporterID != nil ||
		len(upd.CustomFields) > 0 ||
		upd.StartDate != nil ||
		upd.DueDate != nil ||
		len(upd.Tags) > 0 ||
		len(upd.Clear) > 0 ||
		len(upd.Dynamic) > 0
}

func validateListModes(modes ...string) error {
	for _, m := range modes {
		switch m {
		case "", automationdom.ListModeSet, automationdom.ListModeAdd, automationdom.ListModeRemove:
		default:
			return fmt.Errorf("%w: unknown list mode %q (use set, add or remove)", automationdom.ErrNodeConfigInvalid, m)
		}
	}
	return nil
}

func validateDynamic(dyn map[string]automationdom.DynamicValue) error {
	for key, dv := range dyn {
		if !automationdom.DynamicFields[key] {
			return fmt.Errorf("%w: %q cannot be set dynamically", automationdom.ErrNodeConfigInvalid, key)
		}
		switch dv.Source {
		case automationdom.DynamicSourceTask, automationdom.DynamicSourceParent:
		case automationdom.DynamicSourceNow:
			if key != "start_date" && key != "due_date" {
				return fmt.Errorf("%w: source \"now\" only applies to dates", automationdom.ErrNodeConfigInvalid)
			}
		default:
			return fmt.Errorf("%w: dynamic %s has unknown source %q", automationdom.ErrNodeConfigInvalid, key, dv.Source)
		}
		if dv.OffsetDays != nil && key != "start_date" && key != "due_date" {
			return fmt.Errorf("%w: offset_days only applies to dates", automationdom.ErrNodeConfigInvalid)
		}
	}
	return nil
}

// validateNotify validates notify's config: a message, known recipient roles
// and (when set) members of the project; strict mode also needs at least one
// recipient.
func (s *Service) validateNotify(ctx context.Context, projectID uuid.UUID, n *automationdom.NotifyAction, strict bool) error {
	if n == nil {
		if strict {
			return fmt.Errorf("%w: notify requires a message and recipients", automationdom.ErrNodeConfigInvalid)
		}
		return nil
	}
	for _, r := range n.Recipients {
		switch r {
		case automationdom.RecipientAssignees, automationdom.RecipientReporter, automationdom.RecipientParentAssignees:
		default:
			return fmt.Errorf("%w: unknown notify recipient %q", automationdom.ErrNodeConfigInvalid, r)
		}
	}
	for _, id := range n.MemberIDs {
		if err := s.assertMemberInProject(ctx, projectID, id); err != nil {
			return err
		}
	}
	if strict {
		if strings.TrimSpace(n.Message) == "" {
			return fmt.Errorf("%w: notify requires a message", automationdom.ErrNodeConfigInvalid)
		}
		if len(n.Recipients) == 0 && len(n.MemberIDs) == 0 {
			return fmt.Errorf("%w: notify requires at least one recipient", automationdom.ErrNodeConfigInvalid)
		}
	}
	return nil
}

// validateLinkAction validates link_task's config: a known link type and a
// single-task "to" target (self, parent or other).
func (s *Service) validateLinkAction(ctx context.Context, projectID uuid.UUID, l *automationdom.LinkAction, strict bool) error {
	if l == nil {
		if strict {
			return fmt.Errorf("%w: link_task requires a link type and a task to link to", automationdom.ErrNodeConfigInvalid)
		}
		return nil
	}
	if l.Type != "" && !automationdom.ValidLinkActionTypes[l.Type] {
		return fmt.Errorf("%w: unknown link type %q", automationdom.ErrNodeConfigInvalid, l.Type)
	}
	if strict && l.Type == "" {
		return fmt.Errorf("%w: link_task requires a link type", automationdom.ErrNodeConfigInvalid)
	}
	if l.To.Kind.MultiValued() {
		return fmt.Errorf("%w: link_task must link to a single task", automationdom.ErrNodeConfigInvalid)
	}
	// A link joins two tasks of one project, so its far end may never be
	// retargeted outside.
	_, err := s.validateTaskTarget(ctx, projectID, &l.To, strict, false)
	return err
}

var validCallAPIMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
}

func (s *Service) assertStatusInProject(ctx context.Context, projectID, statusID uuid.UUID) error {
	status, err := s.taskRepo.FindTaskStatusByID(ctx, statusID)
	if err != nil {
		return err
	}
	if status.ProjectID != projectID {
		return automationdom.ErrNodeCrossProject
	}
	return nil
}

func (s *Service) assertMemberInProject(ctx context.Context, projectID, memberID uuid.UUID) error {
	member, err := s.memberRepo.FindMemberByID(ctx, memberID)
	if err != nil {
		return err
	}
	if member.ProjectID != projectID {
		return automationdom.ErrNodeCrossProject
	}
	return nil
}

func handlesEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// validateEdgeHandle enforces: a condition-sourced edge must specify a
// handle that is valid for that condition node, or the reserved "else"
// fallback; a trigger/action-sourced edge must not specify a handle at all
// (it has exactly one outgoing path). A condition node's valid non-else
// handles depend on its Type: the built-in N-branch switch (Type ==
// ConditionNodeType) accepts any handle declared in its own
// ConditionConfig.Branches, while a plugin-contributed condition — a
// boolean gate, not a switch — accepts exactly one, PluginConditionTrueHandle
// (mirrors walker.walkPluginCondition in automation_consumer.go, which is
// the only handle it ever follows on a match).
func validateEdgeHandle(source *automationdom.Node, handle *string) error {
	if source.Kind != automationdom.KindCondition {
		// mail_wait_reply is the one built-in action that ends two ways, and which way
		// a graph continues is what the author is drawing, so its handles are allowed on
		// an action source. An unlabeled edge from it stays legal and means "either
		// outcome" — see the worker's resumeMailWait.
		if source.Type == string(automationdom.ActionWaitMailReply) {
			if handle == nil || *handle == "" {
				return nil
			}
			if *handle == automationdom.MailWaitHandleReplied || *handle == automationdom.MailWaitHandleTimeout {
				return nil
			}
			return fmt.Errorf("%w: %q is not a handle of a mail_wait_reply node", automationdom.ErrNodeConfigInvalid, *handle)
		}
		if handle != nil {
			return automationdom.ErrEdgeHandleNotAllowed
		}
		return nil
	}
	if handle == nil || *handle == "" {
		return automationdom.ErrEdgeHandleRequired
	}
	if *handle == automationdom.ElseHandle {
		return nil
	}
	if source.Type != automationdom.ConditionNodeType {
		if source.Type == automationdom.JevConditionNodeType {
			var cfg automationdom.JevConditionConfig
			if len(source.Config) > 0 {
				_ = json.Unmarshal(source.Config, &cfg)
			}
			if cfg.HasHandle(*handle) {
				return nil
			}
			return fmt.Errorf("%w: %q is not a valid handle for this jev_condition node's %q answer type", automationdom.ErrNodeConfigInvalid, *handle, cfg.AnswerType)
		}
		if *handle == automationdom.PluginConditionTrueHandle {
			return nil
		}
		return fmt.Errorf("%w: %q is not a valid handle for a plugin condition node", automationdom.ErrNodeConfigInvalid, *handle)
	}
	var cfg automationdom.ConditionConfig
	if len(source.Config) > 0 {
		_ = json.Unmarshal(source.Config, &cfg)
	}
	for _, b := range cfg.Branches {
		if b.Handle == *handle {
			return nil
		}
	}
	return fmt.Errorf("%w: %q is not a declared branch on this condition node", automationdom.ErrNodeConfigInvalid, *handle)
}

// wouldCreateCycle reports whether adding an edge sourceID -> targetID would
// create a cycle, i.e. whether targetID can already reach sourceID via
// existing edges. Ported from the workflow feature's edge-add-time check.
func wouldCreateCycle(edges []*automationdom.Edge, sourceID, targetID uuid.UUID) bool {
	adjacency := make(map[uuid.UUID][]uuid.UUID, len(edges))
	for _, e := range edges {
		adjacency[e.SourceNodeID] = append(adjacency[e.SourceNodeID], e.TargetNodeID)
	}
	visited := make(map[uuid.UUID]bool)
	var dfs func(uuid.UUID) bool
	dfs = func(node uuid.UUID) bool {
		if node == sourceID {
			return true
		}
		if visited[node] {
			return false
		}
		visited[node] = true
		for _, next := range adjacency[node] {
			if dfs(next) {
				return true
			}
		}
		return false
	}
	return dfs(targetID)
}

// hasCycle reports whether the given node/edge set contains any cycle at
// all, used as a defensive re-check at activation time. Ported from the
// workflow feature.
func hasCycle(nodes []*automationdom.Node, edges []*automationdom.Edge) bool {
	adjacency := make(map[uuid.UUID][]uuid.UUID, len(edges))
	for _, e := range edges {
		adjacency[e.SourceNodeID] = append(adjacency[e.SourceNodeID], e.TargetNodeID)
	}
	const (
		white = 0
		gray  = 1
		black = 2
	)
	state := make(map[uuid.UUID]int, len(nodes))
	var dfs func(uuid.UUID) bool
	dfs = func(node uuid.UUID) bool {
		state[node] = gray
		for _, next := range adjacency[node] {
			switch state[next] {
			case gray:
				return true
			case white:
				if dfs(next) {
					return true
				}
			}
		}
		state[node] = black
		return false
	}
	for _, n := range nodes {
		if state[n.ID] == white {
			if dfs(n.ID) {
				return true
			}
		}
	}
	return false
}

// validateNoSelfParent rejects an update_task node that would set the task it
// mutates as its own parent. The task service rejects that at runtime
// (task: a task cannot be its own parent), failing the whole run at that
// step — a graph that saves cleanly would therefore fail every single run
// with nothing in the API logs to show it.
//
// Which task is mutated depends on the node's ActionConfig.Target:
//
//   - nil / "self" (not retargeted): the walk's task, which for a trigger
//     with a fixed TargetTaskID is that task — checked below per trigger.
//   - "other": the explicitly chosen task, checkable on its own, with no
//     trigger involved.
//   - "parent"/"children"/link kinds: resolved against the task graph during
//     the run, so there is nothing to compare against statically. The
//     runtime check still rejects those; this is the save-time half.
func validateNoSelfParent(nodes []*automationdom.Node, edges []*automationdom.Edge) error {
	nodesByID := make(map[uuid.UUID]*automationdom.Node, len(nodes))
	for _, n := range nodes {
		nodesByID[n.ID] = n
	}
	outgoing := make(map[uuid.UUID][]uuid.UUID, len(edges))
	for _, e := range edges {
		outgoing[e.SourceNodeID] = append(outgoing[e.SourceNodeID], e.TargetNodeID)
	}

	// Retargeted actions mutate the task they name, not the run's task.
	for _, n := range nodes {
		cfg, ok := updateTaskConfig(n)
		if !ok || cfg.Update == nil || cfg.Update.ParentTaskID == nil {
			continue
		}
		if cfg.Target != nil && cfg.Target.Kind == automationdom.TaskTargetOther &&
			cfg.Target.OtherTaskID != nil && *cfg.Update.ParentTaskID == *cfg.Target.OtherTaskID {
			return automationdom.ErrUpdateTaskSelfParent
		}
	}

	for _, n := range nodes {
		if n.Kind != automationdom.KindTrigger {
			continue
		}
		var trigger automationdom.TriggerConfig
		if err := json.Unmarshal(n.Config, &trigger); err != nil || trigger.TargetTaskID == nil {
			continue
		}
		target := *trigger.TargetTaskID

		visited := map[uuid.UUID]bool{n.ID: true}
		queue := append([]uuid.UUID{}, outgoing[n.ID]...)
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if visited[id] {
				continue
			}
			visited[id] = true
			node, ok := nodesByID[id]
			if !ok {
				continue
			}
			if cfg, ok := updateTaskConfig(node); ok && cfg.Update != nil && cfg.Update.ParentTaskID != nil &&
				!retargetsAction(cfg) && *cfg.Update.ParentTaskID == target {
				return automationdom.ErrUpdateTaskSelfParent
			}
			queue = append(queue, outgoing[id]...)
		}
	}
	return nil
}

// updateTaskConfig returns node's decoded config when node is an update_task
// action.
func updateTaskConfig(node *automationdom.Node) (*automationdom.ActionConfig, bool) {
	if node.Kind != automationdom.KindAction || automationdom.ActionType(node.Type) != automationdom.ActionUpdateTask {
		return nil, false
	}
	var cfg automationdom.ActionConfig
	if err := json.Unmarshal(node.Config, &cfg); err != nil {
		return nil, false
	}
	return &cfg, true
}

// retargetsAction reports whether cfg makes the action operate on a task
// other than the walk's own. An empty or "self" kind is the default and is
// not a retarget.
func retargetsAction(cfg *automationdom.ActionConfig) bool {
	return cfg.Target != nil && cfg.Target.Kind != "" && cfg.Target.Kind != automationdom.TaskTargetSelf
}

// validateTaskReachability enforces that a trigger with no target task
// (predecessor_done, cron, or api_trigger whose TriggerConfig.TargetTaskID
// is nil — the only triggers not derived from a task-activity event, so the
// only ones that can lack a task at all) never reaches a node that needs
// one downstream. automationdom.NodeRunnableWithoutTask is the single source
// of truth for which nodes can run without one: besides the actions that
// never touch a task (call_api, trigger_ai_agent, wait, sprint actions, mail
// blocks), it reads node.Config to let a built-in condition whose leaves are
// all event-/document-scoped, a create_task without a link or task/parent
// dynamic source, and a notify addressed only by member_ids through — while
// rejecting a notify with role recipients or a create_task that would need
// a task to link/copy from. The worker's graph walk enforces the same rule
// defensively at runtime in case this invariant is ever violated.
//
// Checked as a whole-graph pass (not just "does this one new edge cause a
// problem") so it catches the transitive case too: a task-less trigger
// reaching a task-needing node through several hops, or through a node that
// only became reachable because a different, unrelated edge was added.
func (s *Service) validateTaskReachability(nodes []*automationdom.Node, edges []*automationdom.Edge) error {
	nodesByID := make(map[uuid.UUID]*automationdom.Node, len(nodes))
	for _, n := range nodes {
		nodesByID[n.ID] = n
	}
	outgoing := make(map[uuid.UUID][]uuid.UUID, len(edges))
	for _, e := range edges {
		outgoing[e.SourceNodeID] = append(outgoing[e.SourceNodeID], e.TargetNodeID)
	}

	for _, n := range nodes {
		if n.Kind != automationdom.KindTrigger {
			continue
		}
		switch automationdom.TriggerType(n.Type) {
		case automationdom.TriggerPredecessorDone, automationdom.TriggerCron, automationdom.TriggerAPITrigger:
		default:
			if s.pluginResolver == nil || !s.pluginResolver.IsTasklessTrigger(n.Type) {
				continue
			}
		}
		var cfg automationdom.TriggerConfig
		if err := json.Unmarshal(n.Config, &cfg); err != nil || cfg.TargetTaskID != nil {
			continue
		}

		visited := map[uuid.UUID]bool{n.ID: true}
		queue := append([]uuid.UUID{}, outgoing[n.ID]...)
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if visited[id] {
				continue
			}
			visited[id] = true
			target, ok := nodesByID[id]
			if !ok {
				continue
			}
			if !automationdom.NodeRunnableWithoutTask(target) {
				return automationdom.ErrEdgeRequiresTargetTask
			}
			queue = append(queue, outgoing[id]...)
		}
	}
	return nil
}
