package postgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// siteAIDocumentRecord is the sqlx view of site_ai_documents
// (migration 000146_site_ai_documents.sql). Every column is listed
// explicitly — the extract_status CHECK would reject the empty string the Go
// zero value carries, and relying on the column default would hide that from
// the caller.
type siteAIDocumentRecord struct {
	ID            string    `db:"id"`
	SiteID        string    `db:"site_id"`
	Name          string    `db:"name"`
	ContentType   string    `db:"content_type"`
	SizeBytes     int64     `db:"size_bytes"`
	StorageKey    string    `db:"storage_key"`
	ExtractStatus string    `db:"extract_status"`
	ExtractError  *string   `db:"extract_error"`
	ExtractedText *string   `db:"extracted_text"`
	CreatedBy     *string   `db:"created_by"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

const siteAIDocumentCols = `id, site_id, name, content_type, size_bytes, storage_key, extract_status,
	extract_error, extracted_text, created_by, created_at, updated_at`

// ListSiteAIDocuments returns one page of a site's documents, newest first —
// the materials panel's list.
func (r *SiteRepository) ListSiteAIDocuments(ctx context.Context, siteID uuid.UUID, limit, offset int) ([]*sitedom.SiteAIDocument, error) {
	if limit <= 0 {
		limit = 30
	}
	var recs []siteAIDocumentRecord
	err := r.db.SelectContext(ctx, &recs, `SELECT `+siteAIDocumentCols+` FROM site_ai_documents
		WHERE site_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`,
		siteID.String(), limit, offset)
	if err != nil {
		return nil, err
	}
	out := make([]*sitedom.SiteAIDocument, 0, len(recs))
	for i := range recs {
		out = append(out, siteAIDocumentFromRecord(recs[i]))
	}
	return out, nil
}

// CountSiteAIDocuments returns how many documents the site holds — the
// per-site cap the upload enforces.
func (r *SiteRepository) CountSiteAIDocuments(ctx context.Context, siteID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.GetContext(ctx, &n, `SELECT COUNT(*) FROM site_ai_documents WHERE site_id = $1`, siteID.String())
	if err != nil {
		return 0, err
	}
	return n, nil
}

// FindSiteAIDocumentByID returns one document of a site; sitedom.ErrSiteAIDocumentNotFound
// when missing or belonging to another site — the caller checks the site it
// was asked about, the same way the deploy ledger does.
func (r *SiteRepository) FindSiteAIDocumentByID(ctx context.Context, siteID, documentID uuid.UUID) (*sitedom.SiteAIDocument, error) {
	var rec siteAIDocumentRecord
	err := r.db.GetContext(ctx, &rec, `SELECT `+siteAIDocumentCols+` FROM site_ai_documents WHERE id = $1 AND site_id = $2`,
		documentID.String(), siteID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, sitedom.ErrSiteAIDocumentNotFound
		}
		return nil, err
	}
	return siteAIDocumentFromRecord(rec), nil
}

// CreateSiteAIDocument inserts one document row.
func (r *SiteRepository) CreateSiteAIDocument(ctx context.Context, doc *sitedom.SiteAIDocument) error {
	rec := siteAIDocumentToRecord(doc)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO site_ai_documents (id, site_id, name, content_type, size_bytes, storage_key, extract_status,
		  extract_error, extracted_text, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		rec.ID, rec.SiteID, rec.Name, rec.ContentType, rec.SizeBytes, rec.StorageKey, rec.ExtractStatus,
		rec.ExtractError, rec.ExtractedText, rec.CreatedBy, rec.CreatedAt, rec.UpdatedAt,
	)
	return err
}

// UpdateSiteAIDocument writes the extraction outcome onto the row — the
// status, its error and the extracted text, one write after the extractor
// ran.
func (r *SiteRepository) UpdateSiteAIDocument(ctx context.Context, doc *sitedom.SiteAIDocument) error {
	rec := siteAIDocumentToRecord(doc)
	_, err := r.db.ExecContext(ctx, `
		UPDATE site_ai_documents
		SET extract_status = $2, extract_error = $3, extracted_text = $4, updated_at = NOW()
		WHERE id = $1`,
		rec.ID, rec.ExtractStatus, rec.ExtractError, rec.ExtractedText,
	)
	return err
}

// DeleteSiteAIDocument removes one document row; the stored bytes are
// dropped best-effort by the service.
func (r *SiteRepository) DeleteSiteAIDocument(ctx context.Context, siteID, documentID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM site_ai_documents WHERE id = $1 AND site_id = $2`,
		documentID.String(), siteID.String())
	return err
}

func siteAIDocumentFromRecord(rec siteAIDocumentRecord) *sitedom.SiteAIDocument {
	return &sitedom.SiteAIDocument{
		ID:            mustParseUUID(rec.ID),
		SiteID:        mustParseUUID(rec.SiteID),
		Name:          rec.Name,
		ContentType:   rec.ContentType,
		SizeBytes:     rec.SizeBytes,
		StorageKey:    rec.StorageKey,
		ExtractStatus: rec.ExtractStatus,
		ExtractError:  rec.ExtractError,
		ExtractedText: rec.ExtractedText,
		CreatedBy:     parseUUIDPtr(rec.CreatedBy),
		CreatedAt:     rec.CreatedAt,
		UpdatedAt:     rec.UpdatedAt,
	}
}

func siteAIDocumentToRecord(doc *sitedom.SiteAIDocument) siteAIDocumentRecord {
	return siteAIDocumentRecord{
		ID:            doc.ID.String(),
		SiteID:        doc.SiteID.String(),
		Name:          doc.Name,
		ContentType:   doc.ContentType,
		SizeBytes:     doc.SizeBytes,
		StorageKey:    doc.StorageKey,
		ExtractStatus: doc.ExtractStatus,
		ExtractError:  doc.ExtractError,
		ExtractedText: doc.ExtractedText,
		CreatedBy:     uuidPtrString(doc.CreatedBy),
		CreatedAt:     doc.CreatedAt,
		UpdatedAt:     doc.UpdatedAt,
	}
}
