package mailbox

import (
	"errors"
	"fmt"
	"io"
	"net"
	"testing"

	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-smtp"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// deadlineError is a net.Error that says a command was not answered in time. It is
// what a provider that stops mid-command produces, and it has to be told apart from
// a rejection: one is retried, the other freezes the mailbox.
type deadlineError struct{}

func (deadlineError) Error() string   { return "i/o timeout" }
func (deadlineError) Timeout() bool   { return true }
func (deadlineError) Temporary() bool { return true }

// TestImapErrClassification is the table that decides whether a mailbox is frozen or
// retried. go-imap discards the response code, so the classification reads the
// server's own text — which is why each provider's wording is a case of its own.
func TestImapErrClassification(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		folder string
		want   error
	}{
		{"nil", nil, "INBOX", nil},
		{"already classified", fmt.Errorf("%w: the token is expired", ErrAuth), "INBOX", ErrAuth},
		{"blocked by the guard", fmt.Errorf("dial tcp: %w", netguard.ErrBlocked), "INBOX", ErrUnavailable},
		{"session ended", io.EOF, "INBOX", ErrUnavailable},
		{"connection closed", net.ErrClosed, "INBOX", ErrUnavailable},
		{"login disabled", client.ErrLoginDisabled, "INBOX", ErrUnsupportedAuth},
		{"timed out", deadlineError{}, "INBOX", ErrTimeout},
		{"microsoft", errors.New("LOGIN failed"), "INBOX", ErrAuth},
		{"yandex", errors.New("Invalid user name or password"), "INBOX", ErrAuth},
		{"expired token", errors.New("The access token has expired"), "INBOX", ErrAuth},
		{"locked", errors.New("mailbox is locked"), "INBOX", ErrMailboxLocked},
		{"connection limit", errors.New("Too many connections"), "INBOX", ErrMailboxLocked},
		{"quota", errors.New("INSUFFICIENT STORAGE"), "INBOX", ErrQuota},
		{"no such folder", errors.New("[CLOSED] No such mailbox"), "Archive", ErrFolderNotFound},
		{"renamed folder", errors.New("Invalid mailbox name"), "Archive", ErrFolderNotFound},
		{"mechanism disabled", errors.New("LOGIN is disabled"), "INBOX", ErrUnsupportedAuth},
		{"never seen", errors.New("something this build has not seen before"), "INBOX", ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := imapErr(tc.err, tc.folder)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("imapErr(nil) = %v, want nil", got)
				}
				return
			}
			if !errors.Is(got, tc.want) {
				t.Fatalf("imapErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
			// An unclassified error must not be reported as a credential failure:
			// that is what freezes a mailbox and sends someone to change a
			// credential that was fine.
			if tc.want != ErrAuth && tc.want != ErrUnsupportedAuth && IsCredentialFailure(got) {
				t.Errorf("imapErr(%v) reads as a credential failure", tc.err)
			}
		})
	}
}

// TestSmtpErrClassification is the same table for the sending side, where go-smtp
// keeps the response code. The phase matters: a 535 during the handshake is a
// credential to replace, and a 535 during a send is a tenant that has switched SMTP
// AUTH off.
func TestSmtpErrClassification(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		phase string
		want  error
	}{
		{"nil", nil, smtpPhaseHandshake, nil},
		{"already classified", fmt.Errorf("%w: no app password", ErrAuth), smtpPhaseHandshake, ErrAuth},
		{"blocked by the guard", fmt.Errorf("dial tcp: %w", netguard.ErrBlocked), smtpPhaseHandshake, ErrUnavailable},
		{"session ended", io.EOF, smtpPhaseSend, ErrUnavailable},
		{"timed out", deadlineError{}, smtpPhaseSend, ErrTimeout},
		{"rejected credential", &smtp.SMTPError{Code: 535, Message: "Authentication failed"}, smtpPhaseHandshake, ErrAuth},
		{"rejected credential while sending", &smtp.SMTPError{Code: 535, Message: "Authentication failed"}, smtpPhaseSend, ErrSendRefused},
		{"mechanism switched off", &smtp.SMTPError{Code: 535, Message: "Invalid authentication mechanism"}, smtpPhaseHandshake, ErrSendRefused},
		{"the library's own", smtp.ErrAuthFailed, smtpPhaseHandshake, ErrAuth},
		{"permanent rejection", &smtp.SMTPError{Code: 550, Message: "5.1.1 recipient rejected"}, smtpPhaseSend, ErrSendRefused},
		{"letter too large", &smtp.SMTPError{Code: 552, Message: "5.3.4 message too large"}, smtpPhaseSend, ErrMessageTooLarge},
		{"temporary failure", &smtp.SMTPError{Code: 451, Message: "4.3.0 try again later"}, smtpPhaseSend, ErrUnavailable},
		{"no starttls", errors.New("smtp: server doesn't support STARTTLS"), smtpPhaseHandshake, ErrUnsupportedAuth},
		{"never seen", errors.New("something this build has not seen before"), smtpPhaseSend, ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := smtpErr(tc.err, "smtp.office365.com", tc.phase)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("smtpErr(nil) = %v, want nil", got)
				}
				return
			}
			if !errors.Is(got, tc.want) {
				t.Fatalf("smtpErr(%v, %s) = %v, want %v", tc.err, tc.phase, got, tc.want)
			}
		})
	}
}

// TestSmtpErrKeepsThePhaseApart pins the one distinction the settings screen turns
// into advice: the same 535 is a password to replace in one phase and a tenant
// setting to change in the other.
func TestSmtpErrKeepsThePhaseApart(t *testing.T) {
	rejected := &smtp.SMTPError{Code: 535, Message: "Authentication failed; use an app password"}
	handshake := smtpErr(rejected, "smtp.yandex.ru", smtpPhaseHandshake)
	sending := smtpErr(rejected, "smtp.yandex.ru", smtpPhaseSend)
	if !errors.Is(handshake, ErrAuth) {
		t.Errorf("a 535 while authenticating = %v, want ErrAuth", handshake)
	}
	if errors.Is(handshake, ErrSendRefused) {
		t.Errorf("a 535 while authenticating reads as a refused send")
	}
	if !errors.Is(sending, ErrSendRefused) {
		t.Errorf("a 535 while sending = %v, want ErrSendRefused", sending)
	}
	if IsCredentialFailure(sending) {
		t.Errorf("a refused send freezes the mailbox: %v", sending)
	}
}

// TestRetryableAndCredentialFailure is the split the worker acts on: back off on the
// former, freeze on the latter.
func TestRetryableAndCredentialFailure(t *testing.T) {
	retryable := []error{
		ErrUnavailable, ErrTimeout, ErrMailboxLocked,
		fmt.Errorf("wrapped: %w", ErrUnavailable),
	}
	for _, err := range retryable {
		if !IsRetryable(err) {
			t.Errorf("IsRetryable(%v) = false", err)
		}
		if IsCredentialFailure(err) {
			t.Errorf("IsCredentialFailure(%v) = true", err)
		}
	}
	permanent := []error{
		ErrAuth, ErrUnsupportedAuth, ErrSendRefused, ErrQuota, ErrFolderNotFound,
		ErrMessageTooLarge, ErrMessageGone, ErrInvalidAddress,
	}
	for _, err := range permanent {
		if IsRetryable(err) {
			t.Errorf("IsRetryable(%v) = true", err)
		}
	}
	if !IsCredentialFailure(ErrAuth) || !IsCredentialFailure(ErrUnsupportedAuth) {
		t.Error("the credential failures do not read as credential failures")
	}
	if IsCredentialFailure(ErrSendRefused) {
		t.Error("a refused send is not a credential failure")
	}
}

// TestClassified is the pass-through both translators run first: an error that
// already carries an outcome is reported as it is, not re-classified by a phrase
// match on its own text.
func TestClassified(t *testing.T) {
	if !classified(fmt.Errorf("%w: and more", ErrQuota)) {
		t.Error("classified did not see a wrapped sentinel")
	}
	if classified(errors.New("quota is full but nothing wraps it")) {
		t.Error("classified saw a sentinel in plain text")
	}
}
