package mail

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ThreadWrite is a thread insert: the request the first letter of a conversation
// created.
type ThreadWrite struct {
	MailboxID   uuid.UUID
	ProjectID   *uuid.UUID
	Subject     string
	SubjectNorm string
	TaskID      *uuid.UUID
	AssigneeID  *uuid.UUID
	// FirstMessageAt and LastMessageAt are the arrival times, not now(): a thread
	// created by a stored letter has to carry the letter's own date, or the list
	// sorts a two-year-old letter above today's.
	FirstMessageAt time.Time
	LastMessageAt  time.Time
	// TriageStatus is 'new' for a letter that asks something and 'skipped' for an
	// auto-reply, which is stored and shown but is not a request. It is required:
	// the column has a CHECK, so an unset status is refused rather than quietly
	// becoming 'new' on a thread that arrived as something else.
	TriageStatus TriageStatus
}

// Repository is the persistence port: mailboxes with the worker's cursor and
// backoff on the row, threads and their counters, letters and their attachments,
// the send ledger, and the OAuth applications the settings screen holds.
type Repository interface {
	// Mailboxes ---------------------------------------------------------------

	// ListMailboxes returns one project's own mailboxes, ordered by address.
	// Workspace-wide rows are not part of any project's answer: mail is read
	// through its own visibility layer, so a list never widens by accident.
	ListMailboxes(ctx context.Context, projectID uuid.UUID) ([]*Mailbox, error)
	// ListWorkspaceMailboxes returns the rows whose project_id is NULL.
	ListWorkspaceMailboxes(ctx context.Context) ([]*Mailbox, error)
	// GetMailbox returns one mailbox including its sealed credential.
	GetMailbox(ctx context.Context, id uuid.UUID) (*Mailbox, error)
	CreateMailbox(ctx context.Context, w MailboxWrite, createdBy *uuid.UUID) (*Mailbox, error)
	// UpdateMailbox writes the merged row; a nil CredentialSecret keeps the
	// stored one, which is what the edit form sends when the credential is left
	// alone.
	UpdateMailbox(ctx context.Context, id uuid.UUID, w MailboxWrite) (*Mailbox, error)
	DeleteMailbox(ctx context.Context, id uuid.UUID) error
	// SetMailboxStatus flips active/frozen/revoked after a provider refusal.
	SetMailboxStatus(ctx context.Context, id uuid.UUID, status MailboxStatus) error
	// StoreCredential writes the sealed token and its expiry after a consent
	// round trip, leaving every other column alone.
	StoreCredential(ctx context.Context, id uuid.UUID, secret string, expiresAt *time.Time) error
	// ListMailboxesDue returns the mailboxes the worker may sync now: active ones
	// whose next attempt has come due, the most overdue first.
	ListMailboxesDue(ctx context.Context, now time.Time, limit int) ([]*Mailbox, error)
	// RecordSyncSuccess writes the cursor and clears the backoff. It is one
	// statement because a cursor without the counter reset would keep a mailbox
	// failing forever, and a counter reset without the cursor would re-walk the
	// folder.
	RecordSyncSuccess(ctx context.Context, id uuid.UUID, cursor SyncCursor) error
	// RecordSyncFailure increments the failure counter, stores the reason and
	// pushes the next attempt out along the backoff the caller computed.
	RecordSyncFailure(ctx context.Context, id uuid.UUID, reason string, nextAttempt time.Time) error

	// Threads -----------------------------------------------------------------

	ListThreads(ctx context.Context, filter ThreadFilter) ([]*Thread, error)
	GetThread(ctx context.Context, id uuid.UUID) (*Thread, error)
	CreateThread(ctx context.Context, w ThreadWrite) (*Thread, error)
	// UpdateThread applies a partial patch; a nil field of the patch stays as it
	// is.
	UpdateThread(ctx context.Context, id uuid.UUID, patch ThreadPatch) (*Thread, error)
	// FindThreadByRefs is the strong match: the first thread of this mailbox
	// holding any of the letter's References. It reads the GIN index, so threading
	// a letter does not walk every letter of the mailbox.
	FindThreadByRefs(ctx context.Context, mailboxID uuid.UUID, refs []string) (*Thread, error)
	// FindThreadBySubject is the fallback match, on the folded subject, for a
	// letter that carries no References. It returns the mailbox's most recent
	// thread with that subject and no opinion about its age: joining on a subject
	// alone is the dangerous half of matching, so how far back a thread may still
	// be joined this way is the caller's bound (SubjectMatchWindow).
	FindThreadBySubject(ctx context.Context, mailboxID uuid.UUID, subjectNorm string) (*Thread, error)
	// ThreadsForTask answers "which requests came from this task" in the task
	// card.
	ThreadsForTask(ctx context.Context, taskID uuid.UUID) ([]*Thread, error)
	// ResolveForTask is the one-directional derivation: completing a task resolves
	// the threads linked to it. Only the derived reasons are touched — none,
	// answered and task_done — because a thread a person closed by hand stays
	// closed, and so does one closed as final. An 'answered' thread is overridden:
	// the task being finished outranks the reply that was mailed. It returns the ids
	// of the threads that changed, which is what lets the caller announce each one
	// instead of a count nobody can act on.
	ResolveForTask(ctx context.Context, taskID uuid.UUID) ([]uuid.UUID, error)
	// ReopenForTask rolls back exactly the threads a completed task had resolved,
	// when the task is reopened. It returns the ids of the threads that changed.
	ReopenForTask(ctx context.Context, taskID uuid.UUID) ([]uuid.UUID, error)
	// RecordArrival folds one stored letter into its thread's counters in a
	// single statement, so two concurrent sync passes cannot lose an increment:
	// the letter count grows, the newest activity only moves forward, and an
	// unseen incoming letter raises the unread badge.
	RecordArrival(ctx context.Context, threadID uuid.UUID, at time.Time, countUnread bool) error
	// ClaimTaskCreation atomically marks a request as "a task is being made from me"
	// and reports whether the caller won the claim. It succeeds only while the thread
	// has no task_id and either was never claimed or its claim is older than
	// TaskCreationClaimTTL — a claim that stale belongs to a process that died
	// midway, and refusing forever would leave the button permanently dead.
	//
	// The claim is what makes Service.CreateTaskFromThread safe to retry. Without it,
	// a client whose request timed out after the task was created but before the link
	// was recorded would re-enter the "no task yet" branch on its retry and produce a
	// second task for one request — work duplicated on a board, and two threads
	// deriving their resolution from different tasks.
	ClaimTaskCreation(ctx context.Context, id uuid.UUID) (claimed bool, err error)

	// Messages ----------------------------------------------------------------

	// UpsertMessage stores one letter keyed on (mailbox_id, uid): a letter the
	// mailbox already holds is updated rather than inserted, which is what makes
	// a re-synced folder idempotent. The returned row is the stored one whether
	// it was new or not, and the bool says which — a sync pass needs it to raise
	// the thread's counters exactly once, because a letter counted twice is a
	// badge that never matches what anyone has read. It is the same answer
	// EnqueueOutbox gives. ErrMessageDuplicate means the partial unique index on
	// (mailbox_id, message_id) fired: the mailbox already holds this Message-ID
	// under another UID, so the caller resolves to the stored letter instead.
	UpsertMessage(ctx context.Context, w MessageWrite) (*Message, bool, error)
	GetMessage(ctx context.Context, id uuid.UUID) (*Message, error)
	// ListMessages returns one thread's letters, oldest first.
	ListMessages(ctx context.Context, threadID uuid.UUID) ([]*Message, error)
	// ListMessageHeaders is ListMessages without the bodies. A thread list shows
	// each letter's header line, and reading every body to render one screen
	// would fetch megabytes per page; the bodies belong to the thread view and to
	// StoreBody's window, not to the list.
	ListMessageHeaders(ctx context.Context, threadID uuid.UUID) ([]*Message, error)
	// FindMessageByMessageID is the second key: the letter in this mailbox
	// carrying this Message-ID, which is how a letter a provider re-issued in
	// another folder is recognised as the same one. An empty messageID matches
	// nothing, because empty Message-IDs must not collide.
	FindMessageByMessageID(ctx context.Context, mailboxID uuid.UUID, messageID string) (*Message, error)
	// StoreBody writes a fetched body and stamps the time, so the list can say
	// the body arrived rather than guessing from the letter's age.
	StoreBody(ctx context.Context, id uuid.UUID, text, html string, fetchedAt time.Time) error
	// MarkThreadSeen clears the unread badge of a whole thread: every unseen
	// letter of it becomes seen and the thread's counter is recomputed from what
	// is still unseen, rather than decremented by a delta. A delta is what loses
	// a letter that arrived between the two writes.
	MarkThreadSeen(ctx context.Context, threadID uuid.UUID) error

	// Attachments -------------------------------------------------------------

	// UpsertAttachment stores one part keyed on (message_id, part_name), so a
	// re-synced letter's same part is one row and not two.
	UpsertAttachment(ctx context.Context, w AttachmentWrite) (*Attachment, error)
	ListAttachments(ctx context.Context, messageID uuid.UUID) ([]*Attachment, error)
	// SetAttachmentStorage records the object-storage key once the bytes were
	// fetched.
	SetAttachmentStorage(ctx context.Context, id uuid.UUID, storageKey string) error
	// SetAttachmentTask links the copy that was attached to a task. Clearing it
	// must not make the next sync fetch the bytes again, which is why the stored
	// key survives.
	SetAttachmentTask(ctx context.Context, id uuid.UUID, attachmentID *uuid.UUID) error

	// Outbox ------------------------------------------------------------------

	// EnqueueOutbox adds one send and reports whether the row is new. A key the
	// mailbox already used returns the existing row instead of a second one, so a
	// repeated click is one send and not two.
	EnqueueOutbox(ctx context.Context, w OutboxWrite) (*OutboxEntry, bool, error)
	GetOutbox(ctx context.Context, id uuid.UUID) (*OutboxEntry, error)
	GetOutboxByKey(ctx context.Context, mailboxID uuid.UUID, idempotencyKey string) (*OutboxEntry, error)
	// ListOutboxUnsent returns the queued rows, oldest first: the retry sweep. A
	// row that ran out of attempts is 'failed' and is deliberately not returned —
	// it needs someone to look at it, and sweeping it would mail the client on
	// every tick forever.
	ListOutboxUnsent(ctx context.Context, limit int) ([]*OutboxEntry, error)
	// ListOutboxByMailbox is one mailbox's ledger, newest first, sent rows
	// included: what the settings block shows. Cap the page the same way.
	ListOutboxByMailbox(ctx context.Context, mailboxID uuid.UUID, limit int) ([]*OutboxEntry, error)
	// MarkOutboxSent closes a row with the Message-ID the letter went out with,
	// which is what lets the next reply thread off it.
	MarkOutboxSent(ctx context.Context, id uuid.UUID, providerMessageID string, sizeBytes int64) error
	// MarkOutboxFailed increments the attempts and stores the reason, leaving the
	// row queued so the sweep picks it up again.
	MarkOutboxFailed(ctx context.Context, id uuid.UUID, reason string) error
	// MarkOutboxExhausted is the same write with the final status: a send that
	// ran out of attempts and needs someone to look at it.
	MarkOutboxExhausted(ctx context.Context, id uuid.UUID, reason string) error

	// OAuth applications ------------------------------------------------------

	// ListOAuthApplications returns every provider's registration. A provider
	// with no row is simply absent, which is the fact "not configured" — there
	// are no seeded empty rows to tell apart from a filled-in one.
	ListOAuthApplications(ctx context.Context) ([]*OAuthApplication, error)
	// GetOAuthApplication returns one provider's registration including its
	// sealed secret.
	GetOAuthApplication(ctx context.Context, provider Provider) (*OAuthApplication, error)
	// PutOAuthApplication writes one provider's registration; a nil ClientSecret
	// keeps the stored one.
	PutOAuthApplication(ctx context.Context, w OAuthApplicationWrite) (*OAuthApplication, error)
	// DeleteOAuthApplication removes one provider's registration, which is how a
	// tenant switches its mailboxes back to app passwords.
	DeleteOAuthApplication(ctx context.Context, provider Provider) error
}
