package mail

import (
	"errors"
	"fmt"
)

// Domain errors. The repository returns ErrNotFound, ErrEmailTaken and
// ErrMessageDuplicate; the service adds the validation ones, and the OAuth edges
// add ErrOAuthNotConfigured and ErrOAuthStateInvalid. The presenter answers each
// with its own MAIL_ code — see apierr — because a screen cannot decide what to
// offer a person from a status alone: "enter the password again", "wait, the server
// is not answering" and "this tenant switched sending off" are three different
// buttons. ErrNotFound reaches the presenter labelled with the row that was missing
// (AsNotFound), so a vanished request is not reported as a vanished mailbox.
// IsConflict lists what is 409: the row exists and is correctly stored, it just
// cannot be used until someone acts on it. ErrSendFailed is the far side refusing a
// letter, which reads as an upstream failure.
var (
	// ErrNotFound is a mailbox, thread, letter, attachment or ledger row that
	// does not exist.
	ErrNotFound = errors.New("mail: not found")
	// ErrMailboxNotFound, ErrThreadNotFound and ErrMessageNotFound are ErrNotFound
	// with the kind of row named, which is what lets the answer carry the code that
	// matches the screen's question: a request closed under an open task panel and a
	// mailbox deleted in another tab need different sentences. Each unwraps to
	// ErrNotFound, so a caller asking only "is it gone" keeps working.
	ErrMailboxNotFound = fmt.Errorf("%w: the mailbox does not exist", ErrNotFound)
	ErrThreadNotFound  = fmt.Errorf("%w: the request does not exist", ErrNotFound)
	ErrMessageNotFound = fmt.Errorf("%w: the letter does not exist", ErrNotFound)
	// ErrEmailTaken is a second mailbox with the same address in the same scope.
	// The comparison is case-insensitive, exactly like the drive and SQL
	// connectors, because two projects may each read support@ of different
	// tenants and one project may not read the same address twice.
	ErrEmailTaken = errors.New("mail: a mailbox with this address already exists in this scope")
	// ErrMessageDuplicate is a letter this mailbox already holds under the same
	// Message-ID, stored under a different UID: a provider re-issued it into
	// another folder. It is not a failure and not a missing row — the letter is
	// there — so the service resolves it to the stored one rather than letting a
	// duplicate reach the thread.
	ErrMessageDuplicate = errors.New("mail: this mailbox already holds a letter with the same Message-ID")
	// ErrEmailRequired is an empty address.
	ErrEmailRequired = errors.New("mail: an address is required")
	// ErrEmailInvalid is an address with no domain, or with whitespace in it —
	// neither can be logged into nor sent from.
	ErrEmailInvalid = errors.New("mail: the address is not a usable mailbox address")
	// ErrProviderInvalid is a provider this build does not speak. It is refused
	// rather than read as generic: a row naming a provider this build cannot
	// speak is a downgrade, and guessing its hosts produces an outage that reads
	// like a wrong password.
	ErrProviderInvalid = errors.New("mail: provider must be o365, yandex360, vk_workspace or generic")
	// ErrAuthKindInvalid is a kind other than oauth or app_password.
	ErrAuthKindInvalid = errors.New("mail: credential kind must be oauth or app_password")
	// ErrCredentialRequired is an app-password mailbox saved without a password.
	ErrCredentialRequired = errors.New("mail: an app password is required")
	// ErrCredentialUnreadable is a stored credential the configured key cannot
	// decrypt: the deployment enabled ENCRYPTION_KEY after the row was saved, so
	// it has to be entered again.
	ErrCredentialUnreadable = errors.New("mail: the stored credential cannot be decrypted with the current key; enter it again")
	// ErrNotSendable is a send from a mailbox that is not allowed to send: either
	// it was configured as read-only or it is frozen or revoked.
	ErrNotSendable = errors.New("mail: this mailbox is not allowed to send")
	// ErrStatusInvalid is a mailbox status this build cannot hold, or a move of the
	// connector's state that its own rules refuse. It is the settings block's "pause,
	// resume, revoke, restore" answering that the requested status is not one of
	// those, which is a caller mistake rather than the row's condition.
	ErrStatusInvalid = errors.New("mail: that mailbox status is not one this build can hold")
	// ErrRecipientRequired is a send with no recipient. A letter handed to a
	// server with an empty envelope is refused by every provider worth talking
	// to, and saying so here beats a round trip that ends in a 501.
	ErrRecipientRequired = errors.New("mail: at least one recipient is required")
	// ErrIdempotencyKeyRequired is a send without a caller's key. Without one a
	// retry — a double click, a worker restarting mid-send — mails the client
	// twice, and that is not recoverable.
	ErrIdempotencyKeyRequired = errors.New("mail: an idempotency key is required")
	// ErrBodyWindowInvalid is an activity window outside 0..MaxBodyWindowDays.
	ErrBodyWindowInvalid = errors.New("mail: the activity window must be between 0 and 3650 days")
	// ErrHostRequired is a mailbox on a profile with no preset hosts — the generic
	// one — saved without an IMAP or an SMTP server. Guessing them from the
	// address's domain is what produces an outage that reads like a wrong password.
	ErrHostRequired = errors.New("mail: this provider needs an IMAP and an SMTP host")
	// ErrFolderRequired is a mailbox configured to read no folder at all.
	ErrFolderRequired = errors.New("mail: at least one folder is required")
	// ErrMailboxRevoked is a read or a send asked of a mailbox whose access was
	// revoked. The row is still there on purpose — its threads have to say so — so
	// this is a conflict rather than a missing row.
	ErrMailboxRevoked = errors.New("mail: this mailbox's access has been revoked and has to be reconnected")
	// ErrTriageTransitionInvalid is a move the triage machine does not allow. It is
	// the caller's arrow, not the thread's state, so it reads 400: the screen asked
	// for something the model has no such move in.
	ErrTriageTransitionInvalid = errors.New("mail: that triage move is not allowed from the thread's current status")
	// ErrReasonInvalid is a resolution reason used where it means nothing: sent on
	// a move that does not close the thread, or 'none' offered as the reason a
	// thread closed.
	ErrReasonInvalid = errors.New("mail: a resolution reason only accompanies closing a thread")
	// ErrTextTooLong is a short text field — a display name, a login, a subject, a
	// caller's idempotency key — past the limit the schema and the screen share. It
	// is one sentinel because the answer to all of them is the same: shorten it.
	ErrTextTooLong = errors.New("mail: a text field is longer than this build allows")
	// ErrOAuthApplicationInvalid is a registration the consent flow cannot use: no
	// client id to send to the provider, or a redirect URI the provider would not
	// recognise. Both mean the same thing to the person filling the form in.
	ErrOAuthApplicationInvalid = errors.New("mail: the OAuth application needs a client id and an absolute http(s) redirect URI")
	// ErrOAuthNotConfigured is the oauth kind used on an installation with no
	// application registered for that provider. The settings screen says so
	// instead of offering a consent button that cannot complete.
	ErrOAuthNotConfigured = errors.New("mail: the OAuth application for this provider is not configured on this installation")
	// ErrOAuthStateInvalid is a callback whose signed state is missing, malformed,
	// expired or signed with another key.
	ErrOAuthStateInvalid = errors.New("mail: the OAuth state is invalid or expired")
	// ErrSendFailed is a letter the provider would not mail: it refused the
	// envelope, the tenant has sending switched off, or the server was not there.
	// It is deliberately neither a validation error nor a conflict — the request was
	// well formed and the row is fine, the far side said no — so the presenter
	// answers it as an upstream failure, and the ledger row keeps the provider's own
	// words for the person looking at the send.
	ErrSendFailed = errors.New("mail: the provider did not accept the letter")
	// ErrSendRefused is the tenant saying no to sending as such rather than to this
	// one letter: a Microsoft 365 account with SMTP AUTH switched off, an outgoing
	// port the administrator closed, a mailbox over its quota. Nothing a retry could
	// change and nothing the sender wrote is wrong, so it is a conflict with the
	// configuration rather than an upstream failure — the screen has to point at the
	// tenant's settings, and only an administrator can move them.
	ErrSendRefused = errors.New("mail: the tenant does not allow this mailbox to send")
	// ErrProviderUnavailable is the mail server not answering, timing out, holding
	// the folder open to another session, or not having the folder named. Nothing
	// the caller did is wrong and nothing an administrator can change helps right
	// now, so it reads as a dependency failure rather than a 500.
	ErrProviderUnavailable = errors.New("mail: the mail server did not answer")
	// ErrCredentialRejected is the provider refusing who the mailbox says it is: a
	// wrong app password, an expired or revoked token, an account the tenant locked.
	// The row is stored correctly — which is why this is not
	// ErrCredentialUnreadable, where the local key is what changed — and it needs a
	// person to enter the credential again, so it reads 409.
	ErrCredentialRejected = errors.New("mail: the provider rejected this mailbox's credential")
	// ErrBodyUnavailable is a letter whose body could not be fetched: the folder no
	// longer holds it, the server would not answer, or it is above the size cap. The
	// header row stays as it was — headers_only is a true statement about the row — so
	// the answer is "not right now" about the body rather than about the letter, which
	// is why it reads as a conflict and not as a lost row.
	ErrBodyUnavailable = errors.New("mail: the body could not be fetched from the mailbox")
	// ErrSubjectNormRequired is a thread stored without the folded subject the
	// fallback matcher keys on. It is a programming mistake rather than a caller
	// mistake, which is why it is here and not silently defaulted.
	ErrSubjectNormRequired = errors.New("mail: a thread needs its normalised subject")
	// ErrTaskCreationInProgress is a second "create a task from this request" while
	// the first one is still outstanding: the task may already exist and only the
	// link is missing, which is exactly the moment a retrying client is worst off
	// creating a second one. The screen's answer is to wait and read the thread, not
	// to click again, so it reads 409.
	ErrTaskCreationInProgress = errors.New("mail: a task is already being created for this request")
)

// AsNotFound labels a missing row with the kind of row it is, so the answer can
// carry the code that names it. Any other error is handed back untouched, which is
// what makes it safe on a path that can also fail for a reason the caller has to
// see — a transport outage is not a missing row.
func AsNotFound(err, kind error) error {
	if errors.Is(err, ErrNotFound) {
		return kind
	}
	return err
}

// IsValidationError reports whether err is a caller mistake, so the presenter
// answers 400 instead of 500.
func IsValidationError(err error) bool {
	for _, sentinel := range []error{
		ErrEmailRequired, ErrEmailInvalid, ErrProviderInvalid, ErrAuthKindInvalid,
		ErrCredentialRequired, ErrNotSendable, ErrStatusInvalid, ErrRecipientRequired,
		ErrIdempotencyKeyRequired, ErrBodyWindowInvalid, ErrFolderRequired,
		ErrHostRequired, ErrTriageTransitionInvalid, ErrReasonInvalid,
		ErrTextTooLong, ErrOAuthApplicationInvalid,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}

// IsConflict reports whether err means "the row exists and is fine, but it
// cannot be used right now", which the presenter answers 409 rather than 400.
func IsConflict(err error) bool {
	for _, sentinel := range []error{
		ErrEmailTaken, ErrCredentialUnreadable, ErrCredentialRejected,
		ErrOAuthNotConfigured, ErrMailboxRevoked, ErrBodyUnavailable,
		ErrSendRefused, ErrTaskCreationInProgress,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}
