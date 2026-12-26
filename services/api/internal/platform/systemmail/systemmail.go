// Package systemmail sends the installation's own transactional mail over
// SMTP: error reports and their test letter. It is deliberately smaller than
// platform/mailbox — no IMAP, no mailbox row, no OAuth — because the report
// module only ever needs an outbound SMTP submission with a username and
// password.
package systemmail

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/InterstormPRO/interstorm/services/api/internal/platform/mailbox"
	"github.com/InterstormPRO/interstorm/services/api/internal/platform/netguard"
)

// DefaultTimeout bounds one SMTP command round trip when Config.Timeout is zero.
const DefaultTimeout = 30 * time.Second

// ImplicitTLSPort is the port where SMTP expects TLS from the first byte
// rather than after STARTTLS.
const ImplicitTLSPort = 465

// Config describes one outbound SMTP server.
type Config struct {
	Host                string
	Port                int
	Username            string
	Password            string
	From                string
	FromName            string
	Timeout             time.Duration
	AllowedPrivateHosts *netguard.PrivateHosts
	// Dial overrides how the socket is opened. nil means the netguard dialer,
	// which refuses private addresses unless the host is on the allowlist.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
	// TLSConfig overrides the TLS settings. nil means a verified connection
	// to Config.Host.
	TLSConfig *tls.Config
}

// Message is one letter to send.
type Message struct {
	To      []mailbox.Address
	Subject string
	Text    string
}

// Send opens one SMTP session, submits the letter and closes the session.
func Send(ctx context.Context, cfg Config, msg Message) error {
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return fmt.Errorf("systemmail: SMTP host is empty")
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return fmt.Errorf("systemmail: invalid SMTP port %d", cfg.Port)
	}
	raw, err := mailbox.BuildMessage(mailbox.OutboundMessage{
		From:     cfg.From,
		FromName: cfg.FromName,
		To:       msg.To,
		Subject:  msg.Subject,
		Text:     msg.Text,
	})
	if err != nil {
		return fmt.Errorf("systemmail: build message: %w", err)
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	if timeout <= 0 {
		return fmt.Errorf("systemmail: the pass is already out of time")
	}

	addr := net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	rawConn, err := dial(ctx, cfg, addr)
	if err != nil {
		return fmt.Errorf("systemmail: connect to %s: %w", addr, err)
	}
	// A context cancel while the server is silent has to close the socket:
	// go-smtp reads the greeting under its own long timeout.
	stopClose := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer stopClose()
	if err := rawConn.SetDeadline(time.Now().Add(timeout)); err != nil {
		_ = rawConn.Close()
		return fmt.Errorf("systemmail: connect to %s: %w", addr, err)
	}

	var conn *smtp.Client
	if cfg.Port == ImplicitTLSPort {
		tlsConn := tls.Client(rawConn, tlsConfig(cfg, host))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			return fmt.Errorf("systemmail: TLS handshake with %s: %w", addr, err)
		}
		conn = smtp.NewClient(tlsConn)
		if err := conn.Hello(helloName(cfg.From)); err != nil {
			_ = rawConn.Close()
			return fmt.Errorf("systemmail: handshake with %s: %w", addr, err)
		}
	} else {
		conn, err = smtp.NewClientStartTLS(rawConn, tlsConfig(cfg, host))
		if err != nil {
			_ = rawConn.Close()
			return fmt.Errorf("systemmail: handshake with %s: %w", addr, err)
		}
	}
	// Clear the handshake deadline: go-smtp bounds later commands through
	// CommandTimeout.
	_ = rawConn.SetDeadline(time.Time{})
	defer func() { _ = conn.Quit() }()
	conn.CommandTimeout = timeout

	if cfg.Username != "" {
		if err := authenticate(conn, cfg, host); err != nil {
			return fmt.Errorf("systemmail: authenticate at %s: %w", addr, err)
		}
	}
	recipients := make([]string, 0, len(msg.To))
	for _, to := range msg.To {
		recipients = append(recipients, to.Addr)
	}
	if len(recipients) == 0 {
		return fmt.Errorf("systemmail: the letter has no recipient")
	}
	if err := conn.SendMail(cfg.From, recipients, bytes.NewReader(raw)); err != nil {
		return fmt.Errorf("systemmail: %s refused the letter: %w", addr, err)
	}
	return nil
}

// authenticate proves who the session is, preferring PLAIN and falling back
// to LOGIN for servers that only offer the older mechanism.
func authenticate(conn *smtp.Client, cfg Config, host string) error {
	switch {
	case conn.SupportsAuth(sasl.Plain):
		// The empty identity is right for a system sender: SASL's
		// authorization id is a delegate's name, and the report module is not.
		return conn.Auth(sasl.NewPlainClient("", cfg.Username, cfg.Password))
	case conn.SupportsAuth(sasl.Login):
		return conn.Auth(sasl.NewLoginClient(cfg.Username, cfg.Password))
	default:
		return fmt.Errorf("%s offers neither PLAIN nor LOGIN authentication", host)
	}
}

// dial connects, honouring the operator's private-host list. A self-hosted
// SMTP relay on the same network is a legitimate destination, so the guard
// stays on and the exception is an explicit configuration line.
func dial(ctx context.Context, cfg Config, addr string) (net.Conn, error) {
	if cfg.Dial != nil {
		return cfg.Dial(ctx, "tcp", addr)
	}
	if cfg.AllowedPrivateHosts.Empty() {
		return netguard.SafeDialContext(ctx, "tcp", addr)
	}
	ctx = netguard.WithAllowedPrivateHosts(ctx, cfg.AllowedPrivateHosts)
	return netguard.SafeDialContextWithPrivateHosts(cfg.AllowedPrivateHosts)(ctx, "tcp", addr)
}

// tlsConfig returns the settings for a connection to host. A nil override
// means a verified connection; tests inject their own for a self-signed fake.
func tlsConfig(cfg Config, host string) *tls.Config {
	if cfg.TLSConfig != nil {
		return cfg.TLSConfig
	}
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

// helloName is the host a session introduces itself as.
func helloName(from string) string {
	if _, domain, found := strings.Cut(from, "@"); found && domain != "" {
		return domain
	}
	return "interstorm.local"
}
