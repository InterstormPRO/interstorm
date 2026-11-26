package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/agent-runner/internal/agent"
	"github.com/Paca-AI/agent-runner/internal/artifactclient"
	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// Phase 4.8: a Code Interpreter turn's artifacts. Two things can put a file in
// the conversation:
//
//   - the runner itself, collecting what the turn wrote into the sandbox
//     workspace (Executor.CollectArtifacts);
//   - the model's own MCP attach tool, which talks to services/api directly
//     and never passes through this process.
//
// Both end up in the same place - the API's conversation_attachments table -
// so the runner re-reads the list and emits one "attachment" event for every
// file created during this turn, whichever path put it there. The event is
// what the web thread renders (see apps/web's conversation-to-thread-messages),
// mirroring how rag_sources already carries a retrieval result into the
// transcript.

// artifactEventPayload is the payload of one "attachment" conversation event.
type artifactEventPayload struct {
	AttachmentID string    `json:"attachment_id"`
	FileID       string    `json:"file_id"`
	FileName     string    `json:"file_name"`
	ContentType  string    `json:"content_type"`
	FileSize     int64     `json:"file_size"`
	CreatedAt    time.Time `json:"created_at"`
	// URL is this deployment's own content path, ready for the browser to
	// use in an <img>/<iframe>/download link. Built here rather than in the
	// web app because only the runner knows whether the conversation is
	// project-scoped or a global chat, and the two live under different
	// routes.
	URL string `json:"url"`
}

// publishTurnArtifacts collects, uploads and announces this turn's files.
// Best-effort throughout: a failed upload is logged and skipped, never
// failing a turn whose reply the user already has.
func (h *Handler) publishTurnArtifacts(
	ctx context.Context,
	trigger agent.Trigger,
	agentID uuid.UUID,
	handle *sandbox.Handle,
	since time.Time,
	persist func(eventType, source string, payload []byte),
) {
	if h.Artifacts == nil || !h.Artifacts.Enabled() {
		return
	}

	seen := make(map[uuid.UUID]artifactclient.Attachment)
	// Only a sandbox turn has a workspace to collect from. A fast chat turn
	// reaches this function with a nil handle and no Executor work to do: the
	// model's own MCP tools wrote straight to the API, and the listing below
	// is what finds them.
	if handle != nil && h.Executor != nil {
		collected, err := h.Executor.CollectArtifacts(ctx, handle, since)
		if err != nil {
			h.Log.Warn("agent-runner: failed to collect turn artifacts",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		for _, a := range collected {
			att, attachErr := h.Artifacts.Attach(ctx, agentID, trigger.ConversationID, a.Name, a.Data)
			if attachErr != nil {
				h.Log.Warn("agent-runner: failed to attach turn artifact",
					"conversation_id", trigger.ConversationID, "file", a.Name, "error", attachErr)
				continue
			}
			if att != nil {
				seen[att.ID] = *att
			}
		}
	}

	// Files the model attached through its own MCP tool are invisible to the
	// collection above; the list is the only way to learn about them. The
	// created_at filter scopes it to this turn, with the same one-second
	// slack CollectArtifacts gives the filesystem clock.
	if listed, listErr := h.Artifacts.List(ctx, agentID, trigger.ConversationID); listErr != nil {
		h.Log.Warn("agent-runner: failed to list conversation artifacts",
			"conversation_id", trigger.ConversationID, "error", listErr)
	} else {
		cutoff := since.Add(-time.Second)
		for _, att := range listed {
			if att.CreatedAt.Before(cutoff) {
				continue
			}
			if _, ok := seen[att.ID]; !ok {
				seen[att.ID] = att
			}
		}
	}

	ordered := make([]artifactclient.Attachment, 0, len(seen))
	for _, att := range seen {
		ordered = append(ordered, att)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].CreatedAt.Before(ordered[j].CreatedAt) })

	for _, att := range ordered {
		payload := artifactEventPayload{
			AttachmentID: att.ID.String(),
			FileID:       att.FileID.String(),
			CreatedAt:    att.CreatedAt,
			URL:          conversationAttachmentURL(trigger.ProjectID, trigger.ConversationID, att.ID),
		}
		if att.File != nil {
			payload.FileName = att.File.FileName
			payload.ContentType = att.File.ContentType
			payload.FileSize = att.File.FileSize
		}
		if payload.FileName == "" {
			// Without a name there is nothing to show in the thread; the
			// attachment itself still exists and is readable by id.
			continue
		}
		raw, marshalErr := json.Marshal(payload)
		if marshalErr != nil {
			h.Log.Warn("agent-runner: failed to encode attachment event",
				"conversation_id", trigger.ConversationID, "error", marshalErr)
			continue
		}
		persist("attachment", "agent", raw)
	}
}

// conversationAttachmentURL is the browser-facing content path of one
// conversation attachment. It is relative to the deployment's origin, which
// is exactly what the web app's <img>/<iframe>/<a download> need: those
// requests carry the reader's cookies, and the API serves the bytes (the
// object store is private, so no presigned URL is involved).
func conversationAttachmentURL(projectID, conversationID, attachmentID uuid.UUID) string {
	if projectID == uuid.Nil {
		return fmt.Sprintf("/api/v1/agents/conversations/%s/attachments/%s/content", conversationID, attachmentID)
	}
	return fmt.Sprintf("/api/v1/projects/%s/conversations/%s/attachments/%s/content", projectID, conversationID, attachmentID)
}
