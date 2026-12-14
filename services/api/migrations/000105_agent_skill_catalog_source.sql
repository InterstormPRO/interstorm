-- 000105_agent_skill_catalog_source.sql
-- Adds the skill catalog's sources to agent_skills.skill_source.
--
-- A catalog package is attached by package_id, and the package is the
-- authority on the row's source: AddSkill copies skillpkg.Source onto the
-- agent_skills row (uploaded | git | builtin). The CHECK from
-- 000008_add_ai_agents.sql only knew the hand-written sources
-- (inline | marketplace | github_url), so every catalog attach failed with
-- agent_skills_skill_source_check and the API answered 500.
--
-- The original CHECK was declared inline on the column, so Postgres named it
-- agent_skills_skill_source_check; it is dropped under both the auto-generated
-- and this migration's own name, the same way 000037 widened
-- agents_acp_provider_check.

BEGIN;

ALTER TABLE agent_skills DROP CONSTRAINT IF EXISTS agent_skills_skill_source_check;
ALTER TABLE agent_skills DROP CONSTRAINT IF EXISTS ck_agent_skills_skill_source;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conname = 'ck_agent_skills_skill_source'
    ) THEN
        ALTER TABLE agent_skills ADD CONSTRAINT ck_agent_skills_skill_source
            CHECK (skill_source IN (
                'inline', 'marketplace', 'github_url',
                'uploaded', 'git', 'builtin'
            ));
    END IF;
END $$;

COMMIT;
