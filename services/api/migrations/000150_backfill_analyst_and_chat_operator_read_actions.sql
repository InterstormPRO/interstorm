-- 000150_backfill_analyst_and_chat_operator_read_actions.sql
-- The shipped templates for Analyst and "Chat operator" read connections and,
-- for Analyst, sites, but the policies migrations 000082 and 000098 embedded
-- were written before those actions existed. Projects created since then get
-- the template and are correct; projects seeded by those two migrations are
-- not, so their members cannot list data connectors or (Analyst) sites even
-- though the product says they may.
--
-- Both fixes add actions to the "Read" statement only. As in 000149, only a
-- statement still identical to the shipped one is rewritten, so a role an
-- admin narrowed by hand is left alone. Roles already carrying the actions are
-- not matched at all, which also makes a second run a no-op. Like every
-- migration here this is one-way.

BEGIN;

UPDATE roles r
   SET policy = jsonb_set(r.policy, '{statements}', COALESCE((
        SELECT jsonb_agg(
                 CASE
                   WHEN s.stmt = replace('{"sid":"Read","effect":"Allow","actions":["agents:read","annotations:read","conversations:read","docs:read","environments:read","git:read","project.members:read","sprints:read","tasks:read","views:read","workflows:read"],"resources":["project/PROJECT_ID/*"]}', 'PROJECT_ID', r.project_id::text)::jsonb
                        THEN jsonb_set(s.stmt, '{actions}', '["agents:read","annotations:read","connections:read","conversations:read","docs:read","environments:read","git:read","project.members:read","sites:read","sprints:read","tasks:read","views:read","workflows:read"]'::jsonb)
                   ELSE s.stmt
                 END ORDER BY s.ord)
          FROM jsonb_array_elements(r.policy->'statements') WITH ORDINALITY AS s(stmt, ord)
       ), '[]'::jsonb))
 WHERE r.name = 'Analyst'
   AND r.project_id IS NOT NULL
   AND jsonb_typeof(r.policy->'statements') = 'array'
   AND EXISTS (
        SELECT 1 FROM jsonb_array_elements(r.policy->'statements') AS c(stmt)
         WHERE c.stmt = replace('{"sid":"Read","effect":"Allow","actions":["agents:read","annotations:read","conversations:read","docs:read","environments:read","git:read","project.members:read","sprints:read","tasks:read","views:read","workflows:read"],"resources":["project/PROJECT_ID/*"]}', 'PROJECT_ID', r.project_id::text)::jsonb);

UPDATE roles r
   SET policy = jsonb_set(r.policy, '{statements}', COALESCE((
        SELECT jsonb_agg(
                 CASE
                   WHEN s.stmt = replace('{"sid":"Read","effect":"Allow","actions":["agents:read","conversations:read","docs:read"],"resources":["project/PROJECT_ID/*"]}', 'PROJECT_ID', r.project_id::text)::jsonb
                        THEN jsonb_set(s.stmt, '{actions}', '["agents:read","connections:read","conversations:read","docs:read"]'::jsonb)
                   ELSE s.stmt
                 END ORDER BY s.ord)
          FROM jsonb_array_elements(r.policy->'statements') WITH ORDINALITY AS s(stmt, ord)
       ), '[]'::jsonb))
 WHERE r.name = 'Chat operator'
   AND r.project_id IS NOT NULL
   AND jsonb_typeof(r.policy->'statements') = 'array'
   AND EXISTS (
        SELECT 1 FROM jsonb_array_elements(r.policy->'statements') AS c(stmt)
         WHERE c.stmt = replace('{"sid":"Read","effect":"Allow","actions":["agents:read","conversations:read","docs:read"],"resources":["project/PROJECT_ID/*"]}', 'PROJECT_ID', r.project_id::text)::jsonb);

COMMIT;
