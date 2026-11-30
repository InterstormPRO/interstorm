# Document Automation

Three automation blocks turn a scanned document into a filled, checked file:
**Parse scan into a form** (`docauto_parse_scan`) reads a scan and extracts
validated field values, **Fill document form** (`docauto_fill_form`) renders
those values into the form's Word/Excel template or writes them out as JSON,
and **Verify filled document** (`docauto_verify_document`) compares the filled
file with the scan it came from and reports every disagreement. A fourth,
**Send document** (`docauto_send_document`), takes the result out of Paca —
the finished file or the document as JSON — into an external system.
Everything else about automations (triggers, conditions, graph, runs) is
described in [automation-workflows.md](automation-workflows.md); this page
covers the document slice only.

## Core model

- **Form** — project-scoped, editable while `draft`: a name, an output format,
  a field list, validation rules and (for Word/Excel) the uploaded template.
  A field carries `key`, `label`, `type` (`text`/`number`/`date`/`bool`),
  `hint` (the native hint the extraction model reads), `placeholder`,
  `required`, and optionally a `mask` and a `search` pattern.
- **Mask** — the value's format, written as the value looks: `#` is a digit,
  `@` a Cyrillic letter, `&` a Latin one, everything else is a literal. A mask
  both *finds* and *normalizes*: `@ ### @@ ###` finds `А111АА777` in the text
  and stores `А 111 АА 777`, so the document never carries the run-together
  spelling. Separators in a mask are soft — a scan may drop them, pad them with
  spaces or use a dash instead — while the placeholders are strict. `search` is
  the escape hatch for shapes a mask cannot express (a case number, an amount
  next to a label). A field that a mask or pattern resolves needs no model.
- **Form version** — an immutable snapshot created by publishing. Automations
  pin a version, or leave it out and the newest published version is resolved
  when the block runs; a draft is never used, which is why the builder lists
  published forms only.
- **Document** — one scan processed against a version: extracted `values`,
  issues, per-field `evidence` and `confidence`, the recognised scan text
  (`source_text`, stored once at parse time so a check never pays for OCR
  again) and the status (`parsed` → `review_required` → `approved` → `filled`,
  plus `disputed` after a check found disagreements and `failed`).

Output formats: `docx`, `xlsx`, `json`. Word and Excel are filled in place —
`{{field}}` tokens become text and the rest of the archive (styles, tables,
headers, footers, sheets) stays byte-identical. JSON needs no template: one
object is built in the form's field order, with numbers and booleans typed.
Unknown `{{tokens}}` are left untouched on purpose, so a typo stays visible
instead of silently blanking a value.

## The blocks

The parse, fill and verify blocks take the same config:

```json
{ "target": "<optional task>", "docauto": { "form_id": "…", "version_id": "…", "document_id": "…" } }
```

The parse block accepts one more key, `strategy`, and ignores it on the fill
block:

| `strategy` | What runs |
| --- | --- |
| `auto` (default, also when absent) | masks and `search` patterns first; the model is asked only for the fields still missing, and not at all when none are |
| `rules` | no model call ever; unresolved fields stay empty and are reported as issues |
| `llm` | the model extracts every field, even one a mask would have resolved |

`form_id` is required for parse and fill (a node without one is rejected when
saved). The check block may leave it out — it resolves the form from the
document — and naming one only narrows which documents it accepts. The parse
block:

1. picks the newest attachment on the task the OCR engine can read (PDF or
   image);
2. runs the classic OCR engine, and falls back to the vision model only for
   images — a PDF is never sent to a vision endpoint;
3. fills the fields it can from the OCR text alone — each field's `mask` and
   `search`, with `placeholder` as the token to look for — and records those
   with full confidence and the matched snippet as evidence;
4. under `auto` or `llm`, asks the extraction model for the remaining fields
   (all of them under `llm`), with hints and evidence; under `rules`, or under
   `auto` with nothing left, the model is never called;
5. evaluates the deterministic rules (`required`, `regex`, `range`, `date`,
   `equals_field`, `in`, `sum`); `llm` rules are recorded and reported as
   skipped, never silently passed;
6. stores the document. Blocking issues put it in `review_required` and attach
   `docauto-review.json` — values, issues, evidence — next to the scan, so the
   reviewer works from a file they can compare with, not a hidden state.

The fill block re-validates first (a document approved before its values were
corrected must not be filled with values the rules now reject), then renders
the docx/xlsx template or builds the JSON file and attaches it to the task.

The check block compares the filled file with the scan it was parsed from —
the escalation step. For every field of the form version:

- the value must appear in the recognised scan text (`not_in_source`) — the
  value the reviewer approved may not be what the paper actually says;
- the value must appear in the rendered file (`not_in_document`) — a token
  that never reached the template, or a template that overwrites it;
- an unsubstituted `{{token}}` in the file is a `placeholder_left` — a typo in
  the template stays visible instead of passing as filled;
- a required field with no value is a `missing_value`.

Matching folds whitespace, case and Latin/Cyrillic lookalikes (`А111АА777`
matches `А 111 АА 777`, and a Latin-typed plate matches a Cyrillic scan). A
document parsed before `source_text` was stored skips the scan half and still
gets the file half. Clean → the document returns to `filled`; disagreements →
`disputed`, with the check time in `verified_at`. The check never fails the
run: it always attaches `docauto-verification.json` (values, disagreements and
their severities) and, only when disagreements exist, the generated
`docauto-disagreements.docx` — a «Протокол разногласий» table (field, form
value, problem) plus who checked and when — so the protocol is a file the
reviewer can send on, not a hidden state.

All three blocks report the step as applied once a document exists: a
document in review or disputed is not a failure, and the graph keeps walking
so a review task can follow. The automation only ever sees
`ParseTaskDocument`/`FillTaskDocument`/`VerifyTaskDocument`; OCR, the model,
the comparison and the file formats live behind the docauto service.

## Sending the document on

**Send document** (`docauto_send_document`) takes the result out of Paca. It
resolves the document the same way the other blocks do — the node's pinned
`document_id`, else the newest document the earlier blocks produced on the
task — and puts it on the wire in one of two shapes:

| `source` | What is sent | Default method |
| --- | --- | --- |
| `json` (default) | values, issues, the last check's disagreements and the status | `POST` |
| `filled` | the file the fill block produced (`document.docx` / `.xlsx` / `.json`, with the form's own content type) | `PUT` |

```json
{
  "docauto_send": {
    "source": "json",
    "method": "POST",
    "url": "https://erp.example/api/payments/{{task.custom_field.payment_id}}",
    "headers": { "Authorization": "Bearer …" },
    "body": "",
    "field_name": "",
    "file_name": ""
  }
}
```

- `url`, every header value and `body` are `{{variable}}` templates rendered
  exactly like `call_api`'s: substituted URL values are escaped, header values
  lose their newlines, and `body` interpolates as a JSON string, so a task
  title carrying a quote cannot break the payload.
- Without `body`, a `json` request carries `document_id`, `task_id`,
  `form_version_id`, `status`, `values`, `issues`, `disagreements`,
  `output_file_id` and `verified_at` — empty lists as `[]`, never `null`. A
  body template replaces that payload entirely, for a receiving system that
  wants its own shape ("accepted": true/false plus its own problem list).
- `field_name` turns the request into `multipart/form-data` with the payload as
  one part (`file_name` names it); empty sends the payload as the raw body.
- A non-2xx answer fails the run step with the response body, like `call_api`:
  a document the other system refused must not look delivered. An applied step
  records the source, the document and the status code.
- Idempotency is the receiving system's call: `{{automation.run_id}}` is stable
  per run, so a header or a body field can carry it.

The block sends what the chain produced and does not re-check it. The check
block before it is what turns "problems" into the payload's own
`disagreements` and `status`, which is how the receiving system learns that a
document needs attention. A Yandex Disk destination needs the provider's
two-step upload-href flow and is left to the drive feature; a plain `PUT` or
`POST` covers S3 presigned URLs, WebDAV and customer APIs today.

### Template variables from the document blocks

After any document block runs, the nodes that follow can template
`{{docauto.*}}`: `document_id`, `status`, `issue_count`, `issues` (a
`field: message; …` line), `disagreement_count`, `disagreements`
(`label: message [value]`), `output_file_id`, `source_file_id`, and every
field as `docauto.field.<key>`. `automation.run_id` and
`task.custom_field.<key>` are always available — the latter is how an outside
system's own id travels from the task into a request. These values live in the
run's saved walk context, so they survive a `wait` or an agent wait in the
middle of a graph.

### Branching on the document result

A condition node offers three document-scoped fields next to the task and
sprint ones:

| Field | Compares |
| --- | --- |
| `docauto_status` | the document's status: `parsed`, `review_required`, `approved`, `filled`, `failed` or `disputed` |
| `docauto_issue_count` | how many issues the parse found |
| `docauto_disagreement_count` | how many disagreements the check recorded |

They read the values the run's document blocks published (the `{{docauto.*}}`
variables above). When the walk has not produced a document of its own, the
task's newest document is used, so a document filled by hand or by an earlier
automation still branches correctly. A run with no document behind it at all
only satisfies `is_empty` — "no document" never reads as "clean". Like a
sprint-scoped field, a document-scoped one ignores the leaf's task target.

That makes both business flows expressible as a graph rather than as a
convention:

```json
{
  "branches": [
    { "handle": "ok", "tree": { "field": "docauto_issue_count", "operator": "equals", "value": 0 } },
    { "handle": "problems", "tree": { "field": "docauto_issue_count", "operator": "greater_than", "value": 0 } }
  ]
}
```

The `ok` branch sends the document on (`docauto_send_document` with `source:
"json"`); the `problems` branch comments on the task naming what is wrong —
`{{docauto.issues}}` is already a `field: message; …` line — and tags the
person responsible. A check block's disagreements are the same kind of signal,
counted by `docauto_disagreement_count` and spelled out by
`{{docauto.disagreements}}`.

## Review

Reviewing does not need a re-run of the automation:

- `PATCH …/documents/{id}/values` applies corrections and re-validates; a
  corrected field loses its original confidence, because a human typed it;
- `POST …/documents/{id}/approve` marks the document reviewed — with blocking
  issues it requires an override reason, which is recorded as a warning issue
  together with who approved and when;
- `POST …/documents/{id}/fill` produces the file from the reviewed document.

## API

Under `/api/v1/projects/:projectId/docauto`, gated by the automation keys
(`workflows:read` / `workflows:write`) — a form exists to be run by a block:

```
GET    /forms                       list
POST   /forms                       create a draft (multipart; optional template)
GET    /forms/:formId               get
PATCH  /forms/:formId               edit the draft (multipart; replace/clear template)
POST   /forms/:formId/publish       publish → immutable version

GET    /documents/:documentId               get a parsed document
PATCH  /documents/:documentId/values        correct values, re-validate
POST   /documents/:documentId/approve       approve (override reason when blocking)
POST   /documents/:documentId/fill          fill from the reviewed document
POST   /documents/:documentId/verify        check the filled file against the scan
```

Forms are authored in **Project settings → Documents**
(`/projects/{id}/settings#documents`), gated by the same automation keys: a
native, template-first editor for the name, the output format (fixed once the
form exists), the uploaded template, the field rows with their masks and search
patterns, and the validation rules. Saving keeps a draft; publishing creates the
version and reports which `{{placeholders}}` the template is missing, so a typo
is caught before a block runs. The automation node panel lists published forms,
links to that tab when there are none, and carries the `strategy` switch for the
parse block and the optional form for the check block ("any form" is the
default there). Typical error codes: `DOCAUTO_NOT_PUBLISHED`,
`DOCAUTO_TEMPLATE_MISSING`, `DOCAUTO_BLOCKING_ISSUES`,
`DOCAUTO_OVERRIDE_REASON_REQUIRED`, `DOCAUTO_PROVIDER_NOT_CONFIGURED`,
`DOCAUTO_NOT_FILLED` (a check of a document that has no filled file yet, 409).

## Superadmin block registry

Which built-in blocks the automation builder offers instance-wide is a
superadmin setting, not a per-project one:

- Storage is `automation_block_settings` (migration `000112_docauto.sql`).
  **A missing row means enabled** — the switch exists to take a block away, not
  to configure every block that ships.
- Every built-in block is toggleable — all 18 triggers, both conditions
  (`condition`, `jev_condition`) and all 15 actions, including the four
  docauto blocks and the drive block — and the page groups them the way the
  builder's palette does: **Triggers**, **Conditions**, **Actions**.
  Plugin-contributed actions are governed by the plugin's own enable/disable
  switch.
- Routes: `GET /api/v1/admin/automation-blocks` and
  `PUT /api/v1/admin/automation-blocks/{blockType}`, gated by
  `settings.blocks:write` on the `settings` platform root. SUPER_ADMIN holds
  `"*"`; ADMIN does not get this key (it has `settings:write`), so only the
  superadmin can flip blocks. The web entry is **Admin → Settings → Automation
  blocks**.
- Disabling rejects creating or editing a node of that block
  (`AUTOMATION_BLOCK_DISABLED`, 409), whatever its kind — a disabled trigger
  cannot be added to a new graph either. Existing automations keep running — the
  worker does not consult the registry — so switching a block off stops new use
  without breaking graphs already built. A registry read failure reads as
  enabled: the switch is an administrative preference and must not make the
  builder read-only.

## Configuration

The blocks are driven by `DOCAUTO_*` environment variables; form management
works without them and the blocks then fail with
`DOCAUTO_PROVIDER_NOT_CONFIGURED`:

| Variable | Purpose |
| --- | --- |
| `DOCAUTO_OCR_ENDPOINT`, `DOCAUTO_OCR_API_KEY`, `DOCAUTO_OCR_FOLDER_ID`, `DOCAUTO_OCR_MODEL`, `DOCAUTO_OCR_TIMEOUT` | classic OCR engine (Yandex Vision today) |
| `DOCAUTO_LLM_BASE_URL`, `DOCAUTO_LLM_API_KEY`, `DOCAUTO_LLM_MODEL`, `DOCAUTO_LLM_TIMEOUT` | OpenAI-compatible endpoint for field extraction (and the vision fallback) |
| `DOCAUTO_VISION_MODEL`, `DOCAUTO_VISION_TIMEOUT` | vision model used to transcribe an image the OCR engine could not read |

Without an extractor the parse block fails with
`DOCAUTO_PROVIDER_NOT_CONFIGURED` instead of guessing; OCR and vision are
optional per provider and escalate to the fallback only when the classic
engine returns nothing usable.