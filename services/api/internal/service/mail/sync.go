package mailsvc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	"github.com/InterstormPRO/interstorm/services/api/internal/events"
	mbx "github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
)

// Syncing ---------------------------------------------------------------------

// Sync runs one pass over one mailbox and returns what it stored.
//
// The pass is the product's only source of mail until a provider transport arrives, so it is
// written to survive being wrong about one letter: a page is stored, the cursor is written
// after it, and a letter the provider mangled is skipped with a warning rather than ending the
// mailbox. A pass that stopped on the first odd Message-ID would mean one malformed newsletter
// silently stops a support team's inbox forever.
func (s *Service) Sync(ctx context.Context, id uuid.UUID) (*maildom.SyncResult, error) {
	mailbox, err := s.repo.GetMailbox(ctx, id)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	result := &maildom.SyncResult{MailboxID: id, Cursor: mailbox.LastUID}
	transport, err := s.connect(ctx, mailbox)
	if err != nil {
		// connect never dials: it opens the credential and reads the OAuth registration. So a
		// failure here is local rather than the provider's.
		switch {
		case errors.Is(err, maildom.ErrCredentialUnreadable):
			// A row the current key will not open needs a person, and a frozen row leaves the
			// worker's due list, so a backoff on it would only be written for the screen.
			s.freeze(ctx, mailbox, err)
			result.Frozen = true
			return nil, err
		case errors.Is(err, maildom.ErrMailboxRevoked) || errors.Is(err, maildom.ErrNotFound):
			// Not the worker's mailbox any more: nothing to record on it.
			return nil, err
		default:
			// Recorded rather than returned bare, because an active mailbox that stays in the
			// due list with an empty last_error is the "no mail arrived and no reason" screen
			// this design refuses: the row has to say that the registration is missing, the
			// host is not allowed, or the credential was refused.
			return nil, s.failPass(ctx, mailbox, err, result)
		}
	}
	defer func() { _ = transport.Close() }()

	if err := s.walk(ctx, mailbox, transport, result); err != nil {
		// Both are returned on purpose: the result says what the pass stored before it
		// stopped, and the error says why it stopped, which is what the screen answers with.
		// A caller who only wants the accounting reads the mailbox row's status instead.
		return result, err
	}
	return result, nil
}

// walk reads the mailbox's primary folder forward from the stored cursor.
func (s *Service) walk(ctx context.Context, mailbox *maildom.Mailbox, transport Transport, result *maildom.SyncResult) error {
	folder := primaryFolder(mailbox)
	cursor := sentCursor(mailbox.LastUID)
	validity := mailbox.UIDValidity
	rewound := false

	for result.Pages < maxPagesPerPass {
		// Counted per page so a screen watching a first sync of a full mailbox sees the
		// numbers move while the pass is running rather than five minutes later.
		stored := result.Letters
		page, err := transport.FetchPage(ctx, folder, cursor, pageSize)
		if err != nil {
			return s.failPass(ctx, mailbox, err, result)
		}
		if !rewound && validity > 0 && int64(page.UIDValidity) != validity {
			// A UIDVALIDITY the mailbox does not recognise means the folder was renumbered:
			// every letter may now be a different number, so the stored cursor would skip the
			// folder's whole beginning and the pass would report a healthy sync of nothing.
			// Rewinding once is safe because the letters are keyed on (mailbox_id, uid) — the
			// re-walk re-reads rows rather than duplicating them.
			s.log.Info("mail: the folder was renumbered, re-walking it",
				"mailbox_id", mailbox.ID, "stored_uidvalidity", validity, "folder_uidvalidity", page.UIDValidity)
			rewound = true
			validity = int64(page.UIDValidity)
			cursor = 0
			continue
		}
		validity = int64(page.UIDValidity)
		if err := s.storePage(ctx, mailbox, transport, folder, page, result); err != nil {
			return s.failPass(ctx, mailbox, err, result)
		}
		result.Pages++
		result.Cursor = int64(page.Cursor)
		// The cursor is written per page rather than once at the end: a pass cut short by its
		// page budget or by the process exiting has to resume where it stopped instead of
		// walking the folder's first two hundred letters forever.
		if err := s.repo.RecordSyncSuccess(ctx, mailbox.ID, maildom.SyncCursor{
			UIDValidity:   validity,
			LastUID:       int64(page.Cursor),
			HighestModseq: mailbox.HighestModseq,
			SyncedAt:      time.Now(),
		}); err != nil {
			return err
		}
		// After the cursor is written, so a screen that refetches on hearing about the page
		// sees a mailbox whose stored state includes it.
		if result.Letters > stored {
			s.emitMailbox(ctx, mailbox, "synced", map[string]any{
				"letters": result.Letters,
				"threads": result.Threads,
				"cursor":  result.Cursor,
			})
		}
		if len(page.Messages) < pageSize || page.Cursor <= cursor {
			// Either the folder is drained or the provider handed back the same place it was
			// given. The second case is the one that would otherwise spin.
			break
		}
		cursor = page.Cursor
	}
	return nil
}

// storePage stores one page's headers and then the bodies the activity window asks for.
//
// The two halves are deliberately separate. Headers come in one cheap IMAP command for the
// whole page and are what a thread list and the triage screen are built from; bodies are
// megabytes, and fetching them one letter per connection would be two hundred handshakes
// against a server that counts them. So the page's letters inside the window are collected and
// read over one connection, and everything older stays as headers until someone opens it.
func (s *Service) storePage(
	ctx context.Context,
	mailbox *maildom.Mailbox,
	transport Transport,
	folder string,
	page mbx.Page,
	result *maildom.SyncResult,
) error {
	pending := make(map[uint32]*maildom.Message, len(page.Messages))
	for _, letter := range page.Messages {
		stored, err := s.storeLetter(ctx, mailbox, letter, result)
		if err != nil {
			// One letter that will not store is a warning, not a failed mailbox: the page's
			// other letters are someone's request and the cursor moves past this one.
			s.log.Warn("mail: store a letter", "mailbox_id", mailbox.ID, "uid", letter.UID, "err", err)
			continue
		}
		if stored != nil && stored.BodyState == maildom.BodyHeadersOnly && mailbox.InWindow(letter.SentAt) {
			pending[letter.UID] = stored
		}
	}
	if len(pending) == 0 {
		return nil
	}

	uids := make([]uint32, 0, len(pending))
	for uid := range pending {
		uids = append(uids, uid)
	}
	// A map's order is nobody's order, and the folder's is ascending: sorted, the fetch is one
	// walk of the mailbox rather than a jump per letter.
	slices.Sort(uids)
	bodies, err := transport.FetchBodies(ctx, folder, uids)
	if err != nil {
		// The headers are already stored and the cursor will move, so the bodies of this page
		// are fetched by whoever opens them. Failing the pass over a body fetch would lose the
		// letters that came after it.
		s.log.Warn("mail: fetch bodies", "mailbox_id", mailbox.ID, "letters", len(uids), "err", err)
		result.Bodyless += len(pending)
		return nil
	}
	for _, uid := range uids {
		raw, ok := bodies[uid]
		if !ok {
			result.Bodyless++
			continue
		}
		if err := s.storeBody(ctx, pending[uid], raw); err != nil {
			s.log.Debug("mail: store a body", "mailbox_id", mailbox.ID, "uid", uid, "err", err)
			result.Bodyless++
		}
	}
	return nil
}

// storeLetter stores one arriving letter's headers into the request it belongs to and returns
// the row, which is what tells the caller whether the body still has to be fetched.
func (s *Service) storeLetter(
	ctx context.Context,
	mailbox *maildom.Mailbox,
	letter mbx.Message,
	result *maildom.SyncResult,
) (*maildom.Message, error) {
	sentAt := letter.SentAt
	if sentAt.IsZero() {
		// The transport falls back to the server's date; a letter that still arrives without
		// one is stored as if it came now, because a zero date sorts it below every thread.
		sentAt = time.Now()
	}
	thread, created, err := s.resolveThread(ctx, mailbox, letter.Subject, letter.InReplyTo,
		letter.References, sentAt, letter.AutoSender)
	if err != nil {
		return nil, err
	}
	if created {
		result.Threads++
	}
	reopened, err := s.reopenOnArrival(ctx, thread, letter.AutoSender)
	if err != nil {
		return nil, err
	}
	if reopened != nil {
		// reopenOnArrival moves the row it was handed and answers with it, so this is the
		// same thread with the state the reopen wrote — the event below has to carry the
		// status the request is back to rather than the one the letter arrived to.
		result.Reopened++
	}

	seen := hasFlag(letter.Flags, "\\Seen")
	message, isNew, err := s.repo.UpsertMessage(ctx, maildom.MessageWrite{
		ThreadID:   thread.ID,
		MailboxID:  mailbox.ID,
		UID:        int64(letter.UID),
		MessageID:  letter.MessageID,
		Direction:  maildom.DirectionIn,
		FromAddr:   letter.FromAddress,
		FromName:   letter.FromName,
		ToAddrs:    bareAddresses(letter.To),
		CcAddrs:    bareAddresses(letter.Cc),
		Subject:    storedSubject(letter.Subject),
		SentAt:     sentAt,
		SizeBytes:  letter.Size,
		HasAttach:  letter.HasAttachments,
		AutoSender: letter.AutoSender,
		InReplyTo:  letter.InReplyTo,
		Refs:       threadRefs(letter.InReplyTo, letter.MessageID, letter.References),
		// Headers only until the window decides: a row cannot claim a body the page did not
		// carry, and StoreBody is what flips it.
		BodyState: maildom.BodyHeadersOnly,
		Seen:      seen,
		Flags:     letter.Flags,
	})
	if errors.Is(err, maildom.ErrMessageDuplicate) {
		stored, lookupErr := s.repo.FindMessageByMessageID(ctx, mailbox.ID, letter.MessageID)
		if lookupErr != nil {
			return nil, lookupErr
		}
		// The same letter under a second UID: a provider that copied it into another folder, or
		// moved it and left the row behind. Its counters were raised when it first arrived, and
		// raising them again is a badge no number of reads can reconcile.
		return stored, nil
	}
	if err != nil {
		return nil, err
	}
	if !isNew {
		// Re-synced headers of a letter already counted. The row may still have gained its
		// flags, which is why the stored value is handed back rather than skipped.
		return message, nil
	}
	result.Letters++
	if err := s.repo.RecordArrival(ctx, thread.ID, sentAt, !seen); err != nil {
		return nil, err
	}
	// The automation engine is told about the letter before the screen is, and under
	// its own far larger budget: a request nobody announced is a request nothing will
	// answer, however full the triage board looks afterwards.
	if result.Letters <= maxPassActivityLetters {
		// The reopened row rather than the one the letter joined: an automation reading
		// {{mail.triage_status}} must see the state the request is back in, not the one
		// it was closed in before the letter arrived.
		announced := thread
		if reopened != nil {
			announced = reopened
		}
		s.publishActivity(ctx, activityMailNewMessage, announced, message)
	}
	// Announced once the row and its thread's counters are both written, so a client
	// that refetches on hearing about the letter reads a thread that already holds it.
	// Under the pass's budget: past maxPassThreadEvents letters the mailbox event says
	// everything a screen can act on, and the rest of the walk stays quiet.
	if result.Letters <= maxPassThreadEvents {
		if created {
			s.emitThread(ctx, events.TopicMailThreadCreated, thread)
		}
		if reopened != nil {
			s.emitThread(ctx, events.TopicMailThreadUpdated, reopened)
		}
		s.emitMessage(ctx, thread, message)
	}
	return message, nil
}

// Bookkeeping -----------------------------------------------------------------

// failPass records why a pass did not finish and returns the sentence the caller answers with.
//
// The two outcomes are different because the fixes are. A provider that is unreachable or busy
// needs another attempt, so the mailbox is pushed out along the backoff and the next tick
// retries it on its own. A provider that refuses the credential needs a person, so retrying it
// every two minutes fills last_error with the same words and changes nothing: the mailbox is
// paused, the screen shows why, and a new credential starts it again.
func (s *Service) failPass(ctx context.Context, mailbox *maildom.Mailbox, err error, result *maildom.SyncResult) error {
	mapped := providerError(err)
	failures := mailbox.ConsecutiveFailures + 1
	if recErr := s.repo.RecordSyncFailure(ctx, mailbox.ID, describe(mapped),
		NextAttempt(time.Now(), failures)); recErr != nil {
		s.log.Warn("mail: record a failed pass", "mailbox_id", mailbox.ID, "err", recErr)
	}
	// The row now carries this sentence, so the copy the event is built from does too.
	mailbox.LastError = describe(mapped)
	s.emitMailbox(ctx, mailbox, "failed", map[string]any{"pages": result.Pages})
	if !pauses(err) {
		return mapped
	}
	s.freeze(ctx, mailbox, mapped)
	result.Frozen = true
	return mapped
}

// freeze pauses a mailbox whose credential cannot be used.
func (s *Service) freeze(ctx context.Context, mailbox *maildom.Mailbox, reason error) {
	if err := s.repo.SetMailboxStatus(ctx, mailbox.ID, maildom.MailboxFrozen); err != nil {
		s.log.Warn("mail: freeze a mailbox", "mailbox_id", mailbox.ID, "err", err)
		return
	}
	mailbox.Status = maildom.MailboxFrozen
	mailbox.LastError = describe(reason)
	// The one event a stalled mailbox must produce: without it, a frozen connector is a
	// screen that shows yesterday's mail and no complaint.
	s.emitMailbox(ctx, mailbox, "frozen", nil)
}

// pauses reports whether a failure is one a person has to fix rather than one the next tick can
// resolve. It reads the platform's error, before the mapping, because after it the transport's
// distinction between "the server is down" and "the server said no" is flattened into a domain
// sentinel.
func pauses(err error) bool {
	return mbx.IsCredentialFailure(err) || errors.Is(err, maildom.ErrCredentialUnreadable)
}

// providerError maps the transport's outcomes onto the domain's, which is what lets the HTTP
// layer answer without importing internal/platform/mailbox.
//
// The mapping is not decoration: ErrAuth and ErrUnavailable arrive from the same call and mean
// opposite things to the person reading the screen — one has to re-enter a password, the other
// has to wait — and a tenant that switched sending off is a third, because only an administrator
// can change it.
func providerError(err error) error {
	switch {
	case err == nil:
		return nil
	case mbx.IsCredentialFailure(err):
		return fmt.Errorf("%w: %v", maildom.ErrCredentialRejected, err)
	case errors.Is(err, mbx.ErrUnavailable), errors.Is(err, mbx.ErrTimeout),
		errors.Is(err, mbx.ErrMailboxLocked), errors.Is(err, mbx.ErrFolderNotFound):
		return fmt.Errorf("%w: %v", maildom.ErrProviderUnavailable, err)
	case errors.Is(err, mbx.ErrMessageGone):
		// Not a missing row: the headers are stored and true, only the text has left
		// the folder, and the answer a person needs is "this one cannot be read".
		return fmt.Errorf("%w: %v", maildom.ErrBodyUnavailable, err)
	case errors.Is(err, mbx.ErrSendRefused), errors.Is(err, mbx.ErrQuota):
		// The tenant's own configuration, which no retry changes and no sender fixed.
		return fmt.Errorf("%w: %v", maildom.ErrSendRefused, err)
	case errors.Is(err, mbx.ErrInvalidAddress), errors.Is(err, mbx.ErrMessageTooLarge):
		return fmt.Errorf("%w: %v", maildom.ErrSendFailed, err)
	default:
		// An error the transport did not classify — a repository failure, a cancelled context —
		// is handed on unchanged, because dressing it as a mail outage would hide which of the
		// two the person has to fix.
		return err
	}
}

// Helpers ---------------------------------------------------------------------

// threadRefs is the list a letter is stored with: the chain it carries, the letter it answers,
// and its own identifier.
//
// The last element is what makes the strong matcher work at all. FindThreadByRefs looks for a
// stored letter whose refs hold the identifier an arriving letter quotes; if a letter recorded
// only the chain above it and never itself, the reply one level down would find no thread and a
// ten-letter conversation would become ten requests.
func threadRefs(inReplyTo, ownID string, refs []string) []string {
	return refKeys(inReplyTo, append(cloneStrings(refs), ownID))
}

// hasFlag reports whether a letter carries an IMAP flag, ignoring the case a server may answer
// it in.
func hasFlag(flags []string, want string) bool {
	for _, flag := range flags {
		if strings.EqualFold(strings.TrimSpace(flag), want) {
			return true
		}
	}
	return false
}

// bareAddresses is a header's recipient list as the row stores it: addresses, without the
// display names a client wrote next to them. The name belongs to the sender's taste and the
// reply has to be addressed to the mailbox, so the address is the half worth keeping.
func bareAddresses(list []mbx.Address) []string {
	out := make([]string, 0, len(list))
	for _, addr := range list {
		if trimmed := strings.TrimSpace(addr.Addr); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// sentCursor is the mailbox's cursor as the transport wants it: an unsigned IMAP UID, and zero
// for a mailbox that has never been walked. A negative value is a letter this product sent,
// which lives in no folder and must never widen a pass's start.
func sentCursor(lastUID int64) uint32 {
	if lastUID <= 0 {
		return 0
	}
	return uint32(lastUID)
}
