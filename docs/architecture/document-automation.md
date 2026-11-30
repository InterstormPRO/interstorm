# Document Automation

Three automation blocks turn a scanned document into a filled, checked file:
**Parse scan into a form** (`docauto_parse_scan`) reads a scan and extracts
validated field values, **Fill document form** (`docauto_fill_form`) renders
those values into the form's Word/Excel template or writes them out as JSON,
and **Verify filled document** (`docauto_verify_document`) compares the filled
file with the scan it came from and reports every disagreement.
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

All three blocks take the same config:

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
  (`condition`, `jev_condition`) and all 13 actions, including the three
  docauto blocks — and the page groups them the way the builder's palette
  does: **Triggers**, **Conditions**, **Actions**. Plugin-contributed actions
  are governed by the plugin's own enable/disable switch.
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