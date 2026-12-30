// Package projectdom defines the project aggregate and its domain contracts.
package projectdom

import (
	"time"

	"github.com/google/uuid"
)

// Project is the core project aggregate.
type Project struct {
	ID           uuid.UUID
	Name         string
	Description  string
	TaskIDPrefix string
	Settings     map[string]any
	// Type is the project's kind (migration 000155): ProjectTypeStandard or
	// ProjectTypeSite. Only a super admin assigns it, on creation or afterwards.
	// 'site' is a label rather than a different container: every other section
	// (tasks, documents, chats, agents, automations) works exactly as in a
	// standard project, and assigning it switches the sites module on once.
	Type string
	// SitesEnabled is the hard gate of the sites module (migration 000155):
	// false refuses the project's site API and MCP calls, while an already
	// published site keeps serving and keeps receiving form submissions. A
	// super admin writes it; assigning the site type sets it true once, and the
	// flag stays independent afterwards (a site can be paused without losing
	// its type).
	SitesEnabled bool
	// JevAPIKeySecret is this project's Jev (AI decision API) API key,
	// encrypted at rest (see 000060_add_jev_integration.sql) — empty
	// means the project hasn't configured Jev. JevBaseURL/JevModel are
	// plain and optional; empty means "use platform/jev's TypeSafe
	// defaults". See service/project's encryptJevKey/decryptJevKey and
	// platform/jev.New's doc comment for how a third-party
	// provider (e.g. OpenJev, https://openjev.sh/docs) overrides these.
	JevAPIKeySecret string
	JevBaseURL      string
	JevModel        string
	// AvatarKey and AvatarThumbKey are object-storage keys for the two
	// server-generated avatar variants (256x256 full, 64x64 thumb). Both nil
	// when no avatar has been uploaded. See attachmentdom.AvatarService.
	AvatarKey      *string
	AvatarThumbKey *string
	CreatedBy      *uuid.UUID
	CreatedAt      time.Time
	DeletedAt      *time.Time // non-nil = soft-deleted
}

// The project kinds Project.Type takes (migration 000155). A project with no
// stored kind reads as ProjectTypeStandard, which is the column's default.
const (
	ProjectTypeStandard = "standard"
	ProjectTypeSite     = "site"
)

// IsSiteType reports whether the project carries the site kind. An empty Type
// is the pre-migration shape of a standard project.
func (p *Project) IsSiteType() bool {
	return p != nil && p.Type == ProjectTypeSite
}
