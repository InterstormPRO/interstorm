# API Documentation

This section will describe the external contracts of Interstorm PRO.

## Contents

- [http-design.md](http-design.md): REST API design, path conventions, implemented endpoints, and planned resource endpoints.
- [roles-and-policies.md](roles-and-policies.md): IAM roles and policy documents, role assignment to users, agents and project members, validate/simulate/catalogue helpers, and the "my permissions" endpoints. Concepts: [guide](../guides/roles-and-policies.md), [architecture](../architecture/authorization.md).
- [service-accounts.md](service-accounts.md): service accounts (name, description, avatar), their API keys and roles, and how to authenticate as one.
- [task-activity.md](task-activity.md): task activity feed and comments.
- [doc-change-feed.md](doc-change-feed.md): document change feed and batch read, for clients that mirror a project's documents: the cursor, the reset rule, what a caller never sees, and tombstone retention.
- [web-tools.md](web-tools.md): the three calls behind the agents' `web_search`, `web_fetch` and `save_page_to_knowledge` tools — what each answers, the seven statuses and why they stay distinct, the budgets, and the superadmin settings routes.
- Agent and conversation endpoints: [ai-agent/api-design.md](../ai-agent/api-design.md) — agents by type, their MCP servers, skills and env vars, the skill catalog (upload, Git import, refresh, delete), and conversations.
- Agent events pushed over Socket.IO: [ai-agent/realtime-events.md](../ai-agent/realtime-events.md).

## Coverage

- HTTP APIs exposed by `services/api` — the resources in [http-design.md](http-design.md), the AI surface in [ai-agent/api-design.md](../ai-agent/api-design.md).
- Socket.IO connection and event contracts exposed by `services/realtime` — see [`services/realtime/README.md`](../../services/realtime/README.md) for delivery, rooms and the resumable feed, and [ai-agent/realtime-events.md](../ai-agent/realtime-events.md) for the agent-specific messages.
- Event boundaries relevant to asynchronous workflows, including Valkey Stream messages from `services/api` to `services/realtime`.

Cross-service contract conventions are documented as they stabilise, not planned ahead of the code.