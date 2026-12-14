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

// TestParseWindowBound pins the calendar feed's accepted window formats. The web
// client sends RFC3339 instants so its browser-local day boundaries survive
// untouched; a bare date is a convenience for hand-made calls and must land on
// the start of the UTC day rather than the local one.
func TestParseWindowBound(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		want  time.Time
		isErr bool
	}{
		{
			name: "empty means unset",
			raw:  "",
			want: time.Time{},
		},
		{
			name: "blank means unset",
			raw:  "   ",
			want: time.Time{},
		},
		{
			name: "rfc3339 instant",
			raw:  "2026-03-02T21:00:00Z",
			want: time.Date(2026, time.March, 2, 21, 0, 0, 0, time.UTC),
		},
		{
			name: "rfc3339 offset is preserved",
			raw:  "2026-03-02T21:00:00+05:00",
			want: time.Date(2026, time.March, 2, 16, 0, 0, 0, time.UTC),
		},
		{
			name: "bare date starts the utc day",
			raw:  "2026-03-02",
			want: time.Date(2026, time.March, 2, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "month name is rejected",
			raw:   "March 2, 2026",
			isErr: true,
		},
		{
			name:  "datetime without zone is rejected",
			raw:   "2026-03-02 21:00:00",
			isErr: true,
		},
		{
			name:  "day without month is rejected",
			raw:   "2026-03",
			isErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseWindowBound(tc.raw, "from")
			if tc.isErr {
				if err == nil {
					t.Fatalf("parseWindowBound(%q) = %v, want an error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseWindowBound(%q) error = %v", tc.raw, err)
			}
			if !got.Equal(tc.want) {
				t.Fatalf("parseWindowBound(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}
