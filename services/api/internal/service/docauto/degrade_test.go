package docauto

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
)

// A missing provider is two different problems, and production showed it: the
// extraction model being absent still leaves a usable answer (every field the
// masks and patterns resolved), while a scan nobody can open leaves nothing. The
// first degrades and says so, the second fails and says what to switch on.

const docxType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

// fakeParseRepo is the repository as the parse pipeline sees it. CreateDocument
// deliberately mirrors the real one's habit of replacing the struct with the
// stored row — the trap that makes attaching the run's warnings after the write
// necessary rather than obvious.
type fakeParseRepo struct {
	docautodom.Repository // the methods this path must never reach

	form      *docautodom.Form
	version   *docautodom.FormVersion
	createdID uuid.UUID
	// received is the document as the pipeline handed it over, kept because this fake
	// stores fewer columns than the real repository does: source_text is a column there
	// and a reviewed document is read against it, so a test of the recognition step has
	// to ask the snapshot rather than the row that comes back.
	received docautodom.Document
}

func (f *fakeParseRepo) GetForm(context.Context, uuid.UUID, uuid.UUID) (*docautodom.Form, error) {
	return f.form, nil
}

func (f *fakeParseRepo) LatestVersion(context.Context, uuid.UUID) (*docautodom.FormVersion, error) {
	return f.version, nil
}

func (f *fakeParseRepo) CreateDocument(_ context.Context, doc *docautodom.Document) error {
	f.createdID = uuid.New()
	f.received = *doc
	// The row has no warnings column, so nothing comes back with it.
	stored := &docautodom.Document{
		ID:         f.createdID,
		Values:     doc.Values,
		Confidence: doc.Confidence,
		Issues:     doc.Issues,
		Status:     doc.Status,
	}
	*doc = *stored
	return nil
}

// parseService builds the shortest honest pipeline: a Word file on the task, read
// locally, against a form whose one field needs a model.
func parseService(text string) (*Service, *fakeParseRepo, uuid.UUID) {
	formID := uuid.New()
	repo := &fakeParseRepo{
		form:    &docautodom.Form{ID: formID, OutputFormat: docautodom.FormatDOCX},
		version: &docautodom.FormVersion{Fields: []docautodom.Field{{Key: "plate", Mask: plate}, {Key: "driver"}}},
	}
	files := &fakeFiles{}
	files.with(attachment("contract.docx", docxType, time.Minute), text, docxType)
	s := &Service{
		repo:  repo,
		files: files,
		digital: &fakeDigital{
			readable: map[string]bool{"contract.docx": true},
			text:     text,
			status:   attachmentdom.ExtractReady,
		},
	}
	return s, repo, formID
}

func TestParseWithoutAModelDegradesInsteadOfFailing(t *testing.T) {
	// The production case: a docx read fine, the masks found the plate, and the
	// whole automation died on "provider is not configured" because the driver
	// name needed a model that this instance does not have.
	s, repo, formID := parseService("Автомобиль А111АА777, водитель Петров И.И.")

	doc, err := s.ParseTaskDocument(context.Background(), docautodom.ParseInput{
		ProjectID: uuid.New(),
		FormID:    formID,
		TaskID:    uuid.New(),
	})
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v, want a degraded success", err)
	}
	if doc.Values["plate"] != "А 111 АА 777" {
		t.Fatalf("plate = %q, want the deterministic hit to survive", doc.Values["plate"])
	}
	if doc.Values["driver"] != "" || doc.Confidence["driver"] != -1 {
		t.Fatalf("driver = %q/%v, want blank and explicitly unknown", doc.Values["driver"], doc.Confidence["driver"])
	}
	if len(doc.Warnings) != 1 || doc.Warnings[0].Code != docautodom.WarnExtractionProviderMissing {
		t.Fatalf("warnings = %+v, want one extraction_provider_missing", doc.Warnings)
	}
	if doc.Warnings[0].Message == "" {
		t.Fatal("a warning a human cannot read is a warning nobody reads")
	}
	// Nothing about the document says "needs a human": the gap is about the
	// pipeline, so it must not manufacture a review out of nothing.
	if len(doc.Issues) != 0 {
		t.Fatalf("issues = %+v, want a degradation to stay out of the findings", doc.Issues)
	}
	if repo.createdID != doc.ID {
		t.Fatal("the document the caller got is not the stored row")
	}
}

func TestParseRulesStrategyLeavesNoWarning(t *testing.T) {
	// The author asked for rules only, so getting rules only is not a degradation.
	s, _, formID := parseService("Автомобиль А111АА777, водитель Петров И.И.")

	doc, err := s.ParseTaskDocument(context.Background(), docautodom.ParseInput{
		ProjectID: uuid.New(),
		FormID:    formID,
		TaskID:    uuid.New(),
		Strategy:  docautodom.StrategyRules,
	})
	if err != nil {
		t.Fatalf("ParseTaskDocument: %v", err)
	}
	if len(doc.Warnings) != 0 {
		t.Fatalf("warnings = %+v, want none for a strategy that never wanted a model", doc.Warnings)
	}
}

func TestParseModelStrategyWithoutAModelFailsLoudly(t *testing.T) {
	// An explicit choice is honoured or refused, never quietly downgraded: a node
	// set to "model" that silently ran on rules would report filled fields it
	// never filled.
	s, _, formID := parseService("Автомобиль А111АА777.")

	_, err := s.ParseTaskDocument(context.Background(), docautodom.ParseInput{
		ProjectID: uuid.New(),
		FormID:    formID,
		TaskID:    uuid.New(),
		Strategy:  docautodom.StrategyLLM,
	})
	if !errors.Is(err, docautodom.ErrProviderNotConfigured) {
		t.Fatalf("err = %v, want ErrProviderNotConfigured", err)
	}
	if !strings.Contains(err.Error(), "Settings") {
		t.Fatalf("err = %q, want it to point at where the provider is configured", err)
	}
}

func TestScanWithNoReadingTierNamesWhatToTurnOn(t *testing.T) {
	// A scan really cannot be degraded into existence. What was wrong was the
	// message: "provider is not configured", across three possible providers.
	s := &Service{}

	_, _, err := readSource(s, context.Background(), &attachmentFile{
		FileName:    "scan.pdf",
		ContentType: "application/pdf",
	}, []byte("%PDF"))
	if !errors.Is(err, docautodom.ErrProviderNotConfigured) {
		t.Fatalf("err = %v, want ErrProviderNotConfigured", err)
	}
	for _, want := range []string{"DOC_WORKER_URL", "DOCAUTO_OCR_", "DOCAUTO_VISION_MODEL", ".docx"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to name %s", err, want)
		}
	}
}

func TestMissingTierListOnlyNamesWhatIsOff(t *testing.T) {
	// The message is only actionable if it is accurate: a vision model that is
	// configured must not be reported as missing, even on a PDF it will never be
	// asked to read.
	s := &Service{ocr: &fakeRecognizer{}, vision: &fakeTranscriber{available: true}}

	_, _, err := readChain(s, context.Background(), []byte("%PDF"), "application/pdf")
	if !errors.Is(err, docautodom.ErrProviderNotConfigured) {
		t.Fatalf("err = %v, want ErrProviderNotConfigured", err)
	}
	if strings.Contains(err.Error(), "DOCAUTO_VISION_MODEL") {
		t.Fatalf("err = %q, want the available vision model left out of the missing list", err)
	}
	if !strings.Contains(err.Error(), "DOCAUTO_OCR_") {
		t.Fatalf("err = %q, want the unconfigured OCR engine named", err)
	}
}
