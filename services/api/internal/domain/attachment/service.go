package attachmentdom

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/storage"
)

// TaskOwnerChecker validates that a task belongs to a given project.
type TaskOwnerChecker interface {
	// TaskBelongsToProject loads the task by id and returns a non-nil error
	// when the task does not belong to projectID (or does not exist).
	TaskBelongsToProject(ctx context.Context, projectID, taskID uuid.UUID) error
}

// Service is the combined attachment management contract.
type Service interface {
	// InitiateUpload creates a pending File record and returns either a
	// single-part presigned PUT URL (files < MultipartThreshold) or the
	// multipart upload descriptor with per-part presigned URLs.
	// Verifies taskID belongs to projectID before proceeding.
	InitiateUpload(ctx context.Context, projectID uuid.UUID, in InitiateUploadInput) (*UploadSession, error)

	// CompleteUpload marks the File as uploaded and creates the
	// TaskAttachment join record.  For multipart uploads the caller must
	// supply the completed parts so the server can call
	// CompleteMultipartUpload on the object store.
	// Verifies taskID belongs to projectID before proceeding.
	CompleteUpload(ctx context.Context, projectID uuid.UUID, in CompleteUploadInput) (*TaskAttachment, error)

	// GetDownloadURL returns a short-lived presigned GET URL for the file
	// that backs the given attachment. Verifies the attachment belongs to taskID
	// and that taskID belongs to projectID.
	// Set forceDownload true to embed Content-Disposition: attachment so the
	// browser downloads the file rather than previewing it inline.
	GetDownloadURL(ctx context.Context, projectID, taskID, attachmentID uuid.UUID, ttl time.Duration, forceDownload bool) (string, error)

	// GetAttachmentContent reads the file's bytes directly from the object
	// store and returns them along with its content type. Unlike
	// GetDownloadURL (which hands back a presigned object-store URL meant for
	// a browser), this goes through the API itself — the right path for
	// server-side callers such as the MCP server, which may not have network
	// access to the object store's public-facing endpoint (e.g. when running
	// inside an agent sandbox container that can reach `api`/`gateway` by
	// their internal Docker hostnames but not the browser-facing public URL
	// presigned URLs are rewritten to). Verifies the attachment belongs to
	// taskID and that taskID belongs to projectID. Returns
	// ErrAttachmentContentTooLarge if the file exceeds MaxAttachmentContentSize.
	GetAttachmentContent(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) (data []byte, contentType string, err error)

	// GetTaskAttachment returns one attachment of the task with its file
	// metadata (ErrAttachmentNotFound when it is not on that task).
	GetTaskAttachment(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) (*TaskAttachment, error)

	// ListTaskAttachments returns one page of the attachments of the given task;
	// see TaskAttachmentRepository.ListTaskAttachments for the paging contract.
	// Verifies taskID belongs to projectID before proceeding.
	ListTaskAttachments(ctx context.Context, projectID, taskID uuid.UUID, cursorAfter *string, limit int) ([]*TaskAttachment, bool, int, error)

	// DeleteTaskAttachment removes the task→file association for the given
	// attachment. Verifies the attachment belongs to taskID and that taskID
	// belongs to projectID before deleting.
	DeleteTaskAttachment(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) error

	// AttachConversationFile stores data in the object store as a new uploaded
	// File and links it to the conversation. This is the server-side upload path
	// (as opposed to the task-attachment presigned-PUT flow): the caller already
	// holds the bytes — an agent's sandbox file, or a multipart upload — so the
	// API writes them itself. Bounded by MaxAttachmentContentSize.
	AttachConversationFile(ctx context.Context, in AttachConversationFileInput) (*ConversationAttachment, error)

	// ListConversationAttachments returns every file attached to the
	// conversation, oldest first.
	ListConversationAttachments(ctx context.Context, conversationID uuid.UUID) ([]*ConversationAttachment, error)

	// GetConversationAttachment returns one attachment of the conversation with
	// its file metadata (ErrAttachmentNotFound when it is not on that
	// conversation).
	GetConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) (*ConversationAttachment, error)

	// ReadConversationAttachment reads the attachment's bytes from the object
	// store, returning them with the file's name and content type. This backs
	// the thread's inline preview/download endpoint, so it goes through the API
	// rather than a presigned URL (which a private object store would not let a
	// browser reach).
	ReadConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) (data []byte, fileName, contentType string, err error)

	// AttachConversationAttachmentToTask links an artifact of a conversation
	// to a task by reusing its files row — conversation_attachments and
	// task_attachments then point at one stored object, nothing is copied.
	// Idempotent: a file already on the task returns the existing attachment.
	// Verifies taskID belongs to projectID, that the attachment belongs to
	// conversationID, and that the file really is a conversation artifact
	// (storage key under conversations/) — this is not a general "link any
	// file by id" operation. Callers are responsible for authorizing the
	// caller against the conversation itself.
	AttachConversationAttachmentToTask(ctx context.Context, projectID, taskID, actorID, conversationID, attachmentID uuid.UUID) (*TaskAttachment, error)
}

// UploadSession is returned by InitiateUpload and carries everything the
// client needs to upload the file directly to the object store.
type UploadSession struct {
	FileID      uuid.UUID `json:"file_id"`
	IsMultipart bool      `json:"is_multipart"`
	// UploadURL is set for single-part uploads (IsMultipart=false).
	UploadURL string `json:"upload_url,omitempty"`
	// Multipart is set for large files (IsMultipart=true).
	Multipart *storage.MultipartUpload `json:"multipart,omitempty"`
}

// InitiateUploadInput carries the client-supplied file metadata for starting
// an upload.
type InitiateUploadInput struct {
	TaskID      uuid.UUID
	FileName    string
	ContentType string
	FileSize    int64
	UploadedBy  uuid.UUID // user performing the upload
}

// CompletedPart mirrors storage.CompletedPart for multipart completion.
type CompletedPart struct {
	PartNumber int
	ETag       string
}

// CompleteUploadInput carries parameters for finishing an upload.
type CompleteUploadInput struct {
	FileID    uuid.UUID
	TaskID    uuid.UUID
	CreatedBy uuid.UUID
	// UploadID and Parts are required only for multipart uploads.
	UploadID *string
	Parts    []CompletedPart
}

// AttachConversationFileInput carries one file to attach to a conversation.
type AttachConversationFileInput struct {
	ConversationID uuid.UUID
	FileName       string
	ContentType    string
	Data           []byte
	// CreatedBy is the account behind the upload (a human user or the agent's
	// own account); optional so a service-account caller without one still
	// works.
	CreatedBy *uuid.UUID
}
