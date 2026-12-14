package handler

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	agentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/agent"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	"github.com/InterstormPRO/interstorm/services/api/internal/service/preview"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// This file holds phase 4.8's conversation-attachment endpoints тАФ the files
// an agent produced for a chat (docx/xlsx reports, charts, HTML pages,
// diagrams). Three callers reach them:
//   - the web thread, through the project and global conversation routes,
//     authenticated by the reader's cookie/session;
//   - the agent-runner collecting a sandbox workspace, through the
//     agent-authenticated /agents/me/conversations route;
//   - the MCP server, through the same agent-authenticated route.
//
// Uploads come in two shapes. An agent's own artifact and a person's file up to
// the inline-read ceiling arrive as multipart and are written server-side — the
// caller already holds the bytes. Anything larger goes through the same
// presigned-PUT dance task attachments use, so the API validates the name and the
// extension but never buffers the body.

// conversationAttachmentUploadOverhead leaves room for the multipart
// envelope (boundaries, part headers) on top of the one file the request may
// carry. The file itself is capped at MaxAttachmentContentSize by the service.
const conversationAttachmentUploadOverhead = 1 << 20

// ListConversationAttachments handles
// GET /projects/:projectId/conversations/:conversationId/attachments.
func (h *ConversationHandler) ListConversationAttachments(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// Reuses the conversation read rule instead of a second authorization
	// path: whoever may read the transcript may see the files it produced.
	if _, err := h.svc.GetConversation(r.Context(), projectID, convID, memberID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	writeConversationAttachments(w, r, h.attachmentSvc, convID, false)
}

// UploadConversationAttachment handles
// POST /projects/:projectId/conversations/:conversationId/attachments — a person
// attaching a file from their own disk to a project dialog. The route is gated
// by conversations:write (attaching is part of taking part in the dialog), and
// the handler authorizes the conversation read the same way every other
// attachment route does, so a member who may see the transcript may add a file
// to it.
//
// The workspace policy (blocked extensions, per-file ceiling) and the
// synchronous text extraction are applied by the service, which knows the
// caller is a human through ActorIsHuman.
func (h *ConversationHandler) UploadConversationAttachment(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetConversation(r.Context(), projectID, convID, memberID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	// The membership id authorizes the dialog; the author recorded on the file is
	// the account, because conversation_attachments.created_by references
	// accounts(id) and the delete path has to recognize the same identity.
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.uploadConversationAttachment(w, r, convID, accountID)
}

// InitiateConversationAttachmentUpload handles
// POST /projects/:projectId/conversations/:conversationId/attachments/initiate-upload
// — the direct browser-to-object-store path for a file past the ceiling the
// multipart form can carry. Same gate and same identity rules as the form upload.
func (h *ConversationHandler) InitiateConversationAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetConversation(r.Context(), projectID, convID, memberID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.initiateConversationAttachmentUpload(w, r, convID, accountID)
}

// CompleteConversationAttachmentUpload handles
// POST /projects/:projectId/conversations/:conversationId/attachments/complete-upload.
func (h *ConversationHandler) CompleteConversationAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetConversation(r.Context(), projectID, convID, memberID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.completeConversationAttachmentUpload(w, r, convID, accountID)
}

// DeleteConversationAttachment handles
// DELETE /projects/:projectId/conversations/:conversationId/attachments/:attachmentId.
// conversations:write is the gate, but the service refuses anyone who is not the
// author: a project dialog is shared, so taking a colleague's file away from
// them is not what writing to the dialog means.
func (h *ConversationHandler) DeleteConversationAttachment(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetConversation(r.Context(), projectID, convID, memberID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.deleteConversationAttachment(w, r, convID, accountID)
}

// GetConversationAttachmentContent handles
// GET /projects/:projectId/conversations/:conversationId/attachments/:attachmentId/content.
func (h *ConversationHandler) GetConversationAttachmentContent(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetConversation(r.Context(), projectID, convID, memberID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	writeConversationAttachmentContent(w, r, h.attachmentSvc, h.previewSvc, convID)
}

// ListGlobalConversationAttachments handles
// GET /agents/conversations/:conversationId/attachments тАФ the global-chat
// (no project) sibling of ListConversationAttachments.
func (h *ConversationHandler) ListGlobalConversationAttachments(w http.ResponseWriter, r *http.Request) {
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetGlobalConversation(r.Context(), convID, accountID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	writeConversationAttachments(w, r, h.attachmentSvc, convID, false)
}

// UploadGlobalConversationAttachment handles
// POST /agents/conversations/:conversationId/attachments — the workspace-dialog
// sibling of UploadConversationAttachment. There is no project permission to
// check: GetGlobalConversation already scopes the conversation to the caller's
// own actor_account_id (owner_private), so only its owner can reach it.
func (h *ConversationHandler) UploadGlobalConversationAttachment(w http.ResponseWriter, r *http.Request) {
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetGlobalConversation(r.Context(), convID, accountID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.uploadConversationAttachment(w, r, convID, accountID)
}

// InitiateGlobalConversationAttachmentUpload handles
// POST /agents/conversations/:conversationId/attachments/initiate-upload.
func (h *ConversationHandler) InitiateGlobalConversationAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetGlobalConversation(r.Context(), convID, accountID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.initiateConversationAttachmentUpload(w, r, convID, accountID)
}

// CompleteGlobalConversationAttachmentUpload handles
// POST /agents/conversations/:conversationId/attachments/complete-upload.
func (h *ConversationHandler) CompleteGlobalConversationAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetGlobalConversation(r.Context(), convID, accountID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.completeConversationAttachmentUpload(w, r, convID, accountID)
}

// DeleteGlobalConversationAttachment handles
// DELETE /agents/conversations/:conversationId/attachments/:attachmentId.
func (h *ConversationHandler) DeleteGlobalConversationAttachment(w http.ResponseWriter, r *http.Request) {
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetGlobalConversation(r.Context(), convID, accountID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.deleteConversationAttachment(w, r, convID, accountID)
}

// GetGlobalConversationAttachmentContent handles
// GET /agents/conversations/:conversationId/attachments/:attachmentId/content.
func (h *ConversationHandler) GetGlobalConversationAttachmentContent(w http.ResponseWriter, r *http.Request) {
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	accountID, err := callerAccountID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if _, err := h.svc.GetGlobalConversation(r.Context(), convID, accountID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	writeConversationAttachmentContent(w, r, h.attachmentSvc, h.previewSvc, convID)
}

// ListConversationAttachmentsForAgent handles
// GET /agents/me/conversations/:conversationId/attachments тАФ the agent's own
// list tool. Authorized by the caller being the agent the conversation runs
// as (see agentdom.Service.AuthorizeConversationArtifacts), not by a human
// member/actor identity, which a bare agent does not have.
func (h *ConversationHandler) ListConversationAttachmentsForAgent(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.AuthorizeConversationArtifacts(r.Context(), convID, agentID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	// The runner gets the extracted text here: it is what a turn without a
	// sandbox puts in the prompt, and the runner is the only caller that has a
	// use for it.
	writeConversationAttachments(w, r, h.attachmentSvc, convID, true)
}

// GetConversationAttachmentContentForAgent handles
// GET /agents/me/conversations/:conversationId/attachments/:attachmentId/content
// — the runner's read of a file's bytes, so it can copy them into the sandbox
// working directory before the turn runs. The agent's own API key is the
// authorization (AuthorizeConversationArtifacts fails closed unless the caller
// IS this conversation's agent), the same contract as the list and upload tools
// above: an agent may read exactly the files of the dialog it is answering.
func (h *ConversationHandler) GetConversationAttachmentContentForAgent(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.svc.AuthorizeConversationArtifacts(r.Context(), convID, agentID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	writeConversationAttachmentContent(w, r, h.attachmentSvc, h.previewSvc, convID)
}

// AttachConversationFileForAgent handles
// POST /agents/me/conversations/:conversationId/attachments тАФ a multipart
// upload with a single "file" part, used by the agent-runner (files collected
// from the sandbox workspace) and by the MCP attach tool (a file the model
// produced with its own tools). One file per request keeps a failure
// attributable to one artifact instead of a whole batch.
func (h *ConversationHandler) AttachConversationFileForAgent(w http.ResponseWriter, r *http.Request) {
	agentID, ok := middleware.AgentIDFromRequest(r)
	if !ok {
		presenter.Error(w, r, apierr.New(apierr.CodeUnauthenticated, "agent identity required"))
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// The authorization doubles as the conversation read: a turn started from a
	// task links its artifacts to that task right below, which needs the
	// conversation's project_id and task_id.
	conv, err := h.svc.ConversationForArtifacts(r.Context(), convID, agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	// Cap the request before it is buffered: anything past the file limit
	// plus multipart overhead is rejected by the parser, not read into memory.
	r.Body = http.MaxBytesReader(w, r.Body, attachmentdom.MaxAttachmentContentSize+conversationAttachmentUploadOverhead)
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, attachmentdom.ErrAttachmentContentTooLarge)
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, `a multipart "file" field is required`))
		return
	}
	defer func() { _ = file.Close() }()

	// Read one byte past the limit so an oversized file is detected rather
	// than silently truncated.
	data, err := io.ReadAll(io.LimitReader(file, attachmentdom.MaxAttachmentContentSize+1))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, attachmentdom.ErrAttachmentContentTooLarge)
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "the uploaded file could not be read"))
		return
	}

	// An octet-stream part header says nothing about the file, so let the
	// service infer the type from the extension instead.
	contentType := strings.TrimSpace(header.Header.Get("Content-Type"))
	if strings.EqualFold(contentType, "application/octet-stream") {
		contentType = ""
	}

	createdBy := agentID
	a, err := h.attachmentSvc.AttachConversationFile(r.Context(), attachmentdom.AttachConversationFileInput{
		ConversationID: convID,
		FileName:       header.Filename,
		ContentType:    contentType,
		Data:           data,
		CreatedBy:      &createdBy,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.autoAttachArtifactToTask(r.Context(), conv, a)
	presenter.Created(w, r, dto.ConversationAttachmentFromEntity(a))
}

// autoAttachArtifactToTask links a freshly attached artifact to the task the
// conversation was started from, so a report an agent produced while working
// on a task is also visible in that task's attachments — the same files row,
// no copy (see attachmentdom.Service.AttachConversationAttachmentToTask).
//
// Best-effort by design: the artifact is already attached to the conversation
// and the user already has it, so a failed link is logged rather than turned
// into a failed upload. Conversations with no task (a chat, a global chat, a
// comment mention) simply skip this.
func (h *ConversationHandler) autoAttachArtifactToTask(ctx context.Context, conv *agentdom.AgentConversation, a *attachmentdom.ConversationAttachment) {
	if h.attachmentSvc == nil || conv == nil || a == nil {
		return
	}
	if conv.TaskID == nil || conv.ProjectID == uuid.Nil {
		return
	}
	actorID := uuid.Nil
	if a.CreatedBy != nil {
		actorID = *a.CreatedBy
	}
	if _, err := h.attachmentSvc.AttachConversationAttachmentToTask(ctx, conv.ProjectID, *conv.TaskID, actorID, conv.ID, a.ID); err != nil {
		slog.Warn("conversation attachment: failed to link artifact to its task",
			"conversation_id", conv.ID, "task_id", *conv.TaskID, "attachment_id", a.ID, "error", err)
	}
}

// AttachConversationAttachmentToTask handles
// POST /projects/:projectId/conversations/:conversationId/attachments/:attachmentId/attach-to-task —
// the reader's way to put a file the agent produced into a task, beyond the
// automatic link a task-triggered turn makes. Idempotent: attaching an
// artifact the task already has returns that attachment instead of an error.
func (h *ConversationHandler) AttachConversationAttachmentToTask(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	convID, err := parseParamUUID(r, "conversationId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	attachmentID, err := parseParamUUID(r, "attachmentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	memberID, err := callerMemberID(r, h.memberRepo, projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// Whoever may read the transcript may act on the files it produced; the
	// task side is gated by the tasks:write permission on the route.
	if _, err := h.svc.GetConversation(r.Context(), projectID, convID, memberID); err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.AttachConversationAttachmentRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.TaskID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "task_id is required"))
		return
	}
	if h.attachmentSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}

	attachment, err := h.attachmentSvc.AttachConversationAttachmentToTask(r.Context(), projectID, req.TaskID, memberID, convID, attachmentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.TaskAttachmentFromEntity(attachment))
}

// --- shared helpers ---------------------------------------------------------

// writeConversationAttachments lists convID's attachments as a JSON array.
// withText adds the extracted text, which only the runner's read asks for — a
// browser list of a hundred files would otherwise carry megabytes of document.
func writeConversationAttachments(w http.ResponseWriter, r *http.Request, svc attachmentdom.Service, convID uuid.UUID, withText bool) {
	if svc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}
	items, err := svc.ListConversationAttachments(r.Context(), convID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if withText {
		presenter.OK(w, r, dto.ConversationAttachmentsForAgentFromEntities(items))
		return
	}
	presenter.OK(w, r, dto.ConversationAttachmentsFromEntities(items))
}

// uploadConversationAttachment reads the multipart body of a human upload and
// hands it to the service. The hard ceiling here is the inline-read limit, which
// is the largest value the configured policy may hold; the configured (possibly
// smaller) ceiling and the extension blacklist are the service's, so an admin
// tightening the policy does not need a router change.
func (h *ConversationHandler) uploadConversationAttachment(w http.ResponseWriter, r *http.Request, convID, accountID uuid.UUID) {
	if h.attachmentSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, attachmentdom.MaxAttachmentContentSize+conversationAttachmentUploadOverhead)
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, attachmentdom.ErrAttachmentTooLarge)
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, `a multipart "file" field is required`))
		return
	}
	defer func() { _ = file.Close() }()

	// One byte past the limit, so an oversized file is detected rather than
	// silently truncated into a corrupt stored object.
	data, err := io.ReadAll(io.LimitReader(file, attachmentdom.MaxAttachmentContentSize+1))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			presenter.Error(w, r, attachmentdom.ErrAttachmentTooLarge)
			return
		}
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "the uploaded file could not be read"))
		return
	}

	// A browser labels almost everything application/octet-stream, which says
	// nothing; let the service infer the type from the extension instead.
	contentType := strings.TrimSpace(header.Header.Get("Content-Type"))
	if strings.EqualFold(contentType, "application/octet-stream") {
		contentType = ""
	}

	a, err := h.attachmentSvc.AttachConversationFile(r.Context(), attachmentdom.AttachConversationFileInput{
		ConversationID: convID,
		FileName:       header.Filename,
		ContentType:    contentType,
		Data:           data,
		CreatedBy:      &accountID,
		ActorIsHuman:   true,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.ConversationAttachmentFromEntity(a))
}

// initiateConversationAttachmentUpload is the shared body of the two
// initiate-upload routes: it hands the browser a presigned session for a file the
// API will never see. The name and type come from the JSON body, so a client
// cannot negotiate a session for one name and store another — the service records
// what it was told, and the object key is derived from the fresh file id.
func (h *ConversationHandler) initiateConversationAttachmentUpload(w http.ResponseWriter, r *http.Request, convID, accountID uuid.UUID) {
	if h.attachmentSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}
	var req dto.InitiateUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	session, err := h.attachmentSvc.InitiateConversationUpload(r.Context(), attachmentdom.InitiateConversationUploadInput{
		ConversationID: convID,
		FileName:       req.FileName,
		ContentType:    req.ContentType,
		FileSize:       req.FileSize,
		UploadedBy:     accountID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.UploadSessionFromDomain(session))
}

// completeConversationAttachmentUpload confirms a session above and links the
// stored object to the dialog. The multipart bookkeeping (which parts landed) is
// the client's, exactly as in the task flow; what the service refuses is a
// session belonging to somebody else or to another dialog.
func (h *ConversationHandler) completeConversationAttachmentUpload(w http.ResponseWriter, r *http.Request, convID, accountID uuid.UUID) {
	if h.attachmentSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}
	var req dto.CompleteUploadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	parts := make([]attachmentdom.CompletedPart, 0, len(req.Parts))
	for _, p := range req.Parts {
		parts = append(parts, attachmentdom.CompletedPart{PartNumber: p.PartNumber, ETag: p.ETag})
	}
	a, err := h.attachmentSvc.CompleteConversationUpload(r.Context(), attachmentdom.CompleteConversationUploadInput{
		ConversationID: convID,
		FileID:         req.FileID,
		CreatedBy:      accountID,
		UploadID:       req.UploadID,
		Parts:          parts,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.ConversationAttachmentFromEntity(a))
}

// deleteConversationAttachment removes one of the caller's own files from the
// conversation. Authorship is checked by the service, which answers
// ATTACHMENT_NOT_AUTHOR (403) for anybody else's upload.
func (h *ConversationHandler) deleteConversationAttachment(w http.ResponseWriter, r *http.Request, convID, accountID uuid.UUID) {
	if h.attachmentSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}
	attachmentID, err := parseParamUUID(r, "attachmentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if err := h.attachmentSvc.DeleteConversationAttachment(r.Context(), convID, attachmentID, accountID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// writeConversationAttachmentContent streams an attachment's bytes. The
// response is inline for types a browser can show without executing as
// Interstorm PRO's origin (images, PDF, plain text, JSON, and agent-authored HTML/SVG,
// which are sandboxed by CSP тАФ see conversationAttachmentResponsePolicy) and
// an attachment download otherwise (docx, xlsx, archives); ?download=1
// forces the download form. ?preview=pdf serves a rendered PDF in its place.
func writeConversationAttachmentContent(w http.ResponseWriter, r *http.Request, svc attachmentdom.Service, previewSvc *preview.Service, convID uuid.UUID) {
	if svc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}
	attachmentID, err := parseParamUUID(r, "attachmentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if r.URL.Query().Get(previewQuery) == "pdf" {
		writeConversationAttachmentPreview(w, r, svc, previewSvc, convID, attachmentID)
		return
	}
	data, fileName, contentType, err := svc.ReadConversationAttachment(r.Context(), convID, attachmentID)
	if errors.Is(err, attachmentdom.ErrAttachmentContentTooLarge) {
		// The presigned path lets a file in that this process must not hold in
		// memory, and it still has to reach the person's disk and the sandbox —
		// stream it from the store instead of answering 413.
		body, streamedName, streamedType, size, openErr := svc.OpenConversationAttachment(r.Context(), convID, attachmentID)
		if openErr != nil {
			presenter.Error(w, r, openErr)
			return
		}
		streamAttachmentBytes(w, streamedName, streamedType, r.URL.Query().Get("download") == "1", body, size)
		return
	}
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	writeAttachmentBytes(w, fileName, contentType, r.URL.Query().Get("download") == "1", data)
}

// streamAttachmentBytes is writeAttachmentBytes for a body too large to buffer:
// the same headers, and the object store's reader copied straight into the
// response. Content-Length comes from the stored size, so the browser's download
// reports real progress rather than an endless spinner.
func streamAttachmentBytes(w http.ResponseWriter, fileName, contentType string, forceDownload bool, body io.ReadCloser, size int64) {
	defer func() { _ = body.Close() }()
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	inline, csp := conversationAttachmentResponsePolicy(contentType, forceDownload)
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", conversationAttachmentContentDisposition(disposition, fileName))
	w.Header().Set("Cache-Control", attachmentPreviewCacheControl)
	if csp != "" {
		w.Header().Set("Content-Security-Policy", csp)
	}
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

// writeConversationAttachmentPreview serves a document's PDF rendering — the
// only way a browser can show a docx/xlsx/pptx at all. The attachment row is
// read first for the file name and type the converter needs; the bytes
// themselves are loaded on a cache miss only.
func writeConversationAttachmentPreview(w http.ResponseWriter, r *http.Request, svc attachmentdom.Service, previewSvc *preview.Service, convID, attachmentID uuid.UUID) {
	a, err := svc.GetConversationAttachment(r.Context(), convID, attachmentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	fileID := attachmentID
	fileName, contentType := "", ""
	if a.File != nil {
		fileID = a.File.ID
		fileName = a.File.FileName
		contentType = a.File.ContentType
	}
	writeOfficePreview(w, r, previewSvc, fileID, fileName, contentType, func(ctx context.Context) ([]byte, error) {
		data, _, _, err := svc.ReadConversationAttachment(ctx, convID, attachmentID)
		return data, err
	})
}

// conversationAttachmentResponsePolicy reports whether contentType may be
// served inline and, when it may, the CSP the response must carry.
//
// Every inline response is framed only by this app, and every document type
// that could run code (HTML, SVG) is placed in an opaque sandbox origin тАФ
// `sandbox` without `allow-same-origin` тАФ so even a direct visit to the URL
// cannot reach Interstorm PRO's cookies or storage. HTML keeps `allow-scripts` because
// agent-authored pages need their own charts/interactions to work; SVG does
// not, since it is only ever shown as an image.
func conversationAttachmentResponsePolicy(contentType string, forceDownload bool) (inline bool, csp string) {
	if forceDownload {
		return false, ""
	}
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch base {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif",
		"application/pdf", "text/plain", "text/markdown", "application/json":
		return true, "sandbox; frame-ancestors 'self'"
	case "image/svg+xml":
		return true, "sandbox; frame-ancestors 'self'"
	case "text/html", "application/xhtml+xml":
		return true, "sandbox allow-scripts; frame-ancestors 'self'"
	}
	return false, ""
}

// conversationAttachmentContentDisposition builds a Content-Disposition
// header value with a safely encoded file name. Control characters are
// stripped first (a file name is agent-controlled text and must not be able
// to inject header lines), then mime.FormatMediaType produces the RFC-quoted
// or RFC-5987 form.
func conversationAttachmentContentDisposition(kind, fileName string) string {
	safeName := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, fileName)
	if safeName == "" {
		safeName = "file"
	}
	cd := mime.FormatMediaType(kind, map[string]string{"filename": safeName})
	if cd == "" {
		return kind
	}
	return cd
}
