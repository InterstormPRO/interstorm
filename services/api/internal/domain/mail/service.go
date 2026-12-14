package mail

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Service is what the HTTP layer and the sync worker call. It is declared here so
// the transport depends on the port rather than on internal/service/mail, exactly
// as the drive feature does.
//
// Every method returns a value with the sealed credential already dropped: a
// mailbox leaving this package never carries its password or its tokens.
type Service interface {
	// Mailboxes ---------------------------------------------------------------

	// ListMailboxes returns one project's mailboxes plus the workspace-wide ones.
	ListMailboxes(ctx context.Context, projectID uuid.UUID) ([]*Mailbox, error)
	GetMailbox(ctx context.Context, id uuid.UUID) (*Mailbox, error)
	CreateMailbox(ctx context.Context, in CreateMailboxInput) (*Mailbox, error)
	UpdateMailbox(ctx context.Context, id uuid.UUID, in UpdateMailboxInput) (*Mailbox, error)
	DeleteMailbox(ctx context.Context, id uuid.UUID) error
	// SetMailboxStatus is the settings block's pause, resume and revoke. Revoking
	// keeps the row and its threads: what they have to say is "access revoked",
	// not "not found".
	SetMailboxStatus(ctx context.Context, id uuid.UUID, status MailboxStatus) (*Mailbox, error)
	// Test connects and reports what the credential can do. It answers a result
	// rather than an error for a failing connection, because "the provider refused
	// to send" is the screen's content, not a transport failure.
	Test(ctx context.Context, id uuid.UUID) (*TestResult, error)
	// Sync runs one pass now: the worker's tick and the settings screen's button.
	Sync(ctx context.Context, id uuid.UUID) (*SyncResult, error)

	// Threads -----------------------------------------------------------------

	ListThreads(ctx context.Context, filter ThreadFilter) ([]*Thread, error)
	// GetThread returns a thread with its letters oldest first. Bodies are loaded
	// for the letters inside the mailbox's activity window and left as headers
	// beyond it, which is the whole point of storing headers only.
	GetThread(ctx context.Context, id uuid.UUID) (*ThreadDetail, error)
	// SetTriage moves a thread along the triage machine and records who it is
	// being answered by. A reason of nil keeps whatever closed it, so moving back
	// to in_progress is what clears one.
	SetTriage(ctx context.Context, id uuid.UUID, in TriageInput) (*Thread, error)
	// LinkTask binds the request to the task it became. Passing nil unbinds it.
	LinkTask(ctx context.Context, id, taskID uuid.UUID) (*Thread, error)
	UnlinkTask(ctx context.Context, id uuid.UUID) (*Thread, error)
	// CreateTaskFromThread makes the task a request turned into and links the two in
	// one call. One call rather than two because the alternative is a half-finished
	// action: a task created and not linked is work nobody finds from the mail, and a
	// request left unlinked after its task exists is a button that looks broken.
	//
	// It answers the thread as it stands afterwards and the task's id. A request that
	// already has a task returns that task rather than a second one — which is what
	// makes the call safe to retry after a timeout — and one whose creation is still
	// in flight is refused with ErrTaskCreationInProgress. Mail never writes a task
	// row: the link is the only contact, and the claim comes first for the reason
	// stated on Repository.ClaimTaskCreation.
	CreateTaskFromThread(ctx context.Context, id uuid.UUID, in CreateThreadTaskInput) (*Thread, uuid.UUID, error)
	MarkThreadSeen(ctx context.Context, id uuid.UUID) error
	// ResolveForTask and ReopenForTask are the one-directional derivation the task
	// status drives. Mail never drives a task back.
	ResolveForTask(ctx context.Context, taskID uuid.UUID) (int, error)
	ReopenForTask(ctx context.Context, taskID uuid.UUID) (int, error)
	// ThreadsForTask is the task card's "requests this task came from".
	ThreadsForTask(ctx context.Context, taskID uuid.UUID) ([]*Thread, error)

	// Messages ----------------------------------------------------------------

	// GetMessage returns one letter with its body, fetching it from the provider
	// when it was stored as headers only.
	GetMessage(ctx context.Context, id uuid.UUID) (*Message, error)
	ListAttachments(ctx context.Context, messageID uuid.UUID) ([]*Attachment, error)

	// Sending -------------------------------------------------------------------

	// Send queues one letter and delivers it. The same IdempotencyKey on the same
	// mailbox is one send, so a retried click cannot mail a client twice.
	Send(ctx context.Context, in SendInput) (*OutboxEntry, error)
	ListOutbox(ctx context.Context, mailboxID uuid.UUID, limit int) ([]*OutboxEntry, error)
	// DrainOutbox delivers the queued rows and returns how many left the queue.
	// The worker calls it; a caller who just queued a letter does not have to wait
	// for the next tick.
	DrainOutbox(ctx context.Context, limit int) (int, error)

	// OAuth applications ------------------------------------------------------

	// ListOAuthApplications reports every provider's registration. A provider
	// missing from the answer is the settings screen's "не настроено".
	ListOAuthApplications(ctx context.Context) ([]*OAuthApplication, error)
	// PutOAuthApplication writes one provider's registration. Only an administrator
	// reaches it: the endpoints and the secret are what the server sends outward.
	PutOAuthApplication(ctx context.Context, in OAuthApplicationInput) (*OAuthApplication, error)
	DeleteOAuthApplication(ctx context.Context, provider Provider) error
	// OAuthStatuses is the connect dialog's view: which providers can offer a
	// consent flow here, with no secret in the answer.
	OAuthStatuses(ctx context.Context) (map[Provider]bool, error)
}

// CreateMailboxInput is a new mailbox as the settings dialog submits it.
type CreateMailboxInput struct {
	// ProjectID nil makes the mailbox workspace-wide.
	ProjectID *uuid.UUID
	Provider  Provider
	Email     string
	// Credential is the app password in the clear. It is sealed here and never
	// stored or returned as it came in. An oauth mailbox sends it empty: its
	// credential arrives with the consent round trip.
	Credential string
	AuthKind   AuthKind
	Username   string
	// ImapHost, SmtpHost and the two ports may be empty, which means the provider
	// preset. Only the generic profile has no preset to fall back to.
	ImapHost string
	ImapPort int
	SmtpHost string
	SmtpPort int
	Folders  []string
	// BodyWindow is the mailbox's activity window in days and means what it says: 0
	// stores headers only, DefaultBodyWindowDays is what the settings dialog sends
	// by default. The caller chooses, so an absent field has no magic value here.
	BodyWindow  int
	AllowSend   bool
	CreatedBy   *uuid.UUID
	DisplayName string
}

// UpdateMailboxInput is an edit. A nil field keeps the stored value, which is what
// a form that cannot read the credential back has to send.
type UpdateMailboxInput struct {
	DisplayName    *string
	Email          *string
	Username       *string
	AuthKind       *AuthKind
	ImapHost       *string
	ImapPort       *int
	SmtpHost       *string
	SmtpPort       *int
	Folders        *[]string
	BodyWindow     *int
	AllowSend      *bool
	Status         *MailboxStatus
	Credential     *string
	TokenExpiresAt *time.Time
}

// TestResult is what the "check" button reports.
type TestResult struct {
	OK bool
	// Folders are the configured folders the credential opened.
	Folders []string
	// SendReady and SendDetail split the two halves of a connection: reading works
	// on a Microsoft tenant with SMTP AUTH switched off, and the block has to say
	// so instead of showing a failed mailbox.
	SendReady  bool
	SendDetail string
	// Error is the sentence shown when the mailbox cannot be read at all.
	Error string
}

// SyncResult is one pass's accounting.
type SyncResult struct {
	MailboxID uuid.UUID
	// Pages is how many UID pages the pass walked, which is what tells a first
	// sync of a full inbox apart from an idle tick.
	Pages    int
	Letters  int
	Threads  int
	Reopened int
	// Bodyless counts letters left as headers because they fell outside the
	// activity window. A pass that stored none of them is how a two-year-old
	// mailbox arrives without arriving at 40 GB.
	Bodyless int
	Cursor   int64
	// Frozen says the pass refused the credential and the mailbox was paused
	// rather than rescheduled.
	Frozen bool
}

// ThreadDetail is a thread with its letters, which is what the thread screen
// renders.
type ThreadDetail struct {
	Thread   *Thread
	Mailbox  *Mailbox
	Messages []*Message
	// BodyPending counts the letters whose body is not stored. The screen offers
	// "load the rest" rather than showing an empty pane with no explanation.
	BodyPending int
}

// TriageInput is a triage move. Both fields are optional: the screen's status
// buttons send one, "take it to myself" sends the other.
type TriageInput struct {
	Status     *TriageStatus
	Reason     *ResolutionReason
	AssigneeID *uuid.UUID
	// ClearAssignee unassigns. A nil AssigneeID cannot mean that, because nil is
	// already "leave it alone".
	ClearAssignee bool
}

// CreateThreadTaskInput is the thread screen's "create a task". The title, the
// description and the link come from the request itself; what the caller brings is
// the set of choices a board makes, so a person can click from a letter without
// opening the creation dialog first.
type CreateThreadTaskInput struct {
	// TaskTypeID and StatusID nil means the project's defaults, which is what the
	// thread screen sends when nobody picked a type before clicking.
	TaskTypeID  *uuid.UUID
	StatusID    *uuid.UUID
	AssigneeIDs []uuid.UUID
	// ReporterID is the caller's project_members.id, because that is what
	// tasks.reporter_id points at — not the account that signed in.
	ReporterID uuid.UUID
}

// OAuthApplicationInput is the settings screen's save of one provider's
// registration.
type OAuthApplicationInput struct {
	Provider Provider
	// ClientSecret nil keeps the stored secret; an empty string erases it, which is
	// how a tenant turns the consent flow off without deleting the client id.
	ClientSecret *string
	ClientID     string
	RedirectURL  string
	AuthorizeURL string
	TokenURL     string
	Scopes       []string
	UpdatedBy    *uuid.UUID
}

// transitions is the triage machine. It is a table rather than a handful of
// conditionals because the screen offers the moves by name and m13 pins this one
// against a wrong arrow.
//
// Every state may be left; the only rule worth enforcing is that resolving has to
// say why, which SetTriage checks, and that a skipped thread is not silently
// reopened by a derivation.
var transitions = map[TriageStatus][]TriageStatus{
	TriageNew:        {TriageInProgress, TriageResolved, TriageSkipped},
	TriageInProgress: {TriageNew, TriageResolved, TriageSkipped},
	TriageResolved:   {TriageNew, TriageInProgress, TriageSkipped},
	TriageSkipped:    {TriageNew, TriageInProgress, TriageResolved},
}

// CanMoveTo reports whether a thread may go from one triage state to another.
func (s TriageStatus) CanMoveTo(to TriageStatus) bool {
	if s == to {
		return true
	}
	for _, allowed := range transitions[s] {
		if allowed == to {
			return true
		}
	}
	return false
}

// SubjectMatchWindow is how far back a letter with no References may be joined to
// a thread on its subject alone.
//
// Threading by subject is the dangerous half of matching: "Invoice" is one subject
// for a hundred unrelated clients, and a wrong join silently hides a request inside
// someone else's conversation. The window is what makes the mistake rare, and a
// letter joined this way carries no refs and no In-Reply-To, so the weak link stays
// derivable from the row rather than needing a column of its own.
const SubjectMatchWindow = 30 * 24 * time.Hour
