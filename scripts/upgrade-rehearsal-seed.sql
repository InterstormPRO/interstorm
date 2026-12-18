-- upgrade-rehearsal-seed.sql — the rows a live install already has.
--
-- scripts/upgrade-rehearsal.sh applies this to a database that has just been
-- brought up to the baseline release's schema, before the api image under test
-- replays every migration newer than that baseline. Its only job is to make the
-- upgrade run against data instead of against an empty schema: 000142 moved
-- sites.hosting_mode before dropping the CHECK constraint that still rejected
-- the new value, and that ordering is invisible while the sites table is empty
-- — which it is on a fresh install, in CI and in every pg test fixture.
--
-- The rows are complete and referentially valid on purpose: the parent projects
-- exist, so a later UPDATE of any other column passes sites' foreign-key
-- triggers the way it does on a real install. Orphan rows would trip
-- sites_project_id_fkey inside the migration and report a bug that no deployment
-- can have.
--
-- The six sites are the interesting shapes around 000142:
--   s1  the oldest live site on the slug 'acme' — must keep it,
--   s2  a second project's live 'acme' — must be renamed by the dedupe,
--   s3  a third project's live 'ACME' — the same address once lower-cased, so
--       it must also be renamed (the new index is on lower(slug)),
--   s4  a live site nobody collides with — slug must not move,
--   s5  a soft-deleted 'archive' — outside the dedupe, but still part of the
--       hosting_mode rewrite,
--   s6  a live 'archive' in the same project as s5 — legal at the baseline
--       because the old index is partial, and still the only live 'archive'.
--
-- Ids are fixed so the rehearsal can assert on individual rows instead of on
-- aggregate counts.

INSERT INTO projects (id, name, task_id_prefix)
VALUES
    ('a1000000-0000-4000-8000-000000000001', 'Rehearsal one', 'RH1'),
    ('a2000000-0000-4000-8000-000000000001', 'Rehearsal two', 'RH2'),
    ('a3000000-0000-4000-8000-000000000001', 'Rehearsal three', 'RH3'),
    ('a4000000-0000-4000-8000-000000000001', 'Rehearsal four', 'RH4');

INSERT INTO sites (id, project_id, name, slug, status, hosting_mode,
                   created_at, updated_at, deleted_at)
VALUES
    ('b0000000-0000-4000-8000-000000000001', 'a1000000-0000-4000-8000-000000000001',
     'Acme (oldest)', 'acme', 'ready', 'paca',
     NOW() - INTERVAL '3 days', NOW() - INTERVAL '3 days', NULL),
    ('b0000000-0000-4000-8000-000000000002', 'a2000000-0000-4000-8000-000000000001',
     'Acme (other project)', 'acme', 'ready', 'paca',
     NOW() - INTERVAL '2 days', NOW() - INTERVAL '2 days', NULL),
    ('b0000000-0000-4000-8000-000000000003', 'a4000000-0000-4000-8000-000000000001',
     'Acme (other spelling)', 'ACME', 'ready', 'external',
     NOW() - INTERVAL '1 day', NOW() - INTERVAL '1 day', NULL),
    ('b0000000-0000-4000-8000-000000000004', 'a3000000-0000-4000-8000-000000000001',
     'Beta', 'beta', 'ready', 'paca',
     NOW(), NOW(), NULL),
    ('b0000000-0000-4000-8000-000000000005', 'a1000000-0000-4000-8000-000000000001',
     'Archive (deleted)', 'archive', 'error', 'paca',
     NOW() - INTERVAL '5 days', NOW() - INTERVAL '4 days', NOW() - INTERVAL '1 day'),
    ('b0000000-0000-4000-8000-000000000006', 'a1000000-0000-4000-8000-000000000001',
     'Archive (live)', 'archive', 'ready', 'external',
     NOW(), NOW(), NULL);
