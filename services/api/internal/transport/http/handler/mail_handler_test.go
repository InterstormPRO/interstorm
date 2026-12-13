package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/handler"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
)

// The mail handler's own contract is the part no router test can reach: a project is
// allowed to write mail on its own rows, and the gate only knows the project in the
// path. Which rule a route applies — "belongs to this project" or "is visible to it" —
// and what the answer is allowed to contain are decided here, per route. These tests
// pin both, because a mistake in either is silent: a 403 instead of a 404 confirms an
// id the caller was not meant to learn, and one extra field on a mailbox DTO puts a
// sealed password on the wire.

// fakeMailSvc answers the questions the mail handler asks and records what it was
// given. The methods it does not implement are absent on purpose: the embedded nil
// interface turns a route that started calling something new into a failing test
// rather than a passing one that proves nothing.
type fakeMailSvc struct {
	maildom.Service

	mailbox    *maildom.Mailbox
	mailboxes  []*maildom.Mailbox
	mailboxErr error

	threads []*maildom.Thread
	thread  *maildom.ThreadDetail

	threadErr error
	seenErr   error
	taskErr   error

	message     *maildom.Message
	messageErr  error
	attachments []*maildom.Attachment

	entries []*maildom.OutboxEntry
	entry   *maildom.OutboxEntry
	sendErr error

	apps     []*maildom.OAuthApplication
	app      *maildom.OAuthApplication
	statuses map[maildom.Provider]bool
	oauthErr error

	// What the handler asked for. Half of these tests are about the input, not the answer.
	created         maildom.CreateMailboxInput
	updated         maildom.UpdateMailboxInput
	updateFor       uuid.UUID
	sent            maildom.SendInput
	triage          maildom.TriageInput
	triageFor       uuid.UUID
	filter          maildom.ThreadFilter
	oauthIn         maildom.OAuthApplicationInput
	statusSet       maildom.MailboxStatus
	lists           int
	deletedProvider maildom.Provider
	taskID          uuid.UUID
	gotMailbox      []uuid.UUID
	gotThread       []uuid.UUID
	gotMessage      []uuid.UUID
	seenIDs         []uuid.UUID
	creates         int
	updates         int
	deletes         int
	sends           int
	triageCalls     int
	links           int
	unlinks         int
}

func (f *fakeMailSvc) ListMailboxes(context.Context, uuid.UUID) ([]*maildom.Mailbox, error) {
	return f.mailboxes, nil
}

func (f *fakeMailSvc) GetMailbox(_ context.Context, id uuid.UUID) (*maildom.Mailbox, error) {
	f.gotMailbox = append(f.gotMailbox, id)
	if f.mailboxErr != nil {
		return nil, f.mailboxErr
	}
	return f.mailbox, nil
}

func (f *fakeMailSvc) CreateMailbox(_ context.Context, in maildom.CreateMailboxInput) (*maildom.Mailbox, error) {
	f.creates++
	f.created = in
	return f.mailbox, nil
}

func (f *fakeMailSvc) UpdateMailbox(_ context.Context, id uuid.UUID, in maildom.UpdateMailboxInput) (*maildom.Mailbox, error) {
	f.updates++
	f.updateFor = id
	f.updated = in
	return f.mailbox, nil
}

func (f *fakeMailSvc) DeleteMailbox(_ context.Context, id uuid.UUID) error {
	f.deletes++
	f.updateFor = id
	return nil
}

func (f *fakeMailSvc) SetMailboxStatus(_ context.Context, id uuid.UUID, status maildom.MailboxStatus) (*maildom.Mailbox, error) {
	f.statusSet = status
	f.updateFor = id
	return f.mailbox, nil
}

func (f *fakeMailSvc) Test(context.Context, uuid.UUID) (*maildom.TestResult, error) {
	return &maildom.TestResult{OK: true, Folders: []string{"INBOX"}, SendReady: true}, nil
}

func (f *fakeMailSvc) Sync(context.Context, uuid.UUID) (*maildom.SyncResult, error) {
	return &maildom.SyncResult{Pages: 1, Letters: 3}, nil
}

func (f *fakeMailSvc) ListThreads(_ context.Context, filter maildom.ThreadFilter) ([]*maildom.Thread, error) {
	f.lists++
	f.filter = filter
	return f.threads, nil
}

func (f *fakeMailSvc) GetThread(_ context.Context, id uuid.UUID) (*maildom.ThreadDetail, error) {
	f.gotThread = append(f.gotThread, id)
	if f.threadErr != nil {
		return nil, f.threadErr
	}
	return f.thread, nil
}

func (f *fakeMailSvc) SetTriage(_ context.Context, id uuid.UUID, in maildom.TriageInput) (*maildom.Thread, error) {
	f.triageCalls++
	f.triageFor = id
	f.triage = in
	if f.thread == nil {
		return nil, nil
	}
	return f.thread.Thread, nil
}

func (f *fakeMailSvc) LinkTask(_ context.Context, id, taskID uuid.UUID) (*maildom.Thread, error) {
	f.links++
	f.triageFor = id
	f.taskID = taskID
	if f.thread == nil {
		return nil, nil
	}
	return f.thread.Thread, nil
}

func (f *fakeMailSvc) UnlinkTask(context.Context, uuid.UUID) (*maildom.Thread, error) {
	f.unlinks++
	if f.thread == nil {
		return nil, nil
	}
	return f.thread.Thread, nil
}

func (f *fakeMailSvc) CreateTaskFromThread(_ context.Context, _ uuid.UUID, _ maildom.CreateThreadTaskInput) (*maildom.Thread, uuid.UUID, error) {
	if f.taskErr != nil {
		return nil, uuid.Nil, f.taskErr
	}
	if f.thread == nil {
		return nil, uuid.Nil, nil
	}
	return f.thread.Thread, f.taskID, nil
}

func (f *fakeMailSvc) MarkThreadSeen(_ context.Context, id uuid.UUID) error {
	f.seenIDs = append(f.seenIDs, id)
	return f.seenErr
}

func (f *fakeMailSvc) GetMessage(_ context.Context, id uuid.UUID) (*maildom.Message, error) {
	f.gotMessage = append(f.gotMessage, id)
	if f.messageErr != nil {
		return nil, f.messageErr
	}
	return f.message, nil
}

func (f *fakeMailSvc) ListAttachments(context.Context, uuid.UUID) ([]*maildom.Attachment, error) {
	return f.attachments, nil
}

func (f *fakeMailSvc) Send(_ context.Context, in maildom.SendInput) (*maildom.OutboxEntry, error) {
	f.sends++
	f.sent = in
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	return f.entry, nil
}

func (f *fakeMailSvc) ListOutbox(context.Context, uuid.UUID, int) ([]*maildom.OutboxEntry, error) {
	return f.entries, nil
}

func (f *fakeMailSvc) ListOAuthApplications(context.Context) ([]*maildom.OAuthApplication, error) {
	return f.apps, nil
}

func (f *fakeMailSvc) PutOAuthApplication(_ context.Context, in maildom.OAuthApplicationInput) (*maildom.OAuthApplication, error) {
	f.oauthIn = in
	if f.oauthErr != nil {
		return nil, f.oauthErr
	}
	return f.app, nil
}

func (f *fakeMailSvc) DeleteOAuthApplication(_ context.Context, provider maildom.Provider) error {
	f.deletedProvider = provider
	return nil
}

func (f *fakeMailSvc) OAuthStatuses(context.Context) (map[maildom.Provider]bool, error) {
	return f.statuses, nil
}

var _ maildom.Service = (*fakeMailSvc)(nil)

// fakeMembers resolves the caller inside a project, which is what CreateTask needs for
// tasks.reporter_id. Only FindMember is implemented; the rest of the interface is never
// asked of it.
type fakeMembers struct {
	projectdom.MemberRepository

	member      *projectdom.ProjectMember
	err         error
	asksProject []uuid.UUID
	asksAccount uuid.UUID
}

func (f *fakeMembers) FindMember(_ context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error) {
	f.asksProject = append(f.asksProject, projectID)
	f.asksAccount = accountID
	if f.err != nil {
		return nil, f.err
	}
	return f.member, nil
}

var _ projectdom.MemberRepository = (*fakeMembers)(nil)

// newMailTestRouter mounts the mail routes on the paths router.go uses, without the
// IAM gates — those are the router's own test (see router/mail_guards_test.go).
func newMailTestRouter(svc maildom.Service, members projectdom.MemberRepository) chi.Router {
	h := handler.NewMailHandler(svc).WithMemberRepo(members)
	r := chi.NewRouter()
	r.Route("/projects/{projectId}", func(r chi.Router) {
		r.Route("/mailboxes", func(r chi.Router) {
			r.Get("/", h.ListMailboxes)
			r.Post("/", h.CreateMailbox)
			r.Route("/{mailboxId}", func(r chi.Router) {
				r.Get("/", h.GetMailbox)
				r.Patch("/", h.UpdateMailbox)
				r.Delete("/", h.DeleteMailbox)
				r.Put("/status", h.SetMailboxStatus)
				r.Post("/test", h.TestMailbox)
				r.Post("/sync", h.SyncMailbox)
				r.Get("/outbox", h.ListOutbox)
			})
		})
		r.Route("/mail", func(r chi.Router) {
			r.Get("/threads", h.ListThreads)
			r.Route("/threads/{threadId}", func(r chi.Router) {
				r.Get("/", h.GetThread)
				r.Patch("/", h.UpdateThread)
				r.Post("/seen", h.MarkThreadSeen)
				r.Post("/messages", h.Reply)
				r.Put("/task", h.LinkTask)
				r.Delete("/task", h.UnlinkTask)
				r.Post("/task", h.CreateTask)
			})
			r.Post("/send", h.Send)
			r.Route("/messages/{messageId}", func(r chi.Router) {
				r.Post("/body", h.FetchBody)
				r.Get("/attachments", h.ListAttachments)
			})
			r.Get("/oauth-statuses", h.OAuthStatuses)
		})
	})
	r.Get("/settings/mail/oauth", h.AdminListOAuthApplications)
	r.Put("/settings/mail/oauth", h.AdminPutOAuthApplication)
	r.Delete("/settings/mail/oauth/{provider}", h.AdminDeleteOAuthApplication)
	return r
}

func doMailRequest(t *testing.T, h http.Handler, method, path, body string, actor *uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	ctx := context.Background()
	if actor != nil {
		ctx = middleware.WithActorID(ctx, *actor)
	}
	req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// mailEnvelope is what presenter writes for every mail route.
type mailEnvelope struct {
	Success   bool            `json:"success"`
	Data      json.RawMessage `json:"data"`
	ErrorCode string          `json:"error_code"`
	Error     string          `json:"error"`
}

func decodeMail(t *testing.T, rec *httptest.ResponseRecorder) mailEnvelope {
	t.Helper()
	var env mailEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return env
}

// TestMailHandlerMailboxOwnership pins the two rules a project gate cannot express:
// a route that changes a connection refuses a row it does not own, and a route that
// only reads also accepts the workspace-wide ones. Both refusals answer "not found",
// which is what keeps another project's mailbox id from being confirmed by a 403.
func TestMailHandlerMailboxOwnership(t *testing.T) {
	project := uuid.New()
	other := uuid.New()
	mailboxID := uuid.New()
	actor := uuid.New()

	routes := []struct {
		name   string
		method string
		path   string
		body   string
		// writable routes apply the write rule; the rest only read.
		writable bool
		// accepted is the status for a row the caller may act on.
		accepted int
	}{
		{name: "read it", method: http.MethodGet, path: "", accepted: http.StatusOK},
		{name: "read its ledger", method: http.MethodGet, path: "/outbox", accepted: http.StatusOK},
		{name: "edit it", method: http.MethodPatch, path: "", body: `{"display_name":"Support"}`, writable: true, accepted: http.StatusOK},
		{name: "pause it", method: http.MethodPut, path: "/status", body: `{"status":"frozen"}`, writable: true, accepted: http.StatusOK},
		{name: "test it", method: http.MethodPost, path: "/test", writable: true, accepted: http.StatusOK},
		{name: "sync it", method: http.MethodPost, path: "/sync", writable: true, accepted: http.StatusOK},
		{name: "delete it", method: http.MethodDelete, path: "", writable: true, accepted: http.StatusNoContent},
	}
	owners := []struct {
		name  string
		owner *uuid.UUID
		// readable is what the read rule says; writable is what the write rule says.
		readable, writable bool
	}{
		{name: "of this project", owner: &project, readable: true, writable: true},
		{name: "of another project", owner: &other},
		{name: "shared with the workspace", owner: nil, readable: true},
	}

	for _, route := range routes {
		for _, owner := range owners {
			t.Run(route.name+" belonging "+owner.name, func(t *testing.T) {
				svc := &fakeMailSvc{mailbox: &maildom.Mailbox{
					ID: mailboxID, ProjectID: owner.owner, Provider: maildom.ProviderYandex360,
					Email: "support@interstorm.example", AuthKind: maildom.AuthAppPassword,
					Status: maildom.MailboxActive, AllowSend: true,
				}}
				h := newMailTestRouter(svc, &fakeMembers{member: &projectdom.ProjectMember{ID: uuid.New()}})
				rec := doMailRequest(t, h, route.method, "/projects/"+project.String()+"/mailboxes/"+mailboxID.String()+route.path, route.body, &actor)

				want := route.accepted
				refused := (route.writable && !owner.writable) || (!route.writable && !owner.readable)
				if refused {
					want = http.StatusNotFound
				}
				if rec.Code != want {
					t.Fatalf("status = %d, want %d: %s", rec.Code, want, rec.Body.String())
				}
				if want == http.StatusNotFound {
					if code := decodeMail(t, rec).ErrorCode; code != string(apierr.CodeMailboxNotFound) {
						t.Errorf("error_code = %q, want %q", code, apierr.CodeMailboxNotFound)
					}
				}
				// A refused row must never reach the service, so a refusal cannot be a
				// write that happens to answer 404 afterwards.
				if want == http.StatusNotFound && (svc.updates != 0 || svc.deletes != 0 || svc.statusSet != "") {
					t.Errorf("%s reached the service on a foreign row", route.name)
				}
			})
		}
	}
}

// TestMailHandlerThreadOwnership pins the thread side of the same rule, including the
// case that differs from a mailbox: a request of a workspace-wide mailbox belongs to no
// project's board at all, so even reading it by id is refused.
func TestMailHandlerThreadOwnership(t *testing.T) {
	project := uuid.New()
	other := uuid.New()
	threadID := uuid.New()
	mailboxID := uuid.New()
	actor := uuid.New()

	routes := []struct {
		name     string
		method   string
		path     string
		body     string
		accepted int
	}{
		{name: "open it", method: http.MethodGet, path: "", accepted: http.StatusOK},
		{name: "move triage", method: http.MethodPatch, path: "", body: `{"status":"in_progress"}`, accepted: http.StatusOK},
		{name: "clear its badge", method: http.MethodPost, path: "/seen", accepted: http.StatusNoContent},
		{name: "answer it", method: http.MethodPost, path: "/messages", body: `{"text":"hello"}`, accepted: http.StatusCreated},
		{name: "link a task", method: http.MethodPut, path: "/task", body: `{"task_id":"` + uuid.NewString() + `"}`, accepted: http.StatusOK},
		{name: "unlink a task", method: http.MethodDelete, path: "/task", accepted: http.StatusOK},
		{name: "create a task", method: http.MethodPost, path: "/task", body: `{}`, accepted: http.StatusCreated},
	}
	owners := []struct {
		name  string
		owner *uuid.UUID
	}{
		{name: "of this project", owner: &project},
		{name: "of another project", owner: &other},
		// The denormalised column is nil because the mailbox is workspace-wide, which is
		// the one case the board's own query would have left out.
		{name: "of a workspace-wide mailbox", owner: nil},
	}

	for _, route := range routes {
		for _, owner := range owners {
			t.Run(route.name+" belonging "+owner.name, func(t *testing.T) {
				thread := &maildom.Thread{
					ID: threadID, MailboxID: mailboxID, ProjectID: owner.owner,
					Subject: "Invoice 42", TriageStatus: maildom.TriageNew,
				}
				svc := &fakeMailSvc{
					thread:  &maildom.ThreadDetail{Thread: thread, Messages: []*maildom.Message{{ID: uuid.New()}}},
					mailbox: &maildom.Mailbox{ID: mailboxID, ProjectID: owner.owner},
					taskID:  uuid.New(),
					entry:   &maildom.OutboxEntry{ID: uuid.New(), MailboxID: mailboxID},
				}
				h := newMailTestRouter(svc, &fakeMembers{member: &projectdom.ProjectMember{ID: uuid.New()}})
				rec := doMailRequest(t, h, route.method, "/projects/"+project.String()+"/mail/threads/"+threadID.String()+route.path, route.body, &actor)

				if owner.owner == nil || *owner.owner != project {
					if rec.Code != http.StatusNotFound {
						t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
					}
					if code := decodeMail(t, rec).ErrorCode; code != string(apierr.CodeMailThreadNotFound) {
						t.Errorf("error_code = %q, want %q", code, apierr.CodeMailThreadNotFound)
					}
					if svc.sends != 0 || svc.links != 0 || svc.unlinks != 0 || svc.triageCalls != 0 {
						t.Error("a foreign request was written to")
					}
					return
				}
				if rec.Code != route.accepted {
					t.Fatalf("status = %d, want %d: %s", rec.Code, route.accepted, rec.Body.String())
				}
			})
		}
	}
}

// TestMailHandlerThreadWithoutARow is the handler's answer to a service that returns no
// error and no thread: the screen needs the code that says the request is gone, not a
// successful response carrying an empty object.
func TestMailHandlerThreadWithoutARow(t *testing.T) {
	project, threadID := uuid.New(), uuid.New()
	svc := &fakeMailSvc{thread: &maildom.ThreadDetail{}}
	h := newMailTestRouter(svc, nil)
	rec := doMailRequest(t, h, http.MethodGet, "/projects/"+project.String()+"/mail/threads/"+threadID.String(), "", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

// TestMailHandlerLetterOwnership checks a letter through its mailbox rather than through
// the thread, because a letter's project is its mailbox's: the shared mailbox's letters
// stay readable, and another project's do not exist here.
func TestMailHandlerLetterOwnership(t *testing.T) {
	project := uuid.New()
	other := uuid.New()
	messageID := uuid.New()
	mailboxID := uuid.New()
	actor := uuid.New()

	routes := []struct{ name, method, path string }{
		{name: "fetch a body", method: http.MethodPost, path: "/body"},
		{name: "list its parts", method: http.MethodGet, path: "/attachments"},
	}
	owners := []struct {
		name     string
		owner    *uuid.UUID
		want     int
		contains string
	}{
		{name: "of this project", owner: &project, want: http.StatusOK},
		{name: "shared with the workspace", owner: nil, want: http.StatusOK},
		{name: "of another project", owner: &other, want: http.StatusNotFound, contains: string(apierr.CodeMailMessageNotFound)},
	}

	for _, route := range routes {
		for _, owner := range owners {
			t.Run(route.name+" in a mailbox "+owner.name, func(t *testing.T) {
				svc := &fakeMailSvc{
					message:     &maildom.Message{ID: messageID, MailboxID: mailboxID, ThreadID: uuid.New(), Direction: maildom.DirectionIn},
					mailbox:     &maildom.Mailbox{ID: mailboxID, ProjectID: owner.owner},
					attachments: []*maildom.Attachment{{ID: uuid.New(), PartName: "2", FileName: "invoice.pdf", StorageKey: "mail/x"}},
				}
				h := newMailTestRouter(svc, nil)
				rec := doMailRequest(t, h, route.method, "/projects/"+project.String()+"/mail/messages/"+messageID.String()+route.path, `{}`, &actor)
				if rec.Code != owner.want {
					t.Fatalf("status = %d, want %d: %s", rec.Code, owner.want, rec.Body.String())
				}
				if owner.contains != "" {
					if code := decodeMail(t, rec).ErrorCode; code != owner.contains {
						t.Errorf("error_code = %q, want %q", code, owner.contains)
					}
				}
			})
		}
	}
}

// TestMailHandlerNeverAnswersASecretOrACursor is the wire contract the DTO header states
// twice: a credential never leaves the server, and neither does the worker's cursor. It
// checks the rendered JSON rather than the Go struct, because a field added to a response
// type is exactly the mistake a struct-level test cannot see.
func TestMailHandlerNeverAnswersASecretOrACursor(t *testing.T) {
	project := uuid.New()
	mailboxID := uuid.New()
	actor := uuid.New()
	sentinelPassword := "sealed-app-password"
	sentinelSecret := "sealed-client-secret"

	svc := &fakeMailSvc{
		mailbox: &maildom.Mailbox{
			ID: mailboxID, ProjectID: &project, Provider: maildom.ProviderO365,
			Email: "support@interstorm.example", AuthKind: maildom.AuthOAuth,
			CredentialSecret: sentinelPassword, HasCredential: true,
			UIDValidity: 4839201, LastUID: 5748392, HighestModseq: 6657483,
			Status: maildom.MailboxActive,
		},
		app: &maildom.OAuthApplication{
			Provider: maildom.ProviderO365, ClientID: "client-id-is-fine-to-show",
			ClientSecret: sentinelSecret, HasCredential: true,
		},
		statuses: map[maildom.Provider]bool{maildom.ProviderO365: true, maildom.ProviderYandex360: false},
	}
	svc.mailboxes = []*maildom.Mailbox{svc.mailbox}
	h := newMailTestRouter(svc, nil)

	paths := []struct{ name, method, path, body string }{
		{name: "mailbox list", method: http.MethodGet, path: "/projects/" + project.String() + "/mailboxes"},
		{name: "mailbox", method: http.MethodGet, path: "/projects/" + project.String() + "/mailboxes/" + mailboxID.String()},
		{name: "created mailbox", method: http.MethodPost, path: "/projects/" + project.String() + "/mailboxes", body: `{"provider":"o365","email":"support@interstorm.example","auth_kind":"oauth"}`},
		{name: "updated mailbox", method: http.MethodPatch, path: "/projects/" + project.String() + "/mailboxes/" + mailboxID.String(), body: `{"display_name":"Support"}`},
		{name: "oauth applications", method: http.MethodGet, path: "/settings/mail/oauth"},
		{name: "oauth status", method: http.MethodGet, path: "/projects/" + project.String() + "/mail/oauth-statuses"},
	}
	for _, p := range paths {
		t.Run(p.name, func(t *testing.T) {
			rec := doMailRequest(t, h, p.method, p.path, p.body, &actor)
			if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			for _, leak := range []string{sentinelPassword, sentinelSecret, "credential_secret", "client_secret", "uidvalidity", "last_uid", "highest_modseq", "4839201", "5748392", "6657483"} {
				if strings.Contains(body, leak) {
					t.Errorf("%s leaked into the answer: %q", leak, body)
				}
			}
		})
	}

	// The mailbox answers with the two things a form needs instead: whether a secret is
	// stored, and the hosts it will actually be used with.
	rec := doMailRequest(t, h, http.MethodGet, "/projects/"+project.String()+"/mailboxes/"+mailboxID.String(), "", &actor)
	var got struct {
		HasCredential bool     `json:"has_credential"`
		Folders       []string `json:"folders"`
		AuthKind      string   `json:"auth_kind"`
		Status        string   `json:"status"`
	}
	if err := json.Unmarshal(decodeMail(t, rec).Data, &got); err != nil {
		t.Fatal(err)
	}
	if !got.HasCredential || got.AuthKind != "oauth" || got.Status != "active" {
		t.Fatalf("unexpected mailbox answer: %+v", got)
	}
	// A list the service left nil must still be an array: a screen maps over it.
	if got.Folders == nil {
		t.Errorf("folders = nil, want an empty array: %s", rec.Body.String())
	}
}

// TestMailHandlerStatusCodes pins the verbs: a create answers 201 with the row it queued,
// a delete and a badge clear answer 204 with nothing, and a provider's refusal is content
// rather than an error.
func TestMailHandlerStatusCodes(t *testing.T) {
	project := uuid.New()
	mailboxID := uuid.New()
	threadID := uuid.New()
	actor := uuid.New()

	svc := &fakeMailSvc{
		mailbox: &maildom.Mailbox{ID: mailboxID, ProjectID: &project, Provider: maildom.ProviderYandex360, Email: "support@interstorm.example"},
		thread: &maildom.ThreadDetail{Thread: &maildom.Thread{
			ID: threadID, MailboxID: mailboxID, ProjectID: &project, TriageStatus: maildom.TriageNew,
		}},
		entry:  &maildom.OutboxEntry{ID: uuid.New(), MailboxID: mailboxID, IdempotencyKey: "k1", Status: maildom.OutboxQueued},
		taskID: uuid.New(),
	}
	h := newMailTestRouter(svc, &fakeMembers{member: &projectdom.ProjectMember{ID: uuid.New()}})
	base := "/projects/" + project.String()

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{name: "connect a mailbox", method: http.MethodPost, path: base + "/mailboxes", body: `{"provider":"yandex360","email":"support@interstorm.example","auth_kind":"app_password","credential":"abcd"}`, want: http.StatusCreated},
		{name: "delete a mailbox", method: http.MethodDelete, path: base + "/mailboxes/" + mailboxID.String(), want: http.StatusNoContent},
		{name: "open a request", method: http.MethodGet, path: base + "/mail/threads/" + threadID.String(), want: http.StatusOK},
		{name: "clear a badge", method: http.MethodPost, path: base + "/mail/threads/" + threadID.String() + "/seen", want: http.StatusNoContent},
		{name: "answer a request", method: http.MethodPost, path: base + "/mail/threads/" + threadID.String() + "/messages", body: `{"text":"hello","idempotency_key":"k1"}`, want: http.StatusCreated},
		{name: "send a letter", method: http.MethodPost, path: base + "/mail/send", body: `{"mailbox_id":"` + mailboxID.String() + `","to":["a@b.example"],"subject":"Hi","text":"t","idempotency_key":"k2"}`, want: http.StatusCreated},
		{name: "test a connection", method: http.MethodPost, path: base + "/mailboxes/" + mailboxID.String() + "/test", want: http.StatusOK},
		{name: "run a pass", method: http.MethodPost, path: base + "/mailboxes/" + mailboxID.String() + "/sync", want: http.StatusOK},
		{name: "unlink a task", method: http.MethodDelete, path: base + "/mail/threads/" + threadID.String() + "/task", want: http.StatusOK},
		{name: "save an oauth app", method: http.MethodPut, path: "/settings/mail/oauth", body: `{"provider":"o365","client_id":"cid","redirect_url":"https://interstorm.example/cb"}`, want: http.StatusOK},
		{name: "drop an oauth app", method: http.MethodDelete, path: "/settings/mail/oauth/yandex360", want: http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doMailRequest(t, h, tc.method, tc.path, tc.body, &actor)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusNoContent && rec.Body.Len() != 0 {
				t.Errorf("204 carried a body: %s", rec.Body.String())
			}
		})
	}

	// A provider that refuses is shown, not reported: the block has to print the
	// sentence next to the field that fixes it.
	svc.mailboxErr = maildom.ErrCredentialRejected
	rec := doMailRequest(t, h, http.MethodGet, base+"/mailboxes/"+mailboxID.String(), "", &actor)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if code := decodeMail(t, rec).ErrorCode; code != string(apierr.CodeMailAuthFailed) {
		t.Errorf("error_code = %q, want %q", code, apierr.CodeMailAuthFailed)
	}
}

// TestMailHandlerRefusesBeforeTheService pins the validations the handler owns: each of
// these is a request that must not be written at all, so the counter has to stay zero.
func TestMailHandlerRefusesBeforeTheService(t *testing.T) {
	project := uuid.New()
	mailboxID := uuid.New()
	threadID := uuid.New()
	actor := uuid.New()

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		// calls reports what must still be zero after the refusal.
		calls func(svc *fakeMailSvc) int
	}{
		{
			name: "an edit that blanks the password", method: http.MethodPatch,
			path:  "/projects/" + project.String() + "/mailboxes/" + mailboxID.String(),
			body:  `{"credential":"   "}`,
			calls: func(svc *fakeMailSvc) int { return svc.updates },
		},
		{
			name: "an unknown triage status", method: http.MethodPatch,
			path:  "/projects/" + project.String() + "/mail/threads/" + threadID.String(),
			body:  `{"status":"waiting"}`,
			calls: func(svc *fakeMailSvc) int { return svc.triageCalls },
		},
		{
			name: "a mailbox filter that is not an id", method: http.MethodGet,
			path:  "/projects/" + project.String() + "/mail/threads?mailbox=42",
			calls: func(svc *fakeMailSvc) int { return svc.lists },
		},
		{
			name: "a task filter that is not an id", method: http.MethodGet,
			path:  "/projects/" + project.String() + "/mail/threads?task=42",
			calls: func(svc *fakeMailSvc) int { return svc.lists },
		},
		{
			name: "a status filter that is not a state", method: http.MethodGet,
			path:  "/projects/" + project.String() + "/mail/threads?status=done",
			calls: func(svc *fakeMailSvc) int { return svc.lists },
		},
		{
			name: "a limit of zero", method: http.MethodGet,
			path:  "/projects/" + project.String() + "/mail/threads?limit=0",
			calls: func(svc *fakeMailSvc) int { return svc.lists },
		},
		{
			name: "a negative offset", method: http.MethodGet,
			path:  "/projects/" + project.String() + "/mail/threads?offset=-1",
			calls: func(svc *fakeMailSvc) int { return svc.lists },
		},
		{
			name: "a link to no task", method: http.MethodPut,
			path:  "/projects/" + project.String() + "/mail/threads/" + threadID.String() + "/task",
			body:  `{"task_id":"00000000-0000-0000-0000-000000000000"}`,
			calls: func(svc *fakeMailSvc) int { return svc.links },
		},
		{
			name: "a mailbox id that is not one", method: http.MethodGet,
			path:  "/projects/" + project.String() + "/mailboxes/not-a-uuid",
			calls: func(svc *fakeMailSvc) int { return len(svc.gotMailbox) },
		},
		{
			name: "an unknown provider on the delete", method: http.MethodDelete,
			path: "/settings/mail/oauth/gmail",
			calls: func(svc *fakeMailSvc) int {
				if svc.deletedProvider == "" {
					return 0
				}
				return 1
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeMailSvc{
				mailbox: &maildom.Mailbox{ID: mailboxID, ProjectID: &project, Provider: maildom.ProviderYandex360},
				thread: &maildom.ThreadDetail{Thread: &maildom.Thread{
					ID: threadID, MailboxID: mailboxID, ProjectID: &project,
				}},
			}
			h := newMailTestRouter(svc, &fakeMembers{member: &projectdom.ProjectMember{ID: uuid.New()}})
			rec := doMailRequest(t, h, tc.method, tc.path, tc.body, &actor)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
			}
			if n := tc.calls(svc); n != 0 {
				t.Errorf("the service was reached %d times for a request that must not be written", n)
			}
		})
	}

	// Nobody signed in: a write is refused before anything is read or bound.
	svc := &fakeMailSvc{mailbox: &maildom.Mailbox{ID: mailboxID, ProjectID: &project}}
	h := newMailTestRouter(svc, &fakeMembers{member: &projectdom.ProjectMember{ID: uuid.New()}})
	rec := doMailRequest(t, h, http.MethodPost, "/projects/"+project.String()+"/mailboxes", `{"provider":"yandex360"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", rec.Code, rec.Body.String())
	}
	if svc.creates != 0 {
		t.Error("an anonymous caller created a mailbox")
	}
}

// TestCreateMailboxIsScopedToThePathProject is the reason the create route takes no
// project in its body: the answer must be the project in the URL, whatever the caller
// tried to claim.
func TestCreateMailboxIsScopedToThePathProject(t *testing.T) {
	project := uuid.New()
	other := uuid.New()
	actor := uuid.New()
	svc := &fakeMailSvc{mailbox: &maildom.Mailbox{ID: uuid.New(), ProjectID: &project}}
	h := newMailTestRouter(svc, nil)

	body := `{"provider":" yandex360 ","email":"support@interstorm.example","auth_kind":" app_password ",` +
		`"credential":"abcd","project_id":"` + other.String() + `","imap_host":"imap.yandex.ru","imap_port":993,` +
		`"smtp_host":"smtp.yandex.ru","smtp_port":465,"folders":["INBOX"],"body_window_days":30,"allow_send":true}`
	rec := doMailRequest(t, h, http.MethodPost, "/projects/"+project.String()+"/mailboxes", body, &actor)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.created.ProjectID == nil || *svc.created.ProjectID != project {
		t.Errorf("project = %v, want the path's %s", svc.created.ProjectID, project)
	}
	if svc.created.CreatedBy == nil || *svc.created.CreatedBy != actor {
		t.Errorf("created_by = %v, want the caller %s", svc.created.CreatedBy, actor)
	}
	if svc.created.Provider != maildom.ProviderYandex360 || svc.created.AuthKind != maildom.AuthAppPassword {
		t.Errorf("provider/kind not trimmed: %+v", svc.created)
	}
	if svc.created.ImapHost != "imap.yandex.ru" || svc.created.SmtpPort != 465 || !svc.created.AllowSend || svc.created.BodyWindow != 30 {
		t.Errorf("hosts and options not forwarded: %+v", svc.created)
	}
}

// TestListThreadsBuildsTheFilter checks the query's five names and the paging rule: the
// limit is clamped the way the service clamps it, because next_offset only means "there
// is more" against the limit that was actually applied.
func TestListThreadsBuildsTheFilter(t *testing.T) {
	project := uuid.New()
	mailboxID := uuid.New()
	taskID := uuid.New()
	status := maildom.TriageResolved

	cases := []struct {
		name      string
		query     string
		wantLimit int
		threads   int
		// wantNext nil means the answer must not carry one.
		wantNext *int
	}{
		{name: "no limit means the default", wantLimit: maildom.DefaultThreadPageSize},
		{name: "a small limit is kept", query: "?limit=10", wantLimit: 10},
		{name: "a huge limit is clamped", query: "?limit=100000", wantLimit: maildom.MaxThreadPageSize, threads: maildom.MaxThreadPageSize, wantNext: intPtr(maildom.MaxThreadPageSize)},
		{name: "a full page says there is more", query: "?limit=2&offset=4", wantLimit: 2, threads: 2, wantNext: intPtr(6)},
		{name: "a short page is the end", query: "?limit=2", wantLimit: 2, threads: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeMailSvc{threads: mailThreads(tc.threads)}
			h := newMailTestRouter(svc, nil)
			rec := doMailRequest(t, h, http.MethodGet, "/projects/"+project.String()+"/mail/threads"+tc.query, "", nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if svc.filter.Limit != tc.wantLimit {
				t.Errorf("limit = %d, want %d", svc.filter.Limit, tc.wantLimit)
			}
			if svc.filter.ProjectID != project {
				t.Errorf("the page was not asked for the path's project: %+v", svc.filter)
			}
			var out struct {
				Items      []json.RawMessage `json:"items"`
				NextOffset *int              `json:"next_offset"`
			}
			if err := json.Unmarshal(decodeMail(t, rec).Data, &out); err != nil {
				t.Fatal(err)
			}
			if out.NextOffset == nil != (tc.wantNext == nil) { //nolint:gocritic // nil-vs-nil comparison of two pointers is the point
				t.Fatalf("next_offset = %v, want %v", derefInt(out.NextOffset), derefInt(tc.wantNext))
			}
			if tc.wantNext != nil && *out.NextOffset != *tc.wantNext {
				t.Errorf("next_offset = %d, want %d", *out.NextOffset, *tc.wantNext)
			}
			// An empty board is an empty array, never null.
			if out.Items == nil {
				t.Errorf("items = null, want an empty array: %s", rec.Body.String())
			}
		})
	}

	// The four filters arrive parsed, and the search is trimmed.
	svc := &fakeMailSvc{}
	h := newMailTestRouter(svc, nil)
	rec := doMailRequest(t, h, http.MethodGet, "/projects/"+project.String()+"/mail/threads?mailbox="+mailboxID.String()+
		"&task="+taskID.String()+"&status=resolved&q=%20%20invoice%2042%20", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.filter.MailboxID == nil || *svc.filter.MailboxID != mailboxID {
		t.Errorf("mailbox filter = %v", svc.filter.MailboxID)
	}
	if svc.filter.TaskID == nil || *svc.filter.TaskID != taskID {
		t.Errorf("task filter = %v", svc.filter.TaskID)
	}
	if svc.filter.Status == nil || *svc.filter.Status != status {
		t.Errorf("status filter = %v", svc.filter.Status)
	}
	if svc.filter.Search != "invoice 42" {
		t.Errorf("search = %q, want the trimmed value", svc.filter.Search)
	}
}

// TestGetThreadClearsTheBadgeQuietly is the documented asymmetry of that route: opening a
// request writes its badge, and a badge write that fails must not turn a good read into an
// error the screen would show as a lost letter.
func TestGetThreadClearsTheBadgeQuietly(t *testing.T) {
	project := uuid.New()
	threadID := uuid.New()
	unread := 3

	detail := func() *maildom.ThreadDetail {
		return &maildom.ThreadDetail{
			Thread: &maildom.Thread{ID: threadID, ProjectID: &project, UnreadCount: unread, MessageCount: 2},
			Messages: []*maildom.Message{
				{ID: uuid.New(), ThreadID: threadID, Seen: false},
				{ID: uuid.New(), ThreadID: threadID, Seen: false},
			},
			BodyPending: 1,
		}
	}
	svc := &fakeMailSvc{thread: detail()}
	h := newMailTestRouter(svc, nil)
	path := "/projects/" + project.String() + "/mail/threads/" + threadID.String()

	rec := doMailRequest(t, h, http.MethodGet, path, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Thread struct {
			UnreadCount int `json:"unread_count"`
		} `json:"thread"`
		Messages    []struct{ Seen bool } `json:"messages"`
		BodyPending int                   `json:"body_pending"`
	}
	if err := json.Unmarshal(decodeMail(t, rec).Data, &out); err != nil {
		t.Fatal(err)
	}
	if out.Thread.UnreadCount != 0 {
		t.Errorf("unread_count = %d, want 0 after a badge clear", out.Thread.UnreadCount)
	}
	for i, m := range out.Messages {
		if !m.Seen {
			t.Errorf("message %d still reports unseen", i)
		}
	}
	if out.BodyPending != 1 {
		t.Errorf("body_pending = %d, want the service's count", out.BodyPending)
	}
	if len(svc.seenIDs) != 1 || svc.seenIDs[0] != threadID {
		t.Errorf("seen calls = %v, want exactly this thread", svc.seenIDs)
	}

	// The write failing is still a good read.
	failing := &fakeMailSvc{thread: detail(), seenErr: maildom.ErrThreadNotFound}
	h2 := newMailTestRouter(failing, nil)
	rec = doMailRequest(t, h2, http.MethodGet, path, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("a failed badge write turned the read into %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(decodeMail(t, rec).Data, &out); err != nil {
		t.Fatal(err)
	}
	if out.Thread.UnreadCount != unread {
		t.Errorf("unread_count = %d, want %d: the answer must not claim a clear that failed", out.Thread.UnreadCount, unread)
	}

	// Nothing unread means nothing to write: the board's refetch is not a per-look update.
	quiet := &fakeMailSvc{thread: &maildom.ThreadDetail{Thread: &maildom.Thread{ID: threadID, ProjectID: &project}}}
	h3 := newMailTestRouter(quiet, nil)
	if rec := doMailRequest(t, h3, http.MethodGet, path, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(quiet.seenIDs) != 0 {
		t.Errorf("a thread with no unread letters still wrote a badge: %v", quiet.seenIDs)
	}
}

// TestMailHandlerTriageInput is what the two buttons of the board send: an unassigned
// move must not clear an assignee it was never asked about, and clearing is its own flag.
func TestMailHandlerTriageInput(t *testing.T) {
	project := uuid.New()
	threadID := uuid.New()
	assignee := uuid.New()
	svc := &fakeMailSvc{thread: &maildom.ThreadDetail{Thread: &maildom.Thread{
		ID: threadID, ProjectID: &project, TriageStatus: maildom.TriageNew,
	}}}
	h := newMailTestRouter(svc, nil)
	path := "/projects/" + project.String() + "/mail/threads/" + threadID.String()

	rec := doMailRequest(t, h, http.MethodPatch, path, `{"status":"resolved","resolution_reason":"answered","assignee_id":"`+assignee.String()+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.triageFor != threadID {
		t.Errorf("triage was written to %v, want %v", svc.triageFor, threadID)
	}
	if svc.triage.Status == nil || *svc.triage.Status != maildom.TriageResolved {
		t.Errorf("status = %v", svc.triage.Status)
	}
	if svc.triage.Reason == nil || *svc.triage.Reason != maildom.ResolutionAnswered {
		t.Errorf("reason = %v, want the reason the screen chose", svc.triage.Reason)
	}
	if svc.triage.AssigneeID == nil || *svc.triage.AssigneeID != assignee || svc.triage.ClearAssignee {
		t.Errorf("assignee = %+v", svc.triage)
	}

	// An empty body is not a move: nothing is invented for the fields a form omitted.
	if rec := doMailRequest(t, h, http.MethodPatch, path, `{"clear_assignee":true}`, nil); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.triage.Status != nil || svc.triage.Reason != nil || svc.triage.AssigneeID != nil || !svc.triage.ClearAssignee {
		t.Errorf("an unassigned move invented input: %+v", svc.triage)
	}
}

// TestMailIdempotencyKeyPrefersTheHeader is the retry contract: the header is what an HTTP
// client's retry layer sets, so it wins over a body a caller may have left stale, and a
// blank header is no key at all rather than a reason to lose the body's.
func TestMailIdempotencyKeyPrefersTheHeader(t *testing.T) {
	project := uuid.New()
	mailboxID := uuid.New()
	threadID := uuid.New()
	actor := uuid.New()

	cases := []struct {
		name   string
		header string
		body   string
		want   string
	}{
		{name: "the header wins", header: "hdr-key", body: `{"text":"hi","idempotency_key":"body-key"}`, want: "hdr-key"},
		{name: "the body is the fallback", body: `{"text":"hi","idempotency_key":"body-key"}`, want: "body-key"},
		{name: "a blank header falls back", header: "   ", body: `{"text":"hi","idempotency_key":"body-key"}`, want: "body-key"},
		{name: "both are trimmed", header: " hdr-key ", body: `{"text":"hi"}`, want: "hdr-key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeMailSvc{
				mailbox: &maildom.Mailbox{ID: mailboxID, ProjectID: &project, AllowSend: true, Status: maildom.MailboxActive},
				thread: &maildom.ThreadDetail{Thread: &maildom.Thread{
					ID: threadID, MailboxID: mailboxID, ProjectID: &project,
				}},
				entry: &maildom.OutboxEntry{ID: uuid.New(), MailboxID: mailboxID, IdempotencyKey: tc.want},
			}
			h := newMailTestRouter(svc, nil)
			for _, route := range []struct{ name, method, path string }{
				{name: "reply", method: http.MethodPost, path: "/projects/" + project.String() + "/mail/threads/" + threadID.String() + "/messages"},
				{name: "send", method: http.MethodPost, path: "/projects/" + project.String() + "/mail/send"},
			} {
				svc.sends = 0
				body := tc.body
				if route.name == "send" {
					body = strings.Replace(body, "{", `{"mailbox_id":"`+mailboxID.String()+`","to":["a@b.example"],`, 1)
				}
				req := httptest.NewRequestWithContext(middleware.WithActorID(context.Background(), actor), route.method, route.path, bytes.NewBufferString(body))
				req.Header.Set("Content-Type", "application/json")
				if tc.header != "" {
					req.Header.Set("Idempotency-Key", tc.header)
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusCreated {
					t.Fatalf("%s: status = %d: %s", route.name, rec.Code, rec.Body.String())
				}
				if svc.sent.IdempotencyKey != tc.want {
					t.Errorf("%s: idempotency key = %q, want %q", route.name, svc.sent.IdempotencyKey, tc.want)
				}
			}
		})
	}
}

// TestReplyAnswersTheRequestItWasReadFrom is the composer's contract: the mailbox and the
// request come from the thread, so a body cannot aim an answer at another address or split
// one conversation into two.
func TestReplyAnswersTheRequestItWasReadFrom(t *testing.T) {
	project := uuid.New()
	mailboxID := uuid.New()
	threadID := uuid.New()
	otherMailbox := uuid.New()
	actor := uuid.New()
	svc := &fakeMailSvc{
		mailbox: &maildom.Mailbox{ID: mailboxID, ProjectID: &project},
		thread: &maildom.ThreadDetail{Thread: &maildom.Thread{
			ID: threadID, MailboxID: mailboxID, ProjectID: &project, Subject: "Invoice 42",
		}},
		entry: &maildom.OutboxEntry{ID: uuid.New(), MailboxID: mailboxID},
	}
	h := newMailTestRouter(svc, nil)
	body := `{"to":["customer@example"],"subject":"Re: Invoice 42","text":"done","thread_id":"` + uuid.NewString() + `","mailbox_id":"` + otherMailbox.String() + `"}`
	rec := doMailRequest(t, h, http.MethodPost, "/projects/"+project.String()+"/mail/threads/"+threadID.String()+"/messages", body, &actor)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.sent.MailboxID != mailboxID {
		t.Errorf("the reply was queued on %v, not the request's mailbox %v", svc.sent.MailboxID, mailboxID)
	}
	if svc.sent.ThreadID == nil || *svc.sent.ThreadID != threadID {
		t.Errorf("the reply left its request: %+v", svc.sent.ThreadID)
	}
	if svc.sent.AccountID == nil || *svc.sent.AccountID != actor {
		t.Errorf("the reply is not attributed to the caller: %v", svc.sent.AccountID)
	}
	if strings.Join(svc.sent.To, ",") != "customer@example" || svc.sent.Text != "done" {
		t.Errorf("the composed letter was not forwarded: %+v", svc.sent)
	}
}

// TestSendRefusesAnotherProjectsMailboxAsMissing is the one route where the mailbox comes
// from the body, so the answer has to be the row's absence rather than a sentence about
// whose mailbox it is.
func TestSendRefusesAnotherProjectsMailboxAsMissing(t *testing.T) {
	project := uuid.New()
	other := uuid.New()
	mailboxID := uuid.New()
	actor := uuid.New()
	svc := &fakeMailSvc{mailbox: &maildom.Mailbox{ID: mailboxID, ProjectID: &other}}
	h := newMailTestRouter(svc, nil)
	rec := doMailRequest(t, h, http.MethodPost, "/projects/"+project.String()+"/mail/send",
		`{"mailbox_id":"`+mailboxID.String()+`","to":["a@b.example"],"text":"hi","idempotency_key":"k"}`, &actor)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if code := decodeMail(t, rec).ErrorCode; code != string(apierr.CodeMailboxNotFound) {
		t.Errorf("error_code = %q, want %q", code, apierr.CodeMailboxNotFound)
	}
	if svc.sends != 0 {
		t.Error("a letter was queued from another project's mailbox")
	}
}

// TestCreateTaskReportsTheCallerAsAMember pins that tasks.reporter_id is a project_members
// id and that the lookup happens inside the request's project: a service account holding
// mail:write is not automatically someone the board may record as reporting a task.
func TestCreateTaskReportsTheCallerAsAMember(t *testing.T) {
	project := uuid.New()
	mailboxID := uuid.New()
	threadID := uuid.New()
	memberID := uuid.New()
	otherMember := uuid.New()
	taskID := uuid.New()
	actor := uuid.New()

	svc := &fakeMailSvc{
		mailbox: &maildom.Mailbox{ID: mailboxID, ProjectID: &project},
		thread: &maildom.ThreadDetail{Thread: &maildom.Thread{
			ID: threadID, MailboxID: mailboxID, ProjectID: &project, Subject: "Invoice 42",
		}},
		taskID: taskID,
	}
	path := "/projects/" + project.String() + "/mail/threads/" + threadID.String() + "/task"

	// The reporter the caller sends in the body is not trusted: it is resolved here.
	members := &fakeMembers{member: &projectdom.ProjectMember{ID: memberID, ProjectID: project, AccountID: actor}}
	h := newMailTestRouter(svc, members)
	rec := doMailRequest(t, h, http.MethodPost, path, `{"assignee_ids":["`+otherMember.String()+`"]}`, &actor)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(members.asksProject) != 1 || members.asksProject[0] != project || members.asksAccount != actor {
		t.Errorf("member lookups = %v for account %v, want this project and this caller", members.asksProject, actor)
	}
	var out struct {
		Thread struct {
			ID uuid.UUID `json:"id"`
		} `json:"thread"`
		TaskID uuid.UUID `json:"task_id"`
	}
	if err := json.Unmarshal(decodeMail(t, rec).Data, &out); err != nil {
		t.Fatal(err)
	}
	if out.TaskID != taskID {
		t.Errorf("task_id = %v, want the created task %v so the screen can link its card", out.TaskID, taskID)
	}
	if out.Thread.ID != threadID {
		t.Errorf("thread.id = %v, want %v", out.Thread.ID, threadID)
	}

	// A caller who is not a member is refused rather than recorded as a reporter that no
	// project member row matches.
	notMember := &fakeMembers{err: projectdom.ErrMemberNotFound}
	rec = doMailRequest(t, newMailTestRouter(svc, notMember), http.MethodPost, path, `{}`, &actor)
	if rec.Code == http.StatusCreated || rec.Code == http.StatusOK {
		t.Fatalf("a non-member created a task: %d %s", rec.Code, rec.Body.String())
	}

	// Without the resolver attached the route says so instead of guessing a reporter.
	rec = doMailRequest(t, newMailTestRouter(svc, nil), http.MethodPost, path, `{}`, &actor)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body.String())
	}
}

// TestMailHandlerOAuthApplicationsAreWrittenByTheCaller checks the administrator's save:
// the provider is trimmed and validated before it reaches the service, and the row records
// who wrote the installation's registration.
func TestMailHandlerOAuthApplicationsAreWrittenByTheCaller(t *testing.T) {
	actor := uuid.New()
	secret := "new-secret"
	svc := &fakeMailSvc{
		app:      &maildom.OAuthApplication{Provider: maildom.ProviderYandex360, ClientID: "cid", HasCredential: true},
		statuses: map[maildom.Provider]bool{maildom.ProviderO365: true, maildom.ProviderYandex360: false},
	}
	h := newMailTestRouter(svc, nil)

	rec := doMailRequest(t, h, http.MethodPut, "/settings/mail/oauth",
		`{"provider":" yandex360 ","client_id":"cid","client_secret":"`+secret+`","redirect_url":"https://interstorm.example/cb","scopes":["mail"]}`, &actor)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.oauthIn.Provider != maildom.ProviderYandex360 {
		t.Errorf("provider = %q, want the trimmed one", svc.oauthIn.Provider)
	}
	if svc.oauthIn.ClientSecret == nil || *svc.oauthIn.ClientSecret != secret {
		t.Errorf("client_secret = %v, want the value forwarded", svc.oauthIn.ClientSecret)
	}
	if svc.oauthIn.UpdatedBy == nil || *svc.oauthIn.UpdatedBy != actor {
		t.Errorf("updated_by = %v, want the caller", svc.oauthIn.UpdatedBy)
	}
	// An absent secret keeps the stored one, which is the only way a form that cannot read
	// the secret back can be saved without erasing it.
	if rec := doMailRequest(t, h, http.MethodPut, "/settings/mail/oauth", `{"provider":"o365","client_id":"cid2","redirect_url":"https://interstorm.example/cb"}`, &actor); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.oauthIn.ClientSecret != nil {
		t.Errorf("client_secret = %q, want nil so the stored one survives", *svc.oauthIn.ClientSecret)
	}

	// The connect dialog learns which providers can offer a consent flow and nothing about
	// the registration it would use.
	rec = doMailRequest(t, h, http.MethodGet, "/projects/"+uuid.NewString()+"/mail/oauth-statuses", "", &actor)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Providers map[string]bool `json:"providers"`
	}
	if err := json.Unmarshal(decodeMail(t, rec).Data, &out); err != nil {
		t.Fatal(err)
	}
	if !out.Providers["o365"] || out.Providers["yandex360"] || out.Providers["generic"] {
		t.Errorf("providers = %v", out.Providers)
	}
	if strings.Contains(rec.Body.String(), "cid") {
		t.Errorf("the dialog was handed a client id: %s", rec.Body.String())
	}

	if rec := doMailRequest(t, h, http.MethodDelete, "/settings/mail/oauth/vk_workspace", "", &actor); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if svc.deletedProvider != maildom.ProviderVKWorkspace {
		t.Errorf("deleted provider = %q", svc.deletedProvider)
	}
	// An anonymous caller reaches no route here: the settings block is not the way in.
	if rec := doMailRequest(t, h, http.MethodGet, "/settings/mail/oauth", "", nil); rec.Code != http.StatusOK {
		t.Fatalf("the list needs no caller identity to read: %d %s", rec.Code, rec.Body.String())
	}
}

// mailThreads builds a page of requests so a paging test can be measured against a limit.
func mailThreads(n int) []*maildom.Thread {
	out := make([]*maildom.Thread, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, &maildom.Thread{ID: uuid.New(), Subject: "Invoice"})
	}
	return out
}

func intPtr(n int) *int { return &n }

func derefInt(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}
