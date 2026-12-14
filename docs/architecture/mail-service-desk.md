# Mail service desk

Interstorm PRO reads a team's mail and answers it from inside a project. A mailbox is a
connector like a SQL database or a Git remote — the product is the queue of
requests that arrive in it and the answer that goes back.

Status: slices 1–3. Slice 1 connected addresses and stored letters, slice 2 put
the queue on screen and on the task card, slice 3 wired it into automations, the
MCP server and the chat agent.

## Model

| Object | Meaning |
|---|---|
| **Mailbox** (`mail_mailboxes`) | One connected team address: provider, auth mode, folder list, the worker's cursor, and whether mail may be sent from it. Belongs to a project, or — a row the schema allows and no screen creates yet — to the workspace. |
| **Request** (`mail_threads`) | One subject and every letter about it. This is what a person triages; "thread" is the storage word. |
| **Letter** (`mail_messages`) | One message, `in` or `out`, with its headers and — inside the activity window — its body. |
| **Attachment** (`mail_attachments`) | One MIME part, linked to the generic attachment storage. |
| **Ledger row** (`mail_outbox`) | One letter this installation queued to send, with the provider's answer. |
| **OAuth application** (`mail_oauth_applications`) | Workspace-wide, one row per provider: this installation's registration with Microsoft, Yandex or VK. |

A request is not a task. `mail_threads.task_id` is the one task the request
produced, and the link is **one-directional**: completing that task resolves the
request with `resolution_reason = task_done`, and reopening it puts the request
back in the queue. A request resolved by hand (`manual`) or for good (`final`) is
never reopened by new mail — which is why the reason is a stored column and not
inferred from the status. `answered` is the fourth closing reason: a person
answered and considers it done, and a real reply from the customer reopens it.

Triage is a four-state machine — `new` → `in_progress` → `resolved` / `skipped` —
enforced on write (`maildom.CanMoveTo`), with every state free to be left. It is
separate from a task's status on purpose: the column answers "has anybody dealt
with this letter", which a customer's own words do not always let anyone decide.

## Transport

`internal/platform/mailbox` speaks four providers: `o365`, `yandex360`,
`vk_workspace` and `generic` (raw IMAP/SMTP). Two auth kinds: `app_password`,
which is what Yandex 360 and VK WorkSpace mailboxes are read with, and `oauth`,
which M365 tenants require because they switch basic authentication off. The
consent flow lives in the **product**, not in environment variables: an
administrator registers the application once on the settings screen
(`settings:write`), and a project that connects a mailbox uses that registration —
it can neither read the client secret nor redirect the consent callback anywhere.

A credential never leaves the server: a mailbox answers `has_credential`, the same
contract the drive connectors use. So does the worker's cursor — `uidvalidity`,
`last_uid`, `highest_modseq` are the pass's business; the screen sees
`last_error`, `next_attempt_at` and `consecutive_failures`, which is the honest
answer to "why is there no mail yet".

`services/api/internal/worker/mail_sync_worker.go` is a single-leader poller: each
active mailbox gets its own lease, one pass fetches what changed since its cursor,
and a failure is recorded on the row with backoff rather than retried in-process.

## Storage boundary

Headers of every letter are always stored. Bodies are stored while the letter
falls inside the mailbox's **activity window** (`body_window_days`, default 90,
capped at 3650); outside it a row is kept as `body_state = headers_only` and its
text is fetched from the provider lazily, when somebody opens it. This bounds the
database against a mailbox with ten years of history and keeps every old letter
reachable, which deleting them would not.

Deduplication is by `Message-ID` where the letter carried one and by
`(mailbox_id, uid)` otherwise, so a repeated sync pass is idempotent: it moves a
cursor and stores nothing.

## Authorization

Three project-scoped actions, split the way the connection risks are split (see
`internal/platform/authz/iam/actions.go`):

| Action | Unlocks |
|---|---|
| `mail:read` | The mailboxes, requests, letters, bodies, attachments and the send ledger. `POST /mail/threads/{id}/seen` is here too: clearing a badge says nothing about the request's state. |
| `mail:write` | Answering a request and moving it along triage. Creating the task a request becomes also needs `tasks:write` and passes the ordinary `TaskCreate` gate, so a role conditioned on task attributes cannot be side-stepped through mail. |
| `mail:connect` | Connecting, editing, testing, syncing, freezing and revoking a mailbox, and starting its consent flow. |

None of the three has a platform root: mail is project-scoped like connections and
environments, so a workspace role's named permissions never reach a project's
mailbox. Resource kinds are `project/<id>/mailbox/<id>` and
`project/<id>/thread/<id>`. Whether a row in the path belongs to that project is
the handler's question, answered as *not found* rather than *forbidden*.

## Realtime and the automation stream

Two different promises, written separately on purpose.

**Realtime** (`services/realtime`, channel per project) carries
`mail.thread.created`, `mail.thread.updated`, `mail.message.created` and
`mail.mailbox.updated`. It is a refetch hint: budgeted at
`maxPassThreadEvents = 10` letters per pass, and silent for a row with no project,
because a project room is the only audience.

**`interstorm.mail_activities`** (`events.StreamMailActivities`) is a durable Valkey
Stream, the same shape the sprint triggers use, read by
`worker.AutomationConsumer` in its own consumer group. It is a stream rather than
pub/sub because the engine must survive an API restart with the requests it has
not answered still pending. `mailsvc.publishActivity` writes it after the letter
is committed, with flat fields — `event_type`, `project_id`, `mailbox_id`,
`thread_id`, `message_id`, `direction`, `sender`, `subject`, `triage_status`,
`auto_sender`, and `task_id` / `sent_at` when present — and a failed append is
logged, never fatal: one lost announcement is cheaper than a mailbox that stops
reading mail because Valkey blinked.

`event_type` is written as exactly the automation trigger's own string, so the
consumer needs no mapping table; `mail_activities_test.go` guards the equality.
Two values exist today: `mail_new_message`, which the trigger answers to, and
`mail_message_sent`, which nothing subscribes to yet and which is written from the
start so that a graph reacting to its own outgoing mail needs no second change to
the mail service's write path.

Announcements are **not** bounded by the UI budget; they are bounded by
`maxPassActivityLetters = 500` per pass, which exists for one situation: the first
walk of an old mailbox. Letters past the ceiling are still stored and still listed,
and the next pass resumes after them.

## Automations

Three blocks, all in `automationdom.BuiltinBlocks()` and all reachable from a
project's automation editor:

| Block | Kind | Outgoing paths |
|---|---|---|
| `mail_new_message` | trigger | one default output |
| `mail_send` | action | one default output |
| `mail_wait_reply` | action | `replied`, `timeout` |

`mail_wait_reply` is the only built-in action with named handles, so it is also the
only action an edge may be labelled on: an unlabelled edge leaving it stays legal
and means "either outcome". Every other mail block behaves like an ordinary action —
naming a handle on an edge from it is refused when the graph is saved.

The trigger is anchored on a **letter**, not a task: `worker.executeRunForMail`
starts the walk with a `maildom.Thread` in context, so there is no `task.*` in the
template variables until the graph creates one, and `{{task.title}}` stays a
literal in a letter-triggered graph. What is available comes from the stream
fields: `mail.thread_id`, `mail.mailbox_id`, `mail.subject`, `mail.message_id`,
`mail.direction`, `mail.sender`, `mail.auto_sender`, `mail.sent_at`,
`mail.triage_status`, `mail.task_id`. `TriggerConfig.MailboxID` narrows a trigger
to one connected address, the same shape `SprintID` gives the sprint triggers;
empty means any mailbox of the project.

A letter from a machine never starts a walk: `auto_sender = true` is acknowledged
and dropped. That is the same rule that keeps an out-of-office notice from
reopening a resolved request, and it is what stops two tenants with vacation
responders from opening a conversation with each other.

`mail_send` resolves the mailbox, refuses to send from one that belongs to another
project (the step fails with a readable error and no letter leaves), and calls the
mail service's `Send` with the run's own idempotency key —
`run:<run id>:<node id>` unless the node overrides it — so a retried node queues one
letter and not two. Its default thread is the request that triggered the run, which
is what makes the block "answer this request" rather than "send an email".

`mail_wait_reply` writes a row into `automation_pending_mail_waits`
(migration `000131`) with a mandatory deadline and stops walking: the outgoing
edges are taken by whoever ends the wait. Uniqueness is `(run_id, thread_id)`, and
ending a wait **claims** the row by deleting it, so an answer that arrives one
minute before the deadline cannot also be answered late. Two things end it:

- `worker.handleMailActivity`, before it looks for trigger nodes, resumes the
  `replied` handle of every pending wait on that request when the arriving letter
  is from an external sender;
- `worker.WaitScheduler.tick`, which sweeps `resume_at` on the same leader lock it
  already uses for delays and agent waits and takes the `timeout` handle.

The deadline is bounded by `maxMailWaitMinutes` (30 days) because an unbounded wait
is a run that never ends. `PendingMailWait` has no status column: the row's
existence is the state, and deleting it is the transition.

A mailbox with no project starts no automation. An automation lives in one project,
so a workspace-wide mailbox has nowhere to run; its letters arrive, are stored, are
listed and are answered by hand. That is a boundary, not a bug to fan out around.

Blocks obey the superadmin's block registry like every other block: a disabled
`mail_send` is refused when a graph is saved (`ErrBlockDisabled`), and the web
palette hides disabled blocks from a superadmin, who is the one person who can see
that difference.

## Agent surface

Four MCP tools on the built-in Interstorm PRO MCP server (`apps/mcp/src/tools/mail-tools.ts`)
call the same REST the screens use, so the project's own `mail:read` / `mail:write`
decide what an agent may do and there is no second authorization path:
`mail_list_mailboxes`, `mail_list_threads`, `mail_get_thread`, `mail_send_reply`.
`idempotencyKey` is a required argument for the same reason it is required on the
route. A `headers_only` letter is reported as *not stored* rather than empty, and
an automatic reply is labelled, so an agent cannot invent what it was not given.
The thread list pages by offset — the server's choice, because rows move between
the status columns a page filters on — and the client turns `next_offset` into the
same `cursor` shape every other list tool uses.

The bundled skill `interstorm-mail-triage` (`internal/platform/bundledskills/content`) is
the standing instruction for working the queue: report it as counts, read the whole
request before writing, pick one outcome per request, and never promise a date or
write to a customer who did not write first.

## Testing

| Layer | Where |
|---|---|
| Domain and service | `internal/domain/mail`, `internal/service/mail` (dedup, triage machine, derivations, announcements per pass) |
| Persistence | `internal/repository/postgres/mail_*_pg_test.go` under `INTERSTORM_TEST_PG_DSN` (windows, claims, the `(run_id, thread_id)` constraint) |
| HTTP | `internal/transport/http/router/mail_guards_test.go`, `handler/mail_handler_test.go` |
| Engine | `internal/worker/automation_consumer_mail_test.go`, `automation_mail_send_test.go`, `automation_mail_wait_test.go` |
| Web | `apps/web/src/components/projects/automation/automation-node-config-panel.test.tsx` (the mail blocks' fields and their absence without `mail:read`), `src/i18n/locales.test.ts` (key parity across locales) |
| MCP | `apps/mcp/src/__tests__/tools/mail-tools.test.ts` |
| Browser | `apps/e2e/features/projects/mail-automation.feature` |

Live IMAP/SMTP is never required: the provider boundary is
`internal/platform/mailbox`, and everything above it is tested against fakes and a
real PostgreSQL.
