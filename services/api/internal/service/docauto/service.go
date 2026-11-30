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
