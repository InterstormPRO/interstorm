// Package docauto implements the two document-automation blocks: parsing a
// scan into validated field values and filling a template with them. It
// composes the format-level helpers from platform/docauto and the attachment
// service's docauto/ artifact storage; the automation engine only calls into
// it through ParseTaskDocument/FillTaskDocument.
package docauto

import (
	"context"
	"fmt"
	"io"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	docautodom "github.com/InterstormPRO/interstorm/services/api/internal/domain/docauto"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/docauto"
	previewsvc "github.com/InterstormPRO/interstorm/services/api/internal/service/preview"
)

// Files is the slice of the attachment service docauto needs: reading the
// scan on a task, and storing/reading docauto/-namespaced artifacts
// (uploaded templates, filled output, review summaries).
type Files interface {
	ListTaskAttachments(ctx context.Context, projectID, taskID uuid.UUID, cursorAfter *string, limit int) ([]*attachmentdom.TaskAttachment, bool, int, error)
	GetAttachmentContent(ctx context.Context, projectID, taskID, attachmentID uuid.UUID) ([]byte, string, error)
	CreateDocautoArtifact(ctx context.Context, actorID uuid.UUID, fileName, contentType string, data []byte) (*attachmentdom.File, error)
	AttachDocautoArtifact(ctx context.Context, projectID, taskID, actorID uuid.UUID, fileName, contentType string, data []byte) (*attachmentdom.TaskAttachment, error)
	OpenDocautoArtifact(ctx context.Context, fileID uuid.UUID) (io.ReadCloser, int64, error)
}

// Recognizer is the classic OCR engine (Yandex Vision today).
type Recognizer interface {
	Configured() bool
	Recognize(ctx context.Context, data []byte, mimeType string) (docauto.OCRResult, error)
}

// PDFTextReader returns the words of a PDF's own text layer. The document
// worker implements it; a recogniser that cannot read text layers leaves the
// field nil, and the markup editor falls back to the structural view.
type PDFTextReader interface {
	Configured() bool
	PDFWords(ctx context.Context, data []byte) (docauto.OCRResult, error)
}

// Transcriber is the vision-model fallback used when the classic engine
// returns nothing usable on an image.
type Transcriber interface {
	Available() bool
	Transcribe(ctx context.Context, data []byte, mimeType string) (string, error)
}

// Previewer renders a template to PDF for the markup canvas. It is the
// attachment preview service: the conversion is cached per file id, so a
// template is rendered once — until a markup edit stores new bytes and the form
// points at a new id.
type Previewer interface {
	Enabled() bool
	PDF(ctx context.Context, fileID uuid.UUID, fileName, contentType string, load previewsvc.Loader) ([]byte, error)
}

// DigitalReader extracts the text a file carries by itself: a Word contract, an
// Excel workbook, a CSV export. It is the attachment service's upload extractor,
// reused rather than reimplemented so the same bytes read the same way here as
// they do in a chat message. Without it the parse block only understands what an
// OCR engine can see, and a docx that arrived as bytes gets shipped to an
// endpoint that would reject it.
type DigitalReader interface {
	Digital(fileName, contentType string) bool
	Extract(ctx context.Context, fileName, contentType string, data []byte) (string, attachmentdom.ExtractStatus)
}

// ExtractorSource hands the pipeline the model for one run: the admin-configured
// choice resolved fresh, because a settings row the superadmin just saved has to
// take effect on the next automation rather than after a restart. The source it
// reports alongside is for logging and the probe endpoint; a nil Extractor with a
// nil error means "nothing configured", which the parse block degrades on.
type ExtractorSource interface {
	Extraction(ctx context.Context) (Extractor, string, error)
}

// RecognitionSource hands the pipeline the reading chain for one run. It is read per
// step for the same reason as ExtractorSource, and constructing from it is cheap: a
// settings row becomes three structs, and no connection is opened until a tier is
// actually asked to read a scan.
type RecognitionSource interface {
	Recognition(ctx context.Context) (docautodom.RecognitionConfig, error)
}

// Options wires the service.
type Options struct {
	Repo      docautodom.Repository
	Files     Files
	Worker    Recognizer
	WorkerPDF PDFTextReader
	OCR       Recognizer
	Vision    Transcriber
	Extractor Extractor
	// Providers may be nil: the parse block then keeps using the startup
	// Extractor, which is what an installation without migration 000123 has.
	Providers ExtractorSource
	// Recognition may be nil: the parse block then reads with the Worker/OCR/Vision
	// above, which is what an installation whose tiers were never pointed anywhere
	// but the environment has.
	Recognition RecognitionSource
	// Digital may be nil: the parse block then reads only what the OCR tiers can
	// read, and a Word file on the task stays an unreadable attachment.
	Digital DigitalReader
	// Previews may be nil: the markup editor then works in structure mode,
	// because the canvas has no PDF to draw.
	Previews Previewer
}

// Service is the docauto feature: form management, the parse pipeline and
// filling. It satisfies docautodom.Service.
type Service struct {
	repo        docautodom.Repository
	files       Files
	worker      Recognizer
	workerPDF   PDFTextReader
	ocr         Recognizer
	vision      Transcriber
	extractor   Extractor
	providers   ExtractorSource
	recognition RecognitionSource
	digital     DigitalReader
	previews    Previewer
}

// New builds the service. The worker, OCR, vision and the extractor may each
// be nil: the blocks then fail with ErrProviderNotConfigured when actually
// used, while form management keeps working.
func New(opts Options) *Service {
	return &Service{
		repo:        opts.Repo,
		files:       opts.Files,
		worker:      opts.Worker,
		workerPDF:   opts.WorkerPDF,
		ocr:         opts.OCR,
		vision:      opts.Vision,
		extractor:   opts.Extractor,
		providers:   opts.Providers,
		recognition: opts.Recognition,
		digital:     opts.Digital,
		previews:    opts.Previews,
	}
}

// WithPreviews wires the office preview service after construction. Bootstrap
// builds the preview service late (it needs the object store), while the docauto
// service is built early (the automation engine needs it), so the editor's
// dependency is attached here rather than through New.
func (s *Service) WithPreviews(p Previewer) *Service {
	s.previews = p
	return s
}

// WithDigital wires the upload text extractor after construction, for the same
// reason as WithPreviews: the attachment service builds its extractor once the
// doc-worker and vision clients exist, which is after the docauto service the
// automation engine already holds.
func (s *Service) WithDigital(d DigitalReader) *Service {
	s.digital = d
	return s
}

// WithProviders wires the per-run extraction provider resolver after
// construction, for the same reason as WithDigital: the meetings provider
// service it can borrow an LLM from is built after the docauto service the
// automation engine already holds.
func (s *Service) WithProviders(p ExtractorSource) *Service {
	s.providers = p
	return s
}

// GetDocument implements docautodom.Service.
func (s *Service) GetDocument(ctx context.Context, projectID, documentID uuid.UUID) (*docautodom.Document, error) {
	return s.repo.GetDocument(ctx, projectID, documentID)
}

// LatestTaskDocument implements docautodom.Service — the read the automation
// engine does after a block ran, to publish {{docauto.*}} template vars.
func (s *Service) LatestTaskDocument(ctx context.Context, projectID, taskID uuid.UUID) (*docautodom.Document, error) {
	return s.repo.LatestDocumentForTask(ctx, projectID, taskID)
}

// DocumentOutputFile implements docautodom.Service: the filled file the send
// block puts on the wire. The name and content type come from the form
// version's output format (link outputSpec, the same naming the fill block
// attaches under), so a receiver gets "document.xlsx" with the xlsx type even
// though the stored object's own name is only an internal artifact key.
func (s *Service) DocumentOutputFile(ctx context.Context, projectID, documentID uuid.UUID) (string, string, []byte, error) {
	doc, err := s.repo.GetDocument(ctx, projectID, documentID)
	if err != nil {
		return "", "", nil, err
	}
	if doc.OutputFileID == nil {
		return "", "", nil, docautodom.ErrNotFilled
	}
	version, err := s.repo.GetVersionByID(ctx, doc.FormVersionID)
	if err != nil {
		return "", "", nil, err
	}
	data, err := s.readArtifact(ctx, *doc.OutputFileID)
	if err != nil {
		return "", "", nil, err
	}
	fileName, contentType := outputSpec(version.OutputFormat)
	return fileName, contentType, data, nil
}

// TaskDocument implements docautodom.Service: the document a block works on,
// resolving "pinned" and "whatever the chain just produced" in one place so
// the engine never has to guess which of the task's documents a node meant.
func (s *Service) TaskDocument(ctx context.Context, projectID, taskID uuid.UUID, documentID *uuid.UUID) (*docautodom.Document, error) {
	if documentID == nil {
		return s.repo.LatestDocumentForTask(ctx, projectID, taskID)
	}
	doc, err := s.repo.GetDocument(ctx, projectID, *documentID)
	if err != nil {
		return nil, err
	}
	if doc.TaskID != nil && *doc.TaskID != taskID {
		return nil, fmt.Errorf("%w: the document belongs to another task", docautodom.ErrInvalidInput)
	}
	return doc, nil
}
