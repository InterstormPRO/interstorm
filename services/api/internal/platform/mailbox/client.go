// Package mailbox speaks the protocols a team mailbox is read and written with:
// IMAP4rev1 for the letters and SMTP SUBMISSION for the replies. It knows nothing
// about Interstorm PRO's mailboxes, threads, sealing or send ledger — it takes a connection
// description and answers with headers, bodies and a send result — so a provider
// REST API (Graph, Gmail) can land beside it as a second transport in slice 3
// instead of by rewriting this one.
//
// Two rules shape everything here. The engine works to the lowest common
// denominator of the three providers: no IDLE, no CONDSTORE or SORT dependency,
// UID cursors only — because "it does not work at the client" has to stay
// reproducible. And nothing is ever sent in the clear: TLS is required on both
// sides, and a server that will not do it is refused rather than downgraded.
package mailbox

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// Transport is one mailbox's mail surface.
type Transport interface {
	// Probe authenticates on both sides and reports what the credential can do.
	// It is the settings screen's "check" button: a mailbox that reads but cannot
	// send is half connected, and the send half is where a Microsoft tenant
	// usually fails.
	Probe(ctx context.Context) (ProbeInfo, error)
	// FetchPage returns the headers of every message whose UID is greater than
	// cursor, oldest first, at most limit of them. It never sets \Seen: the mailbox
	// belongs to the people who read it in their own client, and a service desk
	// that read mail would empty their unread counters.
	FetchPage(ctx context.Context, folder string, cursor uint32, limit int) (Page, error)
	// FetchBody returns one letter's bytes, headers included.
	FetchBody(ctx context.Context, folder string, uid uint32) ([]byte, error)
	// FetchBodies returns several letters over one connection, which is what
	// opening a thread needs: a thread is a dozen letters, and a connection per
	// letter is a dozen handshakes against a provider that counts them.
	FetchBodies(ctx context.Context, folder string, uids []uint32) (map[uint32][]byte, error)
	// Send mails one letter. raw is the bytes BuildMessage assembled, which the
	// caller also keeps so the same bytes can be appended to the Sent folder.
	Send(ctx context.Context, msg OutboundMessage, raw []byte) (SendResult, error)
	// AppendSent stores a copy of a sent letter in the mailbox's Sent folder, so
	// the mailbox shows what its owner wrote. It is best effort: a mailbox with no
	// Sent folder, or one the credential may not write to, is not a failed send.
	AppendSent(ctx context.Context, msg OutboundMessage, raw []byte) error
	// Close releases whatever the client holds.
	Close() error
}

// ProbeInfo is what a connection test reports.
type ProbeInfo struct {
	// Folders are the configured folders the credential opened for reading. A
	// mailbox whose INBOX cannot be opened is not connected at all, so the probe
	// fails rather than reporting an empty list.
	Folders []string
	// SMTPReady reports whether the sending side authenticated too.
	SMTPReady bool
	// SMTPDetail is why it did not, when it did not: the sentence a person is
	// shown instead of a bare "send failed".
	SMTPDetail string
}

// Page is one sync pass's answer.
type Page struct {
	// Messages are the letters of this page, oldest first.
	Messages []Message
	// UIDValidity is the folder's counter after the pass. A cursor means nothing
	// without it: a provider that reset the counter has renumbered every letter, so
	// the caller has to re-walk the folder instead of skipping a page of mail.
	UIDValidity uint32
	// Total is how many messages the folder holds.
	Total uint32
	// Cursor is the highest UID this pass saw, or the one it was given when nothing
	// arrived.
	Cursor uint32
}

// Message is one letter as a sync pass learns it, without its body.
type Message struct {
	UID         uint32
	MessageID   string
	Subject     string
	FromAddress string
	FromName    string
	To          []Address
	Cc          []Address
	// SentAt is the letter's own date, or the server's internal date when the
	// letter carries no parsable one.
	SentAt time.Time
	Size   int64
	Flags  []string
	// HasAttachments is inferred from the header block: a hint for the list screen,
	// not a promise that bytes were fetched.
	HasAttachments bool
	AutoSender     bool
	InReplyTo      string
	References     []string
}

// Address is one mail address.
type Address struct {
	Name string
	Addr string
}

// OutboundMessage is one letter to send. BuildMessage turns it into bytes; the
// bytes are what Send mails and what AppendSent stores, so the letter that goes
// out and the copy the mailbox keeps are the same one.
type OutboundMessage struct {
	// From is the mailbox address the letter is sent as. A provider authenticates
	// one principal and refuses another, so this is also the envelope sender.
	From     string
	FromName string
	To       []Address
	Cc       []Address
	Subject  string
	Text     string
	HTML     string
	// InReplyTo and References keep the thread alive in every other client that
	// reads the mailbox; without them a reply lands as a new letter. Both are the
	// bare identifiers a parsed header hands back, without angle brackets; a
	// bracketed one is trimmed rather than refused.
	InReplyTo  string
	References []string
	// MessageID is generated from the mailbox's domain when empty. Like the two
	// above it is stored bare, so the identifier the letter goes out with and the
	// one a later reply quotes are the same string.
	MessageID string
	// Date is the letter's header date; zero means now.
	Date time.Time
	// SentFolder is where AppendSent stores the copy; the default folder is used
	// when empty.
	SentFolder  string
	Attachments []Attachment
}

// Attachment is one file a letter carries.
type Attachment struct {
	FileName    string
	ContentType string
	// Content is the file's bytes, or nil when the file is above the cap: the
	// letter still records that it carried one, and how big it was.
	Content []byte
	// Size is the file's true size in bytes. It is stored even when Content is
	// nil, because "this letter has a 40 MB file" is the fact a support team acts
	// on and the bytes are not worth fetching for.
	Size int64
	// PartName identifies the MIME part inside the letter, which is what makes a
	// re-synced letter idempotent.
	PartName string
}

// SendResult is what the provider accepted.
type SendResult struct {
	// MessageID is the identifier the letter was sent with, which is what a later
	// reply puts in In-Reply-To.
	MessageID string
	Size      int64
}

// DefaultPageSize is how many letters one pass takes. A support mailbox's inbox is
// a few hundred messages; a page of 200 keeps a pass inside a minute without
// holding a connection open for longer.
const DefaultPageSize = 200

// DefaultMaxBodyBytes is the ceiling on one letter's stored bytes. Bodies are the
// fastest way to grow a customer's database, so the cap is on from the first slice
// rather than added when it hurts.
const DefaultMaxBodyBytes = 5 << 20

// DefaultMaxAttachmentBytes is the ceiling on one file. An attachment above it is
// recorded with its size and no bytes, so the letter still says it has one.
const DefaultMaxAttachmentBytes = 10 << 20

// Config describes one mailbox connection.
type Config struct {
	Provider    string
	Email       string
	DisplayName string
	AuthKind    string
	// Username is the principal the provider authenticates. Empty means the
	// address itself, which is right for almost every tenant but not for all of
	// them, so the row can carry its own.
	Username string
	// Secret is the app password, or the access token of an oauth mailbox, already
	// unsealed by the caller: this package never sees the sealing key. Empty is
	// legitimate at save time (an oauth mailbox exists before its consent round
	// trip fills it in), and every connection then says so instead of sending an
	// empty password and being told "authentication failed".
	Secret   string
	ImapHost string
	ImapPort int
	SmtpHost string
	SmtpPort int
	// Folders are the folders this mailbox reads. INBOX only by default: a support
	// account's Sent and Archives are noise for triage.
	Folders []string
	// OAuth is the installation's application, used to decide whether an oauth
	// mailbox can work here at all.
	OAuth OAuthApplication
	// Timeout bounds one command round trip. Zero means the profile's.
	Timeout time.Duration
	// MaxBodyBytes caps one letter's bytes. Zero means DefaultMaxBodyBytes.
	MaxBodyBytes int64
	// AllowedPrivateHosts is the operator's list of mail hosts that may resolve to
	// a private address. A self-hosted Exchange or Postfix on the same network is
	// a legitimate destination, so the exception is an explicit configuration line
	// rather than a silent hole in the guard.
	AllowedPrivateHosts *netguard.PrivateHosts
	// Dial overrides how a connection is made. nil means the netguard dialer, which
	// refuses private and internal addresses; the tests' in-process fake servers
	// live on loopback and are unreachable through it, so they inject their own.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// TLSConfig overrides the TLS settings of both connections. nil means a
	// verified connection to the host in the address.
	TLSConfig *tls.Config
}

// Client is the IMAP/SMTP transport.
type Client struct {
	cfg     Config
	profile Profile
}

// New returns the transport for one mailbox, filling the profile's defaults. It
// never contacts the provider: a settings screen has to be able to save a mailbox
// before anyone has a working credential, and the first connection belongs to the
// "check" button.
func New(cfg Config) (*Client, error) {
	profile := ResolveProfile(cfg.Provider)
	if cfg.ImapHost == "" {
		cfg.ImapHost = profile.ImapHost
	}
	if cfg.ImapPort <= 0 {
		cfg.ImapPort = profile.ImapPort
	}
	if cfg.SmtpHost == "" {
		cfg.SmtpHost = profile.SmtpHost
	}
	if cfg.SmtpPort <= 0 {
		cfg.SmtpPort = profile.SmtpPort
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = profile.Timeout
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if len(cfg.Folders) == 0 {
		cfg.Folders = []string{InboxFolder}
	}
	if cfg.ImapHost == "" || cfg.SmtpHost == "" {
		return nil, fmt.Errorf("mailbox: the %s profile has no host; set imap_host and smtp_host on the mailbox", profile.ID)
	}
	return &Client{cfg: cfg, profile: profile}, nil
}

// InboxFolder is the folder a mailbox reads unless the row says otherwise.
const InboxFolder = "INBOX"

// DefaultSentFolder is where AppendSent puts the copy when the letter names no
// folder.
const DefaultSentFolder = "Sent"

var _ Transport = (*Client)(nil)

// login is the principal the provider authenticates.
func (c *Client) login() string {
	if c.cfg.Username != "" {
		return c.cfg.Username
	}
	return c.cfg.Email
}

// tlsConfig returns the settings for a connection to a host. A nil override means
// a verified connection; the fake servers of the tests present a self-signed
// certificate and inject their own config instead.
func (c *Client) tlsConfig(host string) *tls.Config {
	if c.cfg.TLSConfig != nil {
		return c.cfg.TLSConfig
	}
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

// dial connects, honouring the operator's private-host list. Mail servers are
// external addresses for a hosted installation and internal ones for a
// self-hosted server on the same network, so the guard stays on and the exception
// is a configuration line.
func (c *Client) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if c.cfg.Dial != nil {
		return c.cfg.Dial(ctx, network, addr)
	}
	hosts := c.cfg.AllowedPrivateHosts
	if hosts.Empty() {
		return netguard.SafeDialContext(ctx, network, addr)
	}
	ctx = netguard.WithAllowedPrivateHosts(ctx, hosts)
	return netguard.SafeDialContextWithPrivateHosts(hosts)(ctx, network, addr)
}

// address is host:port in the form both libraries dial.
func address(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// handshakeBound runs a handshake beside the pass's context and a timer, and closes
// the socket when either of them ends first.
//
// Neither library can be told to give up on a server that stops answering. go-smtp
// reads its greeting under its own five-minute timeout, and NewClientStartTLS does
// the greeting and the STARTTLS exchange before it returns — so there is no moment
// at which a caller could set a shorter one. go-imap reads its greeting with no
// deadline at all unless the connection already carries one. Closing the socket is
// the only thing that unblocks them: the library call then returns its own error and
// nothing is left waiting on a connection nobody will use again.
//
// The result channel is buffered and is not waited for after the socket is closed,
// so a handshake that ignores the close cannot turn a bounded pass into an
// unbounded one.
func handshakeBound[T any](ctx context.Context, timeout time.Duration, conn net.Conn, fn func() (T, error)) (T, error) {
	var zero T
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	// The context's own deadline is the outer one: a pass cancelled at thirty
	// seconds should not keep a connection alive until the minute it was given.
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < timeout {
		timeout = time.Until(deadline)
	}
	if timeout <= 0 {
		return zero, fmt.Errorf("%w: the handshake with %s was already out of time", ErrTimeout, conn.RemoteAddr())
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return zero, err
	}

	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := fn()
		done <- result{value: value, err: err}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-done:
		if res.err != nil {
			return zero, res.err
		}
		// The deadline above is the handshake's own. Leaving it on the connection
		// would bound every later command by the time the handshake happened to
		// take, so it is cleared and the libraries set their own per command.
		_ = conn.SetDeadline(time.Time{})
		return res.value, nil
	case <-ctx.Done():
		_ = conn.Close()
		return zero, fmt.Errorf("%w: the pass was stopped: %w", ErrTimeout, ctx.Err())
	case <-timer.C:
		_ = conn.Close()
		return zero, fmt.Errorf("%w: %s did not answer the handshake within %s", ErrTimeout, conn.RemoteAddr(), timeout)
	}
}

// Probe authenticates on both sides. The IMAP half decides whether the mailbox is
// connected at all; the SMTP half is reported rather than returned as an error,
// because a mailbox that reads is worth connecting even when the tenant has SMTP
// AUTH switched off, and the detail is what the settings block shows.
func (c *Client) Probe(ctx context.Context) (ProbeInfo, error) {
	folders, err := c.probeIMAP(ctx)
	if err != nil {
		return ProbeInfo{}, err
	}
	ready, detail := c.probeSMTP(ctx)
	return ProbeInfo{Folders: folders, SMTPReady: ready, SMTPDetail: detail}, nil
}

// Close exists so a caller can treat every transport the same way. This client
// holds no connection between calls — every pass opens its own and closes it — so
// there is nothing to release.
func (c *Client) Close() error { return nil }
