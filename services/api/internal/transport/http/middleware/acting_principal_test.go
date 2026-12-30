package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	accountdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/account"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/authz/iam"
)

type fakeConversationLookup struct {
	conv  *agentdom.AgentConversation
	err   error
	gotID uuid.UUID
}

func (f *fakeConversationLookup) FindConversationByID(_ context.Context, id uuid.UUID) (*agentdom.AgentConversation, error) {
	f.gotID = id
	if f.err != nil {
		return nil, f.err
	}
	return f.conv, nil
}

func withTestPrincipal(p Principal) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, withPrincipal(r, p, nil))
		})
	}
}

type actingProbe struct {
	AuthenticatedID string
	Authenticated   string
	EffectiveID     string
	EffectiveKind   string
	ActorID         string
	AgentID         string
	AgentOK         bool
	IAMType         string
	IAMID           string
	Origin          string
	ActingProject   string
}

func probeActingPrincipal(w http.ResponseWriter, r *http.Request) {
	out := actingProbe{}
	if p, ok := PrincipalFrom(r); ok {
		out.AuthenticatedID = p.AccountID.String()
		out.Authenticated = string(p.Kind)
	}
	if p, ok := EffectivePrincipalFrom(r); ok {
		out.EffectiveID = p.AccountID.String()
		out.EffectiveKind = string(p.Kind)
	}
	if id, ok := ActorIDFromContext(r.Context()); ok {
		out.ActorID = id.String()
	}
	if id, ok := AgentIDFromRequest(r); ok {
		out.AgentID = id.String()
		out.AgentOK = true
	}
	if p, err := IAMPrincipalFrom(r); err == nil {
		out.IAMType = p.Type
		out.IAMID = p.ID
	}
	out.Origin = string(events.RequestOrigin(r.Context()))
	if id, ok := ConversationOriginFrom(r); ok {
		out.ActingProject = id.String()
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func actingRequest(t *testing.T, principal Principal, lookup ConversationLookup, conversationID string) *httptest.ResponseRecorder {
	t.Helper()
	r := chi.NewRouter()
	r.With(
		withTestPrincipal(principal),
		RequireConversationActor(lookup),
	).Get("/data", probeActingPrincipal)

	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/data", nil)
	if conversationID != "" {
		req.Header.Set(ConversationHeader, conversationID)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func decodeActingProbe(t *testing.T, rec *httptest.ResponseRecorder) actingProbe {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var out actingProbe
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

func TestRequireConversationActor_UserPassesThrough(t *testing.T) {
	userID := uuid.New()
	lookup := &fakeConversationLookup{}
	rec := actingRequest(t, Principal{
		AccountID: userID, Kind: accountdom.KindUser, Method: MethodSession,
	}, lookup, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if lookup.gotID != uuid.Nil {
		t.Fatalf("lookup should not be consulted for a user, got %v", lookup.gotID)
	}
	got := decodeActingProbe(t, rec)
	if got.ActorID != userID.String() || got.IAMID != userID.String() || got.IAMType != "user" {
		t.Fatalf("probe = %+v, want user %s", got, userID)
	}
}

func TestRequireConversationActor_AgentFailClosed(t *testing.T) {
	agentID := uuid.New()
	otherAgent := uuid.New()
	userID := uuid.New()
	conversationID := uuid.New()
	deletedAt := time.Now()

	valid := &agentdom.AgentConversation{
		ID:             conversationID,
		AgentID:        agentID,
		ProjectID:      uuid.Nil,
		ActorAccountID: &userID,
	}
	foreign := &agentdom.AgentConversation{
		ID:             conversationID,
		AgentID:        otherAgent,
		ProjectID:      uuid.Nil,
		ActorAccountID: &userID,
	}
	deleted := &agentdom.AgentConversation{
		ID:             conversationID,
		AgentID:        agentID,
		ProjectID:      uuid.Nil,
		ActorAccountID: &userID,
		DeletedAt:      &deletedAt,
	}
	noActor := &agentdom.AgentConversation{
		ID:        conversationID,
		AgentID:   agentID,
		ProjectID: uuid.Nil,
	}

	cases := []struct {
		name      string
		header    string
		lookup    ConversationLookup
		fake      *fakeConversationLookup
		wantCode  int
		wantError string
	}{
		{name: "missing header", header: "", fake: &fakeConversationLookup{conv: valid}, wantCode: http.StatusForbidden, wantError: "FORBIDDEN"},
		{name: "malformed header", header: "not-a-uuid", fake: &fakeConversationLookup{conv: valid}, wantCode: http.StatusForbidden, wantError: "FORBIDDEN"},
		{name: "lookup not found", header: conversationID.String(), fake: &fakeConversationLookup{err: agentdom.ErrConversationNotFound}, wantCode: http.StatusForbidden, wantError: "FORBIDDEN"},
		{name: "lookup error", header: conversationID.String(), fake: &fakeConversationLookup{err: errors.New("db down")}, wantCode: http.StatusInternalServerError},
		{name: "nil lookup", header: conversationID.String(), lookup: nil, wantCode: http.StatusInternalServerError},
		{name: "foreign conversation", header: conversationID.String(), fake: &fakeConversationLookup{conv: foreign}, wantCode: http.StatusForbidden, wantError: "FORBIDDEN"},
		{name: "deleted conversation", header: conversationID.String(), fake: &fakeConversationLookup{conv: deleted}, wantCode: http.StatusForbidden, wantError: "FORBIDDEN"},
		{name: "global conversation without actor", header: conversationID.String(), fake: &fakeConversationLookup{conv: noActor}, wantCode: http.StatusForbidden, wantError: "FORBIDDEN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lookup := tc.lookup
			if tc.fake != nil {
				lookup = tc.fake
			}
			rec := actingRequest(t, Principal{
				AccountID: agentID, Kind: accountdom.KindAgent, Method: MethodAPIKey,
			}, lookup, tc.header)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d (%s), want %d", rec.Code, rec.Body.String(), tc.wantCode)
			}
			if tc.wantError != "" {
				if got := errorCode(t, rec); got != tc.wantError {
					t.Fatalf("error_code = %q, want %q", got, tc.wantError)
				}
			}
			if tc.fake != nil && tc.header != "" && tc.header != "not-a-uuid" {
				if tc.fake.gotID != conversationID {
					t.Fatalf("lookup id = %v, want %v", tc.fake.gotID, conversationID)
				}
			}
		})
	}
}

func TestRequireConversationActor_GlobalConversationActsAsUser(t *testing.T) {
	agentID := uuid.New()
	userID := uuid.New()
	conversationID := uuid.New()
	lookup := &fakeConversationLookup{conv: &agentdom.AgentConversation{
		ID:             conversationID,
		AgentID:        agentID,
		ProjectID:      uuid.Nil,
		ActorAccountID: &userID,
	}}

	rec := actingRequest(t, Principal{
		AccountID: agentID, Kind: accountdom.KindAgent, Method: MethodAPIKey,
	}, lookup, " "+conversationID.String()+" ")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if lookup.gotID != conversationID {
		t.Fatalf("lookup id = %v, want %v", lookup.gotID, conversationID)
	}
	got := decodeActingProbe(t, rec)
	if got.AuthenticatedID != agentID.String() || got.Authenticated != "agent" {
		t.Errorf("authenticated principal = %+v, want agent %s", got, agentID)
	}
	if !got.AgentOK || got.AgentID != agentID.String() {
		t.Errorf("agent view = %+v, want agent %s", got, agentID)
	}
	if got.EffectiveID != userID.String() || got.EffectiveKind != "user" {
		t.Errorf("effective principal = %+v, want user %s", got, userID)
	}
	if got.ActorID != userID.String() {
		t.Errorf("actor id = %q, want user %s", got.ActorID, userID)
	}
	// A global chat belongs to no project, so its agent's writes are bounded by
	// its own principal alone (see RequireCrossProjectTasks).
	if got.ActingProject != "" {
		t.Errorf("acting project = %q, want none", got.ActingProject)
	}
	if got.IAMType != "user" || got.IAMID != userID.String() {
		t.Errorf("iam principal = %s/%s, want user/%s", got.IAMType, got.IAMID, userID)
	}
	if got.Origin != string(events.OriginUser) {
		t.Errorf("request origin = %q, want %q", got.Origin, events.OriginUser)
	}
}

func TestRequireConversationActor_TwinAgentOwnsConversation(t *testing.T) {
	twinID := uuid.New()
	userID := uuid.New()
	conversationID := uuid.New()
	lookup := &fakeConversationLookup{conv: &agentdom.AgentConversation{
		ID:               conversationID,
		AgentID:          uuid.New(),
		EscalatedAgentID: &twinID,
		ProjectID:        uuid.Nil,
		ActorAccountID:   &userID,
	}}

	rec := actingRequest(t, Principal{
		AccountID: twinID, Kind: accountdom.KindAgent, Method: MethodAPIKey,
	}, lookup, conversationID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	got := decodeActingProbe(t, rec)
	if got.ActorID != userID.String() || got.IAMID != userID.String() {
		t.Fatalf("probe = %+v, want user %s", got, userID)
	}
}

func TestRequireConversationActor_ProjectConversationKeepsAgent(t *testing.T) {
	agentID := uuid.New()
	userID := uuid.New()
	conversationID := uuid.New()
	projectID := uuid.New()
	lookup := &fakeConversationLookup{conv: &agentdom.AgentConversation{
		ID:                  conversationID,
		AgentID:             agentID,
		ProjectID:           projectID,
		TriggeredByMemberID: &userID,
	}}

	rec := actingRequest(t, Principal{
		AccountID: agentID, Kind: accountdom.KindAgent, Method: MethodAPIKey,
	}, lookup, conversationID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	got := decodeActingProbe(t, rec)
	if got.EffectiveID != agentID.String() || got.EffectiveKind != "agent" {
		t.Errorf("effective principal = %+v, want agent %s", got, agentID)
	}
	if got.ActorID != agentID.String() || got.IAMType != "agent" || got.IAMID != agentID.String() {
		t.Errorf("probe = %+v, want agent %s", got, agentID)
	}
	// The project is kept even though the principal is not replaced: it is what
	// bounds this agent's writes anywhere else (see RequireCrossProjectTasks).
	if got.ActingProject != projectID.String() {
		t.Errorf("acting project = %q, want %s", got.ActingProject, projectID)
	}
}

// The defect this fixes: a global agent is a member of a project the user
// chatting with it is not, and projects the agent's own grant to the user.
// Once bound to the conversation, IAM must judge the user, not the agent.
func TestRequireConversationActor_IAMUsesConversationUser(t *testing.T) {
	agentID := uuid.New()
	userID := uuid.New()
	conversationID := uuid.New()
	projectID := uuid.New()
	lookup := &fakeConversationLookup{conv: &agentdom.AgentConversation{
		ID:             conversationID,
		AgentID:        agentID,
		ProjectID:      uuid.Nil,
		ActorAccountID: &userID,
	}}

	allow := projectGrant(projectID.String(), iam.Statement{
		Effect:    iam.EffectAllow,
		Actions:   []string{"tasks:read"},
		Resources: []string{"project/" + projectID.String() + "/*"},
	})
	user := iam.Principal{Type: "user", ID: userID.String()}
	agent := iam.Principal{Type: "agent", ID: agentID.String()}
	pattern := "/projects/{projectId}/tasks"
	path := "/projects/" + projectID.String() + "/tasks"
	res := ProjectResource("projectId")

	run := func(grants map[iam.Principal][]iam.Grant, header string) *httptest.ResponseRecorder {
		a := newFakeIAM(&fakeIAMStore{grants: grants})
		r := chi.NewRouter()
		r.With(
			withTestPrincipal(Principal{AccountID: agentID, Kind: accountdom.KindAgent, Method: MethodAPIKey}),
			RequireConversationActor(lookup),
			RequireAction(a, "tasks:read", res),
		).Get(pattern, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		if header != "" {
			req.Header.Set(ConversationHeader, header)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	// Agent holds the project grant, user does not -> denied.
	if rec := run(map[iam.Principal][]iam.Grant{agent: {allow}}, conversationID.String()); rec.Code != http.StatusForbidden {
		t.Fatalf("agent-only grant with global conversation: got %d (%s), want 403", rec.Code, rec.Body.String())
	}
	// User holds the grant, agent does not -> allowed.
	if rec := run(map[iam.Principal][]iam.Grant{user: {allow}}, conversationID.String()); rec.Code != http.StatusNoContent {
		t.Fatalf("user grant with global conversation: got %d (%s), want 204", rec.Code, rec.Body.String())
	}
	// No conversation context at all -> fail closed even though the agent has the grant.
	if rec := run(map[iam.Principal][]iam.Grant{agent: {allow}}, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("no conversation header: got %d (%s), want 403", rec.Code, rec.Body.String())
	}
}
