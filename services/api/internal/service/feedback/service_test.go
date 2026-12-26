package feedbacksvc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	feedbackdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/feedback"
	userdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/user"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/logger"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/systemmail"
)

type stubSettingsRepo struct {
	stored  *feedbackdom.Settings
	saved   *feedbackdom.Settings
	getErr  error
	saveErr error
}

func (r *stubSettingsRepo) GetFeedbackSettings(ctx context.Context) (*feedbackdom.Settings, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	if r.stored == nil {
		return nil, nil
	}
	out := *r.stored
	out.ToAddresses = append([]string(nil), r.stored.ToAddresses...)
	return &out, nil
}

func (r *stubSettingsRepo) SaveFeedbackSettings(ctx context.Context, s *feedbackdom.Settings) error {
	if r.saveErr != nil {
		return r.saveErr
	}
	r.saved = s
	out := *s
	out.ToAddresses = append([]string(nil), s.ToAddresses...)
	r.stored = &out
	return nil
}

type stubReportRepo struct {
	created       *feedbackdom.Report
	recent        int
	createErr     error
	countErr      error
	countReporter uuid.UUID
	countSince    time.Time
}

func (r *stubReportRepo) CreateFeedbackReport(ctx context.Context, report *feedbackdom.Report) error {
	if r.createErr != nil {
		return r.createErr
	}
	r.created = report
	return nil
}

func (r *stubReportRepo) ClaimFeedbackReport(ctx context.Context, staleAfter time.Duration) (*feedbackdom.Report, error) {
	return nil, nil
}

func (r *stubReportRepo) MarkFeedbackReportSent(ctx context.Context, id uuid.UUID) error {
	return nil
}

func (r *stubReportRepo) MarkFeedbackReportFailed(ctx context.Context, id uuid.UUID, attempts int, reason string, retryAt time.Time, final bool) error {
	return nil
}

func (r *stubReportRepo) CountRecentFeedbackReports(ctx context.Context, reporterID uuid.UUID, since time.Time) (int, error) {
	r.countReporter = reporterID
	r.countSince = since
	return r.recent, r.countErr
}

type stubUsers struct {
	user     *userdom.User
	err      error
	lookedUp uuid.UUID
}

func (u *stubUsers) FindByID(ctx context.Context, id uuid.UUID) (*userdom.User, error) {
	u.lookedUp = id
	if u.err != nil {
		return nil, u.err
	}
	return u.user, nil
}

func testEncryptor(t *testing.T) *secret.Encryptor {
	t.Helper()
	enc, err := secret.NewEncryptor(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatalf("new encryptor: %v", err)
	}
	return enc
}

func newTestService(t *testing.T, enc *secret.Encryptor) (*Service, *stubSettingsRepo, *stubReportRepo, *stubUsers) {
	t.Helper()
	settings := &stubSettingsRepo{stored: &feedbackdom.Settings{}}
	reports := &stubReportRepo{}
	users := &stubUsers{}
	svc := New(settings, reports, enc, nil, nil, users)
	return svc, settings, reports, users
}

func readySettings() *feedbackdom.Settings {
	return &feedbackdom.Settings{
		SMTPHost:     "smtp.example.com",
		SMTPPort:     587,
		SMTPUsername: "bot",
		FromAddress:  "noreply@example.com",
		FromName:     "Interstorm PRO",
		ToAddresses:  []string{"admin@example.com", "ops@example.com"},
		UpdatedAt:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func ptr[T any](v T) *T {
	return &v
}

func TestSettingsHidesPasswordButKeepsSetFlag(t *testing.T) {
	svc, settings, _, _ := newTestService(t, nil)
	sealed := "sealed-password"
	settings.stored = readySettings()
	settings.stored.SMTPPasswordCiphertext = &sealed

	got, err := svc.Settings(context.Background())
	if err != nil {
		t.Fatalf("Settings: %v", err)
	}
	if !got.PasswordSet {
		t.Fatal("expected PasswordSet to be true")
	}
	if got.SMTPPasswordCiphertext != nil {
		t.Fatalf("expected the ciphertext to be hidden, got %q", *got.SMTPPasswordCiphertext)
	}
	if settings.stored.SMTPPasswordCiphertext == nil || *settings.stored.SMTPPasswordCiphertext != sealed {
		t.Fatal("expected the stored row to stay untouched")
	}
}

func TestSettingsPropagatesRepositoryError(t *testing.T) {
	svc, settings, _, _ := newTestService(t, nil)
	settings.getErr = errors.New("db down")
	if _, err := svc.Settings(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestUpdateSettingsNormalizesAndStores(t *testing.T) {
	svc, settings, _, _ := newTestService(t, testEncryptor(t))
	sealed := "sealed-password"
	settings.stored = readySettings()
	settings.stored.SMTPPasswordCiphertext = &sealed
	actor := uuid.New()

	updated, err := svc.UpdateSettings(context.Background(), feedbackdom.SettingsInput{
		SMTPHost:     " smtp.example.com ",
		SMTPPort:     2525,
		SMTPUsername: " bot ",
		Password:     nil,
		FromAddress:  "Interstorm PRO <noreply@example.com>",
		FromName:     " Interstorm PRO ",
		ToAddresses:  []string{"Admin@Example.com ", "admin@example.com", "ops@example.com"},
	}, actor)
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if updated.SMTPHost != "smtp.example.com" || updated.SMTPPort != 2525 || updated.SMTPUsername != "bot" {
		t.Fatalf("unexpected server fields: %+v", updated)
	}
	if updated.FromAddress != "noreply@example.com" || updated.FromName != "Interstorm PRO" {
		t.Fatalf("unexpected sender fields: %q / %q", updated.FromAddress, updated.FromName)
	}
	if len(updated.ToAddresses) != 2 {
		t.Fatalf("expected deduplicated recipients, got %v", updated.ToAddresses)
	}
	if !strings.EqualFold(updated.ToAddresses[0], "admin@example.com") || updated.ToAddresses[1] != "ops@example.com" {
		t.Fatalf("unexpected recipients: %v", updated.ToAddresses)
	}
	if !updated.PasswordSet || updated.SMTPPasswordCiphertext != nil {
		t.Fatalf("expected a hidden password with PasswordSet, got %+v", updated)
	}
	if updated.UpdatedBy == nil || *updated.UpdatedBy != actor {
		t.Fatalf("expected UpdatedBy=%s, got %v", actor, updated.UpdatedBy)
	}
	if settings.saved == nil {
		t.Fatal("expected the settings to be saved")
	}
	if settings.saved.SMTPPasswordCiphertext == nil || *settings.saved.SMTPPasswordCiphertext != sealed {
		t.Fatal("expected the stored password to be kept when Password is nil")
	}
	if settings.saved.UpdatedBy == nil || *settings.saved.UpdatedBy != actor {
		t.Fatal("expected Saved UpdatedBy to point at the actor")
	}
}

func TestUpdateSettingsRejectsInvalidForm(t *testing.T) {
	validInput := func() feedbackdom.SettingsInput {
		return feedbackdom.SettingsInput{
			SMTPHost:     "smtp.example.com",
			SMTPPort:     587,
			SMTPUsername: "bot",
			FromAddress:  "noreply@example.com",
			ToAddresses:  []string{"admin@example.com"},
		}
	}
	cases := []struct {
		name   string
		mutate func(*feedbackdom.SettingsInput)
	}{
		{"empty host", func(in *feedbackdom.SettingsInput) { in.SMTPHost = "  " }},
		{"host with scheme", func(in *feedbackdom.SettingsInput) { in.SMTPHost = "smtp://example.com" }},
		{"host with slash", func(in *feedbackdom.SettingsInput) { in.SMTPHost = "smtp.example.com/send" }},
		{"port zero", func(in *feedbackdom.SettingsInput) { in.SMTPPort = 0 }},
		{"port too high", func(in *feedbackdom.SettingsInput) { in.SMTPPort = 70000 }},
		{"empty from", func(in *feedbackdom.SettingsInput) { in.FromAddress = " " }},
		{"malformed from", func(in *feedbackdom.SettingsInput) { in.FromAddress = "not-an-email" }},
		{"no recipients", func(in *feedbackdom.SettingsInput) { in.ToAddresses = nil }},
		{"malformed recipient", func(in *feedbackdom.SettingsInput) { in.ToAddresses = []string{"bad"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, settings, _, _ := newTestService(t, nil)
			settings.stored = readySettings()
			in := validInput()
			tc.mutate(&in)
			if _, err := svc.UpdateSettings(context.Background(), in, uuid.New()); !errors.Is(err, feedbackdom.ErrInvalidSettings) {
				t.Fatalf("expected ErrInvalidSettings, got %v", err)
			}
			if settings.saved != nil {
				t.Fatal("expected nothing to be saved")
			}
		})
	}
}

func TestUpdateSettingsPasswordConventions(t *testing.T) {
	t.Run("new password is encrypted", func(t *testing.T) {
		enc := testEncryptor(t)
		svc, settings, _, _ := newTestService(t, enc)
		settings.stored = readySettings()
		in := feedbackdom.SettingsInput{
			SMTPHost:    "smtp.example.com",
			SMTPPort:    587,
			FromAddress: "noreply@example.com",
			ToAddresses: []string{"admin@example.com"},
			Password:    ptr("fresh-secret"),
		}
		updated, err := svc.UpdateSettings(context.Background(), in, uuid.New())
		if err != nil {
			t.Fatalf("UpdateSettings: %v", err)
		}
		if !updated.PasswordSet || updated.SMTPPasswordCiphertext != nil {
			t.Fatalf("expected a hidden set password, got %+v", updated)
		}
		stored := settings.saved.SMTPPasswordCiphertext
		if stored == nil || *stored == "fresh-secret" {
			t.Fatalf("expected ciphertext, got %v", stored)
		}
		if plain, err := enc.Decrypt(*stored); err != nil || plain != "fresh-secret" {
			t.Fatalf("expected the stored ciphertext to decrypt to the new password, got %q (%v)", plain, err)
		}
	})

	for _, blank := range []string{"", "   "} {
		t.Run(fmt.Sprintf("blank %q clears the stored password", blank), func(t *testing.T) {
			svc, settings, _, _ := newTestService(t, testEncryptor(t))
			sealed := "sealed-password"
			settings.stored = readySettings()
			settings.stored.SMTPPasswordCiphertext = &sealed
			in := feedbackdom.SettingsInput{
				SMTPHost:    "smtp.example.com",
				SMTPPort:    587,
				FromAddress: "noreply@example.com",
				ToAddresses: []string{"admin@example.com"},
				Password:    ptr(blank),
			}
			updated, err := svc.UpdateSettings(context.Background(), in, uuid.New())
			if err != nil {
				t.Fatalf("UpdateSettings: %v", err)
			}
			if updated.PasswordSet {
				t.Fatal("expected PasswordSet to be false after clearing")
			}
			if settings.saved.SMTPPasswordCiphertext != nil {
				t.Fatal("expected the stored ciphertext to be cleared")
			}
		})
	}

	t.Run("nil keeps the stored password", func(t *testing.T) {
		svc, settings, _, _ := newTestService(t, testEncryptor(t))
		sealed := "sealed-password"
		settings.stored = readySettings()
		settings.stored.SMTPPasswordCiphertext = &sealed
		in := feedbackdom.SettingsInput{
			SMTPHost:    "smtp.example.com",
			SMTPPort:    587,
			FromAddress: "noreply@example.com",
			ToAddresses: []string{"admin@example.com"},
		}
		updated, err := svc.UpdateSettings(context.Background(), in, uuid.New())
		if err != nil {
			t.Fatalf("UpdateSettings: %v", err)
		}
		if !updated.PasswordSet {
			t.Fatal("expected PasswordSet to stay true")
		}
		if settings.saved.SMTPPasswordCiphertext == nil || *settings.saved.SMTPPasswordCiphertext != sealed {
			t.Fatal("expected the stored ciphertext to be kept")
		}
	})

	t.Run("new password without encryption key is refused", func(t *testing.T) {
		svc, settings, _, _ := newTestService(t, nil)
		settings.stored = readySettings()
		in := feedbackdom.SettingsInput{
			SMTPHost:    "smtp.example.com",
			SMTPPort:    587,
			FromAddress: "noreply@example.com",
			ToAddresses: []string{"admin@example.com"},
			Password:    ptr("fresh-secret"),
		}
		_, err := svc.UpdateSettings(context.Background(), in, uuid.New())
		if !errors.Is(err, feedbackdom.ErrEncryptionUnavailable) {
			t.Fatalf("expected ErrEncryptionUnavailable, got %v", err)
		}
		if settings.saved != nil {
			t.Fatal("expected nothing to be saved")
		}
	})

	t.Run("save error is propagated", func(t *testing.T) {
		svc, settings, _, _ := newTestService(t, nil)
		settings.stored = readySettings()
		settings.stored.SMTPPasswordCiphertext = ptr("sealed")
		settings.saveErr = errors.New("write failed")
		in := feedbackdom.SettingsInput{
			SMTPHost:    "smtp.example.com",
			SMTPPort:    587,
			FromAddress: "noreply@example.com",
			ToAddresses: []string{"admin@example.com"},
		}
		if _, err := svc.UpdateSettings(context.Background(), in, uuid.New()); err == nil {
			t.Fatal("expected a save error")
		}
	})
}

func TestTestSettingsMergesFormOverStored(t *testing.T) {
	enc := testEncryptor(t)
	sealed, err := enc.Encrypt("stored-pass")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	svc, settings, _, _ := newTestService(t, enc)
	settings.stored = readySettings()
	settings.stored.SMTPPasswordCiphertext = &sealed

	var gotCfg systemmail.Config
	var gotMsg systemmail.Message
	svc.send = func(ctx context.Context, cfg systemmail.Config, msg systemmail.Message) error {
		gotCfg = cfg
		gotMsg = msg
		return nil
	}
	base := time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)
	calls := 0
	svc.now = func() time.Time {
		calls++
		if calls == 1 {
			return base
		}
		return base.Add(150 * time.Millisecond)
	}

	res, err := svc.TestSettings(context.Background(), feedbackdom.SettingsInput{})
	if err != nil {
		t.Fatalf("TestSettings: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected OK=true, got %+v", res)
	}
	if res.LatencyMS != 150 {
		t.Fatalf("expected latency 150ms, got %d", res.LatencyMS)
	}
	if !strings.Contains(res.Detail, "smtp.example.com:587") || !strings.Contains(res.Detail, "2 recipient(s)") {
		t.Fatalf("unexpected detail: %q", res.Detail)
	}
	if gotCfg.Host != "smtp.example.com" || gotCfg.Port != 587 || gotCfg.Username != "bot" ||
		gotCfg.Password != "stored-pass" || gotCfg.From != "noreply@example.com" ||
		gotCfg.FromName != "Interstorm PRO" || gotCfg.Timeout != smtpTimeout {
		t.Fatalf("unexpected mail config: %+v", gotCfg)
	}
	if gotMsg.Subject != "[Interstorm PRO] Feedback SMTP test" {
		t.Fatalf("unexpected subject: %q", gotMsg.Subject)
	}
	if len(gotMsg.To) != 2 || gotMsg.To[0].Addr != "admin@example.com" || gotMsg.To[1].Addr != "ops@example.com" {
		t.Fatalf("unexpected recipients: %+v", gotMsg.To)
	}
	for _, want := range []string{"smtp.example.com:587", "From: noreply@example.com", "2026-02-01T10:00:00Z"} {
		if !strings.Contains(gotMsg.Text, want) {
			t.Fatalf("test letter missing %q:\n%s", want, gotMsg.Text)
		}
	}
}

func TestTestSettingsFormOverridesStored(t *testing.T) {
	enc := testEncryptor(t)
	sealed, err := enc.Encrypt("stored-pass")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	svc, settings, _, _ := newTestService(t, enc)
	settings.stored = readySettings()
	settings.stored.SMTPPasswordCiphertext = &sealed

	var gotCfg systemmail.Config
	var gotMsg systemmail.Message
	svc.send = func(ctx context.Context, cfg systemmail.Config, msg systemmail.Message) error {
		gotCfg = cfg
		gotMsg = msg
		return nil
	}

	_, err = svc.TestSettings(context.Background(), feedbackdom.SettingsInput{
		SMTPHost:     " smtp2.example.com ",
		SMTPPort:     2525,
		SMTPUsername: "robot",
		Password:     ptr("form-pass"),
		FromAddress:  "alerts@example.com",
		FromName:     "",
		ToAddresses:  []string{"ops2@example.com"},
	})
	if err != nil {
		t.Fatalf("TestSettings: %v", err)
	}
	if gotCfg.Host != "smtp2.example.com" || gotCfg.Port != 2525 || gotCfg.Username != "robot" ||
		gotCfg.Password != "form-pass" || gotCfg.From != "alerts@example.com" || gotCfg.FromName != "Interstorm PRO" {
		t.Fatalf("unexpected mail config: %+v", gotCfg)
	}
	if len(gotMsg.To) != 1 || gotMsg.To[0].Addr != "ops2@example.com" {
		t.Fatalf("unexpected recipients: %+v", gotMsg.To)
	}
}

func TestTestSettingsBlankPasswordMeansNoPassword(t *testing.T) {
	enc := testEncryptor(t)
	sealed, err := enc.Encrypt("stored-pass")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	svc, settings, _, _ := newTestService(t, enc)
	settings.stored = readySettings()
	settings.stored.SMTPPasswordCiphertext = &sealed

	var gotCfg systemmail.Config
	svc.send = func(ctx context.Context, cfg systemmail.Config, msg systemmail.Message) error {
		gotCfg = cfg
		return nil
	}
	if _, err := svc.TestSettings(context.Background(), feedbackdom.SettingsInput{Password: ptr("")}); err != nil {
		t.Fatalf("TestSettings: %v", err)
	}
	if gotCfg.Password != "" {
		t.Fatalf("expected an empty password, got %q", gotCfg.Password)
	}
}

func TestTestSettingsDefaultsPortTo587(t *testing.T) {
	svc, _, _, _ := newTestService(t, nil)
	var gotCfg systemmail.Config
	svc.send = func(ctx context.Context, cfg systemmail.Config, msg systemmail.Message) error {
		gotCfg = cfg
		return nil
	}
	_, err := svc.TestSettings(context.Background(), feedbackdom.SettingsInput{
		SMTPHost:    "smtp.example.com",
		FromAddress: "noreply@example.com",
		ToAddresses: []string{"admin@example.com"},
	})
	if err != nil {
		t.Fatalf("TestSettings: %v", err)
	}
	if gotCfg.Port != defaultSMTPPort || gotCfg.Password != "" {
		t.Fatalf("expected the default port and no password, got %+v", gotCfg)
	}
}

func TestTestSettingsReportsMailFailureInline(t *testing.T) {
	svc, settings, _, _ := newTestService(t, testEncryptor(t))
	settings.stored = readySettings()
	svc.send = func(ctx context.Context, cfg systemmail.Config, msg systemmail.Message) error {
		return errors.New("535 authentication failed")
	}
	res, err := svc.TestSettings(context.Background(), feedbackdom.SettingsInput{})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.OK {
		t.Fatalf("expected OK=false, got %+v", res)
	}
	if !strings.Contains(res.Detail, "535 authentication failed") {
		t.Fatalf("unexpected detail: %q", res.Detail)
	}
}

func TestTestSettingsValidatesMergedForm(t *testing.T) {
	svc, _, _, _ := newTestService(t, nil)
	if _, err := svc.TestSettings(context.Background(), feedbackdom.SettingsInput{}); !errors.Is(err, feedbackdom.ErrInvalidSettings) {
		t.Fatalf("expected ErrInvalidSettings, got %v", err)
	}
}

func TestReady(t *testing.T) {
	cases := []struct {
		name   string
		stored *feedbackdom.Settings
		want   bool
	}{
		{"no row", nil, false},
		{"empty row", &feedbackdom.Settings{}, false},
		{"host only", &feedbackdom.Settings{SMTPHost: "smtp.example.com"}, false},
		{"no recipients", &feedbackdom.Settings{
			SMTPHost: "smtp.example.com", SMTPPort: 587, FromAddress: "noreply@example.com",
		}, false},
		{"no port", &feedbackdom.Settings{
			SMTPHost: "smtp.example.com", FromAddress: "noreply@example.com", ToAddresses: []string{"admin@example.com"},
		}, false},
		{"complete", readySettings(), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, settings, _, _ := newTestService(t, nil)
			settings.stored = tc.stored
			if got := svc.Ready(context.Background()); got != tc.want {
				t.Fatalf("Ready: want %v, got %v", tc.want, got)
			}
		})
	}
	t.Run("repository error", func(t *testing.T) {
		svc, settings, _, _ := newTestService(t, nil)
		settings.getErr = errors.New("db down")
		if svc.Ready(context.Background()) {
			t.Fatal("expected false on a repository error")
		}
	})
}

func TestCreateReportValidation(t *testing.T) {
	cases := []struct {
		name string
		in   feedbackdom.ReportInput
	}{
		{"empty title", feedbackdom.ReportInput{Title: "  "}},
		{"title too long", feedbackdom.ReportInput{Title: strings.Repeat("a", maxTitleRunes+1)}},
		{"description too long", feedbackdom.ReportInput{Title: "X", Description: strings.Repeat("a", maxDescriptionRunes+1)}},
		{"details too long", feedbackdom.ReportInput{Title: "X", Details: strings.Repeat("a", maxDetailsRunes+1)}},
		{"area too long", feedbackdom.ReportInput{Title: "X", Area: strings.Repeat("a", maxAreaRunes+1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, settings, reports, _ := newTestService(t, nil)
			settings.stored = readySettings()
			if _, err := svc.CreateReport(context.Background(), tc.in, uuid.New()); !errors.Is(err, feedbackdom.ErrReportInvalid) {
				t.Fatalf("expected ErrReportInvalid, got %v", err)
			}
			if reports.created != nil {
				t.Fatal("expected no report to be created")
			}
		})
	}
}

func TestCreateReportRequiresConfiguration(t *testing.T) {
	svc, _, reports, _ := newTestService(t, nil)
	if _, err := svc.CreateReport(context.Background(), feedbackdom.ReportInput{Title: "Boom"}, uuid.New()); !errors.Is(err, feedbackdom.ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
	if reports.countReporter != uuid.Nil {
		t.Fatal("expected the rate check not to run without configuration")
	}
}

func TestCreateReportRateLimitsOneAccount(t *testing.T) {
	svc, settings, reports, _ := newTestService(t, nil)
	settings.stored = readySettings()
	reports.recent = maxReportsPerHour
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	reporterID := uuid.New()

	if _, err := svc.CreateReport(context.Background(), feedbackdom.ReportInput{Title: "Boom"}, reporterID); !errors.Is(err, feedbackdom.ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	if reports.countReporter != reporterID {
		t.Fatalf("expected the rate check for %s, got %s", reporterID, reports.countReporter)
	}
	if !reports.countSince.Equal(now.Add(-rateWindow)) {
		t.Fatalf("expected since=%s, got %s", now.Add(-rateWindow), reports.countSince)
	}
	if reports.created != nil {
		t.Fatal("expected no report to be created")
	}
}

func TestCreateReportPropagatesRepositoryErrors(t *testing.T) {
	t.Run("count error", func(t *testing.T) {
		svc, settings, reports, _ := newTestService(t, nil)
		settings.stored = readySettings()
		reports.countErr = errors.New("count failed")
		if _, err := svc.CreateReport(context.Background(), feedbackdom.ReportInput{Title: "Boom"}, uuid.New()); err == nil || err.Error() != "count failed" {
			t.Fatalf("expected the count error, got %v", err)
		}
	})
	t.Run("create error", func(t *testing.T) {
		svc, settings, reports, _ := newTestService(t, nil)
		settings.stored = readySettings()
		reports.createErr = errors.New("insert failed")
		if _, err := svc.CreateReport(context.Background(), feedbackdom.ReportInput{Title: "Boom"}, uuid.New()); err == nil || err.Error() != "insert failed" {
			t.Fatalf("expected the create error, got %v", err)
		}
	})
	t.Run("settings error", func(t *testing.T) {
		svc, settings, _, _ := newTestService(t, nil)
		settings.getErr = errors.New("db down")
		if _, err := svc.CreateReport(context.Background(), feedbackdom.ReportInput{Title: "Boom"}, uuid.New()); err == nil {
			t.Fatal("expected the settings error")
		}
	})
}

func TestCreateReportSnapshotsReporterServerLogsAndSanitizesInput(t *testing.T) {
	svc, settings, reports, users := newTestService(t, nil)
	settings.stored = readySettings()
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	reporterID := uuid.New()
	projectID := uuid.New()
	users.user = &userdom.User{
		Username: "alice",
		FullName: "Alice Cooper",
		Email:    ptr("alice@example.com"),
	}
	buf := logger.NewBuffer(10)
	buf.Add(`{"msg":"before"}`)
	buf.Add(`{"msg":"failed","request_id":"req-42"}`)
	buf.Add(`{"msg":"after"}`)
	svc.logBuffer = buf

	report, err := svc.CreateReport(context.Background(), feedbackdom.ReportInput{
		Title:       "  Task save failed  ",
		Description: "  HTTP 500  ",
		Details:     "Error: boom",
		Area:        "Frontend",
		RequestID:   " req-42 ",
		ProjectID:   &projectID,
		Environment: map[string]string{
			"page": "/tasks",
			"long": strings.Repeat("v", maxEnvValueRunes+50),
			" ":    "skip",
		},
		ClientLogs: []feedbackdom.ClientLogEntry{
			{Time: "2026-03-01T11:59:00Z", Level: "", Message: "  boom happened  "},
			{Level: "ERROR", Message: "   "},
			{
				Time:    strings.Repeat("t", maxClientLogTime+10),
				Level:   "VERY-LONG-LEVEL-NAME",
				Message: strings.Repeat("m", maxClientLogRunes+40),
			},
		},
	}, reporterID)
	if err != nil {
		t.Fatalf("CreateReport: %v", err)
	}
	if reports.created != report {
		t.Fatal("expected the report to be persisted")
	}
	if report.Title != "Task save failed" {
		t.Fatalf("unexpected title: %q", report.Title)
	}
	if report.ReporterAccountID == nil || *report.ReporterAccountID != reporterID {
		t.Fatalf("unexpected reporter id: %v", report.ReporterAccountID)
	}
	if report.ProjectID == nil || *report.ProjectID != projectID {
		t.Fatalf("unexpected project id: %v", report.ProjectID)
	}
	if users.lookedUp != reporterID {
		t.Fatalf("expected the reporter lookup for %s, got %s", reporterID, users.lookedUp)
	}

	var payload feedbackdom.ReportPayload
	if err := json.Unmarshal(report.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Title != "Task save failed" || payload.Description != "HTTP 500" ||
		payload.Details != "Error: boom" || payload.Area != "Frontend" || payload.RequestID != "req-42" {
		t.Fatalf("unexpected payload fields: %+v", payload)
	}
	if !payload.ReceivedAt.Equal(now) {
		t.Fatalf("expected ReceivedAt=%s, got %s", now, payload.ReceivedAt)
	}
	if payload.Reporter == nil {
		t.Fatal("expected a reporter snapshot")
	}
	if payload.Reporter.AccountID != reporterID.String() || payload.Reporter.Username != "alice" ||
		payload.Reporter.FullName != "Alice Cooper" || payload.Reporter.Email != "alice@example.com" {
		t.Fatalf("unexpected reporter snapshot: %+v", payload.Reporter)
	}
	if len(payload.ServerLogs) != 3 || !strings.Contains(payload.ServerLogs[1], `"request_id":"req-42"`) {
		t.Fatalf("unexpected server logs: %v", payload.ServerLogs)
	}
	if len(payload.Environment) != 2 || payload.Environment["page"] != "/tasks" {
		t.Fatalf("unexpected environment: %v", payload.Environment)
	}
	if got := len([]rune(payload.Environment["long"])); got != maxEnvValueRunes {
		t.Fatalf("expected the environment value to be truncated to %d runes, got %d", maxEnvValueRunes, got)
	}
	if len(payload.ClientLogs) != 2 {
		t.Fatalf("expected 2 sanitized client log entries, got %d: %+v", len(payload.ClientLogs), payload.ClientLogs)
	}
	first := payload.ClientLogs[0]
	if first.Time != "2026-03-01T11:59:00Z" || first.Level != "error" || first.Message != "boom happened" {
		t.Fatalf("unexpected first client log: %+v", first)
	}
	second := payload.ClientLogs[1]
	if got := len([]rune(second.Time)); got != maxClientLogTime {
		t.Fatalf("expected time truncated to %d runes, got %d", maxClientLogTime, got)
	}
	if got := len([]rune(second.Level)); got != maxClientLogLevel || second.Level != strings.ToLower(second.Level) {
		t.Fatalf("unexpected level: %q", second.Level)
	}
	if got := len([]rune(second.Message)); got != maxClientLogRunes {
		t.Fatalf("expected message truncated to %d runes, got %d", maxClientLogRunes, got)
	}
}

func TestCreateReportKeepsNewestClientLogsOnly(t *testing.T) {
	svc, settings, _, _ := newTestService(t, nil)
	settings.stored = readySettings()
	entries := make([]feedbackdom.ClientLogEntry, 0, maxClientLogEntries+50)
	for i := 0; i < maxClientLogEntries+50; i++ {
		entries = append(entries, feedbackdom.ClientLogEntry{Level: "error", Message: fmt.Sprintf("m%d", i)})
	}
	report, err := svc.CreateReport(context.Background(), feedbackdom.ReportInput{
		Title:      "Flood",
		ClientLogs: entries,
	}, uuid.New())
	if err != nil {
		t.Fatalf("CreateReport: %v", err)
	}
	var payload feedbackdom.ReportPayload
	if err := json.Unmarshal(report.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if len(payload.ClientLogs) != maxClientLogEntries {
		t.Fatalf("expected %d client log entries, got %d", maxClientLogEntries, len(payload.ClientLogs))
	}
	if payload.ClientLogs[0].Message != "m50" || payload.ClientLogs[len(payload.ClientLogs)-1].Message != "m149" {
		t.Fatalf("expected the newest entries, got first=%q last=%q",
			payload.ClientLogs[0].Message, payload.ClientLogs[len(payload.ClientLogs)-1].Message)
	}
}

func TestCreateReportToleratesMissingReporter(t *testing.T) {
	svc, settings, _, users := newTestService(t, nil)
	settings.stored = readySettings()
	users.err = errors.New("not found")
	reporterID := uuid.New()
	report, err := svc.CreateReport(context.Background(), feedbackdom.ReportInput{Title: "Boom"}, reporterID)
	if err != nil {
		t.Fatalf("CreateReport: %v", err)
	}
	var payload feedbackdom.ReportPayload
	if err := json.Unmarshal(report.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.Reporter == nil || payload.Reporter.AccountID != reporterID.String() {
		t.Fatalf("expected a minimal reporter snapshot, got %+v", payload.Reporter)
	}
	if payload.Reporter.Username != "" || payload.Reporter.Email != "" {
		t.Fatalf("expected empty snapshot fields, got %+v", payload.Reporter)
	}
	if payload.ServerLogs != nil || payload.Environment != nil || payload.ClientLogs != nil {
		t.Fatalf("expected empty diagnostics to stay nil, got %+v", payload)
	}
}

func TestDeliverRejectsMissingReport(t *testing.T) {
	svc, _, _, _ := newTestService(t, nil)
	if err := svc.Deliver(context.Background(), nil); !errors.Is(err, feedbackdom.ErrReportInvalid) {
		t.Fatalf("expected ErrReportInvalid, got %v", err)
	}
}

func TestDeliverRequiresConfiguration(t *testing.T) {
	svc, _, _, _ := newTestService(t, nil)
	err := svc.Deliver(context.Background(), &feedbackdom.Report{ID: uuid.New(), Payload: []byte(`{}`)})
	if !errors.Is(err, feedbackdom.ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestDeliverFailsWhenStoredPasswordCannotBeDecrypted(t *testing.T) {
	svc, settings, _, _ := newTestService(t, nil)
	settings.stored = readySettings()
	settings.stored.SMTPPasswordCiphertext = ptr("sealed")
	err := svc.Deliver(context.Background(), &feedbackdom.Report{ID: uuid.New(), Payload: []byte(`{}`)})
	if !errors.Is(err, feedbackdom.ErrEncryptionUnavailable) {
		t.Fatalf("expected ErrEncryptionUnavailable, got %v", err)
	}
}

func TestDeliverRejectsCorruptPayload(t *testing.T) {
	svc, settings, _, _ := newTestService(t, nil)
	settings.stored = readySettings()
	err := svc.Deliver(context.Background(), &feedbackdom.Report{ID: uuid.New(), Payload: []byte("{not json")})
	if err == nil || !strings.Contains(err.Error(), "decode stored report") {
		t.Fatalf("expected a decode error, got %v", err)
	}
}

func TestDeliverPropagatesSendError(t *testing.T) {
	svc, settings, _, _ := newTestService(t, nil)
	settings.stored = readySettings()
	raw, err := json.Marshal(feedbackdom.ReportPayload{Title: "Boom", ReceivedAt: time.Now().UTC()})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	svc.send = func(ctx context.Context, cfg systemmail.Config, msg systemmail.Message) error {
		return errors.New("relay refused")
	}
	err = svc.Deliver(context.Background(), &feedbackdom.Report{ID: uuid.New(), Payload: raw})
	if err == nil || err.Error() != "relay refused" {
		t.Fatalf("expected the send error, got %v", err)
	}
}

func TestDeliverRendersAndSendsStoredReport(t *testing.T) {
	enc := testEncryptor(t)
	sealed, err := enc.Encrypt("smtp-pass")
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	svc, settings, _, _ := newTestService(t, enc)
	settings.stored = readySettings()
	settings.stored.SMTPPasswordCiphertext = &sealed

	var gotCfg systemmail.Config
	var gotMsg systemmail.Message
	svc.send = func(ctx context.Context, cfg systemmail.Config, msg systemmail.Message) error {
		gotCfg = cfg
		gotMsg = msg
		return nil
	}
	reportID := uuid.New()
	received := time.Date(2026, 4, 1, 8, 30, 0, 0, time.UTC)
	payload := feedbackdom.ReportPayload{
		Title:       "Task save failed",
		Description: "HTTP 500 while saving",
		Details:     "Error: boom\nstack line",
		Area:        "Frontend",
		RequestID:   "req-42",
		Environment: map[string]string{"page": "/tasks", "browser": "Chrome"},
		ServerLogs:  []string{`{"msg":"before"}`, `{"msg":"failed","request_id":"req-42"}`},
		ClientLogs: []feedbackdom.ClientLogEntry{
			{Time: "2026-04-01T08:29:00Z", Level: "error", Message: "boom happened"},
			{Level: "warn", Message: "careful"},
		},
		Reporter:   &feedbackdom.Reporter{AccountID: "acc-1", Username: "alice", FullName: "Alice Cooper", Email: "alice@example.com"},
		ReceivedAt: received,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	report := &feedbackdom.Report{ID: reportID, Title: "Task save failed", Payload: raw}

	if err := svc.Deliver(context.Background(), report); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if gotCfg.Host != "smtp.example.com" || gotCfg.Port != 587 || gotCfg.Username != "bot" ||
		gotCfg.Password != "smtp-pass" || gotCfg.From != "noreply@example.com" ||
		gotCfg.FromName != "Interstorm PRO" || gotCfg.Timeout != smtpTimeout {
		t.Fatalf("unexpected mail config: %+v", gotCfg)
	}
	if len(gotMsg.To) != 2 || gotMsg.To[0].Addr != "admin@example.com" || gotMsg.To[1].Addr != "ops@example.com" {
		t.Fatalf("unexpected recipients: %+v", gotMsg.To)
	}
	if gotMsg.Subject != "[Interstorm PRO] Error report: Task save failed" {
		t.Fatalf("unexpected subject: %q", gotMsg.Subject)
	}
	body := gotMsg.Text
	for _, want := range []string{
		"Report ID: " + reportID.String(),
		"Received: 2026-04-01T08:30:00Z",
		"Area: Frontend",
		"Request ID: req-42",
		"Reporter: Alice Cooper (@alice) <alice@example.com>",
		"--- Title ---\nTask save failed",
		"--- Description ---\nHTTP 500 while saving",
		"--- Details ---\nError: boom\nstack line",
		"--- Environment ---\nbrowser: Chrome\npage: /tasks",
		"--- Server logs ---\n{\"msg\":\"before\"}\n{\"msg\":\"failed\",\"request_id\":\"req-42\"}\n",
		"--- Client logs ---\n2026-04-01T08:29:00Z [error] boom happened\n[warn] careful\n",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("report letter missing %q:\n%s", want, body)
		}
	}
}

func TestReportSubject(t *testing.T) {
	cases := map[string]string{
		"":          "[Interstorm PRO] Error report",
		"   ":       "[Interstorm PRO] Error report",
		"Task save": "[Interstorm PRO] Error report: Task save",
	}
	for title, want := range cases {
		if got := reportSubject(title); got != want {
			t.Fatalf("reportSubject(%q): want %q, got %q", title, want, got)
		}
	}
}

func TestRenderReportEmailSkipsEmptySections(t *testing.T) {
	report := &feedbackdom.Report{ID: uuid.New()}
	received := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	body := renderReportEmail(report, feedbackdom.ReportPayload{Title: "Only title", ReceivedAt: received})
	if !strings.Contains(body, "--- Title ---\nOnly title") {
		t.Fatalf("missing title section:\n%s", body)
	}
	for _, absent := range []string{"--- Description ---", "--- Details ---", "--- Environment ---", "--- Server logs ---", "--- Client logs ---", "Reporter:", "Area:", "Request ID:"} {
		if strings.Contains(body, absent) {
			t.Fatalf("expected no %q section:\n%s", absent, body)
		}
	}
}

func TestNormalizeEmail(t *testing.T) {
	cases := map[string]string{
		"noreply@example.com":                "noreply@example.com",
		"  Interstorm <noreply@example.com>": "noreply@example.com",
		"ops@example.com ":                   "ops@example.com",
	}
	for raw, want := range cases {
		got, err := normalizeEmail(raw)
		if err != nil || got != want {
			t.Fatalf("normalizeEmail(%q): want %q, got %q (%v)", raw, want, got, err)
		}
	}
	for _, raw := range []string{"", "   ", "not-an-email", "Name <not-an-email>"} {
		if _, err := normalizeEmail(raw); err == nil {
			t.Fatalf("normalizeEmail(%q): expected an error", raw)
		}
	}
}

func TestValidateFieldCountsRunes(t *testing.T) {
	trimmed, err := validateField("title", "  hello  ", maxTitleRunes)
	if err != nil || trimmed != "hello" {
		t.Fatalf("unexpected result: %q (%v)", trimmed, err)
	}
	cyrillic := strings.Repeat("я", maxTitleRunes)
	if got, err := validateField("title", cyrillic, maxTitleRunes); err != nil || got != cyrillic {
		t.Fatalf("expected %d Cyrillic runes to fit, got %d (%v)", maxTitleRunes, len([]rune(got)), err)
	}
	if _, err := validateField("title", cyrillic+"я", maxTitleRunes); !errors.Is(err, feedbackdom.ErrReportInvalid) {
		t.Fatalf("expected ErrReportInvalid, got %v", err)
	}
}

func TestSanitizeEnvironmentAndClientLogsEmpty(t *testing.T) {
	if got := sanitizeEnvironment(nil); got != nil {
		t.Fatalf("expected nil environment, got %v", got)
	}
	if got := sanitizeEnvironment(map[string]string{" ": "x", "": "y"}); got != nil {
		t.Fatalf("expected nil environment for blank keys, got %v", got)
	}
	if got := sanitizeClientLogs(nil); got != nil {
		t.Fatalf("expected nil client logs, got %v", got)
	}
	if got := sanitizeClientLogs([]feedbackdom.ClientLogEntry{{Message: "  "}}); got != nil {
		t.Fatalf("expected nil client logs for blank messages, got %v", got)
	}
}

func TestSanitizeEnvironmentCapsKeys(t *testing.T) {
	env := make(map[string]string, maxEnvironmentKeys+5)
	for i := 0; i < maxEnvironmentKeys+5; i++ {
		env[fmt.Sprintf("key%02d", i)] = fmt.Sprintf("value%02d", i)
	}
	got := sanitizeEnvironment(env)
	if len(got) != maxEnvironmentKeys {
		t.Fatalf("expected %d keys, got %d", maxEnvironmentKeys, len(got))
	}
}
