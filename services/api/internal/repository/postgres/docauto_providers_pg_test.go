package postgres

import (
	"context"
	"testing"

	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// TestDocautoProviderSettingsRow runs against the disposable migrated database
// and is skipped without INTERSTORM_TEST_PG_DSN. It pins what a fake cannot: that
// migration 000123 really seeds the singleton row, that 000126 left it readable
// with the shipped defaults, that a save replaces it instead of adding a second
// one, and that the source CHECK guards the resolver's switch at the database
// level too.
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
	// Migration 000126 added the tiers the same way 000123 added the model: every
	// source defaults to env and every timeout to 0, so a database that was only
	// upgraded reads as the installation it already was.
	if fresh.WorkerSource != docautodom.ProviderSourceEnv || fresh.OCRSource != docautodom.ProviderSourceEnv ||
		fresh.VisionSource != docautodom.ProviderSourceEnv {
		t.Fatalf("fresh tier sources = %q/%q/%q, want env on all three", fresh.WorkerSource, fresh.OCRSource, fresh.VisionSource)
	}
	if fresh.WorkerTimeoutSeconds != 0 || fresh.OCRTimeoutSeconds != 0 || fresh.VisionTimeoutSeconds != 0 || fresh.ExtractTimeoutSeconds != 0 {
		t.Fatalf("fresh timeouts = %+v, want 0 meaning the environment's", fresh)
	}
	if fresh.MinAvgConfidence != docautodom.DefaultMinAvgConfidence ||
		fresh.MaxLowConfidenceShare != docautodom.DefaultMaxLowConfidenceShare ||
		fresh.MinWordCount != docautodom.DefaultMinWordCount {
		t.Fatalf("fresh thresholds = %v/%v/%v, want the shipped gate",
			fresh.MinAvgConfidence, fresh.MaxLowConfidenceShare, fresh.MinWordCount)
	}

	actor := fx.user(false)
	key := "sealed-ciphertext"
	workerToken := "sealed-worker-token"
	ocrKey := "sealed-ocr-key"
	visionKey := "sealed-vision-key"
	if err := repo.SaveProviderSettings(ctx, &docautodom.ProviderSettings{
		ExtractSource:           docautodom.ProviderSourceOwn,
		ExtractBaseURL:          "https://llm.internal/v1",
		ExtractModel:            "row-model",
		ExtractAPIKeyCiphertext: &key,
		ExtractTimeoutSeconds:   120,
		WorkerSource:            docautodom.ProviderSourceOwn,
		WorkerURL:               "http://doc-worker:8080",
		WorkerTokenCiphertext:   &workerToken,
		WorkerTimeoutSeconds:    45,
		OCRSource:               docautodom.ProviderSourceOwn,
		OCREndpoint:             "https://ocr.example/v1",
		OCRAPIKeyCiphertext:     &ocrKey,
		OCRFolderID:             "folder-of-another-account",
		OCRModel:                "page",
		OCRTimeoutSeconds:       90,
		VisionSource:            docautodom.ProviderSourceExtraction,
		VisionAPIKeyCiphertext:  &visionKey,
		VisionModel:             "vision-model",
		VisionTimeoutSeconds:    60,
		MinAvgConfidence:        0.750,
		MaxLowConfidenceShare:   0.100,
		MinWordCount:            12,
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
	// The four secrets are four columns. A repository that collapsed them into one
	// would let the panel erase the worker's token by clearing the OCR key.
	if stored.WorkerTokenCiphertext == nil || *stored.WorkerTokenCiphertext != workerToken ||
		stored.OCRAPIKeyCiphertext == nil || *stored.OCRAPIKeyCiphertext != ocrKey ||
		stored.VisionAPIKeyCiphertext == nil || *stored.VisionAPIKeyCiphertext != visionKey {
		t.Fatalf("stored = %+v, want each tier's own sealed secret", stored)
	}
	if stored.WorkerSource != docautodom.ProviderSourceOwn || stored.WorkerURL != "http://doc-worker:8080" ||
		stored.OCRFolderID != "folder-of-another-account" || stored.OCRModel != "page" ||
		stored.VisionSource != docautodom.ProviderSourceExtraction || stored.VisionModel != "vision-model" {
		t.Fatalf("stored tiers = %+v, want every tier column written and read", stored)
	}
	if stored.WorkerTimeoutSeconds != 45 || stored.OCRTimeoutSeconds != 90 || stored.VisionTimeoutSeconds != 60 ||
		stored.ExtractTimeoutSeconds != 120 {
		t.Fatalf("stored timeouts = %+v, want the seconds back", stored)
	}
	if stored.MinAvgConfidence != 0.750 || stored.MaxLowConfidenceShare != 0.100 || stored.MinWordCount != 12 {
		t.Fatalf("stored thresholds = %v/%v/%v, want NUMERIC(4,3) to round-trip",
			stored.MinAvgConfidence, stored.MaxLowConfidenceShare, stored.MinWordCount)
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
	// A save writes the whole row: the keys from the previous one are gone, because
	// the service always hands over the value it decided to keep.
	if after.ExtractSource != docautodom.ProviderSourceMeetings || after.ExtractAPIKeyCiphertext != nil {
		t.Fatalf("after = %+v, want the row replaced whole", after)
	}
	if after.WorkerTokenCiphertext != nil || after.OCRAPIKeyCiphertext != nil || after.VisionAPIKeyCiphertext != nil {
		t.Fatalf("after = %+v, want every tier secret erased with the row it belonged to", after)
	}
	// A struct that named no tier source arrives as the empty string, and the
	// columns have no CHECK for it. providerSource writes env instead, so a save
	// from code that only knows about the model cannot fail on a tier it never
	// touched.
	if after.WorkerSource != docautodom.ProviderSourceEnv || after.OCRSource != docautodom.ProviderSourceEnv ||
		after.VisionSource != docautodom.ProviderSourceEnv {
		t.Fatalf("after tiers = %q/%q/%q, want the unnamed sources stored as env",
			after.WorkerSource, after.OCRSource, after.VisionSource)
	}
	if after.MinAvgConfidence != 0 || after.MinWordCount != 0 {
		t.Fatalf("after thresholds = %v/%d, want the zeros the caller handed over",
			after.MinAvgConfidence, after.MinWordCount)
	}
	if after.UpdatedBy == nil || *after.UpdatedBy != later {
		t.Fatalf("after = %+v, want the new author", after)
	}

	// The CHECK is the last line of defence for the resolver's switch: a source
	// outside the ones it knows would be read as "unknown" and refused at run time.
	for _, column := range []string{"extract_source", "worker_source", "ocr_source", "vision_source"} {
		if _, err := db.ExecContext(ctx,
			`UPDATE docauto_provider_settings SET `+column+` = 'whichever'`); err == nil {
			t.Fatalf("%s accepted an unknown source, want the CHECK to refuse it", column)
		}
	}
	// 'extraction' belongs to vision alone: it borrows the extraction provider's
	// endpoint, a thing neither the worker nor the OCR engine has to borrow.
	if _, err := db.ExecContext(ctx,
		`UPDATE docauto_provider_settings SET vision_source = 'extraction'`); err != nil {
		t.Fatalf("vision_source = extraction: %v, want it accepted", err)
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE docauto_provider_settings SET worker_source = 'extraction'`); err == nil {
		t.Fatal("worker_source accepted extraction, want the CHECK to refuse it")
	}
}
