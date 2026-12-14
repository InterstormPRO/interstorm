package settingsdom

import (
	"context"

	"github.com/google/uuid"

	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
)

// Service defines the workspace branding use-case contract. Logo and
// favicon uploads share one Initiate/Complete/Remove implementation
// parameterized by ImageSlot rather than being duplicated per slot.
//
// Like projectdom/userdom/agentdom's services, this returns the raw entity
// (object-storage keys, not URLs) — resolving keys to presigned display URLs
// via attachmentdom.AvatarService.ResolveAvatarURL is left to the HTTP
// handler, mirroring how every other avatar-bearing resource in this codebase
// resolves URLs at the handler/DTO layer rather than in the service.
type Service interface {
	// Get returns the current workspace settings row. Safe to call for an
	// unauthenticated caller — this backs the public branding endpoint used
	// pre-login and on every page load.
	Get(ctx context.Context) (*WorkspaceSettings, error)

	// InitiateImageUpload starts an upload for the given slot, returning a
	// presigned PUT URL.
	InitiateImageUpload(ctx context.Context, slot ImageSlot, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error)
	// CompleteImageUpload finishes an upload for the given slot, replacing
	// any previous image in that slot, and records updatedBy as the acting
	// user.
	CompleteImageUpload(ctx context.Context, slot ImageSlot, fileID uuid.UUID, updatedBy uuid.UUID) (*WorkspaceSettings, error)
	// RemoveImage clears the given slot, deleting the underlying objects,
	// and records updatedBy as the acting user. A no-op removal (the slot
	// was already empty) leaves UpdatedBy untouched.
	RemoveImage(ctx context.Context, slot ImageSlot, updatedBy uuid.UUID) (*WorkspaceSettings, error)

	// UpdateSettings sets the brand name and the light/dark primary accent
	// colors together. A nil/empty brandName clears the override (falling
	// back to the app default "Interstorm PRO"); a nil light/dark value clears that
	// mode's color override. A non-nil color must be a "#rrggbb" hex string
	// or ErrInvalidColor is returned. A nil feedbackEnabled leaves the
	// feedback setting unchanged.
	UpdateSettings(ctx context.Context, brandName, light, dark *string, feedbackEnabled *bool, updatedBy uuid.UUID) (*WorkspaceSettings, error)

	// UpdateCostDisplay sets the three cost-display modifiers together: the one
	// currency every member sees, the dollar markup and the ruble purchase rate.
	// Every rejected input comes back as an apierr BAD_REQUEST naming the field,
	// so the admin form can show it verbatim: an unknown currency, a factor or
	// rate outside its bounds, and RUB chosen while rubPerUSD is nil. A nil rate
	// is legal alongside USD and clears the stored one — like every other PUT in
	// this API, the request body is the whole new state of the section.
	UpdateCostDisplay(ctx context.Context, currency CostCurrency, usdFactor float64, rubPerUSD *float64, updatedBy uuid.UUID) (*WorkspaceSettings, error)

	// UpdateAttachmentLimits sets the human-upload limits together: the refused
	// extension list, the per-file ceiling and the per-message count and volume
	// caps, and the direct-to-store path's own switch and ceiling (migration
	// 000119). Like every other PUT in this API the body is the whole new state of
	// the section, so an empty extension list means "no blacklist configured"
	// rather than "leave it alone". Anything outside the documented bounds comes
	// back as an apierr BAD_REQUEST naming the field; an extension that is not
	// purely alphanumeric is refused the same way, because the value is matched
	// against a file name.
	UpdateAttachmentLimits(ctx context.Context, in AttachmentLimitsInput, updatedBy uuid.UUID) (*WorkspaceSettings, error)
}

// AttachmentLimitsInput is one whole write of the upload-limits section. A
// struct rather than six positional parameters: three of the values are byte
// counts and one is a flag, and a call site that swapped two of them would still
// compile while silently raising what a person may upload into a sandbox.
type AttachmentLimitsInput struct {
	BlockedExtensions     []string
	MaxFileBytes          int64
	MaxFilesPerTurn       int
	MaxTurnBytes          int64
	PresignedEnabled      bool
	PresignedMaxFileBytes int64
}
