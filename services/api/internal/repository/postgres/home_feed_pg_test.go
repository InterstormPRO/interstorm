package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	meetingdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/meeting"
	taskdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/task"
)

// feedMeeting seeds one named meeting at an explicit instant. Unlike seedMeeting,
// which exists for the transcription pipeline and always schedules "a minute ago",
// the home feed is entirely about scheduled_at and created_by, so both are inputs.
func feedMeeting(t *testing.T, db *sqlx.DB, projectID, createdBy uuid.UUID, name string, at time.Time,
	status meetingdom.MeetingStatus) *meetingdom.Meeting {
	t.Helper()
	m := &meetingdom.Meeting{
		ID: uuid.New(), ProjectID: projectID, Title: name,
		ScheduledAt: at, DurationMinutes: 45, CreatedBy: &createdBy,
		RoomName: "room-" + uuid.NewString(), Status: status,
		RecordingStatus:          meetingdom.RecordingIdle,
		TranscriptionStatus:      meetingdom.TranscriptionPending,
		ProtocolAttachmentStatus: meetingdom.AttachmentPending,
		ProtocolGenerationStatus: meetingdom.ProtocolGenerationNone,
		CreatedAt:                at.Add(-time.Hour), UpdatedAt: at,
	}
	if err := NewMeetingRepository(db).Create(context.Background(), m); err != nil {
		t.Fatalf("seed meeting %q: %v", name, err)
	}
	return m
}

func feedInvite(t *testing.T, repo *MeetingRepository, meetingID, memberID, organizer uuid.UUID, status meetingdom.InviteStatus) {
	t.Helper()
	if err := repo.CreateInvite(context.Background(), &meetingdom.MeetingInvite{
		ID: uuid.New(), MeetingID: meetingID, Kind: meetingdom.InviteMember, MemberID: &memberID,
		Status: status, CreatedBy: &organizer, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("seed %s invite: %v", status, err)
	}
}

func feedParticipant(t *testing.T, db *sqlx.DB, meetingID, accountID uuid.UUID) {
	t.Helper()
	pgExec(t, db, `INSERT INTO meeting_participants (meeting_id, account_id, display_name, role, joined_at)
		VALUES ($1, $2, 'attendee', 'participant', now())`, meetingID.String(), accountID.String())
}

func feedTask(t *testing.T, db *sqlx.DB, project uuid.UUID, number int, title string, start, due *string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title, start_date, due_date)
		VALUES ($1,$2,$3,$4,$5,$6)`, id, project, number, title, start, due)
	return id
}

// day renders a DATE parameter for the tasks fixtures; "" means the column stays
// NULL, which is how an unplanned task is stored.
func day(t *testing.T, ymd string) *string {
	t.Helper()
	if ymd == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", ymd); err != nil {
		t.Fatalf("bad fixture date %q: %v", ymd, err)
	}
	return &ymd
}

// titles renders either feed's rows in the order the repository returned them, so
// a failure prints what the calendar would actually draw.
func titles(items any) []string {
	out := []string{}
	switch v := items.(type) {
	case []*meetingdom.Meeting:
		for _, m := range v {
			out = append(out, m.Title)
		}
	case []*taskdom.Task:
		for _, tk := range v {
			out = append(out, tk.Title)
		}
	}
	return out
}

// TestMeetingListForAccountSignals pins the authorization predicate of the
// home-page feed: three independent signals make a meeting mine, and nothing else
// may leak in — not a revoked invite, not a membership that was removed, not a
// cancelled or soft-deleted meeting, not a neighbour day outside the window.
func TestMeetingListForAccountSignals(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	fx := newIAMFx(t, db)
	repo := NewMeetingRepository(db)
	project := fx.project()

	me := fx.user(false)
	stranger := fx.user(false)
	myMember := fx.member(project, me, false)
	formerMember := fx.member(project, me, true) // removed from the project

	from := time.Now().UTC().Truncate(time.Hour).Add(24 * time.Hour)
	to := from.Add(24 * time.Hour)
	hour := func(n int) time.Time { return from.Add(time.Duration(n) * time.Hour) }

	organized := feedMeeting(t, db, project, me, "organized", hour(0), meetingdom.MeetingScheduled)
	invited := feedMeeting(t, db, project, stranger, "invited", hour(2), meetingdom.MeetingLive)
	joined := feedMeeting(t, db, project, stranger, "participant-row", hour(4), meetingdom.MeetingEnded)
	revoked := feedMeeting(t, db, project, stranger, "revoked-invite", hour(6), meetingdom.MeetingScheduled)
	notMine := feedMeeting(t, db, project, stranger, "unrelated", hour(1), meetingdom.MeetingScheduled)
	cancelled := feedMeeting(t, db, project, me, "cancelled", hour(3), meetingdom.MeetingCancelled)
	deleted := feedMeeting(t, db, project, me, "deleted", hour(5), meetingdom.MeetingScheduled)
	former := feedMeeting(t, db, project, stranger, "former-member", hour(7), meetingdom.MeetingScheduled)
	yesterday := feedMeeting(t, db, project, me, "before-window", hour(-24), meetingdom.MeetingScheduled)
	tomorrow := feedMeeting(t, db, project, me, "on-to-boundary", hour(24), meetingdom.MeetingScheduled)

	feedInvite(t, repo, invited.ID, myMember, stranger, meetingdom.InviteAccepted)
	feedInvite(t, repo, revoked.ID, myMember, stranger, meetingdom.InviteRevoked)
	feedInvite(t, repo, former.ID, formerMember, stranger, meetingdom.InviteAccepted)
	feedParticipant(t, db, joined.ID, me)
	// The organizer also has a participant row: the feed must still yield one row
	// per meeting, not one per matching signal.
	feedParticipant(t, db, organized.ID, me)

	if err := repo.SoftDelete(ctx, project, deleted.ID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	// SoftDelete writes status='cancelled' together with deleted_at. Restoring a
	// visible status isolates the deleted_at clause: without it this row returns.
	pgExec(t, db, `UPDATE meetings SET status='ended' WHERE id=$1`, deleted.ID)

	got, err := repo.ListForAccount(ctx, me, from, to, 200, nil, nil)
	if err != nil {
		t.Fatalf("ListForAccount: %v", err)
	}
	want := []string{"organized", "invited", "participant-row"}
	if fmt.Sprint(titles(got)) != fmt.Sprint(want) {
		t.Fatalf("feed = %v, want exactly %v", titles(got), want)
	}
	for _, hidden := range []*meetingdom.Meeting{revoked, notMine, cancelled, deleted, former, yesterday, tomorrow} {
		for _, m := range got {
			if m.ID == hidden.ID {
				t.Fatalf("%q leaked into the feed", hidden.Title)
			}
		}
	}

	// An unrelated account gets its own rows and none of mine.
	theirs, err := repo.ListForAccount(ctx, stranger, from, to, 200, nil, nil)
	if err != nil {
		t.Fatalf("ListForAccount for the stranger: %v", err)
	}
	if fmt.Sprint(titles(theirs)) != fmt.Sprint([]string{"unrelated", "invited", "participant-row", "revoked-invite", "former-member"}) {
		t.Fatalf("stranger feed = %v", titles(theirs))
	}
}

// The feed pages forward through a window on a (scheduled_at, id) keyset and
// returns one probe row past the limit, which is how the handler sets has_more.
func TestMeetingListForAccountPagesWithTheKeysetCursor(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	fx := newIAMFx(t, db)
	repo := NewMeetingRepository(db)
	project := fx.project()
	me := fx.user(false)

	from := time.Now().UTC().Truncate(time.Hour).Add(48 * time.Hour)
	for i := 0; i < 5; i++ {
		feedMeeting(t, db, project, me, fmt.Sprintf("day2-%02d", i), from.Add(time.Duration(i)*time.Hour),
			meetingdom.MeetingScheduled)
	}
	to := from.Add(24 * time.Hour)

	first, err := repo.ListForAccount(ctx, me, from, to, 2, nil, nil)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if fmt.Sprint(titles(first)) != fmt.Sprint([]string{"day2-00", "day2-01", "day2-02"}) {
		t.Fatalf("first page = %v, want two rows plus the probe row", titles(first))
	}
	if !first[0].ScheduledAt.Before(first[1].ScheduledAt) {
		t.Fatalf("rows are not ascending: %v", titles(first))
	}

	rest, err := repo.ListForAccount(ctx, me, from, to, 50, &first[1].ScheduledAt, &first[1].ID)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if fmt.Sprint(titles(rest)) != fmt.Sprint([]string{"day2-02", "day2-03", "day2-04"}) {
		t.Fatalf("second page = %v, want the three remaining rows", titles(rest))
	}
}

// TestTaskListAssignedTasksWindowSpan pins the calendar read path: the window
// intersects the start→due span instead of testing the deadline alone, an undated
// task belongs to no window, and the order is due_date ascending NULLS LAST so the
// shared cursor can walk a month forward.
func TestTaskListAssignedTasksWindowSpan(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	fx := newIAMFx(t, db)
	repo := NewTaskRepository(db)
	project := fx.project()
	mine := fx.user(false)
	myMember := fx.member(project, mine, false)
	otherMember := fx.member(project, fx.user(false), false)

	const from, to = "2026-03-02", "2026-03-08"

	enclosing := feedTask(t, db, project, 1, "enclosing", day(t, "2026-02-20"), day(t, "2026-03-20"))
	firstDay := feedTask(t, db, project, 2, "due-first-day", nil, day(t, "2026-03-02"))
	lastDay := feedTask(t, db, project, 3, "start-last-day", day(t, "2026-03-08"), nil)
	past := feedTask(t, db, project, 4, "before-window", nil, day(t, "2026-03-01"))
	future := feedTask(t, db, project, 5, "after-window", day(t, "2026-03-09"), nil)
	undated := feedTask(t, db, project, 6, "undated", nil, nil)
	taken := feedTask(t, db, project, 7, "assigned-to-someone-else", nil, day(t, "2026-03-04"))
	deleted := feedTask(t, db, project, 8, "deleted", nil, day(t, "2026-03-05"))
	doneStatus := uuid.New()
	pgExec(t, db, `INSERT INTO task_statuses (id, project_id, name, category) VALUES ($1,$2,'Done','done')`, doneStatus, project)
	done := feedTask(t, db, project, 9, "already-done", nil, day(t, "2026-03-06"))
	pgExec(t, db, `UPDATE tasks SET status_id=$2 WHERE id=$1`, done, doneStatus)
	// Finished before the window opened: history, not something to chase.
	donePast := feedTask(t, db, project, 10, "done-before-window", nil, day(t, "2026-02-27"))
	pgExec(t, db, `UPDATE tasks SET status_id=$2 WHERE id=$1`, donePast, doneStatus)
	pgExec(t, db, `UPDATE tasks SET deleted_at=now() WHERE id=$1`, deleted)

	for _, pair := range []struct{ task, member uuid.UUID }{
		{enclosing, myMember}, {firstDay, myMember}, {lastDay, myMember},
		{past, myMember}, {future, myMember}, {undated, myMember}, {deleted, myMember},
		{taken, otherMember}, {done, myMember}, {donePast, myMember},
	} {
		pgExec(t, db, `INSERT INTO task_assignees (task_id, member_id) VALUES ($1,$2)`, pair.task, pair.member)
	}

	window := taskdom.AssignedWindow{From: from, To: to}

	got, hasMore, err := repo.ListAssignedTasksWindow(ctx, []uuid.UUID{myMember}, window, 50, nil)
	if err != nil {
		t.Fatalf("ListAssignedTasksWindow: %v", err)
	}
	if hasMore {
		t.Fatalf("hasMore with a page of 50 and three matches")
	}
	want := []string{"due-first-day", "enclosing", "start-last-day"}
	if fmt.Sprint(titles(got)) != fmt.Sprint(want) {
		t.Fatalf("window = %v, want %v (due_date ascending, open-ended deadline last)", titles(got), want)
	}

	// The handler paginates with the same opaque cursor the importance feed uses,
	// so the due_date keyset has to survive a round trip.
	page, hasMore, err := repo.ListAssignedTasksWindow(ctx, []uuid.UUID{myMember}, window, 2, nil)
	if err != nil || !hasMore || len(page) != 2 {
		t.Fatalf("first window page = %d rows/hasMore %v (%v), want 2 rows and more", len(page), hasMore, err)
	}
	cursor := taskdom.EncodeTaskCursor(page[1], taskdom.TaskSort{By: "due_date"})
	rest, hasMore, err := repo.ListAssignedTasksWindow(ctx, []uuid.UUID{myMember}, window, 50, &cursor)
	if err != nil || hasMore {
		t.Fatalf("second window page: hasMore %v, err %v", hasMore, err)
	}
	if fmt.Sprint(titles(rest)) != fmt.Sprint([]string{"start-last-day"}) {
		t.Fatalf("second window page = %v, want [start-last-day]", titles(rest))
	}

	// The calendar asks for two widenings of the same window: an expired deadline
	// has to reach a grid drawn for a later month, and a finished task has to come
	// back so it can be drawn as finished. A task completed before the window
	// opened is neither — it is not chased as overdue.
	wide := taskdom.AssignedWindow{From: from, To: to, IncludeOverdue: true, IncludeDone: true}
	widened, _, err := repo.ListAssignedTasksWindow(ctx, []uuid.UUID{myMember}, wide, 50, nil)
	if err != nil {
		t.Fatalf("ListAssignedTasksWindow overdue+done: %v", err)
	}
	wideWant := []string{"before-window", "due-first-day", "already-done", "enclosing", "start-last-day"}
	if fmt.Sprint(titles(widened)) != fmt.Sprint(wideWant) {
		t.Fatalf("widened window = %v, want %v", titles(widened), wideWant)
	}
	// The calendar colours a row by its status category, so the read has to carry
	// it without a per-project status lookup.
	categories := map[string]string{}
	for _, task := range widened {
		categories[task.Title] = task.StatusCategory
	}
	if categories["already-done"] != "done" {
		t.Fatalf("status category of already-done = %q, want done", categories["already-done"])
	}
	if categories["before-window"] != "" {
		t.Fatalf("status category of a task with no status = %q, want empty", categories["before-window"])
	}

	// The plain feed is untouched: it still returns the undated and out-of-window
	// tasks, which is what the list view and the "no date" bucket read.
	plain, _, err := repo.ListAssignedTasks(ctx, []uuid.UUID{myMember}, 50, nil)
	if err != nil {
		t.Fatalf("ListAssignedTasks: %v", err)
	}
	if len(plain) != 6 {
		t.Fatalf("plain feed = %d rows %v, want all six assigned open tasks", len(plain), titles(plain))
	}
}

// A project deletion leaves its memberships and assignments behind. A member
// of a deleted project must not drag those tasks into the assigned feeds: the
// window query (and the plain feed with it) drops tasks whose project is gone,
// so the calendar can never draw — or 404 on — a project the reader cannot see.
func TestTaskListAssignedTasksWindowSkipsDeletedProjects(t *testing.T) {
	db := newIAMPGTestDB(t)
	ctx := context.Background()
	fx := newIAMFx(t, db)
	repo := NewTaskRepository(db)
	project := fx.project()
	gone := fx.project()
	pgExec(t, db, `UPDATE projects SET deleted_at=now() WHERE id=$1`, gone)

	mine := fx.user(false)
	myMember := fx.member(project, mine, false)
	// The caller keeps a membership in the deleted project, exactly what a
	// project deletion leaves behind.
	ghostMember := fx.member(gone, mine, false)

	const from, to = "2026-03-02", "2026-03-08"
	live := feedTask(t, db, project, 1, "live", nil, day(t, "2026-03-04"))
	ghost := feedTask(t, db, gone, 2, "ghost", nil, day(t, "2026-03-05"))
	// The ghost deadline also sits before the window, so the overdue widening
	// would pick it up if the project filter leaked.
	ghostOverdue := feedTask(t, db, gone, 3, "ghost-overdue", nil, day(t, "2026-02-01"))
	for _, pair := range []struct{ task, member uuid.UUID }{
		{live, myMember}, {ghost, ghostMember}, {ghostOverdue, ghostMember},
	} {
		pgExec(t, db, `INSERT INTO task_assignees (task_id, member_id) VALUES ($1,$2)`, pair.task, pair.member)
	}

	got, _, err := repo.ListAssignedTasksWindow(ctx, []uuid.UUID{myMember, ghostMember},
		taskdom.AssignedWindow{From: from, To: to}, 50, nil)
	if err != nil {
		t.Fatalf("ListAssignedTasksWindow: %v", err)
	}
	if fmt.Sprint(titles(got)) != fmt.Sprint([]string{"live"}) {
		t.Fatalf("window = %v, want only the task of the live project", titles(got))
	}

	wide, _, err := repo.ListAssignedTasksWindow(ctx, []uuid.UUID{myMember, ghostMember},
		taskdom.AssignedWindow{From: from, To: to, IncludeOverdue: true}, 50, nil)
	if err != nil {
		t.Fatalf("ListAssignedTasksWindow overdue: %v", err)
	}
	if fmt.Sprint(titles(wide)) != fmt.Sprint([]string{"live"}) {
		t.Fatalf("overdue window = %v, want only the task of the live project", titles(wide))
	}

	plain, _, err := repo.ListAssignedTasks(ctx, []uuid.UUID{myMember, ghostMember}, 50, nil)
	if err != nil {
		t.Fatalf("ListAssignedTasks: %v", err)
	}
	if fmt.Sprint(titles(plain)) != fmt.Sprint([]string{"live"}) {
		t.Fatalf("plain feed = %v, want only the task of the live project", titles(plain))
	}
}
