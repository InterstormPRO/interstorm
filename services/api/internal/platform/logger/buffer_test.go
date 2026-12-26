package logger

import (
	"log/slog"
	"strings"
	"testing"
)

func TestBufferKeepsNewestLinesWhenFull(t *testing.T) {
	buf := NewBuffer(3)
	for _, line := range []string{"one", "two", "three", "four", "five"} {
		buf.Add(line)
	}
	got := buf.Lines()
	want := []string{"three", "four", "five"}
	if len(got) != len(want) {
		t.Fatalf("expected %d lines, got %d: %v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d: want %q, got %q", i, want[i], got[i])
		}
	}
}

func TestBufferTrimsAndSkipsBlankLines(t *testing.T) {
	buf := NewBuffer(5)
	buf.Add("first\r\n")
	buf.Add("")
	buf.Add("\n")
	buf.Add("second")
	got := buf.Lines()
	if len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Fatalf("unexpected lines: %q", got)
	}
}

func TestBufferNilIsSafe(t *testing.T) {
	var buf *Buffer
	buf.Add("ignored")
	if got := buf.Lines(); got != nil {
		t.Fatalf("expected nil lines, got %v", got)
	}
	if got := buf.WindowByRequestID("req", 1, 1); got != nil {
		t.Fatalf("expected nil window, got %v", got)
	}
}

func TestBufferDefaultCapacity(t *testing.T) {
	buf := NewBuffer(0)
	if buf.capacity != DefaultBufferCapacity {
		t.Fatalf("expected default capacity %d, got %d", DefaultBufferCapacity, buf.capacity)
	}
}

func TestWindowByRequestIDJSONDelimiter(t *testing.T) {
	buf := NewBuffer(10)
	lines := []string{
		`{"msg":"before"}`,
		`{"msg":"failed","request_id":"req-1"}`,
		`{"msg":"after"}`,
		`{"msg":"other","request_id":"req-10"}`,
	}
	for _, line := range lines {
		buf.Add(line)
	}
	got := buf.WindowByRequestID("req-1", 1, 1)
	if len(got) != 3 {
		t.Fatalf("expected 3 lines, got %d: %v", len(got), got)
	}
	for i := range got {
		if got[i] != lines[i] {
			t.Fatalf("line %d: want %q, got %q", i, lines[i], got[i])
		}
	}
}

func TestWindowByRequestIDMatchesTextHandlerForm(t *testing.T) {
	buf := NewBuffer(10)
	buf.Add("time=x level=INFO msg=before")
	buf.Add("time=y level=ERROR msg=failed request_id=req-2")
	buf.Add("time=z level=INFO msg=after")
	got := buf.WindowByRequestID("req-2", 1, 1)
	if len(got) != 3 {
		t.Fatalf("expected 3 lines, got %d: %v", len(got), got)
	}
	if !strings.Contains(got[1], "request_id=req-2") {
		t.Fatalf("expected the failed line in the window, got %q", got[1])
	}
}

func TestWindowByRequestIDMergesOverlappingWindows(t *testing.T) {
	buf := NewBuffer(20)
	for i := 0; i < 7; i++ {
		buf.Add("plain")
	}
	// Two mentions five lines apart with context 1 are adjacent (2..4 and 3..5).
	lines := buf.Lines()
	lines[3] = `{"msg":"one","request_id":"req-3"}`
	lines[5] = `{"msg":"two","request_id":"req-3"}`
	fresh := NewBuffer(20)
	for _, line := range lines {
		fresh.Add(line)
	}
	got := fresh.WindowByRequestID("req-3", 1, 1)
	if len(got) != 5 {
		t.Fatalf("expected merged window of 5 lines, got %d: %v", len(got), got)
	}
	for i, want := range lines[2:7] {
		if got[i] != want {
			t.Fatalf("line %d: want %q, got %q", i, want, got[i])
		}
	}
}

func TestWindowByRequestIDCapsWindowSize(t *testing.T) {
	buf := NewBuffer(500)
	for i := 0; i < 450; i++ {
		if i == 225 {
			buf.Add(`{"msg":"failed","request_id":"req-big"}`)
			continue
		}
		buf.Add("noise")
	}
	got := buf.WindowByRequestID("req-big", 300, 300)
	if len(got) != maxWindowLines {
		t.Fatalf("expected %d lines, got %d", maxWindowLines, len(got))
	}
}

func TestWindowByRequestIDReturnsNilForMissingOrEmpty(t *testing.T) {
	buf := NewBuffer(10)
	buf.Add(`{"msg":"hello","request_id":"req-1"}`)
	if got := buf.WindowByRequestID("", 1, 1); got != nil {
		t.Fatalf("expected nil for empty request id, got %v", got)
	}
	if got := buf.WindowByRequestID("req-unknown", 1, 1); got != nil {
		t.Fatalf("expected nil for unknown request id, got %v", got)
	}
	empty := NewBuffer(10)
	if got := empty.WindowByRequestID("req-1", 1, 1); got != nil {
		t.Fatalf("expected nil for an empty buffer, got %v", got)
	}
}

func TestNewWithBufferMirrorsJSONIntoRing(t *testing.T) {
	ringLog, buf := NewWithBuffer("production", 10)
	if _, ok := ringLog.Handler().(teeHandler); !ok {
		t.Fatalf("expected tee handler, got %T", ringLog.Handler())
	}
	ringLog.With("request_id", "req-9").Info("handler failed")
	lines := buf.Lines()
	if len(lines) != 1 {
		t.Fatalf("expected one buffered line, got %d: %v", len(lines), lines)
	}
	window := buf.WindowByRequestID("req-9", 1, 1)
	if len(window) != 1 {
		t.Fatalf("expected the mirrored line in the window, got %d: %v", len(window), window)
	}
}

func TestTeeHandlerRespectsGroupsAndAttrs(t *testing.T) {
	plain := NewBuffer(10)
	buf := NewBuffer(10)
	logger := slog.New(teeHandler{
		stdout: slog.NewTextHandler(&bufferWriter{buf: plain}, &slog.HandlerOptions{Level: slog.LevelInfo}),
		ring:   slog.NewJSONHandler(&bufferWriter{buf: buf}, &slog.HandlerOptions{Level: slog.LevelInfo}),
	})
	logger.WithGroup("http").With("request_id", "req-g").Info("boom")

	if got := plain.Lines(); len(got) != 1 || !strings.Contains(got[0], "http.request_id=req-g") {
		t.Fatalf("unexpected stdout copy: %q", got)
	}
	if got := buf.Lines(); len(got) != 1 || !strings.Contains(got[0], `"http":{"request_id":"req-g"}`) {
		t.Fatalf("unexpected ring copy: %q", got)
	}
	if got := buf.WindowByRequestID("req-g", 0, 0); len(got) != 1 || !strings.Contains(got[0], `"request_id":"req-g"`) {
		t.Fatalf("expected the grouped request_id line in the window, got %v", got)
	}
}
