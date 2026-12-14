-- 000117_cost_display_settings.sql
-- Superadmin's cost-display modifiers. The API keeps pricing every turn in USD
-- (agent_conversation_events' turn_usage payload is untouched); these three
-- columns only decide what a member sees in the Диалоги/Прогоны lists:
--
--   * cost_currency   — the one currency shown everywhere, 'USD' or 'RUB'.
--   * cost_usd_factor — the markup on what the provider billed (dollars are
--                       bought dearer than their nominal price), so
--                       $ shown = cost_usd * cost_usd_factor.
--   * cost_rub_per_usd— the purchase price of one dollar in rubles, so
--                       ₽ shown = cost_usd * cost_rub_per_usd. NULL until the
--                       admin supplies one, which is what keeps 'RUB'
--                       unselectable (see settingssvc.UpdateCostDisplay).
--
-- There is exactly one row in workspace_settings (seeded by 000035), so the
-- ALTER backfills it with the defaults and a fresh install keeps today's
-- behaviour: dollars, factor 1.

BEGIN;

ALTER TABLE workspace_settings
    ADD COLUMN IF NOT EXISTS cost_currency TEXT NOT NULL DEFAULT 'USD',
    ADD COLUMN IF NOT EXISTS cost_usd_factor DOUBLE PRECISION NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS cost_rub_per_usd DOUBLE PRECISION;

ALTER TABLE workspace_settings
    DROP CONSTRAINT IF EXISTS workspace_settings_cost_currency_check,
    ADD CONSTRAINT workspace_settings_cost_currency_check
        CHECK (cost_currency IN ('USD', 'RUB'));

ALTER TABLE workspace_settings
    DROP CONSTRAINT IF EXISTS workspace_settings_cost_usd_factor_check,
    ADD CONSTRAINT workspace_settings_cost_usd_factor_check
        CHECK (cost_usd_factor >= 0.1 AND cost_usd_factor <= 10);

ALTER TABLE workspace_settings
    DROP CONSTRAINT IF EXISTS workspace_settings_cost_rub_per_usd_check,
    ADD CONSTRAINT workspace_settings_cost_rub_per_usd_check
        CHECK (cost_rub_per_usd IS NULL OR (cost_rub_per_usd >= 0.01 AND cost_rub_per_usd <= 100000));

COMMIT;
