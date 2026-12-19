package sitesvc

// Site AI documents (migration 000146) — the materials a site's AI editing
// receives: Word, PDF, spreadsheets, text and image uploads whose bytes live
// in object storage under 'sites/<siteID>/ai-documents/' and whose extracted
// text rides on the row (the memory-file model — see
// internal/service/attachment/memory_file_service.go).
//
// Extraction runs synchronously at upload: a failure is a status on the row,
// never a rejected upload — the bytes are what the caller asked to keep. The
// attach step copies the document's bytes into a conversation through the
// attachment service, which is the composer's first-message pattern: the
// agent's turn then carries the attachment id and the file lands in the
// sandbox next to the prompt-side text.

import (
	"context"
	"fmt"
	"mime"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

const (
	// maxSiteAIDocuments caps one site's materials — a curated set a person
	// chose, not a file dump.
	maxSiteAIDocuments = 20
	// maxSiteDocumentBytes caps one uploaded document.
	maxSiteDocumentBytes = 25 << 20
)

// siteDocumentExts is the upload whitelist: the formats a site's materials
// arrive in. Everything else is refused before a byte travels.
var siteDocumentExts = map[string]bool{
	".pdf":  true,
	".docx": true,
	".xlsx": true,
	".pptx": true,
	".txt":  true,
	".md":   true,
	".csv":  true,
	".json": true,
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
}

// siteDocumentExtractor is the text reader StoreSiteDocument runs — satisfied
// by *attachmentsvc.Extractor (the same one conversation uploads use: pdf via
// doc-worker, docx/xlsx in place, plain text directly). Nil means no
// extraction is attempted and every document lands 'skipped'.
type siteDocumentExtractor interface {
	Extract(ctx context.Context, fileName, contentType string, data []byte) (string, attachmentdom.ExtractStatus)
}

// siteConversationAttacher is the attachment service's half AttachSiteDocument
// reaches — satisfied by *attachmentsvc.Service.
type siteConversationAttacher interface {
	AttachConversationFile(ctx context.Context, in attachmentdom.AttachConversationFileInput) (*attachmentdom.ConversationAttachment, error)
}

// WithSiteDocuments wires the document extractor and the conversation attacher
// the AI-materials feature needs. Optional: without them every document stores
// 'skipped' and the attach step fails with ErrSiteAIDocumentStoreUnavailable.
func (s *Service) WithSiteDocuments(extractor siteDocumentExtractor, attacher siteConversationAttacher) *Service {
	s.docsExtractor = extractor
	s.docsAttacher = attacher
	return s
}

// ListSiteAIDocuments returns one page of the site's documents, newest first.
func (s *Service) ListSiteAIDocuments(ctx context.Context, projectID, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteAIDocument, error) {
	if _, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID); err != nil {
		return nil, err
	}
	return s.repo.ListSiteAIDocuments(ctx, siteID, limit, offset)
}

// StoreSiteDocument validates the policy (type, size, per-site cap), stores the
// bytes under the site's own prefix, extracts their text synchronously and
// lands the row — the same posture as a memory-file store: an extraction
// failure is a status, never a rejected upload.
func (s *Service) StoreSiteDocument(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.StoreSiteDocumentInput) (*sitedom.SiteAIDocument, error) {
	if _, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	ext := strings.ToLower(path.Ext(name))
	if name == "" || !siteDocumentExts[ext] || strings.ContainsAny(name, `/\`) || path.Base(name) != name {
		return nil, sitedom.ErrSiteAIDocumentInvalid
	}
	if len(in.Content) == 0 {
		return nil, sitedom.ErrSiteAIDocumentInvalid
	}
	if int64(len(in.Content)) > maxSiteDocumentBytes {
		return nil, sitedom.ErrSiteAIDocumentTooLarge
	}
	if s.files == nil || s.objectBucket == "" {
		return nil, sitedom.ErrSiteAIDocumentStoreUnavailable
	}
	count, err := s.repo.CountSiteAIDocuments(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if count >= maxSiteAIDocuments {
		return nil, sitedom.ErrSiteAIDocumentLimitReached
	}

	// Extraction runs before anything is written so the row lands with its
	// status in one insert — the same order the memory-file store takes.
	text, status, extractErr := s.extractDocument(ctx, name, in.ContentType, in.Content)

	contentType := strings.TrimSpace(in.ContentType)
	if contentType == "" {
		contentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// The key carries the sanitized bare name under a fresh document id: the
	// name is validated to hold no separators and only whitelisted extensions,
	// so it can never steer the key to another prefix.
	docID := uuid.New()
	key := fmt.Sprintf("sites/%s/ai-documents/%s/%s", siteID, docID, name)
	if err := s.files.PutObject(ctx, s.objectBucket, key, contentType, in.Content); err != nil {
		return nil, fmt.Errorf("site document: put object: %w", err)
	}

	now := s.now()
	doc := &sitedom.SiteAIDocument{
		ID:            docID,
		SiteID:        siteID,
		Name:          name,
		ContentType:   contentType,
		SizeBytes:     int64(len(in.Content)),
		StorageKey:    key,
		ExtractStatus: status,
		ExtractError:  extractErr,
		ExtractedText: text,
		CreatedBy:     in.CreatedBy,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := s.repo.CreateSiteAIDocument(ctx, doc); err != nil {
		// The object is already there; drop it rather than leaving an orphaned
		// blob nobody will ever reference.
		_ = s.files.DeleteObject(ctx, s.objectBucket, key)
		return nil, err
	}
	return doc, nil
}

// extractDocument maps the attachment extractor's answer onto the site
// document's three-way status. The text is capped at the same ceiling the
// conversation attachments keep — a column this feature is free to bound.
func (s *Service) extractDocument(ctx context.Context, name, contentType string, data []byte) (*string, string, *string) {
	if s.docsExtractor == nil {
		return nil, sitedom.ExtractStatusSkipped, nil
	}
	text, status := s.docsExtractor.Extract(ctx, name, contentType, data)
	switch status {
	case attachmentdom.ExtractReady:
		capped := capExtractText(text, attachmentdom.MaxStoredExtractChars)
		return &capped, sitedom.ExtractStatusExtracted, nil
	case attachmentdom.ExtractSkipped, attachmentdom.ExtractNone:
		return nil, sitedom.ExtractStatusSkipped, nil
	default:
		reason := fmt.Sprintf("the extractor reported %q", string(status))
		return nil, sitedom.ExtractStatusFailed, &reason
	}
}

// capExtractText bounds one document's extracted text to max runes.
func capExtractText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// GetSiteAIDocument returns one document's metadata.
func (s *Service) GetSiteAIDocument(ctx context.Context, projectID, siteID, documentID uuid.UUID) (*sitedom.SiteAIDocument, error) {
	if _, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID); err != nil {
		return nil, err
	}
	return s.repo.FindSiteAIDocumentByID(ctx, siteID, documentID)
}

// GetSiteAIDocumentContent returns the document's bytes with their MIME type —
// the preview download and the attach copy read it.
func (s *Service) GetSiteAIDocumentContent(ctx context.Context, projectID, siteID, documentID uuid.UUID) ([]byte, string, error) {
	doc, err := s.GetSiteAIDocument(ctx, projectID, siteID, documentID)
	if err != nil {
		return nil, "", err
	}
	if s.files == nil || s.objectBucket == "" {
		return nil, "", sitedom.ErrSiteAIDocumentStoreUnavailable
	}
	data, err := s.files.GetObject(ctx, s.objectBucket, doc.StorageKey, maxSiteDocumentBytes)
	if err != nil {
		return nil, "", fmt.Errorf("site document: get object: %w", err)
	}
	return data, doc.ContentType, nil
}

// DeleteSiteAIDocument removes one document row; the stored bytes follow
// best-effort, like every other orphan cleanup in the package.
func (s *Service) DeleteSiteAIDocument(ctx context.Context, projectID, siteID, documentID uuid.UUID) error {
	doc, err := s.GetSiteAIDocument(ctx, projectID, siteID, documentID)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteSiteAIDocument(ctx, siteID, documentID); err != nil {
		return err
	}
	if s.files != nil && s.objectBucket != "" {
		_ = s.files.DeleteObject(ctx, s.objectBucket, doc.StorageKey)
	}
	return nil
}

// AttachSiteDocument copies the document's bytes into a conversation through
// the attachment service and returns the new conversation attachment's id —
// the id sendChatMessage's attachment_ids carry, so the agent's turn gets both
// the prompt-side text and the file in the sandbox.
func (s *Service) AttachSiteDocument(ctx context.Context, projectID, siteID uuid.UUID, in sitedom.AttachSiteDocumentInput) (uuid.UUID, error) {
	if _, err := s.repo.FindVisibleSiteInProject(ctx, projectID, siteID); err != nil {
		return uuid.Nil, err
	}
	doc, err := s.repo.FindSiteAIDocumentByID(ctx, siteID, in.DocumentID)
	if err != nil {
		return uuid.Nil, err
	}
	if s.docsAttacher == nil {
		return uuid.Nil, fmt.Errorf("%w: conversation attachments are not wired", sitedom.ErrSiteAIDocumentStoreUnavailable)
	}
	data, contentType, err := s.GetSiteAIDocumentContent(ctx, projectID, siteID, in.DocumentID)
	if err != nil {
		return uuid.Nil, err
	}
	att, err := s.docsAttacher.AttachConversationFile(ctx, attachmentdom.AttachConversationFileInput{
		ConversationID: in.ConversationID,
		FileName:       doc.Name,
		ContentType:    contentType,
		Data:           data,
		CreatedBy:      in.CreatedBy,
		// A person chose this material through the browser — the same posture
		// a conversation upload takes (workspace policy, extraction).
		ActorIsHuman: true,
	})
	if err != nil {
		return uuid.Nil, err
	}
	return att.ID, nil
}
