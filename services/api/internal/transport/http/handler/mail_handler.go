package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/InterstormPRO/interstorm/services/api/internal/apierr"
	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	projectdom "github.com/InterstormPRO/interstorm/services/api/internal/domain/project"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/dto"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/middleware"
	"github.com/InterstormPRO/interstorm/services/api/internal/transport/http/presenter"
)

// MailHandler serves the mail service desk: a project's connected team mailboxes,
// the requests their letters form, the letters and their parts, and the send
// ledger.
//
// Every route is gated on the project (see router.go), because mail:read,
// mail:write and mail:connect are project-scoped actions with no platform root —
// the same shape the connectors and the environments use. What a project gate
// cannot say is whether the row in the URL belongs to that project, so the
// handlers check it themselves and answer "not found" when it does not: another
// project's mailbox id, request id or letter id is refused without confirming the
// id exists, exactly as the drive handler does for a connector.
type MailHandler struct {
	svc maildom.Service
	// memberRepo resolves the caller's project_members.id, which is what
	// tasks.reporter_id points at: a task created from a request is reported by
	// the member who clicked, not by the account that signed in.
	memberRepo projectdom.MemberRepository
}

// NewMailHandler returns a handler wired to the mail service.
func NewMailHandler(svc maildom.Service) *MailHandler {
	return &MailHandler{svc: svc}
}

// WithMemberRepo attaches the project member repository CreateTask needs. Without
// it the route answers an error rather than creating a task with a reporter that
// no project member row matches.
func (h *MailHandler) WithMemberRepo(repo projectdom.MemberRepository) *MailHandler {
	h.memberRepo = repo
	return h
}

// Mailboxes -------------------------------------------------------------------

// ListMailboxes handles GET /projects/{projectId}/mailboxes.
func (h *MailHandler) ListMailboxes(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	mailboxes, err := h.svc.ListMailboxes(r.Context(), projectID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MailboxesResponse{Items: dto.MailboxesFromEntities(mailboxes)})
}

// GetMailbox handles GET /projects/{projectId}/mailboxes/{mailboxId}.
func (h *MailHandler) GetMailbox(w http.ResponseWriter, r *http.Request) {
	mailbox, ok := h.visibleMailbox(w, r)
	if !ok {
		return
	}
	presenter.OK(w, r, dto.MailboxFromEntity(mailbox))
}

// CreateMailbox handles POST /projects/{projectId}/mailboxes. The project comes
// from the path, so a caller cannot aim a mailbox at one it is allowed to write
// to and save it somewhere else.
func (h *MailHandler) CreateMailbox(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	callerID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.CreateMailboxRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	mailbox, err := h.svc.CreateMailbox(r.Context(), maildom.CreateMailboxInput{
		ProjectID:   &projectID,
		Provider:    maildom.Provider(strings.TrimSpace(req.Provider)),
		Email:       req.Email,
		DisplayName: req.DisplayName,
		AuthKind:    maildom.AuthKind(strings.TrimSpace(req.AuthKind)),
		Credential:  req.Credential,
		Username:    req.Username,
		ImapHost:    req.ImapHost,
		ImapPort:    req.ImapPort,
		SmtpHost:    req.SmtpHost,
		SmtpPort:    req.SmtpPort,
		Folders:     req.Folders,
		BodyWindow:  req.BodyWindowDays,
		AllowSend:   req.AllowSend,
		CreatedBy:   &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.MailboxFromEntity(mailbox))
}

// UpdateMailbox handles PATCH /projects/{projectId}/mailboxes/{mailboxId}.
func (h *MailHandler) UpdateMailbox(w http.ResponseWriter, r *http.Request) {
	mailbox, ok := h.projectMailbox(w, r)
	if !ok {
		return
	}
	var req dto.UpdateMailboxRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.Credential != nil && strings.TrimSpace(*req.Credential) == "" {
		// Blank is what an untouched password field marshals to, and reading it as
		// "clear the stored credential" would break a working mailbox on an edit
		// that never meant to. Revoking and deleting are the ways to stop a mailbox.
		presenter.Error(w, r, maildom.ErrCredentialRequired)
		return
	}
	updated, err := h.svc.UpdateMailbox(r.Context(), mailbox.ID, maildom.UpdateMailboxInput{
		DisplayName: req.DisplayName,
		Email:       req.Email,
		Username:    req.Username,
		AuthKind:    authKindPtr(req.AuthKind),
		ImapHost:    req.ImapHost,
		ImapPort:    req.ImapPort,
		SmtpHost:    req.SmtpHost,
		SmtpPort:    req.SmtpPort,
		Folders:     req.Folders,
		BodyWindow:  req.BodyWindowDays,
		AllowSend:   req.AllowSend,
		Credential:  req.Credential,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MailboxFromEntity(updated))
}

// DeleteMailbox handles DELETE /projects/{projectId}/mailboxes/{mailboxId}. The
// threads and letters go with it — the schema cascades — which is the point of a
// delete a settings block confirms in words.
func (h *MailHandler) DeleteMailbox(w http.ResponseWriter, r *http.Request) {
	mailbox, ok := h.projectMailbox(w, r)
	if !ok {
		return
	}
	if err := h.svc.DeleteMailbox(r.Context(), mailbox.ID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// SetMailboxStatus handles PUT /projects/{projectId}/mailboxes/{mailboxId}/status:
// pause, resume, revoke.
func (h *MailHandler) SetMailboxStatus(w http.ResponseWriter, r *http.Request) {
	mailbox, ok := h.projectMailbox(w, r)
	if !ok {
		return
	}
	var req dto.SetMailboxStatusRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	updated, err := h.svc.SetMailboxStatus(r.Context(), mailbox.ID, maildom.MailboxStatus(strings.TrimSpace(req.Status)))
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MailboxFromEntity(updated))
}

// TestMailbox handles POST /projects/{projectId}/mailboxes/{mailboxId}/test.
//
// A provider that refuses the credential is the answer, not an error: the block
// has to show what the server said next to the field that fixes it.
func (h *MailHandler) TestMailbox(w http.ResponseWriter, r *http.Request) {
	mailbox, ok := h.projectMailbox(w, r)
	if !ok {
		return
	}
	result, err := h.svc.Test(r.Context(), mailbox.ID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MailTestFromDomain(result))
}

// SyncMailbox handles POST /projects/{projectId}/mailboxes/{mailboxId}/sync: one
// pass now, instead of on the worker's schedule.
func (h *MailHandler) SyncMailbox(w http.ResponseWriter, r *http.Request) {
	mailbox, ok := h.projectMailbox(w, r)
	if !ok {
		return
	}
	result, err := h.svc.Sync(r.Context(), mailbox.ID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.MailSyncFromDomain(result))
}

// ListOutbox handles GET /projects/{projectId}/mailboxes/{mailboxId}/outbox: the
// send ledger, including the rows that already went out.
func (h *MailHandler) ListOutbox(w http.ResponseWriter, r *http.Request) {
	mailbox, ok := h.visibleMailbox(w, r)
	if !ok {
		return
	}
	entries, err := h.svc.ListOutbox(r.Context(), mailbox.ID, maildom.MaxOutboxPageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OutboxEntriesResponse{Items: dto.OutboxFromEntities(entries)})
}

// Threads ---------------------------------------------------------------------

// ListThreads handles GET /projects/{projectId}/mail/threads — the triage board.
//
// status, mailbox, task and q are the board's four filters, limit and offset its
// paging. A page asks for one project, and the limit is clamped by the service
// rather than defaulted to everything: a mailbox with years of letters must not be
// walkable in one request.
func (h *MailHandler) ListThreads(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	query := r.URL.Query()
	filter := maildom.ThreadFilter{ProjectID: projectID, Search: strings.TrimSpace(query.Get("q"))}
	if raw := strings.TrimSpace(query.Get("mailbox")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid mailbox filter"))
			return
		}
		filter.MailboxID = &id
	}
	if raw := strings.TrimSpace(query.Get("task")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid task filter"))
			return
		}
		filter.TaskID = &id
	}
	if raw := strings.TrimSpace(query.Get("status")); raw != "" {
		status := maildom.TriageStatus(raw)
		if !status.Valid() {
			presenter.Error(w, r, maildom.ErrTriageTransitionInvalid)
			return
		}
		filter.Status = &status
	}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "limit must be a positive integer"))
			return
		}
		filter.Limit = n
	}
	if raw := strings.TrimSpace(query.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "offset must be zero or more"))
			return
		}
		filter.Offset = n
	}
	// Clamped the way the service clamps it, before the page is measured: next_offset
	// means "there is more" only against the limit that was actually applied, and an
	// absent one is a default rather than a request for zero rows.
	if filter.Limit <= 0 {
		filter.Limit = maildom.DefaultThreadPageSize
	}
	if filter.Limit > maildom.MaxThreadPageSize {
		filter.Limit = maildom.MaxThreadPageSize
	}
	threads, err := h.svc.ListThreads(r.Context(), filter)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// A short page is the end of the list. Saying so is what lets the board stop
	// asking instead of paging into an empty response it has to interpret.
	var next *int
	if len(threads) == filter.Limit {
		offset := filter.Offset + len(threads)
		next = &offset
	}
	presenter.OK(w, r, dto.ThreadsResponse{Items: dto.ThreadsFromEntities(threads), NextOffset: next})
}

// GetThread handles GET /projects/{projectId}/mail/threads/{threadId}.
func (h *MailHandler) GetThread(w http.ResponseWriter, r *http.Request) {
	detail, ok := h.projectThread(w, r)
	if !ok {
		return
	}
	// Opening a request is reading it, and the badge is the only thing that says so
	// on the board. It is deliberately silent: no event, no change-log row per look.
	if detail.Thread != nil && detail.Thread.UnreadCount > 0 {
		if err := h.svc.MarkThreadSeen(r.Context(), detail.Thread.ID); err != nil {
			// Still a good answer: the letters were read, only the badge did not
			// clear, and the list's own refetch corrects it.
			presenter.OK(w, r, dto.ThreadDetailFromDomain(detail))
			return
		}
		detail.Thread.UnreadCount = 0
		for _, message := range detail.Messages {
			message.Seen = true
		}
	}
	presenter.OK(w, r, dto.ThreadDetailFromDomain(detail))
}

// UpdateThread handles PATCH /projects/{projectId}/mail/threads/{threadId}: a
// triage move, an assignee, or both.
func (h *MailHandler) UpdateThread(w http.ResponseWriter, r *http.Request) {
	thread, ok := h.projectThreadRow(w, r)
	if !ok {
		return
	}
	var req dto.UpdateThreadRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	in := maildom.TriageInput{ClearAssignee: req.ClearAssignee}
	if req.Status != nil {
		status := maildom.TriageStatus(strings.TrimSpace(*req.Status))
		if !status.Valid() {
			presenter.Error(w, r, maildom.ErrTriageTransitionInvalid)
			return
		}
		in.Status = &status
	}
	if req.ResolutionReason != nil {
		reason := maildom.ResolutionReason(strings.TrimSpace(*req.ResolutionReason))
		in.Reason = &reason
	}
	if req.AssigneeID != nil {
		// The triage's assignee is an account, not a project member: whoever holds
		// mail:write in the project may take a request, and the column has no
		// foreign key to project_members to fail on a good answer.
		in.AssigneeID = req.AssigneeID
	}
	updated, err := h.svc.SetTriage(r.Context(), thread.ID, in)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ThreadFromEntity(updated))
}

// MarkThreadSeen handles POST /projects/{projectId}/mail/threads/{threadId}/seen
// for a screen that shows a request without opening it.
func (h *MailHandler) MarkThreadSeen(w http.ResponseWriter, r *http.Request) {
	thread, ok := h.projectThreadRow(w, r)
	if !ok {
		return
	}
	if err := h.svc.MarkThreadSeen(r.Context(), thread.ID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// Reply handles POST /projects/{projectId}/mail/threads/{threadId}/messages: the
// answer a person typed into a request.
//
// The mailbox and the threading headers come from the thread rather than the
// body. Answering from an address that was never part of the conversation is how
// a support team mails a client from the wrong project, and a composer-supplied
// In-Reply-To is how one conversation becomes two in the client's mail app.
func (h *MailHandler) Reply(w http.ResponseWriter, r *http.Request) {
	thread, ok := h.projectThreadRow(w, r)
	if !ok {
		return
	}
	callerID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.ReplyRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	entry, err := h.svc.Send(r.Context(), maildom.SendInput{
		MailboxID:      thread.MailboxID,
		ThreadID:       &thread.ID,
		AccountID:      &callerID,
		IdempotencyKey: mailIdempotencyKey(r, req.IdempotencyKey),
		To:             req.To,
		Cc:             req.Cc,
		Subject:        req.Subject,
		Text:           req.Text,
		HTML:           req.HTML,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.OutboxFromEntity(entry))
}

// Send handles POST /projects/{projectId}/mail/send: a new letter from one of the
// project's mailboxes, which opens its own request.
func (h *MailHandler) Send(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	callerID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.SendRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	// The mailbox is checked before the letter is queued, so a request aimed at
	// another project's address is refused as missing rather than as not yours.
	mailbox, err := h.svc.GetMailbox(r.Context(), req.MailboxID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if !sameProject(mailbox.ProjectID, projectID) {
		presenter.Error(w, r, maildom.ErrMailboxNotFound)
		return
	}
	entry, err := h.svc.Send(r.Context(), maildom.SendInput{
		MailboxID:      mailbox.ID,
		ThreadID:       req.ThreadID,
		AccountID:      &callerID,
		IdempotencyKey: mailIdempotencyKey(r, req.IdempotencyKey),
		To:             req.To,
		Cc:             req.Cc,
		Subject:        req.Subject,
		Text:           req.Text,
		HTML:           req.HTML,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.Created(w, r, dto.OutboxFromEntity(entry))
}

// FetchBody handles POST /projects/{projectId}/mail/messages/{messageId}/body: the
// body of a letter stored as headers only, fetched from the mailbox now.
//
// It is a POST because it is not a read of stored state: it reaches the provider.
// A letter whose body is already stored answers the same way, which is what lets
// the screen retry a fetch that timed out without asking anything first.
func (h *MailHandler) FetchBody(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	messageID, err := parseMailID(r, "messageId", "invalid message id")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	message, err := h.svc.GetMessage(r.Context(), messageID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if !h.messageInProject(w, r, projectID, message) {
		return
	}
	presenter.OK(w, r, dto.MessageFromEntity(message))
}

// ListAttachments handles GET /projects/{projectId}/mail/messages/{messageId}/attachments.
func (h *MailHandler) ListAttachments(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	messageID, err := parseMailID(r, "messageId", "invalid message id")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	message, err := h.svc.GetMessage(r.Context(), messageID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	if !h.messageInProject(w, r, projectID, message) {
		return
	}
	attachments, err := h.svc.ListAttachments(r.Context(), message.ID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.AttachmentsResponse{Items: dto.AttachmentsFromEntities(attachments)})
}

// Tasks -----------------------------------------------------------------------

// LinkTask handles PUT /projects/{projectId}/mail/threads/{threadId}/task: the
// request becomes this existing task. Re-linking is allowed — "it belongs to that
// other task" is a correction, not a second link.
func (h *MailHandler) LinkTask(w http.ResponseWriter, r *http.Request) {
	thread, ok := h.projectThreadRow(w, r)
	if !ok {
		return
	}
	var req dto.LinkTaskRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	if req.TaskID == uuid.Nil {
		presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "task_id is required"))
		return
	}
	updated, err := h.svc.LinkTask(r.Context(), thread.ID, req.TaskID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ThreadFromEntity(updated))
}

// UnlinkTask handles DELETE /projects/{projectId}/mail/threads/{threadId}/task.
// The request stays whatever triage said it was: an unlinked request is still a
// request.
func (h *MailHandler) UnlinkTask(w http.ResponseWriter, r *http.Request) {
	thread, ok := h.projectThreadRow(w, r)
	if !ok {
		return
	}
	updated, err := h.svc.UnlinkTask(r.Context(), thread.ID)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.ThreadFromEntity(updated))
}

// CreateTask handles POST /projects/{projectId}/mail/threads/{threadId}/task: the
// task is made from the request and linked in one call, so a person never holds a
// half-finished action — a request whose task was created but not linked, or the
// other way round.
func (h *MailHandler) CreateTask(w http.ResponseWriter, r *http.Request) {
	thread, ok := h.projectThreadRow(w, r)
	if !ok {
		return
	}
	var req dto.CreateThreadTaskRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	// tasks.reporter_id is a project_members id, so the caller is resolved inside the
	// project rather than passed as its account — the same reasoning the annotation's
	// create-task route states. It also proves membership, which the project gate on
	// mail:write alone would not: a service account allowed to write mail on a project
	// is not necessarily someone the board can record as reporting a task.
	reporterID, err := callerMemberID(r, h.memberRepo, thread.ProjectIDOrDefault())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	updated, taskID, err := h.svc.CreateTaskFromThread(r.Context(), thread.ID, maildom.CreateThreadTaskInput{
		TaskTypeID:  req.TaskTypeID,
		StatusID:    req.StatusID,
		AssigneeIDs: req.AssigneeIDs,
		ReporterID:  reporterID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// The task's id rides beside the thread: the screen links the card it just
	// created without a second read to learn it.
	presenter.Created(w, r, dto.ThreadTaskResponse{Thread: dto.ThreadFromEntity(updated), TaskID: taskID})
}

// OAuth -----------------------------------------------------------------------

// OAuthStatuses handles GET /projects/{projectId}/mail/oauth-statuses: which
// providers can offer a consent flow here. The connect dialog needs it to decide
// whether to offer the mode at all, and it carries no client id — a member
// choosing how to log in has no use for the administrator's registration.
func (h *MailHandler) OAuthStatuses(w http.ResponseWriter, r *http.Request) {
	statuses, err := h.svc.OAuthStatuses(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OAuthStatusesResponse{Providers: dto.OAuthStatusesFromDomain(statuses)})
}

// AdminListOAuthApplications handles GET /settings/mail/oauth.
func (h *MailHandler) AdminListOAuthApplications(w http.ResponseWriter, r *http.Request) {
	apps, err := h.svc.ListOAuthApplications(r.Context())
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OAuthApplicationsResponse{Items: dto.OAuthApplicationsFromEntities(apps)})
}

// AdminPutOAuthApplication handles PUT /settings/mail/oauth: one provider's
// registration, written by an administrator.
func (h *MailHandler) AdminPutOAuthApplication(w http.ResponseWriter, r *http.Request) {
	callerID, ok := requireAccountID(w, r)
	if !ok {
		return
	}
	var req dto.PutOAuthApplicationRequest
	if !middleware.BindJSON(w, r, &req) {
		return
	}
	app, err := h.svc.PutOAuthApplication(r.Context(), maildom.OAuthApplicationInput{
		Provider:     maildom.Provider(strings.TrimSpace(req.Provider)),
		ClientID:     req.ClientID,
		ClientSecret: req.ClientSecret,
		RedirectURL:  req.RedirectURL,
		AuthorizeURL: req.AuthorizeURL,
		TokenURL:     req.TokenURL,
		Scopes:       req.Scopes,
		UpdatedBy:    &callerID,
	})
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.OK(w, r, dto.OAuthApplicationFromEntity(app))
}

// AdminDeleteOAuthApplication handles DELETE /settings/mail/oauth/{provider}: the
// tenant switches its mailboxes back to app passwords.
func (h *MailHandler) AdminDeleteOAuthApplication(w http.ResponseWriter, r *http.Request) {
	provider := maildom.Provider(strings.TrimSpace(chi.URLParam(r, "provider")))
	if !provider.Valid() {
		presenter.Error(w, r, maildom.ErrProviderInvalid)
		return
	}
	if err := h.svc.DeleteOAuthApplication(r.Context(), provider); err != nil {
		presenter.Error(w, r, err)
		return
	}
	presenter.NoContent(w)
}

// Ownership -------------------------------------------------------------------

// projectMailbox resolves {mailboxId} and confirms the row belongs to the project in
// the path. It is what every route that changes a connection uses: the address, the
// hosts, the credential, the status, and the two calls that write back what the
// provider said. No project's mail:connect reaches another project's mailbox.
func (h *MailHandler) projectMailbox(w http.ResponseWriter, r *http.Request) (*maildom.Mailbox, bool) {
	projectID, mailbox, ok := h.lookupMailbox(w, r)
	if !ok {
		return nil, false
	}
	if !sameProject(mailbox.ProjectID, projectID) {
		presenter.Error(w, r, maildom.ErrMailboxNotFound)
		return nil, false
	}
	return mailbox, true
}

// visibleMailbox is the read-only half of the same check, and the reason it exists is
// the mailbox list: Service.ListMailboxes answers a project's own rows plus the
// workspace-wide ones (see mailsvc), so a detail read that refused such a row would
// leave the settings block holding a card that cannot be opened. Reading an address
// shared with every project is what sharing it means; changing it is not.
func (h *MailHandler) visibleMailbox(w http.ResponseWriter, r *http.Request) (*maildom.Mailbox, bool) {
	projectID, mailbox, ok := h.lookupMailbox(w, r)
	if !ok {
		return nil, false
	}
	if !readableIn(mailbox.ProjectID, projectID) {
		presenter.Error(w, r, maildom.ErrMailboxNotFound)
		return nil, false
	}
	return mailbox, true
}

// lookupMailbox parses the two path ids and reads the row, answering for the request
// itself when any of that fails.
func (h *MailHandler) lookupMailbox(w http.ResponseWriter, r *http.Request) (uuid.UUID, *maildom.Mailbox, bool) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, nil, false
	}
	mailboxID, err := parseMailID(r, "mailboxId", "invalid mailbox id")
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, nil, false
	}
	mailbox, err := h.svc.GetMailbox(r.Context(), mailboxID)
	if err != nil {
		presenter.Error(w, r, err)
		return uuid.Nil, nil, false
	}
	return projectID, mailbox, true
}

// projectThreadRow resolves {threadId} for the routes that only need the thread:
// the triage, the link, the reply.
func (h *MailHandler) projectThreadRow(w http.ResponseWriter, r *http.Request) (*maildom.Thread, bool) {
	detail, ok := h.projectThread(w, r)
	if !ok {
		return nil, false
	}
	return detail.Thread, true
}

// projectThread resolves {threadId} and reads it with its letters, checking the
// project once: the thread's own denormalised project_id is what the list filtered
// on, so it is the value the row was found by. Unlike a mailbox, a request of a
// workspace-wide mailbox belongs to no project's list at all — the query is
// `t.project_id = $1` — so refusing one here agrees with the list rather than
// contradicting it.
func (h *MailHandler) projectThread(w http.ResponseWriter, r *http.Request) (*maildom.ThreadDetail, bool) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return nil, false
	}
	threadID, err := parseMailID(r, "threadId", "invalid thread id")
	if err != nil {
		presenter.Error(w, r, err)
		return nil, false
	}
	detail, err := h.svc.GetThread(r.Context(), threadID)
	if err != nil {
		presenter.Error(w, r, err)
		return nil, false
	}
	if detail.Thread == nil {
		// A thread the repository answered with no row for is the same fact as a
		// missing one, and the screen's answer has to be the code that says so.
		presenter.Error(w, r, maildom.ErrThreadNotFound)
		return nil, false
	}
	if !sameProject(detail.Thread.ProjectID, projectID) {
		presenter.Error(w, r, maildom.ErrThreadNotFound)
		return nil, false
	}
	return detail, true
}

// messageInProject is the letter's own version of the same check. It walks to the
// mailbox rather than trusting the letter, because a letter's project is its
// mailbox's — the denormalised column lives on the thread. Both of this handler's
// letter routes only read, so the shared mailbox's letters are readable too.
func (h *MailHandler) messageInProject(w http.ResponseWriter, r *http.Request, projectID uuid.UUID, message *maildom.Message) bool {
	if message == nil {
		presenter.Error(w, r, maildom.ErrMessageNotFound)
		return false
	}
	mailbox, err := h.svc.GetMailbox(r.Context(), message.MailboxID)
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	if !readableIn(mailbox.ProjectID, projectID) {
		presenter.Error(w, r, maildom.ErrMessageNotFound)
		return false
	}
	return true
}

// sameProject reports whether a row belongs to the project named in the path. It is
// the write rule: no project changes a connection or a request it does not own.
func sameProject(row *uuid.UUID, projectID uuid.UUID) bool {
	return row != nil && *row == projectID
}

// readableIn is the read rule: the project's own rows, and the workspace-wide ones
// every project may read.
func readableIn(row *uuid.UUID, projectID uuid.UUID) bool {
	return row == nil || *row == projectID
}

// parseMailID reads one {param} from the path as a uuid.
func parseMailID(r *http.Request, param, message string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, param))
	if err != nil {
		return uuid.Nil, apierr.New(apierr.CodeBadRequest, message)
	}
	return id, nil
}

// mailIdempotencyKey is the caller's send key, with the header winning over the
// body: the header is what an HTTP client's retry layer sets, independent of the
// payload, and a retry that lost the body must still be one letter.
func mailIdempotencyKey(r *http.Request, fromBody string) string {
	if header := strings.TrimSpace(r.Header.Get("Idempotency-Key")); header != "" {
		return header
	}
	return strings.TrimSpace(fromBody)
}

// authKindPtr maps an optional body field to the domain's kind. An absent field
// stays nil, which means "leave the stored kind alone"; a present one is validated
// by the service, which is where the sentence about a kind this build does not
// speak belongs.
func authKindPtr(kind *string) *maildom.AuthKind {
	if kind == nil {
		return nil
	}
	value := maildom.AuthKind(strings.TrimSpace(*kind))
	return &value
}
