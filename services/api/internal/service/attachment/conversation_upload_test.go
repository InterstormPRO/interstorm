package attachmentsvc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/storage"
)

// These tests cover the human-upload half of the conversation attachment
// service: what a browser POST is allowed to store, who may take it away again,
// and what one outgoing message may name. The HTTP layer below them is thin, so
// the rules worth pinning are all here.

// uploadStore is fakeStore with a working PutObject, which is the one storage
// call AttachConversationFile makes, plus the presigned verbs the direct path
// uses. Every failure is injectable, because the interesting behaviour of that
// path is what it leaves behind when the store says no.
type uploadStore struct {
	fakeStore

	presignErr   error
	multipartErr error
	completeErr  error

	uploadID    string
	partSize    int64
	completedID string
	completed   []storage.CompletedPart
	aborted     []string
	presigned   []string
}

func (s *uploadStore) PresignPutObject(_ context.Context, _, key, contentType string, _ time.Duration) (string, error) {
	if s.presignErr != nil {
		return "", s.presignErr
	}
	if contentType == "" {
		return "", errors.New("uploadStore: empty content type")
	}
	s.presigned = append(s.presigned, key)
	return "https://store.example/put/" + key, nil
}

func (s *uploadStore) InitiateMultipartUpload(_ context.Context, _, _ string, _ string, totalSize, partSize int64, _ time.Duration) (*storage.MultipartUpload, error) {
	if s.multipartErr != nil {
		return nil, s.multipartErr
	}
	s.partSize = partSize
	id := s.uploadID
	if id == "" {
		id = "upload-1"
	}
	n := int((totalSize + partSize - 1) / partSize)
	parts := make([]storage.PresignedPart, 0, n)
	for i := 1; i <= n; i++ {
		parts = append(parts, storage.PresignedPart{PartNumber: i, UploadURL: fmt.Sprintf("https://store.example/part/%d", i)})
	}
	return &storage.MultipartUpload{UploadID: id, Parts: parts}, nil
}

func (s *uploadStore) CompleteMultipartUpload(_ context.Context, _, _, uploadID string, parts []storage.CompletedPart) error {
	if s.completeErr != nil {
		return s.completeErr
	}
	s.completedID = uploadID
	s.completed = parts
	return nil
}

func (s *uploadStore) AbortMultipartUpload(_ context.Context, _, _, uploadID string) error {
	s.aborted = append(s.aborted, uploadID)
	return nil
}

// uploadRepo records the files-row state machine the direct path drives:
// pending, then the upload id landing on the row, then uploaded. The plain
// fakeRepo swallows all of it, and the id is the only thing CompleteConversation
// -Upload can compare a stranger's session against.
type uploadRepo struct {
	*fakeRepo

	statuses  []string
	updateErr error
}

func (r *uploadRepo) UpdateFileStatus(_ context.Context, id uuid.UUID, status attachmentdom.UploadStatus, uploadID *string) error {
	if r.updateErr != nil {
		return r.updateErr
	}
	f, ok := r.files[id]
	if !ok {
		return errors.New("uploadRepo: unknown file")
	}
	f.UploadStatus = status
	if uploadID != nil {
		f.MultipartUploadID = uploadID
	}
	r.statuses = append(r.statuses, string(status))
	return nil
}

func newDirectUploadService(t *testing.T) (*Service, *uploadRepo, *uploadStore) {
	t.Helper()
	repo := &uploadRepo{fakeRepo: &fakeRepo{
		files:    map[uuid.UUID]*attachmentdom.File{},
		convAtts: map[uuid.UUID]*attachmentdom.ConversationAttachment{},
	}}
	store := &uploadStore{fakeStore: fakeStore{objects: map[string][]byte{}}}
	return New(repo, fakeTaskChecker{}, fakeDocChecker{}, store, "attachments"), repo, store
}

// directPolicy is the admin's limits with the direct path switched on, which is
// migration 000119's default.
func directPolicy() attachmentdom.UploadPolicy {
	return attachmentdom.UploadPolicy{
		BlockedExtensions:     []string{"exe"},
		MaxFileBytes:          attachmentdom.MaxAttachmentContentSize,
		MaxFilesPerTurn:       2,
		MaxTurnBytes:          8 << 20,
		PresignedEnabled:      true,
		PresignedMaxFileBytes: 40 << 20,
	}
}

// ptrPolicy hands a policy to the table below, where the zero value means "no
// provider wired at all" rather than "an empty policy".
func ptrPolicy(p attachmentdom.UploadPolicy) *attachmentdom.UploadPolicy { return &p }

func strPtr(s string) *string { return &s }

func (s *uploadStore) PutObject(_ context.Context, _, key, contentType string, data []byte) error {
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	if contentType == "" {
		return errors.New("uploadStore: empty content type")
	}
	s.objects[key] = append([]byte(nil), data...)
	return nil
}

// GetObject mirrors the real client's LimitReader behaviour: an oversized
// object comes back truncated rather than as an error, which is why the service
// checks the length itself.
func (s *uploadStore) GetObject(_ context.Context, _, key string, maxBytes int64) ([]byte, error) {
	data := s.objects[key]
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		data = data[:maxBytes]
	}
	return append([]byte(nil), data...), nil
}

// fakePolicy answers the superadmin's limits, optionally with an error so the
// fallback path is testable.
type fakePolicy struct {
	policy attachmentdom.UploadPolicy
	err    error
	calls  int
}

func (f *fakePolicy) UploadPolicy(context.Context) (attachmentdom.UploadPolicy, error) {
	f.calls++
	return f.policy, f.err
}

func newUploadService(t *testing.T) (*Service, *fakeRepo, *uploadStore) {
	t.Helper()
	repo := &fakeRepo{
		files:    map[uuid.UUID]*attachmentdom.File{},
		convAtts: map[uuid.UUID]*attachmentdom.ConversationAttachment{},
	}
	store := &uploadStore{fakeStore: fakeStore{objects: map[string][]byte{}}}
	return New(repo, fakeTaskChecker{}, fakeDocChecker{}, store, "attachments"), repo, store
}

func TestAttachConversationFileRejectsUnusableInput(t *testing.T) {
	svc, _, _ := newUploadService(t)
	convID := uuid.New()

	cases := []struct {
		name string
		in   attachmentdom.AttachConversationFileInput
		want error
	}{
		{
			name: "blank name",
			in:   attachmentdom.AttachConversationFileInput{ConversationID: convID, FileName: "   ", Data: []byte("x"), ActorIsHuman: true},
			want: attachmentdom.ErrFileNameEmpty,
		},
		{
			name: "empty body",
			in:   attachmentdom.AttachConversationFileInput{ConversationID: convID, FileName: "notes.txt", ActorIsHuman: true},
			want: attachmentdom.ErrFileSizeZero,
		},
		{
			// The hard ceiling is the inline-read bound, not the configured
			// one: it protects the API's memory whatever the admin sets.
			name: "over the inline ceiling",
			in: attachmentdom.AttachConversationFileInput{
				ConversationID: convID,
				FileName:       "big.txt",
				Data:           make([]byte, attachmentdom.MaxAttachmentContentSize+1),
				ActorIsHuman:   true,
			},
			want: attachmentdom.ErrAttachmentContentTooLarge,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := svc.AttachConversationFile(t.Context(), tc.in)
			if !errors.Is(err, tc.want) {
				t.Fatalf("AttachConversationFile() err = %v, want %v", err, tc.want)
			}
			if got != nil {
				t.Fatalf("AttachConversationFile() = %+v, want nil", got)
			}
		})
	}
}

func TestAttachConversationFileAppliesPolicyOnlyToHumanUploads(t *testing.T) {
	convID := uuid.New()
	author := uuid.New()

	t.Run("blocked extension", func(t *testing.T) {
		svc, repo, store := newUploadService(t)
		svc.WithUploadPolicy(&fakePolicy{policy: attachmentdom.UploadPolicy{
			BlockedExtensions: []string{"exe"},
			MaxFileBytes:      1 << 20,
			MaxFilesPerTurn:   3,
			MaxTurnBytes:      4 << 20,
		}})

		if _, err := svc.AttachConversationFile(t.Context(), attachmentdom.AttachConversationFileInput{
			ConversationID: convID, FileName: "installer.exe", ContentType: "application/octet-stream",
			Data: []byte("MZ"), CreatedBy: &author, ActorIsHuman: true,
		}); !errors.Is(err, attachmentdom.ErrAttachmentTypeBlocked) {
			t.Fatalf("human upload err = %v, want ErrAttachmentTypeBlocked", err)
		}
		if len(repo.files) != 0 || len(store.objects) != 0 {
			t.Fatalf("a rejected upload must write nothing: files=%d objects=%d", len(repo.files), len(store.objects))
		}

		// The same name from an agent's own artifact collection is not a person
		// shipping malware: the policy is a human-path rule.
		att, err := svc.AttachConversationFile(t.Context(), attachmentdom.AttachConversationFileInput{
			ConversationID: convID, FileName: "installer.exe", ContentType: "application/octet-stream",
			Data: []byte("MZ"), CreatedBy: &author,
		})
		if err != nil {
			t.Fatalf("agent artifact upload: %v", err)
		}
		if att.ExtractStatus != attachmentdom.ExtractNone {
			t.Fatalf("ExtractStatus = %q, want %q", att.ExtractStatus, attachmentdom.ExtractNone)
		}
	})

	t.Run("configured size ceiling", func(t *testing.T) {
		svc, _, _ := newUploadService(t)
		svc.WithUploadPolicy(&fakePolicy{policy: attachmentdom.UploadPolicy{
			BlockedExtensions: []string{"exe"},
			MaxFileBytes:      4,
			MaxFilesPerTurn:   3,
			MaxTurnBytes:      4 << 20,
		}})

		_, err := svc.AttachConversationFile(t.Context(), attachmentdom.AttachConversationFileInput{
			ConversationID: convID, FileName: "report.csv", ContentType: "text/csv",
			Data: []byte("a,b,c,d,e"), CreatedBy: &author, ActorIsHuman: true,
		})
		if !errors.Is(err, attachmentdom.ErrAttachmentTooLarge) {
			t.Fatalf("err = %v, want ErrAttachmentTooLarge", err)
		}
	})
}

func TestAttachConversationFileStoresTextAndKey(t *testing.T) {
	svc, repo, store := newUploadService(t)
	convID, author := uuid.New(), uuid.New()
	svc.WithExtractor(NewExtractor(nil, nil))

	att, err := svc.AttachConversationFile(t.Context(), attachmentdom.AttachConversationFileInput{
		ConversationID: convID,
		FileName:       "notes.TXT",
		ContentType:    "text/plain; charset=utf-8",
		Data:           []byte("line one\r\nline two"),
		CreatedBy:      &author,
		ActorIsHuman:   true,
	})
	if err != nil {
		t.Fatalf("AttachConversationFile: %v", err)
	}
	if att.ConversationID != convID || att.CreatedBy == nil || *att.CreatedBy != author {
		t.Fatalf("attachment identity mismatch: %+v", att)
	}
	if att.ExtractStatus != attachmentdom.ExtractReady {
		t.Fatalf("ExtractStatus = %q, want %q", att.ExtractStatus, attachmentdom.ExtractReady)
	}
	// Line endings are normalised on the way in, so the prompt never carries a
	// stray CR.
	if att.ExtractText != "line one\nline two" {
		t.Fatalf("ExtractText = %q", att.ExtractText)
	}
	file := repo.files[att.FileID]
	if file == nil {
		t.Fatal("no files row was created")
	}
	// The key comes from the conversation plus a fresh UUID: never from the
	// user-controlled name.
	if !strings.HasPrefix(file.StorageKey, fmt.Sprintf("conversations/%s/", convID)) {
		t.Fatalf("StorageKey = %q, want the conversations/<id>/ prefix", file.StorageKey)
	}
	if !strings.HasSuffix(file.StorageKey, ".txt") {
		t.Fatalf("StorageKey = %q, want the lowercased extension kept", file.StorageKey)
	}
	if strings.Contains(file.StorageKey, "notes") {
		t.Fatalf("StorageKey = %q, must not carry the file name", file.StorageKey)
	}
	if file.FileName != "notes.TXT" || file.FileSize != int64(len("line one\r\nline two")) {
		t.Fatalf("file row = %+v", file)
	}
	if _, ok := store.objects[file.StorageKey]; !ok {
		t.Fatalf("object %q never reached the store", file.StorageKey)
	}
}

func TestAttachConversationFileKeepsUploadWhenExtractionFails(t *testing.T) {
	svc, repo, store := newUploadService(t)
	convID, author := uuid.New(), uuid.New()
	svc.WithExtractor(NewExtractor(nil, nil))

	// An empty HTML page has no text to extract. That is a status, not a
	// rejection: the user asked for these bytes to be kept.
	att, err := svc.AttachConversationFile(t.Context(), attachmentdom.AttachConversationFileInput{
		ConversationID: convID, FileName: "page.html", ContentType: "text/html",
		Data: []byte("<html><body></body></html>"), CreatedBy: &author, ActorIsHuman: true,
	})
	if err != nil {
		t.Fatalf("AttachConversationFile: %v", err)
	}
	if att.ExtractStatus != attachmentdom.ExtractFailed {
		t.Fatalf("ExtractStatus = %q, want %q", att.ExtractStatus, attachmentdom.ExtractFailed)
	}
	if len(repo.files) != 1 || len(store.objects) != 1 {
		t.Fatalf("the file must still be stored: files=%d objects=%d", len(repo.files), len(store.objects))
	}
}

func TestServicePolicyFallsBackToDefaults(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newUploadService(t)

	// No provider at all.
	plain := svc.policy(ctx)
	if plain.MaxFilesPerTurn != attachmentdom.DefaultMaxFilesPerTurn ||
		plain.MaxTurnBytes != attachmentdom.DefaultMaxTurnBytes ||
		plain.FileLimit() != attachmentdom.MaxAttachmentContentSize ||
		len(plain.BlockedExtensions) == 0 {
		t.Fatalf("unconfigured policy = %+v, want the domain defaults", plain)
	}

	// A provider that cannot be read: rejecting a file because the settings row
	// is unreachable would punish the user for an infrastructure problem.
	svc.WithUploadPolicy(&fakePolicy{err: errors.New("settings unavailable")})
	if got := svc.policy(ctx); got.MaxFilesPerTurn != attachmentdom.DefaultMaxFilesPerTurn {
		t.Fatalf("failing provider policy = %+v, want the domain defaults", got)
	}

	// A provider that answers with zeros: each field falls back on its own.
	svc.WithUploadPolicy(&fakePolicy{policy: attachmentdom.UploadPolicy{}})
	got := svc.policy(ctx)
	if got.MaxFilesPerTurn != attachmentdom.DefaultMaxFilesPerTurn || got.MaxTurnBytes != attachmentdom.DefaultMaxTurnBytes {
		t.Fatalf("zero-valued policy = %+v", got)
	}
	if got.AllowsExtension(".exe") {
		t.Fatal("an empty blacklist must be replaced by the default one")
	}
}

func TestDeleteConversationAttachmentIsAuthorOnly(t *testing.T) {
	convID, author, colleague := uuid.New(), uuid.New(), uuid.New()

	cases := []struct {
		name      string
		createdBy *uuid.UUID
		actor     uuid.UUID
		wantErr   error
	}{
		{name: "author", createdBy: &author, actor: author},
		{name: "someone else in the shared dialog", createdBy: &author, actor: colleague, wantErr: attachmentdom.ErrAttachmentNotAuthor},
		{name: "an agent's artifact", createdBy: nil, actor: author, wantErr: attachmentdom.ErrAttachmentNotAuthor},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, store := newUploadService(t)
			fileID := uuid.New()
			attachmentID := uuid.New()
			repo.files[fileID] = &attachmentdom.File{ID: fileID, StorageKey: "conversations/x/y", FileName: "a.txt"}
			repo.convAtts[attachmentID] = &attachmentdom.ConversationAttachment{
				ID: attachmentID, ConversationID: convID, FileID: fileID, CreatedBy: tc.createdBy,
			}
			store.objects["conversations/x/y"] = []byte("data")

			err := svc.DeleteConversationAttachment(t.Context(), convID, attachmentID, tc.actor)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			_, stillLinked := repo.convAtts[attachmentID]
			if tc.wantErr == nil && stillLinked {
				t.Fatal("the author's delete left the link behind")
			}
			if tc.wantErr != nil && !stillLinked {
				t.Fatal("a refused delete must not touch the conversation")
			}
		})
	}
}

func TestResolveTurnAttachments(t *testing.T) {
	convID := uuid.New()

	// attachmentFor wires a conversation's file with a given size and returns
	// its id, in list order.
	attachmentFor := func(size int64) (uuid.UUID, *attachmentdom.ConversationAttachment) {
		id := uuid.New()
		fileID := uuid.New()
		return id, &attachmentdom.ConversationAttachment{
			ID: id, ConversationID: convID, FileID: fileID,
			File: &attachmentdom.File{ID: fileID, FileSize: size},
		}
	}

	newSvc := func(t *testing.T, files ...*attachmentdom.ConversationAttachment) (*Service, *fakeRepo) {
		t.Helper()
		svc, repo, _ := newUploadService(t)
		svc.WithUploadPolicy(&fakePolicy{policy: attachmentdom.UploadPolicy{
			BlockedExtensions: []string{"exe"},
			MaxFileBytes:      1 << 20,
			MaxFilesPerTurn:   2,
			MaxTurnBytes:      1000,
		}})
		for _, f := range files {
			repo.convAtts[f.ID] = f
			repo.files[f.FileID] = f.File
		}
		return svc, repo
	}

	t.Run("no ids is not an error", func(t *testing.T) {
		svc, _ := newSvc(t)
		got, err := svc.ResolveTurnAttachments(t.Context(), convID, nil)
		if err != nil || got != nil {
			t.Fatalf("got = %+v, err = %v; want nil, nil", got, err)
		}
	})

	t.Run("caller order is preserved", func(t *testing.T) {
		first, fa := attachmentFor(10)
		second, sb := attachmentFor(20)
		// The repository hands the list back oldest-first; the message names them
		// the other way round, and the turn must see them as the user picked them.
		svc, _ := newSvc(t, fa, sb)
		got, err := svc.ResolveTurnAttachments(t.Context(), convID, []uuid.UUID{second, first})
		if err != nil {
			t.Fatalf("ResolveTurnAttachments: %v", err)
		}
		if len(got) != 2 || got[0].ID != second || got[1].ID != first {
			t.Fatalf("resolved = %+v, want [%v %v]", got, second, first)
		}
	})

	t.Run("repeats count once", func(t *testing.T) {
		id, row := attachmentFor(10)
		svc, _ := newSvc(t, row)
		// Named twice inside the count cap: the second naming adds nothing, so
		// the turn sees one file rather than being told it is over budget.
		got, err := svc.ResolveTurnAttachments(t.Context(), convID, []uuid.UUID{id, id})
		if err != nil {
			t.Fatalf("ResolveTurnAttachments: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("resolved %d attachments, want 1", len(got))
		}
	})

	t.Run("a file from another conversation", func(t *testing.T) {
		foreign, _ := attachmentFor(10)
		svc, _ := newSvc(t)
		_, err := svc.ResolveTurnAttachments(t.Context(), convID, []uuid.UUID{foreign})
		if !errors.Is(err, attachmentdom.ErrAttachmentNotFound) {
			t.Fatalf("err = %v, want ErrAttachmentNotFound", err)
		}
	})

	t.Run("per-turn count", func(t *testing.T) {
		a, ra := attachmentFor(1)
		b, rb := attachmentFor(1)
		c, rc := attachmentFor(1)
		svc, _ := newSvc(t, ra, rb, rc)
		_, err := svc.ResolveTurnAttachments(t.Context(), convID, []uuid.UUID{a, b, c})
		if !errors.Is(err, attachmentdom.ErrAttachmentQuotaExceeded) {
			t.Fatalf("err = %v, want ErrAttachmentQuotaExceeded", err)
		}
		if !strings.Contains(err.Error(), "2 files") {
			t.Fatalf("err = %v, want it to name the configured cap", err)
		}
	})

	t.Run("per-turn bytes", func(t *testing.T) {
		// Two files inside the count cap whose combined size is not: the cap is
		// checked as it accumulates, so the second one is what trips it.
		a, ra := attachmentFor(600)
		b, rb := attachmentFor(600)
		svc, _ := newSvc(t, ra, rb)
		_, err := svc.ResolveTurnAttachments(t.Context(), convID, []uuid.UUID{a, b})
		if !errors.Is(err, attachmentdom.ErrAttachmentQuotaExceeded) {
			t.Fatalf("err = %v, want ErrAttachmentQuotaExceeded", err)
		}
	})
}

func TestReadConversationAttachmentBoundsTheObject(t *testing.T) {
	convID, attachmentID, fileID := uuid.New(), uuid.New(), uuid.New()
	key := fmt.Sprintf("conversations/%s/%s.txt", convID, uuid.New())

	t.Run("happy path", func(t *testing.T) {
		svc, repo, store := newUploadService(t)
		repo.files[fileID] = &attachmentdom.File{ID: fileID, StorageKey: key, FileName: "notes.txt", ContentType: "text/plain"}
		repo.convAtts[attachmentID] = &attachmentdom.ConversationAttachment{ID: attachmentID, ConversationID: convID, FileID: fileID}
		store.objects[key] = []byte("hello")

		data, name, contentType, err := svc.ReadConversationAttachment(t.Context(), convID, attachmentID)
		if err != nil {
			t.Fatalf("ReadConversationAttachment: %v", err)
		}
		if string(data) != "hello" || name != "notes.txt" || contentType != "text/plain" {
			t.Fatalf("got %q %q %q", data, name, contentType)
		}
	})

	// This is the route the runner uses to fetch bytes, so an object that grew
	// past the inline ceiling must be refused rather than buffered.
	t.Run("oversized object", func(t *testing.T) {
		svc, repo, store := newUploadService(t)
		repo.files[fileID] = &attachmentdom.File{ID: fileID, StorageKey: key, FileName: "big.txt", ContentType: "text/plain"}
		repo.convAtts[attachmentID] = &attachmentdom.ConversationAttachment{ID: attachmentID, ConversationID: convID, FileID: fileID}
		store.objects[key] = make([]byte, attachmentdom.MaxAttachmentContentSize+1)

		if _, _, _, err := svc.ReadConversationAttachment(t.Context(), convID, attachmentID); !errors.Is(err, attachmentdom.ErrAttachmentContentTooLarge) {
			t.Fatalf("err = %v, want ErrAttachmentContentTooLarge", err)
		}
	})
}

func TestConversationAttachmentStorageExtNeverEscapesTheKey(t *testing.T) {
	cases := map[string]string{
		"report.pdf":         ".pdf",
		"ARCHIVE.TAR.GZ":     ".gz",
		"notes":              "",
		"a.txt":              ".txt",
		"weird.tar.bz2":      ".bz2",
		"trailing.":          "",
		"dotfile.bad!char":   "",
		"long.toolongext":    ".toolongext",
		"svg.<script>.html1": ".html1",
	}
	for name, want := range cases {
		if got := conversationAttachmentStorageExt(name); got != want {
			t.Errorf("conversationAttachmentStorageExt(%q) = %q, want %q", name, got, want)
		}
	}
	// Sixteen characters including the dot is the bound; anything longer is
	// dropped rather than truncated, so check both sides of it explicitly.
	if got := conversationAttachmentStorageExt("f." + strings.Repeat("a", 16)); got != "" {
		t.Errorf("a 17-character extension must be dropped, got %q", got)
	}
	if got := conversationAttachmentStorageExt("f." + strings.Repeat("a", 15)); got != "."+strings.Repeat("a", 15) {
		t.Errorf("a 16-character extension is inside the bound, got %q", got)
	}
}

// ---------------------------------------------------------------------------
// The direct path: a browser PUTs the bytes, the API only ever sees metadata
// ---------------------------------------------------------------------------

// The ceiling is the whole point of the second path, so what refuses a file is
// worth pinning harder than what accepts one. A rejected initiate must write no
// row at all: an orphan pending file has no cleanup owner until the daily
// sweeper notices it.
func TestInitiateConversationUploadRefusesBeforeStoringAnything(t *testing.T) {
	convID, author := uuid.New(), uuid.New()

	cases := []struct {
		name                  string
		policy                *attachmentdom.UploadPolicy
		size                  int64
		fileName, contentType string
		want                  error
	}{
		{
			// Switched off, the multipart ceiling is the only ceiling there is;
			// the error says so, because the composer offers "pick a smaller
			// file" off this code.
			name:     "direct path off", //
			policy:   &attachmentdom.UploadPolicy{BlockedExtensions: []string{"exe"}, MaxFileBytes: attachmentdom.MaxAttachmentContentSize},
			size:     30 << 20,
			fileName: "dump.csv", contentType: "text/csv",
			want: attachmentdom.ErrAttachmentTooLarge,
		},
		{
			name:     "over the configured ceiling",
			policy:   ptrPolicy(directPolicy()),
			size:     41 << 20,
			fileName: "dump.csv", contentType: "text/csv",
			want: attachmentdom.ErrAttachmentTooLarge,
		},
		{
			// A settings row claiming 1 GiB does not move the hard ceiling: it is
			// about what a sandbox should be handed, not about the form.
			name:     "configured ceiling above the hard one",
			policy:   ptrPolicy(attachmentdom.UploadPolicy{BlockedExtensions: []string{"exe"}, PresignedEnabled: true, PresignedMaxFileBytes: 1 << 30}),
			size:     attachmentdom.MaxPresignedFileBytes + 1,
			fileName: "dump.csv", contentType: "text/csv",
			want: attachmentdom.ErrAttachmentTooLarge,
		},
		{
			name:     "blocked extension",
			policy:   ptrPolicy(directPolicy()),
			size:     20 << 20,
			fileName: "installer.exe", contentType: "application/octet-stream",
			want: attachmentdom.ErrAttachmentTypeBlocked,
		},
		{
			name:     "no policy configured",
			size:     60 << 20,
			fileName: "dump.csv", contentType: "text/csv",
			want: attachmentdom.ErrAttachmentTooLarge,
		},
		{
			name:     "zero size",
			policy:   ptrPolicy(directPolicy()),
			size:     0,
			fileName: "dump.csv", contentType: "text/csv",
			want: attachmentdom.ErrFileSizeZero,
		},
		{
			name:     "no content type",
			policy:   ptrPolicy(directPolicy()),
			size:     1 << 20,
			fileName: "dump.csv",
			want:     attachmentdom.ErrContentTypeEmpty,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, store := newDirectUploadService(t)
			if tc.policy != nil {
				svc.WithUploadPolicy(&fakePolicy{policy: *tc.policy})
			}

			_, err := svc.InitiateConversationUpload(t.Context(), attachmentdom.InitiateConversationUploadInput{
				ConversationID: convID, FileName: tc.fileName, ContentType: tc.contentType,
				FileSize: tc.size, UploadedBy: author,
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if len(repo.files) != 0 || len(store.presigned) != 0 || len(repo.statuses) != 0 {
				t.Fatalf("a refused initiate wrote state: files=%d presigned=%d statuses=%v",
					len(repo.files), len(store.presigned), repo.statuses)
			}
		})
	}
}

// Without a policy provider the service must behave like the migration's
// defaults, which means the direct path is available: an deployment whose
// settings lookup fails cannot silently drop the only way to bring a big file
// into a dialog.
func TestInitiateConversationUploadWithoutPolicyUsesDefaults(t *testing.T) {
	svc, _, _ := newDirectUploadService(t)
	convID, author := uuid.New(), uuid.New()

	session, err := svc.InitiateConversationUpload(t.Context(), attachmentdom.InitiateConversationUploadInput{
		ConversationID: convID, FileName: "data.csv", ContentType: "text/csv",
		FileSize: 20 << 20, UploadedBy: author,
	})
	if err != nil {
		t.Fatalf("InitiateConversationUpload: %v", err)
	}
	if !session.IsMultipart {
		t.Fatal("20 MiB must arrive as a multipart session")
	}
}

func TestInitiateConversationUploadSinglePart(t *testing.T) {
	svc, repo, store := newDirectUploadService(t)
	svc.WithUploadPolicy(&fakePolicy{policy: directPolicy()})
	convID, author := uuid.New(), uuid.New()

	session, err := svc.InitiateConversationUpload(t.Context(), attachmentdom.InitiateConversationUploadInput{
		ConversationID: convID, FileName: "notes.txt", ContentType: "text/plain",
		FileSize: 1 << 20, UploadedBy: author,
	})
	if err != nil {
		t.Fatalf("InitiateConversationUpload: %v", err)
	}
	if session.IsMultipart || session.Multipart != nil {
		t.Fatalf("a small file must get one PUT, got %+v", session)
	}
	if !strings.HasPrefix(session.UploadURL, "https://store.example/put/conversations/") {
		t.Fatalf("UploadURL = %q", session.UploadURL)
	}
	// The URL is signed for exactly the key the row registered, or the browser
	// would write bytes the API then cannot read back.
	if len(store.presigned) != 1 || store.presigned[0] != repo.files[session.FileID].StorageKey {
		t.Fatalf("signed keys = %v", store.presigned)
	}

	file := repo.files[session.FileID]
	if file == nil {
		t.Fatal("no files row was registered")
	}
	// Pending, not uploaded: until complete-upload runs, the object is not part
	// of the dialog and must not show up in the thread.
	if file.UploadStatus != attachmentdom.UploadStatusPending {
		t.Fatalf("UploadStatus = %q, want pending", file.UploadStatus)
	}
	if file.MultipartUploadID != nil {
		t.Fatalf("a single-part session must not leave an upload id behind: %v", *file.MultipartUploadID)
	}
	if file.UploadedBy == nil || *file.UploadedBy != author {
		t.Fatalf("UploadedBy = %v, want the uploading account", file.UploadedBy)
	}
	// The key shape is what every later check reads: the conversation prefix is
	// how complete knows the file was opened for this dialog, and how the
	// attach-to-task check recognises a conversation file.
	wantPrefix := "conversations/" + convID.String() + "/"
	if !strings.HasPrefix(file.StorageKey, wantPrefix) || !strings.HasSuffix(file.StorageKey, ".txt") {
		t.Fatalf("StorageKey = %q, want %s<uuid>.txt", file.StorageKey, wantPrefix)
	}
	if file.FileSize != 1<<20 || file.Bucket != "attachments" {
		t.Fatalf("row metadata = %+v", file)
	}
}

func TestInitiateConversationUploadMultipart(t *testing.T) {
	svc, repo, store := newDirectUploadService(t)
	svc.WithUploadPolicy(&fakePolicy{policy: directPolicy()})
	convID := uuid.New()

	session, err := svc.InitiateConversationUpload(t.Context(), attachmentdom.InitiateConversationUploadInput{
		ConversationID: convID, FileName: "dataset.parquet", ContentType: "application/octet-stream",
		FileSize: 20 << 20, UploadedBy: uuid.New(),
	})
	if err != nil {
		t.Fatalf("InitiateConversationUpload: %v", err)
	}
	if !session.IsMultipart || session.Multipart == nil {
		t.Fatalf("expected a multipart session, got %+v", session)
	}
	// 5 MiB parts, so 20 MiB is four of them — the number the composer's
	// progress chip counts against.
	if len(session.Multipart.Parts) != 4 {
		t.Fatalf("parts = %d, want 4", len(session.Multipart.Parts))
	}
	if store.partSize != storage.DefaultPartSize {
		t.Fatalf("part size = %d, want %d", store.partSize, storage.DefaultPartSize)
	}
	file := repo.files[session.FileID]
	// The upload id has to survive on the row: it is the only thing that lets
	// complete reject a session that belongs to somebody else.
	if file.MultipartUploadID == nil || *file.MultipartUploadID != session.Multipart.UploadID {
		t.Fatalf("MultipartUploadID = %v, want %q", file.MultipartUploadID, session.Multipart.UploadID)
	}
	if file.UploadStatus != attachmentdom.UploadStatusPending {
		t.Fatalf("UploadStatus = %q, want pending", file.UploadStatus)
	}
}

// A direct upload that dies halfway must not leave a row pointing at an object
// nobody can finish: the browser has no session, and the file would sit pending
// forever.
func TestInitiateConversationUploadRollsBackOnStorageFailure(t *testing.T) {
	convID := uuid.New()

	t.Run("presign fails", func(t *testing.T) {
		svc, repo, store := newDirectUploadService(t)
		svc.WithUploadPolicy(&fakePolicy{policy: directPolicy()})
		store.presignErr = errors.New("s3 is unreachable")
		_, err := svc.InitiateConversationUpload(t.Context(), attachmentdom.InitiateConversationUploadInput{
			ConversationID: convID, FileName: "notes.txt", ContentType: "text/plain",
			FileSize: 1 << 20, UploadedBy: uuid.New(),
		})
		if err == nil {
			t.Fatal("a presign failure must reach the caller")
		}
		if len(repo.files) != 0 {
			t.Fatalf("the pending row survived: %d rows", len(repo.files))
		}
	})

	t.Run("multipart initiate fails", func(t *testing.T) {
		svc, repo, store := newDirectUploadService(t)
		svc.WithUploadPolicy(&fakePolicy{policy: directPolicy()})
		store.multipartErr = errors.New("s3 is unreachable")
		_, err := svc.InitiateConversationUpload(t.Context(), attachmentdom.InitiateConversationUploadInput{
			ConversationID: convID, FileName: "data.bin", ContentType: "application/octet-stream",
			FileSize: 20 << 20, UploadedBy: uuid.New(),
		})
		if err == nil {
			t.Fatal("expected the multipart failure to surface")
		}
		if len(repo.files) != 0 {
			t.Fatalf("the pending row survived: %d rows", len(repo.files))
		}
	})

	t.Run("the upload id cannot be saved", func(t *testing.T) {
		svc, repo, store := newDirectUploadService(t)
		svc.WithUploadPolicy(&fakePolicy{policy: directPolicy()})
		repo.updateErr = errors.New("db down")

		_, err := svc.InitiateConversationUpload(t.Context(), attachmentdom.InitiateConversationUploadInput{
			ConversationID: convID, FileName: "data.bin", ContentType: "application/octet-stream",
			FileSize: 20 << 20, UploadedBy: uuid.New(),
		})
		if err == nil {
			t.Fatal("expected the write failure to surface")
		}
		if len(store.aborted) != 1 {
			t.Fatalf("the open multipart session was not aborted: %v", store.aborted)
		}
		if len(repo.files) != 0 {
			t.Fatalf("the pending row survived: %d rows", len(repo.files))
		}
	})
}

// seedPendingFile registers a file the way initiate does, so the completion
// tests start from a real row rather than a hand-built one.
func seedPendingFile(t *testing.T, repo *uploadRepo, convID, author uuid.UUID, fileName string, size int64, uploadID *string) uuid.UUID {
	t.Helper()
	fileID := uuid.New()
	key := fmt.Sprintf("conversations/%s/%s%s", convID, fileID, conversationAttachmentStorageExt(fileName))
	repo.files[fileID] = &attachmentdom.File{
		ID: fileID, StorageKey: key, Bucket: "attachments", FileName: fileName,
		ContentType: "text/plain", FileSize: size, UploadStatus: attachmentdom.UploadStatusPending,
		UploadedBy: &author, MultipartUploadID: uploadID,
	}
	return fileID
}

// Everything CompleteConversationUpload refuses, it must refuse without
// touching the object store or the dialog: the caller of this endpoint is a
// browser that may be wrong about anything it sends back.
func TestCompleteConversationUploadRefusesForeignAndFinishedSessions(t *testing.T) {
	convID, otherConv, author, stranger := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	uploadID := "upload-1"

	cases := []struct {
		name string
		seed func(t *testing.T, repo *uploadRepo, store *uploadStore) uuid.UUID
		in   func(fileID uuid.UUID) attachmentdom.CompleteConversationUploadInput
		want error
	}{
		{
			name: "already completed",
			seed: func(_ *testing.T, repo *uploadRepo, _ *uploadStore) uuid.UUID {
				id := seedPendingFile(t, repo, convID, author, "notes.txt", 1<<20, nil)
				repo.files[id].UploadStatus = attachmentdom.UploadStatusUploaded
				return id
			},
			in: func(id uuid.UUID) attachmentdom.CompleteConversationUploadInput {
				return attachmentdom.CompleteConversationUploadInput{ConversationID: convID, FileID: id, CreatedBy: author}
			},
			want: attachmentdom.ErrUploadNotPending,
		},
		{
			name: "somebody else's session",
			seed: func(_ *testing.T, repo *uploadRepo, _ *uploadStore) uuid.UUID {
				return seedPendingFile(t, repo, convID, author, "notes.txt", 1<<20, nil)
			},
			in: func(id uuid.UUID) attachmentdom.CompleteConversationUploadInput {
				return attachmentdom.CompleteConversationUploadInput{ConversationID: convID, FileID: id, CreatedBy: stranger}
			},
			want: attachmentdom.ErrAttachmentNotAuthor,
		},
		{
			// Handing a colleague's file id to your own dialog would relink their
			// bytes into yours and credit you as the author.
			name: "file from another conversation",
			seed: func(_ *testing.T, repo *uploadRepo, _ *uploadStore) uuid.UUID {
				return seedPendingFile(t, repo, otherConv, author, "notes.txt", 1<<20, nil)
			},
			in: func(id uuid.UUID) attachmentdom.CompleteConversationUploadInput {
				return attachmentdom.CompleteConversationUploadInput{ConversationID: convID, FileID: id, CreatedBy: author}
			},
			want: attachmentdom.ErrAttachmentNotFound,
		},
		{
			name: "multipart session without an upload id",
			seed: func(_ *testing.T, repo *uploadRepo, _ *uploadStore) uuid.UUID {
				return seedPendingFile(t, repo, convID, author, "big.txt", 20<<20, &uploadID)
			},
			in: func(id uuid.UUID) attachmentdom.CompleteConversationUploadInput {
				return attachmentdom.CompleteConversationUploadInput{ConversationID: convID, FileID: id, CreatedBy: author}
			},
			want: attachmentdom.ErrMultipartUploadIDRequired,
		},
		{
			name: "single-part session given an upload id",
			seed: func(_ *testing.T, repo *uploadRepo, _ *uploadStore) uuid.UUID {
				return seedPendingFile(t, repo, convID, author, "notes.txt", 1<<20, nil)
			},
			in: func(id uuid.UUID) attachmentdom.CompleteConversationUploadInput {
				return attachmentdom.CompleteConversationUploadInput{ConversationID: convID, FileID: id, CreatedBy: author, UploadID: strPtr("upload-1")}
			},
			want: attachmentdom.ErrNotMultipartUpload,
		},
		{
			name: "upload id does not match",
			seed: func(_ *testing.T, repo *uploadRepo, _ *uploadStore) uuid.UUID {
				return seedPendingFile(t, repo, convID, author, "big.txt", 20<<20, &uploadID)
			},
			in: func(id uuid.UUID) attachmentdom.CompleteConversationUploadInput {
				return attachmentdom.CompleteConversationUploadInput{ConversationID: convID, FileID: id, CreatedBy: author, UploadID: strPtr("other-id"), Parts: []attachmentdom.CompletedPart{{PartNumber: 1, ETag: `"e"`}}}
			},
			want: attachmentdom.ErrUploadIDMismatch,
		},
		{
			name: "no parts",
			seed: func(_ *testing.T, repo *uploadRepo, _ *uploadStore) uuid.UUID {
				return seedPendingFile(t, repo, convID, author, "big.txt", 20<<20, &uploadID)
			},
			in: func(id uuid.UUID) attachmentdom.CompleteConversationUploadInput {
				return attachmentdom.CompleteConversationUploadInput{ConversationID: convID, FileID: id, CreatedBy: author, UploadID: &uploadID}
			},
			want: attachmentdom.ErrMultipartPartsEmpty,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, repo, store := newDirectUploadService(t)
			fileID := tc.seed(t, repo, store)
			// Whatever state the seed left the row in is the state a refusal has
			// to preserve — including the already-completed case, where it is not
			// pending to begin with.
			statusBefore := repo.files[fileID].UploadStatus

			got, err := svc.CompleteConversationUpload(t.Context(), tc.in(fileID))
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got != nil {
				t.Fatalf("got %+v, want nil", got)
			}
			if len(repo.convAtts) != 0 {
				t.Fatalf("a refused completion linked a file: %d attachments", len(repo.convAtts))
			}
			if repo.files[fileID].UploadStatus != statusBefore {
				t.Fatalf("a refused completion flipped the status to %q", repo.files[fileID].UploadStatus)
			}
			if store.completedID != "" {
				t.Fatalf("a refused completion closed the object: %q", store.completedID)
			}
		})
	}
}

func TestCompleteConversationUploadLinksTheFileAndExtractsText(t *testing.T) {
	convID, author := uuid.New(), uuid.New()

	t.Run("single part", func(t *testing.T) {
		svc, repo, store := newDirectUploadService(t)
		svc.WithExtractor(NewExtractor(nil, nil))
		fileID := seedPendingFile(t, repo, convID, author, "notes.txt", 1<<20, nil)
		key := repo.files[fileID].StorageKey
		store.objects[key] = []byte("line one\r\nline two")

		a, err := svc.CompleteConversationUpload(t.Context(), attachmentdom.CompleteConversationUploadInput{
			ConversationID: convID, FileID: fileID, CreatedBy: author,
		})
		if err != nil {
			t.Fatalf("CompleteConversationUpload: %v", err)
		}
		if a.ConversationID != convID || a.FileID != fileID || a.CreatedBy == nil || *a.CreatedBy != author {
			t.Fatalf("attachment identity mismatch: %+v", a)
		}
		// The text is read back out of the store, because this path never held
		// the bytes: without it a turn with no sandbox would be blind to the file.
		if a.ExtractStatus != attachmentdom.ExtractReady || a.ExtractText != "line one\nline two" {
			t.Fatalf("extract = %q %q", a.ExtractStatus, a.ExtractText)
		}
		if repo.files[fileID].UploadStatus != attachmentdom.UploadStatusUploaded {
			t.Fatalf("UploadStatus = %q, want uploaded", repo.files[fileID].UploadStatus)
		}
		if a.File == nil || a.File.FileName != "notes.txt" {
			t.Fatalf("the caller must not need a second read for the metadata: %+v", a.File)
		}
		if len(repo.convAtts) != 1 {
			t.Fatalf("attachments = %d, want 1", len(repo.convAtts))
		}
		if store.completedID != "" {
			t.Fatal("a single-part completion must not call the multipart verb")
		}
	})

	t.Run("multipart", func(t *testing.T) {
		svc, repo, store := newDirectUploadService(t)
		svc.WithExtractor(NewExtractor(nil, nil))
		uploadID := "upload-9"
		fileID := seedPendingFile(t, repo, convID, author, "part1.txt", 20<<20, &uploadID)
		store.objects[repo.files[fileID].StorageKey] = []byte("tail")

		a, err := svc.CompleteConversationUpload(t.Context(), attachmentdom.CompleteConversationUploadInput{
			ConversationID: convID, FileID: fileID, CreatedBy: author, UploadID: &uploadID,
			Parts: []attachmentdom.CompletedPart{{PartNumber: 2, ETag: `"b"`}, {PartNumber: 1, ETag: `"a"`}},
		})
		if err != nil {
			t.Fatalf("CompleteConversationUpload: %v", err)
		}
		if a == nil {
			t.Fatal("nil attachment")
		}
		// The parts travel through untouched, including their order: S3 sorts
		// them, and re-ordering here would only hide a client bug.
		if store.completedID != uploadID || len(store.completed) != 2 || store.completed[0].PartNumber != 2 {
			t.Fatalf("completed = %q %+v", store.completedID, store.completed)
		}
		if repo.files[fileID].UploadStatus != attachmentdom.UploadStatusUploaded {
			t.Fatal("the row was not flipped to uploaded")
		}
	})
}

// Past the inline-read ceiling the object is not read at all: a 50 MiB file
// would otherwise be pulled into memory on every completion, and the thread's
// card is a fine answer for a file the sandbox can open instead.
func TestCompleteConversationUploadSkipsExtractionPastTheInlineCeiling(t *testing.T) {
	svc, repo, store := newDirectUploadService(t)
	svc.WithExtractor(NewExtractor(nil, nil))
	convID, author := uuid.New(), uuid.New()
	fileID := seedPendingFile(t, repo, convID, author, "huge.txt", attachmentdom.MaxAttachmentContentSize+1, nil)

	a, err := svc.CompleteConversationUpload(t.Context(), attachmentdom.CompleteConversationUploadInput{
		ConversationID: convID, FileID: fileID, CreatedBy: author,
	})
	if err != nil {
		t.Fatalf("CompleteConversationUpload: %v", err)
	}
	if a.ExtractStatus != attachmentdom.ExtractTooLarge || a.ExtractText != "" {
		t.Fatalf("extract = %q %q, want too_large with no text", a.ExtractStatus, a.ExtractText)
	}
	// The file is still usable: it downloads and lands in the sandbox.
	if a.File == nil || a.File.FileSize != attachmentdom.MaxAttachmentContentSize+1 {
		t.Fatalf("the file must still be linked: %+v", a.File)
	}
	if repo.files[fileID].UploadStatus != attachmentdom.UploadStatusUploaded {
		t.Fatal("an unextractable file must still be marked uploaded")
	}
	if store.objects == nil {
		t.Fatal("the store handle was replaced")
	}
}

// A completed object whose text cannot be read is a status, not a rejected
// completion: the bytes are already in the store and the user must not be told
// the upload failed.
func TestCompleteConversationUploadReportsExtractionFailureAsStatus(t *testing.T) {
	svc, repo, _ := newDirectUploadService(t)
	convID, author := uuid.New(), uuid.New()
	fileID := seedPendingFile(t, repo, convID, author, "scan.pdf", 2<<20, nil)
	// No extractor wired at all: DOC_WORKER_URL and the vision client are both
	// optional in a real deployment.
	a, err := svc.CompleteConversationUpload(t.Context(), attachmentdom.CompleteConversationUploadInput{
		ConversationID: convID, FileID: fileID, CreatedBy: author,
	})
	if err != nil {
		t.Fatalf("an unconfigured extractor must not fail the upload: %v", err)
	}
	if a.ExtractStatus != attachmentdom.ExtractNone {
		t.Fatalf("ExtractStatus = %q, want none", a.ExtractStatus)
	}
	if repo.files[fileID].UploadStatus != attachmentdom.UploadStatusUploaded {
		t.Fatal("the file must be uploaded regardless")
	}
}
