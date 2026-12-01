package executor

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// Phase 4.8's "plan + sandbox" mode: an escalated (Code Interpreter) chat turn
// can leave files behind in its sandbox — a chart, a generated .docx/.xlsx
// report, an HTML page. After the turn, handler.Handle collects what the turn
// wrote and attaches it to the conversation, so the reader gets the file in
// the thread instead of reading a guess about where it lives.
//
// Collection happens over sandbox.Backend.Exec — the only filesystem access
// the sandbox contract offers (there is no CopyFromContainer) — so a file is
// located by `find`, then read as base64 on stdout. That shape also keeps the
// sandbox untouched: nothing here needs a second mount, a new RPC or a
// provider-specific path.

const (
	// artifactMaxFiles bounds how many files one turn may attach. A turn that
	// writes more than this is almost certainly dumping a data directory, not
	// producing artifacts a reader wants in the thread.
	artifactMaxFiles = 12
	// artifactMaxFileBytes mirrors services/api's inline read cap
	// (MaxAttachmentContentSize, 10 MiB) with headroom for the multipart
	// envelope, so a file this runner uploads is always one the API can
	// store and later serve back.
	artifactMaxFileBytes = 8 << 20
	// artifactMaxTotalBytes bounds the whole turn's upload: base64 output for
	// every file travels through one Exec call's stdout.
	artifactMaxTotalBytes = 24 << 20
	// artifactFindLimit is how many candidate lines `find` may return before
	// the per-file size/type filters above decide what actually gets read.
	artifactFindLimit = 60
)

// Artifact is one file collected from a turn's sandbox workspace.
type Artifact struct {
	// Name is the file's base name — what the reader sees in the thread.
	Name string
	Data []byte
}

// CollectArtifacts returns the files written into handle's workspace after
// since. Best-effort by design: a turn that produced files but whose listing
// failed logs nothing here (Run's caller decides), and a single unreadable
// file is skipped rather than failing the whole collection.
//
// Excluded from the listing:
//   - everything the executor itself wrote at cold start (.goosehints, the
//     bundled skills tree under .agents/skills, the carried-over
//     conversation-context.md);
//   - dependency/cache trees (node_modules, .venv, __pycache__, .cache,
//     .npm) and .git, whose files are inputs the agent installed, not
//     artifacts it produced;
//   - dotfiles anywhere: a turn that writes .env or .mcp.json is configuring
//     itself, and those are exactly the files that must never be served back
//     to a reader.
func (e *Executor) CollectArtifacts(ctx context.Context, handle *sandbox.Handle, since time.Time) ([]Artifact, error) {
	if handle == nil || handle.ContainerID == "" || e.sandboxMgr == nil {
		return nil, nil
	}

	listing, code, err := e.sandboxMgr.Exec(ctx, handle.ContainerID, []string{
		"sh", "-c", artifactFindScript(since),
	})
	if err != nil {
		return nil, fmt.Errorf("executor: list turn artifacts: %w", err)
	}
	if code != 0 || strings.TrimSpace(listing) == "" {
		// A sandbox with no eligible files is the normal case for most turns,
		// so a non-zero find exit (a missing optional directory, say) is not
		// an error worth surfacing.
		return nil, nil
	}

	var artifacts []Artifact
	var total int64
	for _, line := range strings.Split(listing, "\n") {
		sizeRaw, relPath, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		size, err := strconv.ParseInt(sizeRaw, 10, 64)
		if err != nil || size <= 0 || size > artifactMaxFileBytes {
			continue
		}
		// Defensive: find only ever prints paths under ./ here, but a
		// traversal-shaped line must never become a read of something else.
		clean := path.Clean(relPath)
		if !strings.HasPrefix(clean, "./") || strings.Contains(clean, "..") {
			continue
		}
		if len(artifacts) >= artifactMaxFiles || total+size > artifactMaxTotalBytes {
			break
		}

		data, err := e.readSandboxFile(ctx, handle.ContainerID, clean)
		if err != nil || len(data) == 0 {
			continue
		}
		if int64(len(data)) > artifactMaxFileBytes {
			continue
		}
		total += int64(len(data))
		artifacts = append(artifacts, Artifact{
			Name: filepath.Base(clean),
			Data: data,
		})
	}
	return artifacts, nil
}

// readSandboxFile reads one workspace file as base64 and decodes it. Base64
// is not a preference: Backend.Exec returns a single combined text stream, so
// raw binary bytes would be corrupted by whatever the transport does with
// non-UTF-8 content.
func (e *Executor) readSandboxFile(ctx context.Context, containerID, relPath string) ([]byte, error) {
	out, code, err := e.sandboxMgr.Exec(ctx, containerID, []string{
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

// artifactFindScript builds the one shell command CollectArtifacts runs to
// discover candidates: files under the session's cwd, modified after the
// turn's start, smaller than the per-file cap, outside the executor's own
// scaffolding, printed as "size<TAB>path" for the Go side to filter.
func artifactFindScript(since time.Time) string {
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
	}
	var b strings.Builder
	b.WriteString("cd " + shellQuote(sandboxWorkdir) + " 2>/dev/null || exit 0\n")
	b.WriteString("find . -type f -newermt \"@" + stamp + "\"")
	b.WriteString(" -size -" + strconv.Itoa(artifactMaxFileBytes>>20) + "M")
	b.WriteString(" ! -name '.*'")
	for _, dir := range excludeDirs {
		b.WriteString(" ! -path '" + dir + "/*'")
	}
	b.WriteString(" -printf '%s\\t%p\\n' 2>/dev/null")
	b.WriteString(" | head -n " + strconv.Itoa(artifactFindLimit) + "\n")
	return b.String()
}

// shellQuote single-quotes s for POSIX sh, escaping embedded quotes. Only
// trusted values (the fixed workspace path, find's own printed paths) reach
// it, but a quoted path is cheap insurance against a file name with spaces.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
