package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	feedbackdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/feedback"
)

// FeedbackRepository persists the feedback_settings singleton and the
// feedback_reports delivery queue created by migration 000154.
type FeedbackRepository struct {
	db *sqlx.DB
}

// NewFeedbackRepository returns a new FeedbackRepository.
func NewFeedbackRepository(db *sqlx.DB) *FeedbackRepository {
	return &FeedbackRepository{db: db}
}

// GetFeedbackSettings reads the singleton row. A missing row is returned as
// empty settings rather than an error: the migrated table always has one, and
// an installation that lost it should read as "not configured".
func (r *FeedbackRepository) GetFeedbackSettings(ctx context.Context) (*feedbackdom.Settings, error) {
	var row struct {
		SMTPHost               string    `db:"smtp_host"`
		SMTPPort               int       `db:"smtp_port"`
		SMTPUsername           string    `db:"smtp_username"`
		SMTPPasswordCiphertext *string   `db:"smtp_password_ciphertext"`
		FromAddress            string    `db:"from_address"`
		FromName               string    `db:"from_name"`
		ToAddresses            string    `db:"to_addresses"`
		UpdatedBy              *string   `db:"updated_by"`
		UpdatedAt              time.Time `db:"updated_at"`
	}
	err := r.db.GetContext(ctx, &row, `SELECT smtp_host, smtp_port, smtp_username,
		smtp_password_ciphertext, from_address, from_name, to_addresses,
		updated_by, updated_at FROM feedback_settings WHERE id`)
	if errors.Is(err, sql.ErrNoRows) {
		return &feedbackdom.Settings{SMTPPort: 587}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("feedback repo: get settings: %w", err)
	}
	return &feedbackdom.Settings{
		SMTPHost:               row.SMTPHost,
		SMTPPort:               row.SMTPPort,
		SMTPUsername:           row.SMTPUsername,
		SMTPPasswordCiphertext: row.SMTPPasswordCiphertext,
		FromAddress:            row.FromAddress,
		FromName:               row.FromName,
		ToAddresses:            splitFeedbackAddresses(row.ToAddresses),
		UpdatedBy:              stringPtrToUUIDPtr(row.UpdatedBy),
		UpdatedAt:              row.UpdatedAt,
		PasswordSet:            row.SMTPPasswordCiphertext != nil,
	}, nil
}

// SaveFeedbackSettings writes the whole singleton row.
func (r *FeedbackRepository) SaveFeedbackSettings(ctx context.Context, s *feedbackdom.Settings) error {
	_, err := r.db.ExecContext(ctx, `UPDATE feedback_settings SET
		smtp_host=$1, smtp_port=$2, smtp_username=$3, smtp_password_ciphertext=$4,
		from_address=$5, from_name=$6, to_addresses=$7,
		updated_by=$8, updated_at=NOW() WHERE id`,
		s.SMTPHost, s.SMTPPort, s.SMTPUsername, s.SMTPPasswordCiphertext,
		s.FromAddress, s.FromName, strings.Join(s.ToAddresses, ", "),
		uuidPtrToStringPtr(s.UpdatedBy))
	if err != nil {
		return fmt.Errorf("feedback repo: save settings: %w", err)
	}
	return nil
}

// CreateFeedbackReport inserts one queued report and fills the database-side
// fields back into rep.
func (r *FeedbackRepository) CreateFeedbackReport(ctx context.Context, rep *feedbackdom.Report) error {
	var status string
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO feedback_reports (reporter_account_id, project_id, title, payload)
		VALUES ($1, $2, $3, $4::jsonb)
		RETURNING id, created_at, status, attempts, next_attempt_at, updated_at`,
		uuidPtrToStringPtr(rep.ReporterAccountID),
		uuidPtrToStringPtr(rep.ProjectID),
		rep.Title,
		string(rep.Payload),
	).Scan(&rep.ID, &rep.CreatedAt, &status, &rep.Attempts, &rep.NextAttemptAt, &rep.UpdatedAt)
	if err != nil {
		return fmt.Errorf("feedback repo: create report: %w", err)
	}
	rep.Status = feedbackdom.Status(status)
	return nil
}

// ClaimFeedbackReportSQL takes one due row atomically and marks it sending.
// A row stuck in sending longer than the stale window is reclaimed, so a
// replica that died mid-send does not strand its report.
const claimFeedbackReportSQL = `
WITH due AS (
	SELECT id
	FROM feedback_reports
	WHERE (status = 'pending' AND next_attempt_at <= NOW())
	   OR (status = 'sending' AND updated_at <= NOW() - ($1::double precision * INTERVAL '1 second'))
	ORDER BY next_attempt_at ASC
	FOR UPDATE SKIP LOCKED
	LIMIT 1
)
UPDATE feedback_reports AS r
SET status = 'sending', updated_at = NOW()
FROM due
WHERE r.id = due.id
RETURNING r.id, r.created_at, r.reporter_account_id, r.project_id, r.title, r.payload,
	r.status, r.attempts, r.last_error, r.next_attempt_at, r.sent_at, r.updated_at`

// ClaimFeedbackReport takes one due report for delivery. It returns (nil, nil)
// when the queue has nothing due.
func (r *FeedbackRepository) ClaimFeedbackReport(ctx context.Context, staleAfter time.Duration) (*feedbackdom.Report, error) {
	seconds := staleAfter.Seconds()
	if seconds < 1 {
		seconds = 1
	}
	rows, err := r.db.QueryxContext(ctx, claimFeedbackReportSQL, seconds)
	if err != nil {
		return nil, fmt.Errorf("feedback repo: claim report: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("feedback repo: claim report: %w", err)
		}
		return nil, nil
	}
	var row feedbackReportRow
	if err := rows.StructScan(&row); err != nil {
		return nil, fmt.Errorf("feedback repo: claim report: %w", err)
	}
	rep := row.toDomain()
	return &rep, nil
}

// MarkFeedbackReportSent records a delivered report.
func (r *FeedbackRepository) MarkFeedbackReportSent(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `UPDATE feedback_reports SET
		status = 'sent', sent_at = NOW(), last_error = NULL, updated_at = NOW()
		WHERE id = $1`, id.String())
	if err != nil {
		return fmt.Errorf("feedback repo: mark report sent: %w", err)
	}
	return nil
}

// MarkFeedbackReportFailed records a failed attempt: final=true moves the row
// to failed, otherwise it returns to pending and becomes due at retryAt.
func (r *FeedbackRepository) MarkFeedbackReportFailed(ctx context.Context, id uuid.UUID, attempts int, reason string, retryAt time.Time, final bool) error {
	status := string(feedbackdom.StatusPending)
	if final {
		status = string(feedbackdom.StatusFailed)
	}
	_, err := r.db.ExecContext(ctx, `UPDATE feedback_reports SET
		status = $2, attempts = $3, last_error = $4, next_attempt_at = $5, updated_at = NOW()
		WHERE id = $1`, id.String(), status, attempts, reason, retryAt)
	if err != nil {
		return fmt.Errorf("feedback repo: mark report failed: %w", err)
	}
	return nil
}

// CountRecentFeedbackReports counts reports one account sent since a moment,
// which is the hourly rate limit.
func (r *FeedbackRepository) CountRecentFeedbackReports(ctx context.Context, reporterID uuid.UUID, since time.Time) (int, error) {
	var count int
	err := r.db.GetContext(ctx, &count,
		`SELECT COUNT(*) FROM feedback_reports WHERE reporter_account_id = $1 AND created_at >= $2`,
		reporterID.String(), since)
	if err != nil {
		return 0, fmt.Errorf("feedback repo: count recent reports: %w", err)
	}
	return count, nil
}

// feedbackReportRow is the flat scan target shared by the queue queries.
type feedbackReportRow struct {
	ID                string     `db:"id"`
	CreatedAt         time.Time  `db:"created_at"`
	ReporterAccountID *string    `db:"reporter_account_id"`
	ProjectID         *string    `db:"project_id"`
	Title             string     `db:"title"`
	Payload           []byte     `db:"payload"`
	Status            string     `db:"status"`
	Attempts          int        `db:"attempts"`
	LastError         *string    `db:"last_error"`
	NextAttemptAt     time.Time  `db:"next_attempt_at"`
	SentAt            *time.Time `db:"sent_at"`
	UpdatedAt         time.Time  `db:"updated_at"`
}

func (row feedbackReportRow) toDomain() feedbackdom.Report {
	return feedbackdom.Report{
		ID:                mustParseUUID(row.ID),
		CreatedAt:         row.CreatedAt,
		ReporterAccountID: stringPtrToUUIDPtr(row.ReporterAccountID),
		ProjectID:         stringPtrToUUIDPtr(row.ProjectID),
		Title:             row.Title,
		Payload:           row.Payload,
		Status:            feedbackdom.Status(row.Status),
		Attempts:          row.Attempts,
		LastError:         row.LastError,
		NextAttemptAt:     row.NextAttemptAt,
		SentAt:            row.SentAt,
		UpdatedAt:         row.UpdatedAt,
	}
}

// splitFeedbackAddresses parses the comma-separated to_addresses column.
func splitFeedbackAddresses(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if addr := strings.TrimSpace(part); addr != "" {
			out = append(out, addr)
		}
	}
	return out
}
