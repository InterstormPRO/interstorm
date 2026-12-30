package projectdom

import "errors"

// Sentinel domain errors for the project aggregate.
var (
	ErrNotFound           = errors.New("project: not found")
	ErrNameTaken          = errors.New("project: name already in use")
	ErrNameInvalid        = errors.New("project: name is empty or invalid")
	ErrPrefixTaken        = errors.New("project: task ID prefix already in use")
	ErrPrefixInvalid      = errors.New("project: task ID prefix must be 1–10 uppercase letters/digits")
	ErrMemberAlreadyAdded = errors.New("project: user is already a member")
	ErrMemberNotFound     = errors.New("project: member not found")
	// ErrInvalidMemberCursor is returned when a client-supplied member list
	// cursor cannot be decoded or no longer points at a member of the project.
	ErrInvalidMemberCursor = errors.New("project: invalid member cursor")
	// ErrAgentNotInvitable is returned when trying to invite a
	// project-scoped agent into a project — only global-scope agents can be
	// invited; a project-scoped agent already belongs to exactly one
	// project by construction.
	ErrAgentNotInvitable = errors.New("project: only global agents can be invited into a project")
	// ErrSectionsInvalid is returned when a section-toggle update names a
	// section outside the supported set (environments, mail) — see
	// Service.UpdateSections. The sites section is not a soft toggle anymore
	// (migration 000155): its module is gated by the super admin's
	// sites_enabled flag, so naming "sites" here is unsupported.
	ErrSectionsInvalid = errors.New("project: unsupported project section")
	// ErrTypeInvalid is returned when a project kind outside ProjectTypeStandard
	// and ProjectTypeSite is written (migration 000155).
	ErrTypeInvalid = errors.New("project: unsupported project type")
	// ErrCrossProjectNotAllowed refuses a cross-project write a site project was
	// not granted: the target project is missing from its allow-list, which only
	// a super admin fills. A project outside the site kind never answers with it
	// — the allow-list does not bind its members' work.
	ErrCrossProjectNotAllowed = errors.New("project: cross-project access is not granted")
)
