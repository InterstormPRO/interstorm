package apierr

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// apps/web/src/lib/api-error.ts is the client's copy of this package's names, and a mail
// code missing there is not cosmetic: almost every mail failure arrives as a 409, and the
// code alone tells a person to enter the password again, tells an administrator to switch
// sending back on, and tells a screen that the server is not answering rather than the
// credential is wrong. All of them share one status, so an unmirrored code leaves the
// client with a generic sentence in front of someone who holds the exact fix. Compared as
// text and not as constants because the client has no copy of this package; both
// directions matter, since a name the client invented can never arrive and a name it
// dropped cannot be read.
//
// Same shape as iam's platform_roots_sync_test, including the skip: a build that ships
// services/api alone has no web sources to read.
func TestMailCodesAreMirroredInWeb(t *testing.T) {
	web, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "apps", "web", "src", "lib", "api-error.ts"))
	if err != nil {
		t.Skipf("web api-error.ts not available: %v", err)
	}
	// codes.go is the source, read rather than reflected: a const block has no runtime
	// presence to enumerate, and the wire names live in its string literals.
	own, err := os.ReadFile("codes.go")
	if err != nil {
		t.Fatalf("read codes.go: %v", err)
	}

	// Only a quoted name counts, which is what keeps a doc comment mentioning one out of
	// the set on either side.
	quoted := regexp.MustCompile(`"(MAIL_[A-Z_]+)"`)
	sent := map[string]bool{}
	for _, m := range quoted.FindAllStringSubmatch(string(own), -1) {
		sent[m[1]] = true
	}
	mirrored := map[string]bool{}
	for _, m := range quoted.FindAllStringSubmatch(string(web), -1) {
		mirrored[m[1]] = true
	}

	// Guards the comparison itself: a pattern that stopped matching would leave both sets
	// empty and the two loops below with nothing to say.
	if len(sent) < 10 {
		t.Fatalf("codes.go declares %d MAIL_ codes, fewer than the mail surface has", len(sent))
	}
	for code := range sent {
		if !mirrored[code] {
			t.Errorf("%s is a code the API can send, but ApiErrorCode in apps/web does not list it", code)
		}
	}
	for code := range mirrored {
		if !sent[code] {
			t.Errorf("ApiErrorCode lists %s, which internal/apierr has no such code for", code)
		}
	}
}
