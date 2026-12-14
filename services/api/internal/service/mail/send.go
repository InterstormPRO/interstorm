package mailsvc

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	mbx "github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
)

// Sending ---------------------------------------------------------------------

// draft is one letter as the composer asked for it: validated, addressed and given its
// identifier, but not yet attached to a thread or a row.
type draft struct {
	To         []string
	Cc         []string
	Subject    string
	Text       string
	HTML       string
	InReplyTo  string
	References []string
	// MessageID is generated here rather than by the MIME builder because three things
	// have to agree on it: the header that goes out, the stored letter's row, and the
	// ledger's provider_message_id. It is also what a retry reuses — a letter mailed twice
	// with one Message-ID is one letter to the recipient's server, and a letter mailed
	// twice with two of them is two.
	MessageID string
	SentAt    time.Time
}

// Send queues one letter and mails it.
//
// The queue comes first, on purpose. A row in mail_outbox is written before a single byte
// reaches a server, so a process that dies mid-send leaves a record of a letter that may or
// may not have gone out — and the ledger's uniqueness on (mailbox_id, idempotency_key) is
// what turns the person's second click into the same send rather than a second letter to
// the client. Nothing here waits for the worker: the composer's answer has to say whether
// the letter was accepted now.
func (s *Service) Send(ctx context.Context, in maildom.SendInput) (*maildom.OutboxEntry, error) {
	mailbox, err := s.repo.GetMailbox(ctx, in.MailboxID)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	if !mailbox.Sendable() {
		return nil, fmt.Errorf("%w: %s is %s", maildom.ErrNotSendable, mailbox.Email, mailbox.Status)
	}
	key, err := boundedText(in.IdempotencyKey, maildom.MaxIdempotencyKeyLength)
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, maildom.ErrIdempotencyKeyRequired
	}

	// A key the mailbox has already used is the whole answer, before anything is decided:
	// no thread is opened, no letter is stored, no server is called. This is the check that
	// makes a double click one send.
	if existing, err := s.repo.GetOutboxByKey(ctx, in.MailboxID, key); err == nil {
		if existing.Status == maildom.OutboxSent {
			return existing, nil
		}
		// The row was queued and never delivered — the process died between the enqueue and
		// the send, or the provider refused it and the attempt is still inside the ladder.
		// The letter is already stored, so it can be mailed from the rows rather than from a
		// request that may have been a different one.
		if err := s.deliverFromQueue(ctx, existing); err != nil {
			return nil, err
		}
		return s.repo.GetOutbox(ctx, existing.ID)
	} else if !errors.Is(err, maildom.ErrNotFound) {
		return nil, err
	}

	d, err := s.compose(mailbox, in)
	if err != nil {
		return nil, err
	}
	thread, err := s.targetThread(ctx, mailbox, in, d)
	if err != nil {
		return nil, err
	}
	// Checked after the thread has had its say, because a reply names nobody and still
	// has someone to answer: the composer sends a text and the request supplies the
	// address. A letter with no request behind it and no recipient is refused here
	// rather than mailed to an empty envelope.
	if len(d.To) == 0 {
		return nil, maildom.ErrRecipientRequired
	}
	// Measured once: the queue's size and the row's size describe the same assembled letter.
	size := s.wireSize(mailbox, d)
	entry, isNew, err := s.repo.EnqueueOutbox(ctx, maildom.OutboxWrite{
		MailboxID:      mailbox.ID,
		ThreadID:       &thread.ID,
		AccountID:      in.AccountID,
		IdempotencyKey: key,
		ToAddrs:        d.To,
		CcAddrs:        d.Cc,
		Subject:        d.Subject,
		SizeBytes:      size,
	})
	if err != nil {
		return nil, err
	}
	if !isNew {
		// Lost the race against an identical click. The other request owns the send; this
		// one reports the row it found rather than mailing the client a second letter.
		return entry, nil
	}

	// The letter is stored before it is mailed: it is the queue's payload, which is what
	// lets the sweep finish a send a crash interrupted without keeping a second copy of
	// the text on the ledger row. A row that ends 'failed' therefore does appear in the
	// thread — and the ledger beside it says it was not sent, which is the truth the screen
	// has to show rather than a letter that silently never existed.
	write := d.messageWrite(mailbox, thread.ID, sentUID(entry.ID), size)
	stored, _, err := s.repo.UpsertMessage(ctx, write)
	if err != nil {
		return nil, err
	}
	// An answer we wrote is never unread; it does move the thread, which is what the
	// counter's GREATEST is for.
	if err := s.repo.RecordArrival(ctx, thread.ID, d.SentAt, false); err != nil {
		return nil, err
	}
	sendErr := s.deliver(ctx, entry, write)
	// Announced after the ledger has settled either way, so a screen refetching on hearing
	// about the letter reads the row's final state rather than the queued one — a thread
	// whose newest letter was refused is exactly the case a colleague has to see. The
	// letter is in the request whether or not it went out, which is why this is not inside
	// the success branch.
	s.emitMessage(ctx, thread, stored)
	// The durable announcement goes out beside the screen's hint and for the same reason:
	// what the product sent is part of the request's history, and a graph that waits on it
	// must not depend on a pub/sub message surviving a restart.
	s.publishActivity(ctx, activityMailMessageSent, thread, stored)
	if sendErr != nil {
		return nil, sendErr
	}
	return s.repo.GetOutbox(ctx, entry.ID)
}

// ListOutbox is one mailbox's send ledger, newest first: what the settings block and the
// thread screen show, including the rows that already went out.
func (s *Service) ListOutbox(ctx context.Context, mailboxID uuid.UUID, limit int) ([]*maildom.OutboxEntry, error) {
	if limit <= 0 || limit > maildom.MaxOutboxPageSize {
		limit = maildom.MaxOutboxPageSize
	}
	return s.repo.ListOutboxByMailbox(ctx, mailboxID, limit)
}

// DrainOutbox delivers what the queue still holds and reports how many rows left it. The
// worker calls it; a caller who just queued a letter does not wait for a tick, because Send
// delivers on the spot and only a crash or a refused provider leaves a row here.
//
// One row's failure does not stop the sweep: a mailbox whose tenant switched SMTP AUTH off
// must not hold every other mailbox's letter behind it. The row's own attempt counter is
// what bounds it, and running out of attempts leaves it 'failed' for someone to read.
func (s *Service) DrainOutbox(ctx context.Context, limit int) (int, error) {
	entries, err := s.repo.ListOutboxUnsent(ctx, limit)
	if err != nil {
		return 0, err
	}
	delivered := 0
	for _, entry := range entries {
		if entry.Status != maildom.OutboxQueued {
			continue
		}
		if err := s.deliverFromQueue(ctx, entry); err != nil {
			s.log.Warn("mail: outbox delivery", "outbox_id", entry.ID, "mailbox_id", entry.MailboxID, "err", err)
			continue
		}
		delivered++
	}
	return delivered, nil
}

// deliverFromQueue mails a queued row from the rows alone: the ledger names the request, the
// letter stored under the row's own negative UID carries the text and the headers.
func (s *Service) deliverFromQueue(ctx context.Context, entry *maildom.OutboxEntry) error {
	letter, err := s.queuedLetter(ctx, entry)
	if err != nil {
		// Nothing to mail: the row is closed rather than retried forever, because a sweep that
		// cannot find its letter will never find it on a later pass either.
		return s.abandon(ctx, entry, err)
	}
	sendErr := s.deliver(ctx, entry, *letter)
	// The request is announced whatever the outcome: its newest letter has just moved from
	// "queued" to sent, refused or abandoned, and that is what the thread screen shows. The
	// letter itself was announced by the request that stored it, so this is the thread and not
	// a message — a client that already has the row only refreshes its status.
	if entry.ThreadID != nil {
		s.emitThreadByID(ctx, *entry.ThreadID)
	}
	return sendErr
}

// queuedLetter is the stored letter a queue row was written for. The lookup is exact rather
// than "the newest outgoing letter of the thread": a thread can hold several answers, and
// retrying the wrong one mails the wrong text to the right client.
func (s *Service) queuedLetter(ctx context.Context, entry *maildom.OutboxEntry) (*maildom.MessageWrite, error) {
	if entry.ThreadID == nil || *entry.ThreadID == uuid.Nil {
		return nil, fmt.Errorf("%w: the queue row names no request", maildom.ErrNotFound)
	}
	messages, err := s.repo.ListMessages(ctx, *entry.ThreadID)
	if err != nil {
		return nil, err
	}
	want := sentUID(entry.ID)
	for _, message := range messages {
		if message.UID != want {
			continue
		}
		return &maildom.MessageWrite{
			ThreadID:  message.ThreadID,
			MailboxID: message.MailboxID,
			UID:       message.UID,
			MessageID: message.MessageID,
			Direction: message.Direction,
			FromAddr:  message.FromAddr,
			FromName:  message.FromName,
			ToAddrs:   message.ToAddrs,
			CcAddrs:   message.CcAddrs,
			Subject:   message.Subject,
			SentAt:    message.SentAt,
			SizeBytes: message.SizeBytes,
			InReplyTo: message.InReplyTo,
			Refs:      message.Refs,
			BodyState: message.BodyState,
			BodyText:  message.BodyText,
			BodyHTML:  message.BodyHTML,
			Seen:      message.Seen,
			Flags:     message.Flags,
		}, nil
	}
	return nil, fmt.Errorf("%w: the queue row's letter is not in the thread", maildom.ErrNotFound)
}

// deliver mails one letter and writes the ledger's answer.
//
// The bytes are assembled here and only here, so the letter the server is given and the copy
// stored in the mailbox's Sent folder are the same bytes — same Message-ID, same date, same
// threading headers. A failure is recorded on the row and returned: the composer's screen has
// to show "the tenant has SMTP AUTH switched off" rather than a green tick, and the row has to
// say the same thing to whoever looks at the ledger later.
func (s *Service) deliver(ctx context.Context, entry *maildom.OutboxEntry, letter maildom.MessageWrite) error {
	mailbox, err := s.repo.GetMailbox(ctx, entry.MailboxID)
	if err != nil {
		return maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	if !mailbox.Sendable() {
		// Nothing a retry could change: the mailbox is paused, revoked or read-only, and a
		// row that stays queued would be swept on every tick forever to say the same thing.
		return s.abandon(ctx, entry,
			fmt.Errorf("%w: %s is %s", maildom.ErrNotSendable, mailbox.Email, mailbox.Status))
	}
	transport, err := s.connect(ctx, mailbox)
	if err != nil {
		// connect does not dial: it opens the credential and reads the registration. A failure
		// here is this installation not being able to use its own row, which the attempt ladder
		// has no power over.
		return s.abandon(ctx, entry, err)
	}
	defer func() { _ = transport.Close() }()

	msg := outbound(mailbox, letter)
	raw, err := mbx.BuildMessage(msg)
	if err != nil {
		// A letter this build cannot assemble is a mistake in the rows, not the provider's
		// refusal, and no number of retries turns it into a mailable one.
		return s.abandon(ctx, entry, fmt.Errorf("%w: %v", maildom.ErrSendFailed, err))
	}
	result, err := transport.Send(ctx, msg, raw)
	if err != nil {
		return s.recordSendFailure(ctx, entry, err)
	}

	messageID := result.MessageID
	if messageID == "" {
		// Some transports answer with the accepted envelope only. The identifier the letter
		// went out with is ours — it was generated before the bytes were assembled — and it
		// is what the next reply has to carry, so it is recorded rather than left blank.
		messageID = letter.MessageID
	}
	size := result.Size
	if size <= 0 {
		size = int64(len(raw))
	}
	if err := s.repo.MarkOutboxSent(ctx, entry.ID, messageID, size); err != nil {
		return err
	}
	// Best effort, as the platform documents it: a mailbox with no Sent folder, or one the
	// credential may not write to, has still sent the letter, and failing the send over the
	// copy would tell the person their client was not answered.
	if err := transport.AppendSent(ctx, msg, raw); err != nil {
		s.log.Warn("mail: append the sent copy", "mailbox_id", mailbox.ID, "err", err)
	}
	return nil
}

// recordSendFailure is the ledger's half of a failed send: the attempt is counted and the
// provider's own words are kept, and the row stays queued while the ladder has rungs left.
func (s *Service) recordSendFailure(ctx context.Context, entry *maildom.OutboxEntry, err error) error {
	mapped := providerError(err)
	reason := describe(mapped)
	attempts := entry.Attempts + 1
	mark := s.repo.MarkOutboxFailed
	if attempts >= maxSendAttempts {
		mark = s.repo.MarkOutboxExhausted
	}
	if markErr := mark(ctx, entry.ID, reason); markErr != nil {
		s.log.Warn("mail: record a failed send", "outbox_id", entry.ID, "err", markErr)
	}
	if mapped != err {
		// The transport's outcome already carries a domain sentinel of its own — refused
		// by the tenant, unreachable, a credential rejected — and flattening it into
		// "the provider did not accept the letter" is what makes the first two
		// unanswerable from the client side.
		return mapped
	}
	return fmt.Errorf("%w: %v", maildom.ErrSendFailed, err)
}

// abandon closes a queue row that will never be mailed and returns the reason it will not.
//
// These are the failures the attempt ladder has no power over: a mailbox that is paused,
// revoked or read-only, a credential this installation cannot open, a letter whose bytes cannot
// be assembled. Leaving such a row queued means the sweep picks it up on every tick, says the
// same sentence again, and never stops — while the ledger grows rows that no one can act on.
// Closing it as exhausted puts the sentence where a person reads it, and the stored letter
// beside the failed row is the thread's evidence that an answer was attempted.
func (s *Service) abandon(ctx context.Context, entry *maildom.OutboxEntry, err error) error {
	if markErr := s.repo.MarkOutboxExhausted(ctx, entry.ID, describe(err)); markErr != nil {
		s.log.Warn("mail: close an undeliverable send", "outbox_id", entry.ID, "err", markErr)
	}
	return err
}

// Composing -------------------------------------------------------------------

// compose validates what the composer sent and turns it into a draft.
//
// An empty body is allowed and an empty subject on a reply is filled in, because both are
// things a support team does on purpose: "sending the file now" with no text is a letter, and
// a reply whose subject line the client left alone should still read as a reply. What is
// refused here is a letter that cannot be delivered at all — no recipient, an address the
// RFC parser rejects, a subject past the cap.
func (s *Service) compose(mailbox *maildom.Mailbox, in maildom.SendInput) (*draft, error) {
	to, err := recipients(in.To)
	if err != nil {
		return nil, err
	}
	// An empty To is not refused here. The reply route arrives with no recipients at all
	// and the request completes them (see targetThread); Send checks the draft once both
	// have had their say, so a new letter with nobody in it is still refused.
	cc, err := recipients(in.Cc)
	if err != nil {
		return nil, err
	}
	subject, err := boundedText(in.Subject, maildom.MaxSubjectLength)
	if err != nil {
		return nil, fmt.Errorf("%w: the subject", err)
	}
	refs := refKeys(in.InReplyTo, in.References)
	inReplyTo := ""
	if in.InReplyTo != "" {
		inReplyTo = strings.Trim(strings.TrimSpace(in.InReplyTo), "<>")
	}
	return &draft{
		To:      to,
		Cc:      cc,
		Subject: subject,
		Text:    in.Text,
		HTML:    in.HTML,
		// The bare form: what the letter is stored under and what the next reply quotes.
		InReplyTo:  inReplyTo,
		References: refs,
		MessageID:  newMessageID(mailbox.Email),
		SentAt:     time.Now(),
	}, nil
}

// targetThread finds the request the letter belongs to and completes the headers a composer
// cannot be trusted with.
//
// A reply arrives as a thread id and a text: the composer does not know which letter it is
// answering, and In-Reply-To has to name the newest one or every other client reading the
// mailbox starts a second conversation. References is that letter's own chain plus its
// identifier, which is the shape RFC 5256 describes and the shape Gmail and Outlook expect.
func (s *Service) targetThread(ctx context.Context, mailbox *maildom.Mailbox, in maildom.SendInput, d *draft) (*maildom.Thread, error) {
	if in.ThreadID == nil || *in.ThreadID == uuid.Nil {
		// A new letter opens its own request. The subject is what it is grouped by from then
		// on, so the same rule that folds a thread from a header applies to a letter written
		// here: the folded form is stored, and a later "Re: ..." from the client joins it.
		thread, _, err := s.resolveThread(ctx, mailbox, d.Subject, d.InReplyTo, d.References, d.SentAt, false)
		if err != nil {
			return nil, err
		}
		return thread, nil
	}
	thread, err := s.repo.GetThread(ctx, *in.ThreadID)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrThreadNotFound)
	}
	if thread.MailboxID != mailbox.ID {
		// Answering a request that lives in another mailbox would mail from an address that
		// was never part of the conversation. ErrThreadNotFound is the right answer: from
		// this mailbox's point of view the request is not here.
		return nil, maildom.ErrThreadNotFound
	}
	if d.InReplyTo == "" || len(d.To) == 0 {
		// One read answers both questions, and they are the same question: what is this
		// letter part of, and who wrote the last word in it.
		if headers, err := s.repo.ListMessageHeaders(ctx, thread.ID); err == nil {
			if last := newestLetter(headers); last != nil {
				d.InReplyTo = last.MessageID
				d.References = refKeys(last.InReplyTo, append(cloneStrings(last.Refs), last.MessageID))
			}
			d.To = answeredBy(headers, mailbox.Email, d.To)
		}
		// A thread whose letters carry no Message-ID is answered without the header. The
		// thread on screen is still one request; only the client's own threading is weaker.
	}
	if d.Subject == "" {
		d.Subject = storedSubject(replySubject(thread.Subject))
	}
	return thread, nil
}

// newestLetter is the last letter of a thread read oldest first, which is the one being
// answered. A reply to the first letter of a six-letter chain is how a thread splits in the
// client's mail app.
func newestLetter(messages []*maildom.Message) *maildom.Message {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i] != nil {
			return messages[i]
		}
	}
	return nil
}

// answeredBy is who a reply writes to when the composer named nobody: the sender of the
// newest letter that arrived from outside this mailbox. A stated To always wins — a person
// who chose the recipients outranks a derivation — and letters addressed at the mailbox's
// own address are skipped, because a support address that reads back a copy of its own
// letter is not someone asking something, and answering it is how an auto-reply loop opens.
func answeredBy(messages []*maildom.Message, mailboxEmail string, stated []string) []string {
	if len(stated) > 0 {
		return stated
	}
	for i := len(messages) - 1; i >= 0; i-- {
		letter := messages[i]
		if letter == nil || letter.Direction != maildom.DirectionIn {
			continue
		}
		addr := strings.TrimSpace(letter.FromAddr)
		if addr == "" || strings.EqualFold(addr, mailboxEmail) {
			continue
		}
		return []string{addr}
	}
	return nil
}

// replySubject is the subject a reply carries when the composer left it blank. An existing
// marker is kept rather than doubled: "Re: Re: Заявка" is what a client that answered its own
// notification already looks like, and adding a third is one too many.
func replySubject(subject string) string {
	trimmed := strings.TrimSpace(subject)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	for _, marker := range []string{"re:", "fw:", "fwd:", "ответ:", "переслано:"} {
		if strings.HasPrefix(lower, marker) {
			return trimmed
		}
	}
	return "Re: " + trimmed
}

// wireSize is the letter's size as it is queued: the assembled bytes of the draft. It is
// measured rather than estimated because the number is shown as the letter's size and is what
// the provider's own limit is checked against on the way out.
func (s *Service) wireSize(mailbox *maildom.Mailbox, d *draft) int64 {
	msg := d.outbound(mailbox)
	raw, err := mbx.BuildMessage(msg)
	if err != nil {
		// An unbuildable letter is refused by deliver, which reports the same sentence; here
		// the text's length is a better answer than a failed request.
		return int64(len(d.Text) + len(d.HTML) + len(d.Subject))
	}
	return int64(len(raw))
}

// messageWrite is the stored form of a queued letter: the row the sweep reads back when the
// request that wrote it is long gone.
func (d *draft) messageWrite(mailbox *maildom.Mailbox, threadID uuid.UUID, uid int64, size int64) maildom.MessageWrite {
	return maildom.MessageWrite{
		ThreadID:  threadID,
		MailboxID: mailbox.ID,
		UID:       uid,
		// The bare identifier, so a later reply quotes exactly what the letter went out with.
		MessageID:  d.MessageID,
		Direction:  maildom.DirectionOut,
		FromAddr:   mailbox.Email,
		FromName:   mailbox.DisplayName,
		ToAddrs:    d.To,
		CcAddrs:    d.Cc,
		Subject:    d.Subject,
		SentAt:     d.SentAt,
		SizeBytes:  size,
		HasAttach:  false,
		AutoSender: false,
		InReplyTo:  d.InReplyTo,
		// The same rule as an arriving letter: a reply quoted from this one has to find it, and
		// the matcher looks for the quoted identifier inside the refs of the stored row.
		Refs: threadRefs(d.InReplyTo, d.MessageID, d.References),
		// Born with its body: an outgoing letter was written here, so there is no window that
		// could have excluded it and nothing to fetch later.
		BodyState: maildom.BodyFull,
		BodyText:  d.Text,
		BodyHTML:  d.HTML,
		// Read, because the person who wrote it did.
		Seen: true,
	}
}

// outbound is the platform's letter. The display name falls back to the address, which is what
// a mailbox with no display name set shows in a client.
func outbound(mailbox *maildom.Mailbox, w maildom.MessageWrite) mbx.OutboundMessage {
	fromName := mailbox.DisplayName
	if fromName == "" {
		fromName = mailbox.Email
	}
	return mbx.OutboundMessage{
		From:       mailbox.Email,
		FromName:   fromName,
		To:         mailAddresses(w.ToAddrs),
		Cc:         mailAddresses(w.CcAddrs),
		Subject:    w.Subject,
		Text:       w.BodyText,
		HTML:       w.BodyHTML,
		InReplyTo:  w.InReplyTo,
		References: ancestors(w.MessageID, w.Refs),
		MessageID:  w.MessageID,
		Date:       w.SentAt,
	}
}

// draftOutbound is the same letter while it is still only a draft, before it has a row to be
// read back from.
func (d *draft) outbound(mailbox *maildom.Mailbox) mbx.OutboundMessage {
	fromName := mailbox.DisplayName
	if fromName == "" {
		fromName = mailbox.Email
	}
	return mbx.OutboundMessage{
		From:       mailbox.Email,
		FromName:   fromName,
		To:         mailAddresses(d.To),
		Cc:         mailAddresses(d.Cc),
		Subject:    d.Subject,
		Text:       d.Text,
		HTML:       d.HTML,
		InReplyTo:  d.InReplyTo,
		References: ancestors(d.MessageID, d.References),
		MessageID:  d.MessageID,
		Date:       d.SentAt,
	}
}

// mailAddresses turns stored bare addresses into the platform's form. No display name is
// invented for a recipient: what the composer typed is an address, and a name attached to it
// here would be a guess shown to the client.
func mailAddresses(list []string) []mbx.Address {
	out := make([]mbx.Address, 0, len(list))
	for _, addr := range list {
		if trimmed := strings.TrimSpace(addr); trimmed != "" {
			out = append(out, mbx.Address{Addr: trimmed})
		}
	}
	return out
}

// recipients validates a recipient list. Each entry has to be a usable address: the provider
// refuses a letter whose envelope contains one bad address, and it refuses it in words that
// do not say which one.
func recipients(list []string) ([]string, error) {
	out := addressList(list)
	for _, addr := range out {
		if !isAddressUsable(addr) {
			return nil, fmt.Errorf("%w: %s", maildom.ErrEmailInvalid, addr)
		}
	}
	return out, nil
}

// newMessageID is the identifier a sent letter carries. It is generated before the letter is
// assembled rather than by the builder because the ledger and the next reply both have to know
// it, and a retry has to reuse it: the same Message-ID twice is one letter to a receiving
// server's de-duplication, and two identifiers is two letters to the client.
func newMessageID(from string) string {
	domain := "localhost"
	if at := strings.LastIndex(from, "@"); at >= 0 && at+1 < len(from) {
		domain = strings.ToLower(strings.TrimSpace(from[at+1:]))
	}
	return uuid.NewString() + "@" + domain
}

// sentUID is the negative UID a letter sent from here is stored under, derived from the ledger
// row's own id.
//
// The sign is the whole trick: IMAP UIDs are positive, so a sent letter cannot collide with an
// incoming one on the unique key (mailbox_id, uid), and the column needs no folder or origin
// discriminator. Deriving it from the row's id rather than from the clock makes it stable,
// which is what lets the sweep find the letter of a queue row again — and a repeated write of
// the same letter is one row, not two.
func sentUID(entryID uuid.UUID) int64 {
	value := int64(binary.BigEndian.Uint64(entryID[:8]))
	if value >= 0 {
		value = -value
	}
	if value == 0 {
		value = -1
	}
	return value
}

// cloneStrings copies a slice so appending to it cannot write into the caller's array: the
// References of the stored letter and the References of the reply are two lists that start out
// looking the same.
func cloneStrings(in []string) []string {
	out := make([]string, len(in))
	copy(out, in)
	return out
}
