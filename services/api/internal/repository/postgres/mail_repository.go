package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

// mailMailboxColumns is the mailbox projection. The sealed credential is part of
// it because every read of a mailbox is about to use it (or has to say whether
// one is stored); the service clears it before a value leaves the process.
const mailMailboxColumns = `id, project_id, provider, email, display_name, auth_kind, imap_host,
	imap_port, smtp_host, smtp_port, username, credential_secret, token_expires_at, folders,
	body_window_days, allow_send, status, uidvalidity, last_uid, highest_modseq, last_sync_at,
	next_attempt_at, consecutive_failures, last_error, created_by, created_at, updated_at`

// mailThreadColumns is the thread projection.
const mailThreadColumns = `id, mailbox_id, project_id, subject, subject_norm, task_id, triage_status,
	resolution_reason, assignee_account_id, first_message_at, last_message_at, unread_count,
	message_count, created_at, updated_at`

// mailThreadColumnsT is mailThreadColumns qualified with the alias the thread
// list's sender search needs.
const mailThreadColumnsT = `t.id, t.mailbox_id, t.project_id, t.subject, t.subject_norm, t.task_id,
	t.triage_status, t.resolution_reason, t.assignee_account_id, t.first_message_at,
	t.last_message_at, t.unread_count, t.message_count, t.created_at, t.updated_at`

// mailMessageColumns is the letter projection. The bodies are in it because a
// thread view reads its letters' bodies, and a list view only ever asks for the
// header columns through a narrower projection of its own.
const mailMessageColumns = `id, thread_id, mailbox_id, uid, message_id, direction, from_addr,
	from_name, to_addrs, cc_addrs, subject, sent_at, size_bytes, has_attachments, is_auto_sender,
	in_reply_to, refs, body_state, body_text, body_html, body_fetched_at, seen, flags,
	created_at, updated_at`

// mailMessageHeaderColumns is the projection a list uses: everything but the
// bodies, which are the part of a letter that costs.
const mailMessageHeaderColumns = `id, thread_id, mailbox_id, uid, message_id, direction, from_addr,
	from_name, to_addrs, cc_addrs, subject, sent_at, size_bytes, has_attachments, is_auto_sender,
	in_reply_to, refs, body_state, body_fetched_at, seen, flags, created_at, updated_at`

const mailAttachmentColumns = `id, message_id, part_name, file_name, content_type, size_bytes,
	storage_key, attachment_id, created_at`

const mailOutboxColumns = `id, mailbox_id, thread_id, account_id, idempotency_key, to_addrs, cc_addrs,
	subject, size_bytes, status, provider_message_id, attempts, last_error, created_at, updated_at`

type mailMailboxRecord struct {
	ID                  string     `db:"id"`
	ProjectID           *string    `db:"project_id"`
	Provider            string     `db:"provider"`
	Email               string     `db:"email"`
	DisplayName         string     `db:"display_name"`
	AuthKind            string     `db:"auth_kind"`
	ImapHost            string     `db:"imap_host"`
	ImapPort            int        `db:"imap_port"`
	SmtpHost            string     `db:"smtp_host"`
	SmtpPort            int        `db:"smtp_port"`
	Username            string     `db:"username"`
	CredentialSecret    string     `db:"credential_secret"`
	TokenExpiresAt      *time.Time `db:"token_expires_at"`
	Folders             []byte     `db:"folders"`
	BodyWindowDays      int        `db:"body_window_days"`
	AllowSend           bool       `db:"allow_send"`
	Status              string     `db:"status"`
	UIDValidity         int64      `db:"uidvalidity"`
	LastUID             int64      `db:"last_uid"`
	HighestModseq       int64      `db:"highest_modseq"`
	LastSyncAt          *time.Time `db:"last_sync_at"`
	NextAttemptAt       *time.Time `db:"next_attempt_at"`
	ConsecutiveFailures int        `db:"consecutive_failures"`
	LastError           string     `db:"last_error"`
	CreatedBy           *string    `db:"created_by"`
	CreatedAt           time.Time  `db:"created_at"`
	UpdatedAt           time.Time  `db:"updated_at"`
}

type mailThreadRecord struct {
	ID               string    `db:"id"`
	MailboxID        string    `db:"mailbox_id"`
	ProjectID        *string   `db:"project_id"`
	Subject          string    `db:"subject"`
	SubjectNorm      string    `db:"subject_norm"`
	TaskID           *string   `db:"task_id"`
	TriageStatus     string    `db:"triage_status"`
	ResolutionReason string    `db:"resolution_reason"`
	AssigneeID       *string   `db:"assignee_account_id"`
	FirstMessageAt   time.Time `db:"first_message_at"`
	LastMessageAt    time.Time `db:"last_message_at"`
	UnreadCount      int       `db:"unread_count"`
	MessageCount     int       `db:"message_count"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

type mailMessageRecord struct {
	ID             string     `db:"id"`
	ThreadID       string     `db:"thread_id"`
	MailboxID      string     `db:"mailbox_id"`
	UID            int64      `db:"uid"`
	MessageID      string     `db:"message_id"`
	Direction      string     `db:"direction"`
	FromAddr       string     `db:"from_addr"`
	FromName       string     `db:"from_name"`
	ToAddrs        []byte     `db:"to_addrs"`
	CcAddrs        []byte     `db:"cc_addrs"`
	Subject        string     `db:"subject"`
	SentAt         time.Time  `db:"sent_at"`
	SizeBytes      int64      `db:"size_bytes"`
	HasAttachments bool       `db:"has_attachments"`
	IsAutoSender   bool       `db:"is_auto_sender"`
	InReplyTo      string     `db:"in_reply_to"`
	Refs           []byte     `db:"refs"`
	BodyState      string     `db:"body_state"`
	BodyText       string     `db:"body_text"`
	BodyHTML       string     `db:"body_html"`
	BodyFetchedAt  *time.Time `db:"body_fetched_at"`
	Seen           bool       `db:"seen"`
	Flags          []byte     `db:"flags"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
	// IsNew is not a column: only UpsertMessage asks for it, and it reads the
	// tuple's xmax (zero for a row this command inserted, non-zero for one it
	// updated). Every other query leaves it false, which is why nothing in
	// toEntity looks at it.
	IsNew bool `db:"is_new"`
}

type mailAttachmentRecord struct {
	ID           string    `db:"id"`
	MessageID    string    `db:"message_id"`
	PartName     string    `db:"part_name"`
	FileName     string    `db:"file_name"`
	ContentType  string    `db:"content_type"`
	SizeBytes    int64     `db:"size_bytes"`
	StorageKey   string    `db:"storage_key"`
	AttachmentID *string   `db:"attachment_id"`
	CreatedAt    time.Time `db:"created_at"`
}

type mailOutboxRecord struct {
	ID                string    `db:"id"`
	MailboxID         string    `db:"mailbox_id"`
	ThreadID          *string   `db:"thread_id"`
	AccountID         *string   `db:"account_id"`
	IdempotencyKey    string    `db:"idempotency_key"`
	ToAddrs           []byte    `db:"to_addrs"`
	CcAddrs           []byte    `db:"cc_addrs"`
	Subject           string    `db:"subject"`
	SizeBytes         int64     `db:"size_bytes"`
	Status            string    `db:"status"`
	ProviderMessageID string    `db:"provider_message_id"`
	Attempts          int       `db:"attempts"`
	LastError         string    `db:"last_error"`
	CreatedAt         time.Time `db:"created_at"`
	UpdatedAt         time.Time `db:"updated_at"`
}

// mailStrings decodes a JSONB string list. An empty column reads as no list
// rather than an error: every list column in this schema is NOT NULL with a
// default, so a value that does not decode is a row written by something else
// and is worth failing on.
func mailStrings(raw []byte, column string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("mail repo: decode %s: %w", column, err)
	}
	return out, nil
}

// mailUUID parses a nullable uuid column.
func mailUUID(value *string, column string) (*uuid.UUID, error) {
	if value == nil {
		return nil, nil
	}
	parsed, err := uuid.Parse(*value)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse %s %q: %w", column, *value, err)
	}
	return &parsed, nil
}

// mailUUIDOrNil renders a nullable uuid for a parameter.
func mailUUIDOrNil(value *uuid.UUID) *string {
	if value == nil {
		return nil
	}
	rendered := value.String()
	return &rendered
}

// mailUUIDOrNull is the patch's version of the same render: the zero uuid means
// "put NULL back". A thread patch cannot express that with a nil pointer, because
// nil is already "leave the column alone", and handing the zero uuid over as text
// would fail the foreign key on tasks — there is no task with that id.
func mailUUIDOrNull(value uuid.UUID) *string {
	if value == uuid.Nil {
		return nil
	}
	rendered := value.String()
	return &rendered
}

// mailSecretOrEmpty renders the sealed credential an insert always writes: the
// column is NOT NULL, and an oauth mailbox is legitimately empty between its
// create and the consent round trip.
func mailSecretOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func (r *mailMailboxRecord) toEntity() (*maildom.Mailbox, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse mailbox id %q: %w", r.ID, err)
	}
	provider := maildom.Provider(r.Provider)
	if !provider.Valid() {
		return nil, fmt.Errorf("mail repo: mailbox %s stores provider %q, which this build does not speak", id, r.Provider)
	}
	kind := maildom.AuthKind(r.AuthKind)
	if !kind.Valid() {
		return nil, fmt.Errorf("mail repo: mailbox %s stores credential kind %q, which this build does not speak", id, r.AuthKind)
	}
	folders, err := mailStrings(r.Folders, "folders")
	if err != nil {
		return nil, err
	}
	projectID, err := mailUUID(r.ProjectID, "project_id")
	if err != nil {
		return nil, err
	}
	createdBy, err := mailUUID(r.CreatedBy, "created_by")
	if err != nil {
		return nil, err
	}
	return &maildom.Mailbox{
		ID:                  id,
		ProjectID:           projectID,
		Provider:            provider,
		Email:               r.Email,
		DisplayName:         r.DisplayName,
		AuthKind:            kind,
		ImapHost:            r.ImapHost,
		ImapPort:            r.ImapPort,
		SmtpHost:            r.SmtpHost,
		SmtpPort:            r.SmtpPort,
		Username:            r.Username,
		CredentialSecret:    r.CredentialSecret,
		HasCredential:       r.CredentialSecret != "",
		TokenExpiresAt:      r.TokenExpiresAt,
		Folders:             folders,
		BodyWindowDays:      r.BodyWindowDays,
		AllowSend:           r.AllowSend,
		Status:              maildom.MailboxStatus(r.Status),
		UIDValidity:         r.UIDValidity,
		LastUID:             r.LastUID,
		HighestModseq:       r.HighestModseq,
		LastSyncAt:          r.LastSyncAt,
		NextAttemptAt:       r.NextAttemptAt,
		ConsecutiveFailures: r.ConsecutiveFailures,
		LastError:           r.LastError,
		CreatedBy:           createdBy,
		CreatedAt:           r.CreatedAt,
		UpdatedAt:           r.UpdatedAt,
	}, nil
}

func (r *mailThreadRecord) toEntity() (*maildom.Thread, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse thread id %q: %w", r.ID, err)
	}
	mailboxID, err := uuid.Parse(r.MailboxID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse mailbox_id %q: %w", r.MailboxID, err)
	}
	projectID, err := mailUUID(r.ProjectID, "project_id")
	if err != nil {
		return nil, err
	}
	taskID, err := mailUUID(r.TaskID, "task_id")
	if err != nil {
		return nil, err
	}
	assignee, err := mailUUID(r.AssigneeID, "assignee_account_id")
	if err != nil {
		return nil, err
	}
	return &maildom.Thread{
		ID:               id,
		MailboxID:        mailboxID,
		ProjectID:        projectID,
		Subject:          r.Subject,
		SubjectNorm:      r.SubjectNorm,
		TaskID:           taskID,
		TriageStatus:     maildom.TriageStatus(r.TriageStatus),
		ResolutionReason: maildom.ResolutionReason(r.ResolutionReason),
		AssigneeID:       assignee,
		FirstMessageAt:   r.FirstMessageAt,
		LastMessageAt:    r.LastMessageAt,
		UnreadCount:      r.UnreadCount,
		MessageCount:     r.MessageCount,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
	}, nil
}

func (r *mailMessageRecord) toEntity() (*maildom.Message, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse message id %q: %w", r.ID, err)
	}
	threadID, err := uuid.Parse(r.ThreadID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse thread_id %q: %w", r.ThreadID, err)
	}
	mailboxID, err := uuid.Parse(r.MailboxID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse mailbox_id %q: %w", r.MailboxID, err)
	}
	toAddrs, err := mailStrings(r.ToAddrs, "to_addrs")
	if err != nil {
		return nil, err
	}
	ccAddrs, err := mailStrings(r.CcAddrs, "cc_addrs")
	if err != nil {
		return nil, err
	}
	refs, err := mailStrings(r.Refs, "refs")
	if err != nil {
		return nil, err
	}
	flags, err := mailStrings(r.Flags, "flags")
	if err != nil {
		return nil, err
	}
	return &maildom.Message{
		ID:             id,
		ThreadID:       threadID,
		MailboxID:      mailboxID,
		UID:            r.UID,
		MessageID:      r.MessageID,
		Direction:      maildom.Direction(r.Direction),
		FromAddr:       r.FromAddr,
		FromName:       r.FromName,
		ToAddrs:        toAddrs,
		CcAddrs:        ccAddrs,
		Subject:        r.Subject,
		SentAt:         r.SentAt,
		SizeBytes:      r.SizeBytes,
		HasAttachments: r.HasAttachments,
		IsAutoSender:   r.IsAutoSender,
		InReplyTo:      r.InReplyTo,
		Refs:           refs,
		BodyState:      maildom.BodyState(r.BodyState),
		BodyText:       r.BodyText,
		BodyHTML:       r.BodyHTML,
		BodyFetchedAt:  r.BodyFetchedAt,
		Seen:           r.Seen,
		Flags:          flags,
		CreatedAt:      r.CreatedAt,
		UpdatedAt:      r.UpdatedAt,
	}, nil
}

func (r *mailAttachmentRecord) toEntity() (*maildom.Attachment, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse attachment id %q: %w", r.ID, err)
	}
	messageID, err := uuid.Parse(r.MessageID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse message_id %q: %w", r.MessageID, err)
	}
	attachmentID, err := mailUUID(r.AttachmentID, "attachment_id")
	if err != nil {
		return nil, err
	}
	return &maildom.Attachment{
		ID:           id,
		MessageID:    messageID,
		PartName:     r.PartName,
		FileName:     r.FileName,
		ContentType:  r.ContentType,
		SizeBytes:    r.SizeBytes,
		StorageKey:   r.StorageKey,
		AttachmentID: attachmentID,
		CreatedAt:    r.CreatedAt,
	}, nil
}

func (r *mailOutboxRecord) toEntity() (*maildom.OutboxEntry, error) {
	id, err := uuid.Parse(r.ID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse outbox id %q: %w", r.ID, err)
	}
	mailboxID, err := uuid.Parse(r.MailboxID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: parse mailbox_id %q: %w", r.MailboxID, err)
	}
	threadID, err := mailUUID(r.ThreadID, "thread_id")
	if err != nil {
		return nil, err
	}
	accountID, err := mailUUID(r.AccountID, "account_id")
	if err != nil {
		return nil, err
	}
	toAddrs, err := mailStrings(r.ToAddrs, "to_addrs")
	if err != nil {
		return nil, err
	}
	ccAddrs, err := mailStrings(r.CcAddrs, "cc_addrs")
	if err != nil {
		return nil, err
	}
	return &maildom.OutboxEntry{
		ID:                id,
		MailboxID:         mailboxID,
		ThreadID:          threadID,
		AccountID:         accountID,
		IdempotencyKey:    r.IdempotencyKey,
		ToAddrs:           toAddrs,
		CcAddrs:           ccAddrs,
		Subject:           r.Subject,
		SizeBytes:         r.SizeBytes,
		Status:            maildom.OutboxStatus(r.Status),
		ProviderMessageID: r.ProviderMessageID,
		Attempts:          r.Attempts,
		LastError:         r.LastError,
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
	}, nil
}

// MailRepository is the sqlx implementation of maildom.Repository (migration
// 000128).
type MailRepository struct {
	db *sqlx.DB
}

var _ maildom.Repository = (*MailRepository)(nil)

// NewMailRepository returns a new MailRepository.
func NewMailRepository(db *sqlx.DB) *MailRepository {
	return &MailRepository{db: db}
}

// Mailboxes -------------------------------------------------------------------

// ListMailboxes returns one project's own mailboxes, ordered by address.
func (r *MailRepository) ListMailboxes(ctx context.Context, projectID uuid.UUID) ([]*maildom.Mailbox, error) {
	return r.listMailboxes(ctx, `project_id = $1`, projectID)
}

// ListWorkspaceMailboxes returns the rows whose project_id is NULL.
func (r *MailRepository) ListWorkspaceMailboxes(ctx context.Context) ([]*maildom.Mailbox, error) {
	return r.listMailboxes(ctx, `project_id IS NULL`)
}

func (r *MailRepository) listMailboxes(ctx context.Context, where string, args ...any) ([]*maildom.Mailbox, error) {
	var recs []mailMailboxRecord
	if err := r.db.SelectContext(ctx, &recs,
		`SELECT `+mailMailboxColumns+` FROM mail_mailboxes WHERE `+where+` ORDER BY lower(email), email`, args...); err != nil {
		return nil, fmt.Errorf("mail repo: list mailboxes: %w", err)
	}
	out := make([]*maildom.Mailbox, 0, len(recs))
	for i := range recs {
		mailbox, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, mailbox)
	}
	return out, nil
}

// GetMailbox returns one mailbox including its sealed credential.
func (r *MailRepository) GetMailbox(ctx context.Context, id uuid.UUID) (*maildom.Mailbox, error) {
	var rec mailMailboxRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+mailMailboxColumns+` FROM mail_mailboxes WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: get mailbox: %w", err)
	}
	return rec.toEntity()
}

// CreateMailbox inserts a mailbox. Address uniqueness is the database's
// per-scope case-insensitive index, so two concurrent creates cannot both
// succeed.
func (r *MailRepository) CreateMailbox(ctx context.Context, w maildom.MailboxWrite, createdBy *uuid.UUID) (*maildom.Mailbox, error) {
	var rec mailMailboxRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO mail_mailboxes
			(project_id, provider, email, display_name, auth_kind, imap_host, imap_port,
			 smtp_host, smtp_port, username, credential_secret, token_expires_at, folders,
			 body_window_days, allow_send, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb, $14, $15, $16, $17)
		RETURNING `+mailMailboxColumns,
		mailUUIDOrNil(w.ProjectID), string(w.Provider), w.Email, w.DisplayName, string(w.AuthKind),
		w.ImapHost, w.ImapPort, w.SmtpHost, w.SmtpPort, w.Username, mailSecretOrEmpty(w.CredentialSecret),
		w.TokenExpiresAt, jsonStrings(w.Folders), w.BodyWindowDays, w.AllowSend, string(w.Status),
		mailUUIDOrNil(createdBy)).StructScan(&rec)
	if err != nil {
		if isMailUniqueViolation(err) {
			return nil, maildom.ErrEmailTaken
		}
		return nil, fmt.Errorf("mail repo: create mailbox: %w", err)
	}
	return rec.toEntity()
}

// UpdateMailbox writes the merged row; a nil CredentialSecret keeps the stored
// one, which is what the edit form sends when the credential is left alone.
func (r *MailRepository) UpdateMailbox(ctx context.Context, id uuid.UUID, w maildom.MailboxWrite) (*maildom.Mailbox, error) {
	var rec mailMailboxRecord
	err := r.db.QueryRowxContext(ctx, `
		UPDATE mail_mailboxes
		SET project_id = $2,
		    provider = $3,
		    email = $4,
		    display_name = $5,
		    auth_kind = $6,
		    imap_host = $7,
		    imap_port = $8,
		    smtp_host = $9,
		    smtp_port = $10,
		    username = $11,
		    credential_secret = COALESCE($12, credential_secret),
		    token_expires_at = $13,
		    folders = $14::jsonb,
		    body_window_days = $15,
		    allow_send = $16,
		    status = $17,
		    updated_at = now()
		WHERE id = $1
		RETURNING `+mailMailboxColumns,
		id, mailUUIDOrNil(w.ProjectID), string(w.Provider), w.Email, w.DisplayName, string(w.AuthKind),
		w.ImapHost, w.ImapPort, w.SmtpHost, w.SmtpPort, w.Username, w.CredentialSecret,
		w.TokenExpiresAt, jsonStrings(w.Folders), w.BodyWindowDays, w.AllowSend, string(w.Status),
	).StructScan(&rec)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		if isMailUniqueViolation(err) {
			return nil, maildom.ErrEmailTaken
		}
		return nil, fmt.Errorf("mail repo: update mailbox: %w", err)
	}
	return rec.toEntity()
}

// DeleteMailbox removes the mailbox. Its threads, letters and attachments go with
// it by cascade, and the send ledger's rows for it too: a mailbox that is gone
// has no history left to answer questions about.
func (r *MailRepository) DeleteMailbox(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM mail_mailboxes WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("mail repo: delete mailbox: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mail repo: delete mailbox rows: %w", err)
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}

// SetMailboxStatus flips a mailbox active/frozen/revoked.
func (r *MailRepository) SetMailboxStatus(ctx context.Context, id uuid.UUID, status maildom.MailboxStatus) error {
	if _, err := r.db.ExecContext(ctx,
		`UPDATE mail_mailboxes SET status = $2, updated_at = now() WHERE id = $1`, id, string(status)); err != nil {
		return fmt.Errorf("mail repo: set mailbox status: %w", err)
	}
	return nil
}

// StoreCredential writes the sealed token and its expiry after a consent round
// trip, leaving every other column alone.
func (r *MailRepository) StoreCredential(ctx context.Context, id uuid.UUID, secret string, expiresAt *time.Time) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE mail_mailboxes SET credential_secret = $2, token_expires_at = $3, updated_at = now() WHERE id = $1`,
		id, secret, expiresAt)
	if err != nil {
		return fmt.Errorf("mail repo: store credential: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mail repo: store credential rows: %w", err)
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}

// ListMailboxesDue returns the mailboxes the worker may sync now. Never-attempted
// rows come first, then the ones that have gone longest without a pass.
//
// The order is on last_sync_at rather than on next_attempt_at because a successful
// pass clears the backoff column to NULL, and NULL sorts first: ordered by it, the
// healthy mailboxes of a busy installation occupy the page every tick and the one
// that keeps failing — which is the row whose next_attempt_at is set — is cut off by
// the limit and never retried. That is precisely the mailbox whose last_error someone
// needs to read. next_attempt_at stays the gate; how overdue a mailbox is decides
// only who goes first.
func (r *MailRepository) ListMailboxesDue(ctx context.Context, now time.Time, limit int) ([]*maildom.Mailbox, error) {
	if limit <= 0 || limit > maildom.MaxMailboxSyncPageSize {
		limit = maildom.MaxMailboxSyncPageSize
	}
	var recs []mailMailboxRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+mailMailboxColumns+` FROM mail_mailboxes
		WHERE status = 'active' AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
		ORDER BY last_sync_at NULLS FIRST, lower(email)
		LIMIT $2`, now, limit); err != nil {
		return nil, fmt.Errorf("mail repo: list mailboxes due: %w", err)
	}
	out := make([]*maildom.Mailbox, 0, len(recs))
	for i := range recs {
		mailbox, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, mailbox)
	}
	return out, nil
}

// RecordSyncSuccess writes the cursor and clears the backoff in one statement.
func (r *MailRepository) RecordSyncSuccess(ctx context.Context, id uuid.UUID, cursor maildom.SyncCursor) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mail_mailboxes SET
			uidvalidity = $2,
			last_uid = $3,
			highest_modseq = $4,
			last_sync_at = $5,
			next_attempt_at = NULL,
			consecutive_failures = 0,
			last_error = '',
			updated_at = now()
		WHERE id = $1`, id, cursor.UIDValidity, cursor.LastUID, cursor.HighestModseq, cursor.SyncedAt)
	if err != nil {
		return fmt.Errorf("mail repo: record sync success: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mail repo: record sync success rows: %w", err)
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}

// RecordSyncFailure increments the failure counter, stores the reason and pushes
// the next attempt out. The backoff itself is the caller's: it knows how many
// attempts this mailbox has already burned.
func (r *MailRepository) RecordSyncFailure(ctx context.Context, id uuid.UUID, reason string, nextAttempt time.Time) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mail_mailboxes SET
			consecutive_failures = consecutive_failures + 1,
			last_error = $2,
			next_attempt_at = $3,
			updated_at = now()
		WHERE id = $1`, id, reason, nextAttempt)
	if err != nil {
		return fmt.Errorf("mail repo: record sync failure: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mail repo: record sync failure rows: %w", err)
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}

// isMailUniqueViolation reports whether err is a 23505, which in this schema can
// only come from one of the mailbox's per-scope address indexes or from one of
// the letters' two uniqueness constraints.
func isMailUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// Threads ---------------------------------------------------------------------

// ListThreads answers the list screen: one project's threads, newest activity
// first, narrowed by the filter.
func (r *MailRepository) ListThreads(ctx context.Context, filter maildom.ThreadFilter) ([]*maildom.Thread, error) {
	where := []string{"t.project_id = $1"}
	args := []any{filter.ProjectID}
	next := 2
	if filter.MailboxID != nil {
		where = append(where, fmt.Sprintf("t.mailbox_id = $%d", next))
		args = append(args, *filter.MailboxID)
		next++
	}
	if filter.Status != nil {
		where = append(where, fmt.Sprintf("t.triage_status = $%d", next))
		args = append(args, string(*filter.Status))
		next++
	}
	if filter.TaskID != nil {
		where = append(where, fmt.Sprintf("t.task_id = $%d", next))
		args = append(args, *filter.TaskID)
		next++
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		// The subject is matched on its folded form, so "заявка" finds a thread
		// whose subject arrived as "Re: Заявка"; the sender is matched on any of
		// the thread's letters, because a request is often found by who wrote it.
		where = append(where, fmt.Sprintf(`(t.subject_norm ILIKE $%d OR EXISTS (
			SELECT 1 FROM mail_messages m WHERE m.thread_id = t.id
			  AND (m.from_addr ILIKE $%d OR m.from_name ILIKE $%d)))`, next, next, next))
		args = append(args, "%"+search+"%")
		next++
	}
	limit := filter.Limit
	if limit <= 0 || limit > maildom.MaxThreadPageSize {
		limit = maildom.DefaultThreadPageSize
	}
	args = append(args, limit, filter.Offset)
	query := fmt.Sprintf(`SELECT `+mailThreadColumnsT+` FROM mail_threads t
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY t.last_message_at DESC
		LIMIT $%d OFFSET $%d`, next, next+1)
	var recs []mailThreadRecord
	if err := r.db.SelectContext(ctx, &recs, query, args...); err != nil {
		return nil, fmt.Errorf("mail repo: list threads: %w", err)
	}
	return mailThreadsOf(recs)
}

func mailThreadsOf(recs []mailThreadRecord) ([]*maildom.Thread, error) {
	out := make([]*maildom.Thread, 0, len(recs))
	for i := range recs {
		thread, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, thread)
	}
	return out, nil
}

// GetThread returns one thread.
func (r *MailRepository) GetThread(ctx context.Context, id uuid.UUID) (*maildom.Thread, error) {
	var rec mailThreadRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+mailThreadColumns+` FROM mail_threads WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: get thread: %w", err)
	}
	return rec.toEntity()
}

// CreateThread inserts the request a letter created.
func (r *MailRepository) CreateThread(ctx context.Context, w maildom.ThreadWrite) (*maildom.Thread, error) {
	var rec mailThreadRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO mail_threads
			(mailbox_id, project_id, subject, subject_norm, task_id, triage_status,
			 assignee_account_id, first_message_at, last_message_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING `+mailThreadColumns,
		w.MailboxID, mailUUIDOrNil(w.ProjectID), w.Subject, w.SubjectNorm, mailUUIDOrNil(w.TaskID),
		string(w.TriageStatus), mailUUIDOrNil(w.AssigneeID), w.FirstMessageAt, w.LastMessageAt,
	).StructScan(&rec)
	if err != nil {
		return nil, fmt.Errorf("mail repo: create thread: %w", err)
	}
	return rec.toEntity()
}

// UpdateThread applies a partial patch.
func (r *MailRepository) UpdateThread(ctx context.Context, id uuid.UUID, patch maildom.ThreadPatch) (*maildom.Thread, error) {
	sets := []string{"updated_at = now()"}
	args := []any{id}
	next := 2
	add := func(column string, value any) {
		sets = append(sets, fmt.Sprintf("%s = $%d", column, next))
		args = append(args, value)
		next++
	}
	if patch.Subject != nil {
		add("subject", *patch.Subject)
	}
	if patch.SubjectNorm != nil {
		add("subject_norm", *patch.SubjectNorm)
	}
	if patch.TriageStatus != nil {
		add("triage_status", string(*patch.TriageStatus))
	}
	if patch.ResolutionReason != nil {
		add("resolution_reason", string(*patch.ResolutionReason))
	}
	if patch.TaskID != nil {
		add("task_id", mailUUIDOrNull(*patch.TaskID))
	}
	if patch.AssigneeID != nil {
		add("assignee_account_id", mailUUIDOrNull(*patch.AssigneeID))
	}
	if patch.LastMessageAt != nil {
		add("last_message_at", *patch.LastMessageAt)
	}
	if patch.MessageCount != nil {
		add("message_count", *patch.MessageCount)
	}
	if patch.UnreadCount != nil {
		add("unread_count", *patch.UnreadCount)
	}
	query := `UPDATE mail_threads SET ` + strings.Join(sets, ", ") + ` WHERE id = $1
		RETURNING ` + mailThreadColumns
	var rec mailThreadRecord
	if err := r.db.QueryRowxContext(ctx, query, args...).StructScan(&rec); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, maildom.ErrNotFound
		}
		return nil, fmt.Errorf("mail repo: update thread: %w", err)
	}
	return rec.toEntity()
}

// FindThreadByRefs is the strong match: the first thread of this mailbox holding
// any of the letter's References.
func (r *MailRepository) FindThreadByRefs(ctx context.Context, mailboxID uuid.UUID, refs []string) (*maildom.Thread, error) {
	// "Holds any of these" is not one GIN predicate, so it is written as one
	// containment per reference OR-ed together. Each side of the OR is indexable
	// on its own, which is what the GIN index on refs answers.
	var clauses []string
	args := []any{mailboxID}
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		clauses = append(clauses, fmt.Sprintf("m.refs @> $%d::jsonb", len(args)+1))
		args = append(args, jsonStrings([]string{ref}))
	}
	if len(clauses) == 0 {
		return nil, maildom.ErrNotFound
	}
	var rec mailThreadRecord
	query := `SELECT ` + mailThreadColumnsT + ` FROM mail_threads t
		JOIN mail_messages m ON m.thread_id = t.id
		WHERE t.mailbox_id = $1 AND (` + strings.Join(clauses, " OR ") + `)
		ORDER BY t.last_message_at DESC
		LIMIT 1`
	err := r.db.GetContext(ctx, &rec, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: find thread by refs: %w", err)
	}
	return rec.toEntity()
}

// FindThreadBySubject is the fallback match, on the folded subject.
func (r *MailRepository) FindThreadBySubject(ctx context.Context, mailboxID uuid.UUID, subjectNorm string) (*maildom.Thread, error) {
	if strings.TrimSpace(subjectNorm) == "" {
		return nil, maildom.ErrNotFound
	}
	var rec mailThreadRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+mailThreadColumns+` FROM mail_threads
		WHERE mailbox_id = $1 AND subject_norm = $2
		ORDER BY last_message_at DESC
		LIMIT 1`, mailboxID, subjectNorm)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: find thread by subject: %w", err)
	}
	return rec.toEntity()
}

// ThreadsForTask answers "which requests came from this task" in the task card.
func (r *MailRepository) ThreadsForTask(ctx context.Context, taskID uuid.UUID) ([]*maildom.Thread, error) {
	var recs []mailThreadRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+mailThreadColumns+` FROM mail_threads
		WHERE task_id = $1
		ORDER BY last_message_at DESC`, taskID); err != nil {
		return nil, fmt.Errorf("mail repo: threads for task: %w", err)
	}
	return mailThreadsOf(recs)
}

// ResolveForTask is the one-directional derivation: completing a task resolves the
// threads linked to it. A thread a person closed by hand ('manual') or closed as
// 'final' is not touched — those are decisions, and a task's state is not
// authority over them.
//
// It answers with the ids that changed rather than a count because the caller has
// to announce each one: a thread closed by a task nobody is looking at is still a
// thread a triage screen is showing.
func (r *MailRepository) ResolveForTask(ctx context.Context, taskID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.SelectContext(ctx, &ids, `
		UPDATE mail_threads SET
			triage_status = 'resolved',
			resolution_reason = 'task_done',
			updated_at = now()
		WHERE task_id = $1
		  AND triage_status <> 'resolved'
		  AND resolution_reason IN ('none', 'answered', 'task_done')
		RETURNING id`, taskID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: resolve threads for task: %w", err)
	}
	return ids, nil
}

// ReopenForTask rolls back exactly the threads a completed task had resolved.
func (r *MailRepository) ReopenForTask(ctx context.Context, taskID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.SelectContext(ctx, &ids, `
		UPDATE mail_threads SET
			triage_status = 'new',
			resolution_reason = 'none',
			updated_at = now()
		WHERE task_id = $1 AND triage_status = 'resolved' AND resolution_reason = 'task_done'
		RETURNING id`, taskID)
	if err != nil {
		return nil, fmt.Errorf("mail repo: reopen threads for task: %w", err)
	}
	return ids, nil
}

// RecordArrival folds one stored letter into its thread's counters. It is one
// statement so two concurrent sync passes cannot lose an increment, and the
// newest activity only ever moves forward: a letter stored out of order (a reply
// that arrived before the question) must not drag the thread to the bottom.
func (r *MailRepository) RecordArrival(ctx context.Context, threadID uuid.UUID, at time.Time, countUnread bool) error {
	unread := 0
	if countUnread {
		unread = 1
	}
	res, err := r.db.ExecContext(ctx, `
		UPDATE mail_threads SET
			message_count = message_count + 1,
			last_message_at = GREATEST(last_message_at, $2),
			unread_count = unread_count + $3,
			updated_at = now()
		WHERE id = $1`, threadID, at, unread)
	if err != nil {
		return fmt.Errorf("mail repo: record thread arrival: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mail repo: record thread arrival rows: %w", err)
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}

// ClaimTaskCreation — see maildom.Repository.ClaimTaskCreation. One statement, so two
// people clicking "create a task" on the same request at the same moment cannot both
// win: the row's task_id is what the claim is checked against, and an expired claim is
// overwritten rather than waited out.
func (r *MailRepository) ClaimTaskCreation(ctx context.Context, id uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mail_threads SET task_creation_claimed_at = now()
		WHERE id = $1 AND task_id IS NULL
			AND (task_creation_claimed_at IS NULL OR task_creation_claimed_at < $2)`,
		id, time.Now().Add(-maildom.TaskCreationClaimTTL))
	if err != nil {
		return false, fmt.Errorf("mail repo: claim task creation: %w", err)
	}
	claimed, err := mailRowsAffected(res, "claim task creation")
	if err != nil {
		return false, err
	}
	return claimed > 0, nil
}

func mailRowsAffected(res sql.Result, what string) (int, error) {
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("mail repo: %s rows: %w", what, err)
	}
	return int(affected), nil
}

// Messages --------------------------------------------------------------------

// UpsertMessage stores one letter keyed on (mailbox_id, uid).
func (r *MailRepository) UpsertMessage(ctx context.Context, w maildom.MessageWrite) (*maildom.Message, bool, error) {
	var rec mailMessageRecord
	// The body columns are absent from the conflict update on purpose. A letter
	// first seen outside the mailbox's activity window is stored with headers
	// only, and a later pass may have fetched its body; overwriting that with the
	// empty body of a headers-only re-sync would throw away work and force a
	// second fetch. The body is written by StoreBody and by the insert alone.
	//
	// xmax = 0 is how the command says "inserted" without a second round trip: a
	// tuple this statement wrote carries no xmax, while the update branch writes a
	// new tuple version that does.
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO mail_messages
			(thread_id, mailbox_id, uid, message_id, direction, from_addr, from_name, to_addrs,
			 cc_addrs, subject, sent_at, size_bytes, has_attachments, is_auto_sender, in_reply_to,
			 refs, body_state, body_text, body_html, body_fetched_at, seen, flags)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9::jsonb, $10, $11, $12, $13, $14, $15,
			 $16::jsonb, $17, $18, $19, $20, $21, $22::jsonb)
		ON CONFLICT (mailbox_id, uid) DO UPDATE SET
			thread_id = EXCLUDED.thread_id,
			message_id = EXCLUDED.message_id,
			direction = EXCLUDED.direction,
			from_addr = EXCLUDED.from_addr,
			from_name = EXCLUDED.from_name,
			to_addrs = EXCLUDED.to_addrs,
			cc_addrs = EXCLUDED.cc_addrs,
			subject = EXCLUDED.subject,
			sent_at = EXCLUDED.sent_at,
			size_bytes = EXCLUDED.size_bytes,
			has_attachments = EXCLUDED.has_attachments,
			is_auto_sender = EXCLUDED.is_auto_sender,
			in_reply_to = EXCLUDED.in_reply_to,
			refs = EXCLUDED.refs,
			seen = mail_messages.seen OR EXCLUDED.seen,
			flags = EXCLUDED.flags,
			updated_at = now()
		RETURNING `+mailMessageColumns+`, (xmax = 0) AS is_new`,
		w.ThreadID, w.MailboxID, w.UID, w.MessageID, string(w.Direction), w.FromAddr, w.FromName,
		jsonStrings(w.ToAddrs), jsonStrings(w.CcAddrs), w.Subject, w.SentAt, w.SizeBytes,
		w.HasAttach, w.AutoSender, w.InReplyTo, jsonStrings(w.Refs), string(w.BodyState),
		w.BodyText, w.BodyHTML, w.BodyFetchedAt, w.Seen, jsonStrings(w.Flags),
	).StructScan(&rec)
	if err != nil {
		// The second uniqueness constraint is the partial one on
		// (mailbox_id, message_id): a letter the provider re-issued in another
		// folder carries the same Message-ID under a different UID. That is the
		// same letter already stored, so the caller is told which case it is
		// rather than getting a duplicate row — and it is not ErrNotFound,
		// because the letter is there.
		if isMailUniqueViolation(err) {
			return nil, false, maildom.ErrMessageDuplicate
		}
		return nil, false, fmt.Errorf("mail repo: upsert message: %w", err)
	}
	message, err := rec.toEntity()
	if err != nil {
		return nil, false, err
	}
	return message, rec.IsNew, nil
}

// GetMessage returns one letter with its body.
func (r *MailRepository) GetMessage(ctx context.Context, id uuid.UUID) (*maildom.Message, error) {
	var rec mailMessageRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+mailMessageColumns+` FROM mail_messages WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: get message: %w", err)
	}
	return rec.toEntity()
}

// ListMessages returns one thread's letters, oldest first.
func (r *MailRepository) ListMessages(ctx context.Context, threadID uuid.UUID) ([]*maildom.Message, error) {
	var recs []mailMessageRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+mailMessageColumns+` FROM mail_messages
		WHERE thread_id = $1
		ORDER BY sent_at, uid`, threadID); err != nil {
		return nil, fmt.Errorf("mail repo: list messages: %w", err)
	}
	out := make([]*maildom.Message, 0, len(recs))
	for i := range recs {
		message, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, message)
	}
	return out, nil
}

// ListMessageHeaders returns the same letters without their bodies: what a thread
// list shows before anyone opens it.
func (r *MailRepository) ListMessageHeaders(ctx context.Context, threadID uuid.UUID) ([]*maildom.Message, error) {
	var recs []mailMessageRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+mailMessageHeaderColumns+` FROM mail_messages
		WHERE thread_id = $1
		ORDER BY sent_at, uid`, threadID); err != nil {
		return nil, fmt.Errorf("mail repo: list message headers: %w", err)
	}
	out := make([]*maildom.Message, 0, len(recs))
	for i := range recs {
		message, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		// A headers-only projection leaves the body fields at their zero values,
		// which would read as "no body" rather than "not loaded". The state is
		// what says which of the two it is, and it is in the projection.
		out = append(out, message)
	}
	return out, nil
}

// FindMessageByMessageID is the second key: the letter in this mailbox carrying
// this Message-ID.
func (r *MailRepository) FindMessageByMessageID(ctx context.Context, mailboxID uuid.UUID, messageID string) (*maildom.Message, error) {
	if strings.TrimSpace(messageID) == "" {
		return nil, maildom.ErrNotFound
	}
	var rec mailMessageRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+mailMessageColumns+` FROM mail_messages
		WHERE mailbox_id = $1 AND message_id = $2
		LIMIT 1`, mailboxID, messageID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: find message by message-id: %w", err)
	}
	return rec.toEntity()
}

// StoreBody writes a fetched body and stamps the time.
func (r *MailRepository) StoreBody(ctx context.Context, id uuid.UUID, text, html string, fetchedAt time.Time) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mail_messages SET
			body_state = 'full',
			body_text = $2,
			body_html = $3,
			body_fetched_at = $4,
			updated_at = now()
		WHERE id = $1`, id, text, html, fetchedAt)
	if err != nil {
		return fmt.Errorf("mail repo: store body: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mail repo: store body rows: %w", err)
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}

// MarkThreadSeen clears a thread's unread badge: every unseen letter becomes
// seen, and the counter is recomputed from what is still unseen rather than
// decremented by a delta. A delta is what loses a letter that arrived between the
// two writes.
func (r *MailRepository) MarkThreadSeen(ctx context.Context, threadID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx,
		`UPDATE mail_messages SET seen = TRUE, updated_at = now()
		 WHERE thread_id = $1 AND seen = FALSE`, threadID); err != nil {
		return fmt.Errorf("mail repo: mark thread seen: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, `
		UPDATE mail_threads SET
			unread_count = (SELECT count(*) FROM mail_messages m
			               WHERE m.thread_id = mail_threads.id AND m.seen = FALSE),
			updated_at = now()
		WHERE id = $1`, threadID); err != nil {
		return fmt.Errorf("mail repo: recount thread unread: %w", err)
	}
	return nil
}

// Attachments -----------------------------------------------------------------

// UpsertAttachment stores one part keyed on (message_id, part_name).
func (r *MailRepository) UpsertAttachment(ctx context.Context, w maildom.AttachmentWrite) (*maildom.Attachment, error) {
	var rec mailAttachmentRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO mail_attachments
			(message_id, part_name, file_name, content_type, size_bytes, storage_key, attachment_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (message_id, part_name) DO UPDATE SET
			file_name = EXCLUDED.file_name,
			content_type = EXCLUDED.content_type,
			size_bytes = EXCLUDED.size_bytes,
			storage_key = COALESCE(NULLIF(EXCLUDED.storage_key, ''), mail_attachments.storage_key),
			attachment_id = COALESCE(EXCLUDED.attachment_id, mail_attachments.attachment_id)
		RETURNING `+mailAttachmentColumns,
		w.MessageID, w.PartName, w.FileName, w.ContentType, w.SizeBytes, w.StorageKey,
		mailUUIDOrNil(w.AttachmentID),
	).StructScan(&rec)
	if err != nil {
		return nil, fmt.Errorf("mail repo: upsert attachment: %w", err)
	}
	return rec.toEntity()
}

// ListAttachments returns one letter's parts.
func (r *MailRepository) ListAttachments(ctx context.Context, messageID uuid.UUID) ([]*maildom.Attachment, error) {
	var recs []mailAttachmentRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+mailAttachmentColumns+` FROM mail_attachments
		WHERE message_id = $1
		ORDER BY part_name`, messageID); err != nil {
		return nil, fmt.Errorf("mail repo: list attachments: %w", err)
	}
	out := make([]*maildom.Attachment, 0, len(recs))
	for i := range recs {
		attachment, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, attachment)
	}
	return out, nil
}

// SetAttachmentStorage records the object-storage key once the bytes were fetched.
func (r *MailRepository) SetAttachmentStorage(ctx context.Context, id uuid.UUID, storageKey string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE mail_attachments SET storage_key = $2 WHERE id = $1`, id, storageKey)
	if err != nil {
		return fmt.Errorf("mail repo: set attachment storage: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mail repo: set attachment storage rows: %w", err)
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}

// SetAttachmentTask links the copy that was attached to a task. The stored object
// key survives, which is why clearing the link does not make the next sync fetch
// the bytes again.
func (r *MailRepository) SetAttachmentTask(ctx context.Context, id uuid.UUID, attachmentID *uuid.UUID) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE mail_attachments SET attachment_id = $2 WHERE id = $1`, id, mailUUIDOrNil(attachmentID))
	if err != nil {
		return fmt.Errorf("mail repo: set attachment task: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mail repo: set attachment task rows: %w", err)
	}
	if affected == 0 {
		return maildom.ErrNotFound
	}
	return nil
}

// Outbox ----------------------------------------------------------------------

// EnqueueOutbox adds one send and reports whether the row is new. A key the
// mailbox already used returns the stored row instead of a second one.
func (r *MailRepository) EnqueueOutbox(ctx context.Context, w maildom.OutboxWrite) (*maildom.OutboxEntry, bool, error) {
	var rec mailOutboxRecord
	err := r.db.QueryRowxContext(ctx, `
		INSERT INTO mail_outbox
			(mailbox_id, thread_id, account_id, idempotency_key, to_addrs, cc_addrs, subject, size_bytes)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7, $8)
		ON CONFLICT (mailbox_id, idempotency_key) DO NOTHING
		RETURNING `+mailOutboxColumns,
		w.MailboxID, mailUUIDOrNil(w.ThreadID), mailUUIDOrNil(w.AccountID), w.IdempotencyKey,
		jsonStrings(w.ToAddrs), jsonStrings(w.CcAddrs), w.Subject, w.SizeBytes,
	).StructScan(&rec)
	if err == nil {
		entry, convErr := rec.toEntity()
		return entry, true, convErr
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, fmt.Errorf("mail repo: enqueue outbox: %w", err)
	}
	// DO NOTHING returns no row, which reads as no rows: the key was already
	// used, so the answer is the send that is already recorded rather than an
	// error.
	entry, lookupErr := r.GetOutboxByKey(ctx, w.MailboxID, w.IdempotencyKey)
	if lookupErr != nil {
		return nil, false, lookupErr
	}
	return entry, false, nil
}

// GetOutbox returns one ledger row.
func (r *MailRepository) GetOutbox(ctx context.Context, id uuid.UUID) (*maildom.OutboxEntry, error) {
	var rec mailOutboxRecord
	err := r.db.GetContext(ctx, &rec,
		`SELECT `+mailOutboxColumns+` FROM mail_outbox WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: get outbox: %w", err)
	}
	return rec.toEntity()
}

// GetOutboxByKey returns the ledger row one idempotency key produced.
func (r *MailRepository) GetOutboxByKey(ctx context.Context, mailboxID uuid.UUID, idempotencyKey string) (*maildom.OutboxEntry, error) {
	var rec mailOutboxRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+mailOutboxColumns+` FROM mail_outbox
		WHERE mailbox_id = $1 AND idempotency_key = $2`, mailboxID, idempotencyKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, maildom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mail repo: get outbox by key: %w", err)
	}
	return rec.toEntity()
}

// ListOutboxUnsent returns the queued rows, oldest first.
func (r *MailRepository) ListOutboxUnsent(ctx context.Context, limit int) ([]*maildom.OutboxEntry, error) {
	if limit <= 0 || limit > maildom.MaxOutboxPageSize {
		limit = maildom.MaxOutboxPageSize
	}
	var recs []mailOutboxRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+mailOutboxColumns+` FROM mail_outbox
		WHERE status = 'queued'
		ORDER BY created_at
		LIMIT $1`, limit); err != nil {
		return nil, fmt.Errorf("mail repo: list outbox unsent: %w", err)
	}
	out := make([]*maildom.OutboxEntry, 0, len(recs))
	for i := range recs {
		entry, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, nil
}

// ListOutboxByMailbox is one mailbox's send ledger, newest first: what the
// settings block and the thread screen show, including the rows already sent. The
// retry sweep uses ListOutboxUnsent instead, because it must not see them.
func (r *MailRepository) ListOutboxByMailbox(ctx context.Context, mailboxID uuid.UUID, limit int) ([]*maildom.OutboxEntry, error) {
	if limit <= 0 || limit > maildom.MaxOutboxPageSize {
		limit = maildom.MaxOutboxPageSize
	}
	var recs []mailOutboxRecord
	if err := r.db.SelectContext(ctx, &recs, `
		SELECT `+mailOutboxColumns+` FROM mail_outbox
		WHERE mailbox_id = $1
		ORDER BY created_at DESC, id
		LIMIT $2`, mailboxID, limit); err != nil {
		return nil, fmt.Errorf("mail repo: list outbox by mailbox: %w", err)
	}
	out := make([]*maildom.OutboxEntry, 0, len(recs))
	for i := range recs {
		entry, err := recs[i].toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, nil
}

// MarkOutboxSent closes a row with the Message-ID the letter went out with.
func (r *MailRepository) MarkOutboxSent(ctx context.Context, id uuid.UUID, providerMessageID string, sizeBytes int64) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mail_outbox SET
			status = 'sent',
			provider_message_id = $2,
			size_bytes = $3,
			attempts = attempts + 1,
			last_error = '',
			updated_at = now()
		WHERE id = $1`, id, providerMessageID, sizeBytes)
	if err != nil {
		return fmt.Errorf("mail repo: mark outbox sent: %w", err)
	}
	if _, err := mailRowsAffected(res, "mark outbox sent"); err != nil {
		return err
	}
	return nil
}

// MarkOutboxFailed increments the attempts and stores the reason, leaving the row
// queued so the sweep picks it up again.
func (r *MailRepository) MarkOutboxFailed(ctx context.Context, id uuid.UUID, reason string) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mail_outbox SET
			attempts = attempts + 1,
			last_error = $2,
			updated_at = now()
		WHERE id = $1`, id, reason)
	if err != nil {
		return fmt.Errorf("mail repo: mark outbox failed: %w", err)
	}
	if _, err := mailRowsAffected(res, "mark outbox failed"); err != nil {
		return err
	}
	return nil
}

// MarkOutboxExhausted is the same write with the final status.
func (r *MailRepository) MarkOutboxExhausted(ctx context.Context, id uuid.UUID, reason string) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE mail_outbox SET
			status = 'failed',
			attempts = attempts + 1,
			last_error = $2,
			updated_at = now()
		WHERE id = $1`, id, reason)
	if err != nil {
		return fmt.Errorf("mail repo: mark outbox exhausted: %w", err)
	}
	if _, err := mailRowsAffected(res, "mark outbox exhausted"); err != nil {
		return err
	}
	return nil
}
