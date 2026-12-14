package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
)

// --- sqlx models -----------------------------------------------------------

type fileRecord struct {
	ID                string    `db:"id"`
	StorageKey        string    `db:"storage_key"`
	Bucket            string    `db:"bucket"`
	FileName          string    `db:"file_name"`
	ContentType       string    `db:"content_type"`
	FileSize          int64     `db:"file_size"`
	UploadStatus      string    `db:"upload_status"`
	MultipartUploadID *string   `db:"multipart_upload_id"`
	UploadedBy        *string   `db:"uploaded_by"`
	CreatedAt         time.Time `db:"created_at"`
	UpdatedAt         time.Time `db:"updated_at"`
}

// taskAttachmentWithFileRow is the flat join result for task attachment + file.
type taskAttachmentWithFileRow struct {
	// task_attachments columns
	ID        string    `db:"id"`
	TaskID    string    `db:"task_id"`
	FileID    string    `db:"file_id"`
	CreatedBy *string   `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
	// files columns (prefixed)
	FileIDJoin          string    `db:"file_id_join"`
	FileStorageKey      string    `db:"file_storage_key"`
	FileBucket          string    `db:"file_bucket"`
	FileFileName        string    `db:"file_file_name"`
	FileContentType     string    `db:"file_content_type"`
	FileFileSize        int64     `db:"file_file_size"`
	FileUploadStatus    string    `db:"file_upload_status"`
	FileMultipartUpload *string   `db:"file_multipart_upload_id"`
	FileUploadedBy      *string   `db:"file_uploaded_by"`
	FileCreatedAt       time.Time `db:"file_created_at"`
	FileUpdatedAt       time.Time `db:"file_updated_at"`
}

// --- Repository ------------------------------------------------------------

// AttachmentRepository is the sqlx implementation of attachmentdom.Repository.
type AttachmentRepository struct {
	db *sqlx.DB
}

// NewAttachmentRepository returns a new AttachmentRepository.
func NewAttachmentRepository(db *sqlx.DB) *AttachmentRepository {
	return &AttachmentRepository{db: db}
}

// --- File ------------------------------------------------------------------

const fileSelectCols = `id, storage_key, bucket, file_name, content_type, file_size, upload_status, multipart_upload_id, uploaded_by, created_at, updated_at`

// CreateFile inserts a new file metadata record.
func (r *AttachmentRepository) CreateFile(ctx context.Context, f *attachmentdom.File) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO files (id, storage_key, bucket, file_name, content_type, file_size, upload_status, multipart_upload_id, uploaded_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		f.ID.String(), f.StorageKey, f.Bucket, f.FileName, f.ContentType,
		f.FileSize, string(f.UploadStatus), f.MultipartUploadID,
		uuidPtrToStringPtr(f.UploadedBy), f.CreatedAt, f.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("attachment repo: create file: %w", err)
	}
	return nil
}

// FindFileByStorageKey returns the file registered for an object key.
func (r *AttachmentRepository) FindFileByStorageKey(ctx context.Context, storageKey string) (*attachmentdom.File, error) {
	var rec fileRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+fileSelectCols+` FROM files WHERE storage_key = $1`, storageKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, attachmentdom.ErrFileNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("attachment repo: find file by storage key: %w", err)
	}
	return fileRecordToEntity(&rec), nil
}

// CreateFileIfAbsent registers an object once, returning the existing row when
// the storage key was already registered by an earlier retry.
func (r *AttachmentRepository) CreateFileIfAbsent(ctx context.Context, f *attachmentdom.File) (*attachmentdom.File, error) {
	var rec fileRecord
	err := r.db.GetContext(ctx, &rec, `
		INSERT INTO files (id, storage_key, bucket, file_name, content_type, file_size, upload_status, multipart_upload_id, uploaded_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (storage_key) DO UPDATE SET updated_at=files.updated_at
		RETURNING `+fileSelectCols,
		f.ID.String(), f.StorageKey, f.Bucket, f.FileName, f.ContentType, f.FileSize,
		string(f.UploadStatus), f.MultipartUploadID, uuidPtrToStringPtr(f.UploadedBy), f.CreatedAt, f.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("attachment repo: create file if absent: %w", err)
	}
	return fileRecordToEntity(&rec), nil
}

// FindFileByID returns the file with the given ID.
func (r *AttachmentRepository) FindFileByID(ctx context.Context, id uuid.UUID) (*attachmentdom.File, error) {
	var rec fileRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+fileSelectCols+` FROM files WHERE id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, attachmentdom.ErrFileNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("attachment repo: find file: %w", err)
	}
	return fileRecordToEntity(&rec), nil
}

// UpdateFileStatus updates the upload_status and multipart_upload_id of a file.
func (r *AttachmentRepository) UpdateFileStatus(ctx context.Context, id uuid.UUID, status attachmentdom.UploadStatus, multipartUploadID *string) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE files SET upload_status = $1, multipart_upload_id = $2, updated_at = $3 WHERE id = $4`,
		string(status), multipartUploadID, time.Now(), id.String(),
	)
	if err != nil {
		return fmt.Errorf("attachment repo: update file status: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return attachmentdom.ErrFileNotFound
	}
	return nil
}

// UpdateFileContent refreshes server-generated file metadata after an object
// is replaced in place (for example an edited meeting protocol).
func (r *AttachmentRepository) UpdateFileContent(ctx context.Context, id uuid.UUID, size int64) error {
	result, err := r.db.ExecContext(ctx, `UPDATE files SET file_size=$2, updated_at=NOW() WHERE id=$1`, id.String(), size)
	if err != nil {
		return fmt.Errorf("attachment repo: update file content: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return attachmentdom.ErrFileNotFound
	}
	return nil
}

// DeleteFile removes a file record permanently.
func (r *AttachmentRepository) DeleteFile(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM files WHERE id = $1`, id.String())
	if err != nil {
		return fmt.Errorf("attachment repo: delete file: %w", err)
	}
	return nil
}

// HasTaskAttachments reports whether deleting a file would also remove task
// snapshots. Meeting deletion uses this to preserve files explicitly attached
// to tasks; retention cleanup intentionally continues to delete them.
func (r *AttachmentRepository) HasTaskAttachments(ctx context.Context, fileID uuid.UUID) (bool, error) {
	var exists bool
	if err := r.db.GetContext(ctx, &exists, `SELECT EXISTS (SELECT 1 FROM task_attachments WHERE file_id = $1)`, fileID.String()); err != nil {
		return false, fmt.Errorf("attachment repo: check task attachments: %w", err)
	}
	return exists, nil
}

// --- Task attachments ------------------------------------------------------

const taskAttachmentJoinSQL = `
	SELECT
		ta.id, ta.task_id, ta.file_id, ta.created_by, ta.created_at,
		f.id AS file_id_join, f.storage_key AS file_storage_key, f.bucket AS file_bucket,
		f.file_name AS file_file_name, f.content_type AS file_content_type,
		f.file_size AS file_file_size, f.upload_status AS file_upload_status,
		f.multipart_upload_id AS file_multipart_upload_id, f.uploaded_by AS file_uploaded_by,
		f.created_at AS file_created_at, f.updated_at AS file_updated_at
	FROM task_attachments ta
	JOIN files f ON f.id = ta.file_id`

// ListTaskAttachments returns one page of the task's attachments, with the
// associated file metadata eagerly loaded, ordered by (created_at, id)
// ascending. The total counts every attachment of the task.
func (r *AttachmentRepository) ListTaskAttachments(ctx context.Context, taskID uuid.UUID, cursorAfter *string, limit int) ([]*attachmentdom.TaskAttachment, bool, int, error) {
	if limit <= 0 {
		limit = 30
	}
	var total int
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM task_attachments WHERE task_id = $1`, taskID.String()); err != nil {
		return nil, false, 0, fmt.Errorf("attachment repo: count task attachments: %w", err)
	}
	q := taskAttachmentJoinSQL + ` WHERE ta.task_id = $1`
	sink := &argList{args: []any{taskID.String()}}
	if cursorAfter != nil {
		at, id, err := attachmentdom.DecodeCursor(*cursorAfter)
		if err != nil {
			return nil, false, 0, err
		}
		q += ` AND (ta.created_at, ta.id) > (` + sink.addArg(at) + `, ` + sink.addArg(id.String()) + `::uuid)`
	}
	q += ` ORDER BY ta.created_at ASC, ta.id ASC LIMIT ` + sink.addArg(limit+1)
	var rows []taskAttachmentWithFileRow
	if err := r.db.SelectContext(ctx, &rows, q, sink.args...); err != nil {
		return nil, false, 0, fmt.Errorf("attachment repo: list task attachments: %w", err)
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	result := make([]*attachmentdom.TaskAttachment, 0, len(rows))
	for i := range rows {
		result = append(result, taskAttachmentWithFileRowToEntity(&rows[i]))
	}
	return result, hasMore, total, nil
}

// FindTaskAttachmentByID returns a single task attachment by ID.
func (r *AttachmentRepository) FindTaskAttachmentByID(ctx context.Context, id uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	var row taskAttachmentWithFileRow
	err := r.db.GetContext(ctx, &row, taskAttachmentJoinSQL+` WHERE ta.id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("attachment repo: find task attachment: %w", err)
	}
	return taskAttachmentWithFileRowToEntity(&row), nil
}

// CreateTaskAttachment inserts a new task-attachment join record.
func (r *AttachmentRepository) CreateTaskAttachment(ctx context.Context, a *attachmentdom.TaskAttachment) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO task_attachments (id, task_id, file_id, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5)`,
		a.ID.String(), a.TaskID.String(), a.FileID.String(),
		uuidPtrToStringPtr(a.CreatedBy), a.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("attachment repo: create task attachment: %w", err)
	}
	return nil
}

// CreateTaskAttachmentIfAbsent links a file to a task once.
func (r *AttachmentRepository) CreateTaskAttachmentIfAbsent(ctx context.Context, a *attachmentdom.TaskAttachment) (*attachmentdom.TaskAttachment, error) {
	var row taskAttachmentWithFileRow
	err := r.db.GetContext(ctx, &row, `
		INSERT INTO task_attachments (id, task_id, file_id, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (task_id, file_id) DO UPDATE SET created_at=task_attachments.created_at
		RETURNING id, task_id, file_id, created_by, created_at`,
		a.ID.String(), a.TaskID.String(), a.FileID.String(), uuidPtrToStringPtr(a.CreatedBy), a.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("attachment repo: create task attachment if absent: %w", err)
	}
	file, err := r.FindFileByID(ctx, a.FileID)
	if err != nil {
		return nil, err
	}
	return &attachmentdom.TaskAttachment{
		ID: mustParseUUID(row.ID), TaskID: mustParseUUID(row.TaskID), FileID: mustParseUUID(row.FileID),
		CreatedBy: stringPtrToUUIDPtr(row.CreatedBy), CreatedAt: row.CreatedAt, File: file,
	}, nil
}

// DeleteTaskAttachment removes a task attachment by ID.
func (r *AttachmentRepository) DeleteTaskAttachment(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM task_attachments WHERE id = $1`, id.String())
	if err != nil {
		return fmt.Errorf("attachment repo: delete task attachment: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return attachmentdom.ErrAttachmentNotFound
	}
	return nil
}

// --- helpers ---------------------------------------------------------------

func fileRecordToEntity(r *fileRecord) *attachmentdom.File {
	return &attachmentdom.File{
		ID:                mustParseUUID(r.ID),
		StorageKey:        r.StorageKey,
		Bucket:            r.Bucket,
		FileName:          r.FileName,
		ContentType:       r.ContentType,
		FileSize:          r.FileSize,
		UploadStatus:      attachmentdom.UploadStatus(r.UploadStatus),
		MultipartUploadID: r.MultipartUploadID,
		UploadedBy:        stringPtrToUUIDPtr(r.UploadedBy),
		CreatedAt:         r.CreatedAt,
		UpdatedAt:         r.UpdatedAt,
	}
}

func taskAttachmentWithFileRowToEntity(row *taskAttachmentWithFileRow) *attachmentdom.TaskAttachment {
	a := &attachmentdom.TaskAttachment{
		ID:        mustParseUUID(row.ID),
		TaskID:    mustParseUUID(row.TaskID),
		FileID:    mustParseUUID(row.FileID),
		CreatedBy: stringPtrToUUIDPtr(row.CreatedBy),
		CreatedAt: row.CreatedAt,
	}
	f := &attachmentdom.File{
		ID:                mustParseUUID(row.FileIDJoin),
		StorageKey:        row.FileStorageKey,
		Bucket:            row.FileBucket,
		FileName:          row.FileFileName,
		ContentType:       row.FileContentType,
		FileSize:          row.FileFileSize,
		UploadStatus:      attachmentdom.UploadStatus(row.FileUploadStatus),
		MultipartUploadID: row.FileMultipartUpload,
		UploadedBy:        stringPtrToUUIDPtr(row.FileUploadedBy),
		CreatedAt:         row.FileCreatedAt,
		UpdatedAt:         row.FileUpdatedAt,
	}
	a.File = f
	return a
}

func uuidPtrToStringPtr(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func stringPtrToUUIDPtr(s *string) *uuid.UUID {
	if s == nil {
		return nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil
	}
	return &id
}

func mustParseUUID(s string) uuid.UUID {
	id, _ := uuid.Parse(s)
	return id
}

// --- Conversation attachments ----------------------------------------------

// conversationAttachmentWithFileRow is the flat join result for a conversation
// attachment + file, mirroring taskAttachmentWithFileRow.
type conversationAttachmentWithFileRow struct {
	ID             string    `db:"id"`
	ConversationID string    `db:"conversation_id"`
	FileID         string    `db:"file_id"`
	CreatedBy      *string   `db:"created_by"`
	CreatedAt      time.Time `db:"created_at"`
	ExtractText    *string   `db:"extract_text"`
	ExtractStatus  *string   `db:"extract_status"`
	// files columns (prefixed)
	FileIDJoin          string    `db:"file_id_join"`
	FileStorageKey      string    `db:"file_storage_key"`
	FileBucket          string    `db:"file_bucket"`
	FileFileName        string    `db:"file_file_name"`
	FileContentType     string    `db:"file_content_type"`
	FileFileSize        int64     `db:"file_file_size"`
	FileUploadStatus    string    `db:"file_upload_status"`
	FileMultipartUpload *string   `db:"file_multipart_upload_id"`
	FileUploadedBy      *string   `db:"file_uploaded_by"`
	FileCreatedAt       time.Time `db:"file_created_at"`
	FileUpdatedAt       time.Time `db:"file_updated_at"`
}

const conversationAttachmentJoinSQL = `
	SELECT
		ca.id, ca.conversation_id, ca.file_id, ca.created_by, ca.created_at,
		ca.extract_text, ca.extract_status,
		f.id AS file_id_join, f.storage_key AS file_storage_key, f.bucket AS file_bucket,
		f.file_name AS file_file_name, f.content_type AS file_content_type,
		f.file_size AS file_file_size, f.upload_status AS file_upload_status,
		f.multipart_upload_id AS file_multipart_upload_id, f.uploaded_by AS file_uploaded_by,
		f.created_at AS file_created_at, f.updated_at AS file_updated_at
	FROM conversation_attachments ca
	JOIN files f ON f.id = ca.file_id`

// ListConversationAttachments returns every attachment of the conversation,
// oldest first, with the file metadata eagerly loaded.
func (r *AttachmentRepository) ListConversationAttachments(ctx context.Context, conversationID uuid.UUID) ([]*attachmentdom.ConversationAttachment, error) {
	var rows []conversationAttachmentWithFileRow
	q := conversationAttachmentJoinSQL + ` WHERE ca.conversation_id = $1 ORDER BY ca.created_at ASC, ca.id ASC`
	if err := r.db.SelectContext(ctx, &rows, q, conversationID.String()); err != nil {
		return nil, fmt.Errorf("attachment repo: list conversation attachments: %w", err)
	}
	result := make([]*attachmentdom.ConversationAttachment, 0, len(rows))
	for i := range rows {
		result = append(result, conversationAttachmentWithFileRowToEntity(&rows[i]))
	}
	return result, nil
}

// FindConversationAttachmentByID returns one attachment scoped to its
// conversation, so an id from another conversation resolves as not found.
func (r *AttachmentRepository) FindConversationAttachmentByID(ctx context.Context, conversationID, attachmentID uuid.UUID) (*attachmentdom.ConversationAttachment, error) {
	var row conversationAttachmentWithFileRow
	q := conversationAttachmentJoinSQL + ` WHERE ca.conversation_id = $1 AND ca.id = $2`
	err := r.db.GetContext(ctx, &row, q, conversationID.String(), attachmentID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("attachment repo: find conversation attachment: %w", err)
	}
	return conversationAttachmentWithFileRowToEntity(&row), nil
}

// CreateConversationAttachment inserts the conversation→file join record.
// Every column the table has a CHECK on is listed explicitly: a NOT NULL
// DEFAULT never applies through this INSERT, so an unset ExtractStatus would
// arrive as "" and be rejected by the migration's constraint.
func (r *AttachmentRepository) CreateConversationAttachment(ctx context.Context, a *attachmentdom.ConversationAttachment) error {
	status := a.ExtractStatus
	if status == "" {
		status = attachmentdom.ExtractNone
	}
	var extractText *string
	if a.ExtractText != "" {
		extractText = &a.ExtractText
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO conversation_attachments (id, conversation_id, file_id, created_by, created_at, extract_text, extract_status)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		a.ID.String(), a.ConversationID.String(), a.FileID.String(),
		uuidPtrToStringPtr(a.CreatedBy), a.CreatedAt, extractText, string(status),
	)
	if err != nil {
		return fmt.Errorf("attachment repo: create conversation attachment: %w", err)
	}
	return nil
}

// DeleteConversationAttachment drops the join row, leaving the files record
// (and therefore any task link sharing the same object) in place.
func (r *AttachmentRepository) DeleteConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM conversation_attachments WHERE conversation_id = $1 AND id = $2`,
		conversationID.String(), attachmentID.String())
	if err != nil {
		return fmt.Errorf("attachment repo: delete conversation attachment: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return attachmentdom.ErrAttachmentNotFound
	}
	return nil
}

func conversationAttachmentWithFileRowToEntity(row *conversationAttachmentWithFileRow) *attachmentdom.ConversationAttachment {
	a := &attachmentdom.ConversationAttachment{
		ID:             mustParseUUID(row.ID),
		ConversationID: mustParseUUID(row.ConversationID),
		FileID:         mustParseUUID(row.FileID),
		CreatedBy:      stringPtrToUUIDPtr(row.CreatedBy),
		CreatedAt:      row.CreatedAt,
		ExtractStatus:  attachmentdom.ExtractNone,
	}
	if row.ExtractText != nil {
		a.ExtractText = *row.ExtractText
	}
	if row.ExtractStatus != nil && *row.ExtractStatus != "" {
		a.ExtractStatus = attachmentdom.ExtractStatus(*row.ExtractStatus)
	}
	a.File = &attachmentdom.File{
		ID:                mustParseUUID(row.FileIDJoin),
		StorageKey:        row.FileStorageKey,
		Bucket:            row.FileBucket,
		FileName:          row.FileFileName,
		ContentType:       row.FileContentType,
		FileSize:          row.FileFileSize,
		UploadStatus:      attachmentdom.UploadStatus(row.FileUploadStatus),
		MultipartUploadID: row.FileMultipartUpload,
		UploadedBy:        stringPtrToUUIDPtr(row.FileUploadedBy),
		CreatedAt:         row.FileCreatedAt,
		UpdatedAt:         row.FileUpdatedAt,
	}
	return a
}
