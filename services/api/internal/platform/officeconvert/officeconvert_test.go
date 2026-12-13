package officeconvert

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSupports(t *testing.T) {
	tests := []struct {
		name        string
		fileName    string
		contentType string
		want        bool
	}{
		{"docx by extension", "report.docx", "", true},
		{"xlsx by extension", "budget.XLSX", "", true},
		{"pptx by extension", "deck.pptx", "", true},
		{"legacy doc", "old.doc", "application/octet-stream", true},
		{"odt", "plan.odt", "", true},
		{"docx by content type when the name has no extension", "report", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", true},
		{"content type with parameters", "report", "application/msword; charset=binary", true},
		{"image is not converted", "chart.png", "image/png", false},
		{"pdf is already previewable", "report.pdf", "application/pdf", false},
		{"markdown is previewable as text", "notes.md", "text/markdown", false},
		{"csv stays text", "data.csv", "text/csv", false},
		{"unknown", "archive.zip", "application/zip", false},
		{"empty", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Supports(tc.fileName, tc.contentType); got != tc.want {
				t.Fatalf("Supports(%q, %q) = %v, want %v", tc.fileName, tc.contentType, got, tc.want)
			}
		})
	}
}

// writeFakeBinary creates an executable stand-in for soffice.
func writeFakeBinary(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "soffice")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	return path
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script stand-in for soffice needs a POSIX shell")
	}
}

func TestConvertReturnsTheProducedPDF(t *testing.T) {
	skipOnWindows(t)
	// The stand-in reads the --outdir value and writes input.pdf there, the
	// layout the real LibreOffice produces.
	bin := writeFakeBinary(t, `out=""
while [ $# -gt 0 ]; do
  if [ "$1" = "--outdir" ]; then out="$2"; shift; fi
  shift
done
printf '%%PDF-1.7 fake' > "$out/input.pdf"`)
	c := New(Config{Binary: bin, Timeout: 5 * time.Second})

	pdf, err := c.Convert(context.Background(), "report.docx", []byte("docx bytes"))
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if !strings.HasPrefix(string(pdf), "%PDF-") {
		t.Fatalf("Convert returned %q, want a PDF", string(pdf))
	}
}

func TestConvertRejectsUnsupportedAndOversizedInput(t *testing.T) {
	skipOnWindows(t)
	c := New(Config{Binary: writeFakeBinary(t, "exit 0"), MaxBytes: 4})

	if _, err := c.Convert(context.Background(), "chart.png", []byte("x")); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("png: got %v, want ErrUnsupportedFormat", err)
	}
	if _, err := c.Convert(context.Background(), "report.docx", []byte("too large")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized: got %v, want ErrTooLarge", err)
	}
}

func TestConvertReportsFailureAndTimeout(t *testing.T) {
	skipOnWindows(t)

	failing := New(Config{Binary: writeFakeBinary(t, `echo "no filter" >&2; exit 1`), Timeout: 5 * time.Second})
	if _, err := failing.Convert(context.Background(), "report.docx", []byte("x")); !errors.Is(err, ErrConversionFailed) {
		t.Fatalf("failing binary: got %v, want ErrConversionFailed", err)
	}

	// Exits 0 but writes nothing: LibreOffice does this on some filter
	// failures, so it must not be mistaken for success.
	silent := New(Config{Binary: writeFakeBinary(t, "exit 0"), Timeout: 5 * time.Second})
	if _, err := silent.Convert(context.Background(), "report.docx", []byte("x")); !errors.Is(err, ErrConversionFailed) {
		t.Fatalf("silent binary: got %v, want ErrConversionFailed", err)
	}

	slow := New(Config{Binary: writeFakeBinary(t, "sleep 10"), Timeout: 100 * time.Millisecond})
	start := time.Now()
	if _, err := slow.Convert(context.Background(), "report.docx", []byte("x")); !errors.Is(err, ErrTimeout) {
		t.Fatalf("slow binary: got %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("timeout took %s, want it bounded by the configured deadline", elapsed)
	}
}

func TestNewWithoutBinaryIsUnavailable(t *testing.T) {
	c := New(Config{Binary: filepath.Join(t.TempDir(), "missing-soffice")})
	if c.Available() {
		t.Fatal("Available() = true for a missing binary")
	}
	if _, err := c.Convert(context.Background(), "report.docx", []byte("x")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Convert: got %v, want ErrUnavailable", err)
	}
}

func TestEnvWithHomeReplacesTheInheritedValue(t *testing.T) {
	t.Setenv("HOME", "/root")

	var homes []string
	for _, kv := range envWithHome("/tmp/interstorm-office") {
		if strings.HasPrefix(kv, "HOME=") {
			homes = append(homes, kv)
		}
	}
	// Two entries would make the child read the original value, so the
	// per-conversion profile would not be isolated.
	if len(homes) != 1 || homes[0] != "HOME=/tmp/interstorm-office" {
		t.Fatalf("HOME entries = %v, want exactly HOME=/tmp/interstorm-office", homes)
	}
}
