package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
)

// newChatDialogsRouter wires both dialog surfaces behind claims for a fresh
// random caller:
//
//	GET|POST /projects/{projectId}/chat/dialogs — project-shared dialogs
//	GET|POST /agents/chat/dialogs               — workspace-private dialogs
func newChatDialogsRouter(svc agentdom.Service) chi.Router {
	h := handler.NewConversationHandler(svc).WithMemberRepo(&fakeMemberRepo{
		findMember: func(_ context.Context, _, _ uuid.UUID) (*projectdom.ProjectMember, error) {
			return &projectdom.ProjectMember{ID: uuid.New()}, nil
		},
	})
	r := chi.NewRouter()
	r.Use(claimsMiddleware(uuid.NewString()))
	r.Route("/projects/{projectId}/chat/dialogs", func(r chi.Router) {
		r.Get("/", h.ListChatDialogs)
		r.Post("/", h.CreateChatDialog)
	})
	r.Route("/agents/chat/dialogs", func(r chi.Router) {
		r.Get("/", h.ListGlobalChatDialogs)
		r.Post("/", h.CreateGlobalChatDialog)
	})
	return r
}

// createDialogResp decodes the standard envelope around a single conversation.
type createDialogResp struct {
	Success bool           `json:"success"`
	Data    map[string]any `json:"data"`
	Code    string         `json:"error_code"`
}

func doCreateChatDialog(t *testing.T, svc agentdom.Service, projectID, body string) (*httptest.ResponseRecorder, createDialogResp) {
	t.Helper()
	r := newChatDialogsRouter(svc)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/projects/"+projectID+"/chat/dialogs/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	var resp createDialogResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}
	return rec, resp
}

// ---------------------------------------------------------------------------
// Legacy lists must exclude dialogs
// ---------------------------------------------------------------------------

func TestListConversations_ExcludesChatSourceChannel(t *testing.T) {
	var got agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			got = filter
			return nil, false, nil
		},
	}
	rec, _ := doListConversations(t, svc, uuid.New().String(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !slices.Equal(got.ExcludeSourceChannels, []string{agentdom.SourceChannelChat}) {
		t.Errorf("expected legacy list to exclude %q, got %v", agentdom.SourceChannelChat, got.ExcludeSourceChannels)
	}
	if len(got.SourceChannels) != 0 {
		t.Errorf("expected legacy list to leave SourceChannels unset, got %v", got.SourceChannels)
	}
}

func TestListGlobalConversations_ExcludesChatSourceChannel(t *testing.T) {
	var got agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listGlobalConversations: func(_ context.Context, _ uuid.UUID, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			got = filter
			return nil, false, nil
		},
	}
	r := newGlobalConversationsListRouter(svc, uuid.NewString())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/conversations", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !slices.Equal(got.ExcludeSourceChannels, []string{agentdom.SourceChannelChat}) {
		t.Errorf("expected legacy global list to exclude %q, got %v", agentdom.SourceChannelChat, got.ExcludeSourceChannels)
	}
}

// ---------------------------------------------------------------------------
// Listing dialogs
// ---------------------------------------------------------------------------

func TestListChatDialogs_PinsChatSourceChannelAndProject(t *testing.T) {
	projectID := uuid.New()
	var got agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			got = filter
			return nil, false, nil
		},
	}
	r := newChatDialogsRouter(svc)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/projects/"+projectID.String()+"/chat/dialogs/?page_size=5", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !slices.Equal(got.SourceChannels, []string{agentdom.SourceChannelChat}) {
		t.Errorf("expected SourceChannels [%q], got %v", agentdom.SourceChannelChat, got.SourceChannels)
	}
	if len(got.ExcludeSourceChannels) != 0 {
		t.Errorf("expected dialogs list not to exclude anything, got %v", got.ExcludeSourceChannels)
	}
	if got.ProjectID == nil || *got.ProjectID != projectID {
		t.Errorf("expected ProjectID %s, got %v", projectID, got.ProjectID)
	}
	if got.ViewerMemberID == nil {
		t.Error("expected ViewerMemberID to be resolved from the caller's membership")
	}
}

func TestListGlobalChatDialogs_PinsChatSourceChannel(t *testing.T) {
	callerID := uuid.New()
	var gotActor uuid.UUID
	var got agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listGlobalConversations: func(_ context.Context, actorAccountID uuid.UUID, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotActor, got = actorAccountID, filter
			return nil, false, nil
		},
	}
	r := newChatDialogsRouter(svc)
	// claimsMiddleware above uses a random subject, so assert against the
	// resolved actor rather than a fixed value, and that the handler never
	// lets a client-supplied project scope through.
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/agents/chat/dialogs/?project_id="+callerID.String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotActor == uuid.Nil {
		t.Error("expected the caller's account id to be resolved")
	}
	if !slices.Equal(got.SourceChannels, []string{agentdom.SourceChannelChat}) {
		t.Errorf("expected SourceChannels [%q], got %v", agentdom.SourceChannelChat, got.SourceChannels)
	}
	if got.ProjectID != nil {
		t.Errorf("expected handler to leave ProjectID unset, got %v", got.ProjectID)
	}
}

// ---------------------------------------------------------------------------
// Creating dialogs
// ---------------------------------------------------------------------------

func TestCreateChatDialog_CreatesSharedDialog(t *testing.T) {
	projectID := uuid.New()
	agentID := uuid.New()
	var (
		gotProject, gotAgent, gotMember uuid.UUID
		gotTitle, gotMessage            string
		gotOnBusy                       string
		gotCodeInterpreter              bool
	)
	svc := &mockAgentSvc{
		createChatDialog: func(_ context.Context, p, a, m uuid.UUID, title, message string, _ []agentdom.ContextItemRef, codeInterpreter bool, onBusy string) (*agentdom.AgentConversation, error) {
			gotProject, gotAgent, gotMember = p, a, m
			gotTitle, gotMessage, gotOnBusy = title, message, onBusy
			gotCodeInterpreter = codeInterpreter
			return &agentdom.AgentConversation{
				ID:              uuid.New(),
				AgentID:         a,
				ProjectID:       p,
				SourceChannel:   agentdom.SourceChannelChat,
				Title:           &title,
				CodeInterpreter: codeInterpreter,
			}, nil
		},
	}
	body := `{"agent_id":"` + agentID.String() + `","title":"  План релиза  ","message":"  Привет, помоги с планом  ","code_interpreter":true,"on_busy":"queue"}`
	rec, resp := doCreateChatDialog(t, svc, projectID.String(), body)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotProject != projectID || gotAgent != agentID {
		t.Errorf("expected project %s agent %s, got %s/%s", projectID, agentID, gotProject, gotAgent)
	}
	if gotMember == uuid.Nil {
		t.Error("expected the caller's member id to be resolved")
	}
	if gotTitle != "План релиза" {
		t.Errorf("expected trimmed title %q, got %q", "План релиза", gotTitle)
	}
	if gotMessage != "Привет, помоги с планом" {
		t.Errorf("expected trimmed message, got %q", gotMessage)
	}
	if gotOnBusy != "queue" {
		t.Errorf("expected on_busy to pass through, got %q", gotOnBusy)
	}
	if !gotCodeInterpreter {
		t.Error("expected code_interpreter to pass through")
	}
	if resp.Data["code_interpreter"] != true {
		t.Errorf("expected response code_interpreter true, got %v", resp.Data["code_interpreter"])
	}
	if resp.Data["source_channel"] != agentdom.SourceChannelChat {
		t.Errorf("expected response source_channel %q, got %v", agentdom.SourceChannelChat, resp.Data["source_channel"])
	}
	if resp.Data["project_id"] != projectID.String() {
		t.Errorf("expected response project_id %s, got %v", projectID, resp.Data["project_id"])
	}
}

func TestCreateGlobalChatDialog_CreatesPrivateDialog(t *testing.T) {
	agentID := uuid.New()
	var (
		gotAgent, gotActor uuid.UUID
		gotMessage         string
	)
	svc := &mockAgentSvc{
		createGlobalChatDialog: func(_ context.Context, a, actor uuid.UUID, _ string, message string, _ []agentdom.ContextItemRef, _ bool, _ string) (*agentdom.AgentConversation, error) {
			gotAgent, gotActor, gotMessage = a, actor, message
			return &agentdom.AgentConversation{
				ID:             uuid.New(),
				AgentID:        a,
				ActorAccountID: &actor,
				SourceChannel:  agentdom.SourceChannelChat,
			}, nil
		},
	}
	r := newChatDialogsRouter(svc)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/agents/chat/dialogs/",
		strings.NewReader(`{"agent_id":"`+agentID.String()+`","message":"Привет"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotAgent != agentID {
		t.Errorf("expected agent %s, got %s", agentID, gotAgent)
	}
	if gotActor == uuid.Nil {
		t.Error("expected the caller's account id to be forced server-side")
	}
	if gotMessage != "Привет" {
		t.Errorf("expected message %q, got %q", "Привет", gotMessage)
	}

	var resp createDialogResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response body: %v", err)
	}
	if resp.Data["source_channel"] != agentdom.SourceChannelChat {
		t.Errorf("expected source_channel %q, got %v", agentdom.SourceChannelChat, resp.Data["source_channel"])
	}
	if _, ok := resp.Data["project_id"]; ok {
		t.Errorf("expected no project_id on a workspace dialog, got %v", resp.Data["project_id"])
	}
}

func TestCreateChatDialog_Validation(t *testing.T) {
	longTitle := strings.Repeat("я", handler.MaxConversationTitleLength+1)
	cases := []struct {
		name string
		body string
	}{
		{"missing_agent_id", `{"message":"hi"}`},
		{"malformed_body", `{`},
		{"missing_message", `{"agent_id":"` + uuid.NewString() + `"}`},
		{"whitespace_message", `{"agent_id":"` + uuid.NewString() + `","message":"   \n\t "}`},
		{"title_too_long", `{"agent_id":"` + uuid.NewString() + `","message":"hi","title":"` + longTitle + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &mockAgentSvc{
				createChatDialog: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string, string, []agentdom.ContextItemRef, bool, string) (*agentdom.AgentConversation, error) {
					t.Fatal("service must not be reached for an invalid request")
					return nil, nil
				},
			}
			rec, _ := doCreateChatDialog(t, svc, uuid.NewString(), tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestGlobalChatDialogs_Unauthenticated401s pins the one dialog route whose
// handler reads the caller before decoding anything; the router-level
// TestEveryRouteIsGuarded already covers the 401/403 behaviour of all four
// routes end to end.
func TestGlobalChatDialogs_Unauthenticated401s(t *testing.T) {
	h := handler.NewConversationHandler(&mockAgentSvc{})
	r := chi.NewRouter()
	r.Get("/agents/chat/dialogs", h.ListGlobalChatDialogs)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/chat/dialogs", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 with no claims in context, got %d", rec.Code)
	}
}
