package attachmentsvc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/storage"
)

// fakeTaskChecker always reports that the task belongs to the project.
type fakeTaskChecker struct{}

func (fakeTaskChecker) TaskBelongsToProject(_ context.Context, _, _ uuid.UUID) error {
	return nil
}

var _ attachmentdom.TaskOwnerChecker = fakeTaskChecker{}

// fakeDocChecker always reports that the document belongs to the project.
type fakeDocChecker struct{}

func (fakeDocChecker) DocBelongsToProject(_ context.Context, _, _ uuid.UUID) error {
	return nil
}

var _ attachmentdom.DocOwnerChecker = fakeDocChecker{}

// fakeRepo is a minimal in-memory attachmentdom.Repository for exercising
// service methods without a real database.
type fakeRepo struct {
	files       map[uuid.UUID]*attachmentdom.File
	attachments map[uuid.UUID]*attachmentdom.TaskAttachment
	convAtts    map[uuid.UUID]*attachmentdom.ConversationAttachment
}

func (r *fakeRepo) CreateFile(_ context.Context, f *attachmentdom.File) error {
	r.files[f.ID] = f
	return nil
}
func (r *fakeRepo) FindFileByID(_ context.Context, id uuid.UUID) (*attachmentdom.File, error) {
	f, ok := r.files[id]
	if !ok {
		return nil, errors.New("file not found")
	}
	return f, nil
}
func (r *fakeRepo) UpdateFileStatus(_ context.Context, _ uuid.UUID, _ attachmentdom.UploadStatus, _ *string) error {
	return nil
}
func (r *fakeRepo) DeleteFile(_ context.Context, id uuid.UUID) error {
	delete(r.files, id)
	return nil
}
func (r *fakeRepo) HasTaskAttachments(_ context.Context, fileID uuid.UUID) (bool, error) {
	for _, attachment := range r.attachments {
		if attachment.FileID == fileID {
			return true, nil
		}
	}
	return false, nil
}

func (r *fakeRepo) ListTaskAttachments(_ context.Context, _ uuid.UUID, _ *string, _ int) ([]*attachmentdom.TaskAttachment, bool, int, error) {
	return nil, false, 0, nil
}
func (r *fakeRepo) FindTaskAttachmentByID(_ context.Context, id uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	a, ok := r.attachments[id]
	if !ok {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	return a, nil
}
func (r *fakeRepo) CreateTaskAttachment(_ context.Context, a *attachmentdom.TaskAttachment) error {
	r.attachments[a.ID] = a
	return nil
}

// CreateTaskAttachmentIfAbsent mirrors the postgres implementation's
// idempotency: the (task_id, file_id) pair is what identifies a link, so a
// second call for the same pair returns the first attachment.
func (r *fakeRepo) CreateTaskAttachmentIfAbsent(_ context.Context, a *attachmentdom.TaskAttachment) (*attachmentdom.TaskAttachment, error) {
	for _, existing := range r.attachments {
		if existing.TaskID == a.TaskID && existing.FileID == a.FileID {
			return existing, nil
		}
	}
	r.attachments[a.ID] = a
	return a, nil
}

// CreateFileIfAbsent and UpdateFileContent complete the
// existingObjectRepository half of the interface; the artifact-link tests
// only need them to exist.
func (r *fakeRepo) CreateFileIfAbsent(_ context.Context, f *attachmentdom.File) (*attachmentdom.File, error) {
	for _, existing := range r.files {
		if existing.StorageKey == f.StorageKey {
			return existing, nil
		}
	}
	r.files[f.ID] = f
	return f, nil
}

func (r *fakeRepo) UpdateFileContent(_ context.Context, _ uuid.UUID, _ int64) error { return nil }
func (r *fakeRepo) DeleteTaskAttachment(_ context.Context, id uuid.UUID) error {
	delete(r.attachments, id)
	return nil
}

func (r *fakeRepo) ListConversationAttachments(_ context.Context, conversationID uuid.UUID) ([]*attachmentdom.ConversationAttachment, error) {
	var out []*attachmentdom.ConversationAttachment
	for _, a := range r.convAtts {
		if a.ConversationID == conversationID {
			cp := *a
			cp.File = r.files[a.FileID]
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *fakeRepo) FindConversationAttachmentByID(_ context.Context, conversationID, attachmentID uuid.UUID) (*attachmentdom.ConversationAttachment, error) {
	a, ok := r.convAtts[attachmentID]
	if !ok || a.ConversationID != conversationID {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	cp := *a
	cp.File = r.files[a.FileID]
	return &cp, nil
}
func (r *fakeRepo) CreateConversationAttachment(_ context.Context, a *attachmentdom.ConversationAttachment) error {
	if r.convAtts == nil {
		r.convAtts = make(map[uuid.UUID]*attachmentdom.ConversationAttachment)
	}
	r.convAtts[a.ID] = a
	return nil
}

// DeleteConversationAttachment mirrors the postgres row: the join is dropped
// and a second call reports not-found, so tests see the same double-delete
// behaviour the service's author check relies on.
func (r *fakeRepo) DeleteConversationAttachment(_ context.Context, conversationID, attachmentID uuid.UUID) error {
	a, ok := r.convAtts[attachmentID]
	if !ok || a.ConversationID != conversationID {
		return attachmentdom.ErrAttachmentNotFound
	}
	delete(r.convAtts, attachmentID)
	return nil
}

var _ attachmentdom.Repository = (*fakeRepo)(nil)

// fakeStore is a minimal storage.Client whose GetObject mimics the real
// S3Client: it truncates the returned bytes to maxBytes without ever
// returning an error, matching io.LimitReader + io.ReadAll semantics. Every
// other method is unused by these tests and just errors out.
type fakeStore struct {
	objectBytes       []byte
	objects           map[string][]byte
	copyErr           error
	copyWithoutData   bool
	deleteErr         error
	deleted           bool
	deletedKey        string
	copiedSource      string
	copiedDestination string
	copiedContentType string
}

func (s *fakeStore) PresignPutObject(context.Context, string, string, string, time.Duration) (string, error) {
	return "", errors.New("not implemented")
}
func (s *fakeStore) PresignGetObject(context.Context, string, string, time.Duration, string) (string, error) {
	return "", errors.New("not implemented")
}
func (s *fakeStore) InitiateMultipartUpload(context.Context, string, string, string, int64, int64, time.Duration) (*storage.MultipartUpload, error) {
	return nil, errors.New("not implemented")
}
func (s *fakeStore) CompleteMultipartUpload(context.Context, string, string, string, []storage.CompletedPart) error {
	return errors.New("not implemented")
}
func (s *fakeStore) AbortMultipartUpload(context.Context, string, string, string) error {
	return errors.New("not implemented")
}
func (s *fakeStore) DeleteObject(_ context.Context, _, key string) error {
	s.deleted = true
	s.deletedKey = key
	if s.deleteErr != nil {
		return s.deleteErr
	}
	if s.objects != nil {
		delete(s.objects, key)
	}
	return nil
}
func (s *fakeStore) EnsureBucket(context.Context, string) error { return nil }
func (s *fakeStore) GetObject(_ context.Context, _, _ string, maxBytes int64) ([]byte, error) {
	data := s.objectBytes
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		data = data[:maxBytes]
	}
	out := make([]byte, len(data))
	copy(out, data)
	return out, nil
}
func (s *fakeStore) OpenObject(_ context.Context, _, key string) (io.ReadCloser, int64, error) {
	data := s.objectBytes
	if s.objects != nil {
		var ok bool
		data, ok = s.objects[key]
		if !ok {
			return nil, 0, errors.New("object not found")
		}
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
}
func (s *fakeStore) CopyObject(_ context.Context, _, sourceKey, destinationKey, contentType string) error {
	s.copiedSource = sourceKey
	s.copiedDestination = destinationKey
	s.copiedContentType = contentType
	if s.copyErr != nil {
		return s.copyErr
	}
	if s.copyWithoutData {
		s.objects[destinationKey] = []byte("metadata-only")
		return nil
	}
	data, ok := s.objects[sourceKey]
	if !ok {
		return errors.New("source object not found")
	}
	s.objects[destinationKey] = append([]byte(nil), data...)
	return nil
}
func (s *fakeStore) PutObject(context.Context, string, string, string, []byte) error {
	return errors.New("not implemented")
}

var _ storage.Client = (*fakeStore)(nil)

// newTestService wires a Service around an attachment whose File record
// declares declaredFileSize while the object store actually holds
// actualObjectBytes — letting tests simulate a client that under-declared
// file_size at upload time (InitiateUpload/CompleteUpload never re-verify
// the real object size against it).
func newTestService(actualObjectBytes []byte, declaredFileSize int64) (svc *Service, taskID, attachmentID uuid.UUID) {
	fileID := uuid.New()
	attachmentID = uuid.New()
	taskID = uuid.New()

	repo := &fakeRepo{
		files: map[uuid.UUID]*attachmentdom.File{
			fileID: {
				ID:          fileID,
				StorageKey:  "tasks/x/y/file.txt",
				Bucket:      "test-bucket",
				FileName:    "file.txt",
				ContentType: "text/plain",
				FileSize:    declaredFileSize,
			},
		},
		attachments: map[uuid.UUID]*attachmentdom.TaskAttachment{
			attachmentID: {
				ID:     attachmentID,
				TaskID: taskID,
				FileID: fileID,
			},
		},
	}
	store := &fakeStore{objectBytes: actualObjectBytes}
	svc = New(repo, fakeTaskChecker{}, fakeDocChecker{}, store, "test-bucket")
	return svc, taskID, attachmentID
}

func TestDeleteMeetingArtifactPreservesTaskSnapshots(t *testing.T) {
	fileID := uuid.New()
	repo := &fakeRepo{
		files:       map[uuid.UUID]*attachmentdom.File{fileID: {ID: fileID, StorageKey: "meetings/p/m/protocol.md", Bucket: "test-bucket"}},
		attachments: map[uuid.UUID]*attachmentdom.TaskAttachment{uuid.New(): {FileID: fileID}},
	}
	store := &fakeStore{}
	svc := New(repo, fakeTaskChecker{}, fakeDocChecker{}, store, "test-bucket")

	if err := svc.DeleteMeetingArtifact(context.Background(), fileID); err != nil {
		t.Fatalf("DeleteMeetingArtifact with task attachment: %v", err)
	}
	if store.deleted || repo.files[fileID] == nil || len(repo.attachments) != 1 {
		t.Fatal("manual meeting deletion removed an explicit task snapshot")
	}

	for id := range repo.attachments {
		delete(repo.attachments, id)
	}
	if err := svc.DeleteMeetingArtifact(context.Background(), fileID); err != nil {
		t.Fatalf("DeleteMeetingArtifact without task attachment: %v", err)
	}
	if !store.deleted || repo.files[fileID] != nil {
		t.Fatal("unattached meeting artifact was not deleted")
	}
}

func TestFinalizeRecordingObjectCopiesAndDeletesStagingKey(t *testing.T) {
	const source = "meetings/project/meeting/recording-staging.ogg"
	const destination = "meetings/project/meeting/EG_123.ogg"
	store := &fakeStore{objects: map[string][]byte{source: []byte("OggSaudio")}}
	svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "test-bucket")

	if err := svc.FinalizeRecordingObject(context.Background(), source, destination); err != nil {
		t.Fatalf("FinalizeRecordingObject: %v", err)
	}
	if string(store.objects[destination]) != "OggSaudio" {
		t.Fatal("final recording object was not copied")
	}
	if _, ok := store.objects[source]; ok {
		t.Fatal("staging recording object was not removed")
	}
	if store.copiedSource != source || store.copiedDestination != destination || store.copiedContentType != "audio/ogg" {
		t.Fatalf("copy = %q -> %q (%q)", store.copiedSource, store.copiedDestination, store.copiedContentType)
	}
}

func TestFinalizeRecordingObjectRetriesAfterSourceCleanup(t *testing.T) {
	const source = "meetings/project/meeting/recording-staging.ogg"
	const destination = "meetings/project/meeting/EG_123.ogg"
	store := &fakeStore{
		objects: map[string][]byte{destination: []byte("OggSaudio")},
		copyErr: errors.New("source no longer exists"),
	}
	svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "test-bucket")

	if err := svc.FinalizeRecordingObject(context.Background(), source, destination); err != nil {
		t.Fatalf("FinalizeRecordingObject retry: %v", err)
	}
	if store.deletedKey != source {
		t.Fatalf("deleted key = %q, want staging key", store.deletedKey)
	}
}

func TestFinalizeRecordingObjectRejectsMetadataOnlyCopy(t *testing.T) {
	const source = "meetings/project/meeting/recording-staging.ogg"
	const destination = "meetings/project/meeting/EG_123.ogg"
	store := &fakeStore{
		objects:         map[string][]byte{source: []byte("OggSaudio")},
		copyWithoutData: true,
	}
	svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "test-bucket")

	err := svc.FinalizeRecordingObject(context.Background(), source, destination)
	if err == nil || !strings.Contains(err.Error(), "do not match source") {
		t.Fatalf("FinalizeRecordingObject error = %v, want destination mismatch", err)
	}
	if store.deleted {
		t.Fatal("staging source was deleted after an unreadable copy")
	}
	if string(store.objects[source]) != "OggSaudio" {
		t.Fatal("staging source was modified")
	}
}

func TestFinalizeRecordingObjectRejectsCorruptRetryDestination(t *testing.T) {
	const source = "meetings/project/meeting/recording-staging.ogg"
	const destination = "meetings/project/meeting/EG_123.ogg"
	store := &fakeStore{
		objects: map[string][]byte{destination: []byte("metadata-only")},
		copyErr: errors.New("source no longer exists"),
	}
	svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "test-bucket")

	err := svc.FinalizeRecordingObject(context.Background(), source, destination)
	if err == nil || !strings.Contains(err.Error(), "not an Ogg recording") {
		t.Fatalf("FinalizeRecordingObject error = %v, want invalid Ogg destination", err)
	}
	if store.deleted {
		t.Fatal("retry deleted a staging key after rejecting the destination")
	}
}

func TestFinalizeRecordingObjectAcceptsMatchingDestinationAfterCopyError(t *testing.T) {
	const source = "meetings/project/meeting/recording-staging.ogg"
	const destination = "meetings/project/meeting/EG_123.ogg"
	store := &fakeStore{
		objects: map[string][]byte{source: []byte("OggSaudio"), destination: []byte("OggSaudio")},
		copyErr: errors.New("destination already exists"),
	}
	svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "test-bucket")

	if err := svc.FinalizeRecordingObject(context.Background(), source, destination); err != nil {
		t.Fatalf("FinalizeRecordingObject retry: %v", err)
	}
	if _, ok := store.objects[source]; ok {
		t.Fatal("matching destination was accepted but staging source was retained")
	}
}

func TestFinalizeRecordingObjectRejectsInvalidKeys(t *testing.T) {
	tests := []struct {
		name        string
		source      string
		destination string
	}{
		{name: "outside meetings", source: "tasks/project/file.ogg", destination: "meetings/project/meeting/EG_123.ogg"},
		{name: "path traversal", source: "meetings/project/meeting/../file.ogg", destination: "meetings/project/meeting/EG_123.ogg"},
		{name: "different meeting", source: "meetings/project/other/file.ogg", destination: "meetings/project/meeting/EG_123.ogg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStore{objects: map[string][]byte{}}
			svc := New(&fakeRepo{}, fakeTaskChecker{}, fakeDocChecker{}, store, "test-bucket")
			if err := svc.FinalizeRecordingObject(context.Background(), tt.source, tt.destination); !errors.Is(err, attachmentdom.ErrAttachmentNotFound) {
				t.Fatalf("FinalizeRecordingObject error = %v, want ErrAttachmentNotFound", err)
			}
			if store.copiedSource != "" || store.deletedKey != "" {
				t.Fatal("invalid keys reached object storage")
			}
		})
	}
}

func TestGetAttachmentContent_ReturnsBytesWhenWithinLimit(t *testing.T) {
	want := []byte("hello world")
	svc, taskID, attachmentID := newTestService(want, int64(len(want)))

	data, contentType, err := svc.GetAttachmentContent(context.Background(), uuid.New(), taskID, attachmentID)
	if err != nil {
		t.Fatalf("GetAttachmentContent: %v", err)
	}
	if string(data) != string(want) {
		t.Fatalf("got %q, want %q", data, want)
	}
	if contentType != "text/plain" {
		t.Fatalf("got content type %q, want text/plain", contentType)
	}
}

// TestGetAttachmentContent_RejectsUndeclaredOversizedObject covers the
// silent-truncation gap: a client can declare a small file_size at
// upload-initiation time and then PUT more bytes than it claimed, since
// nothing enforces the presigned PUT actually matches. Before this fix,
// GetObject's io.LimitReader would silently truncate the read to
// MaxAttachmentContentSize and the endpoint would serve a 200 with
// corrupted, partial bytes instead of failing. See avatar_service.go for
// the same guard against the same underlying gap.
func TestGetAttachmentContent_RejectsUndeclaredOversizedObject(t *testing.T) {
	actual := make([]byte, attachmentdom.MaxAttachmentContentSize+1024)
	svc, taskID, attachmentID := newTestService(actual, 10) // declared size well under the cap

	data, _, err := svc.GetAttachmentContent(context.Background(), uuid.New(), taskID, attachmentID)
	if !errors.Is(err, attachmentdom.ErrAttachmentContentTooLarge) {
		t.Fatalf("got err %v, want ErrAttachmentContentTooLarge", err)
	}
	if data != nil {
		t.Fatalf("expected nil data on error, got %d bytes", len(data))
	}
}

func TestGetAttachmentContent_RejectsDeclaredOversizedFile(t *testing.T) {
	// The declared file_size alone already exceeds the cap; GetObject
	// should never even be called.
	svc, taskID, attachmentID := newTestService(nil, attachmentdom.MaxAttachmentContentSize+1)

	_, _, err := svc.GetAttachmentContent(context.Background(), uuid.New(), taskID, attachmentID)
	if !errors.Is(err, attachmentdom.ErrAttachmentContentTooLarge) {
		t.Fatalf("got err %v, want ErrAttachmentContentTooLarge", err)
	}
}

// ---------------------------------------------------------------------------
// Conversation artifacts -> task links
// ---------------------------------------------------------------------------

// newArtifactLinkService wires a service around one conversation attachment
// whose file lives under the given storage key.
func newArtifactLinkService(storageKey string) (*Service, *fakeRepo, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) {
	fileID := uuid.New()
	attachmentID := uuid.New()
	convID := uuid.New()
	taskID := uuid.New()
	repo := &fakeRepo{
		files: map[uuid.UUID]*attachmentdom.File{
			fileID: {
				ID: fileID, StorageKey: storageKey, Bucket: "test-bucket",
				FileName: "q1-chart.png", ContentType: "image/png", FileSize: 1024,
			},
		},
		attachments: map[uuid.UUID]*attachmentdom.TaskAttachment{},
		convAtts: map[uuid.UUID]*attachmentdom.ConversationAttachment{
			attachmentID: {ID: attachmentID, ConversationID: convID, FileID: fileID},
		},
	}
	svc := New(repo, fakeTaskChecker{}, fakeDocChecker{}, &fakeStore{}, "test-bucket")
	return svc, repo, convID, attachmentID, taskID, fileID
}

// The link shares the files row: a deck the agent produced exists once, and
// the task attachment points at it rather than at a copy.
func TestAttachConversationAttachmentToTask_LinksTheSameFile(t *testing.T) {
	svc, repo, convID, attachmentID, taskID, fileID := newArtifactLinkService("conversations/c/one/q1-deck.pptx")

	attachment, err := svc.AttachConversationAttachmentToTask(context.Background(), uuid.New(), taskID, uuid.New(), convID, attachmentID)
	if err != nil {
		t.Fatalf("AttachConversationAttachmentToTask: %v", err)
	}
	if attachment.FileID != fileID {
		t.Fatalf("attachment file = %s, want the conversation artifact %s", attachment.FileID, fileID)
	}
	if attachment.File == nil || attachment.File.FileName != "q1-chart.png" {
		t.Fatalf("attachment file metadata = %+v, want the conversation artifact's", attachment.File)
	}
	if len(repo.files) != 1 {
		t.Fatalf("files rows = %d, want 1 (the artifact must not be copied)", len(repo.files))
	}
}

// Pressing "attach to task" twice (or a task-triggered turn re-running over
// the same artifact) must not produce two rows on the task.
func TestAttachConversationAttachmentToTask_IsIdempotent(t *testing.T) {
	svc, repo, convID, attachmentID, taskID, _ := newArtifactLinkService("conversations/c/one/report.docx")

	first, err := svc.AttachConversationAttachmentToTask(context.Background(), uuid.New(), taskID, uuid.New(), convID, attachmentID)
	if err != nil {
		t.Fatalf("first link: %v", err)
	}
	second, err := svc.AttachConversationAttachmentToTask(context.Background(), uuid.New(), taskID, uuid.New(), convID, attachmentID)
	if err != nil {
		t.Fatalf("second link: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("second link created %s, want the existing %s", second.ID, first.ID)
	}
	if len(repo.attachments) != 1 {
		t.Fatalf("task attachments = %d, want 1", len(repo.attachments))
	}
}

// The conversations/ prefix check keeps this from becoming a general "link
// any file by id" path: a meeting artifact (or anything else) is rejected
// even though the caller guessed its ids.
func TestAttachConversationAttachmentToTask_RejectsForeignObjects(t *testing.T) {
	svc, repo, convID, attachmentID, taskID, _ := newArtifactLinkService("meetings/p/m/protocol.md")

	_, err := svc.AttachConversationAttachmentToTask(context.Background(), uuid.New(), taskID, uuid.New(), convID, attachmentID)
	if !errors.Is(err, attachmentdom.ErrAttachmentNotFound) {
		t.Fatalf("err = %v, want ErrAttachmentNotFound", err)
	}
	if len(repo.attachments) != 0 {
		t.Fatalf("linked %d attachments for a non-artifact file", len(repo.attachments))
	}
}
