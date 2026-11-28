# Document Automation

Two automation blocks turn a scanned document into a filled file:
**Parse scan into a form** (`docauto_parse_scan`) reads a scan and extracts
validated field values, **Fill document form** (`docauto_fill_form`) renders
those values into the form's Word/Excel template or writes them out as JSON.
Everything else about automations (triggers, conditions, graph, runs) is
described in [automation-workflows.md](automation-workflows.md); this page
covers the document slice only.

## Core model

- **Form** — project-scoped, editable while `draft`: a name, an output format,
  a field list, validation rules and (for Word/Excel) the uploaded template.
  A field carries `key`, `label`, `type` (`text`/`number`/`date`/`bool`),
  `hint` (the native hint the extraction model reads), `placeholder` and
  `required`.
- **Form version** — an immutable snapshot created by publishing. Automations
  pin a version, or leave it out and the newest published version is resolved
  when the block runs; a draft is never used, which is why the builder lists
  published forms only.
- **Document** — one scan processed against a version: extracted `values`,
  issues, per-field `evidence` and `confidence`, and a status
  (`parsed` → `review_required` → `approved` → `filled`, plus `failed`).

Output formats: `docx`, `xlsx`, `json`. Word and Excel are filled in place —
`{{field}}` tokens become text and the rest of the archive (styles, tables,
headers, footers, sheets) stays byte-identical. JSON needs no template: one
object is built in the form's field order, with numbers and booleans typed.
Unknown `{{tokens}}` are left untouched on purpose, so a typo stays visible
instead of silently blanking a value.

## The two blocks

Both blocks take the same config:

```json
{ "target": "<optional task>", "docauto": { "form_id": "…", "version_id": "…", "document_id": "…" } }
```

`form_id` is required (a node without one is rejected when saved). The parse
block:

1. picks the newest attachment on the task the OCR engine can read (PDF or
   image);
2. runs the classic OCR engine, and falls back to the vision model only for
   images — a PDF is never sent to a vision endpoint;
3. has the extraction model fill the form's fields, with hints and evidence;
4. evaluates the deterministic rules (`required`, `regex`, `range`, `date`,
   `equals_field`, `in`, `sum`); `llm` rules are recorded and reported as
   skipped, never silently passed;
5. stores the document. Blocking issues put it in `review_required` and attach
   `docauto-review.json` — values, issues, evidence — next to the scan, so the
   reviewer works from a file they can compare with, not a hidden state.

The fill block re-validates first (a document approved before its values were
corrected must not be filled with values the rules now reject), then renders
the docx/xlsx template or builds the JSON file and attaches it to the task.

Both blocks report the step as applied once a document exists: a document in
review is not a failure, and the graph keeps walking so a review task can
follow. The automation only ever sees `ParseTaskDocument`/`FillTaskDocument`;
OCR, the model and the file formats live behind the docauto service.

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
```

The web app picks forms in the automation node panel; form management is the
API today. Typical error codes: `DOCAUTO_NOT_PUBLISHED`,
`DOCAUTO_TEMPLATE_MISSING`, `DOCAUTO_BLOCKING_ISSUES`,
`DOCAUTO_OVERRIDE_REASON_REQUIRED`, `DOCAUTO_PROVIDER_NOT_CONFIGURED`.

## Superadmin block registry

Which built-in blocks the automation builder offers instance-wide is a
superadmin setting, not a per-project one:

- Storage is `automation_block_settings` (migration `000112_docauto.sql`).
  **A missing row means enabled** — the switch exists to take a block away, not
  to configure every block that ships.
- Every built-in action type is toggleable (12 today, including both docauto
  blocks); plugin-contributed actions are governed by the plugin's own
  enable/disable switch.
- Routes: `GET /api/v1/admin/automation-blocks` and
  `PUT /api/v1/admin/automation-blocks/{blockType}`, gated by
  `settings.blocks:write` on the `settings` platform root. SUPER_ADMIN holds
  `"*"`; ADMIN does not get this key (it has `settings:write`), so only the
  superadmin can flip blocks. The web entry is **Admin → Settings → Automation
  blocks**.
- Disabling rejects creating or editing a node of that block
  (`AUTOMATION_BLOCK_DISABLED`, 409). Existing automations keep running — the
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