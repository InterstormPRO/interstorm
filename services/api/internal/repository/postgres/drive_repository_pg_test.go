package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
)

// driveNode inserts the minimum a drive ledger row hangs off: a project, an
// automation and an action node. 000115 cascades every drive row from it.
func driveNode(t *testing.T, db *sqlx.DB, project uuid.UUID) uuid.UUID {
	t.Helper()
	automation := uuid.New()
	pgExec(t, db, `INSERT INTO automations (id, project_id, name) VALUES ($1, $2, 'drive')`, automation, project)
	node := uuid.New()
	pgExec(t, db, `INSERT INTO automation_nodes (id, automation_id, kind, type)
		VALUES ($1, $2, 'action', 'drive_folder_files')`, node, automation)
	return node
}

// driveAttachment inserts a task attachment, which is what MarkProcessed points
// the ledger row at.
func driveAttachment(t *testing.T, db *sqlx.DB, project uuid.UUID) uuid.UUID {
	t.Helper()
	task, file, att := uuid.New(), uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1, $2, 1, 'a')`, task, project)
	pgExec(t, db, `INSERT INTO files (id, storage_key, bucket, file_name, upload_status)
		VALUES ($1, $2, 'b', 'f.txt', 'uploaded')`, file, "k-"+file.String())
	pgExec(t, db, `INSERT INTO task_attachments (id, task_id, file_id) VALUES ($1, $2, $3)`, att, task, file)
	return att
}

func driveSecret(value string) *string { return &value }

// TestDriveRepository_ConnectorsAndAccounts covers the two credential tables:
// the per-scope case-insensitive name indexes 000115 creates, the "nil secret
// keeps the stored one" update, the ownership filter on member accounts and the
// cascade from accounts.
func TestDriveRepository_ConnectorsAndAccounts(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewDriveRepository(db)
	ctx := t.Context()
	project := fx.project()
	other := fx.project()
	user := fx.user(false)
	otherUser := fx.user(false)

	workspace, err := repo.CreateConnection(ctx, drivedom.Write{
		Provider: drivedom.ProviderYandexDisk, Name: "Inbox",
		CredentialKind: drivedom.CredentialToken, CredentialSecret: driveSecret("tok"),
		Status: drivedom.StatusActive,
	}, &user)
	if err != nil {
		t.Fatalf("create workspace connector: %v", err)
	}
	if !workspace.HasCredential || workspace.ProjectID != nil {
		t.Fatalf("created connector = %+v, want a credential and no project", workspace)
	}

	// The partial unique index is case-insensitive per scope.
	if _, err := repo.CreateConnection(ctx, drivedom.Write{
		Provider: drivedom.ProviderYandexDisk, Name: "inbox",
		CredentialKind: drivedom.CredentialOAuth, Status: drivedom.StatusActive,
	}, nil); !errors.Is(err, drivedom.ErrNameTaken) {
		t.Fatalf("duplicate workspace name: got %v, want ErrNameTaken", err)
	}
	// The same name in a project scope is a different connector.
	scoped, err := repo.CreateConnection(ctx, drivedom.Write{
		ProjectID: &project, Provider: drivedom.ProviderYandexDisk, Name: "inbox",
		CredentialKind: drivedom.CredentialToken, CredentialSecret: driveSecret("tok"),
		Status: drivedom.StatusActive,
	}, &user)
	if err != nil {
		t.Fatalf("create project connector: %v", err)
	}
	// And two projects may each own one.
	if _, err := repo.CreateConnection(ctx, drivedom.Write{
		ProjectID: &other, Provider: drivedom.ProviderYandexDisk, Name: "Inbox",
		CredentialKind: drivedom.CredentialToken, Status: drivedom.StatusActive,
	}, nil); err != nil {
		t.Fatalf("create connector in another project: %v", err)
	}

	if list, err := repo.ListConnections(ctx); err != nil || len(list) != 1 || list[0].ID != workspace.ID {
		t.Fatalf("workspace connectors = %v, %v; want only %s", list, err, workspace.ID)
	}
	if list, err := repo.ListConnectionsForProject(ctx, project); err != nil || len(list) != 2 {
		t.Fatalf("project connectors = %d, %v; want 2", len(list), err)
	}

	// An update without a secret keeps the stored one.
	renamed := "Renamed"
	updated, err := repo.UpdateConnection(ctx, scoped.ID, drivedom.Write{
		Name: renamed, CredentialKind: drivedom.CredentialToken, Status: drivedom.StatusRevoked,
	})
	if err != nil {
		t.Fatalf("update connector: %v", err)
	}
	if updated.Name != renamed || updated.Status != drivedom.StatusRevoked || !updated.HasCredential {
		t.Fatalf("updated connector = %+v, want the new name, revoked, secret kept", updated)
	}
	if err := repo.DeleteConnection(ctx, scoped.ID); err != nil {
		t.Fatalf("delete connector: %v", err)
	}
	if err := repo.DeleteConnection(ctx, scoped.ID); !errors.Is(err, drivedom.ErrNotFound) {
		t.Fatalf("delete connector twice: got %v, want ErrNotFound", err)
	}

	// Member accounts are per-user, case-insensitively.
	if _, err := repo.CreateUserAccount(ctx, drivedom.AccountWrite{
		UserID: user, Provider: drivedom.ProviderYandexDisk, Name: "My disk",
		CredentialKind: drivedom.CredentialOAuth, Status: drivedom.StatusActive,
	}); err != nil {
		t.Fatalf("create account: %v", err)
	}
	if _, err := repo.CreateUserAccount(ctx, drivedom.AccountWrite{
		UserID: user, Provider: drivedom.ProviderYandexDisk, Name: "my DISK",
		CredentialKind: drivedom.CredentialOAuth, Status: drivedom.StatusActive,
	}); !errors.Is(err, drivedom.ErrNameTaken) {
		t.Fatalf("duplicate account name: got %v, want ErrNameTaken", err)
	}
	if _, err := repo.CreateUserAccount(ctx, drivedom.AccountWrite{
		UserID: otherUser, Provider: drivedom.ProviderYandexDisk, Name: "My disk",
		CredentialKind: drivedom.CredentialOAuth, Status: drivedom.StatusActive,
	}); err != nil {
		t.Fatalf("create account for another user: %v", err)
	}
	if list, err := repo.ListUserAccounts(ctx, user); err != nil || len(list) != 1 {
		t.Fatalf("accounts of %s = %d, %v; want 1", user, len(list), err)
	}

	// An account row dies with its owner; the workspace connector does not die
	// with its creator (created_by is SET NULL).
	pgExec(t, db, `DELETE FROM accounts WHERE id = $1`, user)
	if list, err := repo.ListUserAccounts(ctx, user); err != nil || len(list) != 0 {
		t.Fatalf("accounts after deleting the owner = %d, %v; want 0", len(list), err)
	}
	if conn, err := repo.GetConnection(ctx, workspace.ID); err != nil || conn.CreatedBy != nil {
		t.Fatalf("connector after deleting its creator = %+v, %v; want created_by NULL", conn, err)
	}
}

// TestDriveRepository_LedgerWalk walks one node's ledger through the states the
// worker produces, which is the SQL 000115 has to support: the ON CONFLICT
// target of InsertFiles, the claim, the attempt budget, the release of an
// abandoned run, the statistics and the pause upserts.
func TestDriveRepository_LedgerWalk(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewDriveRepository(db)
	ctx := t.Context()
	project := fx.project()
	node := driveNode(t, db, project)

	// ledgerID returns the row for one provider file, so the test never depends
	// on the arbitrary order ClaimFiles hands rows out in.
	ledgerID := func(providerFileID, checksum string) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.GetContext(ctx, &id,
			`SELECT id FROM automation_drive_files WHERE node_id = $1 AND provider_file_id = $2 AND checksum = $3`,
			node, providerFileID, checksum); err != nil {
			t.Fatalf("ledger row of %s/%s: %v", providerFileID, checksum, err)
		}
		return id
	}

	files := []drivedom.NewFile{
		{ProviderFileID: "disk:/a.pdf", ProviderPath: "disk:/", FileName: "a.pdf", Checksum: "m1", SizeBytes: 10},
		{ProviderFileID: "disk:/b.pdf", ProviderPath: "disk:/", FileName: "b.pdf", Checksum: "m2", SizeBytes: 20},
		{ProviderFileID: "disk:/c.pdf", ProviderPath: "disk:/", FileName: "c.pdf", Checksum: "m3", SizeBytes: 30},
	}
	inserted, err := repo.InsertFiles(ctx, node, project, drivedom.FileQueued, files)
	if err != nil {
		t.Fatalf("insert files: %v", err)
	}
	if inserted != 3 {
		t.Fatalf("inserted = %d, want 3", inserted)
	}
	// A second walk of the same folder inserts nothing.
	if inserted, err := repo.InsertFiles(ctx, node, project, drivedom.FileQueued, files); err != nil || inserted != 0 {
		t.Fatalf("re-insert = %d, %v; want 0", inserted, err)
	}
	// The same path with a new checksum is a changed file: a new row.
	changed := []drivedom.NewFile{files[0]}
	changed[0].Checksum = "m1b"
	if inserted, err := repo.InsertFiles(ctx, node, project, drivedom.FileQueued, changed); err != nil || inserted != 1 {
		t.Fatalf("changed file insert = %d, %v; want 1", inserted, err)
	}
	if n, err := repo.CountFiles(ctx, node, drivedom.FileQueued); err != nil || n != 4 {
		t.Fatalf("queued = %d, %v; want 4", n, err)
	}

	// Two runs take two rows each; nothing is handed out twice.
	runOne, runTwo := uuid.New(), uuid.New()
	first, err := repo.ClaimFiles(ctx, node, runOne, 2, drivedom.MaxAttempts)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(first) != 2 {
		t.Fatalf("first claim = %d rows, want 2", len(first))
	}
	for _, file := range first {
		if file.Status != drivedom.FileRunning || file.RunID == nil || *file.RunID != runOne {
			t.Fatalf("claimed file = %+v, want running under %s", file, runOne)
		}
	}
	if second, err := repo.ClaimFiles(ctx, node, runTwo, 2, drivedom.MaxAttempts); err != nil || len(second) != 2 {
		t.Fatalf("second claim = %d rows, %v; want 2", len(second), err)
	}
	if third, err := repo.ClaimFiles(ctx, node, uuid.New(), 2, drivedom.MaxAttempts); err != nil || len(third) != 0 {
		t.Fatalf("claim of a fully claimed node = %d rows, %v; want 0", len(third), err)
	}

	// An abandoned run hands its rows back.
	if err := repo.ReleaseRun(ctx, runTwo, "worker restarted"); err != nil {
		t.Fatalf("release run: %v", err)
	}
	if n, err := repo.CountFiles(ctx, node, drivedom.FileRunning); err != nil || n != 2 {
		t.Fatalf("running after the release = %d, %v; want 2", n, err)
	}

	// One file is attached, one spends its attempt budget.
	attachment := driveAttachment(t, db, project)
	if err := repo.MarkProcessed(ctx, ledgerID("disk:/a.pdf", "m1"), attachment); err != nil {
		t.Fatalf("mark processed: %v", err)
	}
	b := ledgerID("disk:/b.pdf", "m2")
	for attempt := 1; attempt <= drivedom.MaxAttempts; attempt++ {
		status, err := repo.MarkFailed(ctx, b, "boom", drivedom.MaxAttempts)
		if err != nil {
			t.Fatalf("mark failed, attempt %d: %v", attempt, err)
		}
		want := drivedom.FileQueued
		if attempt == drivedom.MaxAttempts {
			want = drivedom.FileFailed
		}
		if status != want {
			t.Fatalf("mark failed, attempt %d = %q, want %q", attempt, status, want)
		}
	}
	// Everything the first run still held is abandoned too, so the ledger is
	// back to "two queued rows and one processed" before the next claim.
	if err := repo.ReleaseRun(ctx, runOne, "worker restarted"); err != nil {
		t.Fatalf("release the first run: %v", err)
	}
	if n, err := repo.CountFiles(ctx, node, drivedom.FileRunning); err != nil || n != 0 {
		t.Fatalf("running after both releases = %d, %v; want 0", n, err)
	}

	// A spent row is not handed out again: only the two queued rows are.
	runFour := uuid.New()
	again, err := repo.ClaimFiles(ctx, node, runFour, drivedom.MaxPortion, drivedom.MaxAttempts)
	if err != nil {
		t.Fatalf("claim after the budget: %v", err)
	}
	if len(again) != 2 {
		t.Fatalf("claim after the budget = %d rows, want the 2 queued ones", len(again))
	}
	for _, file := range again {
		if file.ID == b {
			t.Fatal("a failed row with a spent budget was claimed")
		}
	}
	if err := repo.ReleaseRun(ctx, runFour, "worker restarted"); err != nil {
		t.Fatalf("release the fourth run: %v", err)
	}
	if n, err := repo.RetryFailed(ctx, node); err != nil || n != 1 {
		t.Fatalf("retry failed = %d, %v; want 1", n, err)
	}

	// The files the provider no longer lists are parked, with the reason; the
	// one it still has stays queued.
	if n, err := repo.MarkMissingSkipped(ctx, node, []string{"disk:/a.pdf"}, "gone from the folder"); err != nil || n != 2 {
		t.Fatalf("mark missing = %d, %v; want the 2 rows that are not kept", n, err)
	}
	stats, err := repo.Stats(ctx, node)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	want := drivedom.Stats{Queued: 1, Processed: 1, Failed: 0, Skipped: 2}
	if *stats != want {
		t.Fatalf("stats = %+v, want %+v", *stats, want)
	}
	if err := repo.MarkSkipped(ctx, ledgerID("disk:/a.pdf", "m1b"), "too large"); err != nil {
		t.Fatalf("mark skipped: %v", err)
	}
	if stats, err = repo.Stats(ctx, node); err != nil || stats.Skipped != 3 {
		t.Fatalf("skipped after MarkSkipped = %+v, %v; want 3", stats, err)
	}

	// The pause state: absent means "never ran", and both upserts work on it.
	state, err := repo.GetState(ctx, node)
	if err != nil || state.Paused() || state.ConsecutiveFailures != 0 {
		t.Fatalf("initial state = %+v, %v; want an empty state", state, err)
	}
	polled := time.Now().UTC().Truncate(time.Second)
	if err := repo.TouchPoll(ctx, node, polled); err != nil {
		t.Fatalf("touch poll: %v", err)
	}
	if err := repo.PauseNode(ctx, node, "backlog above the limit"); err != nil {
		t.Fatalf("pause: %v", err)
	}
	state, err = repo.GetState(ctx, node)
	if err != nil || !state.Paused() || state.LastPollAt == nil || state.ConsecutiveFailures != 1 {
		t.Fatalf("paused state = %+v, %v; want paused with the poll kept", state, err)
	}
	if err := repo.PauseNode(ctx, node, "backlog above the limit"); err != nil {
		t.Fatalf("pause twice: %v", err)
	}
	if state, err = repo.GetState(ctx, node); err != nil || state.ConsecutiveFailures != 2 {
		t.Fatalf("failures after the second pause = %+v, %v; want 2", state, err)
	}
	if err := repo.ClearPause(ctx, node); err != nil {
		t.Fatalf("clear pause: %v", err)
	}
	if state, err = repo.GetState(ctx, node); err != nil || state.Paused() || state.PausedAt != nil || state.ConsecutiveFailures != 0 {
		t.Fatalf("resumed state = %+v, %v; want resumed", state, err)
	}

	// Detaching the file from the task must not make the block attach it again,
	// and deleting the node takes the ledger and the state with it.
	pgExec(t, db, `DELETE FROM task_attachments WHERE id = $1`, attachment)
	var attachmentID *string
	if err := db.GetContext(ctx, &attachmentID,
		`SELECT task_attachment_id::text FROM automation_drive_files WHERE status = 'processed'`); err != nil {
		t.Fatalf("read the processed row: %v", err)
	}
	if attachmentID != nil {
		t.Fatalf("task_attachment_id after detaching = %v, want NULL", *attachmentID)
	}
	pgExec(t, db, `DELETE FROM automation_nodes WHERE id = $1`, node)
	for _, table := range []string{"automation_drive_files", "automation_drive_states"} {
		var left int
		if err := db.GetContext(ctx, &left, `SELECT count(*) FROM `+table+` WHERE node_id = $1`, node); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if left != 0 {
			t.Fatalf("%s after deleting the node = %d, want 0", table, left)
		}
	}
}
