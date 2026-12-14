package drivesvc

import (
	"errors"
	"strings"
	"testing"

	drivedom "github.com/InterstormPRO/interstorm/services/api/internal/domain/drive"
)

func TestNormalizePublicKey(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
		ok    bool
	}{
		{name: "share link", input: "https://disk.yandex.ru/d/abcdef", want: "https://disk.yandex.ru/d/abcdef", ok: true},
		{name: "com host", input: "https://disk.yandex.com/d/abcdef", want: "https://disk.yandex.com/d/abcdef", ok: true},
		{name: "short link host", input: "https://yadi.sk/d/abc", want: "https://yadi.sk/d/abc", ok: true},
		{name: "bare key", input: "  abcdef  ", want: "abcdef", ok: true},
		{name: "empty", input: "   ", ok: false},
		{name: "fragment", input: "abc", ok: false},
		{name: "foreign host", input: "https://example.com/d/abcdef", ok: false},
		{name: "ftp scheme", input: "ftp://disk.yandex.ru/d/abcdef", ok: false},
		{name: "too long", input: "https://disk.yandex.ru/d/" + strings.Repeat("a", drivedom.MaxPublicKeyLength), ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizePublicKey(tc.input)
			if tc.ok && err != nil {
				t.Fatalf("err = %v, want no error", err)
			}
			if !tc.ok {
				if err == nil {
					t.Fatalf("accepted %q", tc.input)
				}
				if !isPublicKeyError(err) {
					t.Fatalf("err = %v, want ErrPublicKeyInvalid", err)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// isPublicKeyError keeps the table readable: every rejection has to be the
// domain's own sentinel, not some parsing accident.
func isPublicKeyError(err error) bool {
	return errors.Is(err, drivedom.ErrPublicKeyInvalid)
}
