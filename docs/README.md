# Documentation

This directory is the main documentation home for Interstorm PRO.

## Sections

- [architecture/overview.md](architecture/overview.md): high-level system view.
- [architecture/repository-structure.md](architecture/repository-structure.md): planned repository layout.
- [architecture/service-boundaries.md](architecture/service-boundaries.md): responsibilities for each service.
- [architecture/database-schema.md](architecture/database-schema.md): database schema (DBML) and interactive diagram.
- [architecture/interaction-views.md](architecture/interaction-views.md): how sprint, backlog, and timeline views share one model and one task-list API.
- [architecture/authorization.md](architecture/authorization.md): the IAM-style policy model (statements, actions, resources, conditions, role attachments), route gates, list scoping, and how to add a route safely.
- [architecture/data-connectors.md](architecture/data-connectors.md): the read-only SQL and 1C data connectors — schema, per-agent bindings, route gates, read-only guarantees, the OData client, and the tools and skills built on them.
- [architecture/knowledge-base.md](architecture/knowledge-base.md): the separate pgvector database behind RAG — roles, schema, ingestion pipeline, start-up provisioning.
- [architecture/automation-workflows.md](architecture/automation-workflows.md): triggers, conditions and actions of the workflow engine, including triggering an AI agent.
- [architecture/document-automation.md](architecture/document-automation.md): the two docauto automation blocks (parse a scan into a validated form, fill a Word/Excel/JSON document), review flow, and the superadmin block registry.
- [architecture/cloud-drive.md](architecture/cloud-drive.md): the **Files from a folder** automation block — connectors and member accounts, the three access modes (public link, shared connector, personal), the file ledger that makes "only new and changed" work, and the OAuth round trip.
- [architecture/outbound-calls.md](architecture/outbound-calls.md): what governs the two outbound automation blocks — stored secret values referenced as `secret:<uuid>`, the author-declared business key that stops a redelivery from sending twice, and the call journal with its split visibility.
- [architecture/external-automation-activation.md](architecture/external-automation-activation.md): starting an automation from outside — the webhook and the authenticated run endpoint, the input fields a trigger declares and the `{{event.*}}` / `{{event.raw}}` variables they become, conditions on those fields, the run's business key and its 24-hour window.
- [architecture/manual-sort-algorithm.md](architecture/manual-sort-algorithm.md): ordering rules behind drag-and-drop lists.
- [architecture/sites-studio.md](architecture/sites-studio.md): the site studio — the workspace's own git and the commit → (auto) publish queue, the publish-status read, the page inventory and kit manifest, the preview's inline-editing protocol, named forms in the page, the import wizard and the version-history rollback.
- [architecture/mail-service-desk.md](architecture/mail-service-desk.md): team mailboxes inside a project — providers and the in-product OAuth registration, request vs task and its one-directional link, the activity window that bounds stored bodies, the three `mail:*` actions, the realtime topics and the durable `interstorm.mail_activities` stream, the three automation blocks with their pause and its deadline, and the agent's four tools.
- [ai-agent/overview.md](ai-agent/overview.md): how the agent types fit together and which document covers which part.
- [ai-agent/agent-runner-service.md](ai-agent/agent-runner-service.md): the runner service — dispatch, sandbox lifecycle, environments, configuration.
- [ai-agent/database-schema.md](ai-agent/database-schema.md): agent, conversation, memory and skill tables.
- [ai-agent/api-design.md](ai-agent/api-design.md): routes for agents, their MCP servers, skills and env vars, the skill catalog, and conversations.
- [ai-agent/default-skills.md](ai-agent/default-skills.md): the skills bundled with Interstorm PRO and what each one is for.
- [ai-agent/environment-management.md](ai-agent/environment-management.md): static environments — terminal, SSH and port forwards.
- [ai-agent/git-agent-workflow.md](ai-agent/git-agent-workflow.md): Git-triggered agents on pull requests and issues.
- [ai-agent/realtime-events.md](ai-agent/realtime-events.md): the event names the runner emits and what the web app does with them.
- [ai-agent/pm-agent.md](ai-agent/pm-agent.md): PM / business analyst agent — drafts requirements in Refinement for human approval, read-only on code.
- [ai-agent/chat-agent.md](ai-agent/chat-agent.md): `agent_type=chat` — the in-process model loop (`internal/chatloop`), its MCP tools, memory, knowledge-base answers, the skill catalog and the Code Interpreter escalation onto a sandbox twin.
- [ai-agent/sandbox-libs.md](ai-agent/sandbox-libs.md): the Python/Node libraries preinstalled in the agent sandbox image, its size budget, and the policy for adding more.
- [guides/getting-started.md](guides/getting-started.md): what a new contributor should read first.
- [guides/mcp-server-setup.md](guides/mcp-server-setup.md): setup guide for integrating AI agents (Claude, custom agents) with Interstorm PRO via MCP server.
- [guides/local-development.md](guides/local-development.md): local development intent and future setup direction.
- [guides/design-system.md](guides/design-system.md): visual language, component patterns, and interaction conventions for the web UI.
- [guides/iam-authorization.md](guides/iam-authorization.md): start here for authorization: principals, roles, attachments, how a request is decided, the full actions/resources/conditions reference, built-in roles, guard rails, the web UI and troubleshooting.
- [guides/roles-and-policies.md](guides/roles-and-policies.md): writing roles and policies, the Simple and Advanced editors, and worked examples (read-only, per-project developer, restricting an agent, sprint-limited access).
- [guides/sso-oidc.md](guides/sso-oidc.md): letting users sign in with an OpenID Connect identity provider (Google, Entra ID, Okta, Keycloak, …).
- [guides/install-skills.md](guides/install-skills.md): using Interstorm PRO's `/interstorm` skills from Claude Code, Cursor, Goose and other AGENTS.md-reading tools.
- [api/README.md](api/README.md): API and event contract documentation index.
- [api/http-design.md](api/http-design.md): HTTP API paths, endpoint responsibilities, and future resource design.
- [api/roles-and-policies.md](api/roles-and-policies.md): roles, role assignment, validate/simulate and "my permissions" endpoints.
- [api/service-accounts.md](api/service-accounts.md): service accounts, their API keys and roles.
- [api/doc-change-feed.md](api/doc-change-feed.md): the change feed for document mirrors and offline editors.
- [api/task-activity.md](api/task-activity.md): the task activity contract.
- [deployment/README.md](deployment/README.md): deployment and environment documentation index.
- [product/overview.md](product/overview.md): product concepts and workflow direction.
- [product/chat-tab.md](product/chat-tab.md): user guide to the chat tab — dialogs vs runs, the fast and sandbox modes, knowledge-base answers with sources, memory, the skill catalog, data connectors, the Code Interpreter switch, self-verification and the Chat operator role.
- [perf/chat-tab.md](perf/chat-tab.md): how the chat tab was measured, the numbers, and the fixes they produced.
- [plugins/overview.md](plugins/overview.md): plugin system — architecture, extension points, and security model.
- [plugins/frontend-plugin-system.md](plugins/frontend-plugin-system.md): module federation, extension point registry, and frontend SDK API.
- [plugins/backend-plugin-system.md](plugins/backend-plugin-system.md): WASM runtime, host function bridge, and route registration.
- [plugins/marketplace.md](plugins/marketplace.md): public GitHub marketplace catalog schema and install flow.
- [plugins/sdk-reference.md](plugins/sdk-reference.md): full API reference for `@interstormpro/plugin-sdk-react` (TypeScript) and `github.com/InterstormPRO/plugin-sdk` (Go).
- [plugins/developer-guide.md](plugins/developer-guide.md): step-by-step guide to building and publishing an Interstorm PRO plugin.
- [plugins/skills-plugin-system.md](plugins/skills-plugin-system.md): skills — `SKILL.md`, the workspace catalog, upload and Git import, refresh, per-agent attachment.
- [plugins/mcp-plugin-system.md](plugins/mcp-plugin-system.md): plugin-contributed MCP tools and how the Interstorm PRO MCP server loads them.
- [plugins/git-provider-spi.md](plugins/git-provider-spi.md): the interface a plugin implements to add a Git host.
- [spikes/tool-loop.md](spikes/tool-loop.md): spike 0.2 — how a tool call is shaped in the OpenAI and Anthropic streams, and what the chat loop does with it.
- [spikes/kb-db-pgvector.md](spikes/kb-db-pgvector.md): spike 0.3 — the knowledge-base database: separate container, two roles, extensions, schema and the embedding dimension check.
- [spikes/odata-1c.md](spikes/odata-1c.md): spike 0.4 — the read-only 1C OData connector: what is already guaranteed, and the measurement plan deferred to phase 5.

## Principles

- Keep documents short and navigable.
- Document decisions before implementation details.
- Prefer stable concepts over framework-level churn.
- Keep the root README product-focused and use this directory for technical detail.
