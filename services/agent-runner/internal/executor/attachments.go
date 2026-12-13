// attachments.go delivers the files a person brought into a dialog from their
// own disk into the place the agent works, so a sandboxed turn can open them
// with its own tools instead of the model being told a file exists and having
// nowhere to read it.
//
// Two rules shape the design:
//
//   - Nothing about a delivered name is trusted. The value comes from a
//     user-controlled file name, so it is reduced to a base name and any
//     leftover traversal or separator is removed before it becomes a tar
//     entry. A path is never assembled from a name as if the name were a
//     directive.
//   - Delivery is incremental and restart-safe. The directory carries a small
//     manifest of the attachment ids already written, read back with one
//     `cat`. A kept-alive sandbox therefore gets only the files that are new
//     since its last turn, and a runner that restarted mid-conversation finds
//     the manifest on disk rather than re-uploading the whole dialog's files
//     (or, worse, believing an empty in-memory map).
//
// Files land in a dot-directory, `.attachments/`, so the executor's own
// scaffolding rule in artifacts.go (`! -name '.*'`) already keeps a user's
// file from being collected back as an "artifact the agent produced";
// artifactFindScript's excludeDirs names it too, as a second line of defence
// against a file inside it being round-tripped into the conversation.
package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
)

// attachmentsDirName is the directory delivered files live in, relative to the
// session's working directory. Dot-prefixed deliberately: it keeps the whole
// subtree out of the artifact collector's default view (see the package doc
// comment) and marks it as runner-managed scaffolding rather than the agent's
// own output.
const attachmentsDirName = ".attachments"

// deliveryManifestName is the file inside that directory listing the
// attachment ids already on disk. Its name is dot-free on purpose — the
// artifact collector's `! -name '.*'` rule would otherwise hide it, and hiding
// the bookkeeping file is exactly how a stale manifest survives.
const deliveryManifestName = "interstorm-delivered.json"

// attachmentsTarget is one filesystem the runner can write into: the
// conversation's own sandbox container, or a static environment's container.
// The two are reached through different halves of sandbox.FullBackend
// (CopyToContainer/Exec versus CopyToEnvironment/ExecEnvironment) but are
// otherwise treated identically.
type attachmentsTarget struct {
	// ref is a sandbox.Handle's ContainerID for a conversation sandbox, or
	// the environment's backend reference for a static environment. Opaque
	// here, exactly as it is to the backend interfaces.
	ref string
	// environment selects the static-environment half of the backend.
	environment bool
	// workdir is the session's own working directory — the place the agent
	// looks. /home/goose for an ephemeral sandbox and for a chat sandbox
	// resumed between turns; the folder's checkout for an environment-backed
	// conversation, which is where its ACP session actually runs.
	workdir string
}

// attachmentsRelManifest is the manifest's tar-relative name.
func attachmentsRelManifest() string { return attachmentsDirName + "/" + deliveryManifestName }

// sanitizeAttachmentName reduces a user-supplied file name to something safe to
// create. filepath-equivalent Base drops any directory, and the remaining
// characters are restricted to what a shell, a tar and every supported
// filesystem agree on: nothing that could still escape, nothing that could
// read as an option, nothing that would break the quoted path the agent is
// handed. The attachment id suffix keeps two different files that sanitize to
// the same name from overwriting each other.
func sanitizeAttachmentName(fileName string, id uuid.UUID) string {
	name := strings.ReplaceAll(fileName, "\\", "/")
	name = path.Base(name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." || name == "/" || name == "" {
		name = "file"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			// Any script, not just ASCII: the file is as likely to be called
			// "Отчёт.pdf" as "report.pdf", and folding those letters to
			// underscores would leave the agent with "____.pdf-1a2b3c4d" — a name
			// that says nothing about the file it points at.
			b.WriteRune(r)
		case r == '-' || r == '_' || r == '.' || r == ' ':
			b.WriteRune(r)
		default:
			// Separators, quotes, control characters, shell metacharacters, emoji.
			b.WriteRune('_')
		}
	}
	// A leftover leading "." would hide the file from the agent's own listings,
	// and a leading "-" would read as an option to whichever tool it is opened
	// with.
	name = strings.Trim(b.String(), ". -")
	if name == "" {
		name = "file"
	}
	// Bound the name so a long upload can't push the tar entry or the path the
	// prompt quotes past anything reasonable; the extension is worth more than
	// the stem, so the cut keeps the tail. Measured in runes, because a
	// non-Latin name's bytes are not its characters and slicing by byte count
	// would cut one in half.
	const maxNameLen = 120
	if runes := []rune(name); len(runes) > maxNameLen {
		ext := []rune(path.Ext(name))
		keep := ext
		if len(keep) > 12 {
			keep = keep[:12]
		}
		stemLen := maxNameLen - len(keep)
		if available := len(runes) - len(ext); stemLen > available {
			stemLen = available
		}
		if stemLen < 0 {
			stemLen = 0
		}
		name = strings.TrimRight(string(runes[:stemLen]), ". -") + string(keep)
	}
	return name + "-" + id.String()[:8]
}

// deliveredManifest is `.attachments/interstorm-delivered.json`. A list rather than a
// map: it is written by this package and read by this package, and the only
// question ever asked of it is "have I already written this id?".
type deliveredManifest struct {
	Delivered []string `json:"delivered"`
}

// readDelivered loads the manifest with one exec. A missing file (non-zero
// exit) means nothing has been delivered yet, which is the normal first-turn
// case rather than an error. A malformed file is treated the same way: the
// files themselves are still on disk, and rewriting the manifest over a
// corrupt one is the recovery.
func (e *Executor) readDelivered(ctx context.Context, t attachmentsTarget) map[string]bool {
	out := map[string]bool{}
	var (
		stdout string
		code   int
		err    error
	)
	cmd := []string{"cat", t.workdir + "/" + attachmentsRelManifest()}
	if t.environment {
		stdout, code, err = e.sandboxMgr.ExecEnvironment(ctx, t.ref, cmd)
	} else {
		stdout, code, err = e.sandboxMgr.Exec(ctx, t.ref, cmd)
	}
	if err != nil || code != 0 {
		return out
	}
	var manifest deliveredManifest
	if json.Unmarshal([]byte(stdout), &manifest) != nil {
		return out
	}
	for _, id := range manifest.Delivered {
		out[id] = true
	}
	return out
}

// buildAttachmentsTar renders the delivery directory: every file under
// `.attachments/` plus the manifest that lists them, in one archive.
//
// The manifest goes in the same tar as the files it describes on purpose — a
// write that failed partway can then never leave the runner believing a file is
// on disk when it is not, which is the failure mode a separate second copy
// would open up.
//
// Returns a nil buffer when there is nothing to write, the convention
// buildFileTar already follows.
func buildAttachmentsTar(entries []fileEntry, ids []string) (*bytes.Buffer, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	body, err := json.Marshal(deliveredManifest{Delivered: ids})
	if err != nil {
		return nil, fmt.Errorf("executor: encode attachment manifest: %w", err)
	}
	all := append(append([]fileEntry{}, entries...), fileEntry{
		RelPath: attachmentsRelManifest(),
		Content: string(body),
		Mode:    defaultFileMode,
	})
	// Parent-directory entries are written ahead of the files by buildFileTar,
	// so `.attachments` itself needs no entry of its own here.
	return buildFileTar(all, nil)
}

// planAttachmentDelivery decides what still has to be written. It returns the
// tar entries for the files missing from `already`, the full id list the new
// manifest must carry, and the files that are on disk once this is over —
// already-there ones included, since those are just as readable to the agent.
//
// Ids already in `already` stay in the manifest even when this batch says
// nothing about them: their files are still on disk, and a manifest that lost
// them would have the next turn upload the same bytes again.
//
// A name that sanitizes onto an already-written name gets the id suffix, which
// sanitizeAttachmentName always appends, so a collision can't silently drop a
// file. The map below still guards against two entries of the same batch
// landing on one path (same id twice in one trigger).
func planAttachmentDelivery(already map[string]bool, used map[string]bool, files []agent.AttachedFile) (entries []fileEntry, ids []string, present []agent.AttachedFile) {
	ids = make([]string, 0, len(already)+len(files))
	for id := range already {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, f := range files {
		id := f.ID.String()
		if already[id] {
			present = append(present, f)
			continue
		}
		if len(f.Data) == 0 {
			// No bytes to write — a file whose download failed, or a genuinely
			// empty one. Deliberately not recorded as delivered: the next turn
			// should retry rather than believe a file is there that isn't, and an
			// empty upload costs nothing to attempt again.
			continue
		}
		name := sanitizeAttachmentName(f.FileName, f.ID)
		for used[name] {
			// Defensive: the id suffix already makes names unique, so this only
			// trips on an id whose first 8 hex characters repeat.
			name = name + "x"
		}
		used[name] = true
		entries = append(entries, fileEntry{
			RelPath: attachmentsDirName + "/" + name,
			Content: string(f.Data),
			Mode:    defaultFileMode,
		})
		already[id] = true
		ids = append(ids, id)
		present = append(present, f)
	}
	return entries, ids, present
}

// deliverTurnAttachments brings this turn's conversation files into t and
// returns the ones on disk afterwards, in the order the API listed them — the
// list every agent-facing note about the files is built from, so a file the
// runner could not read is absent from what the agent is told rather than
// promised and missing.
//
// turnOnly picks the scope. A sandbox kept alive between turns already holds
// everything an earlier turn delivered (its manifest says so), so it needs only
// the ids this turn names; a container created for this turn needs the
// conversation's whole set, or files uploaded before it would never arrive.
// Nothing here is fatal for the turn: failures are logged and shrink the
// returned list. The user already sees the file card in the thread, and losing
// the answer because a container refused one write would be the worse trade.
func (e *Executor) deliverTurnAttachments(ctx context.Context, t attachmentsTarget, cfg agent.Config, trigger agent.Trigger, turnOnly bool) []agent.AttachedFile {
	src := e.opts.Attachments
	if src == nil || !src.Enabled() || t.ref == "" || t.workdir == "" {
		return nil
	}
	var ids []uuid.UUID
	if turnOnly {
		if len(trigger.AttachmentIDs) == 0 {
			return nil
		}
		ids = trigger.AttachmentIDs
	}
	already := e.readDelivered(ctx, t)
	// Bytes are asked for per file, only where the target doesn't already have
	// that id: this is what keeps a long conversation's later turns from
	// re-reading megabytes the container never forgot.
	files, err := src.Resolve(ctx, cfg.ID, trigger.ConversationID, ids, func(f agent.AttachedFile) bool {
		return !already[f.ID.String()]
	})
	if err != nil {
		e.log.Warn("executor: some conversation attachments could not be read",
			"conversation_id", trigger.ConversationID, "error", err)
	}
	if len(files) == 0 {
		return nil
	}
	present, err := e.writeAttachments(ctx, t, files, already)
	if err != nil {
		e.log.Warn("executor: failed to deliver conversation attachments",
			"conversation_id", trigger.ConversationID, "error", err)
		return nil
	}
	return present
}

// writeAttachments archives `files` into t and records them in its manifest,
// skipping the ones `already` says the target already holds. Returns the files
// now on disk. The manifest travels in the same archive as the files it names
// (see buildAttachmentsTar), so a half-failed write can't be believed.
func (e *Executor) writeAttachments(ctx context.Context, t attachmentsTarget, files []agent.AttachedFile, already map[string]bool) ([]agent.AttachedFile, error) {
	if len(files) == 0 || t.ref == "" || t.workdir == "" {
		return nil, nil
	}
	if already == nil {
		already = e.readDelivered(ctx, t)
	}
	entries, ids, present := planAttachmentDelivery(already, map[string]bool{}, files)
	if len(entries) == 0 {
		// Everything named is already on disk. Rewriting the manifest would be a
		// container round-trip for no change.
		return present, nil
	}
	buf, err := buildAttachmentsTar(entries, ids)
	if err != nil {
		return nil, fmt.Errorf("executor: build attachments tar: %w", err)
	}
	if buf == nil {
		return present, nil
	}
	if t.environment {
		if err := e.sandboxMgr.CopyToEnvironment(ctx, t.ref, t.workdir, buf); err != nil {
			return nil, fmt.Errorf("executor: write attachments to environment: %w", err)
		}
		return present, nil
	}
	if err := e.sandboxMgr.CopyToContainer(ctx, t.ref, t.workdir, buf); err != nil {
		return nil, fmt.Errorf("executor: write attachments to sandbox: %w", err)
	}
	return present, nil
}

// environmentAttachmentTarget names where an environment-backed conversation's
// files go: its own container, at the session's real cwd — the folder's
// checkout, not sandboxWorkdir, because that is what the ACP session was opened
// at (see coldStartEnvironment's own doc comment on why runner scaffolding
// avoids that directory in general, and why a read-only input file is the case
// that can't be served from anywhere else).
func environmentAttachmentTarget(backendRef, workdir string) attachmentsTarget {
	return attachmentsTarget{ref: backendRef, environment: true, workdir: workdir}
}

// resumedAttachmentTarget names the filesystem a turn that reattached to
// something already running should write into, and reports whether there is one.
//
// Two shapes reach here. A chat conversation whose ephemeral sandbox was kept
// alive owns its container, so the handle says everything. A provider_cli
// conversation keeps only a client alive across turns — its container belongs to
// an environment this process doesn't own — so the handle is nil and the
// environment's row has to name the backend instead, exactly as
// coldStartEnvironment resolves it on a turn that had no client to resume.
func (e *Executor) resumedAttachmentTarget(ctx context.Context, trigger agent.Trigger, handle *sandbox.Handle) (attachmentsTarget, bool) {
	if handle != nil && handle.ContainerID != "" {
		return attachmentsTarget{ref: handle.ContainerID, workdir: sandboxWorkdir}, true
	}
	if trigger.EnvironmentID == nil || trigger.Workdir == nil || *trigger.Workdir == "" || e.envRepo == nil {
		return attachmentsTarget{}, false
	}
	env, err := e.envRepo.FindEnvironmentByID(ctx, *trigger.EnvironmentID)
	if err != nil || env.BackendRef == nil || *env.BackendRef == "" {
		return attachmentsTarget{}, false
	}
	return resumedAttachmentTargetFor(handle, *env.BackendRef, *trigger.Workdir)
}

// resumedAttachmentTargetFor is the decision above without the round trip: given
// the handle this process owns (or doesn't) and the environment's own backend
// reference, which filesystem does a resumed turn read and write? Split out
// because the nil-handle branch is exactly what artifact collection used to get
// wrong, and it should be testable without a database behind the executor.
func resumedAttachmentTargetFor(handle *sandbox.Handle, backendRef, workdir string) (attachmentsTarget, bool) {
	if handle != nil && handle.ContainerID != "" {
		return attachmentsTarget{ref: handle.ContainerID, workdir: sandboxWorkdir}, true
	}
	if backendRef == "" || workdir == "" {
		return attachmentsTarget{}, false
	}
	return environmentAttachmentTarget(backendRef, workdir), true
}

// attachedFilesSection is the ".goosehints" block naming the files sitting in
// the sandbox — the same treatment the installed Python libraries get (see
// sandboxLibrariesInstruction): stated once, in the system prompt, as
// reference material the agent can rely on instead of guessing at.
//
// Relative paths, because the hints file lives in the cwd the agent starts in.
// An extract_status other than "ready" is stated rather than hidden: a scanned
// PDF the runner could not read is information the agent needs before it
// decides to open it.
func attachedFilesSection(files []agent.AttachedFile) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Attached files\n\n")
	b.WriteString("These files are in `" + attachmentsDirName + "/` of this working directory — the person " +
		"uploaded them into the conversation, or an earlier turn of it produced them. Open them with your " +
		"own tools; they are on disk, not in this message.\n\n")
	for _, f := range files {
		fmt.Fprintf(&b, "- `%s/%s` — %s, %s", attachmentsDirName, sanitizeAttachmentName(f.FileName, f.ID), humanBytes(f.Size), f.ContentType)
		if note := extractStatusNote(f.ExtractStatus); note != "" {
			b.WriteString(", " + note)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// extractStatusNote turns an attachment's extraction outcome into the one
// sentence the agent needs. Empty for the cases that say nothing useful: "none"
// (an agent's own artifact, never extracted) and "ready" (the file is on disk,
// which the line already said).
func extractStatusNote(status string) string {
	switch status {
	case agent.ExtractStatusFailed:
		return "no text could be extracted from it"
	case agent.ExtractStatusSkipped:
		return "text extraction is not configured on this deployment"
	case agent.ExtractStatusTooLarge:
		return "too large to extract, so it is on disk only"
	default:
		return ""
	}
}

// humanBytes renders a size for a prompt line: whole units, one decimal, the
// largest that fits. Exactness is not the point — the agent is deciding whether
// to read the file or sample it.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	units := []string{"KiB", "MiB", "GiB"}
	for _, u := range units {
		value /= unit
		if value < unit || u == units[len(units)-1] {
			return fmt.Sprintf("%.1f %s", value, u)
		}
	}
	return fmt.Sprintf("%d B", n)
}
