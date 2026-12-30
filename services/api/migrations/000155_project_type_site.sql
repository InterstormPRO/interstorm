-- 000155_project_type_site.sql
-- Тип проекта и модуль сайтов.
--
-- projects.type — 'standard' | 'site'. Тип — это метка, которую ставит только
-- суперадмин: у проекта type='site' модуль сайтов включён автоматически при
-- назначении типа, но дальше флаг живёт отдельно (сайт можно поставить на
-- паузу, не снимая типа). Прочие разделы проекта у site-типа остаются как у
-- обычного проекта.
--
-- projects.sites_enabled — жёсткий гейт модуля «Сайты»: выключен, все проектные
-- API и MCP-инструменты сайтов отвечают отказом. Публичная отдача уже
-- опубликованных сайтов и приём отправок их форм продолжают работать, поэтому
-- backfill включает флаг всем проектам, где сайты уже есть, — ничья живая
-- публикация не гаснет. Проектам без сайтов флаг остаётся выключенным.
--
-- project_cross_access — белый список чужих проектов, в которые site-проект
-- может писать задачи. Ведёт его только суперадмин: одной проверки IAM тут
-- мало, потому что участник site-проекта обычно состоит и в проектах-целях, и
-- доступ к их задачам стал бы побочным эффектом членства. Строка разрешает одну
-- операцию ('tasks') в одной цели; пара (проект, цель, операция) уникальна.

BEGIN;

ALTER TABLE projects
    ADD COLUMN IF NOT EXISTS type TEXT NOT NULL DEFAULT 'standard',
    ADD COLUMN IF NOT EXISTS sites_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE projects
    DROP CONSTRAINT IF EXISTS ck_projects_type;

ALTER TABLE projects
    ADD CONSTRAINT ck_projects_type CHECK (type IN ('standard', 'site'));

UPDATE projects
   SET sites_enabled = TRUE
 WHERE sites_enabled = FALSE
   AND EXISTS (
       SELECT 1 FROM sites s
        WHERE s.project_id = projects.id AND s.deleted_at IS NULL
   );

-- Мёртвый ключ мягкого переключателя «Сайтов» (см. Service.ProjectSectionKeys):
-- sites_enabled — единственный источник правды для раздела, а сохранённое
-- значение больше никто не читает. Удаляем его, чтобы настройки проекта не
-- хранили переключатель, который ничего не переключает; остальные ключи
-- settings.sections (environments, mail) живут как раньше.
UPDATE projects
   SET settings = jsonb_set(settings, '{sections}', (settings -> 'sections') - 'sites')
 WHERE jsonb_typeof(settings -> 'sections') = 'object'
   AND settings -> 'sections' ? 'sites';

CREATE TABLE IF NOT EXISTS project_cross_access (
    id                UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        UUID        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    target_project_id UUID        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    op                TEXT        NOT NULL DEFAULT 'tasks'
        CONSTRAINT ck_project_cross_access_op CHECK (op IN ('tasks')),
    created_by        UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_project_cross_access_not_self
        CHECK (project_id <> target_project_id),
    CONSTRAINT uq_project_cross_access UNIQUE (project_id, target_project_id, op)
);

CREATE INDEX IF NOT EXISTS idx_project_cross_access_project
    ON project_cross_access (project_id);

CREATE INDEX IF NOT EXISTS idx_project_cross_access_target
    ON project_cross_access (target_project_id);

COMMIT;
