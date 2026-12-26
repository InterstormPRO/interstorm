package logger

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"sync"
)

// DefaultBufferCapacity is how many log lines the in-memory ring keeps. An
// error report carries a slice of it by request_id, so the ring has to cover a
// few minutes of a busy installation without holding memory a long-lived
// process cannot afford.
const DefaultBufferCapacity = 2000

// maxWindowLines caps one WindowByRequestID result: a report carries a
// diagnostic slice, not the whole log.
const maxWindowLines = 200

// Buffer is a bounded in-memory ring of formatted log lines. It backs the
// "recent server logs" part of an error report: the browser names the
// request_id that failed, and the service slices the lines logged around it.
type Buffer struct {
	mu       sync.Mutex
	capacity int
	lines    []string
	next     int
	filled   bool
}

// NewBuffer returns a ring holding up to capacity lines. A non-positive
// capacity means DefaultBufferCapacity.
func NewBuffer(capacity int) *Buffer {
	if capacity <= 0 {
		capacity = DefaultBufferCapacity
	}
	return &Buffer{capacity: capacity, lines: make([]string, capacity)}
}

// Add appends one line, dropping the oldest when the ring is full.
func (b *Buffer) Add(line string) {
	if b == nil {
		return
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines[b.next] = line
	b.next++
	if b.next == b.capacity {
		b.next = 0
		b.filled = true
	}
}

// Lines returns the buffered lines, oldest first.
func (b *Buffer) Lines() []string {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.filled {
		out := make([]string, b.next)
		copy(out, b.lines[:b.next])
		return out
	}
	out := make([]string, 0, b.capacity)
	out = append(out, b.lines[b.next:]...)
	out = append(out, b.lines[:b.next]...)
	return out
}

// WindowByRequestID returns the lines that mention requestID together with
// before and after neighbouring lines of context. Several log entries usually
// share one request_id (the HTTP access line plus whatever the handler logged
// while the request failed), so their windows are merged. An empty requestID
// or no match returns nil.
func (b *Buffer) WindowByRequestID(requestID string, before, after int) []string {
	if b == nil || requestID == "" {
		return nil
	}
	if before < 0 {
		before = 0
	}
	if after < 0 {
		after = 0
	}
	lines := b.Lines()
	if len(lines) == 0 {
		return nil
	}
	quoted, err := json.Marshal(requestID)
	if err != nil {
		return nil
	}
	jsonNeedle := `"request_id":` + string(quoted)
	textNeedle := "request_id=" + requestID

	ranges := make([][2]int, 0, 4)
	for i, line := range lines {
		if !mentionsRequest(line, jsonNeedle, textNeedle) {
			continue
		}
		start, end := i-before, i+after
		if start < 0 {
			start = 0
		}
		if end >= len(lines) {
			end = len(lines) - 1
		}
		if n := len(ranges); n > 0 && start <= ranges[n-1][1]+1 {
			if end > ranges[n-1][1] {
				ranges[n-1][1] = end
			}
			continue
		}
		ranges = append(ranges, [2]int{start, end})
	}
	if len(ranges) == 0 {
		return nil
	}
	out := make([]string, 0, before+after+1)
	for _, rg := range ranges {
		for i := rg[0]; i <= rg[1] && len(out) < maxWindowLines; i++ {
			out = append(out, lines[i])
		}
		if len(out) >= maxWindowLines {
			break
		}
	}
	return out
}

// mentionsRequest reports whether one formatted line names requestID. The
// JSON form needs the value to end at a delimiter so that "abc" does not match
// "abcd"; the text form (the development handler) is matched as a substring.
func mentionsRequest(line, jsonNeedle, textNeedle string) bool {
	if idx := strings.Index(line, jsonNeedle); idx >= 0 {
		rest := line[idx+len(jsonNeedle):]
		if rest == "" || rest[0] == ',' || rest[0] == '}' {
			return true
		}
	}
	return strings.Contains(line, textNeedle)
}

// NewWithBuffer returns a logger that writes to stdout like New and mirrors
// every line, always in JSON, into a Buffer so recent logs can be attached to
// an error report. A non-positive capacity means DefaultBufferCapacity.
func NewWithBuffer(env string, capacity int) (*slog.Logger, *Buffer) {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	buf := NewBuffer(capacity)
	var stdout slog.Handler
	if env == "production" {
		stdout = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		stdout = slog.NewTextHandler(os.Stdout, opts)
	}
	ring := slog.NewJSONHandler(&bufferWriter{buf: buf}, opts)
	return slog.New(teeHandler{stdout: stdout, ring: ring}), buf
}

// bufferWriter turns JSON handler writes into ring lines.
type bufferWriter struct {
	buf *Buffer
}

func (w *bufferWriter) Write(p []byte) (int, error) {
	w.buf.Add(string(p))
	return len(p), nil
}

// teeHandler fans one record out to stdout and into the ring. The two copies
// never share record state, so neither handler can surprise the other.
type teeHandler struct {
	stdout slog.Handler
	ring   slog.Handler
}

func (h teeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.stdout.Enabled(ctx, level)
}

func (h teeHandler) Handle(ctx context.Context, record slog.Record) error {
	if err := h.ring.Handle(ctx, record.Clone()); err != nil {
		return err
	}
	return h.stdout.Handle(ctx, record)
}

func (h teeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return teeHandler{stdout: h.stdout.WithAttrs(attrs), ring: h.ring.WithAttrs(attrs)}
}

func (h teeHandler) WithGroup(name string) slog.Handler {
	return teeHandler{stdout: h.stdout.WithGroup(name), ring: h.ring.WithGroup(name)}
}
