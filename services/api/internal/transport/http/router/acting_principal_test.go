package router

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	accountdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/account"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	apikeydom "github.com/InterstormPRO/interstorm/services/api/internal/domain/apikey"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
	jwttoken "github.com/InterstormPRO/interstorm/services/api/internal/platform/token"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
	httpmw "github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

type staticAPIKeyAuthenticator struct {
	key *apikeydom.APIKey
}

func (s staticAPIKeyAuthenticator) Authenticate(context.Context, string) (*apikeydom.APIKey, error) {
	return s.key, nil
}

type staticConversationLookup struct {
	conv *agentdom.AgentConversation
}

func (s staticConversationLookup) FindConversationByID(context.Context, uuid.UUID) (*agentdom.AgentConversation, error) {
	return s.conv, nil
}

// recordingProjectSvc records which listing path ListProjects picked, so the
// test can tell whether the handler judged the agent or the conversation user.
type recordingProjectSvc struct {
	stubProjectSvc
	listCalls           int
	listAccessibleCalls int
	accessibleAccountID uuid.UUID
}

func (s *recordingProjectSvc) List(context.Context, int, int) ([]*projectdom.Project, int64, error) {
	s.listCalls++
	return nil, 0, nil
}

func (s *recordingProjectSvc) ListAccessible(_ context.Context, accountID uuid.UUID, _ int, _ int) ([]*projectdom.Project, int64, error) {
	s.listAccessibleCalls++
	s.accessibleAccountID = accountID
	return nil, 0, nil
}

// principalGrantStore grants global projects:read to the agent only, never to
// the user: the pre-fix behavior would let the agent's grant leak the full
// project list to the user.
type principalGrantStore struct {
	agentID uuid.UUID
}

func (s *principalGrantStore) ListGrants(_ context.Context, p iam.Principal) ([]iam.Grant, error) {
	if p.Type == "agent" && p.ID == s.agentID.String() {
		return roleGrants([]iam.Action{iam.ActionProjectsRead}, nil), nil
	}
	return nil, nil
}

func newActingRouter(t *testing.T, agentID uuid.UUID, lookup httpmw.ConversationLookup, svc projectdom.Service) http.Handler {
	t.Helper()

	authorizer := newTestIAM(&principalGrantStore{agentID: agentID})
	deps := Deps{
		TokenManager: jwttoken.New("test-secret", 15*time.Minute, 24*time.Hour),
		APIKeyAuth: staticAPIKeyAuthenticator{key: &apikeydom.APIKey{
			ID:          uuid.New(),
			AccountID:   agentID,
			AccountKind: accountdom.KindAgent,
		}},
		IAM:           authorizer,
		Health:        handler.NewHealthHandler(),
		Project:       handler.NewProjectHandler(svc, authorizer),
		Conversations: lookup,
		Log:           slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	return New(deps)
}

func TestProjectsRoute_AgentBoundToConversationUser(t *testing.T) {
	agentID := uuid.New()
	userID := uuid.New()
	conversationID := uuid.New()
	lookup := staticConversationLookup{conv: &agentdom.AgentConversation{
		ID:             conversationID,
		AgentID:        agentID,
		ProjectID:      uuid.Nil,
		ActorAccountID: &userID,
	}}

	t.Run("agent without conversation header is forbidden", func(t *testing.T) {
		svc := &recordingProjectSvc{}
		r := newActingRouter(t, agentID, lookup, svc)

		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects", nil)
		req.Header.Set("X-API-Key", "agent-key")
		r.ServeHTTP(w, req)

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d (%s), want 403", w.Code, w.Body.String())
		}
		if svc.listCalls != 0 || svc.listAccessibleCalls != 0 {
			t.Fatalf("project service should not be called, got list=%d accessible=%d", svc.listCalls, svc.listAccessibleCalls)
		}
	})

	t.Run("global conversation acts as its user, not the agent", func(t *testing.T) {
		svc := &recordingProjectSvc{}
		r := newActingRouter(t, agentID, lookup, svc)

		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects", nil)
		req.Header.Set("X-API-Key", "agent-key")
		req.Header.Set(httpmw.ConversationHeader, conversationID.String())
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d (%s), want 200", w.Code, w.Body.String())
		}
		if svc.listCalls != 0 {
			t.Fatalf("agent's global projects:read was used: List called %d time(s)", svc.listCalls)
		}
		if svc.listAccessibleCalls != 1 || svc.accessibleAccountID != userID {
			t.Fatalf("ListAccessible calls=%d account=%v, want 1 call with user %v", svc.listAccessibleCalls, svc.accessibleAccountID, userID)
		}
	})

	t.Run("project conversation keeps the agent principal", func(t *testing.T) {
		svc := &recordingProjectSvc{}
		projectConv := staticConversationLookup{conv: &agentdom.AgentConversation{
			ID:        conversationID,
			AgentID:   agentID,
			ProjectID: uuid.New(),
		}}
		r := newActingRouter(t, agentID, projectConv, svc)

		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/projects", nil)
		req.Header.Set("X-API-Key", "agent-key")
		req.Header.Set(httpmw.ConversationHeader, conversationID.String())
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d (%s), want 200", w.Code, w.Body.String())
		}
		if svc.listCalls != 1 || svc.listAccessibleCalls != 0 {
			t.Fatalf("project conversation should judge the agent: list=%d accessible=%d", svc.listCalls, svc.listAccessibleCalls)
		}
	})
}
