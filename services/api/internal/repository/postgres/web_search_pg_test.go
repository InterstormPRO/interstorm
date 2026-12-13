package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	websearchdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/websearch"
)

// TestWebSearchSettingsRowPG runs against the disposable migrated database and is
// skipped without INTERSTORM_TEST_PG_DSN. It pins what a fake cannot: that migration
// 000124 really seeds the singleton row, that a save replaces it instead of adding
// a second one, and that the CHECKs guard the resolver's switches at the database
// level too.
func TestWebSearchSettingsRowPG(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewWebSearchRepository(db)
	ctx := context.Background()

	// A freshly migrated installation says nothing about the engine: the empty
	// provider is what makes WEB_SEARCH_PROVIDER keep working until someone
	// opens the settings form.
	fresh, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatalf("get on a migrated database: %v", err)
	}
	if !fresh.Enabled || fresh.Provider != "" || fresh.HasAPIKey() {
		t.Fatalf("fresh row = %+v, want enabled with an empty provider and no key", fresh)
	}
	if fresh.SearchPerMinute != 12 || fresh.FetchPerMinute != 12 || fresh.SavePerDay != 20 {
		t.Fatalf("fresh budgets = %+v, want the seeded 12/12/20", fresh)
	}

	actor := fx.user(false)
	key := "sealed-ciphertext"
	if err := repo.SaveSettings(ctx, &websearchdom.Settings{
		Enabled:          true,
		Provider:         websearchdom.ProviderYandex,
		YandexIndex:      "ru",
		YandexFolderID:   "folder-1",
		APIKeyCiphertext: &key,
		SearchPerMinute:  30,
		FetchPerMinute:   15,
		SavePerDay:       5,
		FallbackToDDG:    true,
		UpdatedBy:        &actor,
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	stored, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatalf("get after save: %v", err)
	}
	if stored.Provider != websearchdom.ProviderYandex || stored.YandexFolderID != "folder-1" ||
		stored.APIKeyCiphertext == nil || *stored.APIKeyCiphertext != key ||
		stored.SearchPerMinute != 30 || stored.FetchPerMinute != 15 || stored.SavePerDay != 5 ||
		!stored.FallbackToDDG {
		t.Fatalf("stored = %+v, want the whole row back", stored)
	}
	if stored.UpdatedBy == nil || *stored.UpdatedBy != actor || stored.UpdatedAt.IsZero() {
		t.Fatalf("stored = %+v, want the author and timestamp", stored)
	}

	// Saving again replaces the row: the table is a singleton, and a repository
	// that INSERTed twice would make every read ambiguous.
	later := fx.user(false)
	if err := repo.SaveSettings(ctx, &websearchdom.Settings{
		Enabled: true, Provider: websearchdom.ProviderDDG,
		SearchPerMinute: 12, FetchPerMinute: 12, SavePerDay: 20,
		UpdatedBy: &later,
	}); err != nil {
		t.Fatalf("second save: %v", err)
	}
	count := 0
	if err := db.GetContext(ctx, &count, `SELECT count(*) FROM web_search_settings`); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows = %d, want exactly one", count)
	}
	after, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatalf("get after the second save: %v", err)
	}
	// The key from the previous save is gone, because the service hands over the
	// whole row it decided to keep rather than a patch.
	if after.Provider != websearchdom.ProviderDDG || after.APIKeyCiphertext != nil {
		t.Fatalf("after = %+v, want the row replaced whole", after)
	}

	// The CHECKs are the last line of defence for the resolver's switch: an
	// engine outside the three would be read as unknown and refused at run time,
	// and an out-of-range budget would disarm the limiter it exists to feed.
	// Asserted while the row still exists — an UPDATE that matches nothing is not
	// an error.
	for _, bad := range []struct{ column, value string }{
		{"provider", "'google'"},
		{"yandex_index", "'by'"},
		{"search_per_minute", "0"},
		{"search_per_minute", "121"},
		{"save_per_day", "-1"},
		{"save_per_day", "201"},
		{"id", "FALSE"},
	} {
		if _, err := db.ExecContext(ctx,
			`UPDATE web_search_settings SET `+bad.column+` = `+bad.value); err == nil {
			t.Errorf("%s = %s accepted, want the CHECK to refuse it", bad.column, bad.value)
		}
	}

	// A missing row reads as the installation's defaults instead of an error, so a
	// stand that lost its seed still searches. The provider stays empty — naming
	// one here would outrank WEB_SEARCH_PROVIDER, which is the whole reason the
	// seeded row is empty — and the budgets come back as numbers rather than zeros,
	// because a zero save quota is the tool switched off.
	pgExec(t, db, `DELETE FROM web_search_settings`)
	missing, err := repo.GetSettings(ctx)
	if err != nil {
		t.Fatalf("get with no row: %v", err)
	}
	if !missing.Enabled || missing.Provider != "" {
		t.Fatalf("missing row = %+v, want enabled with the engine left to the environment", missing)
	}
	if missing.SearchPerMinute != websearchdom.DefaultSearchPerMinute ||
		missing.FetchPerMinute != websearchdom.DefaultFetchPerMinute ||
		missing.SavePerDay != websearchdom.DefaultSavePerDay {
		t.Fatalf("missing row budgets = %d/%d/%d, want the migration's defaults",
			missing.SearchPerMinute, missing.FetchPerMinute, missing.SavePerDay)
	}
}

// TestWebSearchAgentSwitchPG pins the two halves of migration 000125 that a fake
// cannot: the column defaults to TRUE for a row written without it, and the
// repository's INSERT names it explicitly, so the value can only come from the
// entity — which is exactly the trap the service has to avoid stepping in.
func TestWebSearchAgentSwitchPG(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewAgentRepository(db)
	ctx := context.Background()
	projectID := fx.project()
	now := time.Now()

	// Written through the repository, the value must be the entity's: the column
	// DEFAULT never applies to an INSERT that names the column.
	on := &agentdom.Agent{
		ID: uuid.New(), ProjectID: projectID,
		Name: "Web On", Handle: "web-on-" + uuid.NewString()[:8],
		AgentType:   agentdom.AgentTypeLLM,
		LLMProvider: "openai", LLMModel: "gpt", LLMAPIKeySecret: "k",
		ParallelismLimit: 1, WebEnabled: true,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.CreateAgent(ctx, on); err != nil {
		t.Fatalf("create with web enabled: %v", err)
	}
	readBack, err := repo.FindAgentByID(ctx, on.ID)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !readBack.WebEnabled {
		t.Fatal("web_enabled came back false for an agent the service built with it on")
	}

	// The switch is a kill switch: turning it off has to persist, because the
	// tools read it on every call rather than caching it at agent creation.
	off := *readBack
	off.WebEnabled = false
	if err := repo.UpdateAgent(ctx, &off); err != nil {
		t.Fatalf("update to off: %v", err)
	}
	after, err := repo.FindAgentByID(ctx, on.ID)
	if err != nil {
		t.Fatalf("read after update: %v", err)
	}
	if after.WebEnabled {
		t.Fatal("web_enabled still true after being turned off")
	}
	if ok, err := NewAgentWebGate(db).AgentMayUseWeb(ctx, on.ID); err != nil || ok {
		t.Fatalf("gate = %v, %v; want the switch honoured", ok, err)
	}
	// A revoked key (soft-deleted account) must not keep searching either.
	pgExec(t, db, `UPDATE accounts SET deleted_at = NOW() WHERE id = $1`, on.ID)
	if ok, err := NewAgentWebGate(db).AgentMayUseWeb(ctx, on.ID); err != nil || ok {
		t.Fatalf("gate for a deleted agent = %v, %v; want false", ok, err)
	}

	// A row written by anything that does not name the column (a fixture, a
	// future repository, a manual repair) still gets web access.
	fixture := fx.agent(&projectID, false)
	var byDefault bool
	if err := db.QueryRowContext(ctx, `SELECT web_enabled FROM agents WHERE id = $1`, fixture).Scan(&byDefault); err != nil {
		t.Fatalf("read the default: %v", err)
	}
	if !byDefault {
		t.Fatal("web_enabled defaulted to false, want true so an untouched agent keeps working")
	}
	// NOT NULL: the tools compare the flag directly, and a null would read as
	// "off" through every driver without ever failing loudly.
	if _, err := db.ExecContext(ctx, `UPDATE agents SET web_enabled = NULL WHERE id = $1`, fixture); err == nil {
		t.Fatal("web_enabled accepted NULL, want NOT NULL")
	}
}
