package handler

import (
	"testing"
	"time"
)

func TestUnixNanosPtr(t *testing.T) {
	value := time.Date(2026, time.November, 25, 6, 14, 1, 123_000_000, time.UTC)
	got := unixNanosPtr(value.UnixNano())
	if got == nil || !got.Equal(value) {
		t.Fatalf("unixNanosPtr() = %v, want %v", got, value)
	}
	if got := unixNanosPtr(0); got != nil {
		t.Fatalf("unixNanosPtr(0) = %v, want nil", got)
	}
	if got := unixNanosPtr(-1); got != nil {
		t.Fatalf("unixNanosPtr(-1) = %v, want nil", got)
	}
}

func TestUnixNanosPtrEgressRegression(t *testing.T) {
	raw := int64(1795595845159311747)
	want := time.Date(2026, time.November, 25, 8, 37, 25, 159_311_747, time.UTC)
	got := unixNanosPtr(raw)
	if got == nil || !got.Equal(want) {
		t.Fatalf("unixNanosPtr(%d) = %v, want %v", raw, got, want)
	}
}
