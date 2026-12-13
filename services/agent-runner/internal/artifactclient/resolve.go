// resolve.go turns the API's attachment listing into the runner's own view of
// a conversation's files: metadata and the text the API extracted at upload
// time for every one of them, bytes only for the ones the caller asks to read.
//
// The split is what keeps delivery cheap. A sandbox that survives several turns
// already holds the earlier files, so the caller reads its manifest first and
// asks for bytes only for the ids missing from it — one list call plus a
// download per genuinely new file, instead of the whole dialog's payload on
// every turn.
package artifactclient

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
)

// maxResolveBytes bounds what one Resolve call buffers across all its files.
// The API already caps a single upload, so reaching this means a deployment
// allows more than this process can hold; the read stops there rather than
// growing without limit on a turn that named a dozen large files.
const maxResolveBytes = 96 << 20

// Resolve lists the conversation's attachments and returns the ones the turn is
// about, oldest first when ids is empty (every file of the conversation — what
// a cold-started sandbox needs, since it has nothing on disk yet) or in the
// order given otherwise (this turn's files, for a sandbox that already carries
// the previous ones). An id the conversation doesn't hold is simply absent: a
// trigger naming a file someone deleted must not fail the turn.
//
// wantBytes decides which entries get their Data read. It runs per entry, after
// the metadata is known, so a caller can ask for one file type only. A nil
// wantBytes means "metadata only", which is all a prompt needs.
//
// A file whose bytes could not be read comes back without them and the call
// returns a non-nil error alongside a non-empty result: the metadata is still
// worth telling the agent about, and the missing bytes are retried on the next
// turn (the caller's manifest deliberately does not record an entry that was
// never written). Callers that use the result must therefore log the error and
// carry on rather than treating it as "nothing resolved".
func (c *Client) Resolve(ctx context.Context, agentID, conversationID uuid.UUID, ids []uuid.UUID, wantBytes func(agent.AttachedFile) bool) ([]agent.AttachedFile, error) {
	if !c.Enabled() {
		return nil, errors.New("artifactclient: not configured (InterstormAPIURL and an agent key issuer are required)")
	}
	listed, err := c.List(ctx, agentID, conversationID)
	if err != nil {
		return nil, err
	}

	picked := make([]Attachment, 0, len(listed))
	if len(ids) == 0 {
		picked = listed
	} else {
		byID := make(map[uuid.UUID]Attachment, len(listed))
		for _, att := range listed {
			byID[att.ID] = att
		}
		// First occurrence wins, so a trigger that repeats an id can't make the
		// runner write the same file twice.
		seen := make(map[uuid.UUID]bool, len(ids))
		for _, id := range ids {
			att, ok := byID[id]
			if !ok || seen[id] {
				continue
			}
			seen[id] = true
			picked = append(picked, att)
		}
	}

	out := make([]agent.AttachedFile, 0, len(picked))
	var (
		failed  []error
		read    int64
		capNote error
	)
	for _, att := range picked {
		file := agent.AttachedFile{
			ID:            att.ID,
			ExtractStatus: att.ExtractStatus,
			ExtractText:   att.ExtractText,
		}
		if att.File != nil {
			file.FileName = att.File.FileName
			file.ContentType = att.File.ContentType
			file.Size = att.File.FileSize
		}
		if wantBytes == nil || !wantBytes(file) || file.Size == 0 {
			out = append(out, file)
			continue
		}
		if capNote != nil {
			// Past the batch ceiling: the remaining files keep their metadata
			// and get picked up on a later turn, when the earlier ones are
			// already recorded as delivered.
			out = append(out, file)
			continue
		}
		if read+file.Size > maxResolveBytes {
			capNote = fmt.Errorf("artifactclient: stopping at %d bytes of conversation files for %s (cap %d)", read, conversationID, maxResolveBytes)
			failed = append(failed, capNote)
			out = append(out, file)
			continue
		}
		data, err := c.Download(ctx, agentID, conversationID, att.ID)
		if err != nil {
			failed = append(failed, err)
			out = append(out, file)
			continue
		}
		read += int64(len(data))
		file.Data = data
		out = append(out, file)
	}
	return out, errors.Join(failed...)
}

// IsImage reports whether an attachment's type is one a multimodal model can be
// handed directly, rather than only through the text extracted from it.
//
// Content type first, extension second: a file uploaded without a usable media
// type still reads as a screenshot by its name, and sending a non-image as an
// image part is a provider-side rejection that costs the whole turn.
func IsImage(contentType, fileName string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(ct, "image/") {
		// svg+xml is the one image type a chat API won't rasterise, and it is
		// also a script the model would have to be told not to render.
		return ct != "image/svg+xml"
	}
	if ct != "" && ct != "application/octet-stream" {
		return false
	}
	ext := ""
	if dot := strings.LastIndex(fileName, "."); dot >= 0 {
		ext = strings.ToLower(fileName[dot+1:])
	}
	switch ext {
	case "png", "jpg", "jpeg", "webp", "gif", "bmp":
		return true
	default:
		return false
	}
}
