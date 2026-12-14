package executor

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/agent"
	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/sandbox"
)

// The delivery path is the one place a name from the user's disk becomes a path
// on a real filesystem, so most of these cases are about what must NOT survive:
// a separator, a traversal, an option-looking leading dash.

var (
	idA = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	idB = uuid.MustParse("22222222-2222-4222-8222-222222222222")
)

func TestSanitizeAttachmentName(t *testing.T) {
	cases := []struct {
		fileName string
		id       uuid.UUID
		want     string
	}{
		{"report.pdf", idA, "report.pdf-11111111"},
		// A name is never a path: only its last element survives.
		{"../../etc/passwd", idA, "passwd-11111111"},
		{`C:\Users\me\notes.txt`, idA, "notes.txt-11111111"},
		{"..", idA, "file-11111111"},
		{"/", idA, "file-11111111"},
		{"   ", idA, "file-11111111"},
		// Characters a shell, a tar or a Windows path would read specially.
		{"My Report (2).docx", idB, "My Report _2_.docx-22222222"},
		{"dangerous $name.sh", idA, "dangerous _name.sh-11111111"},
		// A glob is not a name: only the character that survives Base is left.
		{"rm -rf /*", idA, "_-11111111"},
		{".hidden", idA, "hidden-11111111"},
		{"trailing...", idA, "trailing-11111111"},
		// A leading dash would reach the agent's shell as an option, so it goes.
		{"--force.txt", idA, "force.txt-11111111"},
		// A non-Latin name keeps its letters: "отчёт" must not arrive as "_____".
		{"отчёт.txt", idA, "отчёт.txt-11111111"},
		{"报告 3月.docx", idB, "报告 3月.docx-22222222"},
		// Anything outside letters, digits and the four safe punctuation marks
		// still collapses — an emoji is not a filename the agent can act on.
		{"photo\U0001F600.png", idB, "photo_.png-22222222"},
	}
	for _, tc := range cases {
		if got := sanitizeAttachmentName(tc.fileName, tc.id); got != tc.want {
			t.Errorf("sanitizeAttachmentName(%q) = %q, want %q", tc.fileName, got, tc.want)
		}
	}

	// A long upload is cut with its extension intact, and the whole name stays
	// bounded however long the stem was.
	long := strings.Repeat("a", 400) + ".txt"
	got := sanitizeAttachmentName(long, idA)
	if len(got) > 120+len("-11111111") {
		t.Errorf("sanitized name is %d chars, past the bound: %q", len(got), got)
	}
	if !strings.HasSuffix(got, ".txt-11111111") {
		t.Errorf("sanitized name lost its extension: %q", got)
	}
	for _, r := range got {
		if strings.ContainsRune("/\\$`\"'*?<>|;", r) {
			t.Fatalf("sanitized name still carries %q: %q", r, got)
		}
	}

	// The bound counts characters, not bytes: cutting a Cyrillic name on a byte
	// offset would leave half of a rune and a name nothing can open.
	longCyrillic := strings.Repeat("отчёт", 60) + ".txt"
	cut := sanitizeAttachmentName(longCyrillic, idA)
	if !utf8.ValidString(cut) {
		t.Errorf("sanitized name is not valid UTF-8: %q", cut)
	}
	if n := utf8.RuneCountInString(cut); n > 120+len("-11111111") {
		t.Errorf("sanitized name is %d runes, past the bound: %q", n, cut)
	}
	if !strings.HasSuffix(cut, ".txt-11111111") {
		t.Errorf("sanitized long non-Latin name lost its extension: %q", cut)
	}
}

func TestPlanAttachmentDelivery(t *testing.T) {
	newFile := agent.AttachedFile{ID: idA, FileName: "a.txt", Data: []byte("aaa")}
	known := agent.AttachedFile{ID: idB, FileName: "b.txt", Data: []byte("bbb")}

	// A sandbox that survived the last turn keeps its files: only the new one is
	// written, and the manifest must still name the old one or the next turn
	// would upload it again.
	already := map[string]bool{idB.String(): true}
	entries, ids, present := planAttachmentDelivery(already, map[string]bool{},
		[]agent.AttachedFile{known, newFile})
	if len(entries) != 1 || entries[0].RelPath != ".attachments/a.txt-11111111" {
		t.Fatalf("entries = %+v, want only the new file", entries)
	}
	want := []string{idB.String(), idA.String()} // kept first, then this batch
	if ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if len(present) != 2 {
		t.Errorf("present = %v, want both files reported on disk", present)
	}
}

func TestPlanAttachmentDeliverySkipsEmptyAndRepeats(t *testing.T) {
	// No bytes: nothing was written, so nothing may be claimed as delivered —
	// the next turn has to retry rather than trust a file that isn't there.
	already := map[string]bool{}
	entries, ids, present := planAttachmentDelivery(already, map[string]bool{},
		[]agent.AttachedFile{{ID: idA, FileName: "empty.txt"}})
	if len(entries) != 0 || len(ids) != 0 || len(present) != 0 {
		t.Fatalf("empty file was treated as delivered: %v %v %v", entries, ids, present)
	}
	if already[idA.String()] {
		t.Error("an undelivered file must not enter the manifest")
	}

	// The same id twice in one trigger writes one file, not two entries that
	// would collide on the path.
	again := agent.AttachedFile{ID: idA, FileName: "x.txt", Data: []byte("x")}
	entries, ids, present = planAttachmentDelivery(map[string]bool{}, map[string]bool{},
		[]agent.AttachedFile{again, again})
	if len(entries) != 1 || len(ids) != 1 || len(present) != 2 {
		t.Fatalf("duplicate id: entries=%d ids=%d present=%d", len(entries), len(ids), len(present))
	}
}

// readTarNames returns the archive's entries in order, so a test can assert the
// directory precedes the files it holds (buildFileTar's contract).
func readTar(t *testing.T, buf *bytes.Buffer) map[string]string {
	t.Helper()
	tr := tar.NewReader(buf)
	out := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read tar entry %s: %v", hdr.Name, err)
		}
		out[hdr.Name] = string(body)
	}
}

func TestBuildAttachmentsTarCarriesTheManifestItDescribes(t *testing.T) {
	entries := []fileEntry{{
		RelPath: ".attachments/a.txt-11111111",
		Content: "hello",
		Mode:    defaultFileMode,
	}}
	buf, err := buildAttachmentsTar(entries, []string{idA.String()})
	if err != nil {
		t.Fatalf("buildAttachmentsTar: %v", err)
	}
	if buf == nil {
		t.Fatal("nil tar for a non-empty batch")
	}
	files := readTar(t, buf)
	if files[".attachments/a.txt-11111111"] != "hello" {
		t.Errorf("file entry missing: %v", files)
	}
	body, ok := files[".attachments/interstorm-delivered.json"]
	if !ok {
		t.Fatalf("manifest missing from the tar: %v", files)
	}
	// The same decode readDelivered does after a runner restart.
	var manifest deliveredManifest
	if err := json.Unmarshal([]byte(body), &manifest); err != nil {
		t.Fatalf("manifest is not what readDelivered can parse: %v", err)
	}
	if len(manifest.Delivered) != 1 || manifest.Delivered[0] != idA.String() {
		t.Errorf("manifest = %+v", manifest)
	}
	if files[".attachments/"+deliveryManifestName] == "" {
		t.Error("the manifest must be reachable by name, not only by path")
	}
}

func TestBuildAttachmentsTarEmptyBatch(t *testing.T) {
	buf, err := buildAttachmentsTar(nil, nil)
	if err != nil || buf != nil {
		t.Fatalf("empty batch: buf=%v err=%v, want nil and no error", buf, err)
	}
}

func TestAttachedFilesSectionNamesTheDeliveredPath(t *testing.T) {
	if got := attachedFilesSection(nil); got != "" {
		t.Fatalf("no files must render no section, got %q", got)
	}
	files := []agent.AttachedFile{
		{ID: idA, FileName: "../../etc/passwd.txt", ContentType: "text/plain", Size: 512, ExtractStatus: agent.ExtractStatusReady},
		{ID: idB, FileName: "scan.pdf", ContentType: "application/pdf", Size: 2048, ExtractStatus: agent.ExtractStatusFailed},
	}
	section := attachedFilesSection(files)

	// The line has to point at the name that was actually written, which is the
	// sanitized one — not at whatever the user's file was called.
	for _, f := range files {
		want := "- `.attachments/" + sanitizeAttachmentName(f.FileName, f.ID) + "`"
		if !strings.Contains(section, want) {
			t.Errorf("section lacks %q:\n%s", want, section)
		}
	}
	if !strings.Contains(section, "512 B") || !strings.Contains(section, "2.0 KiB") {
		t.Errorf("sizes missing from the section:\n%s", section)
	}
	if !strings.Contains(section, "no text could be extracted from it") {
		t.Error("a failed extraction must be stated to the agent")
	}
	if strings.Contains(section, "../") || strings.Contains(section, "etc/") {
		t.Errorf("section leaked a path rather than a name:\n%s", section)
	}
	if !strings.HasPrefix(section, "## Attached files") {
		t.Errorf("section must start with its heading, got %q", section[:20])
	}
}

func TestArtifactFindScriptSkipsTheDeliveryDir(t *testing.T) {
	// The manifest inside `.attachments/` is deliberately dot-free, so the
	// blanket `! -name '.*'` rule would not hide it: the exclude list must.
	script := artifactFindScript(sandboxWorkdir, time.Unix(1700000000, 0), turnArtifactLimits)
	if !strings.Contains(script, "! -path './.attachments/*'") {
		t.Fatalf("artifact collection would return delivered uploads:\n%s", script)
	}
}

func TestArtifactFindScriptUsesTheTurnsOwnDirectory(t *testing.T) {
	// A conversation attached to a static environment works in the folder's
	// checkout, not in sandboxWorkdir. Collecting from a constant is what made
	// every file such a turn produced invisible.
	const dir = "/home/interstorm/workspace/project"
	script := artifactFindScript(dir, time.Unix(1700000000, 0), turnArtifactLimits)
	if !strings.Contains(script, "cd '"+dir+"'") {
		t.Fatalf("collection would search the wrong directory:\n%s", script)
	}
	// Newest first, so a workspace an earlier turn filled cannot crowd this
	// turn's file out of the candidate window the listing is capped to.
	if !strings.Contains(script, "-printf '%T@\\t%s\\t%p\\n'") || !strings.Contains(script, "| sort -rn | head -n ") {
		t.Fatalf("candidates are not ordered by freshness:\n%s", script)
	}
	// The per-file cap is applied in Go, not by find: a file too big to attach
	// has to come back as a named candidate for the reader to be told about it.
	if strings.Contains(script, " -size -") {
		t.Fatalf("an oversized file would be filtered out of the listing silently:\n%s", script)
	}
}

func TestResumedAttachmentTargetFallsBackToTheEnvironment(t *testing.T) {
	// A provider_cli conversation resumes its client only: the container belongs
	// to an environment this process doesn't own, so the handle is nil. This is
	// the branch that made every file such a turn produced invisible to artifact
	// collection, so it has to be testable without a database behind the
	// executor.
	const workdir = "/home/interstorm/workspace/project"
	got, ok := resumedAttachmentTargetFor(nil, "env-backend-ref", workdir)
	if !ok {
		t.Fatal("an environment-backed turn must resolve a target even with no handle")
	}
	if !got.environment || got.ref != "env-backend-ref" || got.workdir != workdir {
		t.Fatalf("target = %+v, want the environment's backend ref and its own workdir", got)
	}

	// A sandbox this turn owns is described by the handle alone; the environment
	// fields must not leak into it.
	got, ok = resumedAttachmentTargetFor(&sandbox.Handle{ContainerID: "abc123"}, "", "")
	if !ok {
		t.Fatal("a live sandbox handle is a target")
	}
	if got.environment || got.ref != "abc123" || got.workdir != sandboxWorkdir {
		t.Fatalf("target = %+v, want the container in sandboxWorkdir", got)
	}

	// With neither, there is no filesystem to collect from — a fast chat turn.
	if _, ok := resumedAttachmentTargetFor(nil, "", workdir); ok {
		t.Error("no backend ref means no target")
	}
	if _, ok := resumedAttachmentTargetFor(nil, "env-backend-ref", ""); ok {
		t.Error("an environment without a workdir means no target")
	}
}

func TestHumanBytes(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{2048, "2.0 KiB"},
		{10 * 1024 * 1024, "10.0 MiB"},
	}
	for _, tc := range cases {
		if got := humanBytes(tc.in); got != tc.want {
			t.Errorf("humanBytes(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestExtractStatusNotes(t *testing.T) {
	// "none" and "ready" say nothing the line doesn't already say.
	if got := extractStatusNote(agent.ExtractStatusNone) + extractStatusNote(agent.ExtractStatusReady); got != "" {
		t.Errorf("quiet statuses produced %q", got)
	}
	if extractStatusNote(agent.ExtractStatusTooLarge) == "" ||
		extractStatusNote(agent.ExtractStatusSkipped) == "" {
		t.Error("every unusable status needs its own sentence")
	}
}
