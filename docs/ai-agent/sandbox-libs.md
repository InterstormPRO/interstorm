# Sandbox Python Libraries

The agent sandbox image (`services/agent-server/Dockerfile`) ships a fixed set of Python libraries, so that a Code Interpreter answer — a chart, a spreadsheet edit, a PDF read — starts from `import` rather than from `pip install`. This document is the list, what it costs, and the policy for changing it.

The same image backs both container kinds a turn can run in: the disposable per-conversation sandbox and a persistent [environment](environment-management.md). Everything below is present in both.

## Table of Contents

- [What ships](#what-ships)
- [Where the list lives](#where-the-list-lives)
- [How it is installed](#how-it-is-installed)
- [Measured cost](#measured-cost)
- [Where the person's own files are](#where-the-persons-own-files-are)
- [How the agent learns about it](#how-the-agent-learns-about-it)
- [Runtime installs](#runtime-installs)
- [Deliberately absent](#deliberately-absent)
- [Adding a library](#adding-a-library)

---

## What ships

Fourteen top-level pins, chosen for what a chat-with-code conversation actually produces: a chart, a table, an office document, a slide deck, a PDF, an image, a web page, a quick text transform.

| Import | Distribution | Pin | Why |
|---|---|---|---|
| `matplotlib` | matplotlib | 3.9.2 | charts, always to a file (`Agg` backend) |
| `numpy` | numpy | 1.26.4 | the array layer pandas and matplotlib both sit on |
| `pandas` | pandas | 2.2.3 | reading, joining, aggregating tabular data |
| `openpyxl` | openpyxl | 3.1.5 | read/edit `.xlsx` without losing formatting |
| `docx` | python-docx | 1.1.2 | read/write Word documents |
| `pptx` | python-pptx | 1.0.2 | read/write PowerPoint decks |
| `pdfminer` | pdfminer.six | 20240706 | PDF text extraction |
| `reportlab` | reportlab | 4.2.5 | write a PDF from scratch (tables, paragraphs, images) |
| `PIL` | Pillow | 10.4.0 | crop, resize, convert, thumbnail images |
| `requests` | requests | 2.32.3 | fetch a page or an API |
| `bs4` | beautifulsoup4 | 4.12.3 | parse what `requests` fetched |
| `tabulate` | tabulate | 0.9.0 | plain-text tables for the answer itself |
| `yaml` | PyYAML | 6.0.2 | config/YAML parsing |
| `jinja2` | Jinja2 | 3.1.4 | templated text/report generation |

The pins are the top level only: pip resolves their transitive dependencies (`soupsieve`, `contourpy`, `fonttools`, …). Those float within the ranges the pins allow, so a later rebuild may bring a newer version — that is intentional, it is how transitive security fixes arrive without touching this list. If a transitive ever needs to be held back, add it to `requirements.txt` explicitly with a comment saying why. `pillow` was such a transitive until the sandbox gained first-class image work: it is now pinned because the agent is expected to `import PIL` itself, not just through matplotlib.

### Formats a turn can produce

The library set defines exactly which deliverables a conversation can generate. Anything outside this table either needs a runtime install or belongs to a different feature (the document-automation studio builds from templates, it is not this skill).

| Deliverable | Written by | Notes |
|---|---|---|
| `.docx` | `docx` | text, tables, embedded PNG charts |
| `.xlsx` | `openpyxl`, `pandas` | formatting, frozen headers |
| `.pptx` | `pptx` | slides with titles, pictures, speaker notes |
| `.pdf` | `reportlab` | platypus flowables; register a Unicode TTF for non-Latin text |
| `.png`, `.jpg` | `matplotlib`, `PIL` | charts, cropped/resized photos, thumbnails |
| `.csv`, `.json`, `.md`, `.txt` | `pandas`, stdlib | data and text exports |
| `.html` | hand-written | self-contained, rendered in a sandboxed iframe |

Legacy binary formats (`.doc`, `.xls`, `.ppt`) are not producible: no shipped library writes them.

### From file to task

A file a turn leaves in its workspace is attached to the conversation by the runner, and — when the conversation was started from a task — the same file row is linked to that task through the attachments service (see [chat-agent.md](chat-agent.md)'s artifacts section). The artifact-builder skill states this so the model names the file instead of pasting it.

## Where the list lives

`services/agent-server/requirements.txt`, next to the Dockerfile that installs it.

Not `services/agent-runner/data/requirements.txt`, which is where one would first expect an agent-runner asset to live: the image is built with `services/agent-server` as its build context (compose, `cd.yml`, `agent-runner-pr-ci.yml`, `e2e-tests.yml` and the local-development docs all do this), so a `COPY` cannot reach outside that directory. Widening the context to the repo root would ship the whole checkout — including every `node_modules` — to the Docker daemon on every build, which is a much worse trade than one file living in the image's own directory. The Dockerfile's comment on the layer says the same thing, so nobody "fixes" the location back.

## How it is installed

One layer, straight after the apt layer that provides `python3-pip`:

```dockerfile
COPY requirements.txt /tmp/interstorm-requirements.txt
RUN PIP_BREAK_SYSTEM_PACKAGES=1 pip3 install --no-cache-dir -r /tmp/interstorm-requirements.txt \
    && rm -f /tmp/interstorm-requirements.txt \
    && python3 -c "import matplotlib, pandas, openpyxl, docx, pptx, pdfminer, reportlab, PIL, requests; print('sandbox python libraries ok')"
```

Three details worth keeping:

- **`PIP_BREAK_SYSTEM_PACKAGES=1`, not `--break-system-packages`.** Debian 12 and Ubuntu 24.04 mark the system Python as externally managed (PEP 668) and refuse a system-wide install without one of the two. The env var is the portable spelling: older pip — which does not need the escape hatch — ignores it, whereas an unknown *flag* would make it error out.
- **A single `RUN`.** Download and install share one layer, so the wheels never appear in an intermediate layer permanently. `--no-cache-dir` keeps pip's own cache out of it too, and the requirements file is deleted in the same step.
- **The import smoke check.** It names the heaviest and most failure-prone packages (the compiled/C-extension ones plus the writers), so a broken install fails the image build, not the first conversation that tries to draw a chart. It can only check what it names; the drift test below covers the full list from the Go side.

Python here is Debian bookworm's `3.11.2`. Every pin ships a `cp311` manylinux wheel, so nothing is compiled from source — `build-essential` in the image is there for the agent, not for pip.

## Measured cost

Measured on the pinned base image, before and after adding this layer, with `docker build` + `docker image inspect --format '{{.Size}}'` — the same method the apt layer above it was measured with:

| Stage | Size |
|---|---|
| `ghcr.io/aaif-goose/goose@sha256:90ed80a6…` (base alone) | 122 MB |
| + apt/tools layer | 246 MB |
| + this layer | 343 MB |
| **this layer, on the wire** | **+97 MB** |
| this layer, unpacked (`docker history`: 325 MB; `dist-packages` 310 MB) | +325 MB |

**Budget: +150 MB on the wire for this layer.** The list uses 97 MB of it, which leaves room for roughly another medium library (≈40 MB) before the budget, not the image, is the thing to argue with. Re-measure before adding; several individually small-looking packages add up faster than they look.

Startup is unaffected in practice, because layer size only matters for the first pull onto a host, not for starting a container from an image already there:

- container start (`docker run --rm <img> python3 -c pass`, 5 runs each): 1.27–1.53 s before, 1.39–1.49 s after — inside the noise, well within the +10% the acceptance criteria ask for;
- a cold interpreter importing `matplotlib, pandas, openpyxl, docx` costs ≈1.0 s, which is a per-process cost the agent pays only if it actually imports them;
- `goose --version` still reports `1.50.1`: the layer sits above the base and changes neither its entrypoint nor its command.

Acceptance checks, reproduced in a container built from this image (`ENTRYPOINT` is `goose`, hence `--entrypoint`):

```bash
docker run --rm --entrypoint python3 <img> -c "import matplotlib, pandas, openpyxl, docx; print('ok')"
# ok

docker run --rm --entrypoint python3 -v "$PWD":/work -w /work <img> -c "
import matplotlib; matplotlib.use('Agg')
import matplotlib.pyplot as plt
fig, ax = plt.subplots(); ax.plot([1, 2, 3], [2, 4, 9]); fig.savefig('smoke.png', dpi=100)"
# smoke.png: PNG image data, 640 x 480, 8-bit/color RGBA
```

All eleven original pins were checked the same way (`importlib.import_module` over the full list), and `pip3 list` reports every pin at exactly the requested version.

> The `python-pptx`, `reportlab` and `Pillow` pins were added after this measurement, when the sandbox gained slide decks, generated PDFs and image work. They are subject to the same budget: re-measure with the method above and update this table before a release claims a number.

## Where the person's own files are

A turn often starts from a file rather than from a library: the person uploaded a contract, a spreadsheet, a screenshot into the conversation. The runner copies those bytes into the working directory under `.attachments/` — `/home/goose/.attachments` in a conversation sandbox, the folder's checkout in an environment-backed conversation, which is where that ACP session actually runs. The same image serves both, so a delivered file is readable by exactly the libraries above.

| | |
|---|---|
| Naming | the upload's base name with letters and digits of any script kept (`Отчёт.pdf` and `报告.docx` arrive intact — the product is not English-only), spaces, dots, `-` and `_` allowed, everything else folded to `_`, leading and trailing `.`/`-` trimmed, capped at 120 characters without ever splitting a character in half and with the extension kept, plus a `-<first 8 of the attachment id>` suffix. Nothing in the name is trusted: it is never assembled into a path as if it were a directive, and the suffix is why two files that sanitize to the same string cannot overwrite each other |
| Delivery | incremental and restart-safe. `.attachments/interstorm-delivered.json` records the ids already written and is read back with a single `cat`, so a kept-alive sandbox receives only this turn's new files and a runner that restarted mid-conversation does not re-upload the dialog's whole set. The manifest travels in the same tar as the files it describes, so a write that failed partway can never be believed |
| Announcement | an `## Attached files` section in `.goosehints` — path, size, MIME type, and the extraction outcome when text could not be read — the same treatment the library list gets, so the agent knows what is on disk without spending a turn on `ls` |
| Artifact collection | `artifactFindScript` excludes `./.attachments`, and the dot-prefix already keeps the subtree out of the `! -name '.*'` rule: a person's input file must not come back into the conversation as an "artifact the agent produced" |

Delivery failure is never fatal to the turn. A file the runner could not download or write is simply missing from the list the agent is given — the upload itself stays in the conversation, visible and downloadable there regardless. And a turn that runs without a sandbox never sees this directory at all: it gets the extracted text in the prompt instead. Both paths are described in [chat-agent.md](chat-agent.md)'s section on uploaded files.

**Memory files live in `.memory/`, not `.attachments/`.** The agent's long-term memory can carry files (migration `000141`): a presentation template, a logo, a brand book. At cold start the runner downloads the whole set into `.memory/` — the same dot-prefix exclusion from artifact collection, the same incremental manifest (`interstorm-delivered.json`), the same 40 MiB cap. The `.goosehints` block `## Memory files` lists them with path, size, MIME and extraction status. A sandbox agent opens a `.pptx` template with `python-pptx`, a `.docx` with `python-docx`, a `.xlsx` with `openpyxl` — the libraries above are what make a memory file usable, and `create_presentation` / `create_document` are not involved. See [chat-agent.md](chat-agent.md#memory-files) for the full delivery and prompt contract.

## How the agent learns about it

A library the model doesn't know is installed may as well not be: it will spend a turn on `pip install` if it thinks that's the path. So the list is written into every conversation's `.goosehints` — the file rendered into goose's real system prompt on every turn — as an `## Available Python libraries` block: the import names, the seven where the distribution name differs, and the runtime-install escape hatch below.

That block is `sandboxPythonLibraries` + `sandboxLibrariesInstruction()` in `services/agent-runner/internal/executor/hints.go`. `TestSandboxPythonLibrariesMatchRequirements` in `hints_test.go` reads this directory's `requirements.txt` from the monorepo and fails if the two disagree in either direction, so a pin added without being advertised — or advertised without being installed — breaks the build rather than every conversation. Adding a library therefore means touching both files; the test is what enforces it.

A deployment that overrides `SANDBOX_IMAGE` with its own image inherits the contract only if that image also installs this list. Point its Dockerfile at the same `requirements.txt`, or accept that the prompt advertises libraries the image doesn't have.

## Runtime installs

The agent may still install something mid-conversation:

```bash
pip3 install --break-system-packages <package>
```

Within a kept-alive sandbox that install survives turns, which is often enough for one conversation's worth of work. It does **not** survive the sandbox: once the sandbox is recycled (idle timeout, or a new conversation), the next container is the image again, with exactly the list above. That is the intended boundary — the image is the supported set, an install is a within-conversation trick.

Anything that should reliably be there belongs in `requirements.txt`, not in a conversation.

## Deliberately absent

| Not included | Why |
|---|---|
| `scipy`, `scikit-learn`, `statsmodels` | tens of MB each, and a conversation that genuinely needs one can install it into its own sandbox; promoting any of them is a budget decision, not a default |
| `torch`, `tensorflow` | hundreds of MB to multiple GB, plus a GPU story this image doesn't have |
| `playwright`, `puppeteer` | the browsers are hundreds of MB; a headless-browser task is a different product decision, not a sandbox default |
| `mermaid-cli` | a Node package that pulls its own Chromium for PNG/SVG rendering — installed at runtime (`npm install -g @mermaid-js/mermaid-cli`) by the rare workflow that needs a rendered diagram, never baked in |
| Jupyter/notebook stack | the agent writes scripts and runs them; nothing here needs a notebook server |

## Adding a library

1. Add an exact `==` pin to `services/agent-server/requirements.txt` with a one-line comment on why it's there (the file is grouped by purpose: charts/data, office documents, documents/web, formatting).
2. Add its **import** name to `sandboxPythonLibraries` in `services/agent-runner/internal/executor/hints.go`, and its distribution→import mapping to `requirementsImportNames` in `hints_test.go`.
3. Rebuild and re-measure (`docker build` + `docker image inspect --format '{{.Size}}'` before/after). If the layer crosses +150 MB on the wire, either drop something or raise the budget in this document with the reason — don't let the number drift silently.
4. Run `go test ./internal/executor/` — the drift test is the check that steps 1 and 2 agree.
