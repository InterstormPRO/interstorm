// Package attachmentsvc implements the attachment application service.
package attachmentsvc

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	docdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/doc"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/storage"
)

// presignedUploadTTL is how long a presigned upload URL remains valid.
const presignedUploadTTL = 1 * time.Hour

// Service is the concrete implementation of attachmentdom.Service.
type Service struct {
	repo        attachmentdom.Repository
	taskChecker attachmentdom.TaskOwnerChecker
	docChecker  attachmentdom.DocOwnerChecker
	store       storage.Client
	bucket      string
	// uploadPolicy reads the superadmin's human-upload limits (workspace
	// settings). Nil means the domain defaults, so an instance whose settings
	// row is unreachable still accepts files instead of rejecting them.
	uploadPolicy PolicyProvider
	// extract turns a human upload's bytes into the text a sandbox-less turn
	// can show the model. Nil means no extraction is attempted.
	extract *Extractor
}

// New returns a configured attachment service.
func New(repo attachmentdom.Repository, taskChecker attachmentdom.TaskOwnerChecker, docChecker attachmentdom.DocOwnerChecker, store storage.Client, bucket string) *Service {
	return &Service{repo: repo, taskChecker: taskChecker, docChecker: docChecker, store: store, bucket: bucket}
}

// InitiateUpload creates a pending File record and returns a presigned upload
// session.  For files >= MultipartThreshold a multipart upload is initiated
// with pre-signed URLs for each part; otherwise a single-part presigned PUT
// URL is returned.
func (s *Service) InitiateUpload(ctx context.Context, projectID uuid.UUID, in attachmentdom.InitiateUploadInput) (*attachmentdom.UploadSession, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, in.TaskID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.FileName) == "" {
		return nil, attachmentdom.ErrFileNameEmpty
	}
	if strings.TrimSpace(in.ContentType) == "" {
		return nil, attachmentdom.ErrContentTypeEmpty
	}
	if in.FileSize <= 0 {
		return nil, attachmentdom.ErrFileSizeZero
	}

	fileID := uuid.New()
	// Build a storage key that is unique per file and organised by task.
	safeFileName := sanitizeFileName(in.FileName)
	storageKey := fmt.Sprintf("tasks/%s/%s/%s", in.TaskID.String(), fileID.String(), safeFileName)

	now := time.Now()
	f := &attachmentdom.File{
		ID:           fileID,
		StorageKey:   storageKey,
		Bucket:       s.bucket,
		FileName:     in.FileName,
		ContentType:  in.ContentType,
		FileSize:     in.FileSize,
		UploadStatus: attachmentdom.UploadStatusPending,
		UploadedBy:   &in.UploadedBy,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	if err := s.repo.CreateFile(ctx, f); err != nil {
		return nil, fmt.Errorf("attachment svc: create file: %w", err)
	}

	session := &attachmentdom.UploadSession{FileID: fileID}

	if in.FileSize >= storage.MultipartThreshold {
		// Multipart upload path.
		mu, err := s.store.InitiateMultipartUpload(ctx, s.bucket, storageKey, in.ContentType, in.FileSize, storage.DefaultPartSize, presignedUploadTTL)
		if err != nil {
			return nil, fmt.Errorf("attachment svc: initiate multipart: %w", err)
		}
		// Persist the S3 upload ID so CompleteUpload can reference it.
		if err := s.repo.UpdateFileStatus(ctx, fileID, attachmentdom.UploadStatusPending, &mu.UploadID); err != nil {
			return nil, fmt.Errorf("attachment svc: save upload id: %w", err)
		}
		session.IsMultipart = true
		session.Multipart = mu
	} else {
		// Single-part upload path.
		uploadURL, err := s.store.PresignPutObject(ctx, s.bucket, storageKey, in.ContentType, presignedUploadTTL)
		if err != nil {
			return nil, fmt.Errorf("attachment svc: presign put: %w", err)
		}
		session.UploadURL = uploadURL
	}

	return session, nil
}

// CompleteUpload marks the file as uploaded and creates the TaskAttachment
// join record.  For multipart uploads the caller must supply the completed
// parts so the service can call CompleteMultipartUpload on the object store.
func (s *Service) CompleteUpload(ctx context.Context, projectID uuid.UUID, in attachmentdom.CompleteUploadInput) (*attachmentdom.TaskAttachment, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, in.TaskID); err != nil {
		return nil, err
	}
	f, err := s.repo.FindFileByID(ctx, in.FileID)
	if err != nil {
		return nil, err
	}
	if f.UploadStatus != attachmentdom.UploadStatusPending {
		return nil, attachmentdom.ErrUploadNotPending
	}

	switch {
	case f.MultipartUploadID != nil && in.UploadID == nil:
		// File was initiated as multipart but caller did not provide an upload ID.
		return nil, attachmentdom.ErrMultipartUploadIDRequired
	case f.MultipartUploadID == nil && in.UploadID != nil:
		// Caller supplied an upload ID but the file is not a multipart upload.
		return nil, attachmentdom.ErrNotMultipartUpload
	case f.MultipartUploadID != nil && in.UploadID != nil && *in.UploadID != *f.MultipartUploadID:
		// Upload IDs present but refer to different sessions.
		return nil, attachmentdom.ErrUploadIDMismatch
	case f.MultipartUploadID != nil && in.UploadID != nil && len(in.Parts) == 0:
		// Multipart upload requires at least one completed part.
		return nil, attachmentdom.ErrMultipartPartsEmpty
	}

	if in.UploadID != nil {
		// Complete the multipart upload with the storage provider.
		parts := make([]storage.CompletedPart, 0, len(in.Parts))
		for _, p := range in.Parts {
			parts = append(parts, storage.CompletedPart{
				PartNumber: p.PartNumber,
				ETag:       p.ETag,
			})
		}
		if err := s.store.CompleteMultipartUpload(ctx, s.bucket, f.StorageKey, *in.UploadID, parts); err != nil {
			return nil, fmt.Errorf("attachment svc: complete multipart: %w", err)
		}
	}

	// Mark the file as uploaded and clear the multipart upload ID.
	if err := s.repo.UpdateFileStatus(ctx, in.FileID, attachmentdom.UploadStatusUploaded, nil); err != nil {
		return nil, fmt.Errorf("attachment svc: update file status: %w", err)
	}

	now := time.Now()
	a := &attachmentdom.TaskAttachment{
		ID:        uuid.New(),
		TaskID:    in.TaskID,
		FileID:    in.FileID,
		CreatedBy: &in.CreatedBy,
		CreatedAt: now,
	}
	if err := s.repo.CreateTaskAttachment(ctx, a); err != nil {
		return nil, fmt.Errorf("attachment svc: create task attachment: %w", err)
	}

	// Populate the file field for the response.
	f.UploadStatus = attachmentdom.UploadStatusUploaded
	a.File = f
	return a, nil
}

// existingObjectRepository is implemented by the PostgreSQL repository. It is
// kept separate from attachmentdom.Repository so existing attachment callers and
// test doubles do not need to implement meeting-specific idempotent operations.
type existingObjectRepository interface {
	CreateFileIfAbsent(ctx context.Context, f *attachmentdom.File) (*attachmentdom.File, error)
	CreateTaskAttachmentIfAbsent(ctx context.Context, a *attachmentdom.TaskAttachment) (*attachmentdom.TaskAttachment, error)
	UpdateFileContent(ctx context.Context, id uuid.UUID, size int64) error
}

// RegisterExistingFile registers an object already written by a server-side
// producer (for example LiveKit Egress) without requiring a task attachment.
func (s *Service) RegisterExistingFile(ctx context.Context, actorID uuid.UUID, fileName, contentType, storageKey string, fileSize int64) (*attachmentdom.File, error) {
	if strings.TrimSpace(fileName) == "" || strings.TrimSpace(contentType) == "" || fileSize <= 0 {
		return nil, attachmentdom.ErrFileNameEmpty
	}
	if !strings.HasPrefix(storageKey, "meetings/") {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	repo, ok := s.repo.(existingObjectRepository)
	if !ok {
		return nil, fmt.Errorf("attachment svc: repository does not support existing objects")
	}
	now := time.Now()
	file, err := repo.CreateFileIfAbsent(ctx, &attachmentdom.File{
		ID: uuid.New(), StorageKey: storageKey, Bucket: s.bucket, FileName: fileName,
		ContentType: contentType, FileSize: fileSize, UploadStatus: attachmentdom.UploadStatusUploaded,
		UploadedBy: optionalUUID(actorID), CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("attachment svc: register file: %w", err)
	}
	return file, nil
}

// FinalizeRecordingObject copies a staged Egress upload to its final
// meeting-scoped key and removes the staging object only after the destination
// bytes have been read back and matched. A retry after the source was already
// deleted succeeds when the destination is a readable, non-empty Ogg object.
func (s *Service) FinalizeRecordingObject(ctx context.Context, sourceKey, destinationKey string) error {
	if !validMeetingObjectKey(sourceKey) || !validMeetingObjectKey(destinationKey) {
		return attachmentdom.ErrAttachmentNotFound
	}
	sourceParts := strings.Split(sourceKey, "/")
	destinationParts := strings.Split(destinationKey, "/")
	if sourceParts[1] != destinationParts[1] || sourceParts[2] != destinationParts[2] {
		return attachmentdom.ErrAttachmentNotFound
	}
	if sourceKey == destinationKey {
		return nil
	}

	copyErr := s.store.CopyObject(ctx, s.bucket, sourceKey, destinationKey, "audio/ogg")
	sourceHash, sourceSize, sourceErr := meetingObjectFingerprint(ctx, s.store, s.bucket, sourceKey)
	if sourceErr == nil {
		destinationHash, destinationSize, destinationErr := meetingObjectFingerprint(ctx, s.store, s.bucket, destinationKey)
		if destinationErr != nil {
			if copyErr != nil {
				return fmt.Errorf("attachment svc: copy recording: %w; verify destination: %v", copyErr, destinationErr)
			}
			return fmt.Errorf("attachment svc: verify finalized recording: %w", destinationErr)
		}
		if sourceSize <= 0 || sourceSize != destinationSize || sourceHash != destinationHash {
			if copyErr != nil {
				return fmt.Errorf("attachment svc: copy recording: %w; destination bytes do not match source", copyErr)
			}
			return fmt.Errorf("attachment svc: finalized recording bytes do not match source")
		}
	} else if copyErr != nil {
		// The source may already have been removed by a previous attempt. In
		// that case only an independently readable Ogg destination is safe to
		// accept; metadata-only or truncated objects must keep the webhook
		// retryable instead of entering the STT queue.
		if err := verifyMeetingOggObject(ctx, s.store, s.bucket, destinationKey); err != nil {
			return fmt.Errorf("attachment svc: copy recording: %w; verify destination: %v", copyErr, err)
		}
	} else {
		return fmt.Errorf("attachment svc: verify source recording: %w", sourceErr)
	}

	if err := s.store.DeleteObject(ctx, s.bucket, sourceKey); err != nil {
		return fmt.Errorf("attachment svc: delete staging recording: %w", err)
	}
	return nil
}

func meetingObjectFingerprint(ctx context.Context, store storage.Client, bucket, key string) ([sha256.Size]byte, int64, error) {
	reader, _, err := store.OpenObject(ctx, bucket, key)
	if err != nil {
		return [sha256.Size]byte{}, 0, err
	}
	if reader == nil {
		return [sha256.Size]byte{}, 0, fmt.Errorf("object %q has no readable body", key)
	}
	hash := sha256.New()
	size, copyErr := io.Copy(hash, reader)
	closeErr := reader.Close()
	if copyErr != nil {
		return [sha256.Size]byte{}, 0, copyErr
	}
	if closeErr != nil {
		return [sha256.Size]byte{}, 0, closeErr
	}
	var fingerprint [sha256.Size]byte
	copy(fingerprint[:], hash.Sum(nil))
	return fingerprint, size, nil
}

func verifyMeetingOggObject(ctx context.Context, store storage.Client, bucket, key string) error {
	reader, size, err := store.OpenObject(ctx, bucket, key)
	if err != nil {
		return err
	}
	if reader == nil || size <= 0 {
		if reader != nil {
			_ = reader.Close()
		}
		return fmt.Errorf("object %q is empty", key)
	}
	header := make([]byte, 4)
	_, readErr := io.ReadFull(reader, header)
	closeErr := reader.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	if string(header) != "OggS" {
		return fmt.Errorf("object %q is not an Ogg recording", key)
	}
	return nil
}

func validMeetingObjectKey(key string) bool {
	if !strings.HasPrefix(key, "meetings/") || strings.Contains(key, `\`) {
		return false
	}
	parts := strings.Split(key, "/")
	if len(parts) < 4 {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// RegisterExistingObject registers an existing server-side object and links it
// to a task idempotently.
func (s *Service) RegisterExistingObject(ctx context.Context, projectID, taskID, actorID uuid.UUID, fileName, contentType, storageKey string, fileSize int64) (*attachmentdom.TaskAttachment, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, err
	}
	file, err := s.RegisterExistingFile(ctx, actorID, fileName, contentType, storageKey, fileSize)
	if err != nil {
		return nil, err
	}
	return s.AttachExistingFile(ctx, projectID, taskID, actorID, file.ID)
}

// AttachExistingFile links an already registered meeting artifact to a task.
func (s *Service) AttachExistingFile(ctx context.Context, projectID, taskID, actorID, fileID uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, err
	}
	file, err := s.repo.FindFileByID(ctx, fileID)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(file.StorageKey, "meetings/") {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	repo, ok := s.repo.(existingObjectRepository)
	if !ok {
		return nil, fmt.Errorf("attachment svc: repository does not support existing objects")
	}
	attachment, err := repo.CreateTaskAttachmentIfAbsent(ctx, &attachmentdom.TaskAttachment{
		ID: uuid.New(), TaskID: taskID, FileID: file.ID, CreatedBy: optionalUUID(actorID), CreatedAt: time.Now(),
	})
	if err != nil {
		return nil, fmt.Errorf("attachment svc: link registered file: %w", err)
	}
	attachment.File = file
	return attachment, nil
}

// CreateExistingObject writes and registers a small server-generated meeting
// artifact such as a Markdown protocol.
func (s *Service) CreateExistingObject(ctx context.Context, actorID uuid.UUID, fileName, contentType, storageKey string, data []byte) (*attachmentdom.File, error) {
	if !strings.HasPrefix(storageKey, "meetings/") || len(data) == 0 {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	if err := s.store.PutObject(ctx, s.bucket, storageKey, contentType, data); err != nil {
		return nil, err
	}
	file, err := s.RegisterExistingFile(ctx, actorID, fileName, contentType, storageKey, int64(len(data)))
	if err != nil {
		return nil, err
	}
	repo, ok := s.repo.(existingObjectRepository)
	if !ok {
		return nil, fmt.Errorf("attachment svc: repository does not support existing objects")
	}
	if err := repo.UpdateFileContent(ctx, file.ID, int64(len(data))); err != nil {
		return nil, err
	}
	return file, nil
}

// UpdateExistingObject replaces a server-generated object and refreshes its
// registered size. Existing task attachments keep referencing the same file.
func (s *Service) UpdateExistingObject(ctx context.Context, fileID uuid.UUID, contentType string, data []byte) error {
	file, err := s.repo.FindFileByID(ctx, fileID)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(file.StorageKey, "meetings/") {
		return attachmentdom.ErrAttachmentNotFound
	}
	if err := s.store.PutObject(ctx, file.Bucket, file.StorageKey, contentType, data); err != nil {
		return err
	}
	repo, ok := s.repo.(existingObjectRepository)
	if !ok {
		return fmt.Errorf("attachment svc: repository does not support existing objects")
	}
	return repo.UpdateFileContent(ctx, fileID, int64(len(data)))
}

func optionalUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// OpenExistingObject streams a registered server-side object after checking that
// it belongs to the meetings namespace. The caller owns and must close reader.
func (s *Service) OpenExistingObject(ctx context.Context, fileID uuid.UUID) (io.ReadCloser, int64, error) {
	f, err := s.repo.FindFileByID(ctx, fileID)
	if err != nil {
		return nil, 0, err
	}
	if !strings.HasPrefix(f.StorageKey, "meetings/") {
		return nil, 0, attachmentdom.ErrAttachmentNotFound
	}
	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}
	reader, size, err := s.store.OpenObject(ctx, bucket, f.StorageKey)
	if err != nil {
		return nil, 0, fmt.Errorf("attachment svc: open object: %w", err)
	}
	return reader, size, nil
}

// ExistingObjectDownloadURL returns a presigned URL after a caller has already
// authorized the meeting that owns the file.
func (s *Service) ExistingObjectDownloadURL(ctx context.Context, fileID uuid.UUID, fileName string) (string, error) {
	f, err := s.repo.FindFileByID(ctx, fileID)
	if err != nil {
		return "", err
	}
	if fileName == "" {
		fileName = f.FileName
	}
	return s.store.PresignGetObject(ctx, f.Bucket, f.StorageKey, 15*time.Minute, mime.FormatMediaType("attachment", map[string]string{"filename": fileName}))
}

// DeleteExistingObject removes the stored object and its file row. Task
// attachment rows cascade through the existing files foreign key.
func (s *Service) DeleteExistingObject(ctx context.Context, fileID uuid.UUID) error {
	f, err := s.repo.FindFileByID(ctx, fileID)
	if err != nil {
		return err
	}
	if err := s.store.DeleteObject(ctx, f.Bucket, f.StorageKey); err != nil {
		return fmt.Errorf("attachment svc: delete object: %w", err)
	}
	return s.repo.DeleteFile(ctx, fileID)
}

// DeleteMeetingArtifact removes a meeting-owned object unless a task explicitly
// attached it. In that case the file and task attachment are independent task
// snapshots and must survive manual meeting deletion. Retention uses
// DeleteExistingObject instead, where audio expiry is the explicit user action.
func (s *Service) DeleteMeetingArtifact(ctx context.Context, fileID uuid.UUID) error {
	checker, ok := s.repo.(interface {
		HasTaskAttachments(context.Context, uuid.UUID) (bool, error)
	})
	if !ok {
		return fmt.Errorf("attachment svc: repository does not support task attachment checks")
	}
	attached, err := checker.HasTaskAttachments(ctx, fileID)
	if err != nil {
		return err
	}
	if attached {
		return nil
	}
	return s.DeleteExistingObject(ctx, fileID)
}

// GetDownloadURL returns a presigned GET URL for the given attachment's file.
// When forceDownload is true the URL includes a Content-Disposition: attachment
// header so the browser downloads the file rather than previewing it inline.
// Verifies the attachment belongs to taskID before generating the URL.
func (s *Service) GetDownloadURL(ctx context.Context, projectID, taskID, attachmentID uuid.UUID, ttl time.Duration, forceDownload bool) (string, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return "", err
	}
	a, err := s.repo.FindTaskAttachmentByID(ctx, attachmentID)
	if err != nil {
		return "", err
	}
	if a.TaskID != taskID {
		return "", attachmentdom.ErrAttachmentNotFound
	}

	f, err := s.repo.FindFileByID(ctx, a.FileID)
	if err != nil {
		return "", err
	}

	contentDisposition := ""
	if forceDownload {
		// Strip ASCII control characters (including CR and LF) to prevent header
		// injection, then use mime.FormatMediaType which produces a correctly
		// RFC-quoted or RFC-5987-encoded filename parameter.
		safeName := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, f.FileName)
		if safeName == "" {
			safeName = "file"
		}
		cd := mime.FormatMediaType("attachment", map[string]string{"filename": safeName})
		if cd == "" {
			// Fallback: bare disposition without a filename parameter.
			cd = "attachment"
		}
		contentDisposition = cd
	}

	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}

	url, err := s.store.PresignGetObject(ctx, bucket, f.StorageKey, ttl, contentDisposition)
	if err != nil {
		return "", fmt.Errorf("attachment svc: presign get: %w", err)
	}
	return url, nil
}

// GetAttachmentContent reads the attachment's bytes directly from the object
// store (bypassing the presigned-URL flow) and returns them along with the
// file's content type. See the interface doc for why this exists.
func (s *Service) GetAttachmentContent(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) ([]byte, string, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, "", err
	}
	a, err := s.repo.FindTaskAttachmentByID(ctx, attachmentID)
	if err != nil {
		return nil, "", err
	}
	if a.TaskID != taskID {
		return nil, "", attachmentdom.ErrAttachmentNotFound
	}

	f, err := s.repo.FindFileByID(ctx, a.FileID)
	if err != nil {
		return nil, "", err
	}
	if f.FileSize > attachmentdom.MaxAttachmentContentSize {
		return nil, "", attachmentdom.ErrAttachmentContentTooLarge
	}

	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}

	// f.FileSize is declared by the client at upload-initiation time, but the
	// presigned PUT enforces nothing about the actual object it accepts — a
	// client can declare a small file_size and upload a larger object (see
	// CompleteUpload above, which never re-verifies actual size). Bound the
	// read itself by capping one byte over the limit: if the object is
	// larger, GetObject's io.LimitReader truncates the read at
	// MaxAttachmentContentSize+1 bytes with no error, so the post-read
	// length check below is what actually catches it. Mirrors
	// avatar_service.go's identical guard against the same presigned-PUT gap.
	data, err := s.store.GetObject(ctx, bucket, f.StorageKey, attachmentdom.MaxAttachmentContentSize+1)
	if err != nil {
		return nil, "", fmt.Errorf("attachment svc: get object: %w", err)
	}
	if int64(len(data)) > attachmentdom.MaxAttachmentContentSize {
		return nil, "", attachmentdom.ErrAttachmentContentTooLarge
	}
	return data, f.ContentType, nil
}

// GetTaskAttachment returns one attachment of the task, with its file metadata.
func (s *Service) GetTaskAttachment(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, err
	}
	a, err := s.repo.FindTaskAttachmentByID(ctx, attachmentID)
	if err != nil {
		return nil, err
	}
	if a.TaskID != taskID {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	return a, nil
}

// ListTaskAttachments returns one page of the attachments of the given task.
func (s *Service) ListTaskAttachments(ctx context.Context, projectID, taskID uuid.UUID, cursorAfter *string, limit int) ([]*attachmentdom.TaskAttachment, bool, int, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, false, 0, err
	}
	return s.repo.ListTaskAttachments(ctx, taskID, cursorAfter, limit)
}

// DeleteTaskAttachment removes the task→file association only.
// The underlying file record and object-store object are intentionally kept
// so the file can be referenced by other tasks or restored later.
// Verifies the attachment belongs to taskID before deleting.
func (s *Service) DeleteTaskAttachment(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) error {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return err
	}
	a, err := s.repo.FindTaskAttachmentByID(ctx, attachmentID)
	if err != nil {
		return err
	}
	if a.TaskID != taskID {
		return attachmentdom.ErrAttachmentNotFound
	}
	return s.repo.DeleteTaskAttachment(ctx, attachmentID)
}

// sanitizeFileName strips directory components and replaces path-unsafe
// characters to produce a safe object-key segment.
func sanitizeFileName(name string) string {
	// Keep only the base name to prevent path traversal.
	name = path.Base(name)
	// Replace whitespace with underscores.
	name = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." {
		name = "file"
	}
	return name
}

// --- Task ownership checker --------------------------------------------------

type taskOwnerChecker struct {
	repo taskdom.TaskRepository
}

// NewTaskOwnerChecker returns a attachmentdom.TaskOwnerChecker that validates
// task→project ownership via the task repository.
func NewTaskOwnerChecker(repo taskdom.TaskRepository) attachmentdom.TaskOwnerChecker {
	return &taskOwnerChecker{repo: repo}
}

func (c *taskOwnerChecker) TaskBelongsToProject(ctx context.Context, projectID, taskID uuid.UUID) error {
	t, err := c.repo.FindTaskByID(ctx, taskID)
	if err != nil {
		if errors.Is(err, taskdom.ErrTaskNotFound) {
			return attachmentdom.ErrTaskNotInProject
		}
		return err
	}
	if t.ProjectID != projectID {
		return attachmentdom.ErrTaskNotInProject
	}
	return nil
}

// --- Doc ownership checker --------------------------------------------------

type docOwnerChecker struct {
	repo docdom.DocumentRepository
}

// NewDocOwnerChecker returns a attachmentdom.DocOwnerChecker that validates
// document→project ownership via the document repository.
func NewDocOwnerChecker(repo docdom.DocumentRepository) attachmentdom.DocOwnerChecker {
	return &docOwnerChecker{repo: repo}
}

func (c *docOwnerChecker) DocBelongsToProject(ctx context.Context, projectID, docID uuid.UUID) error {
	d, err := c.repo.FindDocumentByID(ctx, docID)
	if err != nil {
		if errors.Is(err, docdom.ErrDocNotFound) {
			return attachmentdom.ErrDocNotInProject
		}
		return err
	}
	if d.ProjectID != projectID {
		return attachmentdom.ErrDocNotInProject
	}
	return nil
}
