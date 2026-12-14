-- 000129_mail_oauth_applications.sql
-- The OAuth application each mail provider's consent flow runs against.
--
-- One row per provider, keyed by the provider id the build already speaks
-- (mailbox.Profiles). It is deliberately NOT a singleton like
-- image_provider_settings (000111) or docauto_provider_settings (000123): a
-- workspace talks to several providers at once and each needs its own client
-- id and secret.
--
-- There is no environment-variable fallback for these values. The drive
-- connector's DRIVE_OAUTH_* variables produced a feature that looked broken
-- until someone edited a compose file, and the same registration is entered
-- once in the web interface instead — by an admin or a superadmin, under the
-- settings:write action the neighbouring provider panels already use — and
-- every mailbox of that provider then runs against it.
--
-- The secret is stored sealed (internal/platform/secret) and never returned by
-- the API; only "a secret is stored" reaches the settings page. The client id,
-- the redirect URI and the endpoints are not secret and are returned, so the
-- page can show what is registered rather than make someone guess.
--
-- No CHECK on provider: the set of providers is the build's business, and a
-- CHECK would turn a downgrade into a stuck migration rather than a readable
-- error — the same reasoning as drive_connections in 000115.

BEGIN;

CREATE TABLE IF NOT EXISTS mail_oauth_applications (
    provider      TEXT        PRIMARY KEY,
    client_id     TEXT        NOT NULL DEFAULT '',
    -- Ciphertext from internal/platform/secret, or plaintext when the
    -- deployment runs without ENCRYPTION_KEY. NULL means no secret is stored,
    -- which is also what makes the provider's consent flow unavailable.
    client_secret TEXT,
    -- The callback URI registered at the provider. It has to match character
    -- for character, so the API hands out the exact URI it will send and the
    -- page shows it for copying. Empty means "derive it from the
    -- installation's own public address"; it is set when that address is not
    -- the one the provider sees.
    redirect_url  TEXT        NOT NULL DEFAULT '',
    -- Empty means "the provider's built-in endpoint". Each is an override, so
    -- a tenant can point the flow somewhere of its own; the outbound guard
    -- still refuses private hosts unless the operator allowlisted them.
    authorize_url TEXT        NOT NULL DEFAULT '',
    token_url     TEXT        NOT NULL DEFAULT '',
    -- Empty means "the scopes this provider needs by default". Some providers
    -- grant a scope only in their application settings and reject it when it
    -- is asked for in the request, which is why this is a list and not a
    -- single string. JSONB and not a Postgres array because the driver in use
    -- (pgx v5 through database/sql) hands an array column over as a plain
    -- string — the same reason mail_mailboxes.folders is JSONB.
    scopes        JSONB       NOT NULL DEFAULT '[]',
    updated_by    UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- No rows are seeded. An absent row is the fact "this provider has no
-- application", which the connect dialog has to be able to state; a seeded
-- empty row would be indistinguishable from one nobody has filled in yet.

COMMIT;