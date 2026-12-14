// Package mail holds the mail service desk domain: the team mailboxes a project
// reads, the threads their letters form, the letters and their attachments, and
// the send ledger that makes a reply exactly once.
//
// A mailbox is a connector in the shape drive_connections (000115) use — a
// nullable project_id, a credential sealed by internal/platform/secret, and no
// foreign key to projects — but it is one row per mailbox rather than a
// connector plus mailboxes, because an IMAP credential is per address: each
// mailbox has its own login and its own token, so there is no tenant-level
// secret to share.
//
// A thread is the request, not a conversation. Its status is triage, and its
// resolution_reason records why it was closed so that a derivation (the linked
// task was completed) can be undone without undoing a human decision. The link
// to a task is one-directional: nothing in mail ever changes a task.
//
// Headers are always stored and bodies only inside a mailbox's activity window,
// so a thread from two years ago still says who wrote what and costs nothing to
// list; opening it fetches the body.
package mail

import (
	"time"

	"github.com/google/uuid"
)

// Provider is a mail provider this build speaks. The ids are the ones stored in
// mail_mailboxes.provider and the ones internal/platform/mailbox knows, which is
// why nothing outside this package hard-codes a provider name.
type Provider string

const (
	ProviderO365        Provider = "o365"
	ProviderYandex360   Provider = "yandex360"
	ProviderVKWorkspace Provider = "vk_workspace"
	ProviderGeneric     Provider = "generic"
)

// Providers lists every provider in the order the settings dialog offers them.
var Providers = []Provider{ProviderO365, ProviderYandex360, ProviderVKWorkspace, ProviderGeneric}

// Valid reports whether p is a provider this build speaks.
func (p Provider) Valid() bool {
	for _, known := range Providers {
		if p == known {
			return true
		}
	}
	return false
}

// AuthKind says how a mailbox authenticates. An app password is what a Yandex
// 360 or VK WorkSpace mailbox is read with; oauth is what a Microsoft 365 tenant
// uses, because its tenants switch basic authentication off.
type AuthKind string

const (
	AuthOAuth       AuthKind = "oauth"
	AuthAppPassword AuthKind = "app_password"
)

// Valid reports whether k is a supported credential kind.
func (k AuthKind) Valid() bool { return k == AuthOAuth || k == AuthAppPassword }

// MailboxStatus is a mailbox's state. Frozen and revoked rows are kept rather
// than deleted: a thread that mentions the mailbox has to say "access revoked"
// instead of "not found", and a frozen one is a pause an administrator can lift.
type MailboxStatus string

const (
	MailboxActive  MailboxStatus = "active"
	MailboxFrozen  MailboxStatus = "frozen"
	MailboxRevoked MailboxStatus = "revoked"
)

// Valid reports whether s is a state a mailbox can be put in. The settings block
// offers all three and nothing else: an unknown word there would be a row no pass
// can act on.
func (s MailboxStatus) Valid() bool {
	return s == MailboxActive || s == MailboxFrozen || s == MailboxRevoked
}

// TriageStatus is where a request stands in the service desk. It is not the
// state of the work: a thread resolved because its task was done says so through
// ResolutionReason, which is what lets the derivation be undone.
type TriageStatus string

const (
	TriageNew        TriageStatus = "new"
	TriageInProgress TriageStatus = "in_progress"
	TriageResolved   TriageStatus = "resolved"
	TriageSkipped    TriageStatus = "skipped"
)

// Valid reports whether s is one of the four states the screen moves a thread
// between.
func (s TriageStatus) Valid() bool {
	return s == TriageNew || s == TriageInProgress || s == TriageResolved || s == TriageSkipped
}

// ResolutionReason is why a thread is resolved. 'manual' is a person's decision
// and never rolls back; 'task_done' is a derivation and does, because the task it
// came from can be reopened; 'final' is a person closing it for good, which no
// new mail reopens either.
type ResolutionReason string

const (
	ResolutionNone     ResolutionReason = "none"
	ResolutionManual   ResolutionReason = "manual"
	ResolutionAnswered ResolutionReason = "answered"
	ResolutionTaskDone ResolutionReason = "task_done"
	ResolutionFinal    ResolutionReason = "final"
)

// Reopenable reports whether new mail may roll this thread back to open. A
// thread closed by hand or closed as final stays closed: that is the whole point
// of recording the reason instead of inferring it from the status.
func (r ResolutionReason) Reopenable() bool {
	return r == ResolutionNone || r == ResolutionTaskDone || r == ResolutionAnswered
}

// Closing reports whether r is a reason a thread can be resolved for. 'none' is
// the absence of one: it is what an open thread carries and what a reopened one
// goes back to, never something a person chooses.
func (r ResolutionReason) Closing() bool {
	return r == ResolutionManual || r == ResolutionAnswered || r == ResolutionTaskDone ||
		r == ResolutionFinal
}

// Direction is which way a letter went. 'out' is written after a successful send,
// so a reply lives in the same list as the letter it answers.
type Direction string

const (
	DirectionIn  Direction = "in"
	DirectionOut Direction = "out"
)

// BodyState says whether the letter's body is stored. Everything outside a
// mailbox's activity window stays headers_only until it is opened, which fetches
// it lazily.
type BodyState string

const (
	BodyFull        BodyState = "full"
	BodyHeadersOnly BodyState = "headers_only"
)

// OutboxStatus is one send ledger row's state.
type OutboxStatus string

const (
	OutboxQueued OutboxStatus = "queued"
	OutboxSent   OutboxStatus = "sent"
	OutboxFailed OutboxStatus = "failed"
)

// Limits the service, the worker and the settings screen share.
const (
	// MaxEmailLength is the longest address an RFC 5321 mailbox path allows.
	MaxEmailLength = 254
	// MaxDisplayNameLength bounds the name shown in replies.
	MaxDisplayNameLength = 100
	// MaxSubjectLength bounds a subject the service accepts. A stored subject is
	// whatever the letter carried; this is the cap on what a person may type.
	MaxSubjectLength = 1000
	// DefaultBodyWindowDays is the mailbox's activity window: bodies inside it are
	// stored in full. 0 means headers only, which is the "context without a copy"
	// case.
	DefaultBodyWindowDays = 90
	// MaxBodyWindowDays caps the window, because a large one turns "we keep the
	// bodies" into "we keep every letter ever received".
	MaxBodyWindowDays = 3650
	// MaxIdempotencyKeyLength bounds a caller's send key.
	MaxIdempotencyKeyLength = 200
	// DefaultThreadPageSize and MaxThreadPageSize bound one page of a thread
	// list. The cap is what stops a filter with no limit from walking a mailbox
	// with years of letters in one request.
	DefaultThreadPageSize = 50
	MaxThreadPageSize     = 200
	// MaxOutboxPageSize bounds one page of the send ledger's retry sweep.
	MaxOutboxPageSize = 100
	// MaxMailboxSyncPageSize bounds how many mailboxes one worker tick claims, so
	// a backlog does not turn one tick into an hour of IMAP logins.
	MaxMailboxSyncPageSize = 20
)

// Mailbox is one connected team address.
type Mailbox struct {
	ID uuid.UUID
	// ProjectID nil means workspace-wide; a non-nil value scopes the mailbox to
	// one project. Slice 1 only creates project-owned rows, the column is here so
	// the workspace-wide case needs no migration later.
	ProjectID *uuid.UUID
	Provider  Provider
	Email     string
	// DisplayName is the name shown in replies ("Support Team"); empty falls back
	// to Email.
	DisplayName string
	AuthKind    AuthKind
	// ImapHost and SmtpHost are empty for "use the provider preset"; a manual host
	// overrides it, which is what the generic provider exists for.
	ImapHost string
	ImapPort int
	SmtpHost string
	SmtpPort int
	// Username is the principal the provider authenticates: usually the address
	// itself, but some tenants authenticate with a different one.
	Username string
	// CredentialSecret is the sealed app password or access token. It is filled
	// only by the reads that are about to use it; every value leaving the process
	// has it cleared.
	CredentialSecret string
	// HasCredential reports whether a secret is stored at all. An oauth mailbox is
	// created before its consent round trip fills it in, so false is legitimate.
	HasCredential  bool
	TokenExpiresAt *time.Time
	// Folders are the folders this mailbox reads; INBOX only by default, because a
	// support account's Sent and Archives are noise for triage.
	Folders []string
	// BodyWindowDays is how far back bodies are stored in full.
	BodyWindowDays int
	// AllowSend marks a mailbox read for context only: its letters appear, but
	// nothing is sent from it.
	AllowSend bool
	Status    MailboxStatus
	// UIDValidity, LastUID and HighestModseq are the worker's cursor. Together
	// they answer "does my cursor still describe this folder?" — a reset
	// UIDVALIDITY means the whole folder has to be re-walked from the beginning.
	UIDValidity   int64
	LastUID       int64
	HighestModseq int64
	LastSyncAt    *time.Time
	// NextAttemptAt is when the worker may try this mailbox again; consecutive
	// failures push it out along the backoff.
	NextAttemptAt       *time.Time
	ConsecutiveFailures int
	// LastError is why the last pass failed; empty while healthy. It is shown in
	// the settings block, because "no mail arrives" without a reason turns into
	// support tickets about the product.
	LastError string
	CreatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Sendable reports whether a letter may be sent from this mailbox: an address
// allowed to send, and a mailbox that is neither paused nor revoked.
func (m *Mailbox) Sendable() bool {
	return m != nil && m.AllowSend && m.Status == MailboxActive
}

// InWindow reports whether a letter sent at the given time falls inside this
// mailbox's activity window, and so gets its body stored rather than fetched
// later.
func (m *Mailbox) InWindow(sentAt time.Time) bool {
	if m == nil || m.BodyWindowDays <= 0 {
		return false
	}
	cutoff := time.Now().AddDate(0, 0, -m.BodyWindowDays)
	return !sentAt.Before(cutoff)
}

// Thread is one request: the letters that arrived about it, where the triage
// stands, and the task it was turned into.
type Thread struct {
	ID        uuid.UUID
	MailboxID uuid.UUID
	// ProjectID is denormalised from the mailbox so a project's thread list is
	// one query.
	ProjectID *uuid.UUID
	Subject   string
	// SubjectNorm is the subject with Re:/Fwd:/Ответ: prefixes and whitespace
	// folded out: the key the fallback matcher uses when a letter carries no
	// References.
	SubjectNorm string
	// TaskID is the task this request became. One per thread, and one-directional:
	// completing the task resolves the thread, and nothing in mail ever changes a
	// task.
	TaskID *uuid.UUID
	// TriageStatus and ResolutionReason are the triage and the reason it closed.
	TriageStatus     TriageStatus
	ResolutionReason ResolutionReason
	AssigneeID       *uuid.UUID
	FirstMessageAt   time.Time
	LastMessageAt    time.Time
	UnreadCount      int
	MessageCount     int
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Open reports whether the thread still asks for an answer.
func (t *Thread) Open() bool {
	return t != nil && t.TriageStatus != TriageResolved && t.TriageStatus != TriageSkipped
}

// ProjectIDOrDefault returns the request's project, or the zero uuid when the row
// belongs to a workspace-wide mailbox. Every route that needs a project is
// project-gated and checks the row's own project first, so a zero here is not a
// value that reaches a task — it is the answer "this request is not yours".
func (t *Thread) ProjectIDOrDefault() uuid.UUID {
	if t == nil || t.ProjectID == nil {
		return uuid.Nil
	}
	return *t.ProjectID
}

// TaskCreationClaimTTL bounds how long a Repository.ClaimTaskCreation claim keeps a
// request from being retried before the claim counts as abandoned: long enough to
// cover one CreateTask plus the link that follows it, short enough that a request
// killed halfway through does not lock the button for the rest of a session.
const TaskCreationClaimTTL = 2 * time.Minute

// Message is one letter. Headers are always present; the body is present only
// while BodyState is full.
type Message struct {
	ID        uuid.UUID
	ThreadID  uuid.UUID
	MailboxID uuid.UUID
	// UID is the IMAP UID inside the mailbox's folder: the letter's identity for
	// the cursor, unique together with the mailbox. A letter this product sent has
	// no UID of its own, so it is stored under a negative one derived from the
	// clock: IMAP UIDs are positive, so the two namespaces cannot collide and the
	// unique key needs no second column.
	UID int64
	// MessageID is the Message-ID header, empty when the letter does not carry
	// one. It is the second thread key, and a second letter in the same mailbox
	// carrying it is the same letter.
	MessageID string
	Direction Direction
	FromAddr  string
	FromName  string
	ToAddrs   []string
	CcAddrs   []string
	Subject   string
	SentAt    time.Time
	SizeBytes int64
	// HasAttachments says the letter carried parts; the rows themselves are in
	// mail_attachments and may not be fetched yet.
	HasAttachments bool
	// IsAutoSender marks an auto-reply, an NDN or a list notification: it is
	// stored and shown, but it never rolls a resolved thread back and never
	// triggers a reply.
	IsAutoSender bool
	// InReplyTo and Refs are the threading headers, bare identifiers without
	// angle brackets. Refs is the strong thread key, oldest first.
	InReplyTo string
	Refs      []string
	BodyState BodyState
	BodyText  string
	BodyHTML  string
	// BodyFetchedAt is when a headers_only letter's body was fetched.
	BodyFetchedAt *time.Time
	Seen          bool
	Flags         []string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Attachment is one part of one letter. The bytes live in object storage under
// the mail/ prefix; the row exists from the first sync even when they were never
// fetched, because the name and the size are what a triage screen shows.
type Attachment struct {
	ID        uuid.UUID
	MessageID uuid.UUID
	// PartName is the MIME part's identifier, which is what makes a re-synced
	// letter idempotent: the same part twice is one row, not two.
	PartName     string
	FileName     string
	ContentType  string
	SizeBytes    int64
	StorageKey   string
	AttachmentID *uuid.UUID
	CreatedAt    time.Time
}

// Stored reports whether the bytes were fetched.
func (a *Attachment) Stored() bool { return a != nil && a.StorageKey != "" }

// OutboxEntry is one row of the send ledger: one per (mailbox, idempotency key),
// so a repeated click cannot mail twice and "who wrote to whom" stays answerable
// after the fact.
type OutboxEntry struct {
	ID             uuid.UUID
	MailboxID      uuid.UUID
	ThreadID       *uuid.UUID
	AccountID      *uuid.UUID
	IdempotencyKey string
	ToAddrs        []string
	CcAddrs        []string
	Subject        string
	SizeBytes      int64
	Status         OutboxStatus
	// ProviderMessageID is the Message-ID the letter was sent with, which is what
	// lets a reply thread off it.
	ProviderMessageID string
	Attempts          int
	LastError         string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// OAuthApplication is one provider's registered application, as the settings
// screen holds it (mail_oauth_applications, 000129). There is one row per
// provider and no environment-variable source: a registration that lives only in
// a compose file reads as a broken feature until someone edits that file.
type OAuthApplication struct {
	Provider     Provider
	ClientID     string
	ClientSecret string
	// HasCredential reports whether a secret is stored. The secret itself is
	// sealed and is never returned through a DTO.
	HasCredential bool
	// RedirectURL is the callback URI registered at the provider. It has to match
	// character for character, so the API hands out the exact URI it will send.
	RedirectURL string
	// AuthorizeURL, TokenURL and Scopes override the provider's built-ins when
	// the installation filled them in, which is how a provider this build has no
	// endpoints for still gets an oauth mode.
	AuthorizeURL string
	TokenURL     string
	Scopes       []string
	UpdatedBy    *uuid.UUID
	UpdatedAt    time.Time
}

// Configured reports whether a consent and an exchange can be attempted at all:
// without an application there is nothing to send the browser to and nothing to
// trade a code for. Whether the endpoints are also known is the profile's
// business, not this row's.
func (a OAuthApplication) Configured() bool {
	return a.ClientID != "" && a.ClientSecret != ""
}

// OAuthApplicationWrite is the settings screen's save model. A nil ClientSecret
// keeps the stored one, which is what the form sends when the secret is left
// alone.
type OAuthApplicationWrite struct {
	Provider     Provider
	ClientID     string
	ClientSecret *string
	RedirectURL  string
	AuthorizeURL string
	TokenURL     string
	Scopes       []string
	UpdatedBy    *uuid.UUID
}

// MailboxWrite is the repository-level mailbox write model: every column a
// caller can set, with the credential already sealed.
type MailboxWrite struct {
	ProjectID *uuid.UUID
	Provider  Provider
	Email     string
	// DisplayName, Username and the two hosts may be empty; empty hosts mean "the
	// provider preset", which is what mailbox.New fills in.
	DisplayName string
	AuthKind    AuthKind
	ImapHost    string
	ImapPort    int
	SmtpHost    string
	SmtpPort    int
	Username    string
	// CredentialSecret is the sealed credential. A nil value on update keeps the
	// stored one.
	CredentialSecret *string
	TokenExpiresAt   *time.Time
	Folders          []string
	BodyWindowDays   int
	AllowSend        bool
	Status           MailboxStatus
}

// SyncCursor is what one successful pass learned about a folder. It is written
// as a unit: a cursor without the counter reset would keep a mailbox failing
// forever, and a counter reset without the cursor would re-walk the folder.
type SyncCursor struct {
	UIDValidity   int64
	LastUID       int64
	HighestModseq int64
	SyncedAt      time.Time
}

// ThreadPatch is a partial update of a thread: a nil field stays as it is. The
// counters are absolute, not deltas, because the service is the one that knows
// what a pass stored.
type ThreadPatch struct {
	Subject          *string
	SubjectNorm      *string
	TriageStatus     *TriageStatus
	ResolutionReason *ResolutionReason
	TaskID           *uuid.UUID
	AssigneeID       *uuid.UUID
	LastMessageAt    *time.Time
	MessageCount     *int
	UnreadCount      *int
}

// MessageWrite is one letter as the sync stores it, or as the service stores a
// sent reply. It carries no id: a letter is keyed on (mailbox_id, uid), so the
// stored row's id comes back from the write rather than going in.
type MessageWrite struct {
	ThreadID  uuid.UUID
	MailboxID uuid.UUID
	UID       int64
	// MessageID may be empty: a letter without one is stored under its UID alone.
	MessageID  string
	Direction  Direction
	FromAddr   string
	FromName   string
	ToAddrs    []string
	CcAddrs    []string
	Subject    string
	SentAt     time.Time
	SizeBytes  int64
	HasAttach  bool
	AutoSender bool
	InReplyTo  string
	Refs       []string
	BodyState  BodyState
	BodyText   string
	BodyHTML   string
	// BodyFetchedAt is stamped when a headers_only letter's body arrives, so the
	// list can say "fetched just now" rather than guessing.
	BodyFetchedAt *time.Time
	Seen          bool
	Flags         []string
}

// AttachmentWrite is one attachment row, keyed on (message_id, part_name). A nil
// AttachmentID keeps the stored link, which is what a re-sync of a letter whose
// attachment is already on a task has to do.
type AttachmentWrite struct {
	MessageID    uuid.UUID
	PartName     string
	FileName     string
	ContentType  string
	SizeBytes    int64
	StorageKey   string
	AttachmentID *uuid.UUID
}

// OutboxWrite is one queued send. IdempotencyKey is the caller's: the same key
// twice on one mailbox is one send.
type OutboxWrite struct {
	MailboxID      uuid.UUID
	ThreadID       *uuid.UUID
	AccountID      *uuid.UUID
	IdempotencyKey string
	ToAddrs        []string
	CcAddrs        []string
	Subject        string
	SizeBytes      int64
}

// SendInput is one letter the service is asked to send.
type SendInput struct {
	MailboxID      uuid.UUID
	ThreadID       *uuid.UUID
	AccountID      *uuid.UUID
	IdempotencyKey string
	// InReplyTo and References are bare identifiers without angle brackets, the
	// form the letter is stored under and the form the next reply threads off.
	InReplyTo  string
	References []string
	To         []string
	Cc         []string
	Subject    string
	Text       string
	HTML       string
}

// ThreadFilter narrows a thread list. Zero values mean no restriction.
type ThreadFilter struct {
	ProjectID uuid.UUID
	MailboxID *uuid.UUID
	Status    *TriageStatus
	TaskID    *uuid.UUID
	// Search matches a thread's subject and the sender of any of its letters,
	// which is what "find the letter from this client" means on a support desk.
	Search string
	Limit  int
	Offset int
}
