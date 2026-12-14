package artifactclient

import "testing"

// The vision gate asks this before a file's bytes are read at all, so a wrong
// answer costs a provider-side rejection of the whole turn.

func TestIsImage(t *testing.T) {
	cases := []struct {
		contentType string
		fileName    string
		want        bool
	}{
		{"image/png", "shot.png", true},
		{"IMAGE/JPEG", "unnamed", true},
		{" image/webp ", "x.webp", true},
		// A chat API won't rasterise SVG, and it is a script to boot.
		{"image/svg+xml", "logo.svg", false},
		{"text/plain", "notes.txt", false},
		{"application/pdf", "scan.pdf", false},
		// No usable media type: the name decides, and only for a real image.
		{"", "Screenshot 2026-01-01.JPG", true},
		{"application/octet-stream", "photo.webp", true},
		{"application/octet-stream", "archive.zip", false},
		{"", "no-extension", false},
		{"", "portrait.jpeg", true},
	}
	for _, tc := range cases {
		if got := IsImage(tc.contentType, tc.fileName); got != tc.want {
			t.Errorf("IsImage(%q, %q) = %v, want %v", tc.contentType, tc.fileName, got, tc.want)
		}
	}
}
