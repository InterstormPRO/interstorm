// Package docauto implements the two document-automation blocks: parsing a
// scan into validated field values and filling a template with them. It
// composes the format-level helpers from platform/docauto and the attachment
// service's docauto/ artifact storage; the automation engine only calls into
// it through ParseTaskDocument/FillTaskDocument.
package docauto

import (
	"context"
	"io"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	docautodom "github.com/Paca-AI/api/internal/domain/docauto"
	"github.com/Paca-AI/api/internal/platform/docauto"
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

// Transcriber is the vision-model fallback used when the classic engine
// returns nothing usable on an image.
type Transcriber interface {
	Available() bool
	Transcribe(ctx context.Context, data []byte, mimeType string) (string, error)
}

// Options wires the service.
type Options struct {
	Repo      docautodom.Repository
	Files     Files
	OCR       Recognizer
	Vision    Transcriber
	Extractor Extractor
}

// Service is the docauto feature: form management, the parse pipeline and
// filling. It satisfies docautodom.Service.
type Service struct {
	repo      docautodom.Repository
	files     Files
	ocr       Recognizer
	vision    Transcriber
	extractor Extractor
}

// New builds the service. OCR, vision and the extractor may each be nil: the
// blocks then fail with ErrProviderNotConfigured when actually used, while
// form management keeps working.
func New(opts Options) *Service {
	return &Service{
		repo:      opts.Repo,
		files:     opts.Files,
		ocr:       opts.OCR,
		vision:    opts.Vision,
		extractor: opts.Extractor,
	}
}

// GetDocument implements docautodom.Service.
func (s *Service) GetDocument(ctx context.Context, projectID, documentID uuid.UUID) (*docautodom.Document, error) {
	return s.repo.GetDocument(ctx, projectID, documentID)
}
