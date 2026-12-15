package webserver

// Tests for the SSH web-server wizard client (growth-plan slice F, variant
// B). The Runner is injected, so no SSH is involved — the scripts' shape
// and the marker parsing are what the tests pin down.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// scriptedRunner answers the scripted sequence of (stdout, stderr, err)
// triples and records every script it was handed.
type scriptedRunner struct {
	responses []runnerResponse
	scripts   []string
}

type runnerResponse struct {
	stdout string
	stderr string
	err    error
}

func (f *scriptedRunner) run(_ context.Context, host string, port int, user, secret, script string) (string, string, error) {
	if host != "srv.example" || port != 2222 || user != "deploy" || secret != "pw" {
		return "", "", errors.New("unexpected connection args")
	}
	f.scripts = append(f.scripts, script)
	idx := len(f.scripts) - 1
	if idx >= len(f.responses) {
		return "", "", errors.New("unexpected extra call")
	}
	r := f.responses[idx]
	return r.stdout, r.stderr, r.err
}

func TestParseDetection(t *testing.T) {
	tests := []struct {
		out  string
		kind Kind
		ok   bool
	}{
		{"KIND=caddy\n", KindCaddy, true},
		{"noise\n  KIND=nginx \n", KindNginx, true},
		{"KIND=apache", KindApache, true},
		{"NONE", "", false},
		{"", "", false},
		{"KIND=lighttpd", "", false},
	}
	for _, tc := range tests {
		kind, ok := parseDetection(tc.out)
		if kind != tc.kind || ok != tc.ok {
			t.Fatalf("parseDetection(%q) = (%q, %v), want (%q, %v)", tc.out, kind, ok, tc.kind, tc.ok)
		}
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("plain"); got != "'plain'" {
		t.Fatalf("shellQuote(plain) = %q", got)
	}
	if got := shellQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("shellQuote with an embedded quote = %q", got)
	}
}

func TestBuildSetupScript(t *testing.T) {
	tests := []struct {
		kind     Kind
		mustHave []string
		mustNot  []string
	}{
		{KindCaddy,
			[]string{"set -e\n", "DOMAIN='example.com'\n", "DOCROOT='/var/www/site'\n", "# BEGIN PACA SITE $DOMAIN", "caddy validate"},
			[]string{"certbot"}},
		{KindNginx,
			[]string{"set -e\n", "/etc/nginx/conf.d/paca-$DOMAIN.conf", "nginx -t", "certbot --nginx"},
			[]string{"VirtualHost"}},
		{KindApache,
			[]string{"set -e\n", "/etc/apache2/sites-available/paca-$DOMAIN.conf", "/etc/httpd/conf.d/paca-$DOMAIN.conf", "certbot --apache"},
			[]string{}},
	}
	for _, tc := range tests {
		script := buildSetupScript(tc.kind, "example.com", "/var/www/site")
		for _, want := range tc.mustHave {
			if !strings.Contains(script, want) {
				t.Fatalf("%s script missing %q:\n%s", tc.kind, want, script)
			}
		}
		for _, unwanted := range tc.mustNot {
			if strings.Contains(script, unwanted) {
				t.Fatalf("%s script must not contain %q", tc.kind, unwanted)
			}
		}
	}
}

func TestBuildSetupScript_QuotesHostileValues(t *testing.T) {
	script := buildSetupScript(KindNginx, "don't.example", "/var/www/it's")
	if !strings.Contains(script, `DOMAIN='don'\''t.example'`) {
		t.Fatalf("domain not shell-quoted:\n%s", script)
	}
	if !strings.Contains(script, `DOCROOT='/var/www/it'\''s'`) {
		t.Fatalf("docroot not shell-quoted:\n%s", script)
	}
}

func TestParseSetupOutput(t *testing.T) {
	out := "some noise\nRELOADED=1\nCERT_ISSUED=1\nCERT_NOTE=done\n"
	result := parseSetupOutput(out, KindNginx)
	if result.Kind != KindNginx || !result.Reloaded || !result.CertificateIssued || result.CertificateNote != "done" {
		t.Fatalf("parseSetupOutput = %+v", result)
	}

	refused := parseSetupOutput("RELOADED=0\n", KindApache)
	if refused.Reloaded || refused.CertificateIssued {
		t.Fatalf("refused parse = %+v", refused)
	}
}

func TestDetect(t *testing.T) {
	f := &scriptedRunner{responses: []runnerResponse{{stdout: "KIND=nginx\n"}}}
	kind, err := New(f.run).Detect(context.Background(), "srv.example", 2222, "deploy", "pw")
	if err != nil || kind != KindNginx {
		t.Fatalf("Detect = (%q, %v)", kind, err)
	}

	none := &scriptedRunner{responses: []runnerResponse{{stdout: "NONE\n"}}}
	if _, err := New(none.run).Detect(context.Background(), "srv.example", 2222, "deploy", "pw"); !errors.Is(err, ErrUndetected) {
		t.Fatalf("Detect with NONE = %v, want ErrUndetected", err)
	}

	broken := &scriptedRunner{responses: []runnerResponse{{err: errors.New("connection refused"), stderr: "dial tcp: nope"}}}
	if _, err := New(broken.run).Detect(context.Background(), "srv.example", 2222, "deploy", "pw"); err == nil || !strings.Contains(err.Error(), "detect web server") {
		t.Fatalf("Detect with a runner failure = %v", err)
	}
}

func TestSetupVHost_Success(t *testing.T) {
	f := &scriptedRunner{responses: []runnerResponse{
		{stdout: "KIND=caddy\n"},
		{stdout: "RELOADED=1\nCERT_ISSUED=0\nCERT_NOTE=Caddy obtains the certificate automatically once the domain resolves\n"},
	}}
	result, err := New(f.run).SetupVHost(context.Background(), "srv.example", 2222, "deploy", "pw",
		SetupOptions{Domain: "example.com", Docroot: "/var/www/site"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != KindCaddy || !result.Reloaded || result.CertificateIssued {
		t.Fatalf("result = %+v", result)
	}
	if len(f.scripts) != 2 || !strings.Contains(f.scripts[1], "# BEGIN PACA SITE $DOMAIN") {
		t.Fatalf("second script must be the caddy vhost setup: %d calls", len(f.scripts))
	}
}

func TestSetupVHost_Undetected(t *testing.T) {
	f := &scriptedRunner{responses: []runnerResponse{{stdout: "NONE\n"}}}
	if _, err := New(f.run).SetupVHost(context.Background(), "srv.example", 2222, "deploy", "pw",
		SetupOptions{Domain: "example.com", Docroot: "/var/www/site"}); !errors.Is(err, ErrUndetected) {
		t.Fatalf("SetupVHost with NONE = %v, want ErrUndetected", err)
	}
	if len(f.scripts) != 1 {
		t.Fatalf("no setup script must run after an undetected server, got %d", len(f.scripts))
	}
}

func TestSetupVHost_RefusedConfig(t *testing.T) {
	f := &scriptedRunner{responses: []runnerResponse{
		{stdout: "KIND=nginx\n"},
		{stdout: "RELOADED=0\n", stderr: "nginx: [emerg] bogus directive"},
	}}
	_, err := New(f.run).SetupVHost(context.Background(), "srv.example", 2222, "deploy", "pw",
		SetupOptions{Domain: "example.com", Docroot: "/var/www/site"})
	if err == nil || !strings.Contains(err.Error(), "refused the new config") {
		t.Fatalf("SetupVHost with RELOADED=0 = %v", err)
	}
}

func TestSetupVHost_RunnerFailure(t *testing.T) {
	f := &scriptedRunner{responses: []runnerResponse{
		{stdout: "KIND=apache\n"},
		{err: errors.New("ssh exec failed"), stderr: "permission denied"},
	}}
	_, err := New(f.run).SetupVHost(context.Background(), "srv.example", 2222, "deploy", "pw",
		SetupOptions{Domain: "example.com", Docroot: "/var/www/site"})
	if err == nil || !strings.Contains(err.Error(), "configure web server") {
		t.Fatalf("SetupVHost with a runner failure = %v", err)
	}
}

func TestTailString(t *testing.T) {
	long := strings.Repeat("x", 600)
	if got := tailString(long); len(got) != 500 {
		t.Fatalf("tailString must cap at 500 chars, got %d", len(got))
	}
	if got := tailString("  short  "); got != "short" {
		t.Fatalf("tailString must trim, got %q", got)
	}
}
