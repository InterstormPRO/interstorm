package attachmentsvc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
)

// driveObjectPrefix namespaces objects the drive connector downloads from a
// cloud folder. Like docauto/, the prefix is what keeps the generic "attach an
// existing object" helpers from being usable on arbitrary storage keys.
const driveObjectPrefix = "drive/"

// AttachDriveFile stores one file downloaded from a cloud drive and attaches it
// to the task the automation run works on. It answers the attachment id, which
// is what the drive ledger records as the file's destination.
//
// The run has no acting member, so the file and the attachment carry no author:
// they belong to the task, not to a person.
func (s *Service) AttachDriveFile(ctx context.Context, projectID, taskID uuid.UUID, fileName, contentType string, data []byte) (uuid.UUID, error) {
	if len(data) == 0 {
		return uuid.Nil, fmt.Errorf("%w: empty drive file", attachmentdom.ErrAttachmentNotFound)
	}
	if err := s.taskChecker.TaskBelongsToProject(ctx, projectID, taskID); err != nil {
		return uuid.Nil, err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	key := driveObjectPrefix + uuid.New().String() + artifactExt(fileName)
	if err := s.store.PutObject(ctx, s.bucket, key, contentType, data); err != nil {
		return uuid.Nil, fmt.Errorf("attachment svc: store drive file: %w", err)
	}
	repo, ok := s.repo.(existingObjectRepository)
	if !ok {
		return uuid.Nil, fmt.Errorf("attachment svc: repository does not support existing objects")
	}
	now := time.Now()
	file, err := repo.CreateFileIfAbsent(ctx, &attachmentdom.File{
		ID: uuid.New(), StorageKey: key, Bucket: s.bucket, FileName: fileName,
		ContentType: contentType, FileSize: int64(len(data)),
		UploadStatus: attachmentdom.UploadStatusUploaded,
		UploadedBy:   optionalUUID(uuid.Nil), CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("attachment svc: register drive file: %w", err)
	}
	att, err := repo.CreateTaskAttachmentIfAbsent(ctx, &attachmentdom.TaskAttachment{
		ID: uuid.New(), TaskID: taskID, FileID: file.ID,
		CreatedBy: optionalUUID(uuid.Nil), CreatedAt: now,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("attachment svc: attach drive file: %w", err)
	}
	return att.ID, nil
}
