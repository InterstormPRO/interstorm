package attachmentdom

import (
	"context"
	"io"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/storage"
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
	//
	// When the input says the caller is a human (ActorIsHuman), the workspace
	// upload policy applies instead of only the hard ceiling: a blocked
	// extension and an over-limit size are rejected, and the stored bytes get
	// their text extracted synchronously so a turn that runs without a sandbox
	// can still show the file's content to the model.
	AttachConversationFile(ctx context.Context, in AttachConversationFileInput) (*ConversationAttachment, error)

	// InitiateConversationUpload opens the direct upload path for one file a
	// person brings into a dialog: a pending files row plus a presigned session.
	// The bytes go from the browser to the object store without passing through
	// the API, which is why the ceiling here is UploadPolicy.PresignedLimit()
	// rather than MaxAttachmentContentSize. The extension blacklist still
	// applies — the file reaches a sandbox either way.
	InitiateConversationUpload(ctx context.Context, in InitiateConversationUploadInput) (*UploadSession, error)

	// CompleteConversationUpload confirms a session started above: it finishes
	// the multipart upload when there was one, marks the file uploaded, links it
	// to the conversation and extracts its text from the stored object — a file
	// past the inline-read ceiling stays available to the sandbox and to download
	// with the status saying its text was not read. Only the account the session
	// was issued to may complete it.
	CompleteConversationUpload(ctx context.Context, in CompleteConversationUploadInput) (*ConversationAttachment, error)

	// DeleteConversationAttachment removes one file from the conversation.
	// Only the account that attached it may (ErrAttachmentNotAuthor otherwise);
	// agent-created artifacts carry an agent id in created_by, so their author
	// is the only caller who can clear them here too. The join row goes, the
	// stored object is left to the existing file-cleanup path, because the same
	// files row may also be linked to a task.
	DeleteConversationAttachment(ctx context.Context, conversationID, attachmentID, actorID uuid.UUID) error

	// ResolveTurnAttachments validates the attachment ids one outgoing message
	// carries: every id must belong to the conversation, and the batch must fit
	// the per-turn count and volume caps. Returns the resolved rows in the
	// caller's order so the caller can put the ids straight into the trigger.
	//
	// Authorship is deliberately not checked here: anyone allowed to post in the
	// dialog can already read every file in it, so naming one in a turn grants
	// nothing new. Removing a file is the author-gated operation.
	ResolveTurnAttachments(ctx context.Context, conversationID uuid.UUID, attachmentIDs []uuid.UUID) ([]*ConversationAttachment, error)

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

	// OpenConversationAttachment hands back the same file as a stream, together
	// with its name, type and stored size. It exists for what the presigned path
	// allows in and the inline read cannot hold: a 50 MiB upload still has to
	// reach the person's disk and the sandbox working directory, and buffering it
	// here would make one download cost the API the whole file in memory. The
	// caller owns the reader and must close it.
	OpenConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) (body io.ReadCloser, fileName, contentType string, size int64, err error)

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
	// ActorIsHuman marks the upload as coming from a person through the
	// browser rather than from an agent's own tool call. It switches on the
	// workspace upload policy and the synchronous text extraction; an agent
	// artifact skips both, because collecting a sandbox workspace must stay one
	// cheap write per file and its content is already the model's own.
	ActorIsHuman bool
}

// InitiateConversationUploadInput carries the metadata of a file a browser is
// about to put into the object store on its own.
type InitiateConversationUploadInput struct {
	ConversationID uuid.UUID
	FileName       string
	ContentType    string
	FileSize       int64
	// UploadedBy is the account the session is issued to; completing it is
	// limited to that account, so a file id cannot be finished by somebody else.
	UploadedBy uuid.UUID
}

// CompleteConversationUploadInput carries the parameters for finishing a direct
// conversation upload.
type CompleteConversationUploadInput struct {
	ConversationID uuid.UUID
	FileID         uuid.UUID
	CreatedBy      uuid.UUID
	// UploadID and Parts are required only for multipart uploads.
	UploadID *string
	Parts    []CompletedPart
}
