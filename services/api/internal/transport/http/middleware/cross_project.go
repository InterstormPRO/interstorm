package middleware

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// CrossProjectGate decides whether a request acting inside one project may write
// tasks in another. The project service answers it from the super admin's
// allow-list (project_cross_access, migration 000155); only a project of the
// site kind is bound by the list, so the gate's answer for every other project
// is the one it gave before the list existed.
type CrossProjectGate interface {
	EnsureCrossProject(ctx context.Context, projectID, targetProjectID uuid.UUID, op string) error
}

// RequireCrossProjectTasks bounds an agent's task writes by the project its
// conversation lives in.
//
// The route's action gate and this one answer different questions, which is why
// a request needs both. IAM asks whether the caller may write tasks in the
// project the URL addresses — an agent invited into that project passes. The
// allow-list asks whether the project the agent is acting for is allowed to send
// work there at all — an agent with broad role bindings but no grant fails. The
// second question only exists for a request that arrives through a project
// conversation, so a request with no origin (a human at the keyboard, a service
// account, a global chat) is untouched by this gate: its reach is its own
// principal's, exactly as before.
//
// Refusal is 403 CROSS_PROJECT_ACCESS_DENIED, the same code the lead-intake
// routing answers with: to whoever is allowed to see either, it is one fact about
// a project pair. An unwired gate still answers that fact for itself rather than
// assuming it, so it refuses with 500 once a decision is actually due.
func RequireCrossProjectTasks(gate CrossProjectGate, projectParam string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin, ok := ConversationOriginFrom(r)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			id, err := urlUUID(r, projectParam, "project")
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			target := uuid.MustParse(id)
			if target == origin {
				next.ServeHTTP(w, r)
				return
			}
			if gate == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}
			if err := gate.EnsureCrossProject(r.Context(), origin, target, projectdom.CrossOpTasks); err != nil {
				if errors.Is(err, projectdom.ErrCrossProjectNotAllowed) {
					presenter.Error(w, r, apierr.New(apierr.CodeCrossProjectAccessDenied,
						"the acting project may not write tasks in this project"))
					return
				}
				presenter.Error(w, r, err)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
