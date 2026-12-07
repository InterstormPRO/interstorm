# Outbound Calls

The two automation blocks that leave the instance — **Call API** (`call_api`) and
**Send document** (`docauto_send_document`) — run through one path
(`internal/worker/outbound.go`). This page covers the three things that path now
carries: a credential stored outside the workflow, a business key that stops a
redelivery from becoming a second payment, and a journal of what actually went
out.

## Why this exists

Three problems, one root cause: the node's `config` was the only place a request
could be described, so it had to hold everything.

- **The credential was workflow text.** An `Authorization` value sat in
  `automation_nodes.config`, which the builder returns verbatim to everyone with
  `workflows:read` and writes back on every save. Reading a workflow was reading
  the key.
- **A replay could send twice.** The engine deduplicates *within* a run — `walk`
  seeds its visited map from the run's recorded steps, so a node never fires
  twice in one walk. The trigger stream, however, is delivered at-least-once,
  and several consumer exit paths leave a message unacknowledged, so
  `processPending` replays it and a whole **new** run of the same graph executes.
  New `run_id`, same payment request, sent twice.
- **Nothing recorded what left.** A refused or unanswered call existed only as a
  run step's error text. Answering "did this invoice reach the ЭДО?" meant
  guessing which automation node had sent it.

## The credential

A secret is one named value, scoped either to the workspace or to one project,
addressed by reference:

| Scope | Listed to | Written by |
| --- | --- | --- |
| workspace (`project_id IS NULL`) | every project | `settings:write` |
| one project | that project's members | `connections:write` in it |

- `name` is at most 100 characters and unique case-insensitively **within its
  scope**; `value` is at most 4096 characters and is sealed with the same
  `internal/platform/secret.Encryptor` the 1C and drive credentials use.
- **A value can be written and replaced, never read back.** No route returns it,
  which is why the settings table shows a name and a reference and nothing else.
  Renaming a secret does not ask for the value again.
- The reference is `secret:<uuid>` (`httpsecretdom.RefPrefix` followed by exactly
  36 characters). It is honoured in `url`, in any header value and in `body` —
  recognised by a substring scan of the *configuration*, so a reference buried in
  a URL or a JSON body counts, while a resolved value is never rescanned.
- Resolution happens in the worker, **before** the `{{variable}}` render. That
  order is the security property: a reference can only ever come from the node's
  own configuration, so a task title or a webhook payload containing
  `secret:<someone's id>` cannot make the engine attach that credential to a
  request its author never intended. An unresolvable reference fails the step
  rather than going out as literal text.
- A workspace row is read-only inside a project, exactly like a workspace
  connector: only `settings:write` changes it.

## Refusing a credential that is not a reference

Activation rejects an outbound node whose credential header carries the secret
itself (`httpsecretdom.ErrValueInConfig` → 400
`AUTOMATION_CREDENTIAL_IN_CONFIG`). The check is narrow on purpose:

- only the header names whose value *is* a credential — `Authorization`,
  `Proxy-Authorization`, `X-API-Key`, `X-ApiKey`, `Api-Key`, `ApiKey`, `X-Token`,
  `Token`, `X-Auth-Token`, matched case-insensitively;
- only when the value is neither a `secret:` reference nor a `{{template}}`, so a
  token arriving from a task field stays legal;
- only in strict mode (activation). A node is saved on every keystroke while its
  author is still writing it, and a half-typed integration must not be unsavable.
  The worker re-checks what it can at send time, because a node on a live
  automation can be edited without re-running `Activate`.

The same code reads `400` and the same name is what makes the node panel offer
**Move to a secret** on an existing graph: the migration path is a button, not a
rewrite.

A `secret:` reference is **rejected inside `idempotency_key`** — the rendered key
is stored on the journal row and listed under `workflows:read`, so a reference
there would publish the credential, which is the leak this whole change exists to
close.

## The business key

The node declares what identifies the business case:
`idempotency_key` is a `{{variable}}` template, and its rendered form is the key
(`{{task.custom_field.order_no}}`, `{{task.id}}`, `{{docauto.document_id}}`). A
hash of the request is not usable here — the point of deduplication is *"the same
invoice, re-delivered"*, and only the node's author knows which fields say that.

- An empty template falls back to `run:<run_id>`, which still catches a re-walk
  of the same run. That is what a node predating the ledger keeps doing.
- A rendered key longer than 512 characters fails the step instead of being
  truncated: a cut key silently merges two different business cases.
- A template that renders to nothing falls back to the run id rather than keying
  every run of the node together.

## The ledger

One `automation_api_calls` row per `(node_id, dedup_key)`. `Claim` is a single
statement (`INSERT … ON CONFLICT … WHERE expired`), so two replicas replaying the
same message cannot both be granted.

| Status | Means | Next run of the same key |
| --- | --- | --- |
| `pending` | a run holds the claim and has not reported | suppressed until the window ends |
| `sent` | the callee answered 2xx | suppressed for the rest of the window |
| `failed` | the request definitively did not happen | claimed again immediately |
| `unknown` | handed to the transport, outcome not knowable from here | **blocked** — a human decides |

The window is what the ledger is bounded by: it stops the replay that arrives
seconds or minutes after the first delivery, and it lets the same case be sent
again next week. It is a redelivery guard, not a permanent "never twice for this
invoice" — the row's `expires_at`, not its status, decides when the key frees.

Claim outcomes: `granted` (make the call), `duplicate` (skip the request, record
the step as skipped and **walk on** — a duplicate is not a failure), `blocked`
(fail the step, naming the row id so the operator can reset it).

What the answer maps to:

| Response | Recorded as | Why |
| --- | --- | --- |
| 2xx | `sent` | — |
| 3xx, 4xx | `failed` | a definitive refusal; retrying costs nothing |
| 5xx | `unknown`, held 24 h | an ЭДО gateway's 500 says nothing reliable about whether it applied the request |
| transport failure | `unknown`, held 24 h | same |
| DNS failure, `ECONNREFUSED`/`EHOSTUNREACH`/`ENETUNREACH`, SSRF block | `failed` | these prove the request never left |

The guard fails **closed**: if the ledger cannot be reached, the call is not made
— on a payment endpoint "we could not check" is not a licence to send anyway. A
deployment with no ledger wired (`WithAPICallLedger` absent) sends ungoverned,
which is the pre-existing behavior.

| Window | Value |
| --- | --- |
| claim suppression (`pending`, `sent`) | 1 hour from the claim |
| `unknown` hold | 24 hours |
| row retention | 30 days |
| stored response body | 24 hours |

They are constants rather than node config: an author choosing a dedup window is
choosing when a duplicate payment may go out, and every reasonable choice is the
same one — long enough to cover a stream replay and a manual re-run of the same
case, short enough that a stuck row cannot hold a workflow hostage.

A reset moves an `unknown` (or `failed`) row back to claimable and records who and
why in `last_error`. **A `sent` row is refused** (`AUTOMATION_API_CALL_RESET_REFUSED`,
409): resetting a completed call is exactly how an order gets booked twice.

## What the journal may say

Everything here is readable with `workflows:read`, so the write path is what
keeps the secret out of it:

- the row stores `method`, `host` and `path` — **never the query string**, because
  a token in a query parameter is a legitimate configuration;
- a transport error is unwrapped out of `*url.Error` before it is formatted,
  because Go prints the full URL (query included) in that type's text;
- a step error names the status and points at the journal, it does not quote the
  callee's answer — `RunStep.error` is run history the builder renders;
- the ledger row id is appended to every post-claim error, otherwise an `unknown`
  row is invisible to the person who has to reset it;
- error text and stored bodies are truncated on a **rune** boundary: cutting a
  Cyrillic character in half yields bytes Postgres refuses to store as UTF-8,
  which would lose the whole row's body over its last character.

The callee's answer is the credential's data, so it is stored narrowly and read
under a narrower permission: a **failure** always keeps a copy (a 422 from a
gateway cannot be debugged without it, and whoever debugs a refusal is exactly
the reader the journal exists for), a **success** only when the node opted in with
`save_response`. Both are bounded (4096 characters, 24-hour TTL) and both live on
a route `workflows:read` cannot reach.

## Data model

- `000121_http_secret_values.sql` — `http_secret_values`: one named sealed value
  per row, `project_id` nullable for workspace scope, unique name per scope
  (case-insensitive), plus the account-cleanup path.
- `000122_automation_api_calls.sql` — `automation_api_calls`:
  `UNIQUE (node_id, dedup_key)`, the status and kind CHECKs, `attempts` /
  `duplicate_count`, `method` / `host` / `path`, `response_status`, `last_error`,
  `expires_at`, `response_body` / `body_expires_at`, and indexes for the journal
  list, the run join and the two retention sweeps. `duplicate_count` is a counter
  on the winning row rather than its own rows: a suppressed call must never
  overwrite the record of the call that actually went out.

Retention runs on the existing leader-locked cron tick
(`apiCallPurgeInterval`, hourly): whole rows past 30 days are deleted, bodies past
their own expiry are cleared. The second sweep is what makes "opt-in, kept
briefly" true rather than a comment.

## API surface

Secrets (`deps.HTTPSecret`):

| Route | Gate |
| --- | --- |
| `GET /api/v1/http-secrets`, `GET …/http-secrets/{id}` | any signed-in member |
| `POST/PATCH/DELETE /api/v1/http-secrets[/{id}]` | `settings:write` |
| `GET /api/v1/projects/{p}/http-secrets`, `GET …/{id}` | `connections:read` |
| `POST/PATCH/DELETE /api/v1/projects/{p}/http-secrets[/{id}]` | `connections:write` |

Reading the workspace list is open to any signed-in member because the node
panel's picker offers the shared rows; nothing in either shape returns a value,
so what a member can read is a name and a reference string.

The journal (`deps.APICalls`), under `/api/v1/projects/{p}/automations/{a}`:

| Route | Gate | Carries |
| --- | --- | --- |
| `GET /api-calls?status=&kind=&node_id=&run_id=&page=&page_size=` | `workflows:read` | rows, newest first, never `response_body` |
| `GET /api-calls/{callId}` | `workflows:read` | one row |
| `GET /api-calls/{callId}/body` | `connections:read` | the stored answer, if any |
| `POST /api-calls/{callId}/reset` `{reason}` | `workflows:write` | the reset row |

Page size defaults to 50 (max 200); a reset note is capped at 400 characters. A
row of another project answers 404, the same answer as a row that does not exist,
so the journal cannot be used to probe other projects for ids.

Typical codes: `HTTP_SECRET_NOT_FOUND`, `HTTP_SECRET_NAME_TAKEN`,
`HTTP_SECRET_INVALID`, `HTTP_SECRET_VALUE_UNREADABLE`,
`AUTOMATION_CREDENTIAL_IN_CONFIG`, `AUTOMATION_API_CALL_NOT_FOUND`,
`AUTOMATION_API_CALL_RESET_REFUSED`.

## In the interface

- **Admin → Settings → Connections** and **Project → Settings → Data** show the
  same **HTTP secrets** block: add, rename, replace the value, copy the
  reference, delete. Workspace rows arrive with a "Shared" badge and no edit or
  delete inside a project.
- **The node panel** of `call_api` and `Send document` — URL, headers and body
  each take a **Secret** mode that inserts a reference, and the header row says
  which secret a reference points at. A literal token still in an old graph is
  flagged, with **Move to a secret** creating the row and rewriting the header to
  its reference in one step. Below them, **Idempotency key** and **Keep the
  response body**.
- **The automation's third tab, "Calls"** — the journal, filterable by status and
  block, with the key, the attempt and suppression counters and the answer behind
  its own button. The release control appears only on an `unknown` row and only
  to someone who can write.

## Not covered

Receiving side and network reach are a separate decision: putting a webhook
body's fields into task custom fields, and letting outbound calls reach internal
hosts. Neither changes what leaves the instance today.
