package mailsvc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	mbx "github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
)

// The doubles one mail service is tested with. Both embed their interface, so an
// unimplemented method panics at the call site instead of answering with a zero
// the test would silently accept: a pass that started reaching for a column nobody
// modelled has to fail loudly rather than pass.

// fakeRepo is the persistence port. It keeps what a caller wrote rather than
// guessing what it would have stored, because every assertion below is about which
// write a decision produced.
type fakeRepo struct {
	maildom.Repository

	mailbox *maildom.Mailbox
	threads map[uuid.UUID]*maildom.Thread

	// Thread matching's answers, and what the matcher was asked with.
	byRefs       *maildom.Thread
	byRefsErr    error
	bySubject    *maildom.Thread
	bySubjectErr error
	refsSeen     [][]string
	subjectSeen  []string
	created      []maildom.ThreadWrite

	updates   []updateCall
	letters   []maildom.MessageWrite
	duplicate *maildom.Message
	// known is the row a re-sync found already on file: set, and UpsertMessage answers
	// "not new" with it, which is the other repository outcome storeLetter branches on.
	known     *maildom.Message
	letterErr error
	arrivals  []arrivalCall
	cursors   []maildom.SyncCursor
	failures  []failCall
	filters   []maildom.ThreadFilter
	stored    []bodyCall
	messages  []*maildom.Message
	seen      []uuid.UUID
}

type updateCall struct {
	id    uuid.UUID
	patch maildom.ThreadPatch
}

type arrivalCall struct {
	threadID    uuid.UUID
	at          time.Time
	countUnread bool
}

type failCall struct {
	reason      string
	nextAttempt time.Time
}

type bodyCall struct {
	id   uuid.UUID
	text string
	html string
}

func newFakeRepo() *fakeRepo {
	project := uuid.New()
	return &fakeRepo{
		mailbox: &maildom.Mailbox{
			ID:             uuid.New(),
			ProjectID:      &project,
			Provider:       maildom.ProviderYandex360,
			Email:          "support@interstorm.example",
			AuthKind:       maildom.AuthAppPassword,
			Folders:        []string{mbx.InboxFolder},
			BodyWindowDays: 90,
			Status:         maildom.MailboxActive,
			AllowSend:      true,
		},
		threads: map[uuid.UUID]*maildom.Thread{},
	}
}

// addThread files a request so UpdateThread and GetThread can find it again.
func (f *fakeRepo) addThread(t *maildom.Thread) *maildom.Thread {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	f.threads[t.ID] = t
	return t
}

func (f *fakeRepo) GetMailbox(context.Context, uuid.UUID) (*maildom.Mailbox, error) {
	if f.mailbox == nil {
		return nil, maildom.ErrNotFound
	}
	return f.mailbox, nil
}

func (f *fakeRepo) FindThreadByRefs(_ context.Context, _ uuid.UUID, refs []string) (*maildom.Thread, error) {
	f.refsSeen = append(f.refsSeen, refs)
	if f.byRefsErr != nil {
		return nil, f.byRefsErr
	}
	if f.byRefs == nil {
		return nil, maildom.ErrNotFound
	}
	return f.byRefs, nil
}

func (f *fakeRepo) FindThreadBySubject(_ context.Context, _ uuid.UUID, norm string) (*maildom.Thread, error) {
	f.subjectSeen = append(f.subjectSeen, norm)
	if f.bySubjectErr != nil {
		return nil, f.bySubjectErr
	}
	if f.bySubject == nil {
		return nil, maildom.ErrNotFound
	}
	return f.bySubject, nil
}

func (f *fakeRepo) CreateThread(_ context.Context, w maildom.ThreadWrite) (*maildom.Thread, error) {
	f.created = append(f.created, w)
	return f.addThread(&maildom.Thread{
		MailboxID:      w.MailboxID,
		ProjectID:      w.ProjectID,
		Subject:        w.Subject,
		SubjectNorm:    w.SubjectNorm,
		TriageStatus:   w.TriageStatus,
		FirstMessageAt: w.FirstMessageAt,
		LastMessageAt:  w.LastMessageAt,
	}), nil
}

// UpdateThread applies the patch to the filed row and answers with a copy of it, so
// a test sees the state the caller ended with rather than the fields it set.
func (f *fakeRepo) UpdateThread(_ context.Context, id uuid.UUID, patch maildom.ThreadPatch) (*maildom.Thread, error) {
	f.updates = append(f.updates, updateCall{id: id, patch: patch})
	current, ok := f.threads[id]
	if !ok {
		return nil, maildom.ErrNotFound
	}
	out := *current
	if patch.TriageStatus != nil {
		out.TriageStatus = *patch.TriageStatus
	}
	if patch.ResolutionReason != nil {
		out.ResolutionReason = *patch.ResolutionReason
	}
	if patch.TaskID != nil {
		task := *patch.TaskID
		out.TaskID = &task
	}
	if patch.AssigneeID != nil {
		assignee := *patch.AssigneeID
		out.AssigneeID = &assignee
	}
	if patch.LastMessageAt != nil {
		out.LastMessageAt = *patch.LastMessageAt
	}
	if patch.MessageCount != nil {
		out.MessageCount = *patch.MessageCount
	}
	if patch.UnreadCount != nil {
		out.UnreadCount = *patch.UnreadCount
	}
	f.threads[id] = &out
	return &out, nil
}

func (f *fakeRepo) GetThread(_ context.Context, id uuid.UUID) (*maildom.Thread, error) {
	thread, ok := f.threads[id]
	if !ok {
		return nil, maildom.ErrNotFound
	}
	return thread, nil
}

// UpsertMessage answers "new row" unless a duplicate was configured, which is the
// one repository outcome the service has a branch for.
func (f *fakeRepo) UpsertMessage(_ context.Context, w maildom.MessageWrite) (*maildom.Message, bool, error) {
	f.letters = append(f.letters, w)
	if f.letterErr != nil {
		return nil, false, f.letterErr
	}
	if f.duplicate != nil {
		return nil, false, maildom.ErrMessageDuplicate
	}
	if f.known != nil {
		return f.known, false, nil
	}
	message := &maildom.Message{
		ID:             uuid.New(),
		ThreadID:       w.ThreadID,
		MailboxID:      w.MailboxID,
		UID:            w.UID,
		MessageID:      w.MessageID,
		Direction:      w.Direction,
		FromAddr:       w.FromAddr,
		Subject:        w.Subject,
		SentAt:         w.SentAt,
		BodyState:      w.BodyState,
		IsAutoSender:   w.AutoSender,
		HasAttachments: w.HasAttach,
	}
	return message, true, nil
}

func (f *fakeRepo) FindMessageByMessageID(context.Context, uuid.UUID, string) (*maildom.Message, error) {
	return f.duplicate, nil
}

func (f *fakeRepo) RecordArrival(_ context.Context, threadID uuid.UUID, at time.Time, countUnread bool) error {
	f.arrivals = append(f.arrivals, arrivalCall{threadID: threadID, at: at, countUnread: countUnread})
	return nil
}

func (f *fakeRepo) RecordSyncSuccess(_ context.Context, _ uuid.UUID, cursor maildom.SyncCursor) error {
	f.cursors = append(f.cursors, cursor)
	return nil
}

func (f *fakeRepo) RecordSyncFailure(_ context.Context, _ uuid.UUID, reason string, nextAttempt time.Time) error {
	f.failures = append(f.failures, failCall{reason: reason, nextAttempt: nextAttempt})
	return nil
}

func (f *fakeRepo) SetMailboxStatus(_ context.Context, _ uuid.UUID, status maildom.MailboxStatus) error {
	f.mailbox.Status = status
	return nil
}

func (f *fakeRepo) ListThreads(_ context.Context, filter maildom.ThreadFilter) ([]*maildom.Thread, error) {
	f.filters = append(f.filters, filter)
	return nil, nil
}

func (f *fakeRepo) ListMessages(context.Context, uuid.UUID) ([]*maildom.Message, error) {
	return f.messages, nil
}

func (f *fakeRepo) MarkThreadSeen(_ context.Context, threadID uuid.UUID) error {
	if _, ok := f.threads[threadID]; !ok {
		return maildom.ErrNotFound
	}
	f.seen = append(f.seen, threadID)
	return nil
}

func (f *fakeRepo) StoreBody(_ context.Context, id uuid.UUID, text, html string, _ time.Time) error {
	f.stored = append(f.stored, bodyCall{id: id, text: text, html: html})
	return nil
}

func (f *fakeRepo) UpsertAttachment(context.Context, maildom.AttachmentWrite) (*maildom.Attachment, error) {
	return &maildom.Attachment{}, nil
}

func (f *fakeRepo) ListAttachments(context.Context, uuid.UUID) ([]*maildom.Attachment, error) {
	return nil, nil
}

func (f *fakeRepo) ResolveForTask(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func (f *fakeRepo) ReopenForTask(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func (f *fakeRepo) ListOAuthApplications(context.Context) ([]*maildom.OAuthApplication, error) {
	return nil, nil
}

func (f *fakeRepo) GetOAuthApplication(context.Context, maildom.Provider) (*maildom.OAuthApplication, error) {
	return nil, maildom.ErrNotFound
}

// fakeTransport answers a sync pass. Only the read half is modelled: the send path
// has its own doubles where the ledger is tested.
type fakeTransport struct {
	page func(cursor uint32, calls int) (mbx.Page, error)
	// cursors records every FetchPage's start, which is what a cursor assertion
	// reads rather than a counter the fake keeps for itself.
	cursors   []uint32
	bodies    func(uids []uint32) (map[uint32][]byte, error)
	bodyCalls [][]uint32
	bodyErr   error
	closeRuns int
}

func (f *fakeTransport) Probe(context.Context) (mbx.ProbeInfo, error) {
	return mbx.ProbeInfo{Folders: []string{mbx.InboxFolder}, SMTPReady: true}, nil
}

func (f *fakeTransport) FetchPage(_ context.Context, _ string, cursor uint32, _ int) (mbx.Page, error) {
	f.cursors = append(f.cursors, cursor)
	if f.page == nil {
		return mbx.Page{UIDValidity: 1}, nil
	}
	return f.page(cursor, len(f.cursors))
}

func (f *fakeTransport) FetchBody(context.Context, string, uint32) ([]byte, error) {
	return nil, mbx.ErrMessageGone
}

func (f *fakeTransport) FetchBodies(_ context.Context, _ string, uids []uint32) (map[uint32][]byte, error) {
	f.bodyCalls = append(f.bodyCalls, uids)
	if f.bodyErr != nil {
		return nil, f.bodyErr
	}
	if f.bodies != nil {
		return f.bodies(uids)
	}
	return map[uint32][]byte{}, nil
}

func (f *fakeTransport) Send(context.Context, mbx.OutboundMessage, []byte) (mbx.SendResult, error) {
	return mbx.SendResult{}, nil
}

func (f *fakeTransport) AppendSent(context.Context, mbx.OutboundMessage, []byte) error { return nil }

func (f *fakeTransport) Close() error {
	f.closeRuns++
	return nil
}

// fakeConnector hands the service one transport, so a pass never dials.
type fakeConnector struct{ transport mbx.Transport }

func (f fakeConnector) Connect(mbx.Config) (Transport, error) { return f.transport, nil }

// newTestService is a service whose repository and transport are doubles and whose
// publisher is absent: a nil publisher is the documented no-op, so the writes below
// are asserted without a realtime layer in the process.
func newTestService(repo *fakeRepo, transport mbx.Transport) *Service {
	s := New(repo, nil).WithConnector(fakeConnector{transport: transport})
	return s
}

// rawLetter is a body the fake transport can hand back for one uid.
func rawLetter(uid uint32, text string) []byte {
	return []byte("From: ivan@customer.example\r\nSubject: t\r\nMessage-Id: <" +
		fmt.Sprintf("own%d@x.example", uid) + ">\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + text + "\r\n")
}
