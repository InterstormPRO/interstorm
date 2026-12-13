package dto

import (
	"time"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
)

// The mail service desk's wire shape. Two rules hold across all of it.
//
// A credential never leaves the server. A mailbox answers has_credential and an
// OAuth application answers the same, which is all a form can show without
// turning a stored password into a readable field — the same contract the drive
// connectors use (see DriveConnectionResponse).
//
// The worker's cursor never leaves the server either. uidvalidity, last_uid and
// highest_modseq answer "does my cursor still describe this folder", a question
// only a pass asks; the settings block wants to know why mail is late, which is
// what last_error, next_attempt_at and consecutive_failures say.

// MailboxResponse is one connected team address.
type MailboxResponse struct {
	ID uuid.UUID `json:"id"`
	// ProjectID nil is a workspace-wide mailbox. Slice 1 only creates project
	// rows; the field is here so the settings block can tell the two apart the
	// day the second one exists.
	ProjectID *uuid.UUID `json:"project_id"`
	Provider  string     `json:"provider"`
	Email     string     `json:"email"`
	// DisplayName is what a recipient sees before the address.
	DisplayName string `json:"display_name"`
	AuthKind    string `json:"auth_kind"`
	// The four host fields are what the address is actually used with: a preset
	// arrives filled in, so the form shows the real server rather than a blank
	// "use the default".
	ImapHost string `json:"imap_host"`
	ImapPort int    `json:"imap_port"`
	SmtpHost string `json:"smtp_host"`
	SmtpPort int    `json:"smtp_port"`
	Username string `json:"username"`
	// HasCredential false on an oauth mailbox means it waits for its consent
	// round trip, which the block shows as "нужно войти".
	HasCredential  bool       `json:"has_credential"`
	TokenExpiresAt *time.Time `json:"token_expires_at"`
	Folders        []string   `json:"folders"`
	// BodyWindowDays is the activity window: 0 stores headers only.
	BodyWindowDays int        `json:"body_window_days"`
	AllowSend      bool       `json:"allow_send"`
	Status         string     `json:"status"`
	LastSyncAt     *time.Time `json:"last_sync_at"`
	NextAttemptAt  *time.Time `json:"next_attempt_at"`
	// ConsecutiveFailures and LastError are the block's answer to "почему писем
	// нет" — a number and the provider's own sentence, not a log dive.
	ConsecutiveFailures int        `json:"consecutive_failures"`
	LastError           string     `json:"last_error"`
	CreatedBy           *uuid.UUID `json:"created_by"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// MailboxesResponse is one project's mailboxes.
type MailboxesResponse struct {
	Items []MailboxResponse `json:"items"`
}

// ThreadResponse is one request: the letters that arrived about it, where triage
// stands, and the task it became.
type ThreadResponse struct {
	ID        uuid.UUID  `json:"id"`
	MailboxID uuid.UUID  `json:"mailbox_id"`
	ProjectID *uuid.UUID `json:"project_id"`
	Subject   string     `json:"subject"`
	// TaskID is the one task this request produced. Nil means it never became one.
	TaskID           *uuid.UUID `json:"task_id"`
	TriageStatus     string     `json:"triage_status"`
	ResolutionReason string     `json:"resolution_reason"`
	AssigneeID       *uuid.UUID `json:"assignee_id"`
	FirstMessageAt   time.Time  `json:"first_message_at"`
	LastMessageAt    time.Time  `json:"last_message_at"`
	UnreadCount      int        `json:"unread_count"`
	MessageCount     int        `json:"message_count"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// ThreadsResponse is one page of the triage list.
//
// Paging is by offset rather than a cursor, because the list is filtered by a
// status the page itself changes: a cursor over rows that move between two
// columns of the same board is a cursor nobody can interpret. NextOffset is
// absent once the page came back short, which is the screen's "that is all of
// them" rather than an empty page to discover.
type ThreadsResponse struct {
	Items      []ThreadResponse `json:"items"`
	NextOffset *int             `json:"next_offset,omitempty"`
}

// MessageResponse is one letter. BodyText and BodyHTML are empty while BodyState
// is headers_only, which is the screen's "загрузить" button rather than an empty
// pane.
type MessageResponse struct {
	ID        uuid.UUID `json:"id"`
	ThreadID  uuid.UUID `json:"thread_id"`
	MailboxID uuid.UUID `json:"mailbox_id"`
	// MessageID is empty on a letter that carried none; it is not a missing row.
	MessageID string    `json:"message_id"`
	Direction string    `json:"direction"`
	FromAddr  string    `json:"from_addr"`
	FromName  string    `json:"from_name"`
	ToAddrs   []string  `json:"to_addrs"`
	CcAddrs   []string  `json:"cc_addrs"`
	Subject   string    `json:"subject"`
	SentAt    time.Time `json:"sent_at"`
	SizeBytes int64     `json:"size_bytes"`
	// HasAttachments says the letter carried parts. The rows themselves are a
	// separate read (see AttachmentResponse); a triage list shows the paperclip
	// without loading them.
	HasAttachments bool `json:"has_attachments"`
	// IsAutoSender marks an out-of-office reply, an NDN or a list notice: stored,
	// shown, and never a request that reopened itself.
	IsAutoSender bool   `json:"is_auto_sender"`
	BodyState    string `json:"body_state"`
	BodyText     string `json:"body_text"`
	BodyHTML     string `json:"body_html"`
	// BodyFetchedAt is when a headers_only letter's body arrived, so the screen
	// can say "получено только что".
	BodyFetchedAt *time.Time `json:"body_fetched_at"`
	Seen          bool       `json:"seen"`
	Flags         []string   `json:"flags"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// ThreadDetailResponse is a request with its letters, oldest first, which is what
// the thread screen renders in one read.
type ThreadDetailResponse struct {
	Thread   ThreadResponse    `json:"thread"`
	Mailbox  *MailboxResponse  `json:"mailbox,omitempty"`
	Messages []MessageResponse `json:"messages"`
	// BodyPending counts the letters stored as headers only. The screen offers
	// one "load the rest" action for the number instead of a button per letter.
	BodyPending int `json:"body_pending"`
}

// AttachmentResponse is one part of one letter. Stored says the bytes were
// fetched; the name and the size are known from the headers either way, which is
// what a triage screen shows before anyone asks for the file.
type AttachmentResponse struct {
	ID           uuid.UUID  `json:"id"`
	PartName     string     `json:"part_name"`
	FileName     string     `json:"file_name"`
	ContentType  string     `json:"content_type"`
	SizeBytes    int64      `json:"size_bytes"`
	Stored       bool       `json:"stored"`
	AttachmentID *uuid.UUID `json:"attachment_id"`
	CreatedAt    time.Time  `json:"created_at"`
}

// AttachmentsResponse is one letter's parts.
type AttachmentsResponse struct {
	Items []AttachmentResponse `json:"items"`
}

// OutboxResponse is one row of the send ledger: what was mailed from a mailbox,
// to whom, and what the provider said.
type OutboxResponse struct {
	ID                uuid.UUID  `json:"id"`
	MailboxID         uuid.UUID  `json:"mailbox_id"`
	ThreadID          *uuid.UUID `json:"thread_id"`
	AccountID         *uuid.UUID `json:"account_id"`
	IdempotencyKey    string     `json:"idempotency_key"`
	ToAddrs           []string   `json:"to_addrs"`
	CcAddrs           []string   `json:"cc_addrs"`
	Subject           string     `json:"subject"`
	SizeBytes         int64      `json:"size_bytes"`
	Status            string     `json:"status"`
	ProviderMessageID string     `json:"provider_message_id"`
	Attempts          int        `json:"attempts"`
	LastError         string     `json:"last_error"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// OutboxEntriesResponse is one mailbox's ledger, newest first.
type OutboxEntriesResponse struct {
	Items []OutboxResponse `json:"items"`
}

// TestResultResponse is the "проверить" answer. A credential the provider
// refused is a 200 with ok=false and its sentence, so the form shows the
// diagnostic rather than a generic toast.
//
// SendReady splits the two halves of a connection: reading works on a Microsoft
// tenant with SMTP AUTH switched off, and the block has to say that instead of
// showing a failed mailbox.
type TestResultResponse struct {
	OK         bool     `json:"ok"`
	Folders    []string `json:"folders"`
	SendReady  bool     `json:"send_ready"`
	SendDetail string   `json:"send_detail,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// SyncResultResponse is one pass's accounting.
type SyncResultResponse struct {
	MailboxID uuid.UUID `json:"mailbox_id"`
	Pages     int       `json:"pages"`
	Letters   int       `json:"letters"`
	Threads   int       `json:"threads"`
	Reopened  int       `json:"reopened"`
	// Bodyless counts the letters left as headers because they fell outside the
	// activity window — how a two-year-old mailbox arrives without arriving at
	// forty gigabytes.
	Bodyless int  `json:"bodyless"`
	Frozen   bool `json:"frozen"`
}

// OAuthApplicationResponse is one provider's registered application, without its
// secret: has_credential says one is stored, and only a new value replaces it.
type OAuthApplicationResponse struct {
	Provider      string     `json:"provider"`
	ClientID      string     `json:"client_id"`
	HasCredential bool       `json:"has_credential"`
	RedirectURL   string     `json:"redirect_url"`
	AuthorizeURL  string     `json:"authorize_url"`
	TokenURL      string     `json:"token_url"`
	Scopes        []string   `json:"scopes"`
	UpdatedBy     *uuid.UUID `json:"updated_by"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// OAuthApplicationsResponse is every provider's registration. A provider absent
// from the list is the settings screen's "не настроено".
type OAuthApplicationsResponse struct {
	Items []OAuthApplicationResponse `json:"items"`
}

// OAuthStatusesResponse is the connect dialog's view: which providers can offer a
// consent flow on this installation. No client id is carried — a member choosing
// a login mode does not need to know which application the administrator
// registered.
type OAuthStatusesResponse struct {
	Providers map[string]bool `json:"providers"`
}

// CreateMailboxRequest is the settings dialog's new mailbox.
type CreateMailboxRequest struct {
	Provider string `json:"provider"`
	Email    string `json:"email"`
	// DisplayName falls back to Email when empty.
	DisplayName string `json:"display_name"`
	AuthKind    string `json:"auth_kind"`
	// Credential is the app password in the clear, once: it is sealed on the way
	// in and never read back. An oauth mailbox sends it empty.
	Credential string `json:"credential"`
	Username   string `json:"username"`
	// The four host fields may be empty, which means the provider's preset. Only
	// the generic profile has no preset to fall back to and therefore needs them.
	ImapHost string   `json:"imap_host"`
	ImapPort int      `json:"imap_port"`
	SmtpHost string   `json:"smtp_host"`
	SmtpPort int      `json:"smtp_port"`
	Folders  []string `json:"folders"`
	// BodyWindowDays 0 stores headers only; the dialog sends
	// maildom.DefaultBodyWindowDays by default.
	BodyWindowDays int  `json:"body_window_days"`
	AllowSend      bool `json:"allow_send"`
}

// UpdateMailboxRequest is a partial edit: an absent field keeps its stored value,
// which is what a form that cannot read the credential back has to send.
type UpdateMailboxRequest struct {
	DisplayName    *string   `json:"display_name"`
	Email          *string   `json:"email"`
	Username       *string   `json:"username"`
	AuthKind       *string   `json:"auth_kind"`
	ImapHost       *string   `json:"imap_host"`
	ImapPort       *int      `json:"imap_port"`
	SmtpHost       *string   `json:"smtp_host"`
	SmtpPort       *int      `json:"smtp_port"`
	Folders        *[]string `json:"folders"`
	BodyWindowDays *int      `json:"body_window_days"`
	AllowSend      *bool     `json:"allow_send"`
	// Credential replaces the stored password. An empty string is refused rather
	// than read as "clear it": clearing a credential is what DELETE and the
	// revoke status do, and a form that sent the field blank by accident would
	// otherwise silently break a working mailbox.
	Credential *string `json:"credential"`
}

// SetMailboxStatusRequest is the settings block's pause, resume and revoke.
type SetMailboxStatusRequest struct {
	Status string `json:"status"`
}

// UpdateThreadRequest is a triage move. Both fields are optional: the status
// buttons send one, "взять себе" sends the other.
type UpdateThreadRequest struct {
	Status           *string    `json:"status"`
	ResolutionReason *string    `json:"resolution_reason"`
	AssigneeID       *uuid.UUID `json:"assignee_id"`
	// ClearAssignee unassigns: a nil AssigneeID already means "leave it alone".
	ClearAssignee bool `json:"clear_assignee"`
}

// SendRequest is a new letter from one of the project's mailboxes.
type SendRequest struct {
	MailboxID uuid.UUID `json:"mailbox_id"`
	// ThreadID is optional: a letter with none opens its own request, and the
	// subject it carries is what a later answer joins to it.
	ThreadID *uuid.UUID `json:"thread_id"`
	To       []string   `json:"to"`
	Cc       []string   `json:"cc"`
	Subject  string     `json:"subject"`
	Text     string     `json:"text"`
	HTML     string     `json:"html"`
	// IdempotencyKey is required — the same key on the same mailbox is one send,
	// so a double click cannot mail a client twice. The Idempotency-Key header
	// overrides it, because that is what an HTTP client's retry layer sets.
	IdempotencyKey string `json:"idempotency_key"`
}

// ReplyRequest is the answer a person typed into a request. The mailbox, the
// recipients and the threading headers all come from the thread: a composer that
// supplied its own In-Reply-To is how one conversation ends up as two in the
// client's mail app.
type ReplyRequest struct {
	// To is optional; empty answers whoever wrote the newest letter of the request.
	To      []string `json:"to"`
	Cc      []string `json:"cc"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
	HTML    string   `json:"html"`
	// IdempotencyKey is required, and the Idempotency-Key header overrides it.
	IdempotencyKey string `json:"idempotency_key"`
}

// LinkTaskRequest binds the request to a task that already exists.
type LinkTaskRequest struct {
	TaskID uuid.UUID `json:"task_id"`
}

// CreateThreadTaskRequest is the thread screen's "создать задачу": the new task's
// title, description and reporter are derived from the request, so only the
// choices a person makes on the board are sent.
type CreateThreadTaskRequest struct {
	TaskTypeID  *uuid.UUID  `json:"task_type_id"`
	StatusID    *uuid.UUID  `json:"status_id"`
	AssigneeIDs []uuid.UUID `json:"assignee_ids"`
}

// ThreadTaskResponse is the created task beside the request that produced it. The
// id is carried because the screen links the card it just made, and reading the
// thread again to learn the id would be a second round trip for one click.
type ThreadTaskResponse struct {
	Thread ThreadResponse `json:"thread"`
	TaskID uuid.UUID      `json:"task_id"`
}

// PutOAuthApplicationRequest is the administrator's save of one provider's
// registration.
type PutOAuthApplicationRequest struct {
	Provider string `json:"provider"`
	ClientID string `json:"client_id"`
	// ClientSecret nil keeps the stored secret; an empty string erases it, which is
	// how a tenant turns the consent flow off without losing the client id.
	ClientSecret *string `json:"client_secret"`
	// RedirectURL has to match, character for character, what the provider has
	// registered, so the screen reads the value back from this API rather than
	// rebuilding it.
	RedirectURL  string   `json:"redirect_url"`
	AuthorizeURL string   `json:"authorize_url"`
	TokenURL     string   `json:"token_url"`
	Scopes       []string `json:"scopes"`
}

// MailboxesFromEntities maps a mailbox list.
func MailboxesFromEntities(mailboxes []*maildom.Mailbox) []MailboxResponse {
	out := make([]MailboxResponse, 0, len(mailboxes))
	for _, m := range mailboxes {
		out = append(out, MailboxFromEntity(m))
	}
	return out
}

// MailboxFromEntity maps one mailbox. The sealed credential is not part of the
// domain value that reaches here either, but the field is dropped explicitly: a
// future read that carries it must not start answering it.
func MailboxFromEntity(m *maildom.Mailbox) MailboxResponse {
	if m == nil {
		return MailboxResponse{}
	}
	return MailboxResponse{
		ID:                  m.ID,
		ProjectID:           m.ProjectID,
		Provider:            string(m.Provider),
		Email:               m.Email,
		DisplayName:         m.DisplayName,
		AuthKind:            string(m.AuthKind),
		ImapHost:            m.ImapHost,
		ImapPort:            m.ImapPort,
		SmtpHost:            m.SmtpHost,
		SmtpPort:            m.SmtpPort,
		Username:            m.Username,
		HasCredential:       m.HasCredential,
		TokenExpiresAt:      m.TokenExpiresAt,
		Folders:             orEmpty(m.Folders),
		BodyWindowDays:      m.BodyWindowDays,
		AllowSend:           m.AllowSend,
		Status:              string(m.Status),
		LastSyncAt:          m.LastSyncAt,
		NextAttemptAt:       m.NextAttemptAt,
		ConsecutiveFailures: m.ConsecutiveFailures,
		LastError:           m.LastError,
		CreatedBy:           m.CreatedBy,
		CreatedAt:           m.CreatedAt,
		UpdatedAt:           m.UpdatedAt,
	}
}

// ThreadFromEntity maps one request.
func ThreadFromEntity(t *maildom.Thread) ThreadResponse {
	if t == nil {
		return ThreadResponse{}
	}
	return ThreadResponse{
		ID:               t.ID,
		MailboxID:        t.MailboxID,
		ProjectID:        t.ProjectID,
		Subject:          t.Subject,
		TaskID:           t.TaskID,
		TriageStatus:     string(t.TriageStatus),
		ResolutionReason: string(t.ResolutionReason),
		AssigneeID:       t.AssigneeID,
		FirstMessageAt:   t.FirstMessageAt,
		LastMessageAt:    t.LastMessageAt,
		UnreadCount:      t.UnreadCount,
		MessageCount:     t.MessageCount,
		CreatedAt:        t.CreatedAt,
		UpdatedAt:        t.UpdatedAt,
	}
}

// ThreadsFromEntities maps a page of requests.
func ThreadsFromEntities(threads []*maildom.Thread) []ThreadResponse {
	out := make([]ThreadResponse, 0, len(threads))
	for _, t := range threads {
		out = append(out, ThreadFromEntity(t))
	}
	return out
}

// MessageFromEntity maps one letter, body included.
func MessageFromEntity(m *maildom.Message) MessageResponse {
	if m == nil {
		return MessageResponse{}
	}
	return MessageResponse{
		ID:             m.ID,
		ThreadID:       m.ThreadID,
		MailboxID:      m.MailboxID,
		MessageID:      m.MessageID,
		Direction:      string(m.Direction),
		FromAddr:       m.FromAddr,
		FromName:       m.FromName,
		ToAddrs:        orEmpty(m.ToAddrs),
		CcAddrs:        orEmpty(m.CcAddrs),
		Subject:        m.Subject,
		SentAt:         m.SentAt,
		SizeBytes:      m.SizeBytes,
		HasAttachments: m.HasAttachments,
		IsAutoSender:   m.IsAutoSender,
		BodyState:      string(m.BodyState),
		BodyText:       m.BodyText,
		BodyHTML:       m.BodyHTML,
		BodyFetchedAt:  m.BodyFetchedAt,
		Seen:           m.Seen,
		Flags:          orEmpty(m.Flags),
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	}
}

// MessagesFromEntities maps a thread's letters, oldest first.
func MessagesFromEntities(messages []*maildom.Message) []MessageResponse {
	out := make([]MessageResponse, 0, len(messages))
	for _, m := range messages {
		out = append(out, MessageFromEntity(m))
	}
	return out
}

// ThreadDetailFromDomain maps a request with its letters.
func ThreadDetailFromDomain(d *maildom.ThreadDetail) ThreadDetailResponse {
	if d == nil {
		return ThreadDetailResponse{Messages: []MessageResponse{}}
	}
	return ThreadDetailResponse{
		Thread:      ThreadFromEntity(d.Thread),
		Mailbox:     mailboxOrNil(d.Mailbox),
		Messages:    MessagesFromEntities(d.Messages),
		BodyPending: d.BodyPending,
	}
}

func mailboxOrNil(m *maildom.Mailbox) *MailboxResponse {
	if m == nil {
		return nil
	}
	out := MailboxFromEntity(m)
	return &out
}

// AttachmentsFromEntities maps one letter's parts.
func AttachmentsFromEntities(parts []*maildom.Attachment) []AttachmentResponse {
	out := make([]AttachmentResponse, 0, len(parts))
	for _, a := range parts {
		if a == nil {
			continue
		}
		out = append(out, AttachmentResponse{
			ID:           a.ID,
			PartName:     a.PartName,
			FileName:     a.FileName,
			ContentType:  a.ContentType,
			SizeBytes:    a.SizeBytes,
			Stored:       a.Stored(),
			AttachmentID: a.AttachmentID,
			CreatedAt:    a.CreatedAt,
		})
	}
	return out
}

// OutboxFromEntity maps one ledger row. A reply and a new letter both answer with the
// row they queued, so the singular form is what the send routes need.
func OutboxFromEntity(e *maildom.OutboxEntry) OutboxResponse {
	if e == nil {
		return OutboxResponse{ToAddrs: []string{}, CcAddrs: []string{}}
	}
	return OutboxResponse{
		ID:                e.ID,
		MailboxID:         e.MailboxID,
		ThreadID:          e.ThreadID,
		AccountID:         e.AccountID,
		IdempotencyKey:    e.IdempotencyKey,
		ToAddrs:           orEmpty(e.ToAddrs),
		CcAddrs:           orEmpty(e.CcAddrs),
		Subject:           e.Subject,
		SizeBytes:         e.SizeBytes,
		Status:            string(e.Status),
		ProviderMessageID: e.ProviderMessageID,
		Attempts:          e.Attempts,
		LastError:         e.LastError,
		CreatedAt:         e.CreatedAt,
		UpdatedAt:         e.UpdatedAt,
	}
}

// OutboxFromEntities maps the send ledger.
func OutboxFromEntities(entries []*maildom.OutboxEntry) []OutboxResponse {
	out := make([]OutboxResponse, 0, len(entries))
	for _, e := range entries {
		out = append(out, OutboxFromEntity(e))
	}
	return out
}

// MailTestFromDomain maps a probe result.
func MailTestFromDomain(res *maildom.TestResult) TestResultResponse {
	if res == nil {
		return TestResultResponse{Folders: []string{}}
	}
	return TestResultResponse{
		OK:         res.OK,
		Folders:    orEmpty(res.Folders),
		SendReady:  res.SendReady,
		SendDetail: res.SendDetail,
		Error:      res.Error,
	}
}

// MailSyncFromDomain maps one pass's accounting.
func MailSyncFromDomain(res *maildom.SyncResult) SyncResultResponse {
	if res == nil {
		return SyncResultResponse{}
	}
	return SyncResultResponse{
		MailboxID: res.MailboxID,
		Pages:     res.Pages,
		Letters:   res.Letters,
		Threads:   res.Threads,
		Reopened:  res.Reopened,
		Bodyless:  res.Bodyless,
		Frozen:    res.Frozen,
	}
}

// OAuthApplicationFromEntity maps one registration. ClientSecret is never part of the
// answer.
func OAuthApplicationFromEntity(a *maildom.OAuthApplication) OAuthApplicationResponse {
	if a == nil {
		return OAuthApplicationResponse{Scopes: []string{}}
	}
	return OAuthApplicationResponse{
		Provider:      string(a.Provider),
		ClientID:      a.ClientID,
		HasCredential: a.HasCredential,
		RedirectURL:   a.RedirectURL,
		AuthorizeURL:  a.AuthorizeURL,
		TokenURL:      a.TokenURL,
		Scopes:        orEmpty(a.Scopes),
		UpdatedBy:     a.UpdatedBy,
		UpdatedAt:     a.UpdatedAt,
	}
}

// OAuthApplicationsFromEntities maps the registrations. ClientSecret is never
// part of the answer.
func OAuthApplicationsFromEntities(apps []*maildom.OAuthApplication) []OAuthApplicationResponse {
	out := make([]OAuthApplicationResponse, 0, len(apps))
	for _, a := range apps {
		out = append(out, OAuthApplicationFromEntity(a))
	}
	return out
}

// OAuthStatusesFromDomain maps which providers can offer a consent flow.
func OAuthStatusesFromDomain(statuses map[maildom.Provider]bool) map[string]bool {
	out := make(map[string]bool, len(statuses))
	for provider, configured := range statuses {
		out[string(provider)] = configured
	}
	return out
}

// orEmpty keeps a list an array on the wire. A screen maps over what it reads,
// and null is a crash rather than an empty list.
func orEmpty(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
