-- 000119_conversation_upload_attachments.sql
-- Файлы, которые пользователь приносит в диалог со своего диска.
--
-- Схема к этому моменту была готова почти полностью (000101): files +
-- conversation_attachments с created_by, поэтому человек как автор строки
-- ничего не требовал. Не хватало трёх вещей:
--
--   * extract_text / extract_status — извлечённый при загрузке текст и его
--     статус. Ход без песочницы (обычный chat-loop) не видит файловую систему,
--     поэтому текстовая подложка — единственный способ для модели увидеть
--     договор. Статус нужен, чтобы «текст не извлёчен» отличалось от
--     «ещё не пробовали», а неудача не отменяла загрузку.
--   * колонки лимитов в workspace_settings — какие расширения запрещены и
--     сколько файлов на ход можно принести. Настройка уровня суперадмина
--     (секция Безопасность админки), привилегированные значения, поэтому они
--     читаются отдельным защищённым эндпоинтом, а не публичным /branding.
--   * agents.vision_enabled — явный флаг мультимодальности. Отправлять ли
--     оригиналы картинок модели решает конфиг LLM агента, а не угадывание по
--     имени модели: провайдер может отдавать text-only эндпоинт под именем,
--     похожим на vision-модель.
--
-- Привязка вложения к сообщению намеренно НЕ колонка: событие user_message
-- пишет services/agent-runner (handler.go), а не API, так что id события во
-- время отправки неизвестен. Список attachment_ids живёт в payload этого
-- события, а строка conversation_attachments остаётся разговорной — файл
-- доступен и после хода, и песочнице, заведённой позже.
--
-- Есть ровно одна строка в workspace_settings (000035), поэтому ALTER
-- бэкфиллит её дефолтами, а свежая установка получает сегодняшнее поведение.

BEGIN;

ALTER TABLE conversation_attachments
    ADD COLUMN IF NOT EXISTS extract_text TEXT,
    ADD COLUMN IF NOT EXISTS extract_status TEXT NOT NULL DEFAULT 'none';

ALTER TABLE conversation_attachments
    DROP CONSTRAINT IF EXISTS conversation_attachments_extract_status_check,
    ADD CONSTRAINT conversation_attachments_extract_status_check
        CHECK (extract_status IN ('none', 'ready', 'failed', 'skipped', 'too_large'));

-- Отдельного индекса под порядок доставки не нужно: ListConversationAttachments
-- сортирует по (created_at, id) внутри разговора, а 000101 уже положил
-- idx_conversation_attachments_conversation_id на ту же тройку
-- (conversation_id, created_at, id). Второй индекс поверх неё удвоил бы запись
-- в таблицу, куда пишет каждая загрузка файлов.

ALTER TABLE workspace_settings
    ADD COLUMN IF NOT EXISTS attachment_blocked_extensions TEXT NOT NULL DEFAULT 'exe,dll,com,msi,scr,pif,jar,deb,rpm,apk,iso,vbs,vbe,js,jse,ws,fsh,zip,rar,7z,cab',
    ADD COLUMN IF NOT EXISTS attachment_max_file_bytes BIGINT NOT NULL DEFAULT 10485760,
    ADD COLUMN IF NOT EXISTS attachment_max_files_per_turn INTEGER NOT NULL DEFAULT 10,
    ADD COLUMN IF NOT EXISTS attachment_max_turn_bytes BIGINT NOT NULL DEFAULT 41943040,
    -- Второй путь загрузки: браузер отдаёт байты прямо в объектное хранилище по
    -- presigned-URL, поэтому API их не буферизует и потолок может быть выше
    -- inline-лимита. Переключатель гасит этот путь там, где хранилище не
    -- отдаёт presigned PUT (свой CORS, другой бэкенд) — тогда остаётся форма.
    ADD COLUMN IF NOT EXISTS attachment_presigned_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN IF NOT EXISTS attachment_presigned_max_file_bytes BIGINT NOT NULL DEFAULT 52428800;

ALTER TABLE workspace_settings
    DROP CONSTRAINT IF EXISTS workspace_settings_attachment_max_file_bytes_check,
    ADD CONSTRAINT workspace_settings_attachment_max_file_bytes_check
        CHECK (attachment_max_file_bytes >= 1024 AND attachment_max_file_bytes <= 268435456);

ALTER TABLE workspace_settings
    DROP CONSTRAINT IF EXISTS workspace_settings_attachment_max_files_per_turn_check,
    ADD CONSTRAINT workspace_settings_attachment_max_files_per_turn_check
        CHECK (attachment_max_files_per_turn >= 1 AND attachment_max_files_per_turn <= 100);

ALTER TABLE workspace_settings
    DROP CONSTRAINT IF EXISTS workspace_settings_attachment_max_turn_bytes_check,
    ADD CONSTRAINT workspace_settings_attachment_max_turn_bytes_check
        CHECK (attachment_max_turn_bytes >= 1048576 AND attachment_max_turn_bytes <= 1073741824);

-- 1 МиБ снизу и 50 МиБ сверху: ниже первого multipart-часть бессмысленна,
-- выше второго файл уже не вход в диалог, а хранилище — для него есть задачи.
ALTER TABLE workspace_settings
    DROP CONSTRAINT IF EXISTS workspace_settings_attachment_presigned_max_file_bytes_check,
    ADD CONSTRAINT workspace_settings_attachment_presigned_max_file_bytes_check
        CHECK (attachment_presigned_max_file_bytes >= 1048576 AND attachment_presigned_max_file_bytes <= 52428800);

ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS vision_enabled BOOLEAN NOT NULL DEFAULT FALSE;

COMMIT;
