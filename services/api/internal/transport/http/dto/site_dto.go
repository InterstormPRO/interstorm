package dto

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	sitedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/site"
)

// =========================================================================
// Site DTOs (the Sites section — Astro sites of a project)
// =========================================================================

// SiteResponse is the public view of a site. environment_id is nil until
// provisioning has created the site's static environment, repository_id
// stays nil while no Git repository is linked, and error_message carries
// the provisioning failure when status is "error".
type SiteResponse struct {
	ID            uuid.UUID  `json:"id"`
	ProjectID     uuid.UUID  `json:"project_id"`
	Name          string     `json:"name"`
	Slug          string     `json:"slug"`
	Starter       string     `json:"starter"`
	RepositoryID  *uuid.UUID `json:"repository_id"`
	EnvironmentID *uuid.UUID `json:"environment_id"`
	Status        string     `json:"status"`
	// IngestNodeID names the automation webhook trigger node that receives
	// this site's form submissions (leads); nil until the leads slice wires
	// it at creation.
	IngestNodeID *uuid.UUID `json:"ingest_node_id"`
	ErrorMessage *string    `json:"error_message"`
	CreatedBy    *uuid.UUID `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// CreateSiteRequest is the body for POST /projects/:projectId/sites. Slug
// is required (the wizard collects it from the name, the agent API sends
// it explicitly); Starter is optional — the service defaults it to Astro's
// minimal; RepositoryID is optional, a site can be scaffolded before a
// repository is linked.
type CreateSiteRequest struct {
	Name         string     `json:"name" binding:"required"`
	Slug         string     `json:"slug" binding:"required"`
	Starter      string     `json:"starter"`
	RepositoryID *uuid.UUID `json:"repository_id"`
}

// UpdateSiteRequest is the body for PATCH /projects/:projectId/sites/:siteId.
// A nil Name leaves the name unchanged. RepositoryID is a double pointer so
// the three JSON shapes stay distinct: absent (key omitted — unchanged),
// null (explicitly unlink the repository) and a uuid (link it).
type UpdateSiteRequest struct {
	Name         *string     `json:"name"`
	RepositoryID **uuid.UUID `json:"repository_id"`
}

// SiteFromEntity maps a Site entity to SiteResponse.
func SiteFromEntity(s *sitedom.Site) SiteResponse {
	return SiteResponse{
		ID:            s.ID,
		ProjectID:     s.ProjectID,
		Name:          s.Name,
		Slug:          s.Slug,
		Starter:       s.Starter,
		RepositoryID:  s.RepositoryID,
		EnvironmentID: s.EnvironmentID,
		Status:        s.Status,
		IngestNodeID:  s.IngestNodeID,
		ErrorMessage:  s.ErrorMessage,
		CreatedBy:     s.CreatedBy,
		CreatedAt:     s.CreatedAt,
		UpdatedAt:     s.UpdatedAt,
	}
}

// -------------------------------------------------------------------------
// Content DTOs (the CMS editor over the site's Astro content collections)
// -------------------------------------------------------------------------

// ContentCollectionResponse is one content collection as the CMS editor
// sees it: the collection's Zod schema dumped into JSON-Schema form (the
// editor renders its forms from it) plus the entry file list — paths
// relative to the project root, sorted.
type ContentCollectionResponse struct {
	Name       string          `json:"name"`
	Schema     json.RawMessage `json:"schema"`
	EntryPaths []string        `json:"entry_paths"`
}

// ContentEntryResponse is one content entry read live from the site's
// environment — the file's JSON payload / markdown frontmatter.
type ContentEntryResponse struct {
	Collection string          `json:"collection"`
	Path       string          `json:"path"`
	Data       json.RawMessage `json:"data"`
}

// SaveContentEntryRequest is the body for PUT .../content/:collection/entry.
// Path is collection-relative ("hello-world.json", "posts/2026/intro.md");
// Data is the entry payload — a JSON object for .json entries, the
// frontmatter fields for markdown — validated against the collection's
// real schema inside the environment before the file is written.
type SaveContentEntryRequest struct {
	Path string          `json:"path" binding:"required"`
	Data json.RawMessage `json:"data"`
}

// ContentCollectionFromEntity maps a ContentCollection to its response view.
func ContentCollectionFromEntity(c sitedom.ContentCollection) ContentCollectionResponse {
	paths := c.EntryPaths
	if paths == nil {
		paths = []string{}
	}
	return ContentCollectionResponse{Name: c.Name, Schema: c.Schema, EntryPaths: paths}
}
