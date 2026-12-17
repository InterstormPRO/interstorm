// memory_files.go delivers the files an agent's memories hold into the place
// the agent works, so a turn that remembers "always use our brand template"
// can actually open it instead of describing it.
//
// It is the same shape as attachments.go (see that file for why a dot-directory,
// a manifest read back with one `cat`, and a never-trusted file name all matter)
// and differs in three ways that come from where memory files come from:
//
//   - The whole set is delivered on every cold start, not just "this turn's".
//     A memory file has no turn that introduced it: it was taught once and is
//     meant to apply forever, so a container that has just been created needs
//     all of it. A kept-alive container needs only what the manifest says is
//     missing, which is the same rule attachments follow.
//   - The volume is capped in aggregate. A memory can hold several files and
//     nothing about a memory says how big the pile should be, so delivery stops
//     at maxMemoryDeliveryBytes rather than growing with whatever the agent
//     accumulated over months.
//   - The metadata comes from the runner's own database read (the
//     agent_memory_files table), while the bytes come over services/api with the
//     agent's own key: reading a table this process already reads is cheaper
//     than a round trip, and a byte stream is not something to put in SQL.
package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
)

// memoryDirName is the directory the delivered memory files live in, relative
// to the session's working directory. Dot-prefixed for exactly the reason
// attachmentsDirName is: it keeps the subtree out of the artifact collector's
// default view, and marks the files as runner-managed scaffolding rather than
// something the agent produced this turn.
const memoryDirName = ".memory"

// maxMemoryDeliveryBytes is the most one delivery writes. Mirrored from
// services/api's agentdom.MaxMemoryDeliveryBytes — the runner cannot import it
// (an internal package of another module path is out of reach), and the same
// convention the runner already follows for the attachment limits applies: keep
// the two in step, and fail safe by stopping rather than by overflowing.
const maxMemoryDeliveryBytes = 40 << 20

// memoryFileClient is the half of artifactclient.Client this package needs:
// the bytes of one memory file, fetched as the agent itself.
type memoryFileClient interface {
	Enabled() bool
	DownloadMemoryFile(ctx context.Context, agentID, memoryFileID uuid.UUID) ([]byte, error)
}

// MemoryFileSource is declared in executor.go beside AttachmentSource, where
// every collaborator Options names lives. *memoryFileStore (built by
// NewMemoryFileSource) is the production implementation.

// memoryFileStore is MemoryFileSource: metadata from a direct table read, bytes
// over the agent's own API key.
type memoryFileStore struct {
	repo   memoryFileLister
	client memoryFileClient
}

// memoryFileLister is the half of postgres.MemoryRepository this package needs.
type memoryFileLister interface {
	ListMemoryFiles(ctx context.Context, agentID uuid.UUID, projectID *uuid.UUID) ([]postgres.MemoryFile, error)
}

// NewMemoryFileSource wires the runner's own memory-file read to the HTTP route
// that hands back the bytes. Either half nil leaves the feature off rather than
// panicking on a deployment that never configured an API URL.
func NewMemoryFileSource(repo memoryFileLister, client memoryFileClient) MemoryFileSource {
	return &memoryFileStore{repo: repo, client: client}
}

func (s *memoryFileStore) Enabled() bool {
	return s != nil && s.repo != nil && s.client != nil && s.client.Enabled()
}

func (s *memoryFileStore) List(ctx context.Context, agentID uuid.UUID, projectID *uuid.UUID) ([]postgres.MemoryFile, error) {
	if !s.Enabled() {
		return nil, nil
	}
	return s.repo.ListMemoryFiles(ctx, agentID, projectID)
}

func (s *memoryFileStore) Bytes(ctx context.Context, agentID, memoryFileID uuid.UUID) ([]byte, error) {
	if !s.Enabled() {
		return nil, errors.New("executor: memory files are not configured")
	}
	return s.client.DownloadMemoryFile(ctx, agentID, memoryFileID)
}

// memoryRelManifest is the manifest's tar-relative name — the same file name
// attachments use, in a different directory.
func memoryRelManifest() string { return memoryDirName + "/" + deliveryManifestName }

// memoryFileOnDisk is one memory file the runner knows sits in the target, with
// the name it was written under. The name is part of the value rather than
// recomputed at render time so the prompt section can never quote a path that
// differs from the one on disk.
type memoryFileOnDisk struct {
	postgres.MemoryFile
	// Name is the sanitized file name inside memoryDirName.
	Name string
}

// planMemoryFileDelivery decides what still has to be written, mirroring
// planAttachmentDelivery. It returns the tar entries for the files missing from
// `already`, the full id list the new manifest must carry, and the files that
// are on disk once this is over — already-there ones included.
//
// `budget` is the aggregate ceiling. A file that would push the batch past it is
// skipped and left out of the manifest, so the next attempt tries again rather
// than the delivery silently settling into a half-written set that no later turn
// will ever finish.
func planMemoryFileDelivery(already map[string]bool, used map[string]bool, files []postgres.MemoryFile, budget int64) (entries []fileEntry, ids []string, present []memoryFileOnDisk, spent int64) {
	ids = make([]string, 0, len(already)+len(files))
	for id := range already {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, f := range files {
		id := f.ID.String()
		if already[id] {
			present = append(present, memoryFileOnDisk{MemoryFile: f, Name: sanitizeAttachmentName(f.FileName, f.ID)})
			continue
		}
		if len(f.Data) == 0 {
			// Either the download failed or the file is genuinely empty. Not
			// recorded as delivered, for the reason attachments.go gives: the
			// next attempt should retry rather than believe a file is there.
			continue
		}
		if spent+int64(len(f.Data)) > budget {
			// Past the ceiling: the rest keep their metadata for the prompt's
			// manifest and are retried on a later delivery.
			present = append(present, memoryFileOnDisk{MemoryFile: f})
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
			RelPath: memoryDirName + "/" + name,
			Content: string(f.Data),
			Mode:    defaultFileMode,
		})
		spent += int64(len(f.Data))
		already[id] = true
		ids = append(ids, id)
		present = append(present, memoryFileOnDisk{MemoryFile: f, Name: name})
	}
	return entries, ids, present, spent
}

// memoryScope turns a trigger's project into the scope a memory read uses:
// uuid.Nil means the global (project-less) scope, which the repository matches
// with IS NULL rather than "any project", so one project's memories never
// surface in another.
func memoryScope(trigger agent.Trigger) *uuid.UUID {
	if trigger.ProjectID == uuid.Nil {
		return nil
	}
	id := trigger.ProjectID
	return &id
}

// deliverMemoryFiles brings the agent's memory files into t and returns the ones
// on disk afterwards, in the order the table listed them.
//
// Nothing here is fatal for the turn. A memory file is background material: an
// agent that cannot open one still has the manifest naming it and the MCP tool
// that fetches the original, so losing a write to a container that refused it is
// a far cheaper failure than failing the turn. Failures are logged and shrink the
// returned list.
func (e *Executor) deliverMemoryFiles(ctx context.Context, t attachmentsTarget, cfg agent.Config, trigger agent.Trigger) []memoryFileOnDisk {
	src := e.opts.MemoryFiles
	if src == nil || !src.Enabled() || t.ref == "" || t.workdir == "" {
		return nil
	}
	files, err := src.List(ctx, cfg.ID, memoryScope(trigger))
	if err != nil {
		e.log.Warn("executor: could not read the agent's memory files", "agent_id", cfg.ID, "error", err)
		return nil
	}
	if len(files) == 0 {
		return nil
	}
	already := e.readDelivered(ctx, t)
	// Bytes are asked for per file, only where the target doesn't already have
	// that id: this is what keeps a long-lived sandbox from re-reading the whole
	// pile on every turn.
	for i := range files {
		if already[files[i].ID.String()] || files[i].Size == 0 {
			continue
		}
		data, err := src.Bytes(ctx, cfg.ID, files[i].ID)
		if err != nil {
			e.log.Warn("executor: a memory file could not be read",
				"agent_id", cfg.ID, "memory_file_id", files[i].ID, "error", err)
			continue
		}
		files[i].Data = data
	}
	return e.writeMemoryFiles(ctx, t, files, already)
}

// writeMemoryFiles archives `files` into t and records them in its manifest,
// skipping the ones `already` says the target already holds. Returns the files
// now on disk, whether they were written here or were already there.
func (e *Executor) writeMemoryFiles(ctx context.Context, t attachmentsTarget, files []postgres.MemoryFile, already map[string]bool) []memoryFileOnDisk {
	if len(files) == 0 || t.ref == "" || t.workdir == "" {
		return nil
	}
	if already == nil {
		already = e.readDelivered(ctx, t)
	}
	entries, ids, present, _ := planMemoryFileDelivery(already, map[string]bool{}, files, maxMemoryDeliveryBytes)
	if len(entries) == 0 {
		// Everything is already on disk. Rewriting the manifest would be a
		// container round-trip for no change.
		return present
	}
	body, err := json.Marshal(deliveredManifest{Delivered: ids})
	if err != nil {
		e.log.Warn("executor: could not encode the memory files manifest", "error", err)
		return present
	}
	all := append(append([]fileEntry{}, entries...), fileEntry{
		RelPath: memoryRelManifest(),
		Content: string(body),
		Mode:    defaultFileMode,
	})
	buf, err := buildFileTar(all, nil)
	if err != nil || buf == nil {
		e.log.Warn("executor: could not build the memory files archive", "error", err)
		return present
	}
	if t.environment {
		if err := e.sandboxMgr.CopyToEnvironment(ctx, t.ref, t.workdir, buf); err != nil {
			e.log.Warn("executor: could not write memory files to the environment", "error", err)
			return present
		}
		return present
	}
	if err := e.sandboxMgr.CopyToContainer(ctx, t.ref, t.workdir, buf); err != nil {
		e.log.Warn("executor: could not write memory files to the sandbox", "error", err)
		return present
	}
	return present
}

// memoryFilesSection is the prompt block naming the files the agent's memories
// hold. It states every one of them, not only the ones this turn wrote: the
// point is that the agent knows its templates and reference material are there,
// and a file it was shown on an earlier turn is just as available now.
//
// An extract_status other than "ready" is stated rather than hidden, for the
// reason attachedFilesSection gives: a scanned document the runner could not
// read is something the agent needs to know before it decides to open it.
func memoryFilesSection(files []memoryFileOnDisk) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Memory files\n\n")
	b.WriteString("These files belong to your own memory — a template, a logo, a reference document you were taught " +
		"to keep. Those already on disk are in `" + memoryDirName + "/` of this working directory; open them with " +
		"your own tools rather than recreating them from scratch.\n\n")
	for _, f := range files {
		if f.Name == "" {
			// Past the delivery ceiling, or its bytes could not be read: named so
			// the agent knows it exists, without promising a path.
			fmt.Fprintf(&b, "- %s — %s, %s, not delivered to this workspace", f.FileName, humanBytes(f.Size), f.ContentType)
			if note := extractStatusNote(f.ExtractStatus); note != "" {
				b.WriteString(", " + note)
			}
			b.WriteString("\n")
			continue
		}
		fmt.Fprintf(&b, "- `%s/%s` — %s, %s", memoryDirName, f.Name, humanBytes(f.Size), f.ContentType)
		if note := extractStatusNote(f.ExtractStatus); note != "" {
			b.WriteString(", " + note)
		}
		b.WriteString("\n")
	}
	return b.String()
}
