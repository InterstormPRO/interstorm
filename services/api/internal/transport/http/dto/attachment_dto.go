package dto

import (
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/storage"
)

// --- Requests ---------------------------------------------------------------

// InitiateUploadRequest is the body for POST .../attachments/initiate-upload.
type InitiateUploadRequest struct {
	FileName    string `json:"file_name"    binding:"required"`
	ContentType string `json:"content_type" binding:"required"`
	FileSize    int64  `json:"file_size"    binding:"required,min=1"`
}

// CompleteUploadRequest is the body for POST .../attachments/complete-upload.
type CompleteUploadRequest struct {
	FileID uuid.UUID `json:"file_id"   binding:"required"`
	// UploadID and Parts are required only for multipart uploads.
	UploadID *string                `json:"upload_id"`
	Parts    []CompletedPartRequest `json:"parts"`
}

// CompletedPartRequest represents one completed multipart upload part.
type CompletedPartRequest struct {
	PartNumber int    `json:"part_number" binding:"required,min=1"`
	ETag       string `json:"etag"        binding:"required"`
}

// AttachConversationAttachmentRequest is the body for
// POST .../conversations/:conversationId/attachments/:attachmentId/attach-to-task:
// which task the artifact should also appear on.
type AttachConversationAttachmentRequest struct {
	TaskID uuid.UUID `json:"task_id" binding:"required"`
}

// --- Responses --------------------------------------------------------------

// PresignedPartResponse represents one presigned part URL.
type PresignedPartResponse struct {
	PartNumber int    `json:"part_number"`
	UploadURL  string `json:"upload_url"`
}

// MultipartUploadResponse carries the session details for a multipart upload.
type MultipartUploadResponse struct {
	UploadID string                  `json:"upload_id"`
	Parts    []PresignedPartResponse `json:"parts"`
}

// UploadSessionResponse is returned by POST .../initiate-upload.
type UploadSessionResponse struct {
	FileID      uuid.UUID                `json:"file_id"`
	IsMultipart bool                     `json:"is_multipart"`
	UploadURL   string                   `json:"upload_url,omitempty"`
	Multipart   *MultipartUploadResponse `json:"multipart,omitempty"`
}

// FileResponse carries file metadata in attachment responses.
type FileResponse struct {
	ID          uuid.UUID `json:"id"`
	FileName    string    `json:"file_name"`
	ContentType string    `json:"content_type"`
	FileSize    int64     `json:"file_size"`
	CreatedAt   time.Time `json:"created_at"`
}

// TaskAttachmentResponse is the list/create response for a task attachment.
type TaskAttachmentResponse struct {
	ID        uuid.UUID     `json:"id"`
	TaskID    uuid.UUID     `json:"task_id"`
	FileID    uuid.UUID     `json:"file_id"`
	CreatedBy *uuid.UUID    `json:"created_by,omitempty"`
	CreatedAt time.Time     `json:"created_at"`
	File      *FileResponse `json:"file,omitempty"`
}

// ConversationAttachmentResponse is the list/create response for a file in a
// conversation (phase 4.8's artifacts, plus a person's own upload).
//
// ExtractStatus is the outcome of the text extraction an upload ran
// synchronously (none|ready|failed|skipped|too_large) and drives the composer
// chip and the thread card. ExtractText itself is deliberately absent from the
// browser shape — a two-hundred-page dump would turn the list into megabytes —
// and is only filled by ConversationAttachmentsForAgentFromEntities, the
// runner's read of the same rows.
type ConversationAttachmentResponse struct {
	ID             uuid.UUID     `json:"id"`
	ConversationID uuid.UUID     `json:"conversation_id"`
	FileID         uuid.UUID     `json:"file_id"`
	CreatedBy      *uuid.UUID    `json:"created_by,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	File           *FileResponse `json:"file,omitempty"`
	ExtractStatus  string        `json:"extract_status,omitempty"`
	ExtractText    string        `json:"extract_text,omitempty"`
}

// DownloadURLResponse wraps a short-lived presigned download URL.
type DownloadURLResponse struct {
	URL string `json:"url"`
}

// --- Converters -------------------------------------------------------------

// UploadSessionFromDomain maps an attachmentdom.UploadSession to a response DTO.
func UploadSessionFromDomain(s *attachmentdom.UploadSession) UploadSessionResponse {
	resp := UploadSessionResponse{
		FileID:      s.FileID,
		IsMultipart: s.IsMultipart,
		UploadURL:   s.UploadURL,
	}
	if s.Multipart != nil {
		resp.Multipart = multipartFromDomain(s.Multipart)
	}
	return resp
}

func multipartFromDomain(mu *storage.MultipartUpload) *MultipartUploadResponse {
	parts := make([]PresignedPartResponse, 0, len(mu.Parts))
	for _, p := range mu.Parts {
		parts = append(parts, PresignedPartResponse{
			PartNumber: p.PartNumber,
			UploadURL:  p.UploadURL,
		})
	}
	return &MultipartUploadResponse{UploadID: mu.UploadID, Parts: parts}
}

// TaskAttachmentFromEntity maps an attachmentdom.TaskAttachment to a response DTO.
func TaskAttachmentFromEntity(a *attachmentdom.TaskAttachment) TaskAttachmentResponse {
	resp := TaskAttachmentResponse{
		ID:        a.ID,
		TaskID:    a.TaskID,
		FileID:    a.FileID,
		CreatedBy: a.CreatedBy,
		CreatedAt: a.CreatedAt,
	}
	if a.File != nil {
		f := fileFromEntity(a.File)
		resp.File = &f
	}
	return resp
}

// FileFromEntity maps an attachmentdom.File to a FileResponse DTO.
func FileFromEntity(f *attachmentdom.File) FileResponse {
	return fileFromEntity(f)
}

// ConversationAttachmentFromEntity maps an
// attachmentdom.ConversationAttachment to a response DTO.
func ConversationAttachmentFromEntity(a *attachmentdom.ConversationAttachment) ConversationAttachmentResponse {
	resp := ConversationAttachmentResponse{
		ID:             a.ID,
		ConversationID: a.ConversationID,
		FileID:         a.FileID,
		CreatedBy:      a.CreatedBy,
		CreatedAt:      a.CreatedAt,
		ExtractStatus:  string(a.ExtractStatus),
	}
	if a.File != nil {
		f := fileFromEntity(a.File)
		resp.File = &f
	}
	return resp
}

// ConversationAttachmentsForAgentFromEntities maps the list the agent-runner
// reads before a turn. Unlike the browser's, it carries the extracted text: a
// chat-loop turn has no filesystem to open the file in, so the stored text is
// the only way the model sees the document at all.
func ConversationAttachmentsForAgentFromEntities(items []*attachmentdom.ConversationAttachment) []ConversationAttachmentResponse {
	out := make([]ConversationAttachmentResponse, 0, len(items))
	for _, a := range items {
		resp := ConversationAttachmentFromEntity(a)
		resp.ExtractText = a.ExtractText
		out = append(out, resp)
	}
	return out
}

// ConversationAttachmentsFromEntities maps a batch of conversation
// attachments, preserving order.
func ConversationAttachmentsFromEntities(items []*attachmentdom.ConversationAttachment) []ConversationAttachmentResponse {
	out := make([]ConversationAttachmentResponse, 0, len(items))
	for _, a := range items {
		out = append(out, ConversationAttachmentFromEntity(a))
	}
	return out
}

func fileFromEntity(f *attachmentdom.File) FileResponse {
	return FileResponse{
		ID:          f.ID,
		FileName:    f.FileName,
		ContentType: f.ContentType,
		FileSize:    f.FileSize,
		CreatedAt:   f.CreatedAt,
	}
}
