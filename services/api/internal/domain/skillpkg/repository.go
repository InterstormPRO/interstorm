package skillpkg

import (
	"context"

	"github.com/google/uuid"
)

// Repository stores the workspace skill catalog.
//
// Packages are matched by name, not id, on write: re-importing a skill is an
// update ("обновление — повторный импорт с заменой по имени"), so Upsert
// replaces the files of the entry with the same name and keeps its id — which
// keeps every agent that attached it attached.
type Repository interface {
	// List returns the whole catalog, newest-updated first, with file counts
	// and usage counts but without file bytes.
	List(ctx context.Context) ([]*Package, error)
	// FindByID returns one package with its file list (paths and sizes) and
	// its manifest content.
	FindByID(ctx context.Context, id uuid.UUID) (*Package, error)
	// FindFiles returns a package's whole file set including the bytes — the
	// comparison base for a refresh, which has to know what changed, not just
	// which paths exist.
	FindFiles(ctx context.Context, id uuid.UUID) ([]File, error)
	// FindByName returns one package without its files, for the attach path.
	FindByName(ctx context.Context, name string) (*Package, error)
	// Upsert stores pkg and replaces its file set in one transaction,
	// filling in pkg.ID, pkg.CreatedAt and pkg.UpdatedAt.
	Upsert(ctx context.Context, pkg *Package, files []File) error
	// Delete removes a package. Attached agents are detached by the foreign
	// key (ON DELETE SET NULL); they keep the manifest text they were
	// configured with.
	Delete(ctx context.Context, id uuid.UUID) error
}
