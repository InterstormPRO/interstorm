package drivesvc

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	drv "github.com/InterstormPRO/interstorm/services/api/internal/platform/drive"
)

func entry(path, name string) drv.Item {
	return drv.Item{Path: path, Name: name, Checksum: "md5-" + name, Size: 12}
}

// The first run on a folder with history records what is there and attaches
// nothing: switching a block on must not fire a run per old file.
func TestRunFolder_FirstRunRecordsWithoutBackfill(t *testing.T) {
	svc, store, provider, attacher := setup()
	nodeID := uuid.New()
	provider.folders[""] = []drv.Item{
		entry("disk:/inbox/a.pdf", "a.pdf"),
		entry("disk:/inbox/b.pdf", "b.pdf"),
	}
	provider.downloads["disk:/inbox/a.pdf"] = []byte("a")

	run, err := svc.RunFolder(context.Background(), publicInput(nodeID))
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Attached) != 0 || len(attacher.attached) != 0 {
		t.Fatalf("the first run attached %v, want nothing", attacher.attached)
	}
	if store.insertStatus != drivedom.FileSkipped {
		t.Fatalf("insert status = %s, want skipped", store.insertStatus)
	}
	if run.Skipped != 2 || run.Listed != 2 {
		t.Fatalf("run = %+v, want 2 listed and 2 skipped", run)
	}
	if store.touched != 1 {
		t.Fatalf("touch poll calls = %d, want 1", store.touched)
	}
}

// With backfill the same first run queues and attaches the files.
func TestRunFolder_BackfillAttachesOnFirstRun(t *testing.T) {
	svc, _, provider, attacher := setup()
	nodeID := uuid.New()
	provider.folders[""] = []drv.Item{entry("disk:/inbox/a.pdf", "a.pdf")}
	provider.downloads["disk:/inbox/a.pdf"] = []byte("a")

	in := publicInput(nodeID)
	in.Backfill = true
	run, err := svc.RunFolder(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(attacher.attached) != 1 || len(run.Attached) != 1 {
		t.Fatalf("attached = %v, run attached = %v, want the one file", attacher.attached, run.Attached)
	}
	if run.NewlyQueued != 1 {
		t.Fatalf("newly queued = %d, want 1", run.NewlyQueued)
	}
}

// A file the provider cannot hand over is counted, parked with a reason and
// does not stop the run: the next file still gets its chance.
func TestRunFolder_TooLargeFileIsSkipped(t *testing.T) {
	svc, store, provider, _ := setup()
	nodeID := uuid.New()
	provider.folders[""] = []drv.Item{entry("disk:/inbox/big.zip", "big.zip")}
	provider.downloads["disk:/inbox/big.zip"] = []byte("0123456789")

	in := publicInput(nodeID)
	in.Backfill = true
	in.Spec.MaxBytes = 5
	run, err := svc.RunFolder(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if run.Skipped != 1 || run.Failed != 0 {
		t.Fatalf("run = %+v, want the oversized file skipped", run)
	}
	if _, ok := store.skippedWith[store.files[0].ID]; !ok {
		t.Fatal("the file was not parked with a reason")
	}
}

// A per-file download failure is a failed attempt, not a pause.
func TestRunFolder_DownloadFailureIsCounted(t *testing.T) {
	svc, _, provider, _ := setup()
	nodeID := uuid.New()
	provider.folders[""] = []drv.Item{entry("disk:/inbox/a.pdf", "a.pdf")}
	provider.downloadErr = errors.New("connection reset")

	in := publicInput(nodeID)
	in.Backfill = true
	run, err := svc.RunFolder(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if run.Failed != 1 || len(run.Errors) != 1 {
		t.Fatalf("run = %+v, want one failed file with its message", run)
	}
}

// A revoked credential pauses the node instead of failing every file once per
// tick.
func TestRunFolder_RevokedAccessPausesNode(t *testing.T) {
	svc, store, provider, _ := setup()
	nodeID := uuid.New()
	provider.listErr = fmt.Errorf("%w: token expired", drv.ErrAccessRevoked)

	run, err := svc.RunFolder(context.Background(), publicInput(nodeID))
	keepErr(t, err, drivedom.ErrAccessRevoked)
	if !run.Paused || run.PauseReason == "" {
		t.Fatalf("run = %+v, want a pause with a reason", run)
	}
	if store.pausedWith == "" || store.state.PausedReason == "" {
		t.Fatalf("the node was not paused: %+v", store.state)
	}
}

// An already paused node refuses the run before touching the provider.
func TestRunFolder_PausedNodeDoesNotRead(t *testing.T) {
	svc, store, provider, _ := setup()
	store.state.PausedReason = "доступ к облаку отозван"
	provider.folders[""] = []drv.Item{entry("disk:/a.pdf", "a.pdf")}

	run, err := svc.RunFolder(context.Background(), publicInput(uuid.New()))
	keepErr(t, err, drivedom.ErrNodePaused)
	if !run.Paused {
		t.Fatalf("run = %+v, want paused", run)
	}
	if len(provider.listCalls) != 0 {
		t.Fatalf("the provider was listed %v, want no calls", provider.listCalls)
	}
}

// A queue above the cap pauses the node rather than growing forever.
func TestRunFolder_QueueCapPausesNode(t *testing.T) {
	svc, store, provider, _ := setup()
	nodeID := uuid.New()
	// One processed file makes this not the first run.
	store.files = append(store.files, &drivedom.LedgerFile{
		ID: uuid.New(), NodeID: nodeID, ProviderFileID: "disk:/old.pdf", FileName: "old.pdf",
		Status: drivedom.FileProcessed, FirstSeenAt: time.Now(),
	})
	items := make([]drv.Item, 0, drivedom.MaxQueue+1)
	for i := 0; i <= drivedom.MaxQueue; i++ {
		name := fmt.Sprintf("f%03d.pdf", i)
		items = append(items, entry("disk:/"+name, name))
	}
	provider.folders[""] = items

	run, err := svc.RunFolder(context.Background(), publicInput(nodeID))
	if err != nil {
		t.Fatal(err)
	}
	if !run.Paused || run.PauseReason == "" {
		t.Fatalf("run = %+v, want a pause for the queue cap", run)
	}
	if store.pausedWith == "" {
		t.Fatal("the node was not paused")
	}
}

// A portion bounds one run; what is left stays queued rather than claimed.
func TestRunFolder_PortionBoundsOneRun(t *testing.T) {
	svc, store, provider, attacher := setup()
	nodeID := uuid.New()
	for i := 0; i < 3; i++ {
		name := fmt.Sprintf("f%d.pdf", i)
		provider.folders[""] = append(provider.folders[""], entry("disk:/"+name, name))
		provider.downloads["disk:/"+name] = []byte(name)
	}

	in := publicInput(nodeID)
	in.Backfill = true
	in.Portion = 2
	run, err := svc.RunFolder(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(attacher.attached) != 2 || len(run.Attached) != 2 {
		t.Fatalf("attached = %v, want the portion (2)", attacher.attached)
	}
	queued, err := store.CountFiles(context.Background(), nodeID, drivedom.FileQueued)
	if err != nil {
		t.Fatal(err)
	}
	if queued != 1 {
		t.Fatalf("queued = %d, want the remaining file", queued)
	}
}

// The extension filter keeps the walk to the node's file types and counts what
// it dropped.
func TestWalk_ExtensionFilter(t *testing.T) {
	svc, _, provider, _ := setup()
	provider.folders[""] = []drv.Item{
		entry("disk:/a.pdf", "a.pdf"),
		entry("disk:/b.txt", "b.txt"),
		entry("disk:/c.PDF", "c.PDF"),
	}
	spec := publicSpec()
	spec.Extensions = []string{".PDF "}

	files, filtered, err := svc.walk(context.Background(), drv.Source{PublicKey: spec.Access.PublicKey}, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || filtered != 1 {
		t.Fatalf("files = %d, filtered = %d, want 2 and 1", len(files), filtered)
	}
}

// Recursion walks subfolders; without it the walk stays in the named folder.
func TestWalk_Recursive(t *testing.T) {
	svc, _, provider, _ := setup()
	provider.folders[""] = []drv.Item{
		entry("disk:/a.pdf", "a.pdf"),
		{Path: "disk:/sub", Name: "sub", IsDir: true},
	}
	provider.folders["disk:/sub"] = []drv.Item{entry("disk:/sub/b.pdf", "b.pdf")}

	flat, _, err := svc.walk(context.Background(), drv.Source{}, publicSpec())
	if err != nil {
		t.Fatal(err)
	}
	if len(flat) != 1 {
		t.Fatalf("flat walk = %d files, want 1", len(flat))
	}

	spec := publicSpec()
	spec.Recursive = true
	recursive, _, err := svc.walk(context.Background(), drv.Source{}, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(recursive) != 2 {
		t.Fatalf("recursive walk = %d files, want 2", len(recursive))
	}
}
