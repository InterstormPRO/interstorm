package sitedom

// Import by URL (growth-plan slice L, decision 13). An existing public site
// is crawled and the pages the user selected become editable content entries
// of this site — texts, images and structure, never the source's markup or
// styling (a clone of the design was rejected: legally and technically
// risky, and the starter's look is what the user picked). The flow is the
// "moved off the old site" scenario: discovery reads the source's
// sitemap.xml under its robots.txt, the wizard shows the page tree for a
// selection, and the import runs off the request path over the site_imports
// ledger (migration 000139).

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Import statuses. Mirrors the site_imports.status CHECK constraint exactly —
// every repository INSERT passes the status explicitly, so a zero value is
// rejected by the database rather than silently stored.
const (
	ImportStatusPending = "pending"
	// ImportStatusRunning is set while the crawl-plus-write pass works
	// through the selected pages; progress lands on the row page by page.
	ImportStatusRunning = "running"
	// ImportStatusSuccess means the pass finished. Individual pages may have
	// been skipped — the Pages report carries why.
	ImportStatusSuccess = "success"
	// ImportStatusFailed means the pass could not run at all (the workspace
	// was unreachable, the collection refused everything).
	ImportStatusFailed = "failed"
)

// ImportPageKind is what a discovered URL looks like in the wizard's tree.
const (
	// ImportPageKindPage is a leaf — a page with no other page under it.
	ImportPageKindPage = "page"
	// ImportPageKindCatalog is a path that other discovered pages live
	// under (a blog index, a category). The user selects it or its children
	// independently — decision 13: "catalog links, not the whole catalog".
	ImportPageKindCatalog = "catalog"
)

// SiteImport is one import ledger row: the selected pages of an external
// site migrating into this site's content. Like the deploy ledger it is
// written on the request path and finished off it, so the caller polls.
type SiteImport struct {
	ID     uuid.UUID
	SiteID uuid.UUID
	// SourceURL is the origin the pages were crawled from.
	SourceURL string
	// Collection is the content collection the entries were written into;
	// empty until the pass resolves one (the caller's choice or the site's
	// first collection).
	Collection string
	Status     string
	// TotalCount is how many pages the request selected, ImportedCount how
	// many of them became entries — the wizard's progress.
	TotalCount    int
	ImportedCount int
	// Pages is the per-page report, in selection order.
	Pages []SiteImportPageResult
	// ErrorMessage carries why the pass failed outright.
	ErrorMessage *string
	CreatedBy    *uuid.UUID
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// SiteImportPage is one discovered page of the source site — a node of the
// tree the import wizard renders checkboxes for.
type SiteImportPage struct {
	// URL is the absolute link as the sitemap announced it.
	URL string `json:"url"`
	// Path is the URL path with a leading slash ("", "/about", "/blog/intro").
	Path string `json:"path"`
	// Title is a readable name derived from the path's last segment (or the
	// sitemap's <image:title> when it carried one).
	Title string `json:"title"`
	// Depth is the number of path segments (0 for the front page).
	Depth int `json:"depth"`
	// Parent is the parent node's Path, "" when the page is top level.
	Parent string `json:"parent"`
	// Kind is ImportPageKindPage or ImportPageKindCatalog.
	Kind string `json:"kind"`
}

// SiteImportPageResult is one page's outcome in the ledger's report: the
// entry it became, how many images travelled with it, and — when it did not
// become an entry — why.
type SiteImportPageResult struct {
	SourceURL string `json:"source_url"`
	// EntryPath is the collection-relative content file ("intro.md").
	EntryPath string `json:"entry_path,omitempty"`
	Title     string `json:"title,omitempty"`
	// Blocks counts the content blocks the page contributed.
	Blocks int `json:"blocks,omitempty"`
	// Images counts the pictures downloaded into the site's image library.
	Images int `json:"images,omitempty"`
	// Warning notes a degraded import — a required field the schema wanted
	// and the page did not have, filled with a placeholder.
	Warning string `json:"warning,omitempty"`
	// Error is set when the page was skipped: it never became an entry.
	Error string `json:"error,omitempty"`
}

// ImportSiteInput carries one import request: the source site, the selected
// page URLs and the destination collection (empty — the service picks the
// site's first content collection).
type ImportSiteInput struct {
	SourceURL  string
	Pages      []string
	Collection string
	CreatedBy  *uuid.UUID
}

// Import errors (slice L, decision 13).
var (
	// ErrImportURLInvalid rejects a source URL that is not an absolute
	// public http(s) URL — the same shape rule the site's public URL follows.
	ErrImportURLInvalid = errors.New("import source URL is not a valid http(s) URL")
	// ErrImportUnreachable wraps a failed outbound read of the source site
	// (refused, timed out, non-2xx, oversized): the crawl is the caller's to
	// retry, never the site's to blame.
	ErrImportUnreachable = errors.New("the import source could not be read")
	// ErrImportNothingDiscovered means the source publishes no usable
	// sitemap — the wizard then offers a manual page list instead.
	ErrImportNothingDiscovered = errors.New("the source site exposes no importable pages")
	// ErrImportBlockedByRobots means the source's robots.txt disallows
	// importing the requested pages — the rule is respected, not bypassed.
	ErrImportBlockedByRobots = errors.New("the source site's robots.txt disallows importing these pages")
	// ErrImportPagesInvalid rejects an import request with no pages, with
	// pages off the source site, or with more pages than one pass may take.
	ErrImportPagesInvalid = errors.New("import pages are empty, off-site or over the limit")
	// ErrImportNotFound guards the ledger reads against a row the site has
	// never had.
	ErrImportNotFound = errors.New("site import not found")
	// ErrImportInFlight rejects a second concurrent import of the same site —
	// two passes would write over each other's entries and commit races.
	ErrImportInFlight = errors.New("an import is already running for this site")
	// ErrImportFailed wraps a failed import pass — the page report and the
	// output tail travel in the wrapped error for the ledger row.
	ErrImportFailed = errors.New("site import failed")
)

// SiteImportRepository defines storage for the import ledger.
type SiteImportRepository interface {
	// CreateSiteImport inserts a ledger row in its initial status.
	CreateSiteImport(ctx context.Context, imp *SiteImport) error
	// UpdateSiteImport writes the pass's progress: status, counts, the page
	// report, the resolved collection and the outcome message.
	UpdateSiteImport(ctx context.Context, imp *SiteImport) error
	// FindSiteImportByID returns one ledger row (ErrImportNotFound when
	// missing); the service checks the row belongs to the site it was asked
	// about, the same way the deploy ledger does.
	FindSiteImportByID(ctx context.Context, id uuid.UUID) (*SiteImport, error)
	// ListSiteImports returns one page of a site's imports, newest first.
	ListSiteImports(ctx context.Context, siteID uuid.UUID, limit, offset int) ([]*SiteImport, error)
	// HasRunningSiteImport reports whether the site has a row awaiting or
	// mid-pass — the second import request's refusal (ErrImportInFlight).
	HasRunningSiteImport(ctx context.Context, siteID uuid.UUID) (bool, error)
}
