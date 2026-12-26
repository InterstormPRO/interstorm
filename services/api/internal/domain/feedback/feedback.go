// Package feedbackdom holds the workspace-wide error-report module: the
// singleton SMTP settings row (migration 000154), the report queue a browser
// fills through POST /feedback/reports, and the background-delivery contract.
//
// The module is deliberately separate from the mail service desk: one SMTP
// server and one recipient list configured once for the whole installation,
// not a mailbox a project reads. A report is stored first and mailed later by
// a worker, so a slow or broken SMTP server never loses an error a person
// took the time to send.
package feedbackdom

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrInvalidSettings is a rejected settings form: empty host, a port out of
	// range, a malformed address or an empty recipient list. Handled as 400,
	// never as a probe failure.
	ErrInvalidSettings = errors.New("feedback: invalid settings")
	// ErrEncryptionUnavailable means a password was supplied while the
	// installation has no ENCRYPTION_KEY, so it could not be sealed at rest.
	ErrEncryptionUnavailable = errors.New("feedback: settings encryption is unavailable")
	// ErrNotConfigured means the settings row never had a working delivery
	// configuration — no host, sender or recipient. The app hides the report
	// button in that state; a stale client that posts anyway gets refused.
	ErrNotConfigured = errors.New("feedback: delivery is not configured")
	// ErrRateLimited is a single account flooding the queue: one person sends
	// a handful of error reports a day, not a hundred an hour.
	ErrRateLimited = errors.New("feedback: too many reports")
	// ErrReportInvalid is a rejected report body (empty title and description,
	// oversized fields).
	ErrReportInvalid = errors.New("feedback: report is invalid")
)

// Settings is the singleton admin-managed SMTP row. SMTPPasswordCiphertext
// holds ciphertext, never plaintext, and is never mapped into an API response:
// the sanitised copy carries PasswordSet instead.
type Settings struct {
	SMTPHost               string
	SMTPPort               int
	SMTPUsername           string
	SMTPPasswordCiphertext *string
	FromAddress            string
	FromName               string
	ToAddresses            []string
	UpdatedAt              time.Time
	UpdatedBy              *uuid.UUID
	// PasswordSet survives the sanitising step that nils the ciphertext, so a
	// response can still say "a password is stored" without carrying it.
	PasswordSet bool
}

// HasPassword reports whether an SMTP password is stored.
func (s *Settings) HasPassword() bool {
	return s != nil && (s.PasswordSet || s.SMTPPasswordCiphertext != nil)
}

// SettingsInput is the writable settings form. Password follows the embedding
// and provider-settings convention: nil keeps the stored password, "" clears
// it, any other value replaces it.
type SettingsInput struct {
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	Password     *string
	FromAddress  string
	FromName     string
	ToAddresses  []string
}

// TestResult is the outcome of sending a test letter. OK=false is a
// mail-server failure and is shown inline in the form instead of becoming a 4xx.
type TestResult struct {
	OK        bool
	Detail    string
	LatencyMS int64
}

// ClientLogEntry is one line of the browser's recent error log, captured by
// the client ring buffer and carried along with a report.
type ClientLogEntry struct {
	Time    string `json:"time,omitempty"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// Reporter is the account that sent a report, snapshotted into the payload so
// the letter names a person even after the account is renamed or deleted.
type Reporter struct {
	AccountID string `json:"account_id"`
	Username  string `json:"username,omitempty"`
	FullName  string `json:"full_name,omitempty"`
	Email     string `json:"email,omitempty"`
}

// ReportPayload is the JSON document stored in feedback_reports.payload and
// rendered into the letter's body: what the browser sent plus what the server
// could add at receipt time (reporter snapshot, server log slice).
type ReportPayload struct {
	Title       string            `json:"title"`
	Description string            `json:"description,omitempty"`
	Details     string            `json:"details,omitempty"`
	Area        string            `json:"area,omitempty"`
	RequestID   string            `json:"request_id,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	ClientLogs  []ClientLogEntry  `json:"client_logs,omitempty"`
	Reporter    *Reporter         `json:"reporter,omitempty"`
	ServerLogs  []string          `json:"server_logs,omitempty"`
	ReceivedAt  time.Time         `json:"received_at"`
}

// ReportInput is the body of POST /feedback/reports after decoding.
type ReportInput struct {
	Title       string
	Description string
	Details     string
	Area        string
	RequestID   string
	ProjectID   *uuid.UUID
	Environment map[string]string
	ClientLogs  []ClientLogEntry
}

// Status is a report's place in the delivery queue.
type Status string

const (
	StatusPending Status = "pending"
	StatusSending Status = "sending"
	StatusSent    Status = "sent"
	StatusFailed  Status = "failed"
)

// Report is one queued error report.
type Report struct {
	ID                uuid.UUID
	CreatedAt         time.Time
	ReporterAccountID *uuid.UUID
	ProjectID         *uuid.UUID
	Title             string
	Payload           json.RawMessage
	Status            Status
	Attempts          int
	LastError         *string
	NextAttemptAt     time.Time
	SentAt            *time.Time
	UpdatedAt         time.Time
}

// SettingsRepository persists the singleton feedback_settings row.
type SettingsRepository interface {
	GetFeedbackSettings(ctx context.Context) (*Settings, error)
	SaveFeedbackSettings(ctx context.Context, s *Settings) error
}

// ReportRepository persists the feedback_reports queue.
type ReportRepository interface {
	CreateFeedbackReport(ctx context.Context, r *Report) error
	// ClaimFeedbackReport takes one due row atomically (FOR UPDATE SKIP LOCKED)
	// and marks it sending. A row left in sending longer than staleAfter is
	// reclaimed, so a replica that died mid-send does not strand its report.
	ClaimFeedbackReport(ctx context.Context, staleAfter time.Duration) (*Report, error)
	MarkFeedbackReportSent(ctx context.Context, id uuid.UUID) error
	// MarkFeedbackReportFailed records a failed attempt. final=true moves the
	// row to failed; otherwise it returns to pending and becomes due at retryAt.
	MarkFeedbackReportFailed(ctx context.Context, id uuid.UUID, attempts int, reason string, retryAt time.Time, final bool) error
	CountRecentFeedbackReports(ctx context.Context, reporterID uuid.UUID, since time.Time) (int, error)
}

// Service is what the HTTP layer depends on: the admin settings tab, its test
// letter, the readiness flag the public branding endpoint reads, and the
// report intake path the browser calls.
type Service interface {
	Settings(ctx context.Context) (*Settings, error)
	UpdateSettings(ctx context.Context, in SettingsInput, actorID uuid.UUID) (*Settings, error)
	TestSettings(ctx context.Context, in SettingsInput) (*TestResult, error)
	// Ready reports whether a report would be deliverable right now: the
	// settings row has a host, a sender and at least one recipient.
	Ready(ctx context.Context) bool
	CreateReport(ctx context.Context, in ReportInput, reporterID uuid.UUID) (*Report, error)
	// Deliver renders one stored report into a letter and mails it through the
	// configured SMTP server. It is the worker's send step.
	Deliver(ctx context.Context, report *Report) error
}
