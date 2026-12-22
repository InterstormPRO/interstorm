package annotationsvc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	annotationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/annotation"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
)

// recordingStore keeps the Content-Disposition the service presigned with — the
// only observable half of the screenshot fix, since fakeStoreNoGet in the
// existing tests discards it.
type recordingStore struct{ got string }

func (s *recordingStore) PresignPutObject(context.Context, string, string, string, time.Duration) (string, error) {
	return "", errors.New("not implemented")
}

func (s *recordingStore) PresignGetObject(_ context.Context, _, _ string, _ time.Duration, cd string) (string, error) {
	s.got = cd
	return "https://example.com/presigned", nil
}

var _ ObjectStore = (*recordingStore)(nil)

// TestGetScreenshotURL_ActiveContentPresignedAsDownload covers the surface the
// upstream tests do not: the files row behind a screenshot carries an
// uploader-declared type and name, so an "annotations/…" file that is HTML or
// SVG must come back as a download, while a real screenshot stays inline.
func TestGetScreenshotURL_ActiveContentPresignedAsDownload(t *testing.T) {
	cases := []struct {
		name, ct, file string
		wantAttachment bool
	}{
		{"html screenshot", "text/html", "shot.html", true},
		{"svg screenshot", "image/svg+xml", "shot.svg", true},
		{"html hidden behind a png type", "image/png", "shot.html", true},
		{"real png screenshot", "image/png", "shot.png", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			projectID, annotationID, creator := uuid.New(), uuid.New(), uuid.New()
			fileID := uuid.New()
			repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
				annotationID: {ID: annotationID, ProjectID: projectID, CreatedBy: creator, ScreenshotFileID: &fileID},
			}}
			files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{
				fileID: {
					ID:          fileID,
					StorageKey:  annotationScreenshotPrefix + fileID.String() + "/" + c.file,
					FileName:    c.file,
					ContentType: c.ct,
					UploadedBy:  &creator,
				},
			}}
			store := &recordingStore{}
			svc := New(repo, nil, nil, nil, files, store, "test-bucket")

			if _, err := svc.GetScreenshotURL(context.Background(), projectID, annotationID); err != nil {
				t.Fatal(err)
			}
			if got := strings.HasPrefix(store.got, "attachment"); got != c.wantAttachment {
				t.Fatalf("presigned disposition %q, wantAttachment=%v", store.got, c.wantAttachment)
			}
		})
	}
}
