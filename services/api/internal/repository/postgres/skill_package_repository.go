package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	skillpkg "github.com/InterstormPRO/interstorm/services/api/internal/domain/skillpkg"
)

// SkillPackageRepository is the sqlx implementation of skillpkg.Repository.
type SkillPackageRepository struct {
	db *sqlx.DB
}

// NewSkillPackageRepository returns a new SkillPackageRepository.
func NewSkillPackageRepository(db *sqlx.DB) *SkillPackageRepository {
	return &SkillPackageRepository{db: db}
}

// skillPackageSelect is every catalog read: the package row plus aggregates
// the list and detail views show. Counting files and agents here (rather
// than per row in the caller) keeps the catalog one query.
const skillPackageSelect = `
	SELECT p.id, p.name, p.description, p.version, p.source, p.source_url, p.source_ref,
	       p.source_path, p.created_by, p.created_at, p.updated_at,
	       COALESCE(f.file_count, 0)  AS file_count,
	       COALESCE(f.total_size, 0)  AS total_size,
	       COALESCE(u.usage_count, 0) AS usage_count
	FROM skill_packages p
	LEFT JOIN (
		SELECT package_id,
		       COUNT(*)                                AS file_count,
		       COALESCE(SUM(octet_length(content)), 0) AS total_size
		FROM skill_package_files
		GROUP BY package_id
	) f ON f.package_id = p.id
	LEFT JOIN (
		SELECT package_id, COUNT(*) AS usage_count
		FROM agent_skills
		WHERE package_id IS NOT NULL
		GROUP BY package_id
	) u ON u.package_id = p.id`

type skillPackageRecord struct {
	ID          string    `db:"id"`
	Name        string    `db:"name"`
	Description string    `db:"description"`
	Version     string    `db:"version"`
	Source      string    `db:"source"`
	SourceURL   *string   `db:"source_url"`
	SourceRef   *string   `db:"source_ref"`
	SourcePath  *string   `db:"source_path"`
	CreatedBy   *string   `db:"created_by"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
	FileCount   int       `db:"file_count"`
	TotalSize   int       `db:"total_size"`
	UsageCount  int       `db:"usage_count"`
}

type skillPackageFileInfo struct {
	Path string `db:"path"`
	Size int    `db:"size"`
	Mode int    `db:"mode"`
}

func skillPackageFromRecord(rec skillPackageRecord) *skillpkg.Package {
	return &skillpkg.Package{
		ID:          mustParseUUID(rec.ID),
		Name:        rec.Name,
		Description: rec.Description,
		Version:     rec.Version,
		Source:      skillpkg.Source(rec.Source),
		SourceURL:   rec.SourceURL,
		SourceRef:   rec.SourceRef,
		SourcePath:  rec.SourcePath,
		CreatedBy:   uuidPtrFromNullable(rec.CreatedBy),
		FileCount:   rec.FileCount,
		TotalSize:   rec.TotalSize,
		UsageCount:  rec.UsageCount,
		CreatedAt:   rec.CreatedAt,
		UpdatedAt:   rec.UpdatedAt,
	}
}

// List returns the catalog, most recently updated first.
func (r *SkillPackageRepository) List(ctx context.Context) ([]*skillpkg.Package, error) {
	var recs []skillPackageRecord
	if err := r.db.SelectContext(ctx, &recs, skillPackageSelect+` ORDER BY p.updated_at DESC, p.name ASC`); err != nil {
		return nil, fmt.Errorf("postgres: list skill packages: %w", err)
	}
	out := make([]*skillpkg.Package, 0, len(recs))
	for _, rec := range recs {
		out = append(out, skillPackageFromRecord(rec))
	}
	return out, nil
}

// FindByID returns one package with its file list and manifest content.
func (r *SkillPackageRepository) FindByID(ctx context.Context, id uuid.UUID) (*skillpkg.Package, error) {
	var rec skillPackageRecord
	err := r.db.GetContext(ctx, &rec, skillPackageSelect+` WHERE p.id = $1`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, skillpkg.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: find skill package %s: %w", id, err)
	}
	pkg := skillPackageFromRecord(rec)

	var files []skillPackageFileInfo
	if err := r.db.SelectContext(ctx, &files, `
		SELECT path, octet_length(content) AS size, mode
		FROM skill_package_files WHERE package_id = $1 ORDER BY path`, id.String()); err != nil {
		return nil, fmt.Errorf("postgres: list skill package files %s: %w", id, err)
	}
	pkg.Files = make([]skillpkg.FileInfo, 0, len(files))
	for _, f := range files {
		pkg.Files = append(pkg.Files, skillpkg.FileInfo{Path: f.Path, Size: f.Size, Mode: f.Mode})
	}

	var manifest []byte
	err = r.db.GetContext(ctx, &manifest, `
		SELECT content FROM skill_package_files WHERE package_id = $1 AND path = $2`,
		id.String(), skillpkg.ManifestPath)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("postgres: read skill package manifest %s: %w", id, err)
	}
	pkg.Manifest = manifest
	return pkg, nil
}

// FindFiles returns a package's whole file set, bytes included — the base a
// refresh diffs against, which has to see content changes, not only paths.
func (r *SkillPackageRepository) FindFiles(ctx context.Context, id uuid.UUID) ([]skillpkg.File, error) {
	var rows []struct {
		Path    string `db:"path"`
		Content []byte `db:"content"`
		Mode    int    `db:"mode"`
	}
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT path, content, mode FROM skill_package_files
		WHERE package_id = $1 ORDER BY path`, id.String()); err != nil {
		return nil, fmt.Errorf("postgres: list skill package contents %s: %w", id, err)
	}
	out := make([]skillpkg.File, 0, len(rows))
	for _, row := range rows {
		out = append(out, skillpkg.File{Path: row.Path, Content: row.Content, Mode: row.Mode})
	}
	return out, nil
}

// FindByName returns one package without its files — the attach path only
// needs the manifest text and the source to copy into the agent_skills row.
func (r *SkillPackageRepository) FindByName(ctx context.Context, name string) (*skillpkg.Package, error) {
	var rec skillPackageRecord
	err := r.db.GetContext(ctx, &rec, skillPackageSelect+` WHERE p.name = $1`, name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, skillpkg.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: find skill package %q: %w", name, err)
	}
	pkg := skillPackageFromRecord(rec)
	var manifest []byte
	err = r.db.GetContext(ctx, &manifest, `
		SELECT content FROM skill_package_files WHERE package_id = $1 AND path = $2`,
		pkg.ID.String(), skillpkg.ManifestPath)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("postgres: read skill package manifest %q: %w", name, err)
	}
	pkg.Manifest = manifest
	return pkg, nil
}

// Upsert writes a package and replaces its whole file set in one
// transaction. A name that already exists is updated in place — same id, new
// files, new version, updated_at bumped — which is what "re-import to update"
// means, and keeps every agent that attached it attached.
func (r *SkillPackageRepository) Upsert(ctx context.Context, pkg *skillpkg.Package, files []skillpkg.File) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("postgres: begin skill package upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC()

	var existing struct {
		ID        string    `db:"id"`
		CreatedAt time.Time `db:"created_at"`
	}
	err = tx.GetContext(ctx, &existing, `SELECT id, created_at FROM skill_packages WHERE name = $1`, pkg.Name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		pkg.ID = uuid.New()
		pkg.CreatedAt = now
		pkg.UpdatedAt = now
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO skill_packages (id, name, description, version, source, source_url, source_ref, source_path, created_by, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			pkg.ID.String(), pkg.Name, pkg.Description, pkg.Version, string(pkg.Source),
			pkg.SourceURL, pkg.SourceRef, pkg.SourcePath, nullableUUIDString(uuidOrNil(pkg.CreatedBy)),
			pkg.CreatedAt, pkg.UpdatedAt,
		); err != nil {
			return fmt.Errorf("postgres: insert skill package %q: %w", pkg.Name, err)
		}
	case err != nil:
		return fmt.Errorf("postgres: look up skill package %q: %w", pkg.Name, err)
	default:
		pkg.ID = mustParseUUID(existing.ID)
		pkg.CreatedAt = existing.CreatedAt
		pkg.UpdatedAt = now
		if _, err := tx.ExecContext(ctx, `
			UPDATE skill_packages
			SET description=$2, version=$3, source=$4, source_url=$5, source_ref=$6, source_path=$7,
			    updated_at=$8
			WHERE id=$1`,
			pkg.ID.String(), pkg.Description, pkg.Version, string(pkg.Source),
			pkg.SourceURL, pkg.SourceRef, pkg.SourcePath, pkg.UpdatedAt,
		); err != nil {
			return fmt.Errorf("postgres: update skill package %q: %w", pkg.Name, err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM skill_package_files WHERE package_id = $1`, pkg.ID.String()); err != nil {
			return fmt.Errorf("postgres: clear skill package files %q: %w", pkg.Name, err)
		}
	}

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO skill_package_files (package_id, path, content, mode, created_at)
		VALUES ($1,$2,$3,$4,$5)`)
	if err != nil {
		return fmt.Errorf("postgres: prepare skill package file insert: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, f := range files {
		if _, err := stmt.ExecContext(ctx, pkg.ID.String(), f.Path, f.Content, f.Mode, now); err != nil {
			return fmt.Errorf("postgres: insert skill package file %s/%s: %w", pkg.Name, f.Path, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("postgres: commit skill package upsert %q: %w", pkg.Name, err)
	}
	pkg.FileCount = len(files)
	pkg.TotalSize = 0
	for _, f := range files {
		pkg.TotalSize += len(f.Content)
	}
	return nil
}

// Delete removes a package from the catalog.
func (r *SkillPackageRepository) Delete(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM skill_packages WHERE id = $1`, id.String())
	if err != nil {
		return fmt.Errorf("postgres: delete skill package %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return skillpkg.ErrNotFound
	}
	return nil
}
