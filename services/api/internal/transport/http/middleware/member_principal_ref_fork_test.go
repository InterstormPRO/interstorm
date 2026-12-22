package middleware

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// stubMemberErrRepo serves one fixed error from FindMemberByID; every other
// method of the interface is unreachable because the lookup only calls this one.
type stubMemberErrRepo struct {
	projectdom.MemberRepository
	err error
}

func (s stubMemberErrRepo) FindMemberByID(context.Context, uuid.UUID) (*projectdom.ProjectMember, error) {
	return nil, s.err
}

// A task write naming a member that does not exist must answer exactly as it
// does for a member of another project, otherwise the authorization layer
// answers the probe "does this member id exist" before the service ever runs.
func TestMemberRepoLookup_UnknownMemberMatchesTheTaskRefError(t *testing.T) {
	missing := MemberRepoLookup{Repo: stubMemberErrRepo{err: projectdom.ErrMemberNotFound}}
	_, err := missing.MemberPrincipalID(t.Context(), uuid.New())
	if !errors.Is(err, taskdom.ErrTaskRefNotInProject) {
		t.Fatalf("unknown member: got %v, want ErrTaskRefNotInProject", err)
	}

	// The task service answers the same way for a member of another project, so
	// both layers are indistinguishable from the client side.
	foreign := MemberRepoLookup{Repo: stubMemberErrRepo{err: taskdom.ErrTaskRefNotInProject}}
	if _, err := foreign.MemberPrincipalID(t.Context(), uuid.New()); !errors.Is(err, taskdom.ErrTaskRefNotInProject) {
		t.Fatalf("foreign member: got %v, want ErrTaskRefNotInProject", err)
	}

	// An unrelated repository failure is not folded into that answer: it stays
	// an internal error rather than a claim about the member.
	db := errors.New("db down")
	broken := MemberRepoLookup{Repo: stubMemberErrRepo{err: db}}
	if _, err := broken.MemberPrincipalID(t.Context(), uuid.New()); !errors.Is(err, db) {
		t.Fatalf("repository failure: got %v, want it unchanged", err)
	}
}
