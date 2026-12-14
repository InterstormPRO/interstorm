package sqlsource

import (
	"net/url"
	"strings"
	"testing"

	mysqldrv "github.com/go-sql-driver/mysql"
)

// TestDSN_escapesPassword proves the password is carried as a DSN component,
// not spliced into a string: an @ or a / in it must survive the round trip.
// This needs no server, which is exactly why DSN is exported.
func TestDSN_escapesPassword(t *testing.T) {
	const password = "p@ss/w:rd?x&y#z"

	t.Run(EnginePostgreSQL, func(t *testing.T) {
		driver, dsn, err := DSN(Config{
			Engine: EnginePostgreSQL, Host: "db.internal", Port: 5432,
			Database: "analytics", Username: "ro", Password: password, TLSMode: "disable",
		})
		if err != nil {
			t.Fatalf("dsn: %v", err)
		}
		if driver != "pgx" {
			t.Fatalf("driver = %q, want pgx", driver)
		}
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatalf("parse %q: %v", dsn, err)
		}
		if got, ok := u.User.Password(); !ok || got != password {
			t.Fatalf("password = %q (set=%v), want %q", got, ok, password)
		}
		if u.Host != "db.internal:5432" || u.Path != "/analytics" || u.User.Username() != "ro" {
			t.Fatalf("dsn = %q, unexpected target", dsn)
		}
		if got := u.Query().Get("sslmode"); got != "disable" {
			t.Fatalf("sslmode = %q, want disable", got)
		}
	})

	t.Run(EngineSQLServer, func(t *testing.T) {
		driver, dsn, err := DSN(Config{
			Engine: EngineSQLServer, Host: "mssql.internal", Port: 1433,
			Database: "billing", Username: "ro", Password: password, TLSMode: "require",
		})
		if err != nil {
			t.Fatalf("dsn: %v", err)
		}
		if driver != "sqlserver" {
			t.Fatalf("driver = %q, want sqlserver", driver)
		}
		u, err := url.Parse(dsn)
		if err != nil {
			t.Fatalf("parse %q: %v", dsn, err)
		}
		if got, ok := u.User.Password(); !ok || got != password {
			t.Fatalf("password = %q (set=%v), want %q", got, ok, password)
		}
		q := u.Query()
		if q.Get("database") != "billing" {
			t.Fatalf("database = %q, want billing", q.Get("database"))
		}
		if q.Get("encrypt") != "true" || q.Get("TrustServerCertificate") != "true" {
			t.Fatalf("tls params = %v, want encrypt=true without certificate verification", q)
		}
	})
}

func TestDSN_MySQL(t *testing.T) {
	const password = "p@ss/w:rd?x&y#z"
	driver, dsn, err := DSN(Config{
		Engine: EngineMySQL, Host: "mysql.internal", Port: 3306,
		Database: "reports", Username: "ro", Password: password, TLSMode: "require",
	})
	if err != nil {
		t.Fatalf("dsn: %v", err)
	}
	if driver != "mysql" {
		t.Fatalf("driver = %q, want mysql", driver)
	}
	parsed, err := mysqldrv.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse %q: %v", dsn, err)
	}
	if parsed.Passwd != password {
		t.Fatalf("password = %q, want %q", parsed.Passwd, password)
	}
	if parsed.Addr != "mysql.internal:3306" || parsed.DBName != "reports" || parsed.User != "ro" {
		t.Fatalf("dsn = %q, unexpected target", dsn)
	}
	if parsed.TLSConfig != "skip-verify" {
		t.Fatalf("tls config = %q, want skip-verify for tls_mode=require", parsed.TLSConfig)
	}
}

func TestDSN_MySQLWithoutTLS(t *testing.T) {
	_, dsn, err := DSN(Config{
		Engine: EngineMySQL, Host: "mysql.internal", Port: 3306,
		Database: "reports", Username: "ro", Password: "pw", TLSMode: "disable",
	})
	if err != nil {
		t.Fatalf("dsn: %v", err)
	}
	parsed, err := mysqldrv.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("parse %q: %v", dsn, err)
	}
	if parsed.TLSConfig != "" {
		t.Fatalf("tls config = %q, want plaintext when tls_mode=disable", parsed.TLSConfig)
	}
}

func TestDSN_UnsupportedEngine(t *testing.T) {
	if _, _, err := DSN(Config{Engine: "oracle"}); err == nil {
		t.Fatal("expected an error for an unsupported engine")
	}
}

func TestTrimVersion(t *testing.T) {
	cases := map[string]string{
		"PostgreSQL 16.2 on x86_64-pc-linux-gnu":     "PostgreSQL 16.2 on x86_64-pc-linux-gnu",
		"Microsoft SQL Server 2022\r\n(C) Microsoft": "Microsoft SQL Server 2022",
		"  8.0.36-0ubuntu0.22.04.1\n":                "8.0.36-0ubuntu0.22.04.1",
	}
	for in, want := range cases {
		if got := trimVersion(in); got != want {
			t.Fatalf("trimVersion(%q) = %q, want %q", in, got, want)
		}
	}

	long := strings.Repeat("x", maxVersionLength+50)
	if got := trimVersion(long); len(got) != maxVersionLength {
		t.Fatalf("long banner = %d bytes, want it capped at %d", len(got), maxVersionLength)
	}
}
