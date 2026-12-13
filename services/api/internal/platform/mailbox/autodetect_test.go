package mailbox

import (
	"testing"
)

// TestIsAutoSenderAddress is the classifier's third signal tested on the addresses
// themselves rather than through a header block, because the shapes a provider writes
// are wider than the ones a mail client parses into them.
func TestIsAutoSenderAddress(t *testing.T) {
	cases := map[string]bool{
		"postmaster":             true,
		"MAILER-DAEMON":          true,
		"no-reply":               true,
		"noreply":                true,
		"do-not-reply":           true,
		"donotreply":             true,
		"abuse":                  true,
		"majordomo":              true,
		"listserv":               true,
		"daemon":                 true,
		"  Mailer-Daemon  ":      true,
		"no-reply+bounce":        true,
		"postmaster+dsn":         true,
		"noreply@x.example":      true,
		"ivan":                   false,
		"reactor":                false,
		"postmaster.interstorm":        false,
		"noreplyish":             false,
		"support":                false,
		"":                       false,
		"no-reply-2":             false,
		"mailer-daemon.escalate": false,
	}
	for addr, want := range cases {
		if got := isAutoSenderAddress(addr); got != want {
			t.Errorf("isAutoSenderAddress(%q) = %v, want %v", addr, got, want)
		}
	}
}

// TestIsAutoSenderSignalsCombine checks the header rules against each other: any one
// signal is enough, and the absence of all three is a person. Auto-Submitted is the
// field written to say a letter is automatic, so it is the one whose values matter —
// every value but "no" means a machine, including the empty-value form a few clients
// write.
func TestIsAutoSenderSignalsCombine(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   bool
	}{
		{"person", "From: ivan@customer.example\r\n", false},
		{"explicit no", "From: ivan@customer.example\r\nAuto-Submitted: no\r\n", false},
		{"empty value", "From: ivan@customer.example\r\nAuto-Submitted:\r\n", false},
		{"auto-replied", "From: ivan@customer.example\r\nAuto-Submitted: auto-replied\r\n", true},
		{"auto-noticed", "From: ivan@customer.example\r\nAuto-Submitted: auto-noticed\r\n", true},
		{"precedence junk", "From: ivan@customer.example\r\nPrecedence: junk\r\n", true},
		{"precedence normal", "From: ivan@customer.example\r\nPrecedence: normal\r\n", false},
		{"list id", "From: ivan@customer.example\r\nList-Id: \"Dev\" <dev.interstorm.example>\r\n", true},
		{"blank list id", "From: ivan@customer.example\r\nList-Id:\r\n", false},
		{"daemon sender", "From: MAILER-DAEMON@customer.example\r\n", true},
		{"tagged daemon sender", "From: no-reply+bounce@yandex.example\r\n", true},
		{"display name and address", "From: \"Support\" <noreply@interstorm.example>\r\n", true},
		{"person with a no-like name", "From: nobody@customer.example\r\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			summary, err := ParseHeaderBlock([]byte(tc.header))
			if err != nil {
				t.Fatalf("ParseHeaderBlock: %v", err)
			}
			if summary.AutoSender != tc.want {
				t.Errorf("AutoSender = %v, want %v for %q", summary.AutoSender, tc.want, tc.header)
			}
		})
	}
}
