package executor

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/agent-runner/internal/repository/postgres"
)

func memoryFile(name string, size int) postgres.MemoryFile {
	return postgres.MemoryFile{
		ID:            uuid.New(),
		MemoryID:      uuid.New(),
		FileName:      name,
		ContentType:   "application/octet-stream",
		Size:          int64(size),
		ExtractStatus: "none",
		Data:          []byte(strings.Repeat("x", size)),
	}
}

func TestPlanMemoryFileDeliverySkipsWhatIsAlreadyThere(t *testing.T) {
	first := memoryFile("template.pptx", 10)
	second := memoryFile("logo.png", 20)
	already := map[string]bool{first.ID.String(): true}

	entries, ids, present, spent := planMemoryFileDelivery(already, map[string]bool{}, []postgres.MemoryFile{first, second}, maxMemoryDeliveryBytes)

	if len(entries) != 1 {
		t.Fatalf("planned %d entries, want only the missing file", len(entries))
	}
	if entries[0].RelPath != memoryDirName+"/"+sanitizeAttachmentName(second.FileName, second.ID) {
		t.Errorf("entry path = %q, want it under %s/", entries[0].RelPath, memoryDirName)
	}
	if spent != 20 {
		t.Errorf("spent = %d, want the new file's 20 bytes only", spent)
	}
	// Both files are on disk afterwards, and both ids stay in the manifest: a
	// manifest that forgot the first would have the next turn rewrite it.
	if len(present) != 2 {
		t.Fatalf("present = %d files, want both", len(present))
	}
	if len(ids) != 2 {
		t.Fatalf("manifest carries %d ids, want both", len(ids))
	}
	for _, id := range ids {
		if !already[id] {
			t.Errorf("manifest id %s is not recorded as delivered", id)
		}
	}
}

func TestPlanMemoryFileDeliveryStopsAtTheVolumeCeiling(t *testing.T) {
	fits := memoryFile("a.bin", 30)
	tooBig := memoryFile("b.bin", 30)

	entries, ids, present, spent := planMemoryFileDelivery(
		map[string]bool{}, map[string]bool{},
		[]postgres.MemoryFile{fits, tooBig}, 40,
	)

	if len(entries) != 1 {
		t.Fatalf("planned %d entries, want only the one that fits", len(entries))
	}
	if spent != 30 {
		t.Errorf("spent = %d, want 30", spent)
	}
	// The file past the ceiling is named without a path, so the agent learns it
	// exists but is not pointed at a directory it is not in.
	var unnamed bool
	for _, f := range present {
		if f.ID == tooBig.ID && f.Name == "" {
			unnamed = true
		}
	}
	if !unnamed {
		t.Error("the file past the ceiling must be named without a path")
	}
	for _, id := range ids {
		if id == tooBig.ID.String() {
			t.Error("a file that was never written must not be recorded as delivered")
		}
	}
}

func TestPlanMemoryFileDeliverySkipsAnEmptyFile(t *testing.T) {
	// A download that failed comes back with no bytes. Recording it as delivered
	// would settle the delivery into a permanently missing file, and naming it
	// would point the agent at a path with nothing there — the same trade
	// planAttachmentDelivery makes.
	empty := memoryFile("broken.bin", 0)
	empty.Data = nil

	entries, ids, present, _ := planMemoryFileDelivery(map[string]bool{}, map[string]bool{}, []postgres.MemoryFile{empty}, maxMemoryDeliveryBytes)

	if len(entries) != 0 {
		t.Fatalf("planned %d entries for a file with no bytes", len(entries))
	}
	if len(ids) != 0 {
		t.Fatalf("manifest carries %d ids, want none", len(ids))
	}
	if len(present) != 0 {
		t.Fatalf("present = %d, want the file dropped rather than promised", len(present))
	}
}

func TestMemoryFilesSectionNamesEveryFile(t *testing.T) {
	onDisk := memoryFile("template.pptx", 2048)
	section := memoryFilesSection([]memoryFileOnDisk{
		{MemoryFile: onDisk, Name: sanitizeAttachmentName(onDisk.FileName, onDisk.ID)},
	})

	if !strings.HasPrefix(section, "## Memory files") {
		t.Fatalf("section must start with its heading, got %q", section[:20])
	}
	if !strings.Contains(section, memoryDirName+"/") {
		t.Errorf("section does not name the delivery directory:\n%s", section)
	}
	if !strings.Contains(section, "2.0 KiB") {
		t.Errorf("section does not carry a readable size:\n%s", section)
	}
	if strings.Contains(section, "../") {
		t.Errorf("section leaked a path rather than a name:\n%s", section)
	}
}

func TestMemoryFilesSectionStatesAnUnreadableFile(t *testing.T) {
	scanned := memoryFile("scan.pdf", 100)
	scanned.ExtractStatus = "failed"

	section := memoryFilesSection([]memoryFileOnDisk{
		{MemoryFile: scanned, Name: sanitizeAttachmentName(scanned.FileName, scanned.ID)},
	})
	if !strings.Contains(section, "no text could be extracted") {
		t.Errorf("a file whose text could not be read must say so:\n%s", section)
	}

	// One past the delivery ceiling: named, but with no path promised.
	undelivered := memoryFile("big.zip", 100)
	section = memoryFilesSection([]memoryFileOnDisk{{MemoryFile: undelivered}})
	if !strings.Contains(section, "not delivered to this workspace") {
		t.Errorf("an undelivered file must be stated as such:\n%s", section)
	}
	if strings.Contains(section, memoryDirName+"/big.zip") {
		t.Errorf("an undelivered file must not be pointed at a path:\n%s", section)
	}
}

func TestArtifactFindScriptSkipsTheMemoryDir(t *testing.T) {
	// The manifest inside `.memory/` is deliberately dot-free, so the blanket
	// `! -name '.*'` rule would not hide it: the exclude list must.
	script := artifactFindScript(sandboxWorkdir, time.Unix(1700000000, 0), turnArtifactLimits)
	if !strings.Contains(script, "! -path './.memory/*'") {
		t.Fatalf("artifact collection would return delivered memory files:\n%s", script)
	}
}
