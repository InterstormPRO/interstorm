package attachmentsvc

import (
	"context"
	"fmt"
	"mime"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
)

// This file implements the conversation half of the attachment service —
// phase 4.8's artifacts. A conversation attachment is a normal files-table
// row (the same registry task attachments use) joined to an agent
// conversation by conversation_attachments. Unlike the task flow, which hands
// the client a presigned PUT, these uploads come from a server-side caller
// that already holds the bytes (the agent-runner collecting a sandbox
// workspace, or the MCP server attaching a file it produced), so the API
// writes the object itself.

// AttachConversationFile stores in.Data in the object store and links it to
// the conversation. See the interface doc for the contract.
func (s *Service) AttachConversationFile(ctx context.Context, in attachmentdom.AttachConversationFileInput) (*attachmentdom.ConversationAttachment, error) {
	name := strings.TrimSpace(in.FileName)
	if name == "" {
		return nil, attachmentdom.ErrFileNameEmpty
	}
	if len(in.Data) == 0 {
		return nil, attachmentdom.ErrFileSizeZero
	}
	if int64(len(in.Data)) > attachmentdom.MaxAttachmentContentSize {
		return nil, attachmentdom.ErrAttachmentContentTooLarge
	}

	contentType := strings.TrimSpace(in.ContentType)
	if contentType == "" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// The storage key is built from a fresh UUID plus the (validated) extension,
	// never from the file name itself: a name is user/model-controlled text and
	// must not be able to steer the key to another prefix.
	key := fmt.Sprintf("conversations/%s/%s%s", in.ConversationID, uuid.NewString(), conversationAttachmentStorageExt(name))
	if err := s.store.PutObject(ctx, s.bucket, key, contentType, in.Data); err != nil {
		return nil, fmt.Errorf("attachment svc: put conversation object: %w", err)
	}

	now := time.Now().UTC()
	file := &attachmentdom.File{
		ID:           uuid.New(),
		StorageKey:   key,
		Bucket:       s.bucket,
		FileName:     name,
		ContentType:  contentType,
		FileSize:     int64(len(in.Data)),
		UploadStatus: attachmentdom.UploadStatusUploaded,
		UploadedBy:   in.CreatedBy,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateFile(ctx, file); err != nil {
		// The object is already there; drop it rather than leaving an orphaned
		// blob nobody will ever reference.
		_ = s.store.DeleteObject(ctx, s.bucket, key)
		return nil, fmt.Errorf("attachment svc: create conversation file: %w", err)
	}

	a := &attachmentdom.ConversationAttachment{
		ID:             uuid.New(),
		ConversationID: in.ConversationID,
		FileID:         file.ID,
		CreatedBy:      in.CreatedBy,
		CreatedAt:      now,
	}
	if err := s.repo.CreateConversationAttachment(ctx, a); err != nil {
		_ = s.repo.DeleteFile(ctx, file.ID)
		_ = s.store.DeleteObject(ctx, s.bucket, key)
		return nil, fmt.Errorf("attachment svc: create conversation attachment: %w", err)
	}

	a.File = file
	return a, nil
}

// ListConversationAttachments returns every file attached to the conversation,
// oldest first.
func (s *Service) ListConversationAttachments(ctx context.Context, conversationID uuid.UUID) ([]*attachmentdom.ConversationAttachment, error) {
	return s.repo.ListConversationAttachments(ctx, conversationID)
}

// GetConversationAttachment returns one attachment of the conversation with
// its file metadata.
func (s *Service) GetConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) (*attachmentdom.ConversationAttachment, error) {
	return s.repo.FindConversationAttachmentByID(ctx, conversationID, attachmentID)
}

// ReadConversationAttachment streams the attachment's bytes back from the
// object store. Mirrors GetAttachmentContent's size guard: the object is read
// with a one-byte-over-the-limit cap so an oversized object is truncated and
// rejected rather than fully loaded.
func (s *Service) ReadConversationAttachment(ctx context.Context, conversationID, attachmentID uuid.UUID) ([]byte, string, string, error) {
	a, err := s.repo.FindConversationAttachmentByID(ctx, conversationID, attachmentID)
	if err != nil {
		return nil, "", "", err
	}
	if a.File == nil {
		return nil, "", "", attachmentdom.ErrFileNotFound
	}
	f := a.File
	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}
	data, err := s.store.GetObject(ctx, bucket, f.StorageKey, attachmentdom.MaxAttachmentContentSize+1)
	if err != nil {
		return nil, "", "", fmt.Errorf("attachment svc: get conversation object: %w", err)
	}
	if int64(len(data)) > attachmentdom.MaxAttachmentContentSize {
		return nil, "", "", attachmentdom.ErrAttachmentContentTooLarge
	}
	return data, f.FileName, f.ContentType, nil
}

// conversationAttachmentStorageExt returns the lowercased file extension when
// it is short and purely alphanumeric, or "" otherwise. Keeping only that
// shape means the storage key's suffix can never contain a path separator, a
// query character or anything else that would matter downstream.
func conversationAttachmentStorageExt(fileName string) string {
	ext := strings.ToLower(filepath.Ext(fileName))
	if len(ext) < 2 || len(ext) > 16 {
		return ""
	}
	for _, r := range ext[1:] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return ext
}
