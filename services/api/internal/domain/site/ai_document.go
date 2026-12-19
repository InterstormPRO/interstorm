package sitedom

// Site AI documents (migration 000146): the materials a user uploads to a
// site — Word, PDF, spreadsheets, text, images — that the site's AI editing
// receives as conversation attachments. The canonical bytes live in object
// storage (the memory-file model); the row holds the metadata and the
// extracted text, so listing and previewing never touch storage and the
// attach step copies the bytes into the conversation through the attachment
// service.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Extract statuses. Mirrors the site_ai_documents.extract_status CHECK
// constraint exactly — every repository INSERT passes the status explicitly,
// so a zero value is rejected by the database rather than silently stored.
const (
	// ExtractStatusExtracted means the extractor produced prompt-side text
	// and it is on the row.
	ExtractStatusExtracted = "extracted"
	// ExtractStatusSkipped means the file type carries no text worth
	// extracting (an image, a binary the extractor does not read).
	ExtractStatusSkipped = "skipped"
	// ExtractStatusFailed means the extractor refused or errored;
	// ExtractError says why.
	ExtractStatusFailed = "failed"
)

// SiteAIDocument is one uploaded material of a site.
type SiteAIDocument struct {
	ID     uuid.UUID
	SiteID uuid.UUID
	// Name is the user-facing filename, validated to be a bare name (no
	// separators, no traversal).
	Name string
	// ContentType is the MIME type the upload carried (best effort).
	ContentType string
	// SizeBytes is the stored file's size.
	SizeBytes int64
	// StorageKey is the object-storage key of the canonical bytes.
	StorageKey string
	// ExtractStatus mirrors the CHECK constraint (above).
	ExtractStatus string
	// ExtractError carries why the extraction failed (nil otherwise).
	ExtractError *string
	// ExtractedText is the prompt-side text the preview shows and the
	// conversation prompt carries; capped at the API layer.
	ExtractedText *string
	CreatedBy     *uuid.UUID
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// StoreSiteDocumentInput carries one uploaded material: the raw bytes and
// their description. The service validates the policy (type, size), stores
// the bytes under sites/<siteId>/ai-documents/<id>/<name> and extracts the
// text synchronously — the panel shows the status right away.
type StoreSiteDocumentInput struct {
	Name        string
	ContentType string
	Content     []byte
	CreatedBy   *uuid.UUID
}

// AttachSiteDocumentInput is the conversation attach request: copy the
// document's bytes into the conversation as an attachment so the agent's
// turn carries it (the composer's first-message pattern).
type AttachSiteDocumentInput struct {
	DocumentID     uuid.UUID
	ConversationID uuid.UUID
	CreatedBy      *uuid.UUID
}

// SiteAIDocumentRepository defines storage for the materials ledger.
type SiteAIDocumentRepository interface {
	// ListSiteAIDocuments returns one page of a site's documents, newest
	// first.
	ListSiteAIDocuments(ctx context.Context, siteID uuid.UUID, limit, offset int) ([]*SiteAIDocument, error)
	// CountSiteAIDocuments returns how many documents the site holds — the
	// per-site cap the upload enforces.
	CountSiteAIDocuments(ctx context.Context, siteID uuid.UUID) (int64, error)
	// FindSiteAIDocumentByID returns one document (ErrSiteAIDocumentNotFound
	// when missing or belonging to another site).
	FindSiteAIDocumentByID(ctx context.Context, siteID, documentID uuid.UUID) (*SiteAIDocument, error)
	// CreateSiteAIDocument inserts one document row.
	CreateSiteAIDocument(ctx context.Context, doc *SiteAIDocument) error
	// UpdateSiteAIDocument writes the extraction outcome onto the row.
	UpdateSiteAIDocument(ctx context.Context, doc *SiteAIDocument) error
	// DeleteSiteAIDocument removes one document row (the object-storage
	// bytes are dropped best-effort by the service).
	DeleteSiteAIDocument(ctx context.Context, siteID, documentID uuid.UUID) error
}

// AI-document errors (migration 000146).
var (
	// ErrSiteAIDocumentInvalid rejects an upload the policy refuses: a
	// non-whitelisted type, an unsafe filename.
	ErrSiteAIDocumentInvalid = errors.New("site AI document name or content is invalid")
	// ErrSiteAIDocumentTooLarge caps one uploaded document (the check runs
	// before the bytes travel into object storage).
	ErrSiteAIDocumentTooLarge = errors.New("site AI document is too large")
	// ErrSiteAIDocumentLimitReached refuses an upload past the per-site cap
	// (20) — a site's materials are a curated set, not a file dump.
	ErrSiteAIDocumentLimitReached = errors.New("the site has reached its AI document limit")
	// ErrSiteAIDocumentNotFound guards the reads against a document the
	// site does not hold.
	ErrSiteAIDocumentNotFound = errors.New("site AI document not found")
	// ErrSiteAIDocumentStoreUnavailable means the deployment wired no object
	// storage — the documents cannot be stored anywhere.
	ErrSiteAIDocumentStoreUnavailable = errors.New("site AI document storage is not configured")
)
