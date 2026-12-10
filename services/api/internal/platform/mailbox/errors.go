package mailbox

import "errors"

// Transport errors. Each one means exactly one thing, because the caller turns
// them into different outcomes: a credential failure freezes the mailbox and asks
// a person to reconnect, an unreachable server backs off and is retried on its
// own, and a refused send is a configuration of the client's tenant that only an
// administrator can change. A classifier that guessed wrong here is what makes
// "no mail arrives" unanswerable.
var (
	// ErrAuth is the provider rejecting who we are: a wrong app password, an
	// expired or revoked token, an account the tenant has locked.
	ErrAuth = errors.New("mailbox: authentication failed")
	// ErrUnsupportedAuth is a mechanism the server does not offer, or an oauth
	// mailbox on a provider whose application is not configured here.
	ErrUnsupportedAuth = errors.New("mailbox: the server does not offer this authentication method")
	// ErrUnavailable is the server not answering: a refused connection, a DNS
	// failure, a session dropped mid-command, or the SSRF guard refusing the
	// destination.
	ErrUnavailable = errors.New("mailbox: the mail server is unavailable")
	// ErrTimeout is a command the server did not answer in time.
	ErrTimeout = errors.New("mailbox: the server timed out")
	// ErrMailboxLocked is the server refusing to open the folder because another
	// session holds it, or the account is over its connection limit.
	ErrMailboxLocked = errors.New("mailbox: the mailbox is locked by another session")
	// ErrQuota is the server refusing because the mailbox is full.
	ErrQuota = errors.New("mailbox: the mailbox quota is exceeded")
	// ErrSendRefused is the provider refusing to mail at all — a Microsoft 365
	// tenant with SMTP AUTH switched off answers this — so the fix is on the
	// client's side and a retry changes nothing.
	ErrSendRefused = errors.New("mailbox: the provider refused to send")
	// ErrFolderNotFound is a folder the mailbox does not have: renamed, deleted,
	// or never visible to this credential.
	ErrFolderNotFound = errors.New("mailbox: the folder does not exist")
	// ErrMessageTooLarge is a letter above the caller's cap. It is stored without
	// a body rather than retried, because the same letter would be too large again.
	ErrMessageTooLarge = errors.New("mailbox: the message is larger than the limit")
	// ErrInvalidAddress is an address the RFC 5322 parser refuses.
	ErrInvalidAddress = errors.New("mailbox: the address is not valid")
	// ErrMessageGone is a letter the folder no longer holds: it was deleted or
	// expunged between the sync pass that stored its headers and the body fetch
	// that asks for them. The stored row is stale rather than wrong, so the caller
	// marks the letter unreadable instead of failing the whole thread.
	ErrMessageGone = errors.New("mailbox: the message is no longer in the folder")
)

// sentinels are the outcomes this package classifies. classified is the check both
// error translators run first, because the same error reaches them twice: a body
// fetch that already knows a letter is gone is reported as gone again, not as
// "unavailable" by a phrase match on its own text.
var sentinels = []error{
	ErrAuth,
	ErrUnsupportedAuth,
	ErrUnavailable,
	ErrTimeout,
	ErrMailboxLocked,
	ErrQuota,
	ErrSendRefused,
	ErrFolderNotFound,
	ErrMessageTooLarge,
	ErrMessageGone,
	ErrInvalidAddress,
}

// classified reports whether err already carries one of this package's outcomes.
func classified(err error) bool {
	for _, sentinel := range sentinels {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}

// IsRetryable reports whether err is a transport problem worth another pass, as
// opposed to a credential or policy failure a person has to fix. The worker backs
// off on the former and freezes the mailbox on the latter.
func IsRetryable(err error) bool {
	return errors.Is(err, ErrUnavailable) || errors.Is(err, ErrTimeout) || errors.Is(err, ErrMailboxLocked)
}

// IsCredentialFailure reports whether err is the provider rejecting the
// credential, which is what turns a mailbox to "frozen" instead of "retrying".
func IsCredentialFailure(err error) bool {
	return errors.Is(err, ErrAuth) || errors.Is(err, ErrUnsupportedAuth)
}
