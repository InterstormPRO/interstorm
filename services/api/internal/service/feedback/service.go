// Package feedbacksvc implements the workspace-wide error-report module: the
// singleton SMTP settings form, its test letter, the readiness flag the public
// branding endpoint reads, the report intake path the browser calls, and the
// delivery step the background worker runs.
package feedbacksvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	feedbackdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/feedback"
	userdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/user"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/logger"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/secret"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/systemmail"
)

const (
	defaultSMTPPort = 587
	smtpTimeout     = 30 * time.Second

	// rateWindow and maxReportsPerHour bound one account's flood: a person
	// sends a handful of error reports a day, not a hundred an hour.
	rateWindow        = time.Hour
	maxReportsPerHour = 10

	// serverLogWindowBefore/After is how many neighbouring log lines travel
	// with each line that carries the failed request_id.
	serverLogWindowBefore = 20
	serverLogWindowAfter  = 20

	maxTitleRunes       = 200
	maxDescriptionRunes = 4000
	maxDetailsRunes     = 16000
	maxAreaRunes        = 80
	maxEnvironmentKeys  = 20
	maxEnvKeyRunes      = 64
	maxEnvValueRunes    = 300
	maxClientLogEntries = 100
	maxClientLogTime    = 40
	maxClientLogLevel   = 16
	maxClientLogRunes   = 500
)

// ReporterLookup resolves the account that sent a report so the payload can
// name a person even after the account is renamed or deleted.
type ReporterLookup interface {
	FindByID(ctx context.Context, id uuid.UUID) (*userdom.User, error)
}

// Service implements feedbackdom.Service.
type Service struct {
	settingsRepo feedbackdom.SettingsRepository
	reportRepo   feedbackdom.ReportRepository
	enc          *secret.Encryptor
	privateHosts *netguard.PrivateHosts
	logBuffer    *logger.Buffer
	users        ReporterLookup
	send         func(ctx context.Context, cfg systemmail.Config, msg systemmail.Message) error
	now          func() time.Time
}

// New returns the report service over its repositories and platform deps.
func New(
	settingsRepo feedbackdom.SettingsRepository,
	reportRepo feedbackdom.ReportRepository,
	enc *secret.Encryptor,
	privateHosts *netguard.PrivateHosts,
	logBuffer *logger.Buffer,
	users ReporterLookup,
) *Service {
	return &Service{
		settingsRepo: settingsRepo,
		reportRepo:   reportRepo,
		enc:          enc,
		privateHosts: privateHosts,
		logBuffer:    logBuffer,
		users:        users,
		send:         systemmail.Send,
		now:          time.Now,
	}
}

var _ feedbackdom.Service = (*Service)(nil)

// Settings returns the stored row with the password reduced to a PasswordSet
// flag.
func (s *Service) Settings(ctx context.Context) (*feedbackdom.Settings, error) {
	stored, err := s.settingsRepo.GetFeedbackSettings(ctx)
	if err != nil {
		return nil, err
	}
	return hidePassword(stored), nil
}

func hidePassword(st *feedbackdom.Settings) *feedbackdom.Settings {
	out := *st
	// The flag is the only trace of a stored password left in the response,
	// so it has to be taken before the ciphertext is dropped.
	out.PasswordSet = st.HasPassword()
	out.SMTPPasswordCiphertext = nil
	return &out
}

// UpdateSettings validates and stores the whole SMTP form.
func (s *Service) UpdateSettings(ctx context.Context, in feedbackdom.SettingsInput, actorID uuid.UUID) (*feedbackdom.Settings, error) {
	stored, err := s.settingsRepo.GetFeedbackSettings(ctx)
	if err != nil {
		return nil, err
	}
	host, port, username, from, fromName, recipients, err := validateSettings(
		in.SMTPHost, in.SMTPPort, in.SMTPUsername, in.FromAddress, in.FromName, in.ToAddresses)
	if err != nil {
		return nil, err
	}
	ciphertext, err := s.resolvePassword(in.Password, stored.SMTPPasswordCiphertext)
	if err != nil {
		return nil, err
	}
	updated := *stored
	updated.SMTPHost = host
	updated.SMTPPort = port
	updated.SMTPUsername = username
	updated.FromAddress = from
	updated.FromName = fromName
	updated.ToAddresses = recipients
	updated.SMTPPasswordCiphertext = ciphertext
	updated.UpdatedBy = &actorID
	updated.PasswordSet = ciphertext != nil
	if err := s.settingsRepo.SaveFeedbackSettings(ctx, &updated); err != nil {
		return nil, err
	}
	return hidePassword(&updated), nil
}

// TestSettings sends a real test letter using the form's values merged over
// the stored ones. A mail-server failure is returned as OK=false, not as an
// error, so the settings page can render the diagnostic inline.
func (s *Service) TestSettings(ctx context.Context, in feedbackdom.SettingsInput) (*feedbackdom.TestResult, error) {
	stored, err := s.settingsRepo.GetFeedbackSettings(ctx)
	if err != nil {
		return nil, err
	}
	port := in.SMTPPort
	if port <= 0 {
		port = stored.SMTPPort
	}
	if port <= 0 {
		port = defaultSMTPPort
	}
	username := firstNonEmpty(in.SMTPUsername, stored.SMTPUsername)
	to := in.ToAddresses
	if len(to) == 0 {
		to = stored.ToAddresses
	}
	host, port, username, from, fromName, recipients, err := validateSettings(
		firstNonEmpty(in.SMTPHost, stored.SMTPHost), port, username,
		firstNonEmpty(in.FromAddress, stored.FromAddress),
		firstNonEmpty(in.FromName, stored.FromName), to)
	if err != nil {
		return nil, err
	}
	var password string
	if in.Password != nil {
		if strings.TrimSpace(*in.Password) != "" {
			password = *in.Password
		}
	} else if password, err = s.decryptPassword(stored.SMTPPasswordCiphertext); err != nil {
		return nil, err
	}

	started := s.now()
	msg := systemmail.Message{
		To:      mailAddresses(recipients),
		Subject: "[Interstorm PRO] Feedback SMTP test",
		Text: fmt.Sprintf("This is a test letter from the error-report settings of Interstorm PRO.\n\n"+
			"SMTP server: %s:%d\nFrom: %s\nSent at: %s\n",
			host, port, from, started.UTC().Format(time.RFC3339)),
	}
	if err := s.send(ctx, s.mailConfig(host, port, username, password, from, fromName), msg); err != nil {
		return &feedbackdom.TestResult{
			OK:        false,
			Detail:    err.Error(),
			LatencyMS: s.now().Sub(started).Milliseconds(),
		}, nil
	}
	return &feedbackdom.TestResult{
		OK:        true,
		Detail:    fmt.Sprintf("delivered a test letter to %d recipient(s) via %s:%d", len(recipients), host, port),
		LatencyMS: s.now().Sub(started).Milliseconds(),
	}, nil
}

// Ready reports whether a report would be deliverable right now.
func (s *Service) Ready(ctx context.Context) bool {
	stored, err := s.settingsRepo.GetFeedbackSettings(ctx)
	if err != nil {
		return false
	}
	return settingsReady(stored)
}

func settingsReady(st *feedbackdom.Settings) bool {
	if st == nil {
		return false
	}
	return strings.TrimSpace(st.SMTPHost) != "" &&
		st.SMTPPort > 0 && st.SMTPPort <= 65535 &&
		strings.TrimSpace(st.FromAddress) != "" &&
		len(st.ToAddresses) > 0
}

// CreateReport validates an incoming browser report, snapshots the reporter
// and the server log slice by request_id, and queues it for delivery.
func (s *Service) CreateReport(ctx context.Context, in feedbackdom.ReportInput, reporterID uuid.UUID) (*feedbackdom.Report, error) {
	title, err := validateField("title", in.Title, maxTitleRunes)
	if err != nil {
		return nil, err
	}
	if title == "" {
		return nil, fmt.Errorf("%w: title is required", feedbackdom.ErrReportInvalid)
	}
	description, err := validateField("description", in.Description, maxDescriptionRunes)
	if err != nil {
		return nil, err
	}
	details, err := validateField("details", in.Details, maxDetailsRunes)
	if err != nil {
		return nil, err
	}
	area, err := validateField("area", in.Area, maxAreaRunes)
	if err != nil {
		return nil, err
	}

	stored, err := s.settingsRepo.GetFeedbackSettings(ctx)
	if err != nil {
		return nil, err
	}
	if !settingsReady(stored) {
		return nil, feedbackdom.ErrNotConfigured
	}
	recent, err := s.reportRepo.CountRecentFeedbackReports(ctx, reporterID, s.now().Add(-rateWindow))
	if err != nil {
		return nil, err
	}
	if recent >= maxReportsPerHour {
		return nil, fmt.Errorf("%w: at most %d reports per hour", feedbackdom.ErrRateLimited, maxReportsPerHour)
	}

	reporter := &feedbackdom.Reporter{AccountID: reporterID.String()}
	if s.users != nil {
		if u, uerr := s.users.FindByID(ctx, reporterID); uerr == nil && u != nil {
			reporter.Username = u.Username
			reporter.FullName = u.FullName
			if u.Email != nil {
				reporter.Email = *u.Email
			}
		}
	}
	requestID := strings.TrimSpace(in.RequestID)
	var serverLogs []string
	if requestID != "" && s.logBuffer != nil {
		serverLogs = s.logBuffer.WindowByRequestID(requestID, serverLogWindowBefore, serverLogWindowAfter)
	}
	payload := feedbackdom.ReportPayload{
		Title:       title,
		Description: description,
		Details:     details,
		Area:        area,
		RequestID:   requestID,
		Environment: sanitizeEnvironment(in.Environment),
		ClientLogs:  sanitizeClientLogs(in.ClientLogs),
		Reporter:    reporter,
		ServerLogs:  serverLogs,
		ReceivedAt:  s.now().UTC(),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("feedback: encode report: %w", err)
	}
	report := &feedbackdom.Report{
		ReporterAccountID: &reporterID,
		ProjectID:         in.ProjectID,
		Title:             title,
		Payload:           raw,
	}
	if err := s.reportRepo.CreateFeedbackReport(ctx, report); err != nil {
		return nil, err
	}
	return report, nil
}

// Deliver renders one stored report into a letter and mails it through the
// configured SMTP server. It is the worker's send step.
func (s *Service) Deliver(ctx context.Context, report *feedbackdom.Report) error {
	if report == nil {
		return fmt.Errorf("%w: report is missing", feedbackdom.ErrReportInvalid)
	}
	stored, err := s.settingsRepo.GetFeedbackSettings(ctx)
	if err != nil {
		return err
	}
	if !settingsReady(stored) {
		return feedbackdom.ErrNotConfigured
	}
	password, err := s.decryptPassword(stored.SMTPPasswordCiphertext)
	if err != nil {
		return err
	}
	var payload feedbackdom.ReportPayload
	if err := json.Unmarshal(report.Payload, &payload); err != nil {
		return fmt.Errorf("feedback: decode stored report: %w", err)
	}
	cfg := s.mailConfig(
		strings.TrimSpace(stored.SMTPHost), stored.SMTPPort, stored.SMTPUsername, password,
		strings.TrimSpace(stored.FromAddress), strings.TrimSpace(stored.FromName))
	return s.send(ctx, cfg, systemmail.Message{
		To:      mailAddresses(stored.ToAddresses),
		Subject: reportSubject(payload.Title),
		Text:    renderReportEmail(report, payload),
	})
}

func (s *Service) mailConfig(host string, port int, username, password, from, fromName string) systemmail.Config {
	return systemmail.Config{
		Host:                host,
		Port:                port,
		Username:            username,
		Password:            password,
		From:                from,
		FromName:            fromName,
		Timeout:             smtpTimeout,
		AllowedPrivateHosts: s.privateHosts,
	}
}

// resolvePassword follows the provider-settings convention: nil keeps the
// stored password, "" clears it, any other value replaces it sealed.
func (s *Service) resolvePassword(input, stored *string) (*string, error) {
	switch {
	case input != nil && strings.TrimSpace(*input) != "":
		if s.enc == nil {
			return nil, feedbackdom.ErrEncryptionUnavailable
		}
		sealed, err := s.enc.Encrypt(*input)
		if err != nil {
			return nil, fmt.Errorf("feedback: encrypt smtp password: %w", err)
		}
		return &sealed, nil
	case input != nil:
		return nil, nil
	default:
		return stored, nil
	}
}

func (s *Service) decryptPassword(ciphertext *string) (string, error) {
	if ciphertext == nil || *ciphertext == "" {
		return "", nil
	}
	if s.enc == nil {
		return "", fmt.Errorf("%w: the stored SMTP password cannot be decrypted", feedbackdom.ErrEncryptionUnavailable)
	}
	plain, err := s.enc.Decrypt(*ciphertext)
	if err != nil {
		return "", fmt.Errorf("feedback: decrypt smtp password: %w", err)
	}
	return plain, nil
}

// validateSettings normalises and checks the SMTP form. It returns the
// cleaned fields in the order host, port, username, from, fromName, recipients.
func validateSettings(host string, port int, username, fromAddress, fromName string, to []string) (string, int, string, string, string, []string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", 0, "", "", "", nil, fmt.Errorf("%w: SMTP host is required", feedbackdom.ErrInvalidSettings)
	}
	if strings.ContainsAny(host, " \t\r\n/") {
		return "", 0, "", "", "", nil, fmt.Errorf("%w: SMTP host must be a bare hostname", feedbackdom.ErrInvalidSettings)
	}
	if port <= 0 || port > 65535 {
		return "", 0, "", "", "", nil, fmt.Errorf("%w: SMTP port must be between 1 and 65535", feedbackdom.ErrInvalidSettings)
	}
	from, err := normalizeEmail(fromAddress)
	if err != nil {
		return "", 0, "", "", "", nil, fmt.Errorf("%w: from address: %v", feedbackdom.ErrInvalidSettings, err)
	}
	recipients := make([]string, 0, len(to))
	seen := make(map[string]struct{}, len(to))
	for _, raw := range to {
		addr, aerr := normalizeEmail(raw)
		if aerr != nil {
			return "", 0, "", "", "", nil, fmt.Errorf("%w: recipient address: %v", feedbackdom.ErrInvalidSettings, aerr)
		}
		key := strings.ToLower(addr)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		recipients = append(recipients, addr)
	}
	if len(recipients) == 0 {
		return "", 0, "", "", "", nil, fmt.Errorf("%w: at least one recipient address is required", feedbackdom.ErrInvalidSettings)
	}
	return host, port, strings.TrimSpace(username), from, strings.TrimSpace(fromName), recipients, nil
}

// normalizeEmail accepts a bare address or a display-name form and returns
// the bare address.
func normalizeEmail(raw string) (string, error) {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return "", errors.New("address is empty")
	}
	parsed, err := mail.ParseAddress(addr)
	if err != nil {
		return "", err
	}
	if !strings.Contains(parsed.Address, "@") {
		return "", fmt.Errorf("%q is not an email address", addr)
	}
	return parsed.Address, nil
}

func mailAddresses(addrs []string) []mailbox.Address {
	out := make([]mailbox.Address, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, mailbox.Address{Addr: addr})
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// validateField trims a report field and rejects one over its rune limit.
func validateField(name, value string, maxRunes int) (string, error) {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > maxRunes {
		return "", fmt.Errorf("%w: %s is longer than %d characters", feedbackdom.ErrReportInvalid, name, maxRunes)
	}
	return value, nil
}

func truncateRunes(value string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max])
}

// sanitizeClientLogs keeps the newest entries within bounds. The browser ring
// already caps its own buffer, so this is the server-side ceiling rather than
// a filter the client has to match.
func sanitizeClientLogs(entries []feedbackdom.ClientLogEntry) []feedbackdom.ClientLogEntry {
	if len(entries) == 0 {
		return nil
	}
	if len(entries) > maxClientLogEntries {
		entries = entries[len(entries)-maxClientLogEntries:]
	}
	out := make([]feedbackdom.ClientLogEntry, 0, len(entries))
	for _, e := range entries {
		msg := truncateRunes(strings.TrimSpace(e.Message), maxClientLogRunes)
		if msg == "" {
			continue
		}
		level := strings.ToLower(strings.TrimSpace(e.Level))
		if level == "" {
			level = "error"
		}
		out = append(out, feedbackdom.ClientLogEntry{
			Time:    truncateRunes(strings.TrimSpace(e.Time), maxClientLogTime),
			Level:   truncateRunes(level, maxClientLogLevel),
			Message: msg,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeEnvironment(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for k, v := range env {
		key := truncateRunes(strings.TrimSpace(k), maxEnvKeyRunes)
		if key == "" {
			continue
		}
		out[key] = truncateRunes(strings.TrimSpace(v), maxEnvValueRunes)
		if len(out) >= maxEnvironmentKeys {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func reportSubject(title string) string {
	const prefix = "[Interstorm PRO] Error report"
	title = strings.TrimSpace(title)
	if title == "" {
		return prefix
	}
	return prefix + ": " + title
}

// renderReportEmail builds the plain-text letter body: human fields first,
// diagnostics (environment and logs) after, so the first screenful already
// says what broke.
func renderReportEmail(report *feedbackdom.Report, p feedbackdom.ReportPayload) string {
	var b strings.Builder
	b.WriteString("Interstorm PRO error report\n")
	b.WriteString("===========================\n\n")
	fmt.Fprintf(&b, "Report ID: %s\n", report.ID)
	fmt.Fprintf(&b, "Received: %s\n", p.ReceivedAt.UTC().Format(time.RFC3339))
	if p.Area != "" {
		fmt.Fprintf(&b, "Area: %s\n", p.Area)
	}
	if p.RequestID != "" {
		fmt.Fprintf(&b, "Request ID: %s\n", p.RequestID)
	}
	if p.Reporter != nil {
		fmt.Fprintf(&b, "Reporter: %s", p.Reporter.FullName)
		if p.Reporter.Username != "" {
			fmt.Fprintf(&b, " (@%s)", p.Reporter.Username)
		}
		if p.Reporter.Email != "" {
			fmt.Fprintf(&b, " <%s>", p.Reporter.Email)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n--- Title ---\n")
	b.WriteString(p.Title)
	if p.Description != "" {
		b.WriteString("\n\n--- Description ---\n")
		b.WriteString(p.Description)
	}
	if p.Details != "" {
		b.WriteString("\n\n--- Details ---\n")
		b.WriteString(p.Details)
	}
	if len(p.Environment) > 0 {
		b.WriteString("\n\n--- Environment ---\n")
		keys := make([]string, 0, len(p.Environment))
		for k := range p.Environment {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s: %s\n", k, p.Environment[k])
		}
	}
	if len(p.ServerLogs) > 0 {
		b.WriteString("\n--- Server logs ---\n")
		for _, line := range p.ServerLogs {
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	if len(p.ClientLogs) > 0 {
		b.WriteString("\n--- Client logs ---\n")
		for _, entry := range p.ClientLogs {
			if entry.Time != "" {
				fmt.Fprintf(&b, "%s [%s] %s\n", entry.Time, entry.Level, entry.Message)
			} else {
				fmt.Fprintf(&b, "[%s] %s\n", entry.Level, entry.Message)
			}
		}
	}
	return b.String()
}
