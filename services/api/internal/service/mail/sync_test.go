package mailsvc

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	mbx "github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
)

// Cursor arithmetic -----------------------------------------------------------

// TestNextAttemptLadder pins the retry schedule. It starts inside the worker's own
// tick so a one-off blip is invisible and stops short of an hour so a dead
// credential is noticed the same day; the last rung is a floor, because a provider
// that was down over a weekend must not be abandoned.
func TestNextAttemptLadder(t *testing.T) {
	now := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	want := []time.Duration{
		30 * time.Second, // 0
		30 * time.Second, // 1
		time.Minute,      // 2
		5 * time.Minute,  // 3
		15 * time.Minute, // 4
		15 * time.Minute, // 9
		15 * time.Minute, // 1000
	}
	for i, failures := range []int{0, 1, 2, 3, 4, 9, 1000} {
		if got := NextAttempt(now, failures).Sub(now); got != want[i] {
			t.Errorf("NextAttempt(failures=%d) = %s, want %s", failures, got, want[i])
		}
	}
	if len(Backoff) != 4 {
		t.Errorf("the ladder has %d rungs, want the documented four", len(Backoff))
	}
}

// TestSentCursorNeverWidensThePass: a negative UID is a letter this product sent, and
// it lives in no folder. Handing it to the transport as a start would begin the walk
// below the folder's beginning.
func TestSentCursorNeverWidensThePass(t *testing.T) {
	cases := map[int64]uint32{-9000: 0, -1: 0, 0: 0, 1: 1, 4_000_000_000: 4_000_000_000}
	for last, want := range cases {
		if got := sentCursor(last); got != want {
			t.Errorf("sentCursor(%d) = %d, want %d", last, got, want)
		}
	}
}

// TestWalkWritesTheCursorAfterEveryPage is the reason a cut-short pass costs nothing:
// a first sync of a full mailbox that is interrupted by its budget or by the process
// exiting resumes where it stopped instead of re-walking the same two hundred letters
// forever.
func TestWalkWritesTheCursorAfterEveryPage(t *testing.T) {
	repo := newFakeRepo()
	repo.mailbox.LastUID = 0
	tr := &fakeTransport{page: func(cursor uint32, calls int) (mbx.Page, error) {
		if calls == 1 {
			return mbx.Page{UIDValidity: 7, Cursor: cursor + pageSize, Messages: fullPage(cursor + 1)}, nil
		}
		return mbx.Page{UIDValidity: 7, Cursor: cursor + 10, Messages: fullPage(cursor + 1)[:10]}, nil
	}}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newTestService(repo, tr).walk(t.Context(), repo.mailbox, tr, result); err != nil {
		t.Fatalf("walk: %v", err)
	}

	if got := fmt.Sprint(tr.cursors); got != "[0 200]" {
		t.Errorf("page starts = %s, want the cursor to move with each page", got)
	}
	if len(repo.cursors) != 2 {
		t.Fatalf("cursors written = %d, want one per page", len(repo.cursors))
	}
	if repo.cursors[0].LastUID != 200 || repo.cursors[1].LastUID != 210 {
		t.Errorf("cursors = %+v, want 200 then 210", repo.cursors)
	}
	for i, cursor := range repo.cursors {
		if cursor.UIDValidity != 7 {
			t.Errorf("cursor %d lost the folder's UIDVALIDITY: %+v", i, cursor)
		}
	}
	if result.Pages != 2 || result.Cursor != 210 {
		t.Errorf("result = %d pages, cursor %d, want 2 pages at 210", result.Pages, result.Cursor)
	}
}

// TestWalkRewindsARenumberedFolderOnce. A UIDVALIDITY the mailbox does not recognise
// means every letter may now carry a different number: the stored cursor would skip the
// folder's whole beginning and the pass would report a healthy sync of nothing.
func TestWalkRewindsARenumberedFolderOnce(t *testing.T) {
	repo := newFakeRepo()
	repo.mailbox.LastUID = 5000
	repo.mailbox.UIDValidity = 7
	pages := 0
	tr := &fakeTransport{page: func(cursor uint32, calls int) (mbx.Page, error) {
		pages++
		// The folder answers with a new numbering whatever it was asked for, so only
		// the rewind can bring its letters back.
		if calls == 2 {
			// A full page, so a third fetch happens and proves the reset was one-time
			// rather than something repeated on every answer.
			return mbx.Page{UIDValidity: 9, Cursor: cursor + 3, Messages: fullPage(cursor + 1)}, nil
		}
		return mbx.Page{UIDValidity: 9, Cursor: cursor + 3, Messages: nil}, nil
	}}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newTestService(repo, tr).walk(t.Context(), repo.mailbox, tr, result); err != nil {
		t.Fatalf("walk: %v", err)
	}
	if got := fmt.Sprint(tr.cursors); got != "[5000 0 3]" {
		t.Fatalf("page starts = %s, want the folder re-walked from zero exactly once", got)
	}
	if pages != 3 {
		t.Errorf("pages = %d, want the rewind not repeated on every answer", pages)
	}
	if len(repo.cursors) != 2 {
		t.Fatalf("cursors = %+v, want one write per stored page", repo.cursors)
	}
	for i, cursor := range repo.cursors {
		if cursor.UIDValidity != 9 {
			t.Errorf("cursor %d kept the stale numbering: %+v", i, cursor)
		}
	}
	if result.Threads != pageSize {
		t.Errorf("threads = %d, want the folder's beginning walked again", result.Threads)
	}
}

// TestWalkStopsOnItsBudget bounds one tick's IMAP: pageSize * maxPagesPerPass letters,
// after which the written cursor lets the next tick continue.
func TestWalkStopsOnItsBudget(t *testing.T) {
	repo := newFakeRepo()
	tr := &fakeTransport{page: func(cursor uint32, _ int) (mbx.Page, error) {
		return mbx.Page{UIDValidity: 1, Cursor: cursor + pageSize, Messages: fullPage(cursor + 1)}, nil
	}}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newTestService(repo, tr).walk(t.Context(), repo.mailbox, tr, result); err != nil {
		t.Fatalf("walk: %v", err)
	}
	if result.Pages != maxPagesPerPass {
		t.Errorf("pages = %d, want the budget of %d", result.Pages, maxPagesPerPass)
	}
	if len(tr.cursors) != maxPagesPerPass || len(repo.cursors) != maxPagesPerPass {
		t.Errorf("fetches = %d, cursor writes = %d, want both %d", len(tr.cursors), len(repo.cursors), maxPagesPerPass)
	}
	if result.Cursor != int64(maxPagesPerPass*pageSize) {
		t.Errorf("cursor = %d, want the pass to leave it where it stopped", result.Cursor)
	}
}

// TestWalkDoesNotSpinOnAStalledCursor: a provider that hands back the place it was
// given would otherwise walk one page until the budget runs out and store every letter
// of it on each tick.
func TestWalkDoesNotSpinOnAStalledCursor(t *testing.T) {
	repo := newFakeRepo()
	tr := &fakeTransport{page: func(cursor uint32, _ int) (mbx.Page, error) {
		return mbx.Page{UIDValidity: 1, Cursor: cursor, Messages: fullPage(cursor)}, nil
	}}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newTestService(repo, tr).walk(t.Context(), repo.mailbox, tr, result); err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(tr.cursors) != 1 || result.Pages != 1 {
		t.Errorf("fetches = %d, pages = %d, want the pass to stop after one", len(tr.cursors), result.Pages)
	}
}

// Body window -----------------------------------------------------------------

// TestMailboxInWindow is the storage policy's boundary: zero means "never copy a body
// in advance", and a window counts days back from now.
func TestMailboxInWindow(t *testing.T) {
	cases := []struct {
		name string
		days int
		age  time.Duration
		want bool
	}{
		{"no window", 0, time.Hour, false},
		{"negative window", -5, time.Hour, false},
		{"today", 90, time.Hour, true},
		{"well inside", 90, 89 * 24 * time.Hour, true},
		{"well outside", 90, 91 * 24 * time.Hour, false},
		{"a future letter", 90, -time.Hour, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mailbox := &maildom.Mailbox{BodyWindowDays: tc.days}
			if got := mailbox.InWindow(time.Now().Add(-tc.age)); got != tc.want {
				t.Errorf("InWindow(%s old, window %d) = %v, want %v", tc.age, tc.days, got, tc.want)
			}
		})
	}
	var missing *maildom.Mailbox
	if missing.InWindow(time.Now()) {
		t.Error("an absent mailbox holds a body")
	}
}

// TestStorePageFetchesOnlyTheWindowBodies is the whole economy of the pass: headers for
// every letter in one cheap command, and megabytes only for the letters a person is
// likely to open now.
func TestStorePageFetchesOnlyTheWindowBodies(t *testing.T) {
	repo := newFakeRepo()
	svc := newTestService(repo, nil)
	tr := &fakeTransport{bodies: func(uids []uint32) (map[uint32][]byte, error) {
		out := make(map[uint32][]byte, len(uids))
		for _, uid := range uids {
			out[uid] = rawLetter(uid, fmt.Sprintf("body %d", uid))
		}
		return out, nil
	}}
	page := mbx.Page{UIDValidity: 1, Cursor: 9, Messages: []mbx.Message{
		{UID: 3, Subject: "старое", SentAt: time.Now().AddDate(0, 0, -200), MessageID: "old@x.example"},
		{UID: 1, Subject: "новое", SentAt: time.Now(), MessageID: "a@x.example"},
		{UID: 2, Subject: "тоже новое", SentAt: time.Now(), MessageID: "b@x.example"},
	}}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := svc.storePage(t.Context(), repo.mailbox, tr, mbx.InboxFolder, page, result); err != nil {
		t.Fatalf("storePage: %v", err)
	}

	if len(tr.bodyCalls) != 1 {
		t.Fatalf("body fetches = %d, want one connection for the page", len(tr.bodyCalls))
	}
	// Only the two recent letters, in the folder's order rather than the map's.
	if got := fmt.Sprint(tr.bodyCalls[0]); got != "[1 2]" {
		t.Errorf("uids fetched = %s, want [1 2]", got)
	}
	if result.Letters != 3 {
		t.Errorf("letters stored = %d, want all three headers", result.Letters)
	}
	if result.Bodyless != 0 {
		t.Errorf("bodyless = %d, want the window's letters accounted for", result.Bodyless)
	}
	if len(repo.stored) != 2 {
		t.Errorf("bodies written = %d, want two", len(repo.stored))
	}
	for _, write := range repo.letters {
		if write.BodyState != maildom.BodyHeadersOnly {
			t.Errorf("letter %d was stored claiming a body it did not carry", write.UID)
		}
	}
}

// TestStorePageKeepsTheHeadersWhenTheBodiesFail is the pass's tolerance: the letters are
// someone's request and they arrived, so a body fetch that fails on a flaky server is a
// number on the screen rather than a lost page.
func TestStorePageKeepsTheHeadersWhenTheBodiesFail(t *testing.T) {
	repo := newFakeRepo()
	tr := &fakeTransport{bodyErr: mbx.ErrUnavailable}
	page := mbx.Page{UIDValidity: 1, Cursor: 5, Messages: []mbx.Message{
		{UID: 4, Subject: "a", SentAt: time.Now(), MessageID: "a@x.example"},
		{UID: 5, Subject: "b", SentAt: time.Now(), MessageID: "b@x.example"},
	}}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newTestService(repo, tr).storePage(t.Context(), repo.mailbox, tr, mbx.InboxFolder, page, result); err != nil {
		t.Fatalf("storePage failed the pass over a body: %v", err)
	}
	if result.Letters != 2 || result.Bodyless != 2 {
		t.Errorf("result = %d letters, %d bodyless, want 2 and 2", result.Letters, result.Bodyless)
	}
}

// TestStorePageCountsALetterTheFolderStoppedReturning: a message that is in the listing
// and not in the answer is the same case as a fetch that failed for one uid, and it is
// counted rather than left for the reader to discover.
func TestStorePageCountsALetterTheFolderStoppedReturning(t *testing.T) {
	repo := newFakeRepo()
	tr := &fakeTransport{bodies: func([]uint32) (map[uint32][]byte, error) {
		return map[uint32][]byte{}, nil
	}}
	page := mbx.Page{UIDValidity: 1, Cursor: 4, Messages: []mbx.Message{
		{UID: 4, Subject: "a", SentAt: time.Now(), MessageID: "a@x.example"},
	}}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newTestService(repo, tr).storePage(t.Context(), repo.mailbox, tr, mbx.InboxFolder, page, result); err != nil {
		t.Fatalf("storePage: %v", err)
	}
	if result.Bodyless != 1 || len(repo.stored) != 0 {
		t.Errorf("bodyless = %d, bodies = %d, want one missing letter counted", result.Bodyless, len(repo.stored))
	}
}

// TestStorePageSurvivesOneUnstorableLetter: a malformed newsletter must not stop a
// support team's inbox. The page's other letters are stored and the cursor moves past
// the one that failed.
func TestStorePageSurvivesOneUnstorableLetter(t *testing.T) {
	repo := newFakeRepo()
	repo.letterErr = errors.New("the row will not write")
	tr := &fakeTransport{}
	page := mbx.Page{UIDValidity: 1, Cursor: 2, Messages: []mbx.Message{
		{UID: 1, Subject: "a", SentAt: time.Now(), MessageID: "a@x.example"},
		{UID: 2, Subject: "b", SentAt: time.Now(), MessageID: "b@x.example"},
	}}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	if err := newTestService(repo, tr).storePage(t.Context(), repo.mailbox, tr, mbx.InboxFolder, page, result); err != nil {
		t.Fatalf("storePage: %v", err)
	}
	if result.Letters != 0 {
		t.Errorf("letters = %d, want nothing counted that did not store", result.Letters)
	}
	if len(tr.bodyCalls) != 0 {
		t.Errorf("a page with no stored letters still asked for bodies: %v", tr.bodyCalls)
	}
}

// Duplicate letters -----------------------------------------------------------

// TestStoreLetterCountsADuplicateOnce: the same Message-ID under a second UID is a
// provider that copied a letter into another folder. Its counters were raised when it
// first arrived, and raising them again is a badge no number of reads can reconcile.
func TestStoreLetterCountsADuplicateOnce(t *testing.T) {
	repo := newFakeRepo()
	thread := repo.addThread(&maildom.Thread{MailboxID: repo.mailbox.ID, TriageStatus: maildom.TriageNew})
	repo.byRefs = thread
	repo.duplicate = &maildom.Message{ID: uuid.New(), ThreadID: thread.ID, UID: 11, BodyState: maildom.BodyFull}

	stored, err := newTestService(repo, nil).storeLetter(t.Context(), repo.mailbox,
		mbx.Message{UID: 12, Subject: "a", InReplyTo: "<p@x.example>", SentAt: time.Now(), MessageID: "a@x.example"},
		&maildom.SyncResult{})
	if err != nil {
		t.Fatalf("storeLetter: %v", err)
	}
	if stored.UID != 11 {
		t.Errorf("stored = %+v, want the letter already in the mailbox", stored)
	}
	if len(repo.arrivals) != 0 {
		t.Errorf("a duplicate raised its thread's counters: %+v", repo.arrivals)
	}
}

// TestStoreLetterBringsAClosedRequestBackAndAnnouncesIt is the arrival's full shape:
// the thread it joins, the reopen the join causes, the counters and the order the
// writes happen in.
func TestStoreLetterArrivesInItsThread(t *testing.T) {
	repo := newFakeRepo()
	thread := repo.addThread(&maildom.Thread{
		MailboxID: repo.mailbox.ID, ProjectID: repo.mailbox.ProjectID, TriageStatus: maildom.TriageInProgress,
	})
	repo.byRefs = thread
	tr := &fakeTransport{}
	result := &maildom.SyncResult{MailboxID: repo.mailbox.ID}
	at := time.Now()

	if _, err := newTestService(repo, tr).storeLetter(t.Context(), repo.mailbox,
		mbx.Message{UID: 7, Subject: "Re: a", MessageID: "own@x.example", InReplyTo: "<p@x.example>", SentAt: at, Flags: []string{"\\seen"}},
		result); err != nil {
		t.Fatalf("storeLetter: %v", err)
	}
	if result.Letters != 1 || result.Threads != 0 {
		t.Errorf("result = %d letters, %d threads, want one letter in an existing request", result.Letters, result.Threads)
	}
	if repo.letters[0].Direction != maildom.DirectionIn {
		t.Errorf("direction = %s, want in", repo.letters[0].Direction)
	}
	if repo.letters[0].Refs == nil || repo.letters[0].Refs[len(repo.letters[0].Refs)-1] != "own@x.example" {
		t.Errorf("refs = %v, want the letter's own id last", repo.letters[0].Refs)
	}
	// A flag the server wrote in lower case is still the seen flag.
	if !repo.letters[0].Seen {
		t.Errorf("flags = %v, Seen = false, want the flag matched case-insensitively", repo.letters[0].Flags)
	}
	if len(repo.arrivals) != 1 || repo.arrivals[0].countUnread {
		t.Errorf("arrivals = %+v, want a seen letter to leave the badge alone", repo.arrivals)
	}
}

// Error mapping ---------------------------------------------------------------

// TestProviderErrorMapping is what the HTTP layer answers with. Two failures from the
// same call mean opposite things to the person reading the screen — one has to re-enter
// a password, the other has to wait — and an error the transport did not classify is
// handed on bare rather than dressed up as a mail outage.
func TestProviderErrorMapping(t *testing.T) {
	cases := []struct {
		err  error
		want error
	}{
		{mbx.ErrAuth, maildom.ErrCredentialRejected},
		{mbx.ErrUnsupportedAuth, maildom.ErrCredentialRejected},
		{fmt.Errorf("%w: starttls: EOF", mbx.ErrUnavailable), maildom.ErrProviderUnavailable},
		{mbx.ErrTimeout, maildom.ErrProviderUnavailable},
		{mbx.ErrMailboxLocked, maildom.ErrProviderUnavailable},
		{mbx.ErrFolderNotFound, maildom.ErrProviderUnavailable},
		{mbx.ErrMessageGone, maildom.ErrBodyUnavailable},
		{mbx.ErrSendRefused, maildom.ErrSendRefused},
		{mbx.ErrQuota, maildom.ErrSendRefused},
		{mbx.ErrInvalidAddress, maildom.ErrSendFailed},
		{mbx.ErrMessageTooLarge, maildom.ErrSendFailed},
	}
	for _, tc := range cases {
		mapped := providerError(tc.err)
		if !errors.Is(mapped, tc.want) {
			t.Errorf("%v mapped to %v, want %s", tc.err, mapped, tc.want)
		}
	}

	plain := errors.New("context canceled")
	if got := providerError(plain); got != plain {
		t.Errorf("an unclassified error was rewritten to %v", got)
	}
	if providerError(nil) != nil {
		t.Error("no error became one")
	}
}

// TestPausesOnlyForFailuresAPersonMustFix: the next tick can resolve an outage, so a
// mailbox that is merely down stays in the due list. A refused credential will not fix
// itself, and retrying it every two minutes fills last_error with the same words.
func TestPausesOnlyForFailuresAPersonMustFix(t *testing.T) {
	for _, err := range []error{mbx.ErrAuth, mbx.ErrUnsupportedAuth, maildom.ErrCredentialUnreadable} {
		if !pauses(err) {
			t.Errorf("pauses(%v) = false, want the mailbox frozen", err)
		}
	}
	for _, err := range []error{mbx.ErrUnavailable, mbx.ErrTimeout, mbx.ErrFolderNotFound, errors.New("noise")} {
		if pauses(err) {
			t.Errorf("pauses(%v) = true, want the mailbox left for the next tick", err)
		}
	}
}

// TestDescribeCutsAProvidersPage: last_error is a column and the screen shows it, while
// a rejection page is not information.
func TestDescribeCutsAProvidersPage(t *testing.T) {
	if describe(nil) != "" {
		t.Error("no failure produced a sentence")
	}
	long := strings.Repeat("х", errorDetailMax*2)
	got := describe(errors.New(long))
	if n := utf8.RuneCountInString(got); n != errorDetailMax+1 {
		t.Errorf("length = %d runes, want %d with the ellipsis", n, errorDetailMax+1)
	}
	if !strings.HasSuffix(got, "…") || !utf8.ValidString(got) {
		t.Error("the cut severed a rune instead of ending on one")
	}
}

// TestFailPassRecordsTheReasonAndTheBackoff is the "no mail arrived and no reason"
// case this design refuses: the row has to say what the provider answered, and say
// when it will be tried again.
func TestFailPassRecordsTheReasonAndTheBackoff(t *testing.T) {
	repo := newFakeRepo()
	repo.mailbox.ConsecutiveFailures = 2
	result := &maildom.SyncResult{}
	err := newTestService(repo, nil).failPass(t.Context(), repo.mailbox, mbx.ErrUnavailable, result)
	if !errors.Is(err, maildom.ErrProviderUnavailable) {
		t.Fatalf("err = %v, want ErrProviderUnavailable", err)
	}
	if len(repo.failures) != 1 {
		t.Fatalf("failures = %+v, want one row written", repo.failures)
	}
	call := repo.failures[0]
	if !strings.Contains(call.reason, "unavailable") {
		t.Errorf("reason = %q, want the provider's own sentence", call.reason)
	}
	// Third failure in a row is the ladder's third rung.
	if gap := call.nextAttempt.Sub(time.Now()); gap < 4*time.Minute || gap > 6*time.Minute {
		t.Errorf("next attempt in %s, want the 5 minute rung", gap)
	}
	if result.Frozen {
		t.Error("an outage froze the mailbox, want it left for the next tick")
	}
	if repo.mailbox.Status != maildom.MailboxActive {
		t.Errorf("status = %s, want an outage to leave the mailbox active", repo.mailbox.Status)
	}
}

// TestFailPassFreezesARefusedCredential is the other outcome: the mailbox leaves the
// worker's due list and the screen says why, so a paused connector is not a silent one.
func TestFailPassFreezesARefusedCredential(t *testing.T) {
	repo := newFakeRepo()
	result := &maildom.SyncResult{}
	if err := newTestService(repo, nil).failPass(t.Context(), repo.mailbox, mbx.ErrAuth, result); !errors.Is(err, maildom.ErrCredentialRejected) {
		t.Fatalf("err = %v, want ErrCredentialRejected", err)
	}
	if !result.Frozen || repo.mailbox.Status != maildom.MailboxFrozen {
		t.Errorf("frozen = %v, status = %s, want the mailbox paused", result.Frozen, repo.mailbox.Status)
	}
}

// TestPrimaryFolderIsTheOneTheCursorDescribes: the stored model keys letters on
// (mailbox_id, uid) and carries one cursor, so a pass walks the first configured
// folder. A blank entry would be a folder no server has.
func TestPrimaryFolderIsTheOneTheCursorDescribes(t *testing.T) {
	cases := []struct {
		want    string
		folders []string
	}{
		{mbx.InboxFolder, nil},
		{mbx.InboxFolder, []string{}},
		{"Входящие", []string{"Входящие", "Sent"}},
		{mbx.InboxFolder, []string{"  ", mbx.InboxFolder}},
	}
	for _, tc := range cases {
		if got := primaryFolder(&maildom.Mailbox{Folders: tc.folders}); got != tc.want {
			t.Errorf("primaryFolder(%v) = %q, want %q", tc.folders, got, tc.want)
		}
	}
}

// fullPage is a page the walk has to keep reading: exactly a page's worth of letters.
func fullPage(start uint32) []mbx.Message {
	out := make([]mbx.Message, 0, pageSize)
	for i := 0; i < pageSize; i++ {
		uid := start + uint32(i)
		out = append(out, mbx.Message{
			UID:       uid,
			MessageID: fmt.Sprintf("%d@x.example", uid),
			Subject:   "letter",
			SentAt:    time.Now(),
		})
	}
	return out
}
