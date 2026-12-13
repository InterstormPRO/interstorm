// Package sqlsource opens connections to external SQL databases and reports
// what a server holds. It is the only place in the API that imports the three
// drivers: PostgreSQL through pgx's database/sql adapter, MySQL through
// go-sql-driver/mysql, SQL Server through microsoft/go-mssqldb.
//
// Every connection is expected to use a dedicated read-only account the
// administrator created on that server. That account is the real guard;
// platform/sqlguard and the row cap below are the second line, so a mistake in
// one of them cannot become a write or a full-table dump. TLS is "disable" or
// "require" only — "require" encrypts without verifying the server
// certificate, matching PostgreSQL's sslmode=require, because this build has
// no way to supply a CA bundle.
package sqlsource

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	// The three drivers register themselves under the names DSN returns.
	mysqldrv "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/microsoft/go-mssqldb"
)

// Engine names mirror sqlconndom.Engine. The package takes plain strings so it
// does not import the domain: the service converts at the call.
const (
	EnginePostgreSQL = "postgresql"
	EngineMySQL      = "mysql"
	EngineSQLServer  = "sqlserver"

	// dialTimeout bounds the TCP/TLS handshake so a black-holed host fails
	// inside the caller's timeout instead of holding the whole budget.
	dialTimeout = 5 * time.Second
	// maxVersionLength keeps a server banner (SQL Server's is several lines)
	// from bloating an API response.
	maxVersionLength = 200
)

// Config is everything needed to open one connection: the stored settings
// with the password in clear.
type Config struct {
	Engine   string
	Host     string
	Port     int
	Database string
	Username string
	Password string
	TLSMode  string
}

// ServerInfo is what a successful probe learned about the server.
type ServerInfo struct {
	Version string
}

// tlsRequired reports whether the config asks for an encrypted link. Any
// other value (including the empty one) means unencrypted: the stored column
// carries a CHECK, so anything unexpected is a bug upstream, not operator
// input.
func (c Config) tlsRequired() bool { return c.TLSMode == "require" }

// address is host:port in the form every driver wants.
func (c Config) address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// DSN returns the driver name and its data source name for cfg. It is
// exported for the unit tests: building a DSN needs no server, and the
// escaping of a password (an @ or a / in it) is exactly what a test can pin
// down without a database.
func DSN(cfg Config) (driver, dsn string, err error) {
	switch cfg.Engine {
	case EnginePostgreSQL:
		u := &url.URL{
			Scheme: "postgres",
			Host:   cfg.address(),
			Path:   "/" + cfg.Database,
		}
		u.User = url.UserPassword(cfg.Username, cfg.Password)
		q := url.Values{}
		if cfg.tlsRequired() {
			q.Set("sslmode", "require")
		} else {
			q.Set("sslmode", "disable")
		}
		// connect_timeout is in seconds; see dialTimeout.
		q.Set("connect_timeout", strconv.Itoa(int(dialTimeout.Seconds())))
		q.Set("application_name", "interstorm-sql-connector")
		u.RawQuery = q.Encode()
		return "pgx", u.String(), nil

	case EngineMySQL:
		mc := mysqldrv.NewConfig()
		mc.User = cfg.Username
		mc.Passwd = cfg.Password
		mc.Net = "tcp"
		mc.Addr = cfg.address()
		mc.DBName = cfg.Database
		mc.Timeout = dialTimeout
		mc.AllowNativePasswords = true
		if cfg.tlsRequired() {
			// skip-verify encrypts without checking the certificate —
			// the same promise as sslmode=require above.
			mc.TLSConfig = "skip-verify"
		}
		return "mysql", mc.FormatDSN(), nil

	case EngineSQLServer:
		u := &url.URL{
			Scheme: "sqlserver",
			Host:   cfg.address(),
		}
		u.User = url.UserPassword(cfg.Username, cfg.Password)
		q := url.Values{}
		q.Set("database", cfg.Database)
		q.Set("dial timeout", strconv.Itoa(int(dialTimeout.Seconds())))
		if cfg.tlsRequired() {
			q.Set("encrypt", "true")
			q.Set("TrustServerCertificate", "true")
		} else {
			q.Set("encrypt", "disable")
		}
		u.RawQuery = q.Encode()
		return "sqlserver", u.String(), nil
	}
	return "", "", fmt.Errorf("sqlsource: unsupported engine %q", cfg.Engine)
}

// Open returns a pool for cfg. The caller closes it. The pool is deliberately
// tiny: a data-connector call is one short-lived query, and an agent that
// fans out must not hold a hundred server connections.
func Open(cfg Config) (*sql.DB, error) {
	driver, dsn, err := DSN(cfg)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("sqlsource: open %s: %w", cfg.Engine, err)
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(time.Minute)
	return db, nil
}

// Probe verifies that cfg reaches a server and returns its version banner. A
// server that refuses, times out or cannot be reached is an error whose text
// is the driver's own diagnostic — the admin page shows it verbatim.
func Probe(ctx context.Context, cfg Config) (ServerInfo, error) {
	db, err := Open(cfg)
	if err != nil {
		return ServerInfo{}, err
	}
	defer func() { _ = db.Close() }()

	if err := db.PingContext(ctx); err != nil {
		return ServerInfo{}, fmt.Errorf("sqlsource: %s refused the connection: %w", cfg.Engine, err)
	}

	var version string
	if err := db.QueryRowContext(ctx, versionQuery(cfg.Engine)).Scan(&version); err != nil {
		// The connection works; only the diagnostic query did not. That is
		// a usable connection with an unknown banner.
		return ServerInfo{}, nil
	}
	return ServerInfo{Version: trimVersion(version)}, nil
}

// versionQuery is each engine's cheapest way to name its build.
func versionQuery(engine string) string {
	switch engine {
	case EngineMySQL:
		return "SELECT VERSION()"
	case EngineSQLServer:
		return "SELECT @@VERSION"
	default:
		return "SELECT version()"
	}
}

// trimVersion keeps the first line of a banner (SQL Server's has several) and
// caps its length.
func trimVersion(banner string) string {
	banner = strings.TrimSpace(banner)
	if i := strings.IndexAny(banner, "\r\n"); i >= 0 {
		banner = strings.TrimSpace(banner[:i])
	}
	if len(banner) > maxVersionLength {
		banner = banner[:maxVersionLength]
	}
	return banner
}
