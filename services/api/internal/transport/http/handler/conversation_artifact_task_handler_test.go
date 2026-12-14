package handler_test

// Tests for the two ways a conversation artifact reaches a task, both served
// by conversation_attachment_handler.go: the automatic link a task-triggered
// turn makes right after the upload, and the manual attach-to-task endpoint a
// reader calls from an artifact card.

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
	httpmw "github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// artifactLinkCall is one AttachConversationAttachmentToTask request the
// handler made, recorded so a test can assert on the exact ids.
type artifactLinkCall struct {
	ProjectID      uuid.UUID
	TaskID         uuid.UUID
	ActorID        uuid.UUID
	ConversationID uuid.UUID
	AttachmentID   uuid.UUID
}

// recordingAttachmentSvc keeps the shared fake's upload behaviour and records
// every task link on top of it.
type recordingAttachmentSvc struct {
	*fakeAttachmentSvc
	links   []artifactLinkCall
	linkErr error
}

func (s *recordingAttachmentSvc) AttachConversationAttachmentToTask(_ context.Context, projectID, taskID, actorID, conversationID, attachmentID uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	s.links = append(s.links, artifactLinkCall{
		ProjectID:      projectID,
		TaskID:         taskID,
		ActorID:        actorID,
		ConversationID: conversationID,
		AttachmentID:   attachmentID,
	})
	if s.linkErr != nil {
		return nil, s.linkErr
	}
	return &attachmentdom.TaskAttachment{ID: uuid.New(), TaskID: taskID}, nil
}

// artifactConversationSvc is mockAgentSvc with the conversation the agent
// upload path loads: its project and task decide where an artifact is linked.
type artifactConversationSvc struct {
	*mockAgentSvc
	conversation *agentdom.AgentConversation
}

func (s *artifactConversationSvc) ConversationForArtifacts(_ context.Context, conversationID, _ uuid.UUID) (*agentdom.AgentConversation, error) {
	if s.conversation != nil {
		return s.conversation, nil
	}
	return &agentdom.AgentConversation{ID: conversationID}, nil
}

// newAgentArtifactRouter serves the agent-facing upload as an agent account.
func newAgentArtifactRouter(svc agentdom.Service, attachmentSvc attachmentdom.Service, agentID uuid.UUID) chi.Router {
	h := handler.NewConversationHandler(svc).WithAttachmentService(attachmentSvc)
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(httpmw.WithAgentID(r.Context(), agentID)))
		})
	})
	r.Post("/agents/me/conversations/{conversationId}/attachments", h.AttachConversationFileForAgent)
	return r
}

// newArtifactTaskLinkRouter serves the manual attach-to-task endpoint for a
// member-authenticated caller.
func newArtifactTaskLinkRouter(svc agentdom.Service, attachmentSvc attachmentdom.Service, memberID uuid.UUID) chi.Router {
	h := handler.NewConversationHandler(svc).WithAttachmentService(attachmentSvc).WithMemberRepo(&fakeMemberRepo{
		findMember: func(_ context.Context, _, _ uuid.UUID) (*projectdom.ProjectMember, error) {
			return &projectdom.ProjectMember{ID: memberID}, nil
		},
	})
	r := chi.NewRouter()
	r.Use(claimsMiddleware(uuid.NewString()))
	r.Post("/projects/{projectId}/conversations/{conversationId}/attachments/{attachmentId}/attach-to-task",
		h.AttachConversationAttachmentToTask)
	return r
}

// doArtifactUpload posts a single multipart "file" part, the way the
// agent-runner and the MCP attach tool do.
func doArtifactUpload(t *testing.T, r chi.Router, conversationID uuid.UUID, fileName string, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("file", fileName)
	if err != nil {
		t.Fatalf("create multipart part: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write multipart part: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/agents/me/conversations/"+conversationID.String()+"/attachments", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestAttachConversationFileForAgent_LinksArtifactToItsTask(t *testing.T) {
	projectID, taskID, conversationID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	svc := &artifactConversationSvc{
		mockAgentSvc: &mockAgentSvc{},
		conversation: &agentdom.AgentConversation{ID: conversationID, ProjectID: projectID, TaskID: &taskID},
	}
	attachments := &recordingAttachmentSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newAgentArtifactRouter(svc, attachments, agentID)

	w := doArtifactUpload(t, r, conversationID, "quarterly-review.pptx", []byte("deck"))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if len(attachments.links) != 1 {
		t.Fatalf("expected the upload to link the artifact once, got %d links", len(attachments.links))
	}
	link := attachments.links[0]
	if link.ProjectID != projectID || link.TaskID != taskID || link.ConversationID != conversationID {
		t.Fatalf("artifact linked to the wrong place: %+v", link)
	}
	if link.AttachmentID == uuid.Nil {
		t.Fatal("expected the uploaded artifact's id, got the nil uuid")
	}
	// The agent that produced the file is the actor, matching files.created_by.
	if link.ActorID != agentID {
		t.Fatalf("expected actor %s, got %s", agentID, link.ActorID)
	}
}

func TestAttachConversationFileForAgent_SkipsLinkingWithoutTask(t *testing.T) {
	projectID, conversationID, agentID := uuid.New(), uuid.New(), uuid.New()
	svc := &artifactConversationSvc{
		mockAgentSvc: &mockAgentSvc{},
		conversation: &agentdom.AgentConversation{ID: conversationID, ProjectID: projectID},
	}
	attachments := &recordingAttachmentSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newAgentArtifactRouter(svc, attachments, agentID)

	w := doArtifactUpload(t, r, conversationID, "chart.png", []byte("png"))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if len(attachments.links) != 0 {
		t.Fatalf("a conversation without a task must not link anything, got %+v", attachments.links)
	}
}

func TestAttachConversationFileForAgent_LinkFailureDoesNotFailUpload(t *testing.T) {
	projectID, taskID, conversationID, agentID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	svc := &artifactConversationSvc{
		mockAgentSvc: &mockAgentSvc{},
		conversation: &agentdom.AgentConversation{ID: conversationID, ProjectID: projectID, TaskID: &taskID},
	}
	attachments := &recordingAttachmentSvc{
		fakeAttachmentSvc: &fakeAttachmentSvc{},
		linkErr:           attachmentdom.ErrAttachmentNotFound,
	}
	r := newAgentArtifactRouter(svc, attachments, agentID)

	// The artifact is already attached to the conversation and the model
	// already has it, so a failed link must not turn into a failed turn.
	w := doArtifactUpload(t, r, conversationID, "report.pdf", []byte("%PDF-1.4"))
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 despite the link failure, got %d: %s", w.Code, w.Body.String())
	}
	if len(attachments.links) != 1 {
		t.Fatalf("expected one link attempt, got %d", len(attachments.links))
	}
}

func TestAttachConversationAttachmentToTask_RequiresTaskID(t *testing.T) {
	svc := &mockAgentSvc{}
	attachments := &recordingAttachmentSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newArtifactTaskLinkRouter(svc, attachments, uuid.New())
	path := "/projects/" + uuid.NewString() + "/conversations/" + uuid.NewString() +
		"/attachments/" + uuid.NewString() + "/attach-to-task"

	w := doAttachRequest(t, r, http.MethodPost, path, map[string]any{})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a missing task_id, got %d: %s", w.Code, w.Body.String())
	}
	if len(attachments.links) != 0 {
		t.Fatalf("nothing must be linked without a task, got %+v", attachments.links)
	}
}

func TestAttachConversationAttachmentToTask_LinksAsTheCaller(t *testing.T) {
	projectID, conversationID, attachmentID, memberID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	taskID := uuid.New()
	svc := &mockAgentSvc{}
	attachments := &recordingAttachmentSvc{fakeAttachmentSvc: &fakeAttachmentSvc{}}
	r := newArtifactTaskLinkRouter(svc, attachments, memberID)
	path := "/projects/" + projectID.String() + "/conversations/" + conversationID.String() +
		"/attachments/" + attachmentID.String() + "/attach-to-task"

	w := doAttachRequest(t, r, http.MethodPost, path, map[string]any{"task_id": taskID.String()})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if len(attachments.links) != 1 {
		t.Fatalf("expected exactly one link, got %d", len(attachments.links))
	}
	link := attachments.links[0]
	if link.ProjectID != projectID || link.TaskID != taskID {
		t.Fatalf("linked to the wrong task: %+v", link)
	}
	if link.ConversationID != conversationID || link.AttachmentID != attachmentID {
		t.Fatalf("linked the wrong artifact: %+v", link)
	}
	// A read-triggered link is recorded as the member who did it.
	if link.ActorID != memberID {
		t.Fatalf("expected actor %s, got %s", memberID, link.ActorID)
	}
}
