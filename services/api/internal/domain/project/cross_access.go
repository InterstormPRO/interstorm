package projectdom

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// CrossAccess is one entry of a project's cross-project allow-list (migration
// 000155): the target project it may act in, and the operation it may perform
// there. Only a super admin grants these, because membership alone would leak:
// a member of a site project is often a member of the target project too, and
// the site's automations and agents would then write tasks there without anyone
// deciding it.
//
// The list gates a site project's reach; it never replaces the IAM check. A
// write needs both the row and the acting account's rights in the target
// project.
type CrossAccess struct {
	ID uuid.UUID
	// ProjectID is the acting project (the one holding the site).
	ProjectID uuid.UUID
	// TargetProjectID is the project it may act in.
	TargetProjectID uuid.UUID
	// Op is one of the CrossOp* constants.
	Op string
	// CreatedBy is the super admin who granted it, for the audit trail.
	CreatedBy *uuid.UUID
	CreatedAt time.Time
}

// CrossOpTasks lets the project create and update tasks in the target project.
// It is the only operation the first cut opens; the shape is per-operation so a
// later one (documents, mail) adds a value rather than a column.
const CrossOpTasks = "tasks"

// ValidCrossOp reports whether op is an operation a grant can name.
func ValidCrossOp(op string) bool {
	return op == CrossOpTasks
}

// CrossAccessRepository persists a project's allow-list.
type CrossAccessRepository interface {
	// ListCrossAccess returns one project's grants, newest first.
	ListCrossAccess(ctx context.Context, projectID uuid.UUID) ([]*CrossAccess, error)
	// GrantCrossAccess inserts one grant; an existing (project, target, op)
	// triple is returned unchanged rather than duplicated.
	GrantCrossAccess(ctx context.Context, grant *CrossAccess) (*CrossAccess, error)
	// RevokeCrossAccess removes one grant (ErrCrossAccessNotFound when the
	// project holds no such row).
	RevokeCrossAccess(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error
	// HasCrossAccess answers whether the project may perform op in the target —
	// the hot-path read the task write paths call.
	HasCrossAccess(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) (bool, error)
}

// CrossProjectTarget is one allow-list entry as a picker sees it: the project the
// caller may write tasks in, named. Deleted targets are left out, so a revoked or
// lost project never offers itself.
type CrossProjectTarget struct {
	ProjectID uuid.UUID
	Name      string
	// Op is the granted operation (CrossOpTasks), kept so a picker can label the
	// entry once a second operation exists.
	Op string
}

// CrossAccessView is the allow-list as the writing surfaces need it: whether the
// list binds this project at all, and the targets it names. A project outside the
// site kind is unconstrained — its members' reach is their own IAM, exactly as
// before the module existed — so its pickers offer every project the caller can
// write in rather than a short list.
type CrossAccessView struct {
	Constrained bool
	Targets     []CrossProjectTarget
}

// CrossProjectGate is the one method every cross-project write path asks the
// project service: may this project perform op in that one. It is a separate
// interface rather than a member of Service because the task and site services
// reach the project only through narrow slices, and a fake of the whole project
// service would make every site test carry allow-list answers.
//
// Both concrete project services satisfy it structurally.
type CrossProjectGate interface {
	// EnsureCrossProject answers ErrCrossProjectNotAllowed when the acting
	// project is of the site kind and holds no grant naming the target.
	EnsureCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error
}

// Cross-access errors.
var (
	// ErrCrossAccessOpInvalid rejects an operation no grant can name.
	ErrCrossAccessOpInvalid = errors.New("project: unsupported cross-project operation")
	// ErrCrossAccessSelf refuses a grant naming the project as its own target:
	// the project's own work needs no allow-list.
	ErrCrossAccessSelf = errors.New("project: a project cannot be granted access to itself")
	// ErrCrossAccessNotFound reports a grant (or a target project) that is not
	// there.
	ErrCrossAccessNotFound = errors.New("project: cross-project grant not found")
	// ErrCrossAccessTargetMissing refuses a grant whose target project does not
	// exist.
	ErrCrossAccessTargetMissing = errors.New("project: cross-project target project not found")
)
