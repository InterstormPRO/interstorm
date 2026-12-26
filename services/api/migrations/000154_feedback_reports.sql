-- 000154_feedback_reports.sql
-- Отчёт об ошибке письмом: настройки собственного SMTP и очередь писем.
--
-- feedback_settings — singleton-строка, которую суперадмин заполняет во вкладке
-- «Обратная связь» настроек: свой SMTP-сервер и список адресов, куда слать
-- отчёты. Модуль отдельный от почтового сервис-деска: одно письмо на всю
-- систему, а не почтовый ящик проекта. smtp_password_ciphertext — шифртекст
-- (ENCRYPTION_KEY), как у остальных секретов-настроек; NULL значит «пароль не
-- задан».
--
-- feedback_reports — очередь и журнал: отчёт, принятый от клиента, сначала
-- ложится сюда, а фоновый воркер отправляет его письмом с повторами. Статус
-- pending → sending → sent | failed; payload — снимок отчёта вместе с логом
-- клиента и вырезкой серверных логов по request_id. Частичный индекс держит
-- выборку очереди дешёвой, индекс по автору — подсчёт часового лимита.

BEGIN;

CREATE TABLE IF NOT EXISTS feedback_settings (
    id                       BOOLEAN     PRIMARY KEY DEFAULT TRUE CHECK (id),
    smtp_host                TEXT        NOT NULL DEFAULT '',
    smtp_port                INTEGER     NOT NULL DEFAULT 587,
    smtp_username            TEXT        NOT NULL DEFAULT '',
    smtp_password_ciphertext TEXT,
    from_address             TEXT        NOT NULL DEFAULT '',
    from_name                TEXT        NOT NULL DEFAULT '',
    to_addresses             TEXT        NOT NULL DEFAULT '',
    updated_by               UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO feedback_settings (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS feedback_reports (
    id                  UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    reporter_account_id UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    project_id          UUID        REFERENCES projects(id) ON DELETE SET NULL,
    title               TEXT        NOT NULL DEFAULT '',
    payload             JSONB       NOT NULL DEFAULT '{}'::jsonb,
    status              TEXT        NOT NULL DEFAULT 'pending'
        CONSTRAINT ck_feedback_reports_status CHECK (status IN ('pending', 'sending', 'sent', 'failed')),
    attempts            INTEGER     NOT NULL DEFAULT 0,
    last_error          TEXT,
    next_attempt_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sent_at             TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_feedback_reports_due
    ON feedback_reports (status, next_attempt_at)
    WHERE status IN ('pending', 'sending');

CREATE INDEX IF NOT EXISTS idx_feedback_reports_reporter_created
    ON feedback_reports (reporter_account_id, created_at DESC);

COMMIT;
