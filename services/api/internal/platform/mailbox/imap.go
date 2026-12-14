package mailbox

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// startTLSIMAPPort is the only port on which a plaintext IMAP session is acceptable,
// because it is upgraded before a single letter is read. Every other port is treated
// as implicit TLS: a server on 993 handed a plaintext greeting fails the handshake,
// and a server on 143 handed a TLS record fails the same way, so the port decides and
// nothing is ever sent in the clear.
const startTLSIMAPPort = 143

// headerSection is the body section a sync pass fetches. The same value serves the
// fetch item and the lookup: go-imap matches a returned section against the one that
// was asked for, and a section built a second time is a section that is not found —
// the fetch would succeed and every letter would come back with no headers at all.
var headerSection = imap.BodySectionName{
	BodyPartName: imap.BodyPartName{
		Specifier: imap.HeaderSpecifier,
		Fields:    headerFields,
	},
	// Peek, because a service desk that read mail would empty the unread counters
	// of the people who read this mailbox in their own client.
	Peek: true,
}

// wholeSection is a whole letter, headers included, again without setting \Seen.
var wholeSection = imap.BodySectionName{Peek: true}

// connectIMAP opens, secures and authenticates one IMAP session. Every pass opens
// its own and closes it: a sync worker holds a session for the length of one pass,
// and a provider that counts connections is a provider this build has to survive.
func (c *Client) connectIMAP(ctx context.Context) (*client.Client, error) {
	raw, err := c.dial(ctx, "tcp", address(c.cfg.ImapHost, c.cfg.ImapPort))
	if err != nil {
		return nil, imapErr(err, c.cfg.ImapHost)
	}
	conn, err := handshakeBound(ctx, c.cfg.Timeout, raw, func() (*client.Client, error) {
		var (
			imapConn *client.Client
			herr     error
		)
		if c.cfg.ImapPort == startTLSIMAPPort {
			imapConn, herr = client.New(raw)
			if herr == nil {
				herr = c.upgradeIMAP(imapConn)
			}
		} else {
			tlsConn := tls.Client(raw, c.tlsConfig(c.cfg.ImapHost))
			if herr = tlsConn.Handshake(); herr == nil {
				imapConn, herr = client.New(tlsConn)
			}
		}
		if herr != nil {
			return nil, herr
		}
		imapConn.Timeout = c.cfg.Timeout
		if herr = c.authenticateIMAP(imapConn); herr != nil {
			return nil, herr
		}
		return imapConn, nil
	})
	if err != nil {
		// The handshake failed somewhere inside the library, which does not promise
		// to have closed the socket it was handed.
		_ = raw.Close()
		return nil, imapErr(err, c.cfg.ImapHost)
	}
	return conn, nil
}

// upgradeIMAP secures a plaintext session. A server that will not do STARTTLS is
// refused rather than downgraded: the session carries a credential and then the
// letters themselves, and a session in the clear is one this product never opens.
func (c *Client) upgradeIMAP(conn *client.Client) error {
	ok, err := conn.SupportStartTLS()
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %s does not offer STARTTLS on port %d",
			ErrUnsupportedAuth, c.cfg.ImapHost, c.cfg.ImapPort)
	}
	return conn.StartTLS(c.tlsConfig(c.cfg.ImapHost))
}

// authenticateIMAP proves who the session is. Which mechanism is used depends on the
// mailbox's credential kind, and an oauth mailbox whose application is not configured
// on this installation is refused here rather than sending an empty token and being
// told "authentication failed".
func (c *Client) authenticateIMAP(conn *client.Client) error {
	kind := c.cfg.AuthKind
	if kind == "" {
		kind = AuthKindAppPassword
	}
	switch kind {
	case AuthKindAppPassword:
		if c.cfg.Secret == "" {
			return fmt.Errorf("%w: the mailbox has no app password", ErrAuth)
		}
		// No capability check here: go-imap refuses LOGIN itself when the server
		// advertised LOGINDISABLED, which is the one case worth refusing before a
		// credential is put on the wire, and it re-reads the capabilities after
		// STARTTLS. Anything else the server does not offer comes back as a
		// rejection and is classified below.
		return conn.Login(c.login(), c.cfg.Secret)
	case AuthKindOAuth:
		return c.authenticateOAuthIMAP(conn)
	default:
		return fmt.Errorf("%w: %s", ErrUnsupportedAuth, kind)
	}
}

// authenticateOAuthIMAP puts an oauth token on an IMAP session.
func (c *Client) authenticateOAuthIMAP(conn *client.Client) error {
	saslClient, err := oauthMechanism(
		func(mechanism string) bool {
			ok, serr := conn.SupportAuth(mechanism)
			return serr == nil && ok
		},
		c.oauthHost(c.cfg.ImapHost),
		c.cfg.ImapPort,
		c.login(),
		c.cfg.Secret,
	)
	if err != nil {
		return err
	}
	return conn.Authenticate(saslClient)
}

// oauthHost is the server an OAUTHBEARER token is bound to. The token is issued for a
// service, not for an identity provider, so it is the mail host being talked to
// unless the profile names one.
func (c *Client) oauthHost(fallback string) string {
	if endpoints := ResolveProfile(c.cfg.Provider).Endpoints(c.cfg.OAuth); endpoints.Host != "" {
		return endpoints.Host
	}
	return fallback
}

// probeIMAP authenticates and opens every configured folder for reading. It reports
// the folders that opened and fails only when none did: a mailbox with one folder
// this credential cannot see is half connected, and the half that works is worth
// storing.
func (c *Client) probeIMAP(ctx context.Context) ([]string, error) {
	conn, err := c.connectIMAP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Logout() }()

	opened := make([]string, 0, len(c.cfg.Folders))
	var lastErr error
	for _, folder := range c.cfg.Folders {
		if _, serr := conn.Select(folder, true); serr != nil {
			lastErr = imapErr(serr, folder)
			continue
		}
		opened = append(opened, folder)
	}
	if lastErr != nil && len(opened) == 0 {
		return nil, lastErr
	}
	return opened, nil
}

// FetchPage returns the headers of every message whose UID is greater than cursor,
// oldest first, at most limit of them.
//
// The page carries the folder's UID validity counter: a cursor means nothing without
// it, because a provider that reset the counter has renumbered every letter and the
// caller has to re-walk the folder instead of skipping a page of mail.
func (c *Client) FetchPage(ctx context.Context, folder string, cursor uint32, limit int) (Page, error) {
	if limit <= 0 {
		limit = DefaultPageSize
	}
	conn, err := c.connectIMAP(ctx)
	if err != nil {
		return Page{}, err
	}
	defer func() { _ = conn.Logout() }()

	status, err := conn.Select(folder, true)
	if err != nil {
		return Page{}, imapErr(err, folder)
	}
	page := Page{UIDValidity: status.UidValidity, Total: status.Messages, Cursor: cursor}

	criteria := &imap.SearchCriteria{}
	if cursor > 0 {
		// "N:*" is the canonical form of "everything after N". A hand-built set with
		// the largest possible UID as its upper bound is refused by some gateways.
		set, serr := imap.ParseSeqSet(fmt.Sprintf("%d:*", cursor))
		if serr != nil {
			return Page{}, fmt.Errorf("%w: the cursor %d could not be read: %w", ErrUnavailable, cursor, serr)
		}
		criteria.Uid = set
	}
	uids, err := conn.UidSearch(criteria)
	if err != nil {
		return Page{}, imapErr(err, folder)
	}
	// A server is not obliged to answer in UID order, and a page that arrived
	// out of order would store the letters of a thread in the wrong sequence.
	sort.Slice(uids, func(i, j int) bool { return uids[i] < uids[j] })
	if len(uids) > limit {
		uids = uids[:limit]
	}
	if len(uids) == 0 {
		return page, nil
	}

	var set imap.SeqSet
	set.AddNum(uids...)
	channel := make(chan *imap.Message, len(uids))
	done := make(chan error, 1)
	go func() {
		done <- conn.UidFetch(&set, []imap.FetchItem{
			// FetchUid is not optional: the library drops a message whose UID it was
			// not asked for, because a UID of zero is indistinguishable from no UID.
			imap.FetchUid,
			imap.FetchFlags,
			imap.FetchInternalDate,
			imap.FetchRFC822Size,
			headerSection.FetchItem(),
		}, channel)
	}()

	highest := cursor
	for msg := range channel {
		if msg == nil || msg.Uid == 0 {
			continue
		}
		if msg.Uid > highest {
			highest = msg.Uid
		}
		row, perr := pageMessage(msg)
		if perr != nil {
			// A letter whose headers cannot be read is skipped rather than fatal, and
			// the cursor still moves past it: one malformed letter must not stop the
			// page, and must not be fetched again on every pass.
			continue
		}
		page.Messages = append(page.Messages, row)
	}
	if err := <-done; err != nil {
		return page, imapErr(err, folder)
	}
	page.Cursor = highest
	return page, nil
}

// pageMessage turns one fetched message into the row a sync pass stores. The body is
// never read here: the fetch asked for a header block only, so a page costs a
// fraction of a mailbox's traffic.
func pageMessage(msg *imap.Message) (Message, error) {
	if msg == nil || msg.Uid == 0 {
		return Message{}, errors.New("mailbox: the server returned a message without a UID")
	}
	row := Message{
		UID:    msg.Uid,
		Size:   int64(msg.Size),
		SentAt: msg.InternalDate,
		Flags:  msg.Flags,
	}
	section := msg.GetBody(&headerSection)
	if section == nil {
		return row, errors.New("mailbox: the server returned no headers")
	}
	raw, _ := io.ReadAll(section)
	summary, err := ParseHeaderBlock(raw)
	if err != nil {
		return row, err
	}
	row.MessageID = summary.MessageID
	row.Subject = summary.Subject
	row.FromAddress = summary.FromAddress
	row.FromName = summary.FromName
	row.To = summary.To
	row.Cc = summary.Cc
	if summary.HasDate {
		row.SentAt = summary.SentAt
	}
	row.HasAttachments = summary.HasAttachments
	row.AutoSender = summary.AutoSender
	row.InReplyTo = summary.InReplyTo
	row.References = summary.References
	return row, nil
}

// FetchBody returns one letter's bytes, headers included.
func (c *Client) FetchBody(ctx context.Context, folder string, uid uint32) ([]byte, error) {
	conn, err := c.connectIMAP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Logout() }()

	if _, serr := conn.Select(folder, true); serr != nil {
		return nil, imapErr(serr, folder)
	}
	var set imap.SeqSet
	set.AddNum(uid)
	channel := make(chan *imap.Message, 1)
	done := make(chan error, 1)
	go func() {
		done <- conn.UidFetch(&set, []imap.FetchItem{imap.FetchUid, wholeSection.FetchItem()}, channel)
	}()

	var body []byte
	for msg := range channel {
		if msg == nil || msg.Uid != uid {
			continue
		}
		section := msg.GetBody(&wholeSection)
		if section == nil {
			continue
		}
		// Bounded before reading: a letter above the cap must not be pulled whole
		// into memory to be refused afterwards.
		body, _ = io.ReadAll(io.LimitReader(section, c.cfg.MaxBodyBytes+1))
	}
	if err := <-done; err != nil {
		return nil, imapErr(err, folder)
	}
	if body == nil {
		return nil, fmt.Errorf("%w: the letter %d is no longer in %s", ErrMessageGone, uid, folder)
	}
	if int64(len(body)) > c.cfg.MaxBodyBytes {
		return nil, fmt.Errorf("%w: %d bytes in %s", ErrMessageTooLarge, len(body), folder)
	}
	return body, nil
}

// FetchBodies returns several letters over one connection, which is what opening a
// thread needs: a thread is a dozen letters, and a connection per letter is a dozen
// handshakes against a provider that counts them.
//
// A UID the mailbox no longer holds, and a letter above the byte cap, are simply
// absent from the result: the caller stores what it got and the thread says what is
// missing rather than the whole pass failing.
func (c *Client) FetchBodies(ctx context.Context, folder string, uids []uint32) (map[uint32][]byte, error) {
	bodies := make(map[uint32][]byte, len(uids))
	if len(uids) == 0 {
		return bodies, nil
	}
	conn, err := c.connectIMAP(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Logout() }()

	if _, serr := conn.Select(folder, true); serr != nil {
		return nil, imapErr(serr, folder)
	}
	var set imap.SeqSet
	set.AddNum(uids...)
	channel := make(chan *imap.Message, len(uids))
	done := make(chan error, 1)
	go func() {
		done <- conn.UidFetch(&set, []imap.FetchItem{imap.FetchUid, wholeSection.FetchItem()}, channel)
	}()

	for msg := range channel {
		if msg == nil || msg.Uid == 0 {
			continue
		}
		section := msg.GetBody(&wholeSection)
		if section == nil {
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(section, c.cfg.MaxBodyBytes+1))
		if int64(len(raw)) > c.cfg.MaxBodyBytes {
			continue
		}
		bodies[msg.Uid] = raw
	}
	if err := <-done; err != nil {
		return bodies, imapErr(err, folder)
	}
	return bodies, nil
}

// AppendSent stores a copy of a sent letter in the mailbox's Sent folder, so the
// mailbox shows what its owner wrote.
//
// It is best effort. A mailbox with no Sent folder, or one the credential may not
// write to, is not a failed send — the letter is already on its way — so those are
// swallowed and anything else is reported.
func (c *Client) AppendSent(ctx context.Context, msg OutboundMessage, raw []byte) error {
	folder := msg.SentFolder
	if folder == "" {
		folder = DefaultSentFolder
	}
	conn, err := c.connectIMAP(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Logout() }()

	if _, serr := conn.Select(folder, true); serr != nil {
		if errors.Is(imapErr(serr, folder), ErrFolderNotFound) {
			return nil
		}
		return serr
	}
	date := msg.Date
	if date.IsZero() {
		date = time.Now()
	}
	// \Seen, because a copy the mailbox owner wrote themselves is not unread mail.
	if err := conn.Append(folder, []string{imap.SeenFlag}, date, bytesLiteralOf(raw)); err != nil {
		if errors.Is(imapErr(err, folder), ErrFolderNotFound) {
			return nil
		}
		return imapErr(err, folder)
	}
	return nil
}

// bytesLiteral is the imap.Literal of a byte slice. The interface asks for a reader
// and a length, and the length has to be the whole letter: it is what the server is
// told to expect before the bytes arrive.
type bytesLiteral struct {
	reader *bytes.Reader
	size   int
}

func bytesLiteralOf(raw []byte) bytesLiteral {
	return bytesLiteral{reader: bytes.NewReader(raw), size: len(raw)}
}

func (l bytesLiteral) Read(p []byte) (int, error) { return l.reader.Read(p) }
func (l bytesLiteral) Len() int                   { return l.size }

// imapErr turns a library error into one of this package's sentinels. go-imap
// discards the response code — a status error is a bare error carrying the server's
// own text — so the classification reads the message.
//
// An error that matches nothing is reported as unavailable. That is the outcome the
// worker handles correctly for a protocol error this build has never seen: it backs
// off, and its failure counter freezes the mailbox. Guessing that a person's password
// is wrong would freeze it for the wrong reason and send them to change a credential
// that was fine.
func imapErr(err error, folder string) error {
	if err == nil {
		return nil
	}
	if classified(err) {
		return err
	}
	switch {
	case errors.Is(err, netguard.ErrBlocked):
		return fmt.Errorf("%w: %s is not reachable from this installation: %w", ErrUnavailable, folder, err)
	case errors.Is(err, client.ErrLoginDisabled):
		return fmt.Errorf("%w: %s has LOGIN switched off", ErrUnsupportedAuth, folder)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed):
		return fmt.Errorf("%w: the IMAP session ended: %w", ErrUnavailable, err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}

	text := strings.ToLower(err.Error())
	switch {
	case containsAny(text, mailboxLockedPhrases):
		return fmt.Errorf("%w: %w", ErrMailboxLocked, err)
	case containsAny(text, mailboxQuotaPhrases):
		return fmt.Errorf("%w: %w", ErrQuota, err)
	case containsAny(text, folderNotFoundPhrases):
		return fmt.Errorf("%w: %s: %w", ErrFolderNotFound, folder, err)
	case containsAny(text, authFailedPhrases):
		return fmt.Errorf("%w: %w", ErrAuth, err)
	case containsAny(text, protocolDisabledPhrases):
		return fmt.Errorf("%w: %s: %w", ErrUnsupportedAuth, folder, err)
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

// The phrases below are matched against the server's own text, lowercased. They are
// written out rather than kept in a table because the interesting part is which
// provider says what: "LOGIN failed" is Microsoft, "Invalid user name or password"
// is Yandex, "Message too large for the folder" is a gateway.
var (
	mailboxLockedPhrases = []string{
		"mailbox is locked", "locked by another", "temporary failure", "try again later",
		"connection limit", "too many connections", "server is busy", "insufficient system resources",
	}
	mailboxQuotaPhrases = []string{
		"quota", "insufficient storage", "mailbox is full", "storage limit",
	}
	folderNotFoundPhrases = []string{
		"no such mailbox", "does not exist", "nonexistent", "invalid mailbox", "unknown mailbox",
	}
	authFailedPhrases = []string{
		"authenticationfailed", "authentication failed", "invalid credentials", "login failed",
		"log-in failure", "logon failure", "invalid user", "invalid password", "password",
		"security exception", "invalid_grant", "token expired", "expired token",
		"access token", "access denied", "unauthorized", "account disabled",
	}
	protocolDisabledPhrases = []string{
		"authentication mechanism", "not enabled", "is disabled", "must be enabled",
		"unsupported authentication", "protocol is not",
	}
)

// containsAny reports whether text carries any of the phrases.
func containsAny(text string, phrases []string) bool {
	for _, phrase := range phrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}
