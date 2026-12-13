package handler

import (
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	attachmentdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/attachment"
	imagegendom "github.com/InterstormPRO/interstorm/services/api/internal/domain/imagegen"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// GenerateConversationImageForAgent handles
// POST /agents/me/conversations/:conversationId/images — the generate_image
// MCP tool. The provider runs server-side (the admin configured it once), and
// the result is stored through exactly the same path as any other artifact:
// AttachConversationFile + the task link a task-triggered turn makes. That
// keeps one storage/ACL path for everything the agent hands the user, and the
// runner's attachment event turns it into the image card in the thread.
//
// Authorized by the caller being the agent the conversation runs as (see
// agentdom.Service.AuthorizeConversationArtifacts), not by a human identity.
func (h *ConversationHandler) GenerateConversationImageForAgent(w http.ResponseWriter, r *http.Request) {
	if h.imageSvc == nil || h.attachmentSvc == nil {
		presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "image generation is not configured"))
		return
	}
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
	// The authorization doubles as the conversation read: a turn started from
	// a task links its image to that task below, which needs the
	// conversation's project_id and task_id.
	conv, err := h.svc.ConversationForArtifacts(r.Context(), convID, agentID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	var req dto.GenerateConversationImageRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}

	img, err := h.imageSvc.Generate(r.Context(), imagegendom.GenerateInput{Prompt: req.Prompt, Size: req.Size})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	createdBy := agentID
	a, err := h.attachmentSvc.AttachConversationFile(r.Context(), attachmentdom.AttachConversationFileInput{
		ConversationID: convID,
		FileName:       imageAttachmentFileName(req.FileName, img.Extension),
		ContentType:    img.ContentType,
		Data:           img.Data,
		CreatedBy:      &createdBy,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	h.autoAttachArtifactToTask(r.Context(), conv, a)
	presenter.Created(w, r, dto.GenerateConversationImageResponse{
		Attachment: dto.ConversationAttachmentFromEntity(a),
		Model:      img.Model,
		Size:       img.Size,
	})
}

// imageAttachmentFileName resolves the stored name: the model's own name when
// it supplied one, otherwise a timestamped default. Control characters and
// path separators are stripped first — the name is model-controlled text.
func imageAttachmentFileName(requested, extension string) string {
	ext := strings.TrimSpace(extension)
	if ext == "" {
		ext = "png"
	}
	safe := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, strings.TrimSpace(requested))
	if safe == "" {
		return fmt.Sprintf("generated-image-%s.%s", time.Now().UTC().Format("20060102-150405"), ext)
	}
	if strings.Contains(safe, ".") {
		return safe
	}
	return safe + "." + ext
}
