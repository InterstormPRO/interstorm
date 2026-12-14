package attachmentsvc

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
)

// docautoArtifactPrefix namespaces objects the docauto service generates or
// stores on the user's behalf (uploaded templates, filled output documents,
// review summaries). Like meetings/, the prefix is what keeps the generic
// "attach an existing object" helpers from being usable on arbitrary files.
const docautoArtifactPrefix = "docauto/"

// CreateDocautoArtifact stores server-produced bytes under the docauto
// namespace and registers them as a File. It is used for uploaded templates
// and filled output documents; both are read back by ID later.
func (s *Service) CreateDocautoArtifact(ctx context.Context, actorID uuid.UUID, fileName, contentType string, data []byte) (*attachmentdom.File, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty artifact", attachmentdom.ErrAttachmentNotFound)
	}
	key := docautoArtifactPrefix + uuid.New().String() + artifactExt(fileName)
	if err := s.store.PutObject(ctx, s.bucket, key, contentType, data); err != nil {
		return nil, err
	}
	repo, ok := s.repo.(existingObjectRepository)
	if !ok {
		return nil, fmt.Errorf("attachment svc: repository does not support existing objects")
	}
	now := time.Now()
	file, err := repo.CreateFileIfAbsent(ctx, &attachmentdom.File{
		ID: uuid.New(), StorageKey: key, Bucket: s.bucket, FileName: fileName,
		ContentType: contentType, FileSize: int64(len(data)),
		UploadStatus: attachmentdom.UploadStatusUploaded,
		UploadedBy:   optionalUUID(actorID), CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("attachment svc: register docauto artifact: %w", err)
	}
	return file, nil
}

// AttachDocautoArtifact stores bytes and attaches them to a task in one step —
// the shape the fill block needs for its output document.
func (s *Service) AttachDocautoArtifact(ctx context.Context, projectID, taskID, actorID uuid.UUID, fileName, contentType string, data []byte) (*attachmentdom.TaskAttachment, error) {
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return nil, err
	}
	file, err := s.CreateDocautoArtifact(ctx, actorID, fileName, contentType, data)
	if err != nil {
		return nil, err
	}
	repo, ok := s.repo.(existingObjectRepository)
	if !ok {
		return nil, fmt.Errorf("attachment svc: repository does not support existing objects")
	}
	att, err := repo.CreateTaskAttachmentIfAbsent(ctx, &attachmentdom.TaskAttachment{
		ID: uuid.New(), TaskID: taskID, FileID: file.ID, CreatedBy: optionalUUID(actorID), CreatedAt: time.Now(),
	})
	if err != nil {
		return nil, fmt.Errorf("attachment svc: attach docauto artifact: %w", err)
	}
	att.File = file
	return att, nil
}

// OpenDocautoArtifact streams a file that lives under the docauto namespace.
// The prefix check keeps this from becoming a generic "read any file by id".
func (s *Service) OpenDocautoArtifact(ctx context.Context, fileID uuid.UUID) (io.ReadCloser, int64, error) {
	f, err := s.repo.FindFileByID(ctx, fileID)
	if err != nil {
		return nil, 0, err
	}
	if !strings.HasPrefix(f.StorageKey, docautoArtifactPrefix) {
		return nil, 0, attachmentdom.ErrAttachmentNotFound
	}
	bucket := f.Bucket
	if bucket == "" {
		bucket = s.bucket
	}
	reader, size, err := s.store.OpenObject(ctx, bucket, f.StorageKey)
	if err != nil {
		return nil, 0, fmt.Errorf("attachment svc: open docauto object: %w", err)
	}
	return reader, size, nil
}

// artifactExt keeps the extension so downstream tools (LibreOffice preview,
// browsers) recognise the file type.
func artifactExt(fileName string) string {
	ext := strings.ToLower(path.Ext(fileName))
	if len(ext) > 10 {
		return ""
	}
	return ext
}
