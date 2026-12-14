package worker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	automationdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/automation"
	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// fakeDriveRunner records the run input the block assembled and answers with a
// prepared run, so the test sees the mapping rather than the folder itself.
type fakeDriveRunner struct {
	calls int
	got   *drivedom.FolderRunInput
	run   *drivedom.FolderRun
	err   error
}

func (f *fakeDriveRunner) RunFolder(_ context.Context, in drivedom.FolderRunInput) (*drivedom.FolderRun, error) {
	f.calls++
	copied := in
	f.got = &copied
	if f.err != nil {
		return nil, f.err
	}
	return f.run, nil
}

func driveNode(t *testing.T) *automationdom.Node {
	t.Helper()
	return &automationdom.Node{
		ID:   uuid.New(),
		Kind: automationdom.KindAction,
		Type: string(automationdom.ActionDriveFolderFiles),
	}
}

func TestApplyDriveFolder_MapsConfigIntoTheRun(t *testing.T) {
	projectID, taskID, connectionID, runID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	runner := &fakeDriveRunner{run: &drivedom.FolderRun{}}
	c := &AutomationConsumer{drive: runner, log: discardLogger()}
	node := driveNode(t)

	cfg := &automationdom.DriveAction{
		Access: automationdom.DriveAccess{
			Mode:         "connection",
			ConnectionID: &connectionID,
			PublicKey:    "  https://disk.yandex.ru/d/abc  ",
		},
		Path:       "Inbox",
		Recursive:  true,
		Extensions: []string{"pdf"},
		Backfill:   true,
		Portion:    5,
		MaxFileMB:  20,
	}
	applied, err := c.applyDriveFolder(context.Background(), projectID,
		node, &taskdom.Task{ID: taskID}, cfg, "Daily intake", runID)
	if err != nil {
		t.Fatal(err)
	}
	if applied {
		t.Fatal("a run that attached nothing must not report itself as applied")
	}
	if runner.calls != 1 || runner.got == nil {
		t.Fatalf("runner called %d times", runner.calls)
	}
	in := runner.got
	if in.NodeID != node.ID || in.ProjectID != projectID || in.TaskID != taskID || in.RunID != runID {
		t.Fatalf("input ids = %+v", in)
	}
	if in.Spec.Access.Mode != drivedom.AccessConnection || in.Spec.Access.ConnectionID == nil ||
		*in.Spec.Access.ConnectionID != connectionID {
		t.Fatalf("access = %+v", in.Spec.Access)
	}
	if in.Spec.Access.PublicKey != "https://disk.yandex.ru/d/abc" {
		t.Fatalf("public key = %q, want it trimmed", in.Spec.Access.PublicKey)
	}
	if in.Spec.Path != "Inbox" || !in.Spec.Recursive || !in.Backfill || in.Portion != 5 {
		t.Fatalf("spec = %+v", in.Spec)
	}
	if len(in.Spec.Extensions) != 1 || in.Spec.Extensions[0] != "pdf" {
		t.Fatalf("extensions = %v", in.Spec.Extensions)
	}
	if in.Spec.MaxBytes != 20<<20 {
		t.Fatalf("max bytes = %d, want 20 MB", in.Spec.MaxBytes)
	}
}

func TestApplyDriveFolder_RecordsWhatItAttached(t *testing.T) {
	runner := &fakeDriveRunner{run: &drivedom.FolderRun{
		Listed: 3,
		Attached: []drivedom.AttachedFile{
			{FileName: "a.pdf"},
			{FileName: "b.pdf"},
		},
	}}
	rec := &fakeActivityRec{}
	c := &AutomationConsumer{drive: runner, activityRec: rec, log: discardLogger()}

	applied, err := c.applyDriveFolder(context.Background(), uuid.New(),
		driveNode(t), &taskdom.Task{ID: uuid.New()}, &automationdom.DriveAction{}, "Intake", uuid.Nil)
	if err != nil || !applied {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	if len(rec.recorded) != 1 {
		t.Fatalf("activity entries = %d, want 1", len(rec.recorded))
	}
	var content map[string]any
	if err := json.Unmarshal(rec.recorded[0].Content, &content); err != nil {
		t.Fatal(err)
	}
	if content["drive_attached"] != float64(2) || content["drive_listed"] != float64(3) {
		t.Fatalf("content = %v", content)
	}
	files, _ := content["drive_files"].([]any)
	if len(files) != 2 {
		t.Fatalf("drive_files = %v", content["drive_files"])
	}
}

func TestApplyDriveFolder_PausedNodeFailsTheStep(t *testing.T) {
	runner := &fakeDriveRunner{run: &drivedom.FolderRun{Paused: true, PauseReason: "доступ отозван"}}
	c := &AutomationConsumer{drive: runner, log: discardLogger()}

	_, err := c.applyDriveFolder(context.Background(), uuid.New(),
		driveNode(t), &taskdom.Task{ID: uuid.New()}, &automationdom.DriveAction{}, "Intake", uuid.Nil)
	if err == nil || !strings.Contains(err.Error(), "доступ отозван") {
		t.Fatalf("err = %v, want the pause reason", err)
	}
}

func TestApplyDriveFolder_NothingNewContinuesTheWalk(t *testing.T) {
	runner := &fakeDriveRunner{run: &drivedom.FolderRun{Listed: 4}}
	c := &AutomationConsumer{drive: runner, log: discardLogger()}

	applied, err := c.applyDriveFolder(context.Background(), uuid.New(),
		driveNode(t), &taskdom.Task{ID: uuid.New()}, &automationdom.DriveAction{}, "Intake", uuid.Nil)
	if err != nil || applied {
		t.Fatalf("applied=%v err=%v, want a quiet skip", applied, err)
	}
}

func TestApplyDriveFolder_FailuresFailTheStep(t *testing.T) {
	runner := &fakeDriveRunner{run: &drivedom.FolderRun{
		Failed: 1,
		Errors: []string{"a.pdf: timeout"},
	}}
	c := &AutomationConsumer{drive: runner, log: discardLogger()}

	_, err := c.applyDriveFolder(context.Background(), uuid.New(),
		driveNode(t), &taskdom.Task{ID: uuid.New()}, &automationdom.DriveAction{}, "Intake", uuid.Nil)
	if err == nil || !strings.Contains(err.Error(), "a.pdf: timeout") {
		t.Fatalf("err = %v, want the per-file message", err)
	}
}

func TestApplyDriveFolder_RunnerErrorIsWrapped(t *testing.T) {
	runner := &fakeDriveRunner{err: errors.New("boom")}
	c := &AutomationConsumer{drive: runner, log: discardLogger()}

	_, err := c.applyDriveFolder(context.Background(), uuid.New(),
		driveNode(t), &taskdom.Task{ID: uuid.New()}, &automationdom.DriveAction{}, "Intake", uuid.Nil)
	if err == nil || !strings.Contains(err.Error(), "drive_folder_files") {
		t.Fatalf("err = %v, want it to name the block", err)
	}
}

func TestDriveFileNames_CapsTheActivityFeed(t *testing.T) {
	files := make([]drivedom.AttachedFile, 0, 25)
	for i := 0; i < 25; i++ {
		files = append(files, drivedom.AttachedFile{FileName: "f.pdf"})
	}
	names := driveFileNames(files)
	if len(names) != 21 {
		t.Fatalf("names = %d, want 20 files plus a tail note", len(names))
	}
	if !strings.Contains(names[20], "5") {
		t.Fatalf("tail note = %q, want the omitted count", names[20])
	}
}
