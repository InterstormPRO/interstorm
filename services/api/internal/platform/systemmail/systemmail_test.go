package systemmail

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
)

func validMessage() Message {
	return Message{
		To:      []mailbox.Address{{Addr: "admin@example.com"}, {Addr: "ops@example.com"}},
		Subject: "Error report",
		Text:    "Something broke",
	}
}

func dialTo(addr string) func(ctx context.Context, network, target string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
}

func testTLSConfigs(t *testing.T) (server, client *tls.Config) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "smtp.example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"smtp.example.com"},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	server = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	client = &tls.Config{RootCAs: pool, ServerName: "smtp.example.com"}
	return server, client
}

// fakeSMTP is a one-connection SMTP server good enough for one submission:
// EHLO, optional STARTTLS, PLAIN/LOGIN authentication, MAIL/RCPT/DATA, QUIT.
type fakeSMTP struct {
	mechanisms  []string
	implicitTLS bool
	serverTLS   *tls.Config
	wantUser    string
	wantPass    string

	mu        sync.Mutex
	helloName string
	mechanism string
	login     string
	secret    string
	authSeen  bool
	from      string
	rcpts     []string
	data      string
	done      chan struct{}
}

func startFakeSMTP(t *testing.T, s *fakeSMTP) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	s.done = make(chan struct{})
	go s.serve(ln)
	return ln.Addr().String()
}

func (s *fakeSMTP) wait(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the fake SMTP session")
	}
}

func (s *fakeSMTP) serve(ln net.Listener) {
	defer close(s.done)
	raw, err := ln.Accept()
	if err != nil {
		return
	}
	defer func() { _ = raw.Close() }()
	conn := net.Conn(raw)
	if s.implicitTLS {
		tc := tls.Server(raw, s.serverTLS)
		if err := tc.Handshake(); err != nil {
			return
		}
		conn = tc
	}
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	write := func(line string) {
		_, _ = w.WriteString(line + "\r\n")
		_ = w.Flush()
	}
	write("220 fake ESMTP ready")
	startTLS := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO "):
			s.mu.Lock()
			s.helloName = strings.TrimSpace(line[5:])
			s.mu.Unlock()
			caps := []string{"fake"}
			if !s.implicitTLS && !startTLS {
				caps = append(caps, "STARTTLS")
			}
			if len(s.mechanisms) > 0 {
				caps = append(caps, "AUTH "+strings.Join(s.mechanisms, " "))
			}
			for i, capability := range caps {
				if i == len(caps)-1 {
					write("250 " + capability)
				} else {
					write("250-" + capability)
				}
			}
		case upper == "HELO fake":
			write("250 fake")
		case upper == "STARTTLS":
			write("220 2.0.0 Ready to start TLS")
			tc := tls.Server(conn, s.serverTLS)
			if err := tc.Handshake(); err != nil {
				return
			}
			conn = tc
			r = bufio.NewReader(conn)
			w = bufio.NewWriter(conn)
			startTLS = true
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			payload := strings.TrimSpace(line[len("AUTH PLAIN"):])
			if payload == "" {
				write("334 ")
				payload, err = r.ReadString('\n')
				if err != nil {
					return
				}
				payload = strings.TrimSpace(payload)
			}
			decoded, derr := base64.StdEncoding.DecodeString(payload)
			if derr != nil {
				write("535 5.7.8 Cannot decode")
				continue
			}
			parts := strings.Split(string(decoded), "\x00")
			var user, pass string
			if len(parts) == 3 {
				user, pass = parts[1], parts[2]
			}
			s.mu.Lock()
			s.authSeen = true
			s.mechanism = "PLAIN"
			s.login = user
			s.secret = pass
			s.mu.Unlock()
			if s.wantUser != "" && (user != s.wantUser || pass != s.wantPass) {
				write("535 5.7.8 Authentication credentials invalid")
				continue
			}
			write("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "AUTH LOGIN"):
			s.mu.Lock()
			s.authSeen = true
			s.mechanism = "LOGIN"
			s.mu.Unlock()
			// go-sasl's LOGIN client sends the username as the initial
			// response and then expects a single "Password:" challenge.
			payload := strings.TrimSpace(line[len("AUTH LOGIN"):])
			var user string
			if payload != "" {
				userBytes, _ := base64.StdEncoding.DecodeString(payload)
				user = string(userBytes)
			} else {
				write("334 VXNlcm5hbWU6")
				userLine, uerr := r.ReadString('\n')
				if uerr != nil {
					return
				}
				userBytes, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(userLine))
				user = string(userBytes)
			}
			write("334 UGFzc3dvcmQ6")
			passLine, perr := r.ReadString('\n')
			if perr != nil {
				return
			}
			passBytes, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(passLine))
			pass := string(passBytes)
			s.mu.Lock()
			s.login = user
			s.secret = pass
			s.mu.Unlock()
			if s.wantUser != "" && (user != s.wantUser || pass != s.wantPass) {
				write("535 5.7.8 Authentication credentials invalid")
				continue
			}
			write("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			s.mu.Lock()
			s.from = extractAddress(line[len("MAIL FROM:"):])
			s.mu.Unlock()
			write("250 2.1.0 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			addr := extractAddress(line[len("RCPT TO:"):])
			s.mu.Lock()
			s.rcpts = append(s.rcpts, addr)
			s.mu.Unlock()
			write("250 2.1.5 OK")
		case upper == "DATA":
			write("354 End data with <CR><LF>.<CR><LF>")
			var body strings.Builder
			for {
				dataLine, derr := r.ReadString('\n')
				if derr != nil {
					return
				}
				if strings.TrimRight(dataLine, "\r\n") == "." {
					break
				}
				body.WriteString(dataLine)
			}
			s.mu.Lock()
			s.data = body.String()
			s.mu.Unlock()
			write("250 2.0.0 OK queued")
		case upper == "RSET" || upper == "NOOP":
			write("250 OK")
		case upper == "QUIT":
			write("221 2.0.0 Bye")
			return
		default:
			write("502 5.5.2 Command not recognized")
		}
	}
}

func extractAddress(raw string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.IndexAny(raw, " \t"); idx >= 0 {
		raw = raw[:idx]
	}
	return strings.Trim(raw, "<>")
}

func TestSendRejectsInvalidConfigBeforeDialing(t *testing.T) {
	dialed := false
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = true
		return nil, errors.New("must not dial")
	}
	cases := []struct {
		name string
		cfg  Config
		msg  Message
	}{
		{
			name: "empty host",
			cfg:  Config{Host: "  ", Port: 587, From: "bot@example.com", Dial: dial},
			msg:  validMessage(),
		},
		{
			name: "port zero",
			cfg:  Config{Host: "smtp.example.com", Port: 0, From: "bot@example.com", Dial: dial},
			msg:  validMessage(),
		},
		{
			name: "port out of range",
			cfg:  Config{Host: "smtp.example.com", Port: 70000, From: "bot@example.com", Dial: dial},
			msg:  validMessage(),
		},
		{
			name: "empty from",
			cfg:  Config{Host: "smtp.example.com", Port: 587, Dial: dial},
			msg:  validMessage(),
		},
		{
			name: "no recipient",
			cfg:  Config{Host: "smtp.example.com", Port: 587, From: "bot@example.com", Dial: dial},
			msg:  Message{Subject: "Error report", Text: "Something broke"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dialed = false
			err := Send(context.Background(), tc.cfg, tc.msg)
			if err == nil {
				t.Fatal("expected an error")
			}
			if dialed {
				t.Fatalf("Send dialed despite invalid config: %v", err)
			}
		})
	}
}

func TestSendRejectsExpiredContextBeforeDialing(t *testing.T) {
	dialed := false
	cfg := Config{
		Host: "smtp.example.com", Port: 587, From: "bot@example.com",
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialed = true
			return nil, errors.New("must not dial")
		},
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	err := Send(ctx, cfg, validMessage())
	if err == nil || !strings.Contains(err.Error(), "out of time") {
		t.Fatalf("expected an out-of-time error, got %v", err)
	}
	if dialed {
		t.Fatal("Send dialed with an expired context")
	}
}

func TestSendOverStartTLSWithPlainAuth(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	server := &fakeSMTP{
		mechanisms: []string{"PLAIN", "LOGIN"},
		serverTLS:  serverTLS,
		wantUser:   "bot",
		wantPass:   "s3cret",
	}
	addr := startFakeSMTP(t, server)
	cfg := Config{
		Host:      "smtp.example.com",
		Port:      587,
		Username:  "bot",
		Password:  "s3cret",
		From:      "bot@example.com",
		FromName:  "Interstorm PRO",
		Timeout:   5 * time.Second,
		Dial:      dialTo(addr),
		TLSConfig: clientTLS,
	}
	if err := Send(context.Background(), cfg, validMessage()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	server.wait(t)

	if server.mechanism != "PLAIN" {
		t.Fatalf("expected PLAIN authentication, got %q", server.mechanism)
	}
	if server.login != "bot" || server.secret != "s3cret" {
		t.Fatalf("unexpected credentials: %q / %q", server.login, server.secret)
	}
	if server.from != "bot@example.com" {
		t.Fatalf("unexpected MAIL FROM: %q", server.from)
	}
	if len(server.rcpts) != 2 || server.rcpts[0] != "admin@example.com" || server.rcpts[1] != "ops@example.com" {
		t.Fatalf("unexpected recipients: %v", server.rcpts)
	}
	for _, want := range []string{"Error report", "Something broke", "admin@example.com", "bot@example.com"} {
		if !strings.Contains(server.data, want) {
			t.Fatalf("letter body missing %q:\n%s", want, server.data)
		}
	}
}

func TestSendOverImplicitTLSOnPort465(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	server := &fakeSMTP{
		mechanisms:  []string{"PLAIN"},
		implicitTLS: true,
		serverTLS:   serverTLS,
		wantUser:    "bot",
		wantPass:    "s3cret",
	}
	addr := startFakeSMTP(t, server)
	cfg := Config{
		Host:      "smtp.example.com",
		Port:      ImplicitTLSPort,
		Username:  "bot",
		Password:  "s3cret",
		From:      "bot@example.com",
		Timeout:   5 * time.Second,
		Dial:      dialTo(addr),
		TLSConfig: clientTLS,
	}
	if err := Send(context.Background(), cfg, validMessage()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	server.wait(t)

	if server.helloName != "example.com" {
		t.Fatalf("expected EHLO with the sender domain, got %q", server.helloName)
	}
	if !strings.Contains(server.data, "Something broke") {
		t.Fatalf("letter body missing the text:\n%s", server.data)
	}
}

func TestSendFallsBackToLoginAuth(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	server := &fakeSMTP{
		mechanisms: []string{"LOGIN"},
		serverTLS:  serverTLS,
		wantUser:   "bot",
		wantPass:   "s3cret",
	}
	addr := startFakeSMTP(t, server)
	cfg := Config{
		Host:      "smtp.example.com",
		Port:      587,
		Username:  "bot",
		Password:  "s3cret",
		From:      "bot@example.com",
		Timeout:   5 * time.Second,
		Dial:      dialTo(addr),
		TLSConfig: clientTLS,
	}
	if err := Send(context.Background(), cfg, validMessage()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	server.wait(t)

	if server.mechanism != "LOGIN" {
		t.Fatalf("expected LOGIN authentication, got %q", server.mechanism)
	}
	if server.login != "bot" || server.secret != "s3cret" {
		t.Fatalf("unexpected credentials: %q / %q", server.login, server.secret)
	}
}

func TestSendSkipsAuthWithoutUsername(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	server := &fakeSMTP{
		mechanisms: []string{"PLAIN"},
		serverTLS:  serverTLS,
	}
	addr := startFakeSMTP(t, server)
	cfg := Config{
		Host:      "smtp.example.com",
		Port:      587,
		From:      "bot@example.com",
		Timeout:   5 * time.Second,
		Dial:      dialTo(addr),
		TLSConfig: clientTLS,
	}
	if err := Send(context.Background(), cfg, validMessage()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	server.wait(t)

	if server.authSeen {
		t.Fatalf("expected no AUTH command, got %q", server.mechanism)
	}
}

func TestSendFailsWhenServerOffersNoAuth(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	server := &fakeSMTP{serverTLS: serverTLS}
	addr := startFakeSMTP(t, server)
	cfg := Config{
		Host:      "smtp.example.com",
		Port:      587,
		Username:  "bot",
		Password:  "s3cret",
		From:      "bot@example.com",
		Timeout:   5 * time.Second,
		Dial:      dialTo(addr),
		TLSConfig: clientTLS,
	}
	err := Send(context.Background(), cfg, validMessage())
	if err == nil || !strings.Contains(err.Error(), "neither PLAIN nor LOGIN") {
		t.Fatalf("expected a missing-mechanism error, got %v", err)
	}
	server.wait(t)
}

func TestSendFailsOnRejectedCredentials(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	server := &fakeSMTP{
		mechanisms: []string{"PLAIN"},
		serverTLS:  serverTLS,
		wantUser:   "bot",
		wantPass:   "right",
	}
	addr := startFakeSMTP(t, server)
	cfg := Config{
		Host:      "smtp.example.com",
		Port:      587,
		Username:  "bot",
		Password:  "wrong",
		From:      "bot@example.com",
		Timeout:   5 * time.Second,
		Dial:      dialTo(addr),
		TLSConfig: clientTLS,
	}
	err := Send(context.Background(), cfg, validMessage())
	if err == nil || !strings.Contains(err.Error(), "authenticate at") ||
		!strings.Contains(err.Error(), "Authentication credentials invalid") {
		t.Fatalf("expected an authentication error, got %v", err)
	}
	server.wait(t)
}

func TestSendWrapsDialError(t *testing.T) {
	cfg := Config{
		Host: "smtp.example.com", Port: 587, From: "bot@example.com",
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, errors.New("boom")
		},
	}
	err := Send(context.Background(), cfg, validMessage())
	if err == nil || !strings.Contains(err.Error(), "connect to smtp.example.com:587") ||
		!strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected a wrapped dial error, got %v", err)
	}
}

func TestHelloName(t *testing.T) {
	cases := map[string]string{
		"bot@example.com": "example.com",
		"no-at-sign":      "interstorm.local",
		"bot@":            "interstorm.local",
		"":                "interstorm.local",
	}
	for from, want := range cases {
		if got := helloName(from); got != want {
			t.Fatalf("helloName(%q): want %q, got %q", from, want, got)
		}
	}
}

func TestTLSConfigDefaults(t *testing.T) {
	got := tlsConfig(Config{Host: "smtp.example.com"}, "smtp.example.com")
	if got.ServerName != "smtp.example.com" {
		t.Fatalf("expected ServerName from the host, got %q", got.ServerName)
	}
	if got.MinVersion != tls.VersionTLS12 {
		t.Fatalf("expected TLS 1.2 minimum, got %d", got.MinVersion)
	}
	override := &tls.Config{ServerName: "custom"}
	if tlsConfig(Config{Host: "smtp.example.com", TLSConfig: override}, "smtp.example.com") != override {
		t.Fatal("expected the override TLS config to be returned as-is")
	}
}
