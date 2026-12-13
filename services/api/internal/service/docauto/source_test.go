package docauto

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	platformdocauto "github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
)

// The parse block's two source-of-truth questions live here: which of the task's
// files it reads, and how it turns that file into text. Both were wrong in a way
// production showed — a Word file was invisible, and of several readable files the
// oldest won — so the tests pin the behaviour rather than the implementation.

// fakeFiles is the attachment service as readScan sees it: a task's attachments
// ordered oldest first, paged behind the same opaque cursor the repository uses.
type fakeFiles struct {
	attachments []*attachmentdom.TaskAttachment // oldest first, as the repository returns them
	types       map[uuid.UUID]string
	contents    map[uuid.UUID]string
	listCalls   int
	listLimit   int
	contentErr  error
	contentCall []uuid.UUID
}

func (f *fakeFiles) ListTaskAttachments(_ context.Context, _, _ uuid.UUID, cursorAfter *string, limit int) ([]*attachmentdom.TaskAttachment, bool, int, error) {
	f.listCalls++
	if f.listLimit == 0 {
		f.listLimit = limit
	}
	if f.listLimit != limit {
		return nil, false, 0, errors.New("fakeFiles: unexpected page size")
	}
	start := 0
	if cursorAfter != nil {
		_, id, err := attachmentdom.DecodeCursor(*cursorAfter)
		if err != nil {
			return nil, false, 0, err
		}
		for i, a := range f.attachments {
			if a.ID == id {
				start = i + 1
				break
			}
		}
	}
	if start >= len(f.attachments) {
		return nil, false, len(f.attachments), nil
	}
	end := start + limit
	if end > len(f.attachments) {
		end = len(f.attachments)
	}
	return f.attachments[start:end], end < len(f.attachments), len(f.attachments), nil
}

func (f *fakeFiles) GetAttachmentContent(_ context.Context, _, _, attachmentID uuid.UUID) ([]byte, string, error) {
	f.contentCall = append(f.contentCall, attachmentID)
	if f.contentErr != nil {
		return nil, "", f.contentErr
	}
	return []byte(f.contents[attachmentID]), f.types[attachmentID], nil
}

func (f *fakeFiles) CreateDocautoArtifact(context.Context, uuid.UUID, string, string, []byte) (*attachmentdom.File, error) {
	return nil, errors.New("not used")
}

func (f *fakeFiles) AttachDocautoArtifact(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string, string, []byte) (*attachmentdom.TaskAttachment, error) {
	return nil, errors.New("not used")
}

func (f *fakeFiles) OpenDocautoArtifact(context.Context, uuid.UUID) (io.ReadCloser, int64, error) {
	return nil, 0, errors.New("not used")
}

// attachment builds one row of that list: the file name is what the filters read,
// the timestamp is what the ordering — and therefore the choice — rests on.
func attachment(name, contentType string, age time.Duration) *attachmentdom.TaskAttachment {
	return &attachmentdom.TaskAttachment{
		ID:        uuid.New(),
		FileID:    uuid.New(),
		CreatedAt: time.Now().Add(-age),
		File:      &attachmentdom.File{ID: uuid.New(), FileName: name, ContentType: contentType},
	}
}

func (f *fakeFiles) with(a *attachmentdom.TaskAttachment, body, contentType string) *attachmentdom.TaskAttachment {
	if f.contents == nil {
		f.contents = map[uuid.UUID]string{}
		f.types = map[uuid.UUID]string{}
	}
	f.contents[a.ID] = body
	f.types[a.ID] = contentType
	f.attachments = append(f.attachments, a)
	return a
}

// fakeDigital stands in for the upload text extractor.
type fakeDigital struct {
	readable map[string]bool
	text     string
	status   attachmentdom.ExtractStatus
	calls    int
	names    []string
}

func (f *fakeDigital) Digital(fileName, _ string) bool { return f.readable[fileName] }

func (f *fakeDigital) Extract(_ context.Context, fileName, _ string, _ []byte) (string, attachmentdom.ExtractStatus) {
	f.calls++
	f.names = append(f.names, fileName)
	return f.text, f.status
}

func TestReadScanPicksTheNewestReadableFile(t *testing.T) {
	files := &fakeFiles{}
	files.with(attachment("first.pdf", "application/pdf", 3*time.Hour), "oldest scan", "application/pdf")
	files.with(attachment("second.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", 2*time.Hour), "contract", "")
	files.with(attachment("third.txt", "text/plain", time.Hour), "newest notes", "text/plain")

	s := &Service{
		files:   files,
		digital: &fakeDigital{readable: map[string]bool{"second.docx": true, "third.txt": true}},
	}
	src, data, err := s.readScan(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("readScan: %v", err)
	}
	if src.FileName != "third.txt" {
		t.Fatalf("file = %q, want the newest readable attachment", src.FileName)
	}
	if string(data) != "newest notes" {
		t.Fatalf("data = %q", data)
	}
	// The list answers oldest first, so the walk has to reach the end of it: the
	// newest file is the last row, not the first one that matches.
	if len(files.contentCall) != 1 || files.contentCall[0] != src.ID {
		t.Fatalf("content reads = %v, want only the winning attachment", files.contentCall)
	}
}

func TestReadScanPagesUntilTheNewestFile(t *testing.T) {
	// The defect this guards: a task with more attachments than one page used to be
	// judged by its oldest 50, so a freshly uploaded scan never entered the running.
	files := &fakeFiles{}
	for i := 0; i < scanAttachmentPage; i++ {
		files.with(attachment("old.png", "image/png", time.Duration(scanAttachmentPage-i)*time.Minute), "old photo", "image/png")
	}
	fresh := files.with(attachment("fresh.pdf", "application/pdf", time.Second), "the newest scan", "application/pdf")

	s := &Service{files: files}
	src, data, err := s.readScan(context.Background(), uuid.New(), uuid.New())
	if err != nil {
		t.Fatalf("readScan: %v", err)
	}
	if src.ID != fresh.ID {
		t.Fatal("the attachment on the second page was not reached")
	}
	if string(data) != "the newest scan" {
		t.Fatalf("data = %q", data)
	}
	if files.listCalls != 2 {
		t.Fatalf("list calls = %d, want the walk to page once past the first 50", files.listCalls)
	}
}

func TestReadScanOfOnlyUnreadableFilesNamesTheFormats(t *testing.T) {
	files := &fakeFiles{}
	files.with(attachment("backup.zip", "application/zip", time.Hour), "PK", "application/zip")

	s := &Service{files: files}
	_, _, err := s.readScan(context.Background(), uuid.New(), uuid.New())
	if !errors.Is(err, docautodom.ErrNoSourceFile) {
		t.Fatalf("err = %v, want ErrNoSourceFile", err)
	}
	// The person who hit this had a file on the task and was told there was none.
	if !strings.Contains(err.Error(), ".docx") {
		t.Fatalf("err = %q, want it to name the formats the block can read", err)
	}
}

func TestReadScanWithoutFilesKeepsThePlainError(t *testing.T) {
	s := &Service{files: &fakeFiles{}}
	_, _, err := s.readScan(context.Background(), uuid.New(), uuid.New())
	if !errors.Is(err, docautodom.ErrNoSourceFile) {
		t.Fatalf("err = %v, want ErrNoSourceFile", err)
	}
	if strings.Contains(err.Error(), ".docx") {
		t.Fatalf("err = %q, want the plain error when the task carries nothing", err)
	}
}

func TestReadableSourceWithoutDigital(t *testing.T) {
	s := &Service{}
	if !s.readableSource("application/pdf", "scan.pdf") {
		t.Fatal("a PDF is readable through the OCR tiers")
	}
	if s.readableSource("application/vnd.openxmlformats-officedocument.wordprocessingml.document", "a.docx") {
		t.Fatal("without the extractor a Word file is still not something the block can read")
	}
}

func TestRecogniseSourceReadsDigitalTextWithoutAnEngine(t *testing.T) {
	worker := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "should not be asked"}}
	ocr := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "should not be asked"}}
	digital := &fakeDigital{
		readable: map[string]bool{"contract.docx": true},
		text:     "Исполнитель: ООО Ромашка",
		status:   attachmentdom.ExtractReady,
	}
	s := &Service{worker: worker, ocr: ocr, digital: digital}

	res, _, err := readSource(s, context.Background(), &attachmentFile{
		FileName:    "contract.docx",
		ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	}, []byte("PK"))
	if err != nil {
		t.Fatalf("recogniseSource: %v", err)
	}
	if res.Text != "Исполнитель: ООО Ромашка" {
		t.Fatalf("text = %q", res.Text)
	}
	if worker.calls != 0 || ocr.calls != 0 {
		t.Fatalf("engine calls = %d/%d, want a file that carries its own text to reach no endpoint", worker.calls, ocr.calls)
	}
	if digital.calls != 1 {
		t.Fatalf("extractor calls = %d", digital.calls)
	}
}

func TestRecogniseSourceKeepsTheTierOrderForScans(t *testing.T) {
	worker := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "worker text", Pages: 1}}
	digital := &fakeDigital{readable: map[string]bool{}, text: "wrong path"}
	s := &Service{worker: worker, digital: digital}

	res, _, err := readSource(s, context.Background(), &attachmentFile{
		FileName:    "scan.pdf",
		ContentType: "application/pdf",
	}, []byte("%PDF"))
	if err != nil {
		t.Fatalf("recogniseSource: %v", err)
	}
	if res.Text != "worker text" {
		t.Fatalf("text = %q, want the cheap OCR tier to answer for a PDF", res.Text)
	}
	if digital.calls != 0 {
		t.Fatal("the digital branch must not claim a file it does not decode")
	}
}

func TestRecogniseSourceReportsAnEmptyDigitalFile(t *testing.T) {
	worker := &fakeRecognizer{configured: true, result: platformdocauto.OCRResult{Text: "invented"}}
	digital := &fakeDigital{
		readable: map[string]bool{"empty.docx": true},
		status:   attachmentdom.ExtractFailed,
	}
	s := &Service{worker: worker, digital: digital}

	_, _, err := readSource(s, context.Background(), &attachmentFile{
		FileName:    "empty.docx",
		ContentType: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	}, []byte("PK"))
	if !errors.Is(err, docautodom.ErrProviderFailed) {
		t.Fatalf("err = %v, want ErrProviderFailed", err)
	}
	if !strings.Contains(err.Error(), "empty.docx") || !strings.Contains(err.Error(), string(attachmentdom.ExtractFailed)) {
		t.Fatalf("err = %q, want the file name and the extraction status", err)
	}
	if worker.calls != 0 {
		t.Fatal("a file with no text should not be sent to an engine that cannot read it")
	}
}
