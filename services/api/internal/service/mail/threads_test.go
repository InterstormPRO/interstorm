package mailsvc

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

// TestRefKeys is the strong matcher's input. Both headers are folded in because a
// client's webmail often writes In-Reply-To and no References, while a forwarded chain
// writes References whose last element is the answered letter; the repository matches
// "holds any of these", so what matters is that neither header is dropped and no
// identifier is looked up twice.
func TestRefKeys(t *testing.T) {
	cases := []struct {
		name      string
		inReplyTo string
		refs      []string
		want      []string
	}{
		{
			name:      "both headers",
			inReplyTo: "<parent@customer.example>",
			refs:      []string{"<first@customer.example>", "<parent@customer.example>"},
			want:      []string{"parent@customer.example", "first@customer.example"},
		},
		{
			name: "only references",
			refs: []string{" a@x.example ", "b@x.example"},
			want: []string{"a@x.example", "b@x.example"},
		},
		{
			name:      "blanks are dropped",
			inReplyTo: "   ",
			refs:      []string{"", "<>", "c@x.example"},
			want:      []string{"c@x.example"},
		},
		{
			name: "nothing to match on",
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := refKeys(tc.inReplyTo, tc.refs)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("refKeys(%q, %v) = %v, want %v", tc.inReplyTo, tc.refs, got, tc.want)
			}
		})
	}
}

// TestThreadRefsAndAncestors is the same identifier list used from the two opposite
// ends: the row keeps the letter's own Message-ID so a reply one level down can find
// it, and the header written on the way out must not name the letter it is in.
func TestThreadRefsAndAncestors(t *testing.T) {
	own := "own@interstorm.example"
	replied := "parent@customer.example"
	chain := []string{"first@customer.example", replied}

	stored := threadRefs(replied, own, chain)
	if strings.Join(stored, ",") != "parent@customer.example,first@customer.example,own@interstorm.example" {
		t.Fatalf("stored refs = %v", stored)
	}

	gone := ancestors(own, append([]string{own}, chain...))
	if strings.Join(gone, ",") != "first@customer.example,"+replied {
		t.Errorf("outbound references = %v, want the chain without the letter's own id", gone)
	}
}

// TestStoredSubject is the cap on a header nobody validated: whitespace folded so the
// list has something to show, and cut on runes rather than bytes so a Cyrillic subject
// cannot be severed mid-letter.
func TestStoredSubject(t *testing.T) {
	if got := storedSubject("  Отчёт   по   заявкам \n"); got != "Отчёт по заявкам" {
		t.Errorf("folded = %q", got)
	}
	long := strings.Repeat("ä", maildom.MaxSubjectLength+50)
	cut := storedSubject(long)
	if len([]rune(cut)) != maildom.MaxSubjectLength {
		t.Errorf("length = %d runes, want %d", len([]rune(cut)), maildom.MaxSubjectLength)
	}
	if !utf8.ValidString(cut) {
		t.Error("the cut severed a rune")
	}
}

// TestWithinSubjectWindow pins that the bound is measured between the two letters and
// not from now. A first sync of an old mailbox walks 2024 letters in 2026: dated
// against the present, every one of them would be outside the window and every one
// would open its own request.
func TestWithinSubjectWindow(t *testing.T) {
	base := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	edge := maildom.SubjectMatchWindow
	cases := []struct {
		name   string
		sentAt time.Time
		want   bool
	}{
		{"same instant", base, true},
		{"a day later", base.AddDate(0, 0, 1), true},
		{"exactly the window", base.Add(edge), true},
		{"one past the window", base.Add(edge + time.Second), false},
		{"a year ahead", base.AddDate(1, 0, 0), false},
		{"exactly the window back", base.Add(-edge), true},
		{"one past it back", base.Add(-edge - time.Second), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := withinSubjectWindow(tc.sentAt, base); got != tc.want {
				t.Errorf("withinSubjectWindow(%s, %s) = %v, want %v", tc.sentAt, base, got, tc.want)
			}
		})
	}
}

// TestResolveThreadPrefersTheHeaders is the matcher's order. A letter that quotes
// another never consults the subject index: "Invoice" is one subject shared by a
// hundred clients, and a wrong join hides a request inside someone else's conversation
// rather than showing an error.
func TestResolveThreadPrefersTheHeaders(t *testing.T) {
	repo := newFakeRepo()
	existing := repo.addThread(&maildom.Thread{
		MailboxID:     repo.mailbox.ID,
		ProjectID:     repo.mailbox.ProjectID,
		TriageStatus:  maildom.TriageInProgress,
		LastMessageAt: time.Now().AddDate(0, 0, -400),
	})
	repo.byRefs = existing

	thread, created, err := newTestService(repo, nil).resolveThread(t.Context(), repo.mailbox,
		"Re: Invoice", "<parent@customer.example>", []string{"<first@customer.example>"},
		time.Now(), false)
	if err != nil {
		t.Fatalf("resolveThread: %v", err)
	}
	if created || thread.ID != existing.ID {
		t.Fatalf("thread = %s (created %v), want the quoted one %s", thread.ID, created, existing.ID)
	}
	if len(repo.subjectSeen) != 0 {
		t.Errorf("the subject matcher ran anyway: %v", repo.subjectSeen)
	}
	if got := repo.refsSeen[0]; strings.Join(got, ",") != "parent@customer.example,first@customer.example" {
		t.Errorf("refs asked with = %v", got)
	}
}

// TestResolveThreadSubjectFallback is the weak matcher and the bound that makes it
// safe to run at all.
func TestResolveThreadSubjectFallback(t *testing.T) {
	svc0 := func() (*fakeRepo, *Service) {
		repo := newFakeRepo()
		return repo, newTestService(repo, nil)
	}
	// far is older than the window, near is inside it.
	near := time.Now().AddDate(0, 0, -10)
	far := time.Now().AddDate(0, 0, -400)

	t.Run("a recent subject joins", func(t *testing.T) {
		repo, svc := svc0()
		repo.bySubject = repo.addThread(&maildom.Thread{LastMessageAt: near, SubjectNorm: "заявка"})
		thread, created, err := svc.resolveThread(t.Context(), repo.mailbox, "Re: Заявка", "", nil, near, false)
		if err != nil {
			t.Fatalf("resolveThread: %v", err)
		}
		if created {
			t.Fatal("created a thread for a letter the window still covers")
		}
		if thread.ID != repo.bySubject.ID {
			t.Errorf("joined the wrong thread")
		}
		if len(repo.subjectSeen) != 1 || repo.subjectSeen[0] != "заявка" {
			t.Errorf("subject key = %v, want the folded one", repo.subjectSeen)
		}
	})

	t.Run("an old one opens its own request", func(t *testing.T) {
		repo, svc := svc0()
		repo.bySubject = repo.addThread(&maildom.Thread{LastMessageAt: far, SubjectNorm: "invoice"})
		at := time.Now()
		thread, created, err := svc.resolveThread(t.Context(), repo.mailbox, "Invoice", "", nil, at, false)
		if err != nil {
			t.Fatalf("resolveThread: %v", err)
		}
		if !created {
			t.Fatal("joined a thread outside the window instead of opening a request")
		}
		if len(repo.created) != 1 || repo.created[0].SubjectNorm != "invoice" {
			t.Fatalf("created = %+v", repo.created)
		}
		// The new request carries the letter's own date, not the clock: a thread
		// created by a 2024 letter has to sort where the letter belongs.
		if !thread.FirstMessageAt.Equal(at) || !thread.LastMessageAt.Equal(at) {
			t.Errorf("dates = %s/%s, want the arrival %s", thread.FirstMessageAt, thread.LastMessageAt, at)
		}
	})

	t.Run("a subject that folds to nothing opens an unkeyed request", func(t *testing.T) {
		repo, svc := svc0()
		thread, created, err := svc.resolveThread(t.Context(), repo.mailbox, "Re: Re:", "", nil, time.Now(), false)
		if err != nil {
			t.Fatalf("resolveThread: %v", err)
		}
		if !created || thread.SubjectNorm != "" {
			t.Fatalf("created = %v, norm = %q", created, thread.SubjectNorm)
		}
		if len(repo.subjectSeen) != 0 {
			t.Errorf("an empty key was still looked up: %v", repo.subjectSeen)
		}
	})

	t.Run("a repository failure is not a miss", func(t *testing.T) {
		repo, svc := svc0()
		boom := errors.New("connection reset")
		repo.byRefsErr = boom
		if _, _, err := svc.resolveThread(t.Context(), repo.mailbox, "t", "<a@x.example>", nil, time.Now(), false); !errors.Is(err, boom) {
			t.Errorf("refs failure = %v, want it handed back", err)
		}
		repo.byRefsErr = nil
		repo.bySubjectErr = boom
		if _, _, err := svc.resolveThread(t.Context(), repo.mailbox, "t", "", nil, time.Now(), false); !errors.Is(err, boom) {
			t.Errorf("subject failure = %v, want it handed back", err)
		}
	})
}

// TestResolveThreadStoresAnAutoReplyButDoesNotAskForAnAnswer is the classifier's other
// half: the letter belongs to the conversation and is shown, and it arrives skipped so
// the triage counter says nothing is owed.
func TestResolveThreadStoresAnAutoReplyButDoesNotAskForAnAnswer(t *testing.T) {
	repo := newFakeRepo()
	_, created, err := newTestService(repo, nil).resolveThread(t.Context(), repo.mailbox,
		"Out of office", "", nil, time.Now(), true)
	if err != nil {
		t.Fatalf("resolveThread: %v", err)
	}
	if !created {
		t.Fatal("an auto-reply with no thread to join opened nothing")
	}
	if repo.created[0].TriageStatus != maildom.TriageSkipped {
		t.Errorf("status = %s, want skipped", repo.created[0].TriageStatus)
	}
}

// TestListThreadsClampsThePage is the read bound: a mailbox with years of letters must
// not be walkable in one request, and a caller that sends nothing still gets a page.
func TestListThreadsClampsThePage(t *testing.T) {
	cases := []struct {
		name       string
		limit      int
		offset     int
		wantLimit  int
		wantOffset int
	}{
		{"unset page", 0, 0, maildom.DefaultThreadPageSize, 0},
		{"negative page", -5, 0, maildom.DefaultThreadPageSize, 0},
		{"oversized page", 10_000, 0, maildom.MaxThreadPageSize, 0},
		{"page inside the bound", 20, 40, 20, 40},
		{"negative cursor", 20, -1, 20, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeRepo()
			_, err := newTestService(repo, nil).ListThreads(t.Context(), maildom.ThreadFilter{
				ProjectID: uuid.New(), Limit: tc.limit, Offset: tc.offset,
			})
			if err != nil {
				t.Fatalf("ListThreads: %v", err)
			}
			got := repo.filters[0]
			if got.Limit != tc.wantLimit || got.Offset != tc.wantOffset {
				t.Errorf("page = %d/%d, want %d/%d", got.Limit, got.Offset, tc.wantLimit, tc.wantOffset)
			}
		})
	}
}

// TestGetThreadCountsTheLettersStillMissingTheirBody is the window's read side: the
// screen says "3 letters have no body yet" from this number, and it is computed from
// the stored rows rather than from the mailbox's age.
func TestGetThreadCountsTheLettersStillMissingTheirBody(t *testing.T) {
	repo := newFakeRepo()
	repo.mailbox.CredentialSecret = "sealed-password"
	repo.mailbox.HasCredential = true
	thread := repo.addThread(&maildom.Thread{MailboxID: repo.mailbox.ID, ProjectID: repo.mailbox.ProjectID})
	repo.messages = []*maildom.Message{
		{ID: uuid.New(), BodyState: maildom.BodyFull},
		{ID: uuid.New(), BodyState: maildom.BodyHeadersOnly},
		{ID: uuid.New(), BodyState: maildom.BodyHeadersOnly},
	}

	detail, err := newTestService(repo, nil).GetThread(t.Context(), thread.ID)
	if err != nil {
		t.Fatalf("GetThread: %v", err)
	}
	if detail.BodyPending != 2 {
		t.Errorf("BodyPending = %d, want 2", detail.BodyPending)
	}
	// The sealed credential never leaves the process, and a thread detail is rendered
	// for anyone with mail:read. The address and the fact a credential exists stay.
	if detail.Mailbox == nil || detail.Mailbox.CredentialSecret != "" {
		t.Errorf("the detail carries a credential: %+v", detail.Mailbox)
	}
	if !detail.Mailbox.HasCredential || detail.Mailbox.Email != "support@interstorm.example" {
		t.Errorf("the detail lost the mailbox the screen shows: %+v", detail.Mailbox)
	}
}

// TestGetThreadSurvivesAVanishedMailbox: deleting a mailbox cascades its threads, so a
// row whose mailbox went between the two reads is a race rather than an error worth
// hiding the letters for.
func TestGetThreadSurvivesAVanishedMailbox(t *testing.T) {
	repo := newFakeRepo()
	thread := repo.addThread(&maildom.Thread{MailboxID: repo.mailbox.ID})
	repo.mailbox = nil
	detail, err := newTestService(repo, nil).GetThread(t.Context(), thread.ID)
	if err != nil {
		t.Fatalf("GetThread: %v", err)
	}
	if detail.Mailbox != nil {
		t.Errorf("mailbox = %+v, want none", detail.Mailbox)
	}
}

// TestMarkThreadSeenReportsAMissingThread keeps the badge route's answer honest: the
// route is gated on mail:read, and a thread nobody can find has to say so rather than
// report that the badge was cleared.
func TestMarkThreadSeenReportsAMissingThread(t *testing.T) {
	repo := newFakeRepo()
	if err := newTestService(repo, nil).MarkThreadSeen(t.Context(), uuid.New()); !errors.Is(err, maildom.ErrThreadNotFound) {
		t.Fatalf("err = %v, want ErrThreadNotFound", err)
	}

	thread := repo.addThread(&maildom.Thread{TriageStatus: maildom.TriageNew, UnreadCount: 3})
	if err := newTestService(repo, nil).MarkThreadSeen(t.Context(), thread.ID); err != nil {
		t.Fatalf("MarkThreadSeen: %v", err)
	}
	// The badge is the repository's single recomputing statement, not a patch this
	// package guesses at: a delta would lose a letter that arrived between the writes.
	if len(repo.seen) != 1 || len(repo.updates) != 0 {
		t.Errorf("seen = %v, updates = %+v, want the one counter recomputing write", repo.seen, repo.updates)
	}
}
