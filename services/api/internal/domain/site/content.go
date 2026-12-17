package sitedom

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ContentCollection is one Astro content collection of a site, as the dump
// script inside the environment reports it: the collection's name, its Zod
// schema in JSON-Schema form (the CMS editor renders its forms from this —
// decision 7 of the architecture plan) and the content files the collection
// held at dump time.
type ContentCollection struct {
	Name string `json:"name"`
	// Schema is the collection's frontmatter schema in JSON-Schema form.
	// Empty objects are legal: a collection may define no fields.
	Schema json.RawMessage `json:"schema"`
	// EntryPaths are the collection's content files, project-relative
	// (src/content/posts/hello.json), sorted by the dump script.
	EntryPaths []string `json:"entry_paths"`
}

// ContentSchemaDump is the cached per-site dump of the site's content
// collections (site_content_schemas, migration 000133). One row per site,
// refreshed on every save and on the explicit refresh endpoint.
type ContentSchemaDump struct {
	Collections []ContentCollection
	DumpedAt    time.Time
}

// ContentSchemaRepository caches the schema dump per site.
type ContentSchemaRepository interface {
	// GetContentSchema returns the site's cached dump; ErrContentSchemaMissing
	// when the site has never been dumped.
	GetContentSchema(ctx context.Context, siteID uuid.UUID) (*ContentSchemaDump, error)
	// PutContentSchema upserts the site's cached dump.
	PutContentSchema(ctx context.Context, siteID uuid.UUID, dump *ContentSchemaDump) error
}

// ErrContentSchemaMissing is returned when no dump exists yet — callers
// refresh rather than treat it as a hard failure.
var ErrContentSchemaMissing = errors.New("site content schema dump is missing")

// SaveContentEntryInput carries one CMS save: which collection, which file
// inside it (collection-relative, validated against traversal; the project-
// relative shape entry_paths carries is normalised to that first), and the
// entry data. The service validates the data against the collection's
// schema in the environment, writes the file, and — when the site has a
// Git repository linked — auto-commits and pushes (decision 4).
type SaveContentEntryInput struct {
	Collection string
	Path       string
	Data       json.RawMessage
	CreatedBy  *uuid.UUID
}
