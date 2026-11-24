package handler

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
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
// Uploads are multipart and written server-side: unlike task attachments,
// the caller already holds the bytes, so there is no presigned-PUT step for a
// client to skip validation on.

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
	writeConversationAttachments(w, r, h.attachmentSvc, convID)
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
	writeConversationAttachmentContent(w, r, h.attachmentSvc, convID)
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
	writeConversationAttachments(w, r, h.attachmentSvc, convID)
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
	writeConversationAttachmentContent(w, r, h.attachmentSvc, convID)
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
	writeConversationAttachments(w, r, h.attachmentSvc, convID)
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
	if err := h.svc.AuthorizeConversationArtifacts(r.Context(), convID, agentID); err != nil {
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
	presenter.Created(w, r, dto.ConversationAttachmentFromEntity(a))
}

// --- shared helpers ---------------------------------------------------------

// writeConversationAttachments lists convID's attachments as a JSON array.
func writeConversationAttachments(w http.ResponseWriter, r *http.Request, svc attachmentdom.Service, convID uuid.UUID) {
	if svc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}
	items, err := svc.ListConversationAttachments(r.Context(), convID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ConversationAttachmentsFromEntities(items))
}

// writeConversationAttachmentContent streams an attachment's bytes. The
// response is inline for types a browser can show without executing as
// Paca's origin (images, PDF, plain text, JSON, and agent-authored HTML/SVG,
// which are sandboxed by CSP тАФ see conversationAttachmentResponsePolicy) and
// an attachment download otherwise (docx, xlsx, archives); ?download=1
// forces the download form.
func writeConversationAttachmentContent(w http.ResponseWriter, r *http.Request, svc attachmentdom.Service, convID uuid.UUID) {
	if svc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "attachment service is not configured"))
		return
	}
	attachmentID, err := parseParamUUID(r, "attachmentId")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	data, fileName, contentType, err := svc.ReadConversationAttachment(r.Context(), convID, attachmentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	forceDownload := r.URL.Query().Get("download") == "1"
	inline, csp := conversationAttachmentResponsePolicy(contentType, forceDownload)

	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", conversationAttachmentContentDisposition(disposition, fileName))
	w.Header().Set("Cache-Control", "private, max-age=300")
	if csp != "" {
		w.Header().Set("Content-Security-Policy", csp)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// conversationAttachmentResponsePolicy reports whether contentType may be
// served inline and, when it may, the CSP the response must carry.
//
// Every inline response is framed only by this app, and every document type
// that could run code (HTML, SVG) is placed in an opaque sandbox origin тАФ
// `sandbox` without `allow-same-origin` тАФ so even a direct visit to the URL
// cannot reach Paca's cookies or storage. HTML keeps `allow-scripts` because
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
