-- 000098_chat_operator_role.sql
-- The "Chat operator" project role (ТЗ 3.5: «Чат-оператор»): the least a
-- member needs to hold a conversation with a project's agents — read agents
-- and conversations, write conversations, read the documents a chat agent
-- answers from. Nothing else: no task, sprint, git, environment or agent-
-- configuration write. New projects get it from the shipped template; this
-- gives it to the existing ones.
--
-- The policy must match internal/bootstrap/defaultroles/policies/
-- project_chat_operator.json with PROJECT_ID replaced (a migration test checks
-- this). Idempotent: a project that already has a role of that name is left
-- alone, and like every migration here this is one-way.
--
-- Read-only SQL (phase 5) and 1C OData (phase 5) access is not granted here:
-- those connectors declare their own plugin actions when they ship, and an
-- action no plugin declares is rejected on save.
BEGIN;

INSERT INTO roles (name, description, policy, project_id, is_system)
SELECT 'Chat operator',
       'Chats with agents and reads the documents they answer from, nothing more.',
       replace($policy${
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "ReadProject",
      "effect": "Allow",
      "actions": ["projects:read"],
      "resources": ["project/PROJECT_ID"]
    },
    {
      "sid": "Read",
      "effect": "Allow",
      "actions": ["agents:read", "conversations:read", "docs:read"],
      "resources": ["project/PROJECT_ID/*"]
    },
    {
      "sid": "Chat",
      "effect": "Allow",
      "actions": ["conversations:write"],
      "resources": ["project/PROJECT_ID/*"]
    }
  ]
}$policy$, 'PROJECT_ID', p.id::text)::jsonb,
       p.id,
       false
  FROM projects p
 WHERE NOT EXISTS (
        SELECT 1 FROM roles r
         WHERE r.project_id = p.id AND r.name = 'Chat operator');

COMMIT;
