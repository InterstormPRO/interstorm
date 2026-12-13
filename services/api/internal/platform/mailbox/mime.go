package mailbox

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"

	// Decodes the charsets a corporate mailbox actually contains. Without it a
	// windows-1251 or koi8-r letter is stored as bytes no client can render, and
	// "the body is unreadable" is what a support team notices last and blames on
	// the sync.
	_ "github.com/emersion/go-message/charset"
)

// headerFields are the header fields a sync pass fetches. The IMAP envelope would
// be cheaper to request, but it does not carry References — the strong key a
// thread is grouped by in every other client that reads the mailbox — nor
// Auto-Submitted or Precedence, which the auto-sender rule reads. Return-Path is
// deliberately absent: IMAP does not deliver it in a header block, so treating its
// absence as a signal would mark every letter automatic and silence the mailbox.
var headerFields = []string{
	"Subject",
	"From",
	"To",
	"Cc",
	"Date",
	"Message-Id",
	"In-Reply-To",
	"References",
	"Auto-Submitted",
	"Precedence",
	"List-Id",
	"Content-Type",
	"Content-Disposition",
}

// HeaderSummary is what a letter's headers say about it, without its body. This is
// what a sync pass stores: headers are always kept, bodies are not.
type HeaderSummary struct {
	Subject     string
	MessageID   string
	FromAddress string
	FromName    string
	To          []Address
	Cc          []Address
	// SentAt is the letter's own date, or the server's internal date when the
	// letter carries no parsable one. HasDate says which of the two it is.
	SentAt  time.Time
	HasDate bool
	// HasAttachments is a hint from the top-level headers, not a promise: a
	// multipart/mixed letter carries a file, and multipart/related does not (it is
	// a letter with inline images). The body is what settles it.
	HasAttachments bool
	AutoSender     bool
	InReplyTo      string
	References     []string
}

// ParseHeaderBlock reads the bytes an IMAP BODY.PEEK[HEADER.FIELDS (...)] fetch
// returns. Such a block ends at the last header: no blank line, no body.
//
// It is deliberately lenient. A letter whose From cannot be parsed is still a
// letter worth storing, so a field that fails to parse is dropped and the rest is
// kept; only a block with no readable field at all is an error. A sync pass that
// refused a malformed letter would stop the whole mailbox on one bad message.
func ParseHeaderBlock(raw []byte) (HeaderSummary, error) {
	header, err := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	if err != nil && header.Len() == 0 {
		return HeaderSummary{}, fmt.Errorf("mailbox: the header block could not be read: %w", err)
	}
	return summarize(mail.Header{Header: message.Header{Header: header}}), nil
}

// summarize reads one mail header into a summary. Every field that fails to parse
// is left empty rather than reported: the caller has the raw bytes and would store
// the letter either way.
func summarize(h mail.Header) HeaderSummary {
	out := HeaderSummary{}
	// Subject() decodes MIME encoded-words and hands back the raw value on error,
	// which is what a letter with an unreadable subject still needs.
	out.Subject, _ = h.Subject()
	out.MessageID, _ = h.MessageID()
	if date, derr := h.Date(); derr == nil && !date.IsZero() {
		out.SentAt = date
		out.HasDate = true
	}
	if from, ferr := h.AddressList("From"); ferr == nil && len(from) > 0 {
		out.FromName = from[0].Name
		out.FromAddress = from[0].Address
	} else {
		out.FromAddress, out.FromName = firstAddress(h.Get("From"))
	}
	out.To = addressList(h, "To")
	out.Cc = addressList(h, "Cc")
	if ids, _ := h.MsgIDList("In-Reply-To"); len(ids) > 0 {
		out.InReplyTo = ids[0]
	}
	out.References, _ = h.MsgIDList("References")
	out.HasAttachments = suggestsAttachment(h)
	out.AutoSender = isAutoSender(h)
	return out
}

// addressList reads one address header, keeping whatever parsed. ParseAddressList
// returns the addresses it managed to read alongside the error, which is the
// useful half of a half-broken To:.
func addressList(h mail.Header, key string) []Address {
	addrs, _ := h.AddressList(key)
	out := make([]Address, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, Address{Name: addr.Name, Addr: addr.Address})
	}
	return out
}

// firstAddress pulls an address out of a header the parser refused. It reads the
// angle-bracketed part, which is what every client writes even when the display
// name next to it is malformed.
func firstAddress(raw string) (addr, name string) {
	raw = strings.TrimSpace(raw)
	open := strings.LastIndexByte(raw, '<')
	if open < 0 {
		return strings.Trim(raw, "\""), ""
	}
	close := strings.IndexByte(raw[open:], '>')
	if close < 0 {
		return strings.Trim(raw[open+1:], "\""), ""
	}
	addr = strings.TrimSpace(raw[open+1 : open+close])
	name = strings.TrimSpace(raw[:open])
	name = strings.Trim(name, "\"'")
	return addr, name
}

// suggestsAttachment reports whether the top-level headers say a letter carries a
// file. See HeaderSummary.HasAttachments for how far this hint can be trusted.
func suggestsAttachment(h mail.Header) bool {
	if disp, _, err := h.ContentDisposition(); err == nil && strings.EqualFold(disp, "attachment") {
		return true
	}
	if t, _, err := h.ContentType(); err == nil && strings.EqualFold(t, "multipart/mixed") {
		return true
	}
	return false
}

// subjectPrefixes are the reply and forward markers stripped when letters are
// grouped. The set stays small and language-mixed — the three providers this
// product serves produce Re:, Fwd:, Odp: and their Russian equivalents — because a
// word that merely looks like a marker has to survive: "React" is not "re" plus
// "act", and a subject stripped to its tail groups every unrelated letter that
// begins with the same two letters.
var subjectPrefixes = map[string]struct{}{
	"re": {}, "rev": {}, "fw": {}, "fwd": {}, "fwded": {},
	"aw": {}, "sv": {}, "odp": {}, "vg": {}, "tr": {}, "ris": {},
	"ответ": {}, "переслано": {}, "переслать": {},
}

// NormalizeSubject is the key a letter is grouped by when it carries no
// References: markers stripped, whitespace and case folded. Two letters that differ
// only in "Re:" or in capitalisation are the same request, and grouping them is
// what makes a thread readable instead of a list of near-identical rows.
func NormalizeSubject(subject string) string {
	s := strings.TrimSpace(subject)
	for {
		end := 0
		for end < len(s) {
			r, size := utf8.DecodeRuneInString(s[end:])
			if !unicode.IsLetter(r) && r != '-' {
				break
			}
			end += size
		}
		if end == 0 {
			break
		}
		rest := s[end:]
		// A marker has to be followed by a colon or whitespace. Without that
		// condition the whole subject "Re" would be stripped to nothing.
		if rest == "" || (rest[0] != ':' && rest[0] != ' ' && rest[0] != '\t') {
			break
		}
		token := strings.ToLower(s[:end])
		if _, ok := subjectPrefixes[token]; !ok {
			break
		}
		// The colon belongs to the marker. Leaving it behind makes ": заявка" the
		// key, and a letter that carries the marker would then group apart from one
		// that does not — which is exactly the case grouping exists for.
		if rest[0] == ':' {
			rest = rest[1:]
		}
		s = strings.TrimSpace(rest)
	}
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// ParsedMessage is one letter with its body.
type ParsedMessage struct {
	HeaderSummary
	Text        string
	HTML        string
	Attachments []Attachment
}

// ParseMessage reads a letter's bytes into its parts. raw is a complete RFC 5322
// message — what an IMAP BODY.PEEK[] fetch returns.
//
// A letter whose body cannot be parsed is still returned with its headers: the
// alternative is losing the letter entirely, and a support team needs to see that
// something arrived even when the MIME is malformed. maxBodyBytes caps the letter's
// text; a letter above it comes back as ErrMessageTooLarge so the caller stores it
// without a body rather than retrying a letter that would be too large again.
// maxAttachmentBytes caps one file; an attachment above it is kept by name and
// size with no bytes, because the letter still says it has one. Zero means
// DefaultMaxAttachmentBytes.
//
// A letter above maxBodyBytes comes back with its headers and no body alongside the
// error, so the caller can store the fact that it arrived without storing its text.
func ParseMessage(raw []byte, maxBodyBytes, maxAttachmentBytes int64) (ParsedMessage, error) {
	if maxAttachmentBytes <= 0 {
		maxAttachmentBytes = DefaultMaxAttachmentBytes
	}
	reader, err := mail.CreateReader(bytes.NewReader(raw))
	if reader == nil {
		summary, herr := ParseHeaderBlock(raw)
		if herr != nil {
			return ParsedMessage{}, fmt.Errorf("mailbox: the message could not be read: %w", err)
		}
		return ParsedMessage{HeaderSummary: summary}, nil
	}
	defer func() { _ = reader.Close() }()

	out := ParsedMessage{HeaderSummary: summarize(reader.Header)}
	var bodyBytes int64
	for {
		part, perr := reader.NextPart()
		if perr != nil {
			// io.EOF ends the walk; anything else is one part this build cannot
			// read, and the parts before it are already in hand.
			break
		}
		if attachment, ok := part.Header.(*mail.AttachmentHeader); ok {
			out.Attachments = append(out.Attachments,
				readAttachment(attachment, part.Body, maxAttachmentBytes, len(out.Attachments)+1))
			continue
		}
		inline, _ := part.Header.(*mail.InlineHeader)
		contentType := "application/octet-stream"
		if inline != nil {
			if t, _, terr := inline.ContentType(); terr == nil && t != "" {
				contentType = t
			}
		}
		body, size, truncated := readPart(part.Body, maxBodyBytes)
		bodyBytes += size
		if truncated || bodyBytes > maxBodyBytes {
			// The headers stay: "this letter arrived and is too large to read" is
			// the fact a support team acts on, and the alternative is a letter that
			// vanishes from the mailbox entirely.
			out.Text = ""
			out.HTML = ""
			out.Attachments = nil
			return out, fmt.Errorf("%w: %d bytes", ErrMessageTooLarge, bodyBytes)
		}
		switch {
		case strings.HasPrefix(strings.ToLower(contentType), "text/html"):
			out.HTML = textBody(body)
		case strings.HasPrefix(strings.ToLower(contentType), "text/"):
			out.Text = textBody(body)
		}
	}
	return out, nil
}

// textBody puts a text part's bytes into the letter's text or HTML field, folding
// line endings to LF on the way in.
//
// RFC 5322 ends every body line with CRLF and every writer this build uses produces
// them, so a letter stored with its carriage returns keeps them in the database, in
// every diff between two stored bodies and in every search — and no client shows
// them, which is why nobody notices until the body is compared. Attachments are
// never folded: a binary file's bytes are its content.
func textBody(body []byte) string {
	return strings.ReplaceAll(string(body), "\r\n", "\n")
}

// readAttachment reads one attachment part, bounding its bytes. The part is drained
// to the end even when it is cut: the reader's stream position has to stay aligned
// with the next part, and a truncated letter is still a letter.
func readAttachment(header *mail.AttachmentHeader, body io.Reader, maxAttachmentBytes int64, index int) Attachment {
	name, _ := header.Filename()
	contentType := "application/octet-stream"
	if t, _, terr := header.ContentType(); terr == nil && t != "" {
		contentType = t
	}
	content, size, truncated := readPart(body, maxAttachmentBytes)
	att := Attachment{
		FileName:    name,
		ContentType: contentType,
		Size:        size,
		// The position in the letter, which is what makes a re-synced letter
		// idempotent: the same bytes in the same order produce the same key, and
		// the unique index on (message_id, part_name) then collapses the row
		// instead of duplicating it.
		PartName: strconv.Itoa(index),
	}
	if !truncated {
		att.Content = content
	}
	return att
}

// readPart reads up to cap bytes and reports the part's true size.
func readPart(r io.Reader, cap int64) (body []byte, size int64, truncated bool) {
	body, _ = io.ReadAll(io.LimitReader(r, cap))
	size = int64(len(body))
	if int64(len(body)) >= cap {
		rest, _ := io.Copy(io.Discard, r)
		size += rest
		truncated = rest > 0
	}
	return body, size, truncated
}

// BuildMessage assembles the bytes of one letter. The same bytes are what SMTP
// sends and what is appended to the Sent folder, so the letter the recipient gets
// and the copy the mailbox keeps are the same one — including its Message-Id, which
// is what a later reply puts in In-Reply-To.
func BuildMessage(msg OutboundMessage) ([]byte, error) {
	if err := validateOutbound(msg); err != nil {
		return nil, err
	}
	header, err := outboundHeader(msg)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	switch {
	case len(msg.Attachments) > 0:
		err = writeWithAttachments(&buf, header, msg)
	case msg.Text != "" && msg.HTML != "":
		err = writeAlternative(&buf, header, msg)
	default:
		err = writeSingle(&buf, header, msg)
	}
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// validateOutbound rejects a letter that cannot be sent. The shape check is
// deliberately shallow — the service validates addresses against the RFC before it
// gets here — because a missing domain is the one mistake that produces a letter no
// server will relay.
func validateOutbound(msg OutboundMessage) error {
	if msg.From == "" {
		return fmt.Errorf("%w: the mailbox address is empty", ErrInvalidAddress)
	}
	if !strings.Contains(msg.From, "@") {
		return fmt.Errorf("%w: %q is not an address", ErrInvalidAddress, msg.From)
	}
	if len(msg.To) == 0 {
		return fmt.Errorf("%w: the letter has no recipient", ErrInvalidAddress)
	}
	for _, addr := range msg.To {
		if addr.Addr == "" || !strings.Contains(addr.Addr, "@") {
			return fmt.Errorf("%w: %q is not an address", ErrInvalidAddress, addr.Addr)
		}
	}
	if msg.Text == "" && msg.HTML == "" && len(msg.Attachments) == 0 {
		return fmt.Errorf("%w: the letter is empty", ErrInvalidAddress)
	}
	return nil
}

// outboundHeader builds the letter's header. Fields are added in the reverse of
// the order they should appear in: the header writer emits its fields back to
// front, which is how a parsed header round-trips byte for byte. Reading this list
// top to bottom is therefore wrong on purpose.
func outboundHeader(msg OutboundMessage) (mail.Header, error) {
	header := mail.Header{}
	header.SetText("MIME-Version", "1.0")
	if len(msg.References) > 0 {
		header.SetMsgIDList("References", trimMsgIDs(msg.References))
	}
	if msg.InReplyTo != "" {
		header.SetMsgIDList("In-Reply-To", []string{trimMsgID(msg.InReplyTo)})
	}
	date := msg.Date
	if date.IsZero() {
		date = time.Now()
	}
	header.SetDate(date)
	header.SetSubject(msg.Subject)
	if len(msg.Cc) > 0 {
		header.SetAddressList("Cc", mailAddresses(msg.Cc))
	}
	header.SetAddressList("To", mailAddresses(msg.To))
	if msg.FromName != "" {
		header.SetAddressList("From", []*mail.Address{{Name: msg.FromName, Address: msg.From}})
	} else {
		header.SetAddressList("From", []*mail.Address{{Address: msg.From}})
	}
	if msg.MessageID != "" {
		header.SetMessageID(trimMsgID(msg.MessageID))
	} else if err := header.GenerateMessageIDWithHostname(messageIDHost(msg.From)); err != nil {
		return mail.Header{}, fmt.Errorf("mailbox: the message id could not be generated: %w", err)
	}
	return header, nil
}

// trimMsgID strips the angle brackets a message identifier is written with inside a
// letter. This package stores them bare — that is what a parsed header hands back —
// and the library's setter adds the brackets itself, so an identifier that arrives
// already bracketed, which is what a caller that copied it out of another letter's
// headers has, would otherwise be written as a doubled pair no client can read back.
func trimMsgID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "<")
	id = strings.TrimSuffix(id, ">")
	return strings.TrimSpace(id)
}

func trimMsgIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if trimmed := trimMsgID(id); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// messageIDHost is the domain a generated Message-Id names. An identifier that
// names another host is what spam filters and threading clients both notice, so the
// mailbox's own domain is used rather than the machine's hostname.
func messageIDHost(from string) string {
	if _, domain, found := strings.Cut(from, "@"); found && domain != "" {
		return domain
	}
	return "interstorm.local"
}

func mailAddresses(addrs []Address) []*mail.Address {
	out := make([]*mail.Address, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, &mail.Address{Name: addr.Name, Address: addr.Addr})
	}
	return out
}

// writeSingle writes a letter with no attachment as one part. The content type goes
// on the message header because that is the only header a single-part letter has.
func writeSingle(w io.Writer, header mail.Header, msg OutboundMessage) error {
	body := msg.Text
	contentType := "text/plain"
	if body == "" {
		body = msg.HTML
		contentType = "text/html"
	}
	header.SetContentType(contentType, map[string]string{"charset": "utf-8"})
	part, err := mail.CreateSingleInlineWriter(w, header)
	if err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	if _, err := part.Write([]byte(body)); err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	if err := part.Close(); err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	return nil
}

// writeAlternative writes a letter that has both formats as multipart/alternative,
// so a client picks the one it renders instead of showing the raw HTML.
func writeAlternative(w io.Writer, header mail.Header, msg OutboundMessage) error {
	writer, err := mail.CreateInlineWriter(w, header)
	if err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	for _, part := range []struct {
		contentType string
		body        string
	}{
		{"text/plain", msg.Text},
		{"text/html", msg.HTML},
	} {
		if err := writeInlinePart(writer.CreatePart, part.contentType, part.body); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	return nil
}

// writeWithAttachments writes a letter that carries files as multipart/mixed: one
// text part — or an alternative when both formats were given — then the files.
func writeWithAttachments(w io.Writer, header mail.Header, msg OutboundMessage) error {
	writer, err := mail.CreateWriter(w, header)
	if err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	if msg.Text != "" && msg.HTML != "" {
		alternative, aerr := writer.CreateInline()
		if aerr != nil {
			return fmt.Errorf("mailbox: the letter could not be written: %w", aerr)
		}
		if err := writeInlinePart(alternative.CreatePart, "text/plain", msg.Text); err != nil {
			return err
		}
		if err := writeInlinePart(alternative.CreatePart, "text/html", msg.HTML); err != nil {
			return err
		}
		if err := alternative.Close(); err != nil {
			return fmt.Errorf("mailbox: the letter could not be written: %w", err)
		}
	} else {
		contentType := "text/plain"
		body := msg.Text
		if body == "" {
			body = msg.HTML
			contentType = "text/html"
		}
		if err := writeInlinePart(writer.CreateSingleInline, contentType, body); err != nil {
			return err
		}
	}
	for _, att := range msg.Attachments {
		if err := writeAttachment(writer, att); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	return nil
}

func writeInlinePart(create func(mail.InlineHeader) (io.WriteCloser, error), contentType, body string) error {
	h := mail.InlineHeader{}
	h.SetContentType(contentType, map[string]string{"charset": "utf-8"})
	part, err := create(h)
	if err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	if _, err := part.Write([]byte(body)); err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	if err := part.Close(); err != nil {
		return fmt.Errorf("mailbox: the letter could not be written: %w", err)
	}
	return nil
}

// writeAttachment writes one file. Its transfer encoding is left to the writer,
// which declares base64 and encodes the bytes: a binary file sent as 8bit is
// mangled by the first hop that touches it.
func writeAttachment(writer *mail.Writer, att Attachment) error {
	contentType := att.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	h := mail.AttachmentHeader{}
	h.SetContentType(contentType, nil)
	if att.FileName != "" {
		h.SetFilename(att.FileName)
	}
	part, err := writer.CreateAttachment(h)
	if err != nil {
		return fmt.Errorf("mailbox: the attachment %q could not be written: %w", att.FileName, err)
	}
	if _, err := part.Write(att.Content); err != nil {
		return fmt.Errorf("mailbox: the attachment %q could not be written: %w", att.FileName, err)
	}
	if err := part.Close(); err != nil {
		return fmt.Errorf("mailbox: the attachment %q could not be written: %w", att.FileName, err)
	}
	return nil
}
