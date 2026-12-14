package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
)

// The HTTP contract of "regenerate": one POST with no body, whose whole payload
// is the route's own ids, answering either 200 (the turn was replayed) or 409
// with a code the UI can branch on (nothing to replay / still answering). The
// service's behavior is pinned in internal/service/agent; here only the wiring
// and the status mapping matter.

// regenerateMemberID is the project_members.id the fake member repo resolves the
// caller to, so a test can assert what the handler forwarded as memberID.
var regenerateMemberID = uuid.New()

// newRegenerateRouter mounts both regenerate endpoints — the project one under
// the same member-resolving shape as its neighbors, the global one on the
// workspace path — so a test can hit either without going through the full
// router (whose guard coverage is asserted in the router package).
func newRegenerateRouter(svc agentdom.Service, subject string) chi.Router {
	h := handler.NewConversationHandler(svc).WithMemberRepo(&fakeMemberRepo{
		findMember: func(_ context.Context, _, _ uuid.UUID) (*projectdom.ProjectMember, error) {
			return &projectdom.ProjectMember{ID: regenerateMemberID}, nil
		},
	})
	r := chi.NewRouter()
	r.Use(claimsMiddleware(subject))
	r.Route("/projects/{projectId}/conversations", func(r chi.Router) {
		r.Post("/{conversationId}/regenerate", h.RegenerateConversation)
	})
	r.Route("/agents/conversations/{conversationId}", func(r chi.Router) {
		r.Post("/regenerate", h.RegenerateGlobalConversation)
	})
	return r
}

type regenerateResp struct {
	Success   bool   `json:"success"`
	ErrorCode string `json:"error_code"`
	Data      struct {
		Message string `json:"message"`
	} `json:"data"`
}

// postRegenerate serves one POST to path. No request body is ever sent: a
// regenerate reads its own input out of the transcript, so anything a client
// could put in a body must be irrelevant.
func postRegenerate(t *testing.T, r chi.Router, path string) (int, regenerateResp) {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var resp regenerateResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}
	return rec.Code, resp
}

func TestRegenerateConversation_Success(t *testing.T) {
	projectID := uuid.New()
	convID := uuid.New()
	var gotProject, gotConv, gotMember uuid.UUID
	svc := &mockAgentSvc{
		regenerateConversation: func(_ context.Context, p, c, m uuid.UUID) error {
			gotProject, gotConv, gotMember = p, c, m
			return nil
		},
	}
	code, resp := postRegenerate(t, newRegenerateRouter(svc, uuid.NewString()),
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/regenerate")

	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %+v", code, resp)
	}
	if resp.Data.Message != "turn restarted" {
		t.Errorf("expected the restart acknowledgement, got %q", resp.Data.Message)
	}
	if gotProject != projectID || gotConv != convID {
		t.Errorf("expected project %s conversation %s, got %s / %s", projectID, convID, gotProject, gotConv)
	}
	if gotMember != regenerateMemberID {
		t.Errorf("expected the caller's resolved member id %s, got %s", regenerateMemberID, gotMember)
	}
}

func TestRegenerateConversation_NoFinishedTurnIs409(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	svc := &mockAgentSvc{
		regenerateConversation: func(_ context.Context, _, _, _ uuid.UUID) error {
			return agentdom.ErrConversationNotRegenerable
		},
	}
	code, resp := postRegenerate(t, newRegenerateRouter(svc, uuid.NewString()),
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/regenerate")

	if code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %+v", code, resp)
	}
	// The UI branches on this exact code: "nothing to regenerate" must not look
	// like "the dialog is still answering".
	if resp.ErrorCode != "AGENT_CONVERSATION_NOT_REGENERABLE" {
		t.Errorf("expected AGENT_CONVERSATION_NOT_REGENERABLE, got %q", resp.ErrorCode)
	}
}

func TestRegenerateConversation_StillAnsweringIs409Busy(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	svc := &mockAgentSvc{
		regenerateConversation: func(_ context.Context, _, _, _ uuid.UUID) error {
			return agentdom.ErrConversationBusy
		},
	}
	code, resp := postRegenerate(t, newRegenerateRouter(svc, uuid.NewString()),
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/regenerate")

	if code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %+v", code, resp)
	}
	if resp.ErrorCode != "AGENT_CONVERSATION_BUSY" {
		t.Errorf("expected AGENT_CONVERSATION_BUSY, got %q", resp.ErrorCode)
	}
}

func TestRegenerateConversation_UnknownConversationIs404(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	svc := &mockAgentSvc{
		regenerateConversation: func(_ context.Context, _, _, _ uuid.UUID) error {
			return agentdom.ErrConversationNotFound
		},
	}
	code, _ := postRegenerate(t, newRegenerateRouter(svc, uuid.NewString()),
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/regenerate")

	if code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", code)
	}
}

func TestRegenerateConversation_MalformedConversationIDIs400(t *testing.T) {
	projectID := uuid.New()
	svc := &mockAgentSvc{
		regenerateConversation: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
			t.Error("service must not be reached when the route id doesn't parse")
			return nil
		},
	}
	code, _ := postRegenerate(t, newRegenerateRouter(svc, uuid.NewString()),
		"/projects/"+projectID.String()+"/conversations/not-a-uuid/regenerate")

	if code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", code)
	}
}

func TestRegenerateGlobalConversation_ForwardsCallerID(t *testing.T) {
	convID := uuid.New()
	callerID := uuid.New()
	var gotConv, gotActor uuid.UUID
	svc := &mockAgentSvc{
		regenerateGlobalConversation: func(_ context.Context, id, actorAccountID uuid.UUID) error {
			gotConv, gotActor = id, actorAccountID
			return nil
		},
	}
	code, _ := postRegenerate(t, newRegenerateRouter(svc, callerID.String()),
		"/agents/conversations/"+convID.String()+"/regenerate")

	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if gotConv != convID {
		t.Errorf("expected conversation %s, got %s", convID, gotConv)
	}
	if gotActor != callerID {
		t.Errorf("the actor must always be the authenticated caller %s, got %s", callerID, gotActor)
	}
}

func TestRegenerateGlobalConversation_NoFinishedTurnIs409(t *testing.T) {
	convID := uuid.New()
	svc := &mockAgentSvc{
		regenerateGlobalConversation: func(_ context.Context, _, _ uuid.UUID) error {
			return agentdom.ErrConversationNotRegenerable
		},
	}
	code, resp := postRegenerate(t, newRegenerateRouter(svc, uuid.NewString()),
		"/agents/conversations/"+convID.String()+"/regenerate")

	if code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %+v", code, resp)
	}
	if resp.ErrorCode != "AGENT_CONVERSATION_NOT_REGENERABLE" {
		t.Errorf("expected AGENT_CONVERSATION_NOT_REGENERABLE, got %q", resp.ErrorCode)
	}
}
