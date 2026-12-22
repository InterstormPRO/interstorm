package storage

import (
	"strings"
	"testing"
)

// TestDownloadDisposition_ForceAndActiveContent pins the two halves of the
// rule: active content is always a download because the declared type and the
// file name are both uploader-chosen, while ordinary files keep their inline
// preview unless the caller explicitly asks for a download.
func TestDownloadDisposition_ForceAndActiveContent(t *testing.T) {
	cases := []struct {
		name, ct, file string
		wantAttachment bool
	}{
		{"html by type", "text/html", "report.bin", true},
		{"html by extension, type lies", "text/plain", "notes.HTML", true},
		{"xhtml", "application/xhtml+xml", "page.bin", true},
		{"svg with parameters", "image/svg+xml; charset=utf-8", "d.bin", true},
		{"svg uppercase type", "IMAGE/SVG+XML", "d.bin", true},
		{"xml", "application/xml", "feed.bin", true},
		{"js", "text/javascript", "app.bin", true},
		{"module js by extension", "application/octet-stream", "app.mjs", true},
		{"css", "text/css", "style.bin", true},
		{"png", "image/png", "shot.png", false},
		{"pdf", "application/pdf", "doc.pdf", false},
		{"plain text", "text/plain", "notes.txt", false},
		{"no type, no extension", "", "archive", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cd := DownloadDisposition(c.ct, c.file, false)
			if got := strings.HasPrefix(cd, "attachment"); got != c.wantAttachment {
				t.Fatalf("DownloadDisposition(%q, %q, false) = %q, wantAttachment=%v", c.ct, c.file, cd, c.wantAttachment)
			}
			if cd := DownloadDisposition(c.ct, c.file, true); !strings.HasPrefix(cd, "attachment") {
				t.Fatalf("force=true: got %q, want an attachment", cd)
			}
		})
	}
}

// TestDownloadDisposition_NoHeaderInjection keeps the guarantee the attachment
// service had before this helper existed: a file name is attacker-controlled
// text, and a CR or LF in it would end the Content-Disposition header and let
// the storage proxy emit another one.
func TestDownloadDisposition_NoHeaderInjection(t *testing.T) {
	for _, file := range []string{
		"a\r\nX-Injected: 1.html",
		"c\x00.html",
		"d\x1b.svg",
	} {
		cd := DownloadDisposition("text/plain", file, false)
		if !strings.HasPrefix(cd, "attachment") {
			t.Fatalf("%q: got %q, want an attachment", file, cd)
		}
		// mime.FormatMediaType would percent-encode an unstripped control
		// character instead of dropping it, so both forms are refused.
		if strings.ContainsAny(cd, "\r\n\x00\x1b") {
			t.Fatalf("%q: disposition %q carries a control character", file, cd)
		}
		up := strings.ToUpper(cd)
		if strings.Contains(up, "%0D") || strings.Contains(up, "%0A") || strings.Contains(up, "%00") {
			t.Fatalf("%q: disposition %q carries an encoded control character", file, cd)
		}
	}
}

// TestDownloadDisposition_TrailingControlCharIsNotDetected pins a boundary of
// the shared helper rather than a protection: IsActiveContent matches the file
// name suffix, so a name ending in a control character ("b.svg\n") is not
// active content and is presigned without an override. The declared type still
// decides there, and stripping control characters before the suffix match would
// close the gap — deliberately left out of this port, so the hardening has to
// touch this assertion.
func TestDownloadDisposition_TrailingControlCharIsNotDetected(t *testing.T) {
	if cd := DownloadDisposition("text/plain", "b.svg\n", false); cd != "" {
		t.Fatalf("got %q, want no override (see the comment above)", cd)
	}
	// The same name without the trailing newline is caught.
	if cd := DownloadDisposition("text/plain", "b.svg", false); !strings.HasPrefix(cd, "attachment") {
		t.Fatalf("got %q, want an attachment", cd)
	}
}

// TestDownloadDisposition_EmptyName covers the fallback: a bare "attachment"
// makes browsers guess the name from the storage key, which is not what the
// caller uploaded.
func TestDownloadDisposition_EmptyName(t *testing.T) {
	for _, force := range []bool{false, true} {
		cd := DownloadDisposition("text/html", "", force)
		if !strings.HasPrefix(cd, "attachment") {
			t.Fatalf("force=%v: got %q, want an attachment", force, cd)
		}
		if !strings.Contains(cd, "filename=file") {
			t.Fatalf("force=%v: got %q, want the fallback file name", force, cd)
		}
	}
}
