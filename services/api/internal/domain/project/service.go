package projectdom

import (
	"context"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
)

// CreateProjectInput carries fields required to create a new project.
type CreateProjectInput struct {
	Name         string
	Description  string
	TaskIDPrefix string
	Settings     map[string]any
	CreatedBy    *uuid.UUID
	// Type is the requested project kind; empty means ProjectTypeStandard. Only
	// a super admin may ask for ProjectTypeSite (the handler enforces it), and
	// that kind switches the sites module on for the new project.
	Type string
}

// UpdateProjectInput carries mutable project fields.
type UpdateProjectInput struct {
	Name         string
	Description  string
	TaskIDPrefix string
	Settings     map[string]any
}

// UpdateAccessInput is the super-admin write over a project's kind and the
// sites module flag. A nil half leaves that column as it is.
type UpdateAccessInput struct {
	Type         *string
	SitesEnabled *bool
}

// Service is the combined project management service contract.
// It composes the per-concern sub-interfaces.
type Service interface {
	ProjectService
	MemberService
}

// ProjectService defines project CRUD use cases.
type ProjectService interface {
	List(ctx context.Context, page, pageSize int) ([]*Project, int64, error)
	// ListAccessible returns only the projects the given user is a member of.
	ListAccessible(ctx context.Context, accountID uuid.UUID, page, pageSize int) ([]*Project, int64, error)
	GetByID(ctx context.Context, id uuid.UUID) (*Project, error)
	Create(ctx context.Context, in CreateProjectInput) (*Project, error)
	Update(ctx context.Context, id uuid.UUID, in UpdateProjectInput) (*Project, error)
	Delete(ctx context.Context, id uuid.UUID) error

	// The super-admin half of the surface — UpdateAccess (the project's kind and
	// the sites module flag) and the cross-project allow-list — deliberately
	// stays off this interface, following the WithProjectJevConfigService and
	// WithProjectSectionsService precedent: the handler and the gates name the
	// methods they need through narrow interfaces, so the cached wrapper and the
	// mocks of projectdom.Service are unaffected. See service/project for the
	// implementations.

	// InitiateAvatarUpload starts an avatar upload for the project and
	// returns a presigned upload session.
	InitiateAvatarUpload(ctx context.Context, projectID uuid.UUID, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error)
	// CompleteAvatarUpload finishes an avatar upload, replacing any previous avatar.
	CompleteAvatarUpload(ctx context.Context, projectID, fileID uuid.UUID) (*Project, error)
	// RemoveAvatar clears the project's avatar, deleting the underlying objects.
	RemoveAvatar(ctx context.Context, projectID uuid.UUID) (*Project, error)
}
