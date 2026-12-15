package events

// ChannelRealtime is the Valkey Pub/Sub channel that services/realtime subscribes to for immediate
// fan-out to connected Socket.IO clients.
const ChannelRealtime = "interstorm.events"

// IAMEpochKey is the Valkey counter bumped on every announced IAM change (see
// NotifyIAMChanges). services/realtime polls it, so an iam.changed message it
// missed (a Pub/Sub gap) is noticed in seconds rather than at its next
// periodic pass. It never expires and only ever grows.
const IAMEpochKey = "interstorm:iam:epoch"

// StreamAnalytics is the Valkey Stream key used for durable analytics and audit log events.
const StreamAnalytics = "interstorm.analytics"

// StreamActivities is the single Valkey Stream every recorded activity in a
// project is appended to, whatever it happened to — task, doc, sprint, view,
// automation, environment, member. events.Fanout is its only writer.
//
// It is read by independent consumer groups, each a peer of the others:
// api.activity_writer persists every entry to the activities table, and
// api.task_autofill, api.task_auto_assign and api.automation_engine each read
// the same entries and act on the task ones. None of them is downstream of
// another — see Fanout.
const StreamActivities = "interstorm.activities"

// StreamTaskAssignments is the Valkey Stream key used to fan out task
// assignment events (task created/updated with a new assignee) to the
// NotificationConsumer worker, which creates in-app notifications and
// publishes real-time push events.
const StreamTaskAssignments = "interstorm.task_assignments"

// StreamPluginEvents is the Valkey Stream key every activity event (task
// activities, comments, links, etc.) is appended to so that the plugin
// runtime can dispatch them to subscribed plugins via PluginEventConsumer.
// The plugin runtime is just another stream subscriber here — the API
// service that records an activity never calls into the plugin runtime
// directly.
const StreamPluginEvents = "interstorm.plugin_events"

// StreamAutomationExternalTriggers is the Valkey Stream key the webhook
// receiver endpoint appends to once it has verified an inbound POST's
// token, so worker.AutomationConsumer can execute the matched api_trigger
// node's graph walk asynchronously — the HTTP handler returns as soon as
// the token is verified and the event is durably queued, without waiting on
// the walk to finish.
const StreamAutomationExternalTriggers = "interstorm.automation_external_triggers"

// StreamPluginTriggerEvents is the Valkey Stream key a plugin's own
// EmitEvent call (the plugin SDK's event_emit host function) appends to,
// but only when at least one loaded plugin has actually declared a Trigger
// node for that event's topic (platform/plugin.Runtime.TriggersForTopic) —
// a plugin emitting some other, non-trigger-sourcing event never touches
// this stream, keeping its volume proportional to automation-relevant
// topics only. worker.AutomationConsumer reads it the same way it reads
// StreamAutomationExternalTriggers: resolve which project's automations to
// consider and which task (if any) to bind the walk to from the event's own
// payload (every plugin trigger's payload is expected to carry project_id,
// and task_id when the event concerns a specific task — see
// pluginTriggerEventPayload in automation_consumer.go), then execute.
const StreamPluginTriggerEvents = "interstorm.plugin_trigger_events"

// StreamSprintActivities is the Valkey Stream key sprintsvc.Service appends
// to (via AppendFlat: sprint_id/project_id/event_type fields) whenever a
// sprint is created, deleted, completed, or transitions into Active status —
// in addition to (not instead of) its existing ChannelRealtime pub/sub
// publish, which is fire-and-forget and worker.AutomationConsumer doesn't
// subscribe to. event_type is exactly one of the TriggerSprint* constants in
// domain/automation, so the consumer needs no separate activity-type-to-
// trigger-type mapping the way task activities do. Consumed by
// worker.AutomationConsumer.handleSprintActivity.
const StreamSprintActivities = "interstorm.sprint_activities"

// StreamMailActivities is the Valkey Stream key mailsvc.Service appends to
// (via AppendFlat: project_id/mailbox_id/thread_id/message_id/event_type plus
// the letter's own fields) for every letter it stores — in addition to (not
// instead of) its realtime publish, which is fire-and-forget and bounded by
// maxPassThreadEvents because a screen cannot read thousands of rows anyway.
// The stream carries BOTH because the automation engine's promise is different
// from the UI's: a letter nobody was told about is a request nobody answers,
// and a pub/sub message lost across an API restart is lost forever. event_type
// is exactly one of the TriggerMail* constants in domain/automation, so the
// consumer needs no activity-type-to-trigger-type mapping the way task
// activities do. The stream also records what this product sent
// ("mail_message_sent"), which no trigger answers to yet: keeping the write
// today is what lets a future "outgoing letter" trigger exist without touching
// the mail service again, and the consumer settles an unmatched event_type by
// acking it. Consumed by worker.AutomationConsumer.handleMailActivity.
const StreamMailActivities = "interstorm.mail_activities"

// StreamEnvironmentCommands is the Valkey Stream key environmentsvc.Service
// appends to when queuing a static environment's own slow lifecycle
// operations to run asynchronously instead of on the request path —
// worker.EnvironmentCommandConsumer reads it and does the actual
// agent-runner call. Added for StartEnvironment specifically: starting a
// real container/Pod can take longer than an HTTP request from a browser
// should have to stay open for.
const StreamEnvironmentCommands = "interstorm.environment_commands"

// StreamProjectExports is the Valkey Stream key exportsvc.Service appends to
// when a project export is requested — worker.ProjectExportConsumer reads it,
// builds the file and uploads it to object storage. The request path only
// records the export and queues it, so a large project never holds an HTTP
// request open while its tasks are read and serialized.
const StreamProjectExports = "interstorm.project_exports"

// Event type constants used in both Pub/Sub messages and Stream entries.
const (
	// --- IAM events ---------------------------------------------------------
	// TopicIAMChanged is published to ChannelRealtime when a role or one of its
	// attachments changed (see NotifyIAMChanges). services/realtime handles it
	// itself; it is never delivered to a client.
	TopicIAMChanged = "iam.changed"

	// --- Auth events --------------------------------------------------------
	TopicUserCreated = "user.created"
	TopicUserDeleted = "user.deleted"
	TopicAuthLogin   = "auth.login"
	TopicAuthLogout  = "auth.logout"
	// TopicUserPasswordReset fires whenever an admin resets a user's
	// password (see usersvc.Service.ResetPassword) — carries the same
	// denormalized identity fields as TopicUserCreated (user_id, username,
	// full_name, email) and is published to the plugin event stream so a
	// subscribing plugin can react the same way it reacts to
	// TopicUserCreated (e.g. emailing a "set your password" link), since
	// both events leave the account in the same must-change-password state.
	TopicUserPasswordReset = "user.password_reset"

	// --- Notification events (distinct from TopicNotificationCreated, which
	// is the lightweight realtime-channel payload for the in-app bell icon;
	// these are published to the plugin event stream and carry denormalized
	// fields (recipient name/email, actor name, a direct link) so a
	// subscribing plugin doesn't need direct DB access to resolve them
	// itself — what a plugin does with them is up to the plugin) -----------
	TopicNotificationAssigned                 = "notification.assigned"
	TopicNotificationMentioned                = "notification.mentioned"
	TopicNotificationDocMentioned             = "notification.doc_mentioned"
	TopicNotificationTaskDescriptionMentioned = "notification.task_description_mentioned"

	// --- Task events --------------------------------------------------------
	TopicTaskCreated = "task.created"
	TopicTaskUpdated = "task.updated"
	TopicTaskDeleted = "task.deleted"

	// --- Task attachment events ---------------------------------------------
	TopicTaskAttachmentAdded   = "task.attachment.added"
	TopicTaskAttachmentRemoved = "task.attachment.removed"

	// --- Comment events -----------------------------------------------------
	TopicTaskCommentAdded   = "task.comment.added"
	TopicTaskCommentUpdated = "task.comment.updated"
	TopicTaskCommentDeleted = "task.comment.deleted"

	// --- Doc events ---------------------------------------------------------
	TopicDocCreated = "doc.created"
	TopicDocUpdated = "doc.updated"
	TopicDocDeleted = "doc.deleted"
	TopicDocMoved   = "doc.moved"

	// --- Doc folder events --------------------------------------------------
	TopicDocFolderCreated = "doc.folder.created"
	TopicDocFolderUpdated = "doc.folder.updated"
	TopicDocFolderDeleted = "doc.folder.deleted"

	// --- Doc comment events -------------------------------------------------
	TopicDocCommentAdded   = "doc.comment.added"
	TopicDocCommentUpdated = "doc.comment.updated"
	TopicDocCommentDeleted = "doc.comment.deleted"

	// --- Sprint events --------------------------------------------------------
	TopicSprintCreated   = "sprint.created"
	TopicSprintUpdated   = "sprint.updated"
	TopicSprintDeleted   = "sprint.deleted"
	TopicSprintCompleted = "sprint.completed"

	// --- Interaction view events ------------------------------------------------
	// Published directly to ChannelRealtime by sprintsvc.ViewService whenever a
	// sprint/backlog/timeline view (sprintdom.SprintView) is created, updated,
	// deleted, or reordered, so every connected client viewing that project's
	// interaction views stays in sync instead of relying on query staleTime.
	TopicViewCreated   = "view.created"
	TopicViewUpdated   = "view.updated"
	TopicViewDeleted   = "view.deleted"
	TopicViewReordered = "view.reordered"
	// TopicViewTaskMoved is published when a task's manual position within a
	// view changes (drag-and-drop reorder), so other clients re-sort too.
	TopicViewTaskMoved = "view.task_moved"

	// --- Meeting events ------------------------------------------------------
	TopicMeetingCreated          = "meeting.created"
	TopicMeetingUpdated          = "meeting.updated"
	TopicMeetingEnded            = "meeting.ended"
	TopicMeetingRecording        = "meeting.recording.status"
	TopicMeetingTranscriptReady  = "meeting.transcript.ready"
	TopicMeetingProtocolAttached = "meeting.protocol.attached"
	TopicMeetingInviteResponse   = "meeting.invite.response"

	// --- Mail events ---------------------------------------------------------
	// A connected mailbox is read by a worker rather than written by the person
	// looking at the screen, so these four say two different things: the thread
	// ones name a request that changed, and the mailbox one names the connector's
	// state. Only the mailbox topic carries the sentence a stalled mailbox has to
	// explain — "why has no mail arrived" is answered by status and last_error, and
	// a screen that has to poll for it is the reason this feature needs events at
	// all.
	//
	// None of them carries a subject, an address or a body: everyone holding
	// mail:read in the project receives these, and the ids are enough for a client
	// to refetch what it is allowed to see through the gated routes.
	//
	// A sync pass publishes the two letter-level topics only while the letters it
	// has stored are few (see maxPassThreadEvents in internal/service/mail): a
	// first walk of an old mailbox would otherwise write a thousand change-log
	// entries for a screen nobody has open yet, and the mailbox event below already
	// tells every client to refetch.
	TopicMailThreadCreated  = "mail.thread.created"
	TopicMailThreadUpdated  = "mail.thread.updated"
	TopicMailMessageCreated = "mail.message.created"
	// TopicMailboxUpdated covers a mailbox's status, its last_error and the fact a
	// pass stored something, which is what a client folds into "refetch this
	// mailbox's threads and counters".
	TopicMailboxUpdated = "mail.mailbox.updated"

	// --- Notification events ------------------------------------------------
	// TopicNotificationCreated is published to ChannelRealtime when a new
	// notification is created.  The payload includes recipient_account_id so the
	// realtime service can route the event to the correct user room.
	TopicNotificationCreated = "notification.created"

	// --- Agent trigger events -----------------------------------------------
	// These are appended to StreamAgentTriggers and consumed by services/ai-agent.
	TopicAgentTaskAssigned     = "agent.task_assigned"
	TopicAgentCommentMention   = "agent.comment_mention"
	TopicAgentChatMessage      = "agent.chat_message"
	TopicAgentDescriptionWrite = "agent.description_write"
	// TopicAgentAutomationMessage fires a standalone message at an agent, no
	// task involved — used by the automation engine's trigger_ai_agent
	// action when its trigger has no target task (nothing to assign).
	TopicAgentAutomationMessage = "agent.automation_message"
	// TopicAgentStop interrupts (if running) and tears the sandbox down for
	// good — unchanged from before. TopicAgentPause interrupts the in-flight
	// turn only, leaving the sandbox running so the conversation can be
	// replied to again.
	TopicAgentStop  = "agent.stop"
	TopicAgentPause = "agent.pause"
	// TopicAgentHeartbeat refreshes a chat conversation's idle timer; fired
	// periodically by the frontend while a conversation is loaded in a tab.
	TopicAgentHeartbeat = "agent.heartbeat"

	// --- Agent event topics (emitted by ai-agent, consumed by realtime) ------
	TopicAgentConversationStarted  = "agent.conversation.started"
	TopicAgentConversationFinished = "agent.conversation.finished"
	TopicAgentConversationFailed   = "agent.conversation.failed"
	TopicAgentConversationPaused   = "agent.conversation.paused"
	TopicAgentConversationResumed  = "agent.conversation.resumed"
	TopicAgentConversationStopped  = "agent.conversation.stopped"
	TopicAgentThinkingEvent        = "agent.thinking"
	TopicAgentActionEvent          = "agent.action"
	TopicAgentObservationEvent     = "agent.observation"
	TopicAgentMessageEvent         = "agent.message"

	// --- Automation graph events ----------------------------------------------
	// Published directly to ChannelRealtime by automationsvc.Service whenever
	// an automation's graph or lifecycle changes, so every connected client
	// viewing that project's automation builder stays in sync. Note:
	// automation.applied (the engine mutating a task) is a separate,
	// task-scoped event defined as taskdom.ActivityTypeAutomationApplied, not
	// here.
	TopicAutomationCreated     = "automation.created"
	TopicAutomationUpdated     = "automation.updated"
	TopicAutomationDeleted     = "automation.deleted"
	TopicAutomationActivated   = "automation.activated"
	TopicAutomationDeactivated = "automation.deactivated"
	TopicAutomationNodeAdded   = "automation.node.added"
	TopicAutomationNodeUpdated = "automation.node.updated"
	TopicAutomationNodeRemoved = "automation.node.removed"
	TopicAutomationEdgeAdded   = "automation.edge.added"
	TopicAutomationEdgeRemoved = "automation.edge.removed"
	// TopicAutomationAPITriggerFired is appended to
	// StreamAutomationExternalTriggers by the webhook receiver handler once
	// a POST's token has been verified.
	TopicAutomationAPITriggerFired = "automation.api_trigger.fired"

	// --- Project export events ----------------------------------------------
	// TopicProjectExportRequested is StreamProjectExports' event type for a
	// queued project export, consumed by worker.ProjectExportConsumer.
	TopicProjectExportRequested = "project.export.requested"

	// --- Environment lifecycle events ---------------------------------------
	// TopicEnvironmentCreate is StreamEnvironmentCommands' event type for a
	// queued environmentsvc.Service.CreateEnvironment execution, consumed
	// by worker.EnvironmentCommandConsumer.
	TopicEnvironmentCreate = "environment.create"
	// TopicEnvironmentStart is StreamEnvironmentCommands' event type for a
	// queued environmentsvc.Service.StartEnvironment execution, consumed by
	// worker.EnvironmentCommandConsumer.
	TopicEnvironmentStart = "environment.start"
	// TopicEnvironmentStop is StreamEnvironmentCommands' event type for a
	// queued environmentsvc.Service.StopEnvironment execution — same
	// deferred-execution shape as TopicEnvironmentStart, for the same
	// reason (see StopEnvironment's own doc comment).
	TopicEnvironmentStop = "environment.stop"
	// TopicEnvironmentStatusChanged is published directly to ChannelRealtime
	// by environmentsvc.Service whenever an environment's status changes
	// (e.g. creating -> running, running -> stopping -> stopped, or ->
	// error) — consumed by services/realtime and fanned out to clients
	// viewing that project's environments. Replaces the frontend's old
	// fixed-interval polling of GET .../environments/:id while a
	// transition was in flight (see environment-api.ts's
	// TRANSITIONAL_ENVIRONMENT_STATUSES, now removed).
	TopicEnvironmentStatusChanged = "environment.status_changed"

	// --- Site events ---------------------------------------------------------
	// A project's Astro site (the Sites section — see the Astro Sites
	// architecture plan) was created, updated, deleted, published to a
	// target, or received a lead. sitesvc.Service fans the CRUD ones out
	// through its activity recorder; the provisioning worker emits
	// TopicSiteUpdated for the terminal status transitions (ready/error),
	// which is what a client watching a freshly created site's status
	// waits on. site.published and site.lead.created are declared now and
	// emitted by the publishing (slice C) and leads (slice D) work — an
	// unemitted topic costs nothing, an unclassified one fails
	// TestEveryTopicIsClassified. The payload names ids and status only;
	// everyone holding sites:read in the project receives these, and a
	// client refetches what it is allowed to see through the gated routes.
	TopicSiteCreated     = "site.created"
	TopicSiteUpdated     = "site.updated"
	TopicSiteDeleted     = "site.deleted"
	TopicSitePublished   = "site.published"
	TopicSiteLeadCreated = "site.lead.created"
)

// Streams for AI Agent pipeline.
const (
	// StreamAgentTriggers is the Valkey Stream key that services/api publishes
	// trigger events to. services/ai-agent consumes with consumer group "ai-agent-workers".
	StreamAgentTriggers = "interstorm:agent:triggers"

	// StreamAgentEvents is the Valkey Stream key that services/ai-agent publishes
	// conversation events to. services/realtime consumes and fans out to Socket.IO.
	StreamAgentEvents = "interstorm:agent:events"

	// StreamAgentConversationStatus is the Valkey Stream key that
	// services/ai-agent appends to whenever a conversation reaches a
	// terminal status (finished/failed/stopped) — see
	// stream_store.publish_conversation_status in
	// services/ai-agent/src/core/streams.py. Durable + consumer-group-based,
	// unlike the fire-and-forget interstorm.events pub/sub channel, so a consumer
	// never misses a delivery even across its own restart. Consumed by
	// worker.AutomationConsumer to resume a graph walk paused at a
	// trigger_ai_agent node once its conversation finishes.
	StreamAgentConversationStatus = "interstorm:agent:conversation_status"

	// StreamAgentEnvironmentCommands is the Valkey Stream key
	// environmentsvc.Service appends to for its 3 environment-lifecycle
	// calls into agent-runner that actually wait on a Pod/container
	// becoming ready — create, start, and restart-ports (see
	// EnvironmentCommand* below) — consumed by agent-runner's own
	// messaging.EnvironmentCommandConsumer. The service's other 6 calls
	// (stop, delete, folders, browse, ssh-keys/sync, port-forwards/assign)
	// stay on direct HTTP: each is a single fast, bounded operation
	// (a scale-to-0/delete API call, or one ExecEnvironment exec, or pure
	// Postgres bookkeeping) with no readiness-wait loop, so a synchronous
	// HTTP call already fits it fine — moving those to a stream would add
	// dispatch/envelope complexity for no benefit. Deliberately NOT the
	// same stream as the api-internal StreamEnvironmentCommands above
	// (dot-namespaced, browser-request -> this service's own worker, a
	// completely different hop): this one is colon-namespaced like
	// StreamAgentTriggers/StreamAgentEvents because it's the api ->
	// agent-runner cross-service leg, mirroring how conversation triggers
	// already never go through HTTP, only ever through StreamAgentTriggers.
	//
	// Must stay byte-identical with agent-runner's own copy in
	// internal/messaging/topics.go — see that file's doc comment.
	StreamAgentEnvironmentCommands = "interstorm:agent:environment_commands"
)

// EnvironmentReplyKey returns the Valkey list key agent-runner RPushes its
// reply to a StreamAgentEnvironmentCommands entry onto, and the key the
// original caller BRPops from — one key per request, expired by the
// replier shortly after pushing so an orphan (caller already gave up, or
// crashed before popping) doesn't linger. A list, not a Pub/Sub channel:
// list values persist until popped, so there is no "subscriber must
// already be listening" race the way Pub/Sub would have — whether
// agent-runner's RPush lands before or after the caller's BRPop call
// starts, the caller sees it either way.
//
// Must stay byte-identical with agent-runner's own copy in
// internal/messaging/topics.go.
func EnvironmentReplyKey(requestID string) string {
	return "interstorm:agent:environment_reply:" + requestID
}

// Environment command types — the StreamAgentEnvironmentCommands entry's
// own "type" field, read by agent-runner's EnvironmentCommandConsumer to
// dispatch to the right handler. Deliberately distinct constants/values
// from TopicEnvironmentCreate/Start above, even though two of them name
// the same underlying operations: those serve only the unrelated
// StreamEnvironmentCommands/worker.EnvironmentCommandConsumer hop and
// must not be cross-wired with this one just because a string literal
// happened to match.
//
// Must stay byte-identical with agent-runner's own copy in
// internal/messaging/topics.go.
const (
	EnvironmentCommandCreate       = "create"
	EnvironmentCommandStart        = "start"
	EnvironmentCommandRestartPorts = "restart_ports"
)
