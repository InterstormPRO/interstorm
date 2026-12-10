package mailbox

import (
	"strings"

	"github.com/emersion/go-message/mail"
)

// autoSenderLocalParts are the sender names that belong to a machine by
// construction. A letter from one of them is never a customer waiting for an
// answer, whatever else its headers say.
var autoSenderLocalParts = map[string]struct{}{
	"postmaster":    {},
	"mailer-daemon": {},
	"maildaemon":    {},
	"no-reply":      {},
	"noreply":       {},
	"do-not-reply":  {},
	"donotreply":    {},
	"daemon":        {},
	"abuse":         {},
	"majordomo":     {},
	"listserv":      {},
}

// isAutoSender reports whether a letter was produced by a machine rather than a
// person.
//
// This is the rule the reopen decision rests on. New mail reopens a resolved
// thread, and without this classifier an automatic reply to an automatic reply
// reopens the thread forever: a bounce, a vacation auto-responder and a mailing
// list digest each answer the previous one, and the thread never closes.
//
// Three signals, any one of which is enough:
//
//   - Auto-Submitted present and not "no". This is the field written specifically
//     to say a letter is automatic (RFC 3834), and "no" is the only value that
//     means a person wrote it.
//   - Precedence bulk, list or junk, or a List-Id: the letter came from a list or
//     a bulk sender, not from a person replying.
//   - a sender whose local part is a daemon's name. Return-Path would be the
//     obvious signal here and it is deliberately not used: IMAP does not deliver
//     it in a header block, so every letter would look like it had an empty one
//     and the whole mailbox would read as automatic.
func isAutoSender(h mail.Header) bool {
	if v := strings.TrimSpace(h.Get("Auto-Submitted")); v != "" && !strings.EqualFold(v, "no") {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("Precedence"))) {
	case "bulk", "list", "junk":
		return true
	}
	if strings.TrimSpace(h.Get("List-Id")) != "" {
		return true
	}
	addr, _ := firstAddress(h.Get("From"))
	return isAutoSenderAddress(addr)
}

// isAutoSenderAddress reports whether an address belongs to a machine. The local
// part is compared case-insensitively, because the same daemon writes itself in
// whichever case its template happens to use.
func isAutoSenderAddress(addr string) bool {
	if at := strings.LastIndexByte(addr, '@'); at >= 0 {
		addr = addr[:at]
	}
	local := strings.ToLower(strings.TrimSpace(addr))
	// A tag on a daemon's own address does not make it a person: "no-reply+bounce@" is
	// how Yandex and Mail.ru write a delivery-status notice, and reading that as a
	// customer would reopen the request the notice was about.
	if plus := strings.IndexByte(local, '+'); plus >= 0 {
		local = local[:plus]
	}
	_, ok := autoSenderLocalParts[local]
	return ok
}
