package mailbox

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// Which half of the connection failed. The same rejection means two different
// things in the two halves: a 535 during the handshake is a credential the mailbox
// owner has to replace, and a 535 during a send is a tenant that has switched SMTP
// AUTH off — the first freezes the mailbox, the second is a sentence the settings
// block shows next to the provider's own known limits.
const (
	smtpPhaseHandshake = "handshake"
	smtpPhaseSend      = "send"
)

// connectSMTP opens, secures and authenticates one SMTP SUBMISSION session. Every
// letter opens its own and closes it, for the same reason the IMAP side does: a
// provider that counts connections is a provider this build has to survive, and a
// session held open between sends is one that dies quietly overnight.
func (c *Client) connectSMTP(ctx context.Context) (*smtp.Client, error) {
	raw, err := c.dial(ctx, "tcp", address(c.cfg.SmtpHost, c.cfg.SmtpPort))
	if err != nil {
		return nil, smtpErr(err, c.cfg.SmtpHost, smtpPhaseHandshake)
	}
	conn, err := handshakeBound(ctx, c.cfg.Timeout, raw, func() (*smtp.Client, error) {
		var (
			smtpConn *smtp.Client
			herr     error
		)
		if c.cfg.SmtpPort == ImplicitTLSPort {
			// TLS from the first byte, then the greeting. This is the path Yandex
			// 360 and VK WorkSpace use, so it is the one that has to name the host:
			// a session that introduces itself as "localhost" to a corporate
			// submission server is the first thing its own filters look at.
			tlsConn := tls.Client(raw, c.tlsConfig(c.cfg.SmtpHost))
			if herr = tlsConn.Handshake(); herr == nil {
				smtpConn = smtp.NewClient(tlsConn)
				herr = smtpConn.Hello(helloName(c.cfg.Email))
			}
		} else {
			// NewClientStartTLS greets and upgrades before it returns, so the host
			// name cannot be set on this path: the session introduces itself as
			// "localhost". It is a limitation of the library, not a choice, and it
			// costs nothing — no provider this product serves refuses a session for
			// its name — so STARTTLS on 587 stays the default rather than being
			// replaced by a hand-rolled exchange that could get it wrong.
			smtpConn, herr = smtp.NewClientStartTLS(raw, c.tlsConfig(c.cfg.SmtpHost))
		}
		if herr != nil {
			return nil, herr
		}
		smtpConn.CommandTimeout = c.cfg.Timeout
		// SubmissionTimeout is left at the library's twelve minutes on purpose: it
		// covers the upload of the letter's bytes after the final dot, which on a
		// slow link is far longer than one command round trip and must not be cut
		// down to the command timeout.
		if herr = c.authenticateSMTP(smtpConn); herr != nil {
			return nil, herr
		}
		return smtpConn, nil
	})
	if err != nil {
		// The handshake failed inside the library, which does not promise to have
		// closed the socket it was handed.
		_ = raw.Close()
		return nil, smtpErr(err, c.cfg.SmtpHost, smtpPhaseHandshake)
	}
	return conn, nil
}

// helloName is the host a session introduces itself as. The mailbox's own domain is
// the right answer when there is one, because it is a name the receiving server can
// check and one that matches the letters this mailbox sends.
func helloName(email string) string {
	if _, domain, found := strings.Cut(email, "@"); found && domain != "" {
		return domain
	}
	return "interstorm.local"
}

// authenticateSMTP proves who the session is.
func (c *Client) authenticateSMTP(conn *smtp.Client) error {
	kind := c.cfg.AuthKind
	if kind == "" {
		kind = AuthKindAppPassword
	}
	switch kind {
	case AuthKindAppPassword:
		if c.cfg.Secret == "" {
			return fmt.Errorf("%w: the mailbox has no app password", ErrAuth)
		}
		if !conn.SupportsAuth(sasl.Plain) {
			return fmt.Errorf("%w: %s does not offer PLAIN", ErrUnsupportedAuth, c.cfg.SmtpHost)
		}
		// The empty identity is right for every mailbox of this product: SASL's
		// authorization id is a delegate's name, and a service desk is not one.
		return conn.Auth(sasl.NewPlainClient("", c.login(), c.cfg.Secret))
	case AuthKindOAuth:
		return c.authenticateOAuthSMTP(conn)
	default:
		return fmt.Errorf("%w: %s", ErrUnsupportedAuth, kind)
	}
}

// authenticateOAuthSMTP puts an oauth token on an SMTP session. go-smtp's
// SupportsAuth has no error alongside the answer, unlike go-imap's, so the two
// adapters of oauthMechanism differ only in shape.
func (c *Client) authenticateOAuthSMTP(conn *smtp.Client) error {
	saslClient, err := oauthMechanism(
		conn.SupportsAuth,
		c.oauthHost(c.cfg.SmtpHost),
		c.cfg.SmtpPort,
		c.login(),
		c.cfg.Secret,
	)
	if err != nil {
		return err
	}
	return conn.Auth(saslClient)
}

// probeSMTP authenticates on the sending side and reports what happened instead of
// returning an error.
//
// A mailbox that reads is worth connecting even when the tenant has SMTP AUTH
// switched off — that is the most common Microsoft 365 outcome, and refusing the
// whole connection over it would hide the half that works. The detail is the
// sentence the settings block shows, with the provider's known limits in front of
// it, because "authentication failed" on such a tenant is very often that.
func (c *Client) probeSMTP(ctx context.Context) (bool, string) {
	conn, err := c.connectSMTP(ctx)
	if err != nil {
		return false, smtpDetail(err, c.profile.KnownLimits)
	}
	defer func() { _ = conn.Quit() }()
	return true, ""
}

// smtpDetail is the sentence a person is shown when the sending side did not open.
func smtpDetail(err error, knownLimits string) string {
	detail := err.Error()
	switch {
	case errors.Is(err, ErrSendRefused), errors.Is(err, ErrUnsupportedAuth), errors.Is(err, ErrAuth):
		if knownLimits != "" {
			detail = knownLimits + " " + detail
		}
	case errors.Is(err, ErrUnavailable), errors.Is(err, ErrTimeout):
		detail += "; the mailbox stays connected and sending is retried."
	}
	return detail
}

// Send mails one letter and reports what the provider accepted.
func (c *Client) Send(ctx context.Context, msg OutboundMessage, raw []byte) (SendResult, error) {
	conn, err := c.connectSMTP(ctx)
	if err != nil {
		return SendResult{}, err
	}
	defer func() { _ = conn.Quit() }()

	// The server's own limit is read before the letter is uploaded. A 552 after a
	// megabyte has gone out is a slower way of learning something the SIZE
	// extension already announced.
	if size, ok := conn.MaxMessageSize(); ok && size > 0 && int64(len(raw)) > int64(size) {
		return SendResult{}, fmt.Errorf("%w: the letter is %d bytes and %s accepts %d",
			ErrMessageTooLarge, len(raw), c.cfg.SmtpHost, size)
	}
	recipients := make([]string, 0, len(msg.To)+len(msg.Cc))
	for _, addr := range msg.To {
		recipients = append(recipients, addr.Addr)
	}
	for _, addr := range msg.Cc {
		recipients = append(recipients, addr.Addr)
	}
	if len(recipients) == 0 {
		return SendResult{}, fmt.Errorf("%w: the letter has no recipient", ErrInvalidAddress)
	}
	// Every recipient goes in the envelope, Cc included: a letter handed to the
	// server with an envelope of one address is relayed to that one and the copies
	// are silently dropped by the provider's own filter.
	if err := conn.SendMail(msg.From, recipients, bytes.NewReader(raw)); err != nil {
		return SendResult{}, smtpErr(err, c.cfg.SmtpHost, smtpPhaseSend)
	}
	return SendResult{MessageID: msg.MessageID, Size: int64(len(raw))}, nil
}

// messageTooLargePhrases are the server's own words for a letter it will not take
// because of its size. They are matched against the message of a 5xx only, where
// "too large" cannot mean anything else: a quota refusal says "mailbox full" or
// "exceeds storage", not "message too large".
var messageTooLargePhrases = []string{"too large", "too big"}

// smtpErr turns a library error into one of this package's sentinels. Unlike the
// IMAP side, go-smtp keeps the response code, so the classification reads the code
// and only falls back to the server's text where the code alone cannot say
// enough — a 535 is a rejected credential or a switched-off protocol depending on
// which half of the connection produced it.
func smtpErr(err error, host, phase string) error {
	if err == nil {
		return nil
	}
	if classified(err) {
		return err
	}
	switch {
	case errors.Is(err, netguard.ErrBlocked):
		return fmt.Errorf("%w: %s is not reachable from this installation: %w", ErrUnavailable, host, err)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed):
		return fmt.Errorf("%w: the SMTP session ended: %w", ErrUnavailable, err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}

	var smtpError *smtp.SMTPError
	if errors.As(err, &smtpError) {
		switch {
		case smtpError.Code == 535:
			text := strings.ToLower(smtpError.Message)
			if containsAny(text, protocolDisabledPhrases) {
				// "Authentication mechanism is disabled" is a tenant setting, not a
				// credential: the same app password works the moment an
				// administrator switches it on, so freezing the mailbox would send
				// someone to change a credential that was fine.
				return fmt.Errorf("%w: %s has this authentication method switched off: %w",
					ErrSendRefused, host, smtpError)
			}
			if phase == smtpPhaseHandshake {
				return fmt.Errorf("%w: %s: %w", ErrAuth, host, smtpError)
			}
			return fmt.Errorf("%w: %s refused the letter: %w", ErrSendRefused, host, smtpError)
		case smtpError.Code >= 500:
			// A letter the server will not take because of its size is told apart
			// from a policy refusal: the first is the caller's to fix — split the
			// letter or drop the file — and the second is the tenant's.
			if containsAny(strings.ToLower(smtpError.Message), messageTooLargePhrases) {
				return fmt.Errorf("%w: %s: %w", ErrMessageTooLarge, host, smtpError)
			}
			// A permanent rejection otherwise: a policy the provider enforces, a
			// recipient it refuses. None of these change on a retry.
			return fmt.Errorf("%w: %s: %w", ErrSendRefused, host, smtpError)
		case smtpError.Temporary():
			return fmt.Errorf("%w: %s: %w", ErrUnavailable, host, smtpError)
		}
		return fmt.Errorf("%w: %s: %w", ErrSendRefused, host, smtpError)
	}

	// No response code: a refusal that arrived as plain text, which is how
	// go-smtp reports a server that will not upgrade the connection.
	text := strings.ToLower(err.Error())
	switch {
	case strings.Contains(text, "starttls"):
		return fmt.Errorf("%w: %s will not upgrade the connection: %w", ErrUnsupportedAuth, host, err)
	case containsAny(text, authFailedPhrases):
		return fmt.Errorf("%w: %w", ErrAuth, err)
	case containsAny(text, mailboxQuotaPhrases):
		return fmt.Errorf("%w: %w", ErrQuota, err)
	case containsAny(text, protocolDisabledPhrases):
		return fmt.Errorf("%w: %s: %w", ErrSendRefused, host, err)
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}
