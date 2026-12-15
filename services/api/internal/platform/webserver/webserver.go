package webserver

// The SSH web-server half of the site hosting (growth plan slice F, variant
// B): the product fingerprints the web server on a user's SSH target
// (caddy / nginx / apache by installed binary), writes a vhost for the
// site's domain with the target's publish path as its docroot, reloads the
// server and — where certbot exists — obtains the ACME certificate. The
// manual publish target stays the fallback; this is the "smart" config on
// top of the same kind=ssh row.
//
// The commands run as the target's SSH user: vhost paths and reloads need
// root (or sudo-equivalent rights) on a typical server. Host keys are
// accepted as-is — the target's host:port is operator config, the same
// trust posture as the SSH publish path (a known-hosts store is a later
// refinement).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// ErrUndetected means the target has none of the supported web servers
// installed — the wizard has nothing to configure.
var ErrUndetected = errors.New("no supported web server detected (caddy, nginx or apache)")

// Kind is a supported web server.
type Kind string

const (
	KindCaddy  Kind = "caddy"
	KindNginx  Kind = "nginx"
	KindApache Kind = "apache"
)

// Runner executes one shell script on the target over SSH and returns its
// stdout/stderr. The default dials the target with the SSH publish path's
// posture; tests inject a fake.
type Runner func(ctx context.Context, host string, port int, user, secret, script string) (stdout, stderr string, err error)

// SetupOptions carries the vhost's shape: the domain it answers on and the
// docroot the built site is published into (the target's publish path).
type SetupOptions struct {
	Domain  string
	Docroot string
}

// SetupResult is what the wizard reports back after configuring the vhost.
type SetupResult struct {
	Kind Kind
	// Reloaded reports whether the web server accepted the new config and
	// reloaded (a failed validate/test leaves the config on disk but unreloaded).
	Reloaded bool
	// CertificateIssued reports whether certbot obtained a certificate
	// during this run. Caddy never reports one here: its automatic HTTPS
	// issues the certificate once the domain resolves, outside this call.
	CertificateIssued bool
	// CertificateNote explains a missing certificate (certbot absent, its
	// failure tail, or Caddy's automatic posture).
	CertificateNote string
}

// Client configures web servers over SSH.
type Client struct {
	runner Runner
}

// New returns a Client. A nil runner falls back to the default SSH dial.
func New(runner Runner) *Client {
	if runner == nil {
		runner = defaultRunner
	}
	return &Client{runner: runner}
}

// Detect fingerprints the target's web server: the first installed binary
// among caddy, nginx and apache wins (caddy's presence is checked first —
// a server running both is almost always deliberately on caddy).
func (c *Client) Detect(ctx context.Context, host string, port int, user, secret string) (Kind, error) {
	out, stderr, err := c.runner(ctx, host, port, user, secret, detectScript)
	if err != nil {
		return "", fmt.Errorf("detect web server: %w: %s", err, tailString(stderr))
	}
	kind, ok := parseDetection(out)
	if !ok {
		return "", ErrUndetected
	}
	return kind, nil
}

// SetupVHost detects the server, writes the domain's vhost with opts.Docroot
// as its root, reloads the server and attempts the certificate. The script
// is idempotent per domain: a previously written block for the same domain
// is replaced, never duplicated.
func (c *Client) SetupVHost(ctx context.Context, host string, port int, user, secret string, opts SetupOptions) (*SetupResult, error) {
	kind, err := c.Detect(ctx, host, port, user, secret)
	if err != nil {
		return nil, err
	}
	out, stderr, err := c.runner(ctx, host, port, user, secret, buildSetupScript(kind, opts.Domain, opts.Docroot))
	if err != nil {
		return nil, fmt.Errorf("configure web server: %w: %s", err, tailString(stderr))
	}
	result := parseSetupOutput(out, kind)
	if !result.Reloaded {
		return nil, fmt.Errorf("configure web server: the server refused the new config: %s", tailString(stderr))
	}
	return result, nil
}

// detectScript fingerprints the installed servers. It prints exactly one
// KIND=<name> line when a supported server is installed, NONE otherwise —
// the exit status stays 0 either way so the caller reads the markers, not
// the status.
const detectScript = `found=""
command -v caddy >/dev/null 2>&1 && found=caddy
if [ -z "$found" ] && command -v nginx >/dev/null 2>&1; then found=nginx; fi
if [ -z "$found" ] && { command -v apache2 >/dev/null 2>&1 || command -v httpd >/dev/null 2>&1; }; then found=apache; fi
if [ -z "$found" ]; then echo NONE; else echo "KIND=$found"; fi`

// parseDetection reads the KIND= marker out of the fingerprint output.
func parseDetection(out string) (Kind, bool) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "KIND=") {
			continue
		}
		switch Kind(strings.TrimPrefix(line, "KIND=")) {
		case KindCaddy, KindNginx, KindApache:
			return Kind(strings.TrimPrefix(line, "KIND=")), true
		}
	}
	return "", false
}

// shellQuote wraps v in single quotes for POSIX sh, escaping embedded
// single quotes the standard way.
func shellQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// buildSetupScript assembles the per-server setup script: replace the
// domain's previous block, write the new vhost, validate, reload, then (for
// nginx/apache) attempt certbot. Every marker line the script prints is
// parsed back by parseSetupOutput.
func buildSetupScript(kind Kind, domain, docroot string) string {
	qDomain := shellQuote(domain)
	qDocroot := shellQuote(docroot)
	var b strings.Builder
	b.WriteString("set -e\n")
	b.WriteString("DOMAIN=" + qDomain + "\n")
	b.WriteString("DOCROOT=" + qDocroot + "\n")
	switch kind {
	case KindCaddy:
		b.WriteString(caddySetupBody)
	case KindNginx:
		b.WriteString(nginxSetupBody)
	case KindApache:
		b.WriteString(apacheSetupBody)
	}
	b.WriteString(certBotBody(kind))
	return b.String()
}

// caddySetupBody manages a marked block in the main Caddyfile (or a
// dedicated file when there is none) and reloads through `caddy reload`
// after a validate. Caddy's automatic HTTPS covers the certificate — the
// note explains that to the wizard.
const caddySetupBody = `if [ -f /etc/caddy/Caddyfile ]; then
  CONF=/etc/caddy/Caddyfile
else
  CONF=/etc/caddy/sites.conf
fi
awk -v b="# BEGIN PACA SITE $DOMAIN" -v e="# END PACA SITE $DOMAIN" '
  $0 == b {skip=1; next} $0 == e {skip=0; next} !skip {print}
' "$CONF" > "$CONF.tmp" 2>/dev/null || true
if [ -f "$CONF.tmp" ]; then mv "$CONF.tmp" "$CONF"; fi
{
  echo "# BEGIN PACA SITE $DOMAIN"
  echo "$DOMAIN {"
  echo "    root * $DOCROOT"
  echo "    file_server"
  echo "}"
  echo "# END PACA SITE $DOMAIN"
} >> "$CONF"
if caddy validate --config "$CONF" >/dev/null 2>&1; then
  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet caddy 2>/dev/null; then
    systemctl reload caddy || caddy reload --config "$CONF"
  else
    caddy reload --config "$CONF" 2>/dev/null || true
  fi
  echo RELOADED=1
else
  echo RELOADED=0
  echo 'caddy validate refused the new config' >&2
  exit 1
fi
echo CERT_ISSUED=0
echo 'CERT_NOTE=Caddy obtains the certificate automatically once the domain resolves'`

// nginxSetupBody writes a conf.d vhost, validates and reloads nginx.
const nginxSetupBody = `CONF="/etc/nginx/conf.d/paca-$DOMAIN.conf"
{
  echo '# Managed by Paca — do not edit by hand.'
  echo 'server {'
  echo '    listen 80;'
  echo "    server_name $DOMAIN;"
  echo "    root $DOCROOT;"
  echo '    index index.html;'
  echo '    location / {'
  echo '        try_files $uri $uri/ =404;'
  echo '    }'
  echo '}'
} > "$CONF"
if nginx -t >/tmp/paca-nginx-test.log 2>&1; then
  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet nginx 2>/dev/null; then
    systemctl reload nginx
  else
    nginx -s reload
  fi
  echo RELOADED=1
else
  echo RELOADED=0
  tail -c 500 /tmp/paca-nginx-test.log >&2
  exit 1
fi`

// apacheSetupBody covers both layout families: Debian's apache2 with
// sites-available (+ a2ensite when present) and RHEL's httpd with
// conf.d (auto-loaded).
const apacheSetupBody = `if [ -d /etc/apache2 ]; then
  CONF="/etc/apache2/sites-available/paca-$DOMAIN.conf"
  ENABLE=a2ensite
else
  CONF="/etc/httpd/conf.d/paca-$DOMAIN.conf"
  ENABLE=""
fi
{
  echo '# Managed by Paca — do not edit by hand.'
  echo '<VirtualHost *:80>'
  echo "    ServerName $DOMAIN"
  echo "    DocumentRoot $DOCROOT"
  echo "    <Directory $DOCROOT>"
  echo '        Require all granted'
  echo '    </Directory>'
  echo '</VirtualHost>'
} > "$CONF"
if [ -n "$ENABLE" ] && command -v "$ENABLE" >/dev/null 2>&1; then
  "$ENABLE" "$(basename "$CONF")" >/dev/null 2>&1 || true
fi
if command -v apache2ctl >/dev/null 2>&1; then TEST=apache2ctl; else TEST=httpd; fi
if "$TEST" -t >/tmp/paca-apache-test.log 2>&1; then
  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet apache2 2>/dev/null; then
    systemctl reload apache2
  elif command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet httpd 2>/dev/null; then
    systemctl reload httpd
  else
    "$TEST" -k graceful
  fi
  echo RELOADED=1
else
  echo RELOADED=0
  tail -c 500 /tmp/paca-apache-test.log >&2
  exit 1
fi`

// certBotBody attempts the ACME certificate for nginx/apache targets — the
// plugin rewrites the vhost to HTTPS and reloads on its own. Caddy needs no
// attempt (its note is printed by the caddy body); the function returns a
// no-op marker line for it.
func certBotBody(kind Kind) string {
	if kind == KindCaddy {
		return ""
	}
	plugin := "nginx"
	if kind == KindApache {
		plugin = "apache"
	}
	return fmt.Sprintf(`CERT_ISSUED=0
CERT_NOTE=''
if command -v certbot >/dev/null 2>&1; then
  if certbot --%s -d "$DOMAIN" --non-interactive --agree-tos --register-unsafely-without-email --redirect >/tmp/paca-certbot.log 2>&1; then
    CERT_ISSUED=1
    CERT_NOTE=''
  else
    CERT_NOTE="$(tail -c 500 /tmp/paca-certbot.log | tr '\\n' ' ')"
  fi
else
  CERT_NOTE='certbot is not installed — install it and re-run the setup'
fi
echo "CERT_ISSUED=$CERT_ISSUED"
echo "CERT_NOTE=$CERT_NOTE"`, plugin)
}

// parseSetupOutput reads the marker lines the setup script prints.
func parseSetupOutput(out string, kind Kind) *SetupResult {
	result := &SetupResult{Kind: kind}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "RELOADED="):
			result.Reloaded = strings.TrimPrefix(line, "RELOADED=") == "1"
		case strings.HasPrefix(line, "CERT_ISSUED="):
			result.CertificateIssued = strings.TrimPrefix(line, "CERT_ISSUED=") == "1"
		case strings.HasPrefix(line, "CERT_NOTE="):
			result.CertificateNote = strings.TrimSpace(strings.TrimPrefix(line, "CERT_NOTE="))
		}
	}
	return result
}

// defaultRunner dials the target over SSH and runs the script in one exec
// session. The same trust posture as the SSH publish path: operator-
// configured host:port, host keys accepted as-is.
func defaultRunner(ctx context.Context, host string, port int, user, secret, script string) (string, string, error) {
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	authConfig := &gossh.ClientConfig{
		User:            user,
		HostKeyCallback: gossh.InsecureIgnoreHostKey(), //nolint:gosec — see the package doc
		Timeout:         30 * time.Second,
	}
	if signer, err := gossh.ParsePrivateKey([]byte(secret)); err == nil {
		authConfig.Auth = []gossh.AuthMethod{gossh.PublicKeys(signer)}
	} else if secret != "" {
		authConfig.Auth = []gossh.AuthMethod{gossh.Password(secret)}
	}

	client, err := gossh.Dial("tcp", addr, authConfig)
	if err != nil {
		return "", "", fmt.Errorf("ssh target unreachable: %w", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", "", fmt.Errorf("ssh session: %w", err)
	}
	defer session.Close()

	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr
	if err := session.Run(script); err != nil {
		return stdout.String(), stderr.String(), fmt.Errorf("ssh exec failed: %w", err)
	}
	return stdout.String(), stderr.String(), nil
}

// tailString trims an output tail for error messages.
func tailString(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 500 {
		s = s[len(s)-500:]
	}
	return s
}
