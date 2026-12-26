package dto

import (
	"time"

	"github.com/google/uuid"

	feedbackdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/feedback"
)

// FeedbackSettingsResponse is the admin feedback tab: the stored SMTP form
// without the password, which PasswordSet reports instead.
type FeedbackSettingsResponse struct {
	SMTPHost     string     `json:"smtp_host"`
	SMTPPort     int        `json:"smtp_port"`
	SMTPUsername string     `json:"smtp_username"`
	PasswordSet  bool       `json:"password_set"`
	FromAddress  string     `json:"from_address"`
	FromName     string     `json:"from_name"`
	ToAddresses  []string   `json:"to_addresses"`
	UpdatedAt    time.Time  `json:"updated_at"`
	UpdatedBy    *uuid.UUID `json:"updated_by,omitempty"`
}

// FeedbackSettingsFromEntity maps the stored row to its API shape.
func FeedbackSettingsFromEntity(s *feedbackdom.Settings) FeedbackSettingsResponse {
	to := s.ToAddresses
	if to == nil {
		to = []string{}
	}
	return FeedbackSettingsResponse{
		SMTPHost:     s.SMTPHost,
		SMTPPort:     s.SMTPPort,
		SMTPUsername: s.SMTPUsername,
		PasswordSet:  s.HasPassword(),
		FromAddress:  s.FromAddress,
		FromName:     s.FromName,
		ToAddresses:  to,
		UpdatedAt:    s.UpdatedAt,
		UpdatedBy:    s.UpdatedBy,
	}
}

// UpdateFeedbackSettingsRequest saves the whole SMTP form. An omitted
// password keeps the stored one, "" clears it.
type UpdateFeedbackSettingsRequest struct {
	SMTPHost     string   `json:"smtp_host"`
	SMTPPort     int      `json:"smtp_port"`
	SMTPUsername string   `json:"smtp_username"`
	Password     *string  `json:"password"`
	FromAddress  string   `json:"from_address"`
	FromName     string   `json:"from_name"`
	ToAddresses  []string `json:"to_addresses"`
}

// ToInput converts the request into the domain settings form.
func (r UpdateFeedbackSettingsRequest) ToInput() feedbackdom.SettingsInput {
	return feedbackdom.SettingsInput{
		SMTPHost:     r.SMTPHost,
		SMTPPort:     r.SMTPPort,
		SMTPUsername: r.SMTPUsername,
		Password:     r.Password,
		FromAddress:  r.FromAddress,
		FromName:     r.FromName,
		ToAddresses:  r.ToAddresses,
	}
}

// FeedbackTestResponse is the outcome of the test-letter button. OK=false is
// a mail-server diagnostic shown inline, not an HTTP error.
type FeedbackTestResponse struct {
	OK        bool   `json:"ok"`
	Detail    string `json:"detail"`
	LatencyMS int64  `json:"latency_ms"`
}

// FeedbackTestFromEntity maps the test result to its API shape.
func FeedbackTestFromEntity(r *feedbackdom.TestResult) FeedbackTestResponse {
	return FeedbackTestResponse{OK: r.OK, Detail: r.Detail, LatencyMS: r.LatencyMS}
}

// CreateFeedbackReportRequest is the body of POST /feedback/reports.
type CreateFeedbackReportRequest struct {
	Title       string              `json:"title"`
	Description string              `json:"description"`
	Details     string              `json:"details"`
	Area        string              `json:"area"`
	RequestID   string              `json:"request_id"`
	ProjectID   *uuid.UUID          `json:"project_id"`
	Environment map[string]string   `json:"environment"`
	ClientLogs  []FeedbackClientLog `json:"client_logs"`
}

// FeedbackClientLog is one entry of the browser's recent error log.
type FeedbackClientLog struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// ToInput converts the request into the domain report input.
func (r CreateFeedbackReportRequest) ToInput() feedbackdom.ReportInput {
	logs := make([]feedbackdom.ClientLogEntry, 0, len(r.ClientLogs))
	for _, entry := range r.ClientLogs {
		logs = append(logs, feedbackdom.ClientLogEntry{
			Time:    entry.Time,
			Level:   entry.Level,
			Message: entry.Message,
		})
	}
	return feedbackdom.ReportInput{
		Title:       r.Title,
		Description: r.Description,
		Details:     r.Details,
		Area:        r.Area,
		RequestID:   r.RequestID,
		ProjectID:   r.ProjectID,
		Environment: r.Environment,
		ClientLogs:  logs,
	}
}

// CreateFeedbackReportResponse acknowledges a queued report.
type CreateFeedbackReportResponse struct {
	ID uuid.UUID `json:"id"`
}
