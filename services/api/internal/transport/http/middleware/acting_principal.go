package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	accountdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/account"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// ConversationHeader names the conversation an agent request is acting in.
// Agent-runner sets INTERSTORM_CONVERSATION_ID in the MCP server's environment
// and every MCP API client forwards it here.
const ConversationHeader = "X-Interstorm-Conversation-Id"

// effectivePrincipalContextKey stores the acting principal a request is
// authorized as, when it differs from the authenticated one.
type effectivePrincipalContextKey struct{}

// EffectivePrincipalFrom returns the principal the request acts as: the human
// user behind an agent's project-less conversation, or the authenticated
// principal otherwise.
func EffectivePrincipalFrom(r *http.Request) (Principal, bool) {
	return EffectivePrincipalFromContext(r.Context())
}

// EffectivePrincipalFromContext is EffectivePrincipalFrom for a bare context.
func EffectivePrincipalFromContext(ctx context.Context) (Principal, bool) {
	if p, ok := ctx.Value(effectivePrincipalContextKey{}).(Principal); ok {
		return p, true
	}
	return PrincipalFromContext(ctx)
}

// WithEffectivePrincipal returns a context carrying p as the acting principal.
// Use in tests to simulate a request bound to a conversation's user.
func WithEffectivePrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, effectivePrincipalContextKey{}, p)
}

// RequireConversationActor binds an agent API-key caller to the conversation
// it names, and through it to the human user the conversation belongs to.
// Access to project data must come from that user, never from the agent's own
// memberships: a global agent may be a member of projects the user chatting
// with it cannot see.
//
// Non-agent callers pass through unchanged. An agent request must name a
// conversation it owns; a project-less conversation makes its actor account
// the effective principal for every downstream gate and handler. Project
// conversations keep the agent principal, since their trigger may be an
// automation with no human behind it.
func RequireConversationActor(lookup ConversationLookup) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r, ok := EnforceConversationActor(w, r, lookup)
			if !ok {
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// EnforceConversationActor is RequireConversationActor as a plain function.
func EnforceConversationActor(w http.ResponseWriter, r *http.Request, lookup ConversationLookup) (*http.Request, bool) {
	p, ok := PrincipalFrom(r)
	if !ok {
		// Unauthenticated requests are Authn's to answer (OptionalAuthn lets
		// them through by design).
		return r, true
	}
	if p.Kind != accountdom.KindAgent {
		return r, true
	}

	raw := strings.TrimSpace(r.Header.Get(ConversationHeader))
	if raw == "" {
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "agent request must name the conversation it acts in"))
		return r, false
	}
	convID, err := uuid.Parse(raw)
	if err != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "agent request must name the conversation it acts in"))
		return r, false
	}
	if lookup == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "conversation lookup not configured"))
		return r, false
	}
	c, err := lookup.FindConversationByID(r.Context(), convID)
	if err != nil {
		if errors.Is(err, agentdom.ErrConversationNotFound) {
			presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "conversation is not available to this agent"))
			return r, false
		}
		presenter.Error(w, r, err)
		return r, false
	}
	if c == nil || c.DeletedAt != nil {
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "conversation is not available to this agent"))
		return r, false
	}
	owns := c.AgentID == p.AccountID ||
		(c.EscalatedAgentID != nil && *c.EscalatedAgentID == p.AccountID)
	if !owns {
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "conversation is not available to this agent"))
		return r, false
	}
	if c.ProjectID != uuid.Nil {
		return r, true
	}
	if c.ActorAccountID == nil || *c.ActorAccountID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "conversation has no acting user"))
		return r, false
	}

	actor := Principal{
		AccountID: *c.ActorAccountID,
		Kind:      accountdom.KindUser,
		Method:    p.Method,
	}
	ctx := context.WithValue(r.Context(), effectivePrincipalContextKey{}, actor)
	ctx = events.WithRequestActor(ctx, actor.AccountID, events.OriginUser)
	return r.WithContext(ctx), true
}
