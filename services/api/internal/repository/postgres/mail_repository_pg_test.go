package postgres

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

// mailFixture builds the rows the mail tables hang off.
type mailFixture struct {
	t  *testing.T
	db *sqlx.DB
}

func newMailFixture(t *testing.T, db *sqlx.DB) *mailFixture {
	t.Helper()
	return &mailFixture{t: t, db: db}
}

// project inserts a project for a project-scoped mailbox.
func (f *mailFixture) project() uuid.UUID {
	f.t.Helper()
	return newIAMFx(f.t, f.db).project()
}

// user inserts the account that saved a registration.
func (f *mailFixture) user() uuid.UUID {
	f.t.Helper()
	return newIAMFx(f.t, f.db).user(false)
}

// mailbox inserts a workspace-wide app-password mailbox. The address is unique
// per call because the workspace-scope index refuses a second one.
func (f *mailFixture) mailbox(t *testing.T, repo *MailRepository, project *uuid.UUID, email string) *maildom.Mailbox {
	t.Helper()
	secret := "sealed-secret"
	mailbox, err := repo.CreateMailbox(t.Context(), maildom.MailboxWrite{
		ProjectID:        project,
		Provider:         maildom.ProviderO365,
		Email:            email,
		DisplayName:      "Support",
		AuthKind:         maildom.AuthAppPassword,
		ImapHost:         "outlook.office365.com",
		ImapPort:         993,
		SmtpHost:         "smtp.office365.com",
		SmtpPort:         587,
		Username:         email,
		CredentialSecret: &secret,
		Folders:          []string{"INBOX"},
		BodyWindowDays:   maildom.DefaultBodyWindowDays,
		AllowSend:        true,
		Status:           maildom.MailboxActive,
	}, nil)
	if err != nil {
		t.Fatalf("create mailbox: %v", err)
	}
	return mailbox
}

// task inserts the task a thread is turned into.
func (f *mailFixture) task(t *testing.T, db *sqlx.DB, project uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, title) VALUES ($1, $2, $3)`,
		id, project, "T-"+id.String()[:8])
	return id
}

// nowish is a letter's timestamp, truncated because TIMESTAMPTZ comparison in
// these tests is by equality.
func nowish() time.Time {
	return time.Now().UTC().Truncate(time.Millisecond)
}

// TestMailMailboxRoundTrip pins the JSONB list column and the credential rules:
// folders is a JSONB list, not a Postgres array, because the driver in use hands
// an array column over as a plain string.
func TestMailMailboxRoundTrip(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()
	project := fx.project()

	mailbox := fx.mailbox(t, repo, &project, "support-"+uuid.NewString()[:8]+"@example.com")
	if !mailbox.HasCredential || mailbox.CredentialSecret != "sealed-secret" {
		t.Fatalf("created = %+v, want the sealed credential back", mailbox)
	}
	if len(mailbox.Folders) != 1 || mailbox.Folders[0] != "INBOX" {
		t.Fatalf("folders = %v, want the JSONB list to round-trip", mailbox.Folders)
	}
	if !mailbox.Sendable() {
		t.Fatalf("mailbox = %+v, want an active mailbox that may send", mailbox)
	}

	// An edit that leaves the credential alone must keep it. The form cannot read
	// the secret back, so "unchanged" has to arrive as nil.
	updated, err := repo.UpdateMailbox(ctx, mailbox.ID, maildom.MailboxWrite{
		ProjectID:      &project,
		Provider:       mailbox.Provider,
		Email:          mailbox.Email,
		DisplayName:    "Support (renamed)",
		AuthKind:       mailbox.AuthKind,
		ImapHost:       mailbox.ImapHost,
		ImapPort:       mailbox.ImapPort,
		SmtpHost:       mailbox.SmtpHost,
		SmtpPort:       mailbox.SmtpPort,
		Username:       mailbox.Username,
		Folders:        []string{"INBOX", "Archive"},
		BodyWindowDays: 30,
		AllowSend:      false,
		Status:         maildom.MailboxActive,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.CredentialSecret != "sealed-secret" {
		t.Fatalf("after edit = %+v, want the stored credential kept", updated)
	}
	if len(updated.Folders) != 2 || updated.Folders[1] != "Archive" {
		t.Fatalf("after edit folders = %v, want both", updated.Folders)
	}
	if updated.DisplayName != "Support (renamed)" || updated.BodyWindowDays != 30 {
		t.Fatalf("after edit = %+v, want the edited columns", updated)
	}
	if updated.Sendable() {
		t.Fatalf("mailbox = %+v, want a mailbox marked read-only to stop sending", updated)
	}

	// StoreCredential is the consent round trip: it replaces only the secret.
	expires := time.Now().Add(time.Hour)
	if err := repo.StoreCredential(ctx, mailbox.ID, "sealed-token", &expires); err != nil {
		t.Fatalf("store credential: %v", err)
	}
	stored, err := repo.GetMailbox(ctx, mailbox.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.CredentialSecret != "sealed-token" || stored.TokenExpiresAt == nil {
		t.Fatalf("after consent = %+v, want the new token and its expiry", stored)
	}
	if stored.DisplayName != "Support (renamed)" {
		t.Fatalf("after consent = %+v, want the rest of the row untouched", stored)
	}

	// The address is unique per scope, case-insensitively: the same address inside
	// one project is refused however it is cased.
	if _, err := repo.CreateMailbox(ctx, maildom.MailboxWrite{
		ProjectID: &project, Provider: maildom.ProviderO365, Email: mailbox.Email,
		AuthKind: maildom.AuthAppPassword, ImapPort: 993, SmtpPort: 587,
		BodyWindowDays: maildom.DefaultBodyWindowDays, Status: maildom.MailboxActive,
	}, nil); !errors.Is(err, maildom.ErrEmailTaken) {
		t.Fatalf("second mailbox in one project = %v, want ErrEmailTaken", err)
	}
	// The same address in another project is a different tenant and is allowed.
	other := fx.project()
	if _, err := repo.CreateMailbox(ctx, maildom.MailboxWrite{
		ProjectID: &other, Provider: maildom.ProviderO365, Email: mailbox.Email,
		AuthKind: maildom.AuthAppPassword, ImapPort: 993, SmtpPort: 587,
		BodyWindowDays: maildom.DefaultBodyWindowDays, Status: maildom.MailboxActive,
	}, nil); err != nil {
		t.Fatalf("same address in another project: %v, want it allowed", err)
	}
}

// TestMailSyncCursor pins the worker's cursor and backoff as one unit: a success
// clears the counter, and a failure stores the reason and pushes the next
// attempt out.
func TestMailSyncCursor(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()

	mailbox := fx.mailbox(t, repo, nil, "worker-"+uuid.NewString()[:8]+"@example.com")
	now := time.Now().UTC().Truncate(time.Millisecond)
	next := now.Add(5 * time.Minute)

	if err := repo.RecordSyncFailure(ctx, mailbox.ID, "imap: connection refused", next); err != nil {
		t.Fatalf("record failure: %v", err)
	}
	failed, err := repo.GetMailbox(ctx, mailbox.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if failed.ConsecutiveFailures != 1 || failed.LastError != "imap: connection refused" {
		t.Fatalf("after failure = %+v, want the counter and the reason", failed)
	}
	if failed.NextAttemptAt == nil || !failed.NextAttemptAt.Equal(next) {
		t.Fatalf("after failure next attempt = %v, want %v", failed.NextAttemptAt, next)
	}

	// The mailbox is due now, and the frozen one is not scanned at all.
	due, err := repo.ListMailboxesDue(ctx, next, maildom.MaxMailboxSyncPageSize)
	if err != nil {
		t.Fatalf("list due: %v", err)
	}
	if len(due) != 1 || due[0].ID != mailbox.ID {
		t.Fatalf("due = %+v, want exactly this mailbox", due)
	}
	if err := repo.SetMailboxStatus(ctx, mailbox.ID, maildom.MailboxFrozen); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	due, err = repo.ListMailboxesDue(ctx, next, maildom.MaxMailboxSyncPageSize)
	if err != nil {
		t.Fatalf("list due: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("due after freeze = %d rows, want the frozen mailbox excluded", len(due))
	}

	// A success writes the cursor and clears the backoff in one statement, so a
	// mailbox that failed twice does not keep failing forever.
	if err := repo.SetMailboxStatus(ctx, mailbox.ID, maildom.MailboxActive); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if err := repo.RecordSyncSuccess(ctx, mailbox.ID, maildom.SyncCursor{
		UIDValidity: 42, LastUID: 900, HighestModseq: 7, SyncedAt: now,
	}); err != nil {
		t.Fatalf("record success: %v", err)
	}
	cleared, err := repo.GetMailbox(ctx, mailbox.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if cleared.UIDValidity != 42 || cleared.LastUID != 900 || cleared.HighestModseq != 7 {
		t.Fatalf("after success = %+v, want the cursor", cleared)
	}
	if cleared.ConsecutiveFailures != 0 || cleared.LastError != "" || cleared.NextAttemptAt != nil {
		t.Fatalf("after success = %+v, want the backoff cleared", cleared)
	}
	if cleared.LastSyncAt == nil || !cleared.LastSyncAt.Equal(now) {
		t.Fatalf("after success last sync = %v, want %v", cleared.LastSyncAt, now)
	}
}

// TestMailSyncFairness pins the order of the worker's page: the mailbox that has gone
// longest without a pass goes first, so a busy installation cannot starve a failing
// mailbox out of the queue, and next_attempt_at is a gate rather than a rank.
func TestMailSyncFairness(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)

	never := fx.mailbox(t, repo, nil, "a-never-"+uuid.NewString()[:8]+"@example.com")
	stale := fx.mailbox(t, repo, nil, "b-stale-"+uuid.NewString()[:8]+"@example.com")
	fresh := fx.mailbox(t, repo, nil, "c-fresh-"+uuid.NewString()[:8]+"@example.com")
	gated := fx.mailbox(t, repo, nil, "d-gated-"+uuid.NewString()[:8]+"@example.com")

	for _, m := range []struct {
		id   uuid.UUID
		sync time.Time
	}{
		{stale.ID, now.Add(-time.Hour)},
		{fresh.ID, now},
	} {
		if err := repo.RecordSyncSuccess(ctx, m.id, maildom.SyncCursor{SyncedAt: m.sync}); err != nil {
			t.Fatalf("record success: %v", err)
		}
	}
	// The gated one is the row a healthy neighbour would push out of the page: its
	// last_sync_at is NULL, so by staleness it is first in line — and it is still not
	// allowed to run before its backoff has passed.
	if err := repo.RecordSyncFailure(ctx, gated.ID, "imap: handshake", now.Add(10*time.Minute)); err != nil {
		t.Fatalf("record failure: %v", err)
	}

	due, err := repo.ListMailboxesDue(ctx, now, maildom.MaxMailboxSyncPageSize)
	if err != nil {
		t.Fatalf("list due: %v", err)
	}
	// The never-read mailbox first, then the hour-old pass, then the one just taken.
	want := []uuid.UUID{never.ID, stale.ID, fresh.ID}
	if len(due) != len(want) {
		t.Fatalf("due = %d rows %+v, want the three un-gated ones", len(due), due)
	}
	for i, id := range want {
		if due[i].ID != id {
			t.Fatalf("due[%d] = %s, want %s (order: never, stale, fresh)", i, due[i].ID, id)
		}
	}

	// Once the backoff passes, the gated mailbox is in the page ahead of the one that
	// was read a moment ago rather than behind every healthy row: a pass that keeps
	// failing rises through the queue instead of sinking out of it.
	later, err := repo.ListMailboxesDue(ctx, now.Add(11*time.Minute), maildom.MaxMailboxSyncPageSize)
	if err != nil {
		t.Fatalf("list due later: %v", err)
	}
	if len(later) != 4 {
		t.Fatalf("due later = %d rows, want all four", len(later))
	}
	at := map[uuid.UUID]int{}
	for i, m := range later {
		at[m.ID] = i
	}
	if at[gated.ID] >= at[fresh.ID] {
		t.Fatalf("due later order = %+v, want the retried mailbox ahead of the freshly read one", later)
	}
}

// TestMailMessageIdentity pins the two keys a letter is stored under and the
// rule that a re-sync must not throw away a fetched body.
func TestMailMessageIdentity(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()

	mailbox := fx.mailbox(t, repo, nil, "letters-"+uuid.NewString()[:8]+"@example.com")
	thread, err := repo.CreateThread(ctx, maildom.ThreadWrite{
		MailboxID: mailbox.ID, Subject: "Invoice", SubjectNorm: "invoice",
		TriageStatus: maildom.TriageNew, FirstMessageAt: nowish(), LastMessageAt: nowish(),
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	first := maildom.MessageWrite{
		ThreadID: thread.ID, MailboxID: mailbox.ID, UID: 10,
		MessageID: "<one@example.com>", Direction: maildom.DirectionIn,
		FromAddr: "client@example.com", Subject: "Invoice",
		SentAt: nowish(), SizeBytes: 10, BodyState: maildom.BodyHeadersOnly,
	}
	stored, isNew, err := repo.UpsertMessage(ctx, first)
	if err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if !isNew {
		t.Fatalf("isNew on the first write = false, want true: a sync pass counts its arrivals from this")
	}
	if stored.UID != 10 || stored.MessageID != "<one@example.com>" {
		t.Fatalf("stored = %+v, want the letter as written", stored)
	}

	// The same UID again is the same letter: it is updated, not inserted twice,
	// which is what makes a re-synced folder idempotent — and it says so, so a
	// re-sync cannot raise the thread's counters a second time.
	reread := first
	reread.Subject = "Invoice (updated)"
	if _, reSynced, err := repo.UpsertMessage(ctx, reread); err != nil {
		t.Fatalf("re-upsert: %v", err)
	} else if reSynced {
		t.Fatalf("isNew on a re-sync = true, want false")
	}
	again, err := repo.ListMessages(ctx, thread.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(again) != 1 {
		t.Fatalf("letters = %d, want one row for one UID", len(again))
	}
	if again[0].Subject != "Invoice (updated)" {
		t.Fatalf("letter = %+v, want the updated header", again[0])
	}

	// A body fetched between the two passes survives the re-sync: overwriting it
	// with the empty body of a headers-only pass would throw away the fetch.
	fetched := nowish()
	if err := repo.StoreBody(ctx, again[0].ID, "the body", "<p>the body</p>", fetched); err != nil {
		t.Fatalf("store body: %v", err)
	}
	if _, _, err := repo.UpsertMessage(ctx, reread); err != nil {
		t.Fatalf("re-upsert after body: %v", err)
	}
	after, err := repo.ListMessages(ctx, thread.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(after) != 1 || after[0].BodyText != "the body" || after[0].BodyHTML != "<p>the body</p>" {
		t.Fatalf("after re-sync = %+v, want the fetched body kept", after)
	}
	// body_state is absent from the conflict update too, so the row keeps saying
	// the body is there. A pass that reset it to headers_only over a body it did
	// not clear would make the list hide a body that is still in the row.
	if after[0].BodyState != maildom.BodyFull {
		t.Fatalf("body state = %q, want the fetched state kept", after[0].BodyState)
	}

	// The header projection is what a thread list reads. It carries no bodies, but
	// the state still says whether one exists.
	headers, err := repo.ListMessageHeaders(ctx, thread.ID)
	if err != nil {
		t.Fatalf("list headers: %v", err)
	}
	if len(headers) != 1 || headers[0].BodyText != "" || headers[0].BodyHTML != "" {
		t.Fatalf("headers = %+v, want no bodies in the projection", headers)
	}
	// full while the projection returns nothing: the state is what tells the
	// reader to ask for the body rather than claiming there is none.
	if len(headers) != 1 || headers[0].BodyState != maildom.BodyFull {
		t.Fatalf("headers = %+v, want the body state to survive the projection", headers)
	}
	if len(headers) != 1 || headers[0].BodyFetchedAt == nil {
		t.Fatalf("headers = %+v, want the fetch time to survive the projection", headers)
	}

	// A different UID carrying the same Message-ID is the same letter in another
	// folder. It is not a missing row, so the caller has to be told which.
	duplicate := reread
	duplicate.UID = 11
	if _, _, err := repo.UpsertMessage(ctx, duplicate); !errors.Is(err, maildom.ErrMessageDuplicate) {
		t.Fatalf("duplicate message-id = %v, want ErrMessageDuplicate", err)
	}
	found, err := repo.FindMessageByMessageID(ctx, mailbox.ID, "<one@example.com>")
	if err != nil {
		t.Fatalf("find by message-id: %v", err)
	}
	if found.UID != 10 {
		t.Fatalf("found = %+v, want the stored letter", found)
	}
	// An empty Message-ID must not match anything: many letters carry none.
	if _, err := repo.FindMessageByMessageID(ctx, mailbox.ID, ""); !errors.Is(err, maildom.ErrNotFound) {
		t.Fatalf("find by empty message-id = %v, want ErrNotFound", err)
	}
}

// TestMailThreadMatching pins the two thread keys: References through the GIN
// index, and the folded subject as the fallback.
func TestMailThreadMatching(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()

	mailbox := fx.mailbox(t, repo, nil, "threading-"+uuid.NewString()[:8]+"@example.com")
	thread, err := repo.CreateThread(ctx, maildom.ThreadWrite{
		MailboxID: mailbox.ID, Subject: "Re: Invoice", SubjectNorm: "invoice",
		TriageStatus: maildom.TriageNew, FirstMessageAt: nowish(), LastMessageAt: nowish(),
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	if _, _, err := repo.UpsertMessage(ctx, maildom.MessageWrite{
		ThreadID: thread.ID, MailboxID: mailbox.ID, UID: 20,
		MessageID: "<two@example.com>", Direction: maildom.DirectionIn,
		Subject: "Re: Invoice", SentAt: nowish(),
		InReplyTo: "<one@example.com>", Refs: []string{"<one@example.com>", "<two@example.com>"},
		BodyState: maildom.BodyHeadersOnly,
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	// The strong match: any reference of the letter, read off the GIN index.
	byRefs, err := repo.FindThreadByRefs(ctx, mailbox.ID, []string{"<nope@example.com>", "<two@example.com>"})
	if err != nil {
		t.Fatalf("find by refs: %v", err)
	}
	if byRefs.ID != thread.ID {
		t.Fatalf("by refs = %+v, want the thread holding that reference", byRefs)
	}
	// A letter with no references matches nothing through this key, and an empty
	// reference list matches nothing rather than every thread.
	if _, err := repo.FindThreadByRefs(ctx, mailbox.ID, nil); !errors.Is(err, maildom.ErrNotFound) {
		t.Fatalf("find by no refs = %v, want ErrNotFound", err)
	}

	// The fallback: the folded subject.
	bySubject, err := repo.FindThreadBySubject(ctx, mailbox.ID, "invoice")
	if err != nil {
		t.Fatalf("find by subject: %v", err)
	}
	if bySubject.ID != thread.ID {
		t.Fatalf("by subject = %+v, want the thread with that folded subject", bySubject)
	}
	if _, err := repo.FindThreadBySubject(ctx, mailbox.ID, "something else"); !errors.Is(err, maildom.ErrNotFound) {
		t.Fatalf("find by unknown subject = %v, want ErrNotFound", err)
	}

	// A reference from another mailbox must not thread this one's letters.
	if _, err := repo.FindThreadByRefs(ctx, uuid.New(), []string{"<two@example.com>"}); !errors.Is(err, maildom.ErrNotFound) {
		t.Fatalf("find across mailboxes = %v, want ErrNotFound", err)
	}
}

// TestMailTaskDerivation pins the one-directional rule: completing a task
// resolves the threads it produced, a human's decision is not overruled, and a
// final thread never reopens.
func TestMailTaskDerivation(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()
	project := fx.project()
	task := fx.task(t, db, project)

	mailbox := fx.mailbox(t, repo, &project, "tasks-"+uuid.NewString()[:8]+"@example.com")

	newThread := func(subjectNorm string, taskID *uuid.UUID, triage maildom.TriageStatus, reason maildom.ResolutionReason) *maildom.Thread {
		thread, err := repo.CreateThread(ctx, maildom.ThreadWrite{
			MailboxID: mailbox.ID, ProjectID: &project, Subject: subjectNorm,
			SubjectNorm: subjectNorm, TaskID: taskID, TriageStatus: triage,
			FirstMessageAt: nowish(), LastMessageAt: nowish(),
		})
		if err != nil {
			t.Fatalf("create thread: %v", err)
		}
		// The reason cannot be set at insert, so it is patched in.
		thread, err = repo.UpdateThread(ctx, thread.ID, maildom.ThreadPatch{ResolutionReason: &reason})
		if err != nil {
			t.Fatalf("patch thread: %v", err)
		}
		return thread
	}

	open := newThread("open", &task, maildom.TriageNew, maildom.ResolutionNone)
	answered := newThread("answered", &task, maildom.TriageNew, maildom.ResolutionAnswered)
	manual := newThread("manual", &task, maildom.TriageResolved, maildom.ResolutionManual)
	final := newThread("final", &task, maildom.TriageResolved, maildom.ResolutionFinal)
	unlinked := newThread("unlinked", nil, maildom.TriageNew, maildom.ResolutionNone)

	changed, err := repo.ResolveForTask(ctx, task)
	if err != nil {
		t.Fatalf("resolve for task: %v", err)
	}
	// 'none' and 'answered' are derived states; 'manual' and 'final' are decisions,
	// and a task's state is not authority over them. A thread belonging to no task
	// is not reached at all.
	//
	// The ids are asserted rather than only their number, because the caller announces
	// each row it hands back: a count would let the statement return the wrong pair and
	// still pass here while a triage screen was told about a thread nobody resolved.
	if len(changed) != 2 {
		t.Fatalf("resolved %d threads (%v), want 2", len(changed), changed)
	}
	for _, want := range []uuid.UUID{open.ID, answered.ID} {
		if !slices.Contains(changed, want) {
			t.Fatalf("resolved %v, want it to include %s", changed, want)
		}
	}
	// Both derived threads come back resolved as task_done: the answer a support
	// agent mailed is superseded by the task actually being finished.
	for _, want := range []struct {
		id     uuid.UUID
		reason maildom.ResolutionReason
	}{
		{open.ID, maildom.ResolutionTaskDone},
		{answered.ID, maildom.ResolutionTaskDone},
		{manual.ID, maildom.ResolutionManual},
		{final.ID, maildom.ResolutionFinal},
		{unlinked.ID, maildom.ResolutionNone},
	} {
		got, err := repo.GetThread(ctx, want.id)
		if err != nil {
			t.Fatalf("get thread %s: %v", want.id, err)
		}
		if got.ResolutionReason != want.reason {
			t.Fatalf("thread %s reason = %q, want %q", want.id, got.ResolutionReason, want.reason)
		}
		if want.reason == maildom.ResolutionTaskDone && got.TriageStatus != maildom.TriageResolved {
			t.Fatalf("derived thread %s = %+v, want it resolved", want.id, got)
		}
	}
	if got, _ := repo.GetThread(ctx, manual.ID); got.TriageStatus != maildom.TriageResolved {
		t.Fatalf("manual thread = %+v, want it still resolved", got)
	}

	// Reopening the task rolls back exactly what task_done had resolved. That is
	// both derived threads: the 'answered' one loses its reason, because reopening
	// sends the request back to asking rather than to the answer it had before the
	// task closed.
	reopened, err := repo.ReopenForTask(ctx, task)
	if err != nil {
		t.Fatalf("reopen for task: %v", err)
	}
	if len(reopened) != 2 {
		t.Fatalf("reopened %d threads (%v), want the two task_done had resolved", len(reopened), reopened)
	}
	for _, want := range []uuid.UUID{open.ID, answered.ID} {
		if !slices.Contains(reopened, want) {
			t.Fatalf("reopened %v, want it to include %s", reopened, want)
		}
	}
	openAfter, err := repo.GetThread(ctx, open.ID)
	if err != nil {
		t.Fatalf("get reopened: %v", err)
	}
	if openAfter.TriageStatus != maildom.TriageNew || openAfter.ResolutionReason != maildom.ResolutionNone {
		t.Fatalf("reopened = %+v, want it open again", openAfter)
	}
	// A second reopen has nothing to do: the thread is no longer task_done, and the
	// caller must not be handed ids to announce for rows it did not move.
	again, err := repo.ReopenForTask(ctx, task)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("second reopen changed %v, want nothing", again)
	}

	// ThreadsForTask answers the task card.
	list, err := repo.ThreadsForTask(ctx, task)
	if err != nil {
		t.Fatalf("threads for task: %v", err)
	}
	if len(list) != 4 {
		t.Fatalf("threads for task = %d, want the four linked ones", len(list))
	}
}

// TestMailThreadPatchClearing pins what a patch pointer means for the two binding
// columns: a name is a write, the zero uuid is NULL, and silence is not either.
func TestMailThreadPatchClearing(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()
	project := fx.project()
	task := fx.task(t, db, project)
	assignee := fx.user()

	mailbox := fx.mailbox(t, repo, &project, "patch-"+uuid.NewString()[:8]+"@example.com")
	thread, err := repo.CreateThread(ctx, maildom.ThreadWrite{
		MailboxID: mailbox.ID, ProjectID: &project, Subject: "patch", SubjectNorm: "patch",
		TriageStatus:   maildom.TriageNew,
		FirstMessageAt: nowish(), LastMessageAt: nowish(),
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	linked, err := repo.UpdateThread(ctx, thread.ID, maildom.ThreadPatch{TaskID: &task, AssigneeID: &assignee})
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if linked.TaskID == nil || *linked.TaskID != task {
		t.Fatalf("linked = %+v, want the task bound", linked)
	}
	if linked.AssigneeID == nil || *linked.AssigneeID != assignee {
		t.Fatalf("linked = %+v, want the assignee bound", linked)
	}

	// A patch that names neither column keeps both bindings. The triage screen patches
	// the status on every move, and losing the task there would silently detach a
	// request from the work it produced.
	status := maildom.TriageInProgress
	moved, err := repo.UpdateThread(ctx, thread.ID, maildom.ThreadPatch{TriageStatus: &status})
	if err != nil {
		t.Fatalf("move triage: %v", err)
	}
	if moved.TaskID == nil || moved.AssigneeID == nil {
		t.Fatalf("triage-only patch lost a binding: %+v", moved)
	}

	// The zero uuid is the screen's way of saying unbind. Rendered as text it would be
	// a task that does not exist and fail the foreign key; it has to become NULL.
	none := uuid.Nil
	unbound, err := repo.UpdateThread(ctx, thread.ID, maildom.ThreadPatch{TaskID: &none, AssigneeID: &none})
	if err != nil {
		t.Fatalf("unbind: %v", err)
	}
	if unbound.TaskID != nil || unbound.AssigneeID != nil {
		t.Fatalf("unbound = %+v, want both bindings gone", unbound)
	}

	// Read the row back rather than trust the RETURNING of the write: the columns are
	// what the next screen sees.
	got, err := repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatalf("get thread: %v", err)
	}
	if got.TaskID != nil || got.AssigneeID != nil {
		t.Fatalf("stored thread = %+v, want both columns NULL", got)
	}
	if got.TriageStatus != maildom.TriageInProgress {
		t.Fatalf("stored thread = %+v, want the triage move kept", got)
	}
}

// TestMailThreadCounters pins the arrival fold and the seen recomputation, which
// are written as recomputations rather than deltas so a letter arriving between
// two writes is not lost.
func TestMailThreadCounters(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()

	mailbox := fx.mailbox(t, repo, nil, "counters-"+uuid.NewString()[:8]+"@example.com")
	thread, err := repo.CreateThread(ctx, maildom.ThreadWrite{
		MailboxID: mailbox.ID, Subject: "Counters", SubjectNorm: "counters",
		TriageStatus: maildom.TriageNew, FirstMessageAt: nowish(), LastMessageAt: nowish(),
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	older := nowish().Add(-48 * time.Hour)
	if err := repo.RecordArrival(ctx, thread.ID, older, true); err != nil {
		t.Fatalf("record arrival: %v", err)
	}
	newest := nowish()
	if err := repo.RecordArrival(ctx, thread.ID, newest, true); err != nil {
		t.Fatalf("record arrival: %v", err)
	}
	got, err := repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatalf("get thread: %v", err)
	}
	if got.MessageCount != 2 || got.UnreadCount != 2 {
		t.Fatalf("thread = %+v, want both letters counted", got)
	}
	// Activity only moves forward: an older letter arriving late must not pull the
	// thread back down the list.
	if !got.LastMessageAt.Equal(newest) {
		t.Fatalf("last activity = %v, want the newest %v", got.LastMessageAt, newest)
	}

	// Outgoing letters are stored but never raise the unread badge.
	if err := repo.RecordArrival(ctx, thread.ID, newest, false); err != nil {
		t.Fatalf("record outgoing arrival: %v", err)
	}
	got, err = repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatalf("get thread: %v", err)
	}
	if got.MessageCount != 3 || got.UnreadCount != 2 {
		t.Fatalf("thread = %+v, want the letter counted but not unread", got)
	}

	// Marking the thread seen clears every unseen letter and recomputes the badge.
	for i := int64(1); i <= 3; i++ {
		if _, _, err := repo.UpsertMessage(ctx, maildom.MessageWrite{
			ThreadID: thread.ID, MailboxID: mailbox.ID, UID: 100 + i,
			MessageID: "<counter-" + uuid.NewString() + ">", Direction: maildom.DirectionIn,
			Subject: "Counters", SentAt: nowish(), BodyState: maildom.BodyHeadersOnly,
		}); err != nil {
			t.Fatalf("upsert: %v", err)
		}
		if err := repo.RecordArrival(ctx, thread.ID, nowish(), true); err != nil {
			t.Fatalf("record arrival: %v", err)
		}
	}
	if err := repo.MarkThreadSeen(ctx, thread.ID); err != nil {
		t.Fatalf("mark seen: %v", err)
	}
	got, err = repo.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatalf("get thread: %v", err)
	}
	if got.UnreadCount != 0 {
		t.Fatalf("after seen = %+v, want the badge recomputed to zero", got)
	}
	seen, err := repo.ListMessages(ctx, thread.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(seen) != 3 {
		t.Fatalf("letters = %d, want the three stored", len(seen))
	}
	for i := range seen {
		if !seen[i].Seen {
			t.Fatalf("letter = %+v, want every letter of the thread seen", seen[i])
		}
	}
}

// TestMailThreadListSearch pins the list screen's narrowing and the sender
// search, which reaches into the letters.
func TestMailThreadListSearch(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()
	project := fx.project()

	mailbox := fx.mailbox(t, repo, &project, "search-"+uuid.NewString()[:8]+"@example.com")
	thread, err := repo.CreateThread(ctx, maildom.ThreadWrite{
		MailboxID: mailbox.ID, ProjectID: &project, Subject: "Client complaint",
		SubjectNorm: "client complaint", TriageStatus: maildom.TriageNew,
		FirstMessageAt: nowish(), LastMessageAt: nowish(),
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	if _, _, err := repo.UpsertMessage(ctx, maildom.MessageWrite{
		ThreadID: thread.ID, MailboxID: mailbox.ID, UID: 30,
		MessageID: "<search@example.com>", Direction: maildom.DirectionIn,
		FromAddr: "anna.k@example.com", FromName: "Anna K.", Subject: "Client complaint",
		SentAt: nowish(), BodyState: maildom.BodyHeadersOnly,
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if err := repo.RecordArrival(ctx, thread.ID, nowish(), true); err != nil {
		t.Fatalf("record arrival: %v", err)
	}

	open := maildom.TriageNew
	list, err := repo.ListThreads(ctx, maildom.ThreadFilter{ProjectID: project, Status: &open})
	if err != nil {
		t.Fatalf("list threads: %v", err)
	}
	if len(list) != 1 || list[0].ID != thread.ID {
		t.Fatalf("list = %+v, want the open thread", list)
	}
	// The search reaches the sender of the letters, not only the subject.
	list, err = repo.ListThreads(ctx, maildom.ThreadFilter{ProjectID: project, Search: "anna"})
	if err != nil {
		t.Fatalf("list by sender: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("list by sender = %d, want the thread whose letter came from her", len(list))
	}
	list, err = repo.ListThreads(ctx, maildom.ThreadFilter{ProjectID: project, Search: "nobody"})
	if err != nil {
		t.Fatalf("list by unknown sender: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("list by unknown sender = %d, want none", len(list))
	}
	// Another project's threads never appear.
	list, err = repo.ListThreads(ctx, maildom.ThreadFilter{ProjectID: uuid.New()})
	if err != nil {
		t.Fatalf("list other project: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("list other project = %d, want none", len(list))
	}
}

// TestMailOutboxIdempotency pins the send ledger: a repeated key is one send,
// and a row that ran out of attempts leaves the sweep alone.
func TestMailOutboxIdempotency(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()

	mailbox := fx.mailbox(t, repo, nil, "outbox-"+uuid.NewString()[:8]+"@example.com")
	w := maildom.OutboxWrite{
		MailboxID: mailbox.ID, IdempotencyKey: "send-1",
		ToAddrs: []string{"client@example.com"}, Subject: "Reply",
	}
	entry, created, err := repo.EnqueueOutbox(ctx, w)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if !created || entry.Status != maildom.OutboxQueued {
		t.Fatalf("first enqueue = %+v/%v, want a new queued row", entry, created)
	}

	// The same key is one send: the stored row comes back instead of a second one.
	twice, created, err := repo.EnqueueOutbox(ctx, w)
	if err != nil {
		t.Fatalf("re-enqueue: %v", err)
	}
	if created {
		t.Fatalf("re-enqueue reported a new row, want the stored one")
	}
	if twice.ID != entry.ID {
		t.Fatalf("re-enqueue = %+v, want the same row %s", twice, entry.ID)
	}

	if err := repo.MarkOutboxSent(ctx, entry.ID, "<sent@example.com>", 2048); err != nil {
		t.Fatalf("mark sent: %v", err)
	}
	sent, err := repo.GetOutbox(ctx, entry.ID)
	if err != nil {
		t.Fatalf("get outbox: %v", err)
	}
	if sent.Status != maildom.OutboxSent || sent.ProviderMessageID != "<sent@example.com>" || sent.SizeBytes != 2048 {
		t.Fatalf("sent = %+v, want the row closed with the message-id", sent)
	}

	// A failure keeps the row queued so the sweep picks it up again.
	failing, _, err := repo.EnqueueOutbox(ctx, maildom.OutboxWrite{
		MailboxID: mailbox.ID, IdempotencyKey: "send-2",
		ToAddrs: []string{"client@example.com"}, Subject: "Retry",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	if err := repo.MarkOutboxFailed(ctx, failing.ID, "smtp: 451 try again later"); err != nil {
		t.Fatalf("mark failed: %v", err)
	}
	afterFail, err := repo.GetOutbox(ctx, failing.ID)
	if err != nil {
		t.Fatalf("get outbox: %v", err)
	}
	if afterFail.Status != maildom.OutboxQueued || afterFail.Attempts != 1 || afterFail.LastError == "" {
		t.Fatalf("after failure = %+v, want it queued with the attempt counted", afterFail)
	}

	// A send that ran out of attempts is 'failed' and is deliberately not swept:
	// sweeping it would mail the client on every tick forever.
	if err := repo.MarkOutboxExhausted(ctx, failing.ID, "smtp: 550 no such recipient"); err != nil {
		t.Fatalf("mark exhausted: %v", err)
	}
	unsent, err := repo.ListOutboxUnsent(ctx, maildom.MaxOutboxPageSize)
	if err != nil {
		t.Fatalf("list unsent: %v", err)
	}
	for i := range unsent {
		if unsent[i].Status != maildom.OutboxQueued {
			t.Fatalf("unsent = %+v, want only queued rows", unsent[i])
		}
	}
	for i := range unsent {
		if unsent[i].ID == failing.ID {
			t.Fatalf("unsent = %+v, want the exhausted row left for someone to look at", unsent[i])
		}
	}
}

// TestMailOAuthApplications pins the settings screen's storage: nothing is
// seeded, a save keeps the secret when the form leaves it alone, and an unknown
// provider is refused rather than stored.
func TestMailOAuthApplications(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()
	admin := fx.user()

	// A freshly migrated installation has no registrations at all. The absence is
	// the fact "not configured", which is why the migration seeds nothing.
	apps, err := repo.ListOAuthApplications(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(apps) != 0 {
		t.Fatalf("fresh registrations = %d, want none seeded", len(apps))
	}
	if _, err := repo.GetOAuthApplication(ctx, maildom.ProviderO365); !errors.Is(err, maildom.ErrNotFound) {
		t.Fatalf("get on a fresh installation = %v, want ErrNotFound", err)
	}
	if err := repo.DeleteOAuthApplication(ctx, maildom.ProviderO365); !errors.Is(err, maildom.ErrNotFound) {
		t.Fatalf("delete on a fresh installation = %v, want ErrNotFound", err)
	}

	secret := "sealed-client-secret"
	first, err := repo.PutOAuthApplication(ctx, maildom.OAuthApplicationWrite{
		Provider:     maildom.ProviderO365,
		ClientID:     "client-1",
		ClientSecret: &secret,
		RedirectURL:  "https://interstorm.example/mail/oauth/callback",
		Scopes:       []string{"https://graph.microsoft.com/Mail.Read", "offline_access"},
		UpdatedBy:    &admin,
	})
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if first.ClientID != "client-1" || !first.HasCredential || first.ClientSecret != secret {
		t.Fatalf("stored = %+v, want the whole row back", first)
	}
	if len(first.Scopes) != 2 || first.Scopes[1] != "offline_access" {
		t.Fatalf("scopes = %v, want the JSONB list to round-trip", first.Scopes)
	}
	if first.UpdatedBy == nil || *first.UpdatedBy != admin {
		t.Fatalf("stored = %+v, want the author", first)
	}
	// Empty endpoints mean "the provider's built-in", so the row reads as such.
	if first.AuthorizeURL != "" || first.TokenURL != "" {
		t.Fatalf("stored = %+v, want the endpoint overrides empty", first)
	}
	if !first.Configured() {
		t.Fatalf("stored = %+v, want a row with a secret to read as configured", first)
	}

	// Saving again replaces the row instead of adding a second one, and a nil
	// secret keeps the stored one: the form cannot read it back.
	later := fx.user()
	second, err := repo.PutOAuthApplication(ctx, maildom.OAuthApplicationWrite{
		Provider:    maildom.ProviderO365,
		ClientID:    "client-2",
		RedirectURL: "https://interstorm.example/mail/oauth/callback",
		Scopes:      []string{"offline_access"},
		UpdatedBy:   &later,
	})
	if err != nil {
		t.Fatalf("second put: %v", err)
	}
	if second.ClientID != "client-2" {
		t.Fatalf("second = %+v, want the new client id", second)
	}
	if second.ClientSecret != secret {
		t.Fatalf("second = %+v, want the stored secret kept when the form leaves it alone", second)
	}
	if second.UpdatedBy == nil || *second.UpdatedBy != later {
		t.Fatalf("second = %+v, want the new author", second)
	}
	count := 0
	if err := db.GetContext(ctx, &count, `SELECT count(*) FROM mail_oauth_applications`); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows = %d, want exactly one", count)
	}

	// A provider this build does not speak is refused rather than stored: a row
	// nobody can read back would turn a typo into a broken consent flow.
	if _, err := repo.PutOAuthApplication(ctx, maildom.OAuthApplicationWrite{
		Provider: maildom.Provider("nope"), ClientID: "x",
	}); !errors.Is(err, maildom.ErrProviderInvalid) {
		t.Fatalf("put unknown provider = %v, want ErrProviderInvalid", err)
	}

	// One row per provider, ordered by provider so the screen is stable.
	if _, err := repo.PutOAuthApplication(ctx, maildom.OAuthApplicationWrite{
		Provider: maildom.ProviderYandex360, ClientID: "client-y",
	}); err != nil {
		t.Fatalf("put yandex: %v", err)
	}
	apps, err = repo.ListOAuthApplications(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(apps) != 2 {
		t.Fatalf("registrations = %d, want the two filled in", len(apps))
	}
	if apps[0].Provider != maildom.ProviderO365 || apps[1].Provider != maildom.ProviderYandex360 {
		t.Fatalf("registrations = %q/%q, want them ordered by provider",
			apps[0].Provider, apps[1].Provider)
	}
	// The one left without a secret reads as not configured.
	if apps[1].Configured() {
		t.Fatalf("yandex = %+v, want no secret to read as not configured", apps[1])
	}

	if err := repo.DeleteOAuthApplication(ctx, maildom.ProviderYandex360); err != nil {
		t.Fatalf("delete: %v", err)
	}
	apps, err = repo.ListOAuthApplications(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(apps) != 1 || apps[0].Provider != maildom.ProviderO365 {
		t.Fatalf("after delete = %+v, want the other provider untouched", apps)
	}
}

// TestMailTaskCreationClaim pins the lock that makes "create a task from this
// request" safe to retry: one claim at a time, no claim once a task exists, and a
// claim old enough to belong to a dead process taken back rather than kept.
func TestMailTaskCreationClaim(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newMailFixture(t, db)
	repo := NewMailRepository(db)
	ctx := context.Background()
	project := fx.project()
	mailbox := fx.mailbox(t, repo, &project, "claim-"+uuid.NewString()[:8]+"@example.com")

	newThread := func(norm string) *maildom.Thread {
		thread, err := repo.CreateThread(ctx, maildom.ThreadWrite{
			MailboxID: mailbox.ID, ProjectID: &project, Subject: norm, SubjectNorm: norm,
			TriageStatus: maildom.TriageNew, FirstMessageAt: nowish(), LastMessageAt: nowish(),
		})
		if err != nil {
			t.Fatalf("create thread %q: %v", norm, err)
		}
		return thread
	}

	fresh := newThread("claim-once")
	claimed, err := repo.ClaimTaskCreation(ctx, fresh.ID)
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if !claimed {
		t.Fatal("the first caller lost its own claim")
	}
	// The retry, the double click and the colleague all lose to the holder. This is the
	// assertion that stands between a timeout and two tasks on the board.
	if claimed, err = repo.ClaimTaskCreation(ctx, fresh.ID); err != nil || claimed {
		t.Fatalf("second claim = %v/%v, want it refused while the first is live", claimed, err)
	}

	// A claim past TaskCreationClaimTTL belongs to a process that died between the task
	// being created and the link being written. Refusing forever would leave the button
	// dead with nothing left to wait for.
	if _, err := db.ExecContext(ctx, `UPDATE mail_threads SET task_creation_claimed_at = $2 WHERE id = $1`,
		fresh.ID, time.Now().Add(-2*maildom.TaskCreationClaimTTL)); err != nil {
		t.Fatalf("age the claim: %v", err)
	}
	if claimed, err = repo.ClaimTaskCreation(ctx, fresh.ID); err != nil || !claimed {
		t.Fatalf("abandoned claim = %v/%v, want it taken again", claimed, err)
	}

	// A request that already produced a task is never claimable: its caller's answer is
	// the task it has.
	task := fx.task(t, db, project)
	linked := newThread("claim-linked")
	if _, err := repo.UpdateThread(ctx, linked.ID, maildom.ThreadPatch{TaskID: &task}); err != nil {
		t.Fatalf("link the task: %v", err)
	}
	if claimed, err := repo.ClaimTaskCreation(ctx, linked.ID); err != nil || claimed {
		t.Fatalf("claim on a linked request = %v/%v, want it refused", claimed, err)
	}

	// And a row that is not there loses the claim rather than reporting one: the service
	// reads the thread first, so this only ever means the request vanished underneath it.
	if claimed, err := repo.ClaimTaskCreation(ctx, uuid.New()); err != nil || claimed {
		t.Fatalf("claim on a missing request = %v/%v, want it refused", claimed, err)
	}
}
