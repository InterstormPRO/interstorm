# External Automation Activation

An `api_trigger` node is entered from outside the instance. There are two doors
and one mechanism behind them:

| Door | Who | Proves itself with | Can wait |
| --- | --- | --- | --- |
| `POST /api/v1/webhooks/automations/{nodeId}` | any system | the node's `X-Webhook-Token` | never — always 202 |
| `POST /api/v1/projects/{p}/automations/{a}/run` | a member or an API key | `workflows:write` | up to 5 s |

Both hand the same body to the same `startExternalRun`, which validates it,
claims a run, publishes one stream event and answers with that run's id. Before
this, a webhook call read its token and threw the body away: an activation could
start a graph but could never tell it anything, so every integration that needed
to pass a value had to write it into a task field first.

## Why two doors

The webhook is the door an external system can reach without an account here.
The authenticated one is the same call for someone who does have one — which is
what lets the builder's **Run** button, a server-side script and a customer's
integration all exercise one path instead of two that drift. Adding a second
`startExternalRun` would have been the cheap version and the first bug fixed
twice.

Neither door takes a task from the payload. `target_task_id` stays on the node,
or stays absent: a task-less run, in which the downstream nodes are limited to
those that can run without a task — `NodeRunnableWithoutTask` in
`domain/automation` decides that node by node from its config, and
`validateTaskReachability` enforces the same rule when the graph is saved.
Without a task the caller's fields still arrive as `{{event.*}}`, so a
condition over `event_field` (or a `docauto_*` field) can branch, `create_task`
can file a new top-level task in `create.project_id` (or the graph's own
project) as long as it sets no target, link or dynamic value copied from a
task, `notify` takes explicit `member_ids` only, and `call_api`,
`trigger_ai_agent`, `wait`, the sprint actions and the mail actions work as
before. Everything else (`update_task`, `add_comment`, `link_task`,
task-field conditions, role-addressed notify, `jev_condition`, document
actions) needs a task to stand on. Resolving a task from a field —
`tasks.number` is project-scoped and `FindTaskByNumber` exists — is a real
possibility and a separate decision.

## The field contract

The node declares what it accepts. `TriggerConfig.input_fields` is a list of
`{key, type, required, enum, label, description}`, and the declaration is checked
when the author saves the node, not when a caller trips over it:

- `key` is non-empty, unique within the node, limited to letters/digits/`_`, and
  never `raw`. The character set is `vartemplate.placeholderPattern`'s own minus
  the dot: a hyphen is rejected because the matcher has no character class for it,
  so `{{event.order-id}}` would never be substituted and the author would only
  discover that at run time;
- `type` is `string` (default), `number` or `bool`;
- `enum` is only legal on a string field, and no option may be blank;
- at most 30 fields per node (`MaxInputFields`);
- `idempotency_field` names one of the declared keys — see the claim below.

A call is then validated against it **before any run row exists**: a missing
required field, a value of the wrong JSON type or a string outside `enum` answers
`400 AUTOMATION_INPUT_INVALID`. A blank string counts as missing for a required
field, because that is what an HTML form sends when nobody typed anything.

The contract is a **validation**, not a filter. Undeclared keys are never
rejected — integrators add fields, and a graph should not break because of it —
and every scalar key in the body becomes a variable whether it was declared or
not.

## What the walk can see

| Variable | Holds | Bound |
| --- | --- | --- |
| `{{event.<key>}}` | one scalar of the body, as text: strings unquoted, numbers without exponent, booleans as `true`/`false` | 4000 bytes |
| `{{event.raw}}` | the body verbatim, including anything structured | 16 KiB |

Objects and arrays produce no `{{event.*}}` of their own; they reach a template
inside `{{event.raw}}`, which is what lets one block forward a payload whose shape
nobody anticipated. `event.raw` is written last and unconditionally, so a body
carrying its own `raw` key cannot hide the real request from a template.

Both are available in **block templates** and in **conditions**. Conditions gained
a third field group, `event_field` (`IsEventField`,
`leaf.EvaluateEvent(vars)`), beside the task fields and the sprint/docauto ones,
with the operators a text value can honestly support — `equals`, `not_equals`,
`contains`, `is_empty`, `is_not_empty`, plus `greater_than`/`less_than` which
parse the text as a number. A run started by any other trigger has no event
variables, and such a run satisfies only `is_empty`. That is the safe direction:
a graph gated on a field it cannot see does not proceed.

The variables survive a pause. `WalkContext.EventVars` is saved into
`PendingDelay` and `PendingAgentWait`, so a node reached after a two-hour wait
still resolves `{{event.order_id}}`.

## The claim

The body's fields make a retry meaningful — a second delivery of the same
invoice is now a second invoice — so deduplication moved to the entry, where the
run id already exists before anything is published.

The business key comes from whichever of these is set first:

1. the request's `Idempotency-Key` header;
2. the value of the node's declared `idempotency_field`;
3. nothing, which means no deduplication at all.

The header wins because it is the more specific statement of *"this is the same
case"* — a client's retry layer sets it independently of a body it may no longer
be sure about.

`(trigger_node_id, external_key)` is unique while the window is open, so
*"has this node already started a run for this case?"* is a constraint rather
than a read-then-write two concurrent retries could both win. `ClaimRun` releases
an expired claim in the same transaction as the insert — Postgres refuses a
`now()` predicate inside an index, so the window is a condition of the statement,
the same shape as `automation_api_calls`. The loser gets the winner's run back
with `won=false`, publishes nothing, and its own pre-generated id is never
written.

| | |
| --- | --- |
| Window | 24 h (`DefaultIdempotencyWindowHours`) |
| Response to a duplicate | the original `run_id`, `duplicate: true` |
| After the window | the key frees and a new run starts |

Releasing the key **clears it on the old row**: the finished run stays in the
history under its own id, and its `external_key` column goes to NULL. An
operator reading a week-old row therefore sees the run, not the key it claimed.

## Limits on the public door

`/webhooks/automations/{nodeId}` accepts unauthenticated traffic, so it carries
the three protections that route type has elsewhere in the router:

- the body is capped at 1 MiB, read through `http.MaxBytesReader` — over the cap
  answers `413 PAYLOAD_TOO_LARGE`;
- a per-client-IP rate limit of `60 * AuthRateLimit` requests a minute, the same
  `authLimit` the Git platform webhook route uses: sized for an integrator's retry
  storm rather than for a person typing a password, so the default
  `AUTH_RATE_LIMIT_PER_MINUTE=20` means 1200 a minute here, not 60;
- the token is verified **before the body is read**, so guessing tokens cannot
  make the server buffer a megabyte per attempt.

Only a JSON object is accepted. `[]`, `"x"`, `42` and malformed JSON are a 400; an
absent or blank body is fine, and is exactly what a trigger that declared no
fields used to receive.

## What the caller gets back

Both doors answer `202` — the guarantee is that the run was accepted, not that
the graph finished. The webhook answers with `{accepted, run_id}` and nothing
more.

The authenticated door may also be asked to wait (`wait_ms`, clamped to
`[0, 5000]`, polled every 150 ms), and answers with the run's status plus its
per-node trace **if** the walk reached a terminal status inside the window.
A graph that pauses on a `wait` node or an agent conversation returns `running`
when the window closes; that is not a failure and the response is still a 202.
There is no real synchronous execution path — the walk runs in the worker, and
`awaitRun` only reads what the worker has already written.

`GET /api/v1/projects/{p}/automations/{a}/runs/{runId}` finishes the story for a
caller whose window closed: one run, its status, its `external_key`. Steps remain
on `.../runs/{runId}/steps`.

## Data model

`000127_automation_external_run.sql` adds `external_key` and
`external_key_expires_at` to `automation_runs` plus
`uq_automation_runs_external_key` — unique on `(trigger_node_id, external_key)`
`WHERE external_key IS NOT NULL`. NULLs are distinct in a Postgres unique index,
so a keyless activation behaves exactly as it did before and never collides with
another.

## API surface

| Route | Gate | Notes |
| --- | --- | --- |
| `POST /api/v1/webhooks/automations/{nodeId}` | none (token) | public, per-IP limit, 1 MiB body |
| `POST /api/v1/projects/{p}/automations/{a}/run` | `workflows:write` | `{node_id?, fields, idempotency_key?, wait_ms?}` |
| `GET /api/v1/projects/{p}/automations/{a}/runs/{runId}` | `workflows:read` | one run |

The run endpoint takes `node_id` because an automation may hold several
`api_trigger` nodes. With one of them the field is optional; with several, its
absence is `400 AUTOMATION_AMBIGUOUS_API_TRIGGER` rather than a guess, and an
automation with none is `400 AUTOMATION_NO_API_TRIGGER`. An automation that is
switched off answers `409 AUTOMATION_NOT_ACTIVE` — distinct from a validation
failure, because the caller's payload may be perfectly fine.

`AUTOMATION_INPUT_INVALID`, `AUTOMATION_WEBHOOK_TOKEN_INVALID`,
`PAYLOAD_TOO_LARGE`.

## In the interface

- **The `api_trigger` node panel** carries an **Input fields** table — key, type,
  required, options, label, description — beside a **Repeat-delivery key** picker
  listing the declared fields, and a copyable `curl` example built from the
  node's id, a `YOUR_TOKEN` placeholder and a body that satisfies the declaration. Keys are
  checked as you type, so a name nothing could substitute for never reaches the
  server.
- **The condition editor** offers **Event field** as a third group; like the
  sprint and docauto fields it needs no task, so the **Target** picker is hidden
  for it and the field's key is typed in.
- **The Run dialog** opens from an automation that has an `api_trigger`: one row
  per declared field, optional idempotency key, and a choice of waiting for the
  outcome. Whatever the walk did in 3 s is shown there; anything longer leaves the
  run id and a link to the history.
- **Run history** shows the key a run claimed, which is what makes a redelivered
  call visible as one row rather than invisible as two identical-looking ones.

## Not covered

Form-encoded bodies, a callback carrying the result outward, an MCP tool that
starts a run, and a per-token rate budget (the limit is per IP): each is a
separate decision, and none of them changes what the entry accepts today.
