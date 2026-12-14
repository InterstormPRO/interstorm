package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/artifactclient"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/executor"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
)

// Phase 4.8: a Code Interpreter turn's artifacts. Two things can put a file in
// the conversation:
//
//   - the runner itself, collecting what the turn wrote into the workspace it ran
//     in (Executor.CollectTurnArtifacts);
//   - the model's own MCP attach tool, which talks to services/api directly
//     and never passes through this process.
//
// Both end up in the same place - the API's conversation_attachments table -
// so the runner re-reads the list and emits one "attachment" event for every
// file created during this turn, whichever path put it there. The event is
// what the web thread renders (see apps/web's conversation-to-thread-messages),
// mirroring how rag_sources already carries a retrieval result into the
// transcript.
//
// And when the turn said it made a file and none of that happened, the runner
// says so too: one "artifacts_missing" event naming why. A reply promising a
// document and delivering nothing is the single most off-putting thing a chat
// agent can do, so the silence is what's being fixed here, not the upload.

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

// The reasons an expected file did not arrive, in the reader's terms. Mirrored
// by apps/web's ArtifactProblem — the banner is worded per reason, because
// "too big for the conversation" and "the sandbox could not be read" ask for
// different things of the person reading it.
const (
	// artifactProblemSkippedOverLimit: the turn produced more files than one
	// turn may attach, or more bytes than a turn may upload.
	artifactProblemSkippedOverLimit = "skipped_over_limit"
	// artifactProblemSkippedTooLarge: a file is bigger than the API can store
	// inline and serve back.
	artifactProblemSkippedTooLarge = "skipped_too_large"
	// artifactProblemCollectionFailed: the workspace could not be listed, or a
	// file in it could not be read or uploaded. Ours, not the agent's.
	artifactProblemCollectionFailed = "collection_failed"
	// artifactProblemClaimedNoFile: the reply names a file and the turn attached
	// nothing. A heuristic (see claimsFile), so it is phrased as "the file did
	// not arrive", never as an accusation.
	artifactProblemClaimedNoFile = "claimed_no_file"
	// artifactProblemTurnFailed: the turn ended in an error, so nothing was ever
	// going to be attached.
	artifactProblemTurnFailed = "turn_failed"
)

// artifactWhyUploadFailed is the handler-side sibling of executor's skip
// reasons: the file was collected from the workspace and the API refused it.
const artifactWhyUploadFailed = "upload_failed"

// artifactProblemFile is one candidate that did not reach the conversation.
type artifactProblemFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Why  string `json:"why"`
}

// artifactsMissingPayload is the payload of one "artifacts_missing" event.
type artifactsMissingPayload struct {
	Reason string                `json:"reason"`
	Files  []artifactProblemFile `json:"files"`
	// TurnStartedAt is the same stamp collection scoped the workspace listing
	// to, so the thread can show which turn the missing file belongs to.
	TurnStartedAt time.Time `json:"turn_started_at"`
}

// publishTurnArtifacts collects, uploads and announces this turn's files, and
// announces their absence when a file was expected and none arrived.
// Best-effort throughout: a failed upload is recorded and skipped, never
// failing a turn whose reply the user already has.
//
// It runs whether or not the turn succeeded — a turn that died halfway may still
// have left a complete file in the workspace, and dropping the collection on the
// floor is how a delivered file goes missing in silence. runFailed only changes
// the reason reported if nothing did arrive.
func (h *Handler) publishTurnArtifacts(
	ctx context.Context,
	trigger agent.Trigger,
	agentID uuid.UUID,
	handle *sandbox.Handle,
	since time.Time,
	runFailed bool,
	replyText string,
	persist func(eventType, source string, payload []byte),
) {
	if h.Artifacts == nil || !h.Artifacts.Enabled() {
		return
	}

	seen := make(map[uuid.UUID]artifactclient.Attachment)
	var skipped []executor.SkippedArtifact
	listingFailed := false
	// Every turn now goes through the collector. A fast chat turn reaches it with
	// a nil handle and no environment, where it resolves no filesystem and says
	// nothing; the model's own MCP tools then show up in the listing below. An
	// environment-backed turn has a nil handle too but *does* have a workspace —
	// that is the case the old `handle != nil` gate skipped entirely.
	if h.Executor != nil {
		collected, err := h.Executor.CollectTurnArtifacts(ctx, trigger, handle, since)
		skipped = append(skipped, collected.Skipped...)
		listingFailed = collected.ListingFailed
		if err != nil {
			h.Log.Warn("agent-runner: failed to collect turn artifacts",
				"conversation_id", trigger.ConversationID, "error", err)
		}
		for _, a := range collected.Files {
			att, attachErr := h.Artifacts.Attach(ctx, agentID, trigger.ConversationID, a.Name, a.Data)
			if attachErr != nil {
				h.Log.Warn("agent-runner: failed to attach turn artifact",
					"conversation_id", trigger.ConversationID, "file", a.Name, "error", attachErr)
				skipped = append(skipped, executor.SkippedArtifact{
					Name: a.Name,
					Size: int64(len(a.Data)),
					Why:  artifactWhyUploadFailed,
				})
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
	// slack the collector gives the filesystem clock.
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

	attached := 0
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
		attached++
	}

	reason := artifactsProblem(attached, skipped, listingFailed, runFailed, replyText)
	if reason == "" {
		return
	}
	// Sorted so the biggest offender leads the list the banner shows.
	sort.Slice(skipped, func(i, j int) bool { return skipped[i].Size > skipped[j].Size })
	files := make([]artifactProblemFile, 0, len(skipped))
	for _, s := range skipped {
		files = append(files, artifactProblemFile{Name: s.Name, Size: s.Size, Why: s.Why})
	}
	payload, err := json.Marshal(artifactsMissingPayload{Reason: reason, Files: files, TurnStartedAt: since})
	if err != nil {
		h.Log.Warn("agent-runner: failed to encode artifacts_missing event",
			"conversation_id", trigger.ConversationID, "error", err)
		return
	}
	persist("artifacts_missing", "agent", payload)
}

// artifactsProblem names what to tell the reader, or "" when there is nothing to
// say. The order is deliberate: a fact about bytes on disk (the turn failed, the
// workspace could not be read, a candidate was left behind) always outranks a
// reading of the reply's wording, so the heuristic below only speaks when the
// collection itself has nothing to report.
func artifactsProblem(attached int, skipped []executor.SkippedArtifact, listingFailed, runFailed bool, replyText string) string {
	switch {
	case runFailed && attached == 0:
		return artifactProblemTurnFailed
	case listingFailed && attached == 0:
		return artifactProblemCollectionFailed
	}
	for _, s := range skipped {
		switch s.Why {
		case executor.SkipTooLarge:
			return artifactProblemSkippedTooLarge
		case executor.SkipOverLimit:
			return artifactProblemSkippedOverLimit
		default:
			// Unreadable in the workspace, or refused by the API: either way the
			// file was there and delivering it was this process's job.
			return artifactProblemCollectionFailed
		}
	}
	if attached == 0 && claimsFile(replyText) {
		return artifactProblemClaimedNoFile
	}
	return ""
}

// artifactFileExtension matches the document, spreadsheet and image formats a
// Code Interpreter turn is asked for most often — see apps/mcp's create_* tools.
var artifactFileExtension = regexp.MustCompile(`(?i)\.(?:docx|xlsx|pptx|pdf|csv|html?|png|jpe?g|zip|md)\b`)

// artifactFileWord matches the words a reply uses when it says it made one. The
// Cyrillic stems need no word boundary: RE2's \b is ASCII-only, so requiring one
// around "файл" would never match at all.
var artifactFileWord = regexp.MustCompile(`(?i)файл|документ|таблиц|презентац|\b(?:files?|documents?|spreadsheets?|tables?|presentations?|reports?)\b`)

// claimsFile reports whether a turn's reply text reads as a promise that a file
// came with it. Deliberately a heuristic and deliberately used only when nothing
// was attached: it cannot tell "здесь файл report.xlsx" from "я не создавал
// файл", which is exactly why the banner it produces says the file did not
// arrive rather than that the agent lied, and why nothing is ever retried on the
// strength of it alone.
func claimsFile(text string) bool {
	if text == "" {
		return false
	}
	return artifactFileExtension.MatchString(text) || artifactFileWord.MatchString(text)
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
