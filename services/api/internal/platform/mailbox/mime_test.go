package mailbox

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestBuildMessageRoundTrip is the whole MIME layer's contract in one test: the
// bytes BuildMessage writes are the bytes ParseMessage reads, so the letter a
// recipient gets and the letter a support team sees in the thread are the same one.
func TestBuildMessageRoundTrip(t *testing.T) {
	date := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	raw, err := BuildMessage(OutboundMessage{
		From:       "support@interstorm.example",
		FromName:   "Interstorm PRO Support",
		To:         []Address{{Name: "Иван Петров", Addr: "ivan@customer.example"}},
		Cc:         []Address{{Addr: "qa@customer.example"}},
		Subject:    "Отчёт по заявкам",
		Text:       "Здравствуйте,\nвот отчёт.",
		InReplyTo:  "<parent@customer.example>",
		References: []string{"<first@customer.example>", "<parent@customer.example>"},
		MessageID:  "<sent@interstorm.example>",
		Date:       date,
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}

	parsed, err := ParseMessage(raw, DefaultMaxBodyBytes, DefaultMaxAttachmentBytes)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if got, want := parsed.Subject, "Отчёт по заявкам"; got != want {
		t.Errorf("subject = %q, want %q", got, want)
	}
	if got, want := parsed.MessageID, "sent@interstorm.example"; got != want {
		t.Errorf("message id = %q, want %q", got, want)
	}
	if got, want := parsed.FromAddress, "support@interstorm.example"; got != want {
		t.Errorf("from = %q, want %q", got, want)
	}
	if got, want := parsed.FromName, "Interstorm PRO Support"; got != want {
		t.Errorf("from name = %q, want %q", got, want)
	}
	if len(parsed.To) != 1 || parsed.To[0].Addr != "ivan@customer.example" {
		t.Errorf("to = %+v", parsed.To)
	}
	if len(parsed.Cc) != 1 || parsed.Cc[0].Addr != "qa@customer.example" {
		t.Errorf("cc = %+v", parsed.Cc)
	}
	if got, want := parsed.InReplyTo, "parent@customer.example"; got != want {
		t.Errorf("in-reply-to = %q, want %q", got, want)
	}
	if len(parsed.References) != 2 || parsed.References[0] != "first@customer.example" {
		t.Errorf("references = %+v", parsed.References)
	}
	if !parsed.SentAt.Equal(date) {
		t.Errorf("sent at = %s, want %s", parsed.SentAt, date)
	}
	if !parsed.HasDate {
		t.Error("HasDate = false, want true")
	}
	if got, want := parsed.Text, "Здравствуйте,\nвот отчёт."; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	if parsed.HTML != "" {
		t.Errorf("html = %q, want empty", parsed.HTML)
	}
	if parsed.HasAttachments {
		t.Error("HasAttachments = true for a letter with no file")
	}
}

// TestBuildMessageHeaderOrder pins the order the fields come out in. The header
// writer emits its fields back to front, so outboundHeader adds them in reverse and
// the two have to agree — a change to either alone produces a letter whose fields
// arrive in an order nothing has checked.
//
// The two encoding fields come first because the library appends them after the
// header was assembled. RFC 5322 gives field order no meaning, so this is pinned
// rather than fixed: it is the shape the writer produces and the shape every letter
// this build sends has.
func TestBuildMessageHeaderOrder(t *testing.T) {
	raw, err := BuildMessage(OutboundMessage{
		From:      "support@interstorm.example",
		To:        []Address{{Addr: "ivan@customer.example"}},
		Subject:   "Заявка",
		Text:      "тело",
		MessageID: "<sent@interstorm.example>",
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	head, _, found := strings.Cut(string(raw), "\r\n\r\n")
	if !found {
		t.Fatalf("the letter has no header block:\n%s", raw)
	}
	var fields []string
	for _, line := range strings.Split(head, "\r\n") {
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		name, _, _ := strings.Cut(line, ":")
		fields = append(fields, name)
	}
	want := []string{
		"Content-Transfer-Encoding", "Content-Type", "Message-Id",
		"From", "To", "Subject", "Date", "Mime-Version",
	}
	if strings.Join(fields, ",") != strings.Join(want, ",") {
		t.Errorf("header order = %v, want %v", fields, want)
	}
}

// TestBuildMessageAlternative checks a letter that carries both formats: a client
// that renders HTML shows it, and one that does not still gets readable text.
func TestBuildMessageAlternative(t *testing.T) {
	raw, err := BuildMessage(OutboundMessage{
		From:    "support@interstorm.example",
		To:      []Address{{Addr: "ivan@customer.example"}},
		Subject: "Заявка",
		Text:    "plain text",
		HTML:    "<p>html body</p>",
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	if !strings.Contains(string(raw), "multipart/alternative") {
		t.Fatalf("the letter is not multipart/alternative:\n%s", raw)
	}
	parsed, err := ParseMessage(raw, DefaultMaxBodyBytes, DefaultMaxAttachmentBytes)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if got, want := parsed.Text, "plain text"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	if got, want := parsed.HTML, "<p>html body</p>"; got != want {
		t.Errorf("html = %q, want %q", got, want)
	}
}

// TestBuildMessageWithAttachment checks a file survives the round trip by name and
// by bytes, and that its part index is stable — the index is what makes a
// re-synced letter idempotent against the unique index on (message_id, part_name).
func TestBuildMessageWithAttachment(t *testing.T) {
	file := []byte("PDF-1.4 binary\x00\x01\x02payload")
	raw, err := BuildMessage(OutboundMessage{
		From:    "support@interstorm.example",
		To:      []Address{{Addr: "ivan@customer.example"}},
		Subject: "Отчёт",
		Text:    "вложение",
		Attachments: []Attachment{{
			FileName:    "report.pdf",
			ContentType: "application/pdf",
			Content:     file,
		}},
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	if !strings.Contains(string(raw), "multipart/mixed") {
		t.Fatalf("the letter is not multipart/mixed:\n%s", raw)
	}
	parsed, err := ParseMessage(raw, DefaultMaxBodyBytes, DefaultMaxAttachmentBytes)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if !parsed.HasAttachments {
		t.Error("HasAttachments = false for a letter with a file")
	}
	if len(parsed.Attachments) != 1 {
		t.Fatalf("attachments = %+v, want one", parsed.Attachments)
	}
	att := parsed.Attachments[0]
	if att.FileName != "report.pdf" {
		t.Errorf("file name = %q", att.FileName)
	}
	if att.ContentType != "application/pdf" {
		t.Errorf("content type = %q", att.ContentType)
	}
	if att.PartName != "1" {
		t.Errorf("part name = %q, want 1", att.PartName)
	}
	if string(att.Content) != string(file) {
		t.Errorf("content = %q, want %q", att.Content, file)
	}
	if att.Size != int64(len(file)) {
		t.Errorf("size = %d, want %d", att.Size, len(file))
	}
	if got, want := parsed.Text, "вложение"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

// TestParseMessageKeepsHeadersWhenTooLarge is the case the service relies on: a
// letter above the cap still says that it arrived, with its subject and sender,
// rather than disappearing from the mailbox.
func TestParseMessageKeepsHeadersWhenTooLarge(t *testing.T) {
	raw, err := BuildMessage(OutboundMessage{
		From:    "support@interstorm.example",
		To:      []Address{{Addr: "ivan@customer.example"}},
		Subject: "Большое письмо",
		Text:    strings.Repeat("a", 4096),
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	parsed, err := ParseMessage(raw, 512, DefaultMaxAttachmentBytes)
	if !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("err = %v, want ErrMessageTooLarge", err)
	}
	if got, want := parsed.Subject, "Большое письмо"; got != want {
		t.Errorf("subject = %q, want %q", got, want)
	}
	if parsed.Text != "" || parsed.HTML != "" {
		t.Errorf("a too large letter kept its body: text=%d html=%d", len(parsed.Text), len(parsed.HTML))
	}
}

// TestParseMessageKeepsOversizedAttachmentName is the other half of the cap: the
// bytes of a 40 MB file are not worth fetching, but "this letter carries a 40 MB
// file" is the fact a support team acts on.
func TestParseMessageKeepsOversizedAttachmentName(t *testing.T) {
	raw, err := BuildMessage(OutboundMessage{
		From:    "support@interstorm.example",
		To:      []Address{{Addr: "ivan@customer.example"}},
		Subject: "Большой файл",
		Text:    "вложение",
		Attachments: []Attachment{{
			FileName:    "dump.bin",
			ContentType: "application/octet-stream",
			Content:     make([]byte, 4096),
		}},
	})
	if err != nil {
		t.Fatalf("BuildMessage: %v", err)
	}
	parsed, err := ParseMessage(raw, DefaultMaxBodyBytes, 1024)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if len(parsed.Attachments) != 1 {
		t.Fatalf("attachments = %+v, want one", parsed.Attachments)
	}
	att := parsed.Attachments[0]
	if att.FileName != "dump.bin" {
		t.Errorf("file name = %q", att.FileName)
	}
	if att.Content != nil {
		t.Errorf("an oversized attachment kept its bytes")
	}
	if att.Size < 4096 {
		t.Errorf("size = %d, want at least 4096", att.Size)
	}
}

// TestParseHeaderBlock is the shape a sync pass fetches: a header block and nothing
// else, with no blank line and no body after it.
func TestParseHeaderBlock(t *testing.T) {
	raw := []byte("Subject: Заявка\r\nFrom: ivan@customer.example\r\n" +
		"To: support@interstorm.example\r\nDate: Wed, 04 Mar 2026 05:06:07 +0000\r\n" +
		"Message-Id: <abc@customer.example>\r\nAuto-Submitted: auto-replied\r\n" +
		"Content-Type: multipart/mixed; boundary=\"x\"\r\n")
	summary, err := ParseHeaderBlock(raw)
	if err != nil {
		t.Fatalf("ParseHeaderBlock: %v", err)
	}
	if got, want := summary.Subject, "Заявка"; got != want {
		t.Errorf("subject = %q, want %q", got, want)
	}
	if got, want := summary.FromAddress, "ivan@customer.example"; got != want {
		t.Errorf("from = %q, want %q", got, want)
	}
	if got, want := summary.MessageID, "abc@customer.example"; got != want {
		t.Errorf("message id = %q, want %q", got, want)
	}
	if !summary.HasDate {
		t.Error("HasDate = false")
	}
	if !summary.AutoSender {
		t.Error("AutoSender = false for a letter that says Auto-Submitted: auto-replied")
	}
	if !summary.HasAttachments {
		t.Error("HasAttachments = false for a multipart/mixed letter")
	}
}

// TestParseMessageReadsLegacyCharset is why the charset package is imported: a
// windows-1251 letter from a corporate mailbox is the normal case in this product,
// and an unreadable body is what a support team notices last and blames on sync.
func TestParseMessageReadsLegacyCharset(t *testing.T) {
	// "привет" in windows-1251.
	raw := append(
		[]byte("From: ivan@customer.example\r\nSubject: t\r\n"+
			"Content-Type: text/plain; charset=windows-1251\r\n\r\n"),
		0xef, 0xf0, 0xe8, 0xe2, 0xe5, 0xf2,
	)
	parsed, err := ParseMessage(raw, DefaultMaxBodyBytes, DefaultMaxAttachmentBytes)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if got, want := parsed.Text, "привет"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
}

// TestParseMessageReadsEncodedWordSubject covers the other way a Cyrillic subject
// arrives: base64 encoded-words rather than a charset. The bytes are windows-1251
// "привет", because the whole point is that the label and the bytes agree — a
// subject labelled one charset and written in another is unreadable either way.
func TestParseMessageReadsEncodedWordSubject(t *testing.T) {
	cyrillic := []byte{0xef, 0xf0, 0xe8, 0xe2, 0xe5, 0xf2}
	encoded := base64.StdEncoding.EncodeToString(cyrillic)
	raw := []byte("From: ivan@customer.example\r\nSubject: =?windows-1251?B?" +
		encoded + "?=\r\nContent-Type: text/plain; charset=utf-8\r\n\r\ntext\r\n")
	parsed, err := ParseMessage(raw, DefaultMaxBodyBytes, DefaultMaxAttachmentBytes)
	if err != nil {
		t.Fatalf("ParseMessage: %v", err)
	}
	if got, want := parsed.Subject, "привет"; got != want {
		t.Errorf("subject = %q, want %q", got, want)
	}
}

// TestNormalizeSubject is the fallback thread key. A marker has to be stripped and
// a word that merely looks like one has to survive, because a subject cut to its
// tail groups every unrelated letter that begins with the same two letters.
func TestNormalizeSubject(t *testing.T) {
	cases := map[string]string{
		"Re: Заявка":             "заявка",
		"RE: FW: Отчёт":          "отчёт",
		"ОТВЕТ: Заявка":          "заявка",
		"Переслано:  Отчёт  a":   "отчёт a",
		"React":                  "react",
		"Re":                     "re",
		"Re:":                    "",
		"  aw:  заявка  ":        "заявка",
		"Reserve the slot":       "reserve the slot",
		"Fwd: fwd: fwded: отчёт": "отчёт",
	}
	for subject, want := range cases {
		if got := NormalizeSubject(subject); got != want {
			t.Errorf("NormalizeSubject(%q) = %q, want %q", subject, got, want)
		}
	}
}

// TestIsAutoSender is the rule the reopen decision rests on. Without it an
// automatic reply to an automatic reply reopens a resolved thread forever.
//
// Each case is a whole header block rather than one appended field, because a block
// with two From fields reads the first one and would hide the sender the case is
// about.
func TestIsAutoSender(t *testing.T) {
	automatic := []string{
		"Subject: t\r\nFrom: someone@else.example\r\nAuto-Submitted: auto-replied\r\n",
		"Subject: t\r\nFrom: someone@else.example\r\nAuto-Submitted: auto-generated\r\n",
		"Subject: t\r\nFrom: someone@else.example\r\nPrecedence: bulk\r\n",
		"Subject: t\r\nFrom: someone@else.example\r\nPrecedence: LIST\r\n",
		"Subject: t\r\nFrom: someone@else.example\r\nList-Id: releases.interstorm.example\r\n",
		"Subject: t\r\nFrom: no-reply@interstorm.example\r\n",
		"Subject: t\r\nFrom: Mailer-Daemon@interstorm.example\r\n",
		"Subject: t\r\nFrom: postmaster@customer.example\r\n",
	}
	for _, raw := range automatic {
		summary, err := ParseHeaderBlock([]byte(raw))
		if err != nil {
			t.Fatalf("ParseHeaderBlock(%q): %v", raw, err)
		}
		if !summary.AutoSender {
			t.Errorf("AutoSender = false for %q", raw)
		}
	}

	notAutomatic := []string{
		"Subject: t\r\nFrom: ivan@customer.example\r\n",
		"Subject: t\r\nFrom: ivan@customer.example\r\nAuto-Submitted: no\r\n",
		"Subject: t\r\nFrom: ivan@customer.example\r\nPrecedence: normal\r\n",
		"Subject: t\r\nFrom: reactor@customer.example\r\n",
		"Subject: t\r\nFrom: postmaster.interstorm@example\r\n",
	}
	for _, raw := range notAutomatic {
		summary, err := ParseHeaderBlock([]byte(raw))
		if err != nil {
			t.Fatalf("ParseHeaderBlock(%q): %v", raw, err)
		}
		if summary.AutoSender {
			t.Errorf("AutoSender = true for %q", raw)
		}
	}
}

// TestBuildMessageRejectsUnsendable covers the shape check that runs before a
// letter is put on the wire: a missing domain is the one mistake that produces a
// letter no server will relay.
func TestBuildMessageRejectsUnsendable(t *testing.T) {
	cases := []struct {
		name string
		msg  OutboundMessage
	}{
		{"no sender", OutboundMessage{To: []Address{{Addr: "a@b.c"}}, Text: "t"}},
		{"sender without a domain", OutboundMessage{From: "support", To: []Address{{Addr: "a@b.c"}}, Text: "t"}},
		{"no recipient", OutboundMessage{From: "support@interstorm.example", Text: "t"}},
		{"recipient without a domain", OutboundMessage{From: "support@interstorm.example", To: []Address{{Addr: "ivan"}}, Text: "t"}},
		{"empty letter", OutboundMessage{From: "support@interstorm.example", To: []Address{{Addr: "a@b.c"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildMessage(tc.msg); !errors.Is(err, ErrInvalidAddress) {
				t.Errorf("err = %v, want ErrInvalidAddress", err)
			}
		})
	}
}
