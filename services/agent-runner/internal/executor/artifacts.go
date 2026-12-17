package executor

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
)

// Phase 4.8's "plan + sandbox" mode: an escalated (Code Interpreter) chat turn
// can leave files behind in its sandbox — a chart, a generated .docx/.xlsx
// report, an HTML page. After the turn, handler.Handle collects what the turn
// wrote and attaches it to the conversation, so the reader gets the file in
// the thread instead of reading a guess about where it lives.
//
// Collection happens over the sandbox backend's Exec — the only filesystem
// access the contract offers (there is no CopyFromContainer) — so a file is
// located by `find`, then read as base64 on stdout. That shape also keeps the
// sandbox untouched: nothing here needs a second mount, a new RPC or a
// provider-specific path.
//
// The same shape has to work for a conversation attached to a static
// environment, which has no sandbox this process owns and whose session runs in
// the folder's own checkout rather than sandboxWorkdir — hence a target instead
// of a container id, resolved exactly the way an incoming upload's is.

// artifactLimits gathers the numbers collection runs on in one place, so the
// reasons reported to the reader and the tests that check them read the same
// values instead of each repeating a literal.
type artifactLimits struct {
	// maxFiles bounds how many files one turn may attach. A turn that writes
	// more than this is almost certainly dumping a data directory, not producing
	// artifacts a reader wants in the thread.
	maxFiles int
	// maxFileBytes mirrors services/api's inline read cap
	// (MaxAttachmentContentSize, 10 MiB) with headroom for the multipart
	// envelope, so a file this runner uploads is always one the API can store
	// and later serve back.
	maxFileBytes int64
	// maxTotalBytes bounds the whole turn's upload: base64 output for every file
	// travels through one Exec call's stdout.
	maxTotalBytes int64
	// findLimit is how many candidate lines `find` may return before the
	// per-file size/type filters above decide what actually gets read. The
	// listing is sorted newest-first, so the candidates this drops are the
	// oldest in the workspace rather than an arbitrary slice of it.
	findLimit int
}

var turnArtifactLimits = artifactLimits{
	maxFiles:      12,
	maxFileBytes:  8 << 20,
	maxTotalBytes: 32 << 20,
	findLimit:     200,
}

// Artifact is one file collected from a turn's workspace.
type Artifact struct {
	// Name is the file's base name — what the reader sees in the thread.
	Name string
	Data []byte
}

// Why a candidate was found and then not attached. These strings reach the
// artifacts_missing event, so apps/web's ArtifactProblem mirrors them.
const (
	// SkipTooLarge is over the per-file cap: the API could not serve it back.
	SkipTooLarge = "too_large"
	// SkipOverLimit is one of more files than one turn may attach, or it would
	// have pushed the turn past its total upload budget.
	SkipOverLimit = "over_limit"
	// SkipUnreadable exists on disk but its bytes could not be read back.
	SkipUnreadable = "unreadable"
)

// SkippedArtifact names one candidate collection did not attach.
type SkippedArtifact struct {
	Name string
	Size int64
	Why  string
}

// TurnArtifacts is one turn's collection outcome: what came out of the
// workspace, what was found and left behind, and whether the listing itself
// worked.
type TurnArtifacts struct {
	Files   []Artifact
	Skipped []SkippedArtifact
	// Resolved is false when the turn has no filesystem of its own to read — a
	// fast chat turn, whose files only the model's own MCP tools could have put
	// in the conversation. Collection then says nothing either way, and the
	// caller must not read the empty Skipped list as "nothing was produced".
	Resolved bool
	// ListingFailed is true when `find` errored rather than coming back empty,
	// which is the one case where "no files" is a claim about this runner, not
	// about the workspace.
	ListingFailed bool
}

// CollectTurnArtifacts returns the files a turn wrote into the filesystem it ran
// on after since, plus the candidates it found and did not attach.
//
// The target is resolved by resumedAttachmentTarget, so both shapes are covered:
// a sandbox turn's own container at sandboxWorkdir, and a conversation attached
// to a static environment — whose Result.Handle is nil on purpose, because this
// process never owned that container — read through the environment's backend
// reference at the session's real cwd. Collection used to be gated on the handle
// alone, which silently skipped every environment-backed turn.
//
// Best-effort throughout: a failed listing sets ListingFailed and returns no
// files, and a single unreadable file is recorded and skipped rather than
// failing the whole collection. Nothing here fails a turn whose reply the reader
// already has — the caller turns the outcome into the artifacts_missing event.
//
// Excluded from the listing:
//   - everything the executor itself wrote at cold start (.goosehints, the
//     bundled skills tree under .agents/skills, the carried-over
//     conversation-context.md);
//   - dependency/cache trees (node_modules, .venv, __pycache__, .cache, .npm)
//     and .git, whose files are inputs the agent installed, not artifacts it
//     produced;
//   - dotfiles anywhere: a turn that writes .env or .mcp.json is configuring
//     itself, and those are exactly the files that must never be served back
//     to a reader.
func (e *Executor) CollectTurnArtifacts(
	ctx context.Context,
	trigger agent.Trigger,
	handle *sandbox.Handle,
	since time.Time,
) (TurnArtifacts, error) {
	out := TurnArtifacts{}
	if e.sandboxMgr == nil {
		return out, errors.New("executor: no sandbox backend to collect artifacts from")
	}
	target, ok := e.resumedAttachmentTarget(ctx, trigger, handle)
	if !ok || target.ref == "" || target.workdir == "" {
		return out, nil
	}
	out.Resolved = true

	limits := turnArtifactLimits
	listing, code, err := e.execInTarget(ctx, target, []string{
		"sh", "-c", artifactFindScript(target.workdir, since, limits),
	})
	if err != nil {
		out.ListingFailed = true
		return out, fmt.Errorf("executor: list turn artifacts: %w", err)
	}
	if code != 0 || strings.TrimSpace(listing) == "" {
		// A workspace with no eligible files is the normal case for most turns,
		// so a non-zero find exit (a missing optional directory, say) is not an
		// error worth surfacing.
		return out, nil
	}

	var total int64
	for _, line := range strings.Split(listing, "\n") {
		_, sizeRaw, relPath, found := cutThree(line)
		if !found {
			continue
		}
		size, parseErr := strconv.ParseInt(sizeRaw, 10, 64)
		if parseErr != nil || size <= 0 {
			continue
		}
		// Defensive: find only ever prints paths under ./ here, but a
		// traversal-shaped line must never become a read of something else.
		clean := path.Clean(relPath)
		if !strings.HasPrefix(clean, "./") || strings.Contains(clean, "..") {
			continue
		}
		name := filepath.Base(clean)
		if size > limits.maxFileBytes {
			out.Skipped = append(out.Skipped, SkippedArtifact{Name: name, Size: size, Why: SkipTooLarge})
			continue
		}
		if len(out.Files) >= limits.maxFiles || total+size > limits.maxTotalBytes {
			// Reported rather than dropped in silence: the reader is being told
			// the turn made files, and this is the one candidate list that says
			// which of them never arrived.
			out.Skipped = append(out.Skipped, SkippedArtifact{Name: name, Size: size, Why: SkipOverLimit})
			continue
		}

		data, readErr := e.readTargetFile(ctx, target, clean)
		if readErr != nil || len(data) == 0 {
			out.Skipped = append(out.Skipped, SkippedArtifact{Name: name, Size: size, Why: SkipUnreadable})
			continue
		}
		if int64(len(data)) > limits.maxFileBytes {
			out.Skipped = append(out.Skipped, SkippedArtifact{Name: name, Size: int64(len(data)), Why: SkipTooLarge})
			continue
		}
		total += int64(len(data))
		out.Files = append(out.Files, Artifact{Name: name, Data: data})
	}
	return out, nil
}

// execInTarget runs one command in the target's container, on whichever side of
// the sandbox contract the target lives: an ephemeral sandbox is owned by this
// process and addressed by container id, an environment by its backend ref.
func (e *Executor) execInTarget(ctx context.Context, t attachmentsTarget, cmd []string) (string, int, error) {
	if t.environment {
		return e.sandboxMgr.ExecEnvironment(ctx, t.ref, cmd)
	}
	return e.sandboxMgr.Exec(ctx, t.ref, cmd)
}

// readTargetFile reads one workspace file as base64 and decodes it. Base64 is
// not a preference: Backend.Exec returns a single combined text stream, so raw
// binary bytes would be corrupted by whatever the transport does with non-UTF-8
// content.
func (e *Executor) readTargetFile(ctx context.Context, t attachmentsTarget, relPath string) ([]byte, error) {
	out, code, err := e.execInTarget(ctx, t, []string{
		"sh", "-c", "base64 -- " + shellQuote("./"+strings.TrimPrefix(relPath, "./")),
	})
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("executor: read %s: exit code %d", relPath, code)
	}
	compact := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', ' ', '\t':
			return -1
		}
		return r
	}, out)
	data, err := base64.StdEncoding.DecodeString(compact)
	if err != nil {
		return nil, fmt.Errorf("executor: decode %s: %w", relPath, err)
	}
	return data, nil
}

// artifactFindScript builds the one shell command collection runs to discover
// candidates: files under the turn's own working directory, modified after the
// turn's start, outside the executor's scaffolding, printed as
// "mtime<TAB>size<TAB>path" and sorted newest first for the Go side to filter.
//
// The size cap is deliberately not a find predicate: a file that is too big has
// to come back as a named candidate, because "the turn wrote a 40 MB report and
// it could not be attached" is the difference between an honest banner and a
// reply that quietly promises a file that never arrives.
func artifactFindScript(workdir string, since time.Time, limits artifactLimits) string {
	// -newermt takes an @epoch reference, which every GNU find (the goose
	// image is Debian-based) understands; the second-resolution stamp is
	// deliberately one second early so a file written in the same second the
	// turn started is not missed.
	stamp := strconv.FormatInt(since.Add(-time.Second).Unix(), 10)
	excludeDirs := []string{
		"./.git", "./.agents", "./.goose", "./.config", "./.local", "./.cache", "./.npm",
		"./node_modules", "./.venv", "./venv", "./__pycache__", "./.pytest_cache", "./.mypy_cache",
		// Delivered user uploads. The `! -name '.*'` rule above already hides the
		// directory itself, but the delivery manifest inside it is deliberately
		// dot-free (see attachments.go) — this is what keeps that bookkeeping file,
		// and anything the agent's own tools write in there, from coming back to
		// the conversation as an "artifact the agent produced".
		"./.attachments",
		// Delivered agent memory files, on exactly the same rule as the ones above:
		// the manifest inside `.memory` is deliberately dot-free too.
		"./.memory",
	}
	var b strings.Builder
	b.WriteString("cd " + shellQuote(workdir) + " 2>/dev/null || exit 0\n")
	b.WriteString("find . -type f -newermt \"@" + stamp + "\"")
	b.WriteString(" ! -name '.*'")
	for _, dir := range excludeDirs {
		b.WriteString(" ! -path '" + dir + "/*'")
	}
	b.WriteString(" -printf '%T@\\t%s\\t%p\\n' 2>/dev/null")
	// Newest first, then truncated: a workspace full of files an earlier turn
	// left behind must not crowd this turn's output out of the candidate window.
	b.WriteString(" | sort -rn | head -n " + strconv.Itoa(limits.findLimit) + "\n")
	return b.String()
}

// cutThree splits a find line on its first two tabs, returning the pieces the
// caller cares about. The mtime is dropped: it only ever mattered for the sort.
func cutThree(line string) (mtime, size, filePath string, ok bool) {
	trimmed := strings.TrimSpace(line)
	mtime, rest, found := strings.Cut(trimmed, "\t")
	if !found {
		return "", "", "", false
	}
	size, filePath, found = strings.Cut(rest, "\t")
	if !found {
		return "", "", "", false
	}
	return mtime, size, filePath, true
}

// shellQuote single-quotes s for POSIX sh, escaping embedded quotes. Only
// trusted values (the fixed workspace path, find's own printed paths) reach
// it, but a quoted path is cheap insurance against a file name with spaces.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
