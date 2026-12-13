package mailsvc

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	maildom "github.com/InterstormPRO/interstorm/services/api/internal/domain/mail"
	mbx "github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
)

// Bodies ----------------------------------------------------------------------

// GetMessage returns one letter with its body, fetching it from the provider when it was
// stored as headers only.
//
// This is the whole of the activity window's economy: a mailbox's two-year-old letters are
// listed for free because their bodies were never copied, and the copy happens at the
// moment someone opens the letter. A letter that cannot be fetched is still returned as an
// error rather than as its own headers, because the screen asked for the text and an empty
// pane with a 200 is worse than a sentence saying the mailbox would not give it.
func (s *Service) GetMessage(ctx context.Context, id uuid.UUID) (*maildom.Message, error) {
	message, err := s.repo.GetMessage(ctx, id)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMessageNotFound)
	}
	if message.BodyState == maildom.BodyFull || message.UID < 0 {
		// The second test is the letter this product sent: it is stored under a negative
		// UID because IMAP UIDs are positive, and there is no folder to fetch it back
		// from. Its body is the one that was written, already stored in full.
		return message, nil
	}
	if err := s.fetchBody(ctx, message); err != nil {
		return nil, err
	}
	return s.repo.GetMessage(ctx, id)
}

// ListAttachments is the parts a letter carried. A row exists from the sync that first saw
// the letter even when its bytes were never fetched, because the name and the size are what
// decides whether fetching them is worth anything.
func (s *Service) ListAttachments(ctx context.Context, messageID uuid.UUID) ([]*maildom.Attachment, error) {
	attachments, err := s.repo.ListAttachments(ctx, messageID)
	if err != nil {
		return nil, maildom.AsNotFound(err, maildom.ErrMessageNotFound)
	}
	return attachments, nil
}

// fetchBody loads one stored letter's body from its mailbox and writes it back.
func (s *Service) fetchBody(ctx context.Context, message *maildom.Message) error {
	mailbox, err := s.repo.GetMailbox(ctx, message.MailboxID)
	if err != nil {
		return maildom.AsNotFound(err, maildom.ErrMailboxNotFound)
	}
	transport, err := s.connect(ctx, mailbox)
	if err != nil {
		return err
	}
	defer func() { _ = transport.Close() }()

	raw, err := transport.FetchBody(ctx, primaryFolder(mailbox), uint32(message.UID))
	if err != nil {
		return bodyUnavailable(message, err)
	}
	if err := s.storeBody(ctx, message, raw); err != nil {
		return err
	}
	return nil
}

// storeBody parses a letter's bytes and writes the body and its parts. It is the same code
// for the lazy fetch and for the sync pass's batch of bodies.
//
// A letter above the body cap comes back from the parser with its headers and no text
// alongside the error, and that is exactly the row worth keeping: "this arrived and is too
// large to read" is a fact a support team acts on, while a letter that vanishes because it
// is big is a lost request.
func (s *Service) storeBody(ctx context.Context, message *maildom.Message, raw []byte) error {
	parsed, err := mbx.ParseMessage(raw, mbx.DefaultMaxBodyBytes, mbx.DefaultMaxAttachmentBytes)
	if err != nil {
		// A letter above the cap comes back from the parser with its headers and no text
		// alongside the error, and the row already stored is exactly the record worth
		// keeping: "this arrived and is too large to read" is a fact a support team acts
		// on, while a letter that vanishes because it is big is a lost request.
		return bodyUnavailable(message, err)
	}
	fetchedAt := time.Now()
	if err := s.repo.StoreBody(ctx, message.ID, parsed.Text, parsed.HTML, fetchedAt); err != nil {
		return err
	}
	if _, err := s.storeAttachments(ctx, message.ID, parsed.Attachments); err != nil {
		// The body is stored, which is what the caller asked for. A part whose row did not
		// write is a listing that misses one file, and the next pass over the letter
		// rewrites it; failing the read over it would hide the text.
		s.log.Warn("mail: store attachment rows", "message_id", message.ID, "err", err)
	}
	message.BodyText = parsed.Text
	message.BodyHTML = parsed.HTML
	message.BodyState = maildom.BodyFull
	message.BodyFetchedAt = &fetchedAt
	return nil
}

// storeAttachments writes one letter's part rows and returns how many were recorded.
//
// Slice 1 stores the metadata and not the bytes: the file stays in the mailbox, the row
// says its name, type and size, and the download path arrives with the object-storage
// prefix the attacher layer still needs. Writing StorageKey is this function's one
// remaining gap, and SetAttachmentStorage is the call that fills it in later without a
// migration.
func (s *Service) storeAttachments(ctx context.Context, messageID uuid.UUID, parts []mbx.Attachment) (int, error) {
	stored := 0
	for _, part := range parts {
		if _, err := s.repo.UpsertAttachment(ctx, maildom.AttachmentWrite{
			MessageID:   messageID,
			PartName:    part.PartName,
			FileName:    part.FileName,
			ContentType: part.ContentType,
			SizeBytes:   part.Size,
		}); err != nil {
			return stored, fmt.Errorf("mail: store attachment %q: %w", part.FileName, err)
		}
		stored++
	}
	return stored, nil
}

// bodyUnavailable is the sentence a body fetch answers with. The provider's own reason is
// kept inside it: "the letter was deleted from the folder" and "the server did not answer"
// are different things to a person deciding whether to try again, and both are different
// from "this product lost the body".
func bodyUnavailable(message *maildom.Message, err error) error {
	if mapped := providerError(err); mapped != err {
		return fmt.Errorf("%w: letter %d: %v", maildom.ErrBodyUnavailable, message.UID, mapped)
	}
	return fmt.Errorf("%w: letter %d: %v", maildom.ErrBodyUnavailable, message.UID, err)
}
