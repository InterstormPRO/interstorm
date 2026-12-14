# End-to-End Tests

Playwright-based end-to-end tests for the interstorm web application.

## Prerequisites

- Bun ≥ 1.0
- Docker (for the dedicated E2E stack below), or any other running interstorm stack
  reachable at `E2E_BASE_URL`

## E2E stack

`deploy/docker-compose.e2e.yml` defines an isolated stack (project name
`interstorm-e2e`, admin `admin` / `e2e-admin-password`, gateway on `http://localhost`).
Two scripts wrap it:

```bash
# Build the agent-server sandbox image, then build and start the whole stack
bun run stack:up

# Tear it down and delete its volumes (fresh database next time)
bun run stack:down
```

`stack:up` first builds `interstorm-agent-server-goose:e2e`, which the compose file
references but does not build itself, and `apps/mcp` — the compose file mounts
that checkout into `agent-runner` as `INTERSTORM_MCP_DEV_SOURCE_DIR`, so a chat turn
runs this tree's MCP tools rather than the npm package baked into the image.
It then runs `docker compose up -d --build --wait`.

The stack has no provider credentials and does not need any: `mock-llm`
(`scripts/perf/mock-llm.py`) is an OpenAI-compatible stub the chat journeys
point their agents at, and `mock-git` serves a repository archive so the skill
catalog's Git import never reaches a real host. Specs that need anything else
(a real provider, a sandbox image) say so and skip or `test.fixme` themselves.

It also runs a mock OpenID Connect provider (`mock-oidc`,
[mock-oauth2-server](https://github.com/navikt/mock-oauth2-server)) for the SSO
specs. The API reaches it at `http://mock-oidc:9090`, and it is published on host port
`9090` for the browser (override the host URL with `E2E_MOCK_OIDC_URL`).

## Setup

```bash
# Install dependencies
bun install

# Install Playwright browsers (first time only)
bunx playwright install --with-deps

# Copy and configure environment variables
cp .env.example .env
# Edit .env with your local values if they differ from the defaults
```

## Running Tests

```bash
# Run the full suite (headless, every browser one after another, 3 parallel workers each)
bun run test

# Chromium only
bun run test:chromium

# Choose browsers / worker count
E2E_BROWSERS="chromium firefox" E2E_WORKERS=2 bun run test

# Run with the Playwright UI for interactive debugging
bun run test:ui

# Run headed (visible browser window)
bun run test:headed

# Run in debug mode (step through tests)
bun run test:debug

# Open the last HTML report
bun run test:report
```

### Parallel workers

Spec files are distributed across `E2E_WORKERS` workers (default 3 locally, 2 on
CI); the tests inside one file run in order on one worker. Every spec is
self-contained so any file can run on any worker:

- it creates and cleans up its own data under a prefix no other spec shares
  (`E2E_DOCS_`, `E2E_ROLES_`, ...), and signs in with its own session;
- instance-wide state is never assumed to be quiet: branding, the global agent
  list and user totals are stubbed with `page.route` or asserted against what the
  page itself reports.

When adding a spec, pick a new unique prefix and only delete data that starts
with it. Browsers must not share a stack at the same time (the same spec in two browsers
would share its prefix), which is why `bun run test` loops over them; a bare
`bunx playwright test` with several `--project` flags is not safe. The
`e2e-tests` workflow runs browsers in parallel only because each one gets its
own runner and its own stack.

### Running a subset

```bash
# Single file
bunx playwright test tests/auth/login.spec.ts --project=chromium

# Single test by title
bunx playwright test -g "redirects to home on valid credentials"

# One browser only
bunx playwright test --project=chromium

# Mobile only
bunx playwright test --project=mobile-chrome
```

## Project Structure

```
apps/e2e/
├── .env.example            # document required environment variables
├── features/               # Gherkin feature files, one per spec (see below)
├── global-setup.ts         # runs once before all tests — saves auth state
├── playwright.config.ts    # Playwright configuration
├── scripts/
│   ├── stack-up.sh         # build + boot the dedicated E2E docker stack
│   └── stack-down.sh       # tear the stack down (including volumes)
├── fixtures/
│   ├── docauto/            # template and scan files the docauto specs upload
│   └── index.ts            # extended `test` fixture with LoginPage injected
├── pages/
│   └── login.page.ts       # Page Object Model for the login page
└── tests/
    ├── helpers/            # shared API seeding/cleanup and limited-user helpers
    │                       # (realtime.ts: socket.io probe and token minting;
    │                       # sync.ts: change helpers and feed assertions)
    ├── admin/              # users, global roles, agents, settings, plugins, changelog
    ├── auth/               # login flows, forced password change
    ├── docs/               # project documentation (folders, editor, history, comments)
    ├── iam/                # IAM authorization: evaluation, scoped access, roles:assign,
    │                       # role scope rules, role editor, badges, plugin legacy warning
    ├── profile/            # profile editing, personal API keys
    ├── projects/           # project management, tasks, sprints, views, roles,
    │                       # agents, automation, conversations, environments,
    │                       # docauto template Studio and scan parse/fill
    ├── realtime/           # live events: per-event authorization, access changes on
    │                       # open sockets, token lifetime, the web app following them,
    │                       # and the resumable sync feed (sync-*.spec.ts)
    ├── security/           # injection / XSS payloads rejected at login
    ├── session/            # logout, back-button, session persistence
    ├── journeys/           # the end-to-end chat / RAG journeys (see below)
    ├── ui/                 # sidebar navigation, collapse, theme, user menu
    ├── ux/                 # UX: error display, password toggle, theme, mobile
    └── validation/         # client-side form validation
```

## BDD Feature Files

Every spec starts with a `// spec: features/<area>/<name>.feature` comment
pointing at the Gherkin file it implements. The feature files are the
specification; the runner is plain Playwright, and no Cucumber or
Playwright-BDD adapter is wired in.

| Area | Feature files |
| ---- | ------------- |
| `admin/` | `agents`, `changelog`, `global-roles`, `plugins`, `settings`, `users` |
| `auth/` | `login`, `change-password` |
| `docs/` | `docs` |
| `iam/` | `evaluation`, `scoped-access`, `list-scoping`, `roles-assign`, `role-scope-rules`, `role-editor`, `role-badges-selector`, `plugin-legacy-warning`, `docs-guide-examples` |
| `profile/` | `profile`, `api-keys` |
| `projects/` | `agents`, `automation`, `conversations`, `custom-fields`, `docauto-parse`, `docauto-studio`, `environments`, `interaction-sidebar`, `interaction-views`, `management`, `roles`, `sprint-lifecycle`, `task-detail`, `task-statuses`, `task-types`, `timeline`, `view-settings`, `view-settings-fields` |
| `realtime/` | `event-authorization`, `iam-changes`, `token-lifecycle`, `live-updates-ui`, `sync-protocol` |
| `security/` | `login` |
| `session/` | `management` |
| `ui/` | `sidebar` |
| `ux/` | `login` |
| `validation/` | `form` |

### Chat journeys

`tests/journeys/` follows the chat / RAG programme end to end rather than one
feature file: `chat-journey` (a project dialog answered by `mock-llm` with a
remembered fact, a knowledge-base source and its citation, the `sql_query`
toolset and Code Interpreter escalation), `skill-git-import` (import a multi-file
skill from `mock-git` through the UI, read its files, attach it) and
`automation-journey` (a cron automation dispatching an agent, whose conversation
then shows up under **Runs**). They seed their own agents, knowledge base and
SQL connection through `tests/helpers/e2e-api.ts` and clean them up under their
own prefix.

Two things make them assertable without a real model: `mock-llm` echoes back the
part of the prompt a message marks with `[[interstorm-echo-context:<needle>]]` (so the
system prompt the real loop built — memory, sources — is what gets asserted) and
`[[interstorm-echo-tools]]` answers with the tool names that were offered. Waits for a
cron tick are longer than Playwright's default 30 s per-test budget, which is why
the automation spec sets its own timeout.

### Realtime sync specs

`tests/realtime/sync-*.spec.ts` check the resumable change feed (see the
[realtime README](../../services/realtime/README.md#sync-protocol-resumable-change-feed))
on a bare socket (`sync-protocol`, `sync-entities`, `sync-authorization`,
`sync-resilience`) and in the browser with the feature flag on (`sync-ui`).
`sync-gaps` covers row versions and `If-Match`, the client op id, the change
head and the outbox (it repairs changes by writing to the e2e Postgres with
`docker exec interstorm-e2e-postgres-1 psql`). `sync-replicas` starts a second
realtime container (`interstorm-e2e-realtime-b`, published on port 3102, same network
and Valkey) and checks collaborative editing across the two replicas, including
killing one; it needs `docker` and removes the container when it finishes.
Switches:

- `E2E_SYNC=1` runs `live-updates-ui.spec.ts` with the web app on the sync
  protocol; `E2E_SYNC_OFF=1` runs `sync-ui.spec.ts` on the plain protocol, for
  comparison.
- The "log lost or trimmed" specs delete and trim keys with
  `docker exec interstorm-e2e-valkey-1 valkey-cli` and skip themselves when that is
  not available (a stack that is not the local e2e compose project).
- In Chromium, `context.setOffline` does not close the page's socket, so the browser spec checks in-place delivery after going back online; a real reconnect with a cursor is checked on a bare socket in `sync-resilience`.
- `sync-resilience` includes slow cases (a replay of 1 010 changes, a 70 second
  token); run it on its own with `E2E_WORKERS=2` rather than with the whole suite.

Scenarios that hit a known app limitation or need infrastructure the E2E stack
lacks (a real provider, a warm sandbox container) are kept in the feature file
and marked `test.fixme` in the spec with the reason. Live terminal, SSH and
port-forward flows for environments are intentionally out of scope.

Specs that need a user with limited permissions create one through the admin
API (`tests/helpers/e2e-api.ts`) and sign in with an empty `storageState`.

## Authentication State

`global-setup.ts` logs in once with the configured credentials and writes the
browser auth state to `playwright/.auth/user.json` (git-ignored).

Session tests that need to start in an authenticated state use:

```ts
test.use({ storageState: AUTH_FILE });
```

Other test suites start with no stored auth so every login interaction is
fully isolated.

## Environment Variables

| Variable       | Default                | Description                    |
| -------------- | ---------------------- | ------------------------------ |
| `E2E_BASE_URL` | `http://localhost`     | Base URL of the running app    |
| `E2E_USERNAME` | `admin`                | Test user username             |
| `E2E_PASSWORD` | `e2e-admin-password`   | Test user password             |
| `E2E_WORKERS`  | `3` (`2` on CI)        | Parallel workers per browser   |
| `E2E_BROWSERS` | all five projects      | Browsers run by `bun run test` |

Copy `.env.example` to `.env` and adjust these values for your environment.
**Never commit `.env`.**

## CI

On CI (`CI=true`), the test runner uses:

- 2 workers
- 2 retries on failure
- Chromium, Firefox, WebKit, Pixel 5 (Chrome), iPhone 12 (Safari)

Traces and screenshots are captured on failure and included in the HTML report.
