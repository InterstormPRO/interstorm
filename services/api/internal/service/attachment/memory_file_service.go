package attachmentsvc

import (
	"context"
	"fmt"
	"mime"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
)

// This file implements the agent-memory half of the attachment service: the
// bytes a memory keeps next to its text — a .pptx template the agent is to fill
// in its own house style, a logo, a reference sheet. See
// attachmentdom.MemoryFileService for the contract and the reason it is a
// separate interface rather than more methods on Service.
//
// The write path is AttachConversationFile's with the join row taken out: the
// object and the files row are this package's business, the agent_memory_files
// row is the agent aggregate's and is written by the agent service. That split is
// why the two halves have to agree on the storage-key prefix — a memory file
// lives under `memories/<memoryID>/`, exactly as a conversation file lives under
// `conversations/<conversationID>/`.

// memoryFilePrefix is the object-store prefix every memory file lives under. It
// is what lets a cleanup job tell the two kinds of stored file apart, and what
// keeps a memory's objects from being reachable through a conversation's path.
const memoryFilePrefix = "memories"

// StoreMemoryFile writes in.Data under the memory's own prefix, records the
// files row and reads the file's text out. See the interface doc.
func (s *Service) StoreMemoryFile(ctx context.Context, in attachmentdom.StoreMemoryFileInput) (*attachmentdom.StoredMemoryFile, error) {
	name := strings.TrimSpace(in.FileName)
	if name == "" {
		return nil, attachmentdom.ErrFileNameEmpty
	}
	if len(in.Data) == 0 {
		return nil, attachmentdom.ErrFileSizeZero
	}

	// The workspace policy applies here exactly as it applies to a person's
	// conversation upload: a memory file reaches a working directory the agent
	// runs code in, so the same extension blacklist and the same per-file
	// ceiling stand. An agent storing a file on its own initiative is not
	// excused from it either — the blacklist is about what may be *delivered*,
	// not about who chose it.
	policy := s.policy(ctx)
	if !policy.AllowsExtension(filepath.Ext(name)) {
		return nil, attachmentdom.ErrAttachmentTypeBlocked
	}
	if int64(len(in.Data)) > policy.FileLimit() {
		return nil, attachmentdom.ErrAttachmentTooLarge
	}

	// Extraction runs before anything is written so the caller can store the join
	// row with its text in one insert. A failure is a status, never a rejected
	// upload: the bytes are what the caller asked to keep, and a scanned PDF with
	// no OCR worker configured is a fact about this deployment, not an error.
	var (
		extractText   string
		extractStatus = attachmentdom.ExtractNone
	)
	if s.extract != nil {
		extractText, extractStatus = s.extract.Extract(ctx, name, in.ContentType, in.Data)
		// Capped here rather than left to the extractor: its PDF and image paths
		// clamp their own output, a plain-text one does not, and extract_text is a
		// column this feature is free to bound. One rune is left for
		// clampRunes' truncation marker.
		extractText = clampRunes(extractText, attachmentdom.MaxStoredExtractChars-1)
	}

	contentType := strings.TrimSpace(in.ContentType)
	if contentType == "" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// The key is built from a fresh UUID plus the sanitized extension, never from
	// the file name itself: a name is user- or model-controlled text and must not
	// be able to steer the key to another prefix.
	key := fmt.Sprintf("%s/%s/%s%s", memoryFilePrefix, in.MemoryID, uuid.NewString(), storedFileExt(name))
	if err := s.store.PutObject(ctx, s.bucket, key, contentType, in.Data); err != nil {
		return nil, fmt.Errorf("attachment svc: put memory object: %w", err)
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
		UploadedBy:   in.UploadedBy,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateFile(ctx, file); err != nil {
		// The object is already there; drop it rather than leaving an orphaned
		// blob nobody will ever reference.
		_ = s.store.DeleteObject(ctx, s.bucket, key)
		return nil, fmt.Errorf("attachment svc: create memory file record: %w", err)
	}

	return &attachmentdom.StoredMemoryFile{
		File:          file,
		ExtractText:   extractText,
		ExtractStatus: extractStatus,
	}, nil
}

// ReadStoredFile loads a stored file's bytes back into memory, under the same
// inline-read ceiling every other content route in this package honours. A
// memory file is stored under it, so the check only trips on a row that predates
// the ceiling or points at an object somebody grew by hand.
func (s *Service) ReadStoredFile(ctx context.Context, file *attachmentdom.File) ([]byte, error) {
	if file == nil {
		return nil, attachmentdom.ErrFileNotFound
	}
	bucket := file.Bucket
	if bucket == "" {
		bucket = s.bucket
	}
	data, err := s.store.GetObject(ctx, bucket, file.StorageKey, attachmentdom.MaxAttachmentContentSize+1)
	if err != nil {
		return nil, fmt.Errorf("attachment svc: get memory object: %w", err)
	}
	if int64(len(data)) > attachmentdom.MaxAttachmentContentSize {
		return nil, attachmentdom.ErrAttachmentContentTooLarge
	}
	return data, nil
}

// DropStoredFiles removes the objects and files rows a failed SaveMemory left
// behind. Best-effort and silent, like DeleteAvatarObjects: the caller is already
// reporting a real error, and a stray object must not replace it.
func (s *Service) DropStoredFiles(ctx context.Context, files ...*attachmentdom.File) {
	for _, f := range files {
		if f == nil {
			continue
		}
		bucket := f.Bucket
		if bucket == "" {
			bucket = s.bucket
		}
		_ = s.store.DeleteObject(ctx, bucket, f.StorageKey)
		_ = s.repo.DeleteFile(ctx, f.ID)
	}
}
