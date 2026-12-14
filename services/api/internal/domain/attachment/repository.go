package attachmentdom

import (
	"context"

	"github.com/google/uuid"
)

// Repository is the persistence contract for the attachment aggregate.
type Repository interface {
	FileRepository
	TaskAttachmentRepository
	ConversationAttachmentRepository
}

// FileRepository defines persistence operations for file metadata.
type FileRepository interface {
	CreateFile(ctx context.Context, f *File) error
	FindFileByID(ctx context.Context, id uuid.UUID) (*File, error)
	UpdateFileStatus(ctx context.Context, id uuid.UUID, status UploadStatus, multipartUploadID *string) error
	DeleteFile(ctx context.Context, id uuid.UUID) error
}

// TaskAttachmentRepository defines persistence operations for task attachments.
type TaskAttachmentRepository interface {
	// ListTaskAttachments returns one page of the task's attachments with their
	// file metadata, ordered by created_at then id ascending. cursorAfter is the
	// cursor from EncodeCursor (nil for the first page); hasMore reports whether
	// more follow and total counts every attachment of the task.
	ListTaskAttachments(ctx context.Context, taskID uuid.UUID, cursorAfter *string, limit int) (attachments []*TaskAttachment, hasMore bool, total int, err error)
	FindTaskAttachmentByID(ctx context.Context, id uuid.UUID) (*TaskAttachment, error)
	CreateTaskAttachment(ctx context.Context, a *TaskAttachment) error
	DeleteTaskAttachment(ctx context.Context, id uuid.UUID) error
}

// ConversationAttachmentRepository defines persistence operations for the
// files an agent attached to a conversation.
type ConversationAttachmentRepository interface {
	// ListConversationAttachments returns every attachment of the conversation
	// with its file metadata, oldest first. Conversations hold a handful of
	// artifacts per turn, so this is deliberately unpaginated (unlike task
	// attachments) — the thread renders the whole set.
	ListConversationAttachments(ctx context.Context, conversationID uuid.UUID) ([]*ConversationAttachment, error)
	// FindConversationAttachmentByID scopes the lookup by conversation, so an
	// attachment id from another conversation can never be read through it.
	FindConversationAttachmentByID(ctx context.Context, conversationID, attachmentID uuid.UUID) (*ConversationAttachment, error)
	CreateConversationAttachment(ctx context.Context, a *ConversationAttachment) error
	// DeleteConversationAttachment removes the conversation→file join row only.
	// The files row stays: the same object may be linked to a task, and the
	// object store's cleanup path owns deletion. Reports ErrAttachmentNotFound
	// when the row was not there (so a double delete is not a silent success on
	// someone else's file).
	DeleteConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) error
}
