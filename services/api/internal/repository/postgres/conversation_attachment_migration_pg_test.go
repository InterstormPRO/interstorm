package postgres

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/InterstormPRO/interstorm/services/api/migrations"
)

// Migration 000119 lands on installations that already carry conversations and
// their attachments, so it has to survive being replayed (the runner records by
// filename, but a hand-applied or half-committed database must not wedge), keep
// its CHECK bounds, and give the one existing workspace_settings row the limits
// the admin form expects to read back.

// uploadMigration reads the shipped SQL so the test exercises the file rather
// than a copy of it.
func uploadMigration(t *testing.T) string {
	t.Helper()
	sqlBytes, err := fs.ReadFile(migrations.FS, "000119_conversation_upload_attachments.sql")
	if err != nil {
		t.Fatalf("read upload migration: %v", err)
	}
	return string(sqlBytes)
}

// conversationFixture creates the smallest row set an attachment needs: a
// project's agent, that agent's conversation, and an account to author rows.
type conversationFixture struct {
	conversation uuid.UUID
	uploader     uuid.UUID
}

func newConversationFixture(t *testing.T, db *sqlx.DB) conversationFixture {
	t.Helper()
	fx := newIAMFx(t, db)
	project := fx.project()
	agent := fx.agent(&project, false)
	uploader := fx.user(false)
	member := fx.member(project, uploader, false)

	conv := uuid.New()
	pgExec(t, db, `INSERT INTO agent_conversations (id, agent_id, project_id, trigger_type, triggered_by_member_id)
		VALUES ($1, $2, $3, 'chat_message', $4)`, conv, agent, project, member)
	return conversationFixture{conversation: conv, uploader: uploader}
}

// fileRow inserts a files record under a unique storage key.
func fileRow(t *testing.T, db *sqlx.DB, owner uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	pgExec(t, db, `INSERT INTO files (id, storage_key, bucket, file_name, uploaded_by)
		VALUES ($1, $2, 'attachments', $3, $4)`, id, "conversations/x/"+id.String()+".txt", "notes.txt", owner)
	return id
}

func TestUploadMigrationIsReRunnable(t *testing.T) {
	db := newIAMPGTestDB(t)
	migration := uploadMigration(t)

	// newIAMPGTestDB already applied it once through the runner. The structural
	// inventory of the touched tables is what a half-committed or hand-applied
	// database must not grow: a stacked CHECK, a duplicate index, a column whose
	// type changed on the second ALTER.
	before := schemaSnapshot(t, db)
	for i := range 2 {
		if _, err := db.ExecContext(t.Context(), migration); err != nil {
			t.Fatalf("re-run %d: %v", i+1, err)
		}
	}
	if after := schemaSnapshot(t, db); before != after {
		t.Fatalf("re-running the migration changed the schema:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// The settings columns and the extract columns are the whole surface 000119
	// adds; the ordering index it deliberately does NOT add is checked separately.
	var columns int
	if err := db.QueryRowContext(t.Context(), `
		SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'conversation_attachments' AND column_name = ANY($1)`,
		[]string{"extract_text", "extract_status"}).Scan(&columns); err != nil {
		t.Fatalf("count extract columns: %v", err)
	}
	if columns != 2 {
		t.Fatalf("conversation_attachments has %d of the new columns, want 2", columns)
	}
}

// schemaSnapshot renders the columns, CHECK constraints and indexes of the
// tables 000119 touches into one comparable string.
func schemaSnapshot(t *testing.T, db *sqlx.DB) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `
		SELECT 'column', table_name, column_name, data_type || coalesce('|' || character_maximum_length::text, '')
		FROM information_schema.columns
		WHERE table_name IN ('conversation_attachments', 'workspace_settings', 'agents')
		UNION ALL
		SELECT 'check', tc.relname, c.conname, pg_get_constraintdef(c.oid)
		FROM pg_constraint c JOIN pg_class tc ON tc.oid = c.conrelid
		WHERE c.contype = 'c' AND tc.relname IN ('conversation_attachments', 'workspace_settings', 'agents')
		UNION ALL
		SELECT 'index', tc.relname, ic.relname, pg_get_indexdef(i.indexrelid)
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		JOIN pg_class tc ON tc.oid = i.indrelid
		WHERE tc.relname IN ('conversation_attachments', 'workspace_settings', 'agents')
		ORDER BY 1, 2, 3`)
	if err != nil {
		t.Fatalf("read schema snapshot: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var kind, table, name, detail string
		if err := rows.Scan(&kind, &table, &name, &detail); err != nil {
			t.Fatalf("scan schema snapshot: %v", err)
		}
		fmt.Fprintf(&b, "%s %s.%s = %s\n", kind, table, name, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate schema snapshot: %v", err)
	}
	return b.String()
}

// The repository lists every enum-shaped column in its INSERT explicitly, so a
// status must be storable by name; an out-of-range value is what a typo in that
// list would produce, and the database has to refuse it.
func TestUploadMigrationExtractStatusColumn(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newConversationFixture(t, db)

	for _, status := range []string{"none", "ready", "failed", "skipped", "too_large"} {
		file := fileRow(t, db, fx.uploader)
		if _, err := db.ExecContext(t.Context(), `
			INSERT INTO conversation_attachments (id, conversation_id, file_id, created_by, extract_status, extract_text)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			uuid.New(), fx.conversation, file, fx.uploader, status, "text of "+status); err != nil {
			t.Fatalf("explicit INSERT with extract_status=%q: %v", status, err)
		}
	}

	// A row written by code that knows nothing about the column (the agent's own
	// artifact upload) still lands, with the "nothing was attempted" default.
	file := fileRow(t, db, fx.uploader)
	attachment := uuid.New()
	pgExec(t, db, `INSERT INTO conversation_attachments (id, conversation_id, file_id, created_by)
		VALUES ($1, $2, $3, $4)`, attachment, fx.conversation, file, fx.uploader)
	var gotStatus, gotText string
	if err := db.QueryRowContext(t.Context(),
		`SELECT extract_status, COALESCE(extract_text, '') FROM conversation_attachments WHERE id = $1`, attachment,
	).Scan(&gotStatus, &gotText); err != nil {
		t.Fatalf("read the default status: %v", err)
	}
	if gotStatus != "none" || gotText != "" {
		t.Fatalf("default row = (%q, %q), want (none, empty)", gotStatus, gotText)
	}

	// A status outside the five is a programming mistake, and it must not be
	// silently stored — the runner maps unknown values to "no text".
	bad := fileRow(t, db, fx.uploader)
	_, err := db.ExecContext(t.Context(), `
		INSERT INTO conversation_attachments (id, conversation_id, file_id, created_by, extract_status)
		VALUES ($1, $2, $3, $4, 'in_progress')`, uuid.New(), fx.conversation, bad, fx.uploader)
	if err == nil {
		t.Fatal("an unknown extract_status was accepted")
	}
	if !strings.Contains(err.Error(), "conversation_attachments_extract_status_check") {
		t.Fatalf("err = %v, want the CHECK violation", err)
	}
}

// The settings columns backfill the row that already exists on every
// installation, because the admin card reads them before anyone has saved it.
func TestUploadMigrationSettingsDefaults(t *testing.T) {
	db := newIAMPGTestDB(t)

	var blocked string
	var maxFile, maxTurn int64
	var perTurn int
	if err := db.QueryRowContext(t.Context(), `
		SELECT attachment_blocked_extensions, attachment_max_file_bytes, attachment_max_files_per_turn, attachment_max_turn_bytes
		FROM workspace_settings WHERE id`).Scan(&blocked, &maxFile, &perTurn, &maxTurn); err != nil {
		t.Fatalf("read the attachment limits: %v", err)
	}
	if maxFile != 10*1024*1024 || perTurn != 10 || maxTurn != 40*1024*1024 {
		t.Fatalf("limits = (%d, %d, %d), want the migration defaults", maxFile, perTurn, maxTurn)
	}
	// The shipped blacklist is what the UI shows as "blocked", so it must be in
	// the row rather than only in Go.
	for _, ext := range []string{"exe", "zip", "js", "iso"} {
		if !strings.Contains(","+blocked+",", ","+ext+",") {
			t.Fatalf("default blacklist %q lacks %q", blocked, ext)
		}
	}

	// The direct path ships on with its own 50 MiB ceiling: stage 2 has to work
	// without an admin first finding a switch, and a deployment whose storage
	// cannot serve presigned PUTs is the one place the switch is for.
	var presignedEnabled bool
	var presignedMax int64
	if err := db.QueryRowContext(t.Context(), `
		SELECT attachment_presigned_enabled, attachment_presigned_max_file_bytes
		FROM workspace_settings WHERE id`).Scan(&presignedEnabled, &presignedMax); err != nil {
		t.Fatalf("read the direct-upload limits: %v", err)
	}
	if !presignedEnabled || presignedMax != 50*1024*1024 {
		t.Fatalf("direct defaults = (%v, %d), want on and 50 MiB", presignedEnabled, presignedMax)
	}

	// The bounds are the ones the handler validates against; the database is the
	// last line if a future caller skips that check.
	cases := []struct {
		column string
		value  string
		ok     bool
	}{
		{column: "attachment_max_file_bytes", value: "1024", ok: true},
		{column: "attachment_max_file_bytes", value: "268435456", ok: true},
		{column: "attachment_max_file_bytes", value: "512", ok: false},
		{column: "attachment_max_file_bytes", value: "268435457", ok: false},
		{column: "attachment_max_files_per_turn", value: "1", ok: true},
		{column: "attachment_max_files_per_turn", value: "101", ok: false},
		{column: "attachment_max_turn_bytes", value: "1048576", ok: true},
		{column: "attachment_max_turn_bytes", value: "1073741824", ok: true},
		{column: "attachment_max_turn_bytes", value: "1024", ok: false},
		// Below one part the number is meaningless, above 50 MiB the file is not a
		// dialog input.
		{column: "attachment_presigned_max_file_bytes", value: "1048576", ok: true},
		{column: "attachment_presigned_max_file_bytes", value: "52428800", ok: true},
		{column: "attachment_presigned_max_file_bytes", value: "1048575", ok: false},
		{column: "attachment_presigned_max_file_bytes", value: "52428801", ok: false},
	}
	for _, tc := range cases {
		_, err := db.ExecContext(t.Context(),
			"UPDATE workspace_settings SET "+tc.column+" = "+tc.value)
		if tc.ok && err != nil {
			t.Errorf("%s = %s rejected: %v", tc.column, tc.value, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s = %s accepted, want it outside the configured bounds", tc.column, tc.value)
		}
	}
}

// An agent that has never been edited must not start shipping pictures to a
// text-only model, so the column defaults to false rather than null.
func TestUploadMigrationAgentsVisionDefault(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	project := fx.project()
	agent := fx.agent(&project, false)

	var vision bool
	if err := db.QueryRowContext(t.Context(), `SELECT vision_enabled FROM agents WHERE id = $1`, agent).Scan(&vision); err != nil {
		t.Fatalf("read vision_enabled: %v", err)
	}
	if vision {
		t.Fatal("vision_enabled must default to false for an existing agent")
	}
	// NOT NULL: a repository that lists the column and passes no value is a bug
	// the database has to catch.
	_, err := db.ExecContext(t.Context(), `UPDATE agents SET vision_enabled = NULL WHERE id = $1`, agent)
	if err == nil {
		t.Fatal("vision_enabled accepted NULL, want NOT NULL")
	}
	var notNull string
	if err := db.QueryRowContext(t.Context(), `
		SELECT is_nullable FROM information_schema.columns
		WHERE table_name = 'agents' AND column_name = 'vision_enabled'`).Scan(&notNull); err != nil {
		t.Fatalf("read nullability: %v", err)
	}
	if notNull != "NO" {
		t.Fatalf("is_nullable = %q, want NO", notNull)
	}
}

// The delivery listing orders a conversation's attachments by created_at, so the
// ordering has to be served by an index. 000101 already put one on exactly
// (conversation_id, created_at, id); this test pins that down, which is what
// lets 000119 skip adding a second index over the same columns.
func TestUploadConversationAttachmentOrderingIndex(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newConversationFixture(t, db)

	// Three files, distinct created_at, oldest marked first in the extract status
	// so the read below can show it preserved the order.
	statuses := []string{"ready", "skipped", "failed"}
	for i, status := range statuses {
		file := fileRow(t, db, fx.uploader)
		pgExec(t, db, `INSERT INTO conversation_attachments (id, conversation_id, file_id, created_by, created_at, extract_status)
			VALUES ($1, $2, $3, $4, NOW() - make_interval(mins => $5), $6)`,
			uuid.New(), fx.conversation, file, fx.uploader, len(statuses)-i, status)
	}

	var got []string
	rows, err := db.QueryContext(t.Context(), `
		SELECT ca.extract_status FROM conversation_attachments ca
		WHERE ca.conversation_id = $1 ORDER BY ca.created_at ASC, ca.id ASC`, fx.conversation)
	if err != nil {
		t.Fatalf("ordered read: %v", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var status string
		if err := rows.Scan(&status); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, status)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate ordered read: %v", err)
	}
	if strings.Join(got, ",") != strings.Join(statuses, ",") {
		t.Fatalf("ordered read = %v, want oldest first %v", got, statuses)
	}

	// Exactly one index covers the ordering prefix, and it is the one from 000101.
	var names []string
	indexRows, err := db.QueryContext(t.Context(), `
		SELECT ic.relname || ' ' || pg_get_indexdef(i.indexrelid)
		FROM pg_index i
		JOIN pg_class ic ON ic.oid = i.indexrelid
		WHERE i.indrelid = 'conversation_attachments'::regclass`)
	if err != nil {
		t.Fatalf("read indexes: %v", err)
	}
	defer func() { _ = indexRows.Close() }()
	for indexRows.Next() {
		var def string
		if err := indexRows.Scan(&def); err != nil {
			t.Fatalf("scan index: %v", err)
		}
		if strings.Contains(def, "created_at") {
			names = append(names, def)
		}
	}
	if err := indexRows.Err(); err != nil {
		t.Fatalf("iterate indexes: %v", err)
	}
	if len(names) != 1 {
		t.Fatalf("indexes over created_at = %v, want exactly the one from 000101", names)
	}
	if !strings.Contains(names[0], "idx_conversation_attachments_conversation_id") {
		t.Fatalf("the ordering index is %q, want idx_conversation_attachments_conversation_id", names[0])
	}
	// The column order is what makes the ORDER BY indexable: conversation_id
	// first (equality), then the two sort keys.
	if i, j := strings.Index(names[0], "conversation_id"), strings.Index(names[0], "created_at"); i < 0 || j < 0 || i > j {
		t.Fatalf("ordering index %q does not lead with (conversation_id, created_at)", names[0])
	}
}

// newIAMPGTestDB skips when INTERSTORM_TEST_PG_DSN is unset, so the tests above are
// inert in a database-less run. This one always checks the thing that would
// otherwise hide a mistyped filename: that the migration is embedded at all.
func TestUploadMigrationFileExists(t *testing.T) {
	if _, err := fs.ReadFile(migrations.FS, "000119_conversation_upload_attachments.sql"); err != nil {
		t.Fatalf("the embedded migration is unreadable: %v", err)
	}
}
