# Document Automation

Three automation blocks turn a scanned document into a filled, checked file:
**Parse scan into a form** (`docauto_parse_scan`) reads a scan and extracts
validated field values, **Fill document form** (`docauto_fill_form`) renders
those values into the form's Word/Excel template or writes them out as JSON,
and **Verify filled document** (`docauto_verify_document`) compares the filled
file with the scan it came from and reports every disagreement. A fourth,
**Send document** (`docauto_send_document`), takes the result out of Interstorm PRO —
the finished file or the document as JSON — into an external system.
Everything else about automations (triggers, conditions, graph, runs) is
described in [automation-workflows.md](automation-workflows.md); this page
covers the document slice only.

## Core model

- **Form** — project-scoped, editable while `draft`: a name, an output format,
  a field list, validation rules and (for Word/Excel) the uploaded template.
  A field carries `key`, `label`, `type` (`text`/`number`/`date`/`bool`),
  `hint` (the native hint the extraction model reads), `placeholder`,
  `required`, and optionally a `mask` and a `search` pattern. Once the template
  is marked up (see below) a field also carries the `path` it fills in a JSON
  template and the `repeat` group it belongs to; the form keeps
  `coverage_threshold` (the fill percentage that lets a document through,
  default 100) and `source_file_id` — the original upload, kept so the markup can
  be reset without asking for the file again. A field's `anchor` (a label plus a
  direction and a distance) is stored for text fields that have neither mask nor
  search; extraction by anchor is not implemented yet.
- **Repeat group** — a named block whose row is repeated once per record: a
  `<w:tr>` in Word, a row in Excel, an element of an array in a JSON template.
  The form lists them in `repeats`; the markup marks the row with
  `{{#group}}`/`{{/group}}` markers, and a field names its group so the filler
  knows which record it belongs to.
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
headers, footers, sheets) stays byte-identical. JSON keeps the structure the
user uploaded: the output repeats its keys, their order, the nesting and the
arrays, with each field's value written at its `path` and each repeat group
rendered as one array element per record. A JSON form without an uploaded
structure (the older behaviour, still supported) produces one flat object in
field order, with numbers and booleans typed. Unknown `{{tokens}}` are left
untouched on purpose, so a typo stays visible instead of silently blanking a
value.

## Marking a template up (Studio)

A template is a file; what a form needs to know is *which paragraph or cell*
each field lands in. That mapping is the markup, and it is made on the template
itself in **Studio** — `/projects/{id}/settings/forms/{formId}`, reachable from
the form editor and from the forms list — under the same `workflows:write` key.

- **Document map.** The API renders the template to PDF (the existing
  `service/preview` pipeline), reads the words and their boxes with
  `ledongthuc/pdf`, and walks the OOXML body: paragraphs (including paragraphs
  inside tables) and sheet cells, each with a stable id (`p:12`,
  `tbl:3/r:2/c:1/p:0`, `Sheet1!B7`). Block text is aligned against the run of
  words on the page; an aligned block gets a rectangle, an unaligned one gets
  none.
- **Two modes, one editor.** The canvas draws the PDF through pdf.js and lays
  the server's text over it, so a click lands on a block and a selection is
  expressed as rune offsets into that block's text — the offsets the token
  endpoints take. A block the alignment could not place is still editable in the
  structural tree next to the canvas, which lists paragraphs and cells in body
  order. The editor falls back to the tree by itself when the preview cannot be
  produced at all.
- **Inserting a token.** `POST …/markup/token` splits the run a paragraph
  consists of into "before / token / after", copying `rPr` to both halves, and
  leaves the rest of the zip byte-identical. In Excel the token is written into
  the cell's string; a cell holding a formula is refused rather than overwritten.
- **Nothing is hidden.** `GET …/markup` reports the tokens the template already
  contains, so a file that was marked up by hand — or by an older version of the
  product — opens with its fields already placed. Reset restores the template
  from the original upload (`source_file_id`); rebind moves a token to another
  block; deleting a token takes the placeholder out of the file again.
- **Mask from a sample.** The field panel derives a mask from a value copied off
  the document (`А 111 АА 777` → `@ ### @@ ###`) and shows what the sample
  normalizes to before the mask is saved. There are no mask presets.
- **The template can mark itself up.** `POST …/markup/suggest` reads the form
  and the template and returns the places it is sure about, without writing
  anything; `POST …/markup/suggest/apply` writes the accepted ones in a single
  pass. The rules are deterministic — no model, no configuration: a field's mask
  or search pattern that occurs exactly once (`Номер: (\d+)`), a label the file
  prints followed by a separator and a blank (`Дата: 00.00.0000`) or a value
  (`ИНН: 7707001501`), a table heading whose cell below is still free, and, for
  a date field with nothing else to go on, a date shape that occurs once in the
  whole document. Ambiguity ends the guess rather than starting one: two
  identical places name neither, and a label used twice is left to the person.
  Matches are made on a compact view of the text (case-, space- and
  punctuation-free, `ё`→`е`), so `Грузополучатель` finds `ГРУЗОПОЛУЧАТЕЛЬ:`,
  while the word-boundary check runs on the real text so it does not find
  `Номер` inside `Номерной`.
  Studio shows the result as a preview with the matched snippet and the reason
  next to each field, everything preselected; unchecking is the only editing, and
  applying is one write. A field that belongs to a repeat group brings its row
  along — applying it marks the row as repeating too — and a JSON form gets
  `path` suggestions instead of block offsets, matched by the field's key or
  label against the template's leaves. Already-placed fields are reported as
  placed, not offered again, so a second run adds nothing.
  The header actions wait for the document map to finish loading: reading it
  means rendering the template, and a write committed against a map that is
  still on its way would be reported back stale.
- **JSON forms.** The uploaded JSON is kept as an ordered structure and shown as
  a tree next to the field list: clicking a leaf binds the active field to that
  path. Paths may cross arrays (`items[].price`); an array path is a repeat
  group.
- **Publishing is where markup becomes binding.** A draft is refused unless every
  field has a place — a token for Word/Excel, a path for JSON — and every
  repeat group's row carries its markers and holds only its own fields. The
  diagnostic list of field keys the template has no token for
  (`missing_template_tokens`) is kept for older forms.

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

**Send document** (`docauto_send_document`) takes the result out of Interstorm PRO. It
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
    "headers": { "Authorization": "secret:6f0c…" },
    "body": "",
    "field_name": "",
    "file_name": "",
    "idempotency_key": "{{task.custom_field.order_no}}",
    "save_response": false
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
- A non-2xx answer fails the run step. The step says the status code and points at
  the call journal, it does not quote the callee's body: that copy is readable only
  under `connections:read`. A document the other system refused must still not look
  delivered, and the answer is kept in the journal row for whoever debugs it.
- Repeats are stopped by the ledger, not by the receiving system: `idempotency_key`
  declares the business case, and a redelivery of the same one never sends twice.
  `save_response` decides whether a successful answer is kept. See
  [outbound calls](outbound-calls.md) — both outbound blocks share that path, its
  validation and its retention.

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

GET    /forms/:formId/markup              document map: blocks, tokens, fields, preview
GET    /forms/:formId/markup/preview      the template rendered to PDF
POST   /forms/:formId/markup/token        {field_key, block_id, offset, length}
DELETE /forms/:formId/markup/token        ?field_key= — take the placeholder out
POST   /forms/:formId/markup/rebind       move an existing token to another block
POST   /forms/:formId/markup/repeat       mark a table row (or a sheet row) as a repeat
DELETE /forms/:formId/markup/repeat       ?group= — unmark it
POST   /forms/:formId/markup/json         {field_key, path} — bind to a JSON template path
POST   /forms/:formId/markup/suggest      what the template gives away by itself (read-only)
POST   /forms/:formId/markup/suggest/apply {field_keys} — write the accepted guesses in one pass
POST   /forms/:formId/markup/reset        restore the template from the original upload

GET    /documents/:documentId               get a parsed document
PATCH  /documents/:documentId/values        correct values, re-validate
POST   /documents/:documentId/approve       approve (override reason when blocking)
POST   /documents/:documentId/fill          fill from the reviewed document
POST   /documents/:documentId/verify        check the filled file against the scan
```

Forms are authored in **Project settings → Documents**
(`/projects/{id}/settings#documents`), gated by the same automation keys: a
native, template-first editor for the name, the output format (fixed once the
form exists), the uploaded template (a docx/xlsx file or, for a JSON form, the
JSON structure), the field rows with their masks and search patterns, and the
validation rules. Saving keeps a draft; publishing creates the version and
refuses a draft whose markup is incomplete, naming the fields that have no token
or no path. **Mark template** in that dialog saves the draft and opens Studio —
a form has to be stored before its file can be marked up — and the forms list
links to the same page by name rather than by icon. In Studio the
**Automatically** button runs the suggestions over the template, lists them for
confirmation and writes the accepted ones in one request; the rest is placed by
hand. The automation node panel lists published forms, links to that tab
when there are none, and carries the `strategy` switch for the parse block and
the optional form for the check block ("any form" is the default there).
Typical error codes: `DOCAUTO_NOT_PUBLISHED`, `DOCAUTO_TEMPLATE_MISSING`,
`DOCAUTO_TEMPLATE_NOT_MARKED` (publish refused), `DOCAUTO_BLOCKING_ISSUES`,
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

## Providers and degradation

Reading a document is two independent layers, and they are configured in
different places:

| Layer | What it does | Where it is set |
| --- | --- | --- |
| **Recognition** — a scan becomes text | document worker (Tesseract) → classic OCR → vision model. A `.docx`, `.xlsx`, `.csv` or `.txt` carries its own text and skips the layer entirely | **Admin → Settings → Documents**, one source per tier, falling back to `DOC_WORKER_URL`, `DOCAUTO_OCR_*`, `DOCAUTO_VISION_MODEL` |
| **Extraction** — text becomes field values | masks and patterns first, then the model for whatever is left | **Admin → Settings → Documents**, falling back to `DOCAUTO_LLM_*` |

**The extraction provider is a stored setting.** `docauto_provider_settings`
(migration `000123_docauto_provider_settings.sql`) holds one row: `extract_source`
of `env`, `meetings` or `own`, the base URL and model for `own`, and the key as
ciphertext (`internal/platform/secret`, the same encryptor the agent keys use). The
API never returns the key — the form sees `has_api_key` and can clear it.

- Resolution order per run: **the stored row → `DOCAUTO_LLM_*` → nothing**. The row
  ships as `env`, so an installation that never opens the tab behaves exactly as it
  did before this setting existed.
- `env` uses the deployment variables; `meetings` borrows the model from
  **Admin → Settings → Meeting providers** (`EffectiveLLM`); `own` is the block's
  own OpenAI-compatible endpoint. Nothing fails over between them — the admin
  chooses, because a run that silently costs money at someone else's rate is worse
  than a run that says which provider it used.
- `internal/service/docauto/providers.go` resolves it once per automation run; the
  step that cannot read the row at all fails rather than running on a model nobody
  chose.

**What a missing provider does.** The rule is that a step degrades only where there
is something to degrade to:

| Situation | Result |
| --- | --- |
| No model, strategy `auto` (the default) | masks and patterns still fill what they reach; the rest gets `""` with confidence `-1` and the step **completes with a warning** (`extraction_provider_missing`) |
| No model, strategy explicitly `llm` | the step fails with `DOCAUTO_PROVIDER_NOT_CONFIGURED` — the node asked for something this instance cannot do, and a silent downgrade would hide it from the author |
| Strategy `rules` | never calls a model, so no warning either: an uncovered field is the author's choice, and the required-rule check reports it |
| A recognition tier switched `off` | not dialed; if nothing else reads the scan it is named in the failure |
| A recognition tier on but unreachable | the step goes on to the next tier and carries a `tier_unavailable` warning |
| No text at all (a scan, every recognition tier off) | the step fails, naming the tiers that are off and the file types that need none of them |

Warnings ride in `automation_run_steps.output_snapshot.warnings` as
`{code, message}` — deliberately **not** in `doc.Issues`, because any issue puts the
document up for review and a rules-only run is not a document that needs a person.
The code is what the client translates; the message is the fallback. The run-history
panel renders both the warning bullets under a completed step and the error text
under a failed one, which is what makes a degraded run visible without opening logs.

Routes: `GET`/`PUT /api/v1/admin/settings/docauto-providers`,
`POST …/docauto-providers/test` (one short completion, the same probe the meeting
settings use) and `POST …/docauto-providers/recognition-test` (one tier asked about a
picture the API drew itself), all gated by `settings.llm:write` — the LLM catalog's
tier, since this is a model endpoint that spends the company's money.

**The recognition tiers are stored settings as well.** The same row carries one
source per tier — `env`, `own` or `off`, plus `extraction` for vision, which reuses
the extraction provider's endpoint and key and changes only the model — with its own
URL or endpoint, folder, model, timeout in seconds and sealed key. Resolution is per
tier and strictly `stored row → environment → absent`: nothing fails over between
tiers, and `off` leaves the chain rather than being tried and excused. A key is
written once and never returned; the form sees `*_api_key_set` and clears it by
sending an empty string. Three numbers sit beside them — `min_avg_confidence`,
`max_low_confidence_share`, `min_word_count` — and they are what
[the quality gate](#reading-the-same-scan-twice) measures a reading against.

## Configuration

The variables below are the fallback. Both the reading tiers and the extraction
model are chosen on Admin → Settings → Documents
([Providers and degradation](#providers-and-degradation)); form management works
with none of them set:

| Variable | Purpose |
| --- | --- |
| `DOCAUTO_OCR_ENDPOINT`, `DOCAUTO_OCR_API_KEY`, `DOCAUTO_OCR_FOLDER_ID`, `DOCAUTO_OCR_MODEL`, `DOCAUTO_OCR_TIMEOUT` | classic OCR engine (Yandex Vision today) |
| `DOCAUTO_LLM_BASE_URL`, `DOCAUTO_LLM_API_KEY`, `DOCAUTO_LLM_MODEL`, `DOCAUTO_LLM_TIMEOUT` | OpenAI-compatible endpoint for field extraction (and the vision fallback); used as-is only while the stored source is `env` |
| `DOCAUTO_VISION_MODEL`, `DOCAUTO_VISION_TIMEOUT` | vision model used to transcribe an image the OCR engine could not read |

Without an extractor the parse block does not fail on the spot: it fills what
the masks and patterns reach and completes with a warning, as
[above](#providers-and-degradation). It only fails with
`DOCAUTO_PROVIDER_NOT_CONFIGURED` when the node names the `llm` strategy
explicitly, or when there is no text to read at all. Each reading tier is optional
and can be switched off from the panel; the chain steps past a tier that returns
nothing usable, and reads the paper once more when a returning answer misses the
quality thresholds or the form misses its coverage threshold
([below](#reading-the-same-scan-twice)).

### The cheap first pass: `services/doc-worker`

Reading a clean scan does not need a paid engine. A separate Python service does
the first pass with Tesseract and answers with the same word-and-box contract the
API's recogniser speaks, so nothing downstream changes:

| Variable | Purpose |
| --- | --- |
| `DOC_WORKER_URL` | base URL of the worker (`http://doc-worker:8080` in compose). Empty skips it entirely and the API starts at the paid engine |
| `DOC_WORKER_TOKEN` | bearer token the API presents; the worker rejects a request without it when set |
| `DOC_WORKER_TIMEOUT` | request timeout for one document, default `180s` |

The service exposes `POST /ocr` (Pillow/numpy deskew, denoise and contrast, then
Tesseract via `pytesseract`), `POST /pdf-text` (words and boxes from a digital
PDF through `pdfminer.six`, no OCR at all) and `GET /health`, and carries the
page number on every word so a document map can be built from it. Compose files
(dev, prod, e2e) and the Helm chart ship it behind `docWorker.enabled`; the
worker's own README lists its `DOC_WORKER_OCR_LANG`, `DOC_WORKER_PSM` and
`DOC_WORKER_MAX_BYTES` knobs — those are read once when the Python module is
imported, so changing one means restarting the container, and they are deliberately
not part of the settings page.

Upstream publishes no image for it, so the production compose service stays behind
the `doc-worker` profile and the install scripts decide whether to turn it on:
`scripts/install.sh` and `scripts/upgrade.sh` resolve
`${INTERSTORM_DOC_WORKER_IMAGE:-${INTERSTORM_IMAGE_PREFIX}-doc-worker:${IMAGE_TAG}}`, check the
host can obtain it, and only then write the profile, the URL and a generated token
into `.env`. A fork gets the image from its own
[`.github/workflows/fork-images.yml`](../../.github/workflows/fork-images.yml) run,
which builds it as the sixth image; `scripts/build-images.sh doc-worker` builds it on
the host. See [Deployment → Document worker](../deployment/README.md#document-worker-the-local-reading-tier).
The container's life cycle belongs to compose either way: the settings page reports
which source each tier follows and offers a probe that asks the worker `GET /health`,
but it never starts or stops anything.

The order is fixed: the worker is tried first, and an error or an empty result falls
through to the existing chain (classic OCR, then the vision model). What happens after
a tier answers is in [Reading the same scan twice](#reading-the-same-scan-twice).
Extracting values by anchor is still designed but not built; it belongs to the
automation nodes and will be worked out separately before it is implemented.

### Reading the same scan twice

Two gates, looking at two different things.

**The quality gate runs before the model is asked.** The reading a tier returned is
measured from its own words: their number, their mean confidence, and the share of
them scoring under `0.5`. A reading that misses any of the three thresholds on the
settings row is not accepted, and the step dials the next switched-on tier instead of
stopping. A threshold of `0` switches its own check off, and a tier that reports no
per-word confidence — the classic OCR engine answers `-1`, a vision model returns
prose without scores — measures as unknown rather than bad, so it never buys a second
opinion it cannot be compared with. An installation that never opened the panel has no
thresholds of its own and stops at the first tier that spoke.

**The coverage gate runs after the extraction.** Reaching the fields is not the same as
reading the paper: a scan can score well by every number an engine reports and still be
the wrong sheet, and the fields that stayed empty are the measurement that says so. When
the share of the version's single (non-repeating) fields filled falls below that form's
`coverage_threshold`, the step re-reads with the next tier and extracts again, keeping
whichever answer filled more fields. An answer is its text and its values together, so a
repeat that filled fewer is thrown away with its text — a reviewer never sees values
that are not in the source text printed beside them.

**One step spends one repeat, not one per gate.** A scan already pushed one tier further
by the quality gate has used its second read, and a third engine on one page is how an
unreadable scan ends up costing three calls to say the same thing. Rules-only strategies
leave uncovered fields empty on purpose, and a run with no extraction model would get the
same blanks back from a better scan — neither enters the coverage branch.

Nothing is rolled back and no document is failed for being read twice: the run keeps the
best answer it has and says so. The step carries a `recognition_escalated` warning
naming which tier read what and why, and the run history renders it under the completed
block beside the `tier_unavailable` ones. Both codes ride the existing
`output_snapshot.warnings` channel, translated client-side.

A chat upload is read by `internal/service/attachment` instead, which keeps its own
environment-configured doc-worker and vision clients: the panel's tiers govern the
automation blocks, not the prompt-side extractor. That is a visible limit rather than an
oversight — the upload path runs inside one request, has a fifteen-second budget and no
form in front of it, so there is no threshold or field count for it to escalate on.