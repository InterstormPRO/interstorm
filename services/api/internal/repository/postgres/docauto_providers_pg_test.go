package postgres

import (
	"context"
	"testing"

	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
)

// TestDocautoProviderSettingsRow runs against the disposable migrated database
// and is skipped without PACA_TEST_PG_DSN. It pins what a fake cannot: that
// migration 000123 really seeds the singleton row, that a save replaces it
// instead of adding a second one, and that the source CHECK guards the resolver's
// switch at the database level too.
func TestDocautoProviderSettingsRow(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewDocautoProviderRepository(db)
	ctx := context.Background()

	// A freshly migrated installation reads as "keep using the environment", so
	// the parse blocks behave exactly as they did before this table existed.
	fresh, err := repo.GetProviderSettings(ctx)
	if err != nil {
		t.Fatalf("get on a migrated database: %v", err)
	}
	if fresh.ExtractSource != docautodom.ProviderSourceEnv || fresh.HasAPIKey() {
		t.Fatalf("fresh row = %+v, want source env with no key", fresh)
	}

	actor := fx.user(false)
	key := "sealed-ciphertext"
	if err := repo.SaveProviderSettings(ctx, &docautodom.ProviderSettings{
		ExtractSource:           docautodom.ProviderSourceOwn,
		ExtractBaseURL:          "https://llm.internal/v1",
		ExtractModel:            "row-model",
		ExtractAPIKeyCiphertext: &key,
		UpdatedBy:               &actor,
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	stored, err := repo.GetProviderSettings(ctx)
	if err != nil {
		t.Fatalf("get after save: %v", err)
	}
	if stored.ExtractSource != docautodom.ProviderSourceOwn || stored.ExtractBaseURL != "https://llm.internal/v1" ||
		stored.ExtractModel != "row-model" || stored.ExtractAPIKeyCiphertext == nil || *stored.ExtractAPIKeyCiphertext != key {
		t.Fatalf("stored = %+v, want the whole row back", stored)
	}
	if stored.UpdatedBy == nil || *stored.UpdatedBy != actor || stored.UpdatedAt.IsZero() {
		t.Fatalf("stored = %+v, want the author and timestamp", stored)
	}

	// Saving again replaces the row instead of adding a second one: the table is
	// a singleton, and a repository that INSERTed twice would make the read
	// ambiguous.
	later := fx.user(false)
	again := &docautodom.ProviderSettings{ExtractSource: docautodom.ProviderSourceMeetings, UpdatedBy: &later}
	if err := repo.SaveProviderSettings(ctx, again); err != nil {
		t.Fatalf("second save: %v", err)
	}
	count := 0
	if err := db.GetContext(ctx, &count, `SELECT count(*) FROM docauto_provider_settings`); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows = %d, want exactly one", count)
	}
	after, err := repo.GetProviderSettings(ctx)
	if err != nil {
		t.Fatalf("get after the second save: %v", err)
	}
	// A save writes the whole row: the key from the previous one is gone, because
	// the service always hands over the value it decided to keep.
	if after.ExtractSource != docautodom.ProviderSourceMeetings || after.ExtractAPIKeyCiphertext != nil {
		t.Fatalf("after = %+v, want the row replaced whole", after)
	}
	if after.UpdatedBy == nil || *after.UpdatedBy != later {
		t.Fatalf("after = %+v, want the new author", after)
	}

	// The CHECK is the last line of defence for the resolver's switch: a source
	// outside the three would be read as "unknown" and refused at run time.
	if _, err := db.ExecContext(ctx,
		`UPDATE docauto_provider_settings SET extract_source = 'whichever'`); err == nil {
		t.Fatal("an unknown extraction source was accepted, want the CHECK to refuse it")
	}
}
