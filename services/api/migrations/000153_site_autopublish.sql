-- 000153_site_autopublish.sql
-- Автодеплой на поддомен по умолчанию (sites studio plan, stage 2).
--
-- GitHub перестаёт быть источником истины: версии сайта живут в git его
-- собственного workspace, а публикация идёт на {slug}.{BASE_DOMAIN}. Чтобы
-- конвейер «commit → (auto) publish» стал единым, журналу деплоев нужно знать,
-- ЧТО его запустило: кнопка «Опубликовать», правка в студии, push в зеркало или
-- откат. Без этого журнал не отличает собственную публикацию от внешней и
-- нечего показывать в колонке «Источник».
--
--   site_deploys."trigger" — manual | auto | push | rollback. DEFAULT 'manual'
--   консервативно: старый журнал весь был ручным (push-триггер slice G писал
--   ту же строку, что и кнопка), кроме строк отката — их помечает backfill
--   ниже по rollback_of.
--
--   sites.auto_deploy — для сайтов на встроенном хостинге автопубликация теперь
--   поведение по умолчанию, а не экзотика: переключатель остаётся per-site
--   (решение от 2026-12-15), но новые сайты интерновского хостинга рождаются
--   включёнными, и уже существующие включаются здесь. Внешние сайты остаются как
--   были — их по-прежнему публикует push в привязанный репозиторий.

BEGIN;

ALTER TABLE site_deploys
    ADD COLUMN IF NOT EXISTS "trigger" TEXT NOT NULL DEFAULT 'manual';

ALTER TABLE site_deploys
    DROP CONSTRAINT IF EXISTS ck_site_deploys_trigger;

ALTER TABLE site_deploys
    ADD CONSTRAINT ck_site_deploys_trigger
    CHECK ("trigger" IN ('manual', 'auto', 'push', 'rollback'));

UPDATE site_deploys
    SET "trigger" = 'rollback'
    WHERE rollback_of IS NOT NULL;

UPDATE sites
    SET auto_deploy = TRUE
    WHERE hosting_mode = 'interstorm'
      AND deleted_at IS NULL
      AND auto_deploy = FALSE;

COMMIT;
