package sqlsource

import (
	"context"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCapStatement pins the wrapping rule: only PostgreSQL and MySQL get a
// derived-table LIMIT, only a SELECT without its own bounder, and the extra
// row is what tells the caller the answer was cut.
func TestCapStatement(t *testing.T) {
	const stmt = "SELECT * FROM orders"

	if got, want := CapStatement(EnginePostgreSQL, stmt, true, 200),
		"SELECT * FROM (\nSELECT * FROM orders\n) AS interstorm_query LIMIT 201"; got != want {
		t.Fatalf("postgres wrap = %q, want %q", got, want)
	}
	if got, want := CapStatement(EngineMySQL, stmt, true, 10),
		"SELECT * FROM (\nSELECT * FROM orders\n) AS interstorm_query LIMIT 11"; got != want {
		t.Fatalf("mysql wrap = %q, want %q", got, want)
	}
	// SQL Server derived tables cannot carry ORDER BY, so it is never wrapped
	// and the reader does the capping.
	if got := CapStatement(EngineSQLServer, stmt, true, 10); got != stmt {
		t.Fatalf("sqlserver wrap = %q, want the statement unchanged", got)
	}
	if got := CapStatement(EnginePostgreSQL, stmt, false, 10); got != stmt {
		t.Fatalf("unwrappable statement = %q, want it unchanged", got)
	}
	if got := CapStatement(EnginePostgreSQL, stmt, true, 0); got != stmt {
		t.Fatalf("zero limit = %q, want the statement unchanged", got)
	}
}

// TestCellString pins how driver values reach the agent: NULL stays nil, text
// is passed through, numbers are rendered, a timestamp is RFC 3339.
func TestCellString(t *testing.T) {
	if got := cellString(nil); got != nil {
		t.Fatalf("nil cell = %v, want nil", *got)
	}
	if got := cellString([]byte("plain")); got == nil || *got != "plain" {
		t.Fatalf("[]byte cell = %v, want plain", got)
	}
	if got := cellString("sql"); got == nil || *got != "sql" {
		t.Fatalf("string cell = %v, want sql", got)
	}
	if got := cellString(int64(42)); got == nil || *got != "42" {
		t.Fatalf("int cell = %v, want 42", got)
	}
	if got := cellString(1.5); got == nil || *got != "1.5" {
		t.Fatalf("float cell = %v, want 1.5", got)
	}
	if got := cellString(true); got == nil || *got != "true" {
		t.Fatalf("bool cell = %v, want true", got)
	}
	if got := cellString(testTime()); got == nil || *got != "2026-01-02T03:04:05Z" {
		t.Fatalf("time cell = %v, want RFC 3339", got)
	}
}

// TestIntrospectionQueries keeps each dialect's placeholder style honest: a
// '$1' sent to MySQL or an '@p1' sent to PostgreSQL is a runtime error nobody
// would notice until an agent tried it.
func TestIntrospectionQueries(t *testing.T) {
	pgTables, pgArgs, err := listTablesQuery(EnginePostgreSQL, 5)
	if err != nil {
		t.Fatalf("postgres tables: %v", err)
	}
	if !strings.Contains(pgTables, "LIMIT $1") || len(pgArgs) != 1 {
		t.Fatalf("postgres tables = %q %v, want LIMIT $1", pgTables, pgArgs)
	}
	myTables, myArgs, err := listTablesQuery(EngineMySQL, 5)
	if err != nil {
		t.Fatalf("mysql tables: %v", err)
	}
	if !strings.Contains(myTables, "LIMIT ?") || len(myArgs) != 1 {
		t.Fatalf("mysql tables = %q %v, want LIMIT ?", myTables, myArgs)
	}
	msTables, msArgs, err := listTablesQuery(EngineSQLServer, 5)
	if err != nil {
		t.Fatalf("sqlserver tables: %v", err)
	}
	if !strings.Contains(msTables, "TOP (@p1)") || len(msArgs) != 1 {
		t.Fatalf("sqlserver tables = %q %v, want TOP (@p1)", msTables, msArgs)
	}

	pgCols, pgColArgs, err := tableColumnsQuery(EnginePostgreSQL, "public", "orders", 5)
	if err != nil {
		t.Fatalf("postgres columns: %v", err)
	}
	if !strings.Contains(pgCols, "table_schema = $1 AND table_name = $2") ||
		!strings.Contains(pgCols, "LIMIT $3") || len(pgColArgs) != 3 {
		t.Fatalf("postgres columns = %q %v, want $1/$2 and LIMIT $3", pgCols, pgColArgs)
	}
	msCols, msColArgs, err := tableColumnsQuery(EngineSQLServer, "dbo", "orders", 5)
	if err != nil {
		t.Fatalf("sqlserver columns: %v", err)
	}
	if !strings.Contains(msCols, "TOP (@p3)") ||
		!strings.Contains(msCols, "table_schema = @p1 AND table_name = @p2") || len(msColArgs) != 3 {
		t.Fatalf("sqlserver columns = %q %v, want @p1/@p2 and TOP (@p3)", msCols, msColArgs)
	}
	if _, _, err := listTablesQuery("oracle", 5); err == nil {
		t.Fatal("expected an error for an unsupported engine")
	}
}

// TestQueryLivePostgres exercises the real driver path against the disposable
// server the phase-5 script starts: the row cap and its Truncated flag, NULL
// cells, and both introspection reads.
func TestQueryLivePostgres(t *testing.T) {
	cfg := liveConfig(t)
	ctx := context.Background()

	db, err := Open(cfg)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()

	const table = "interstorm_sqlsource_probe"
	if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS `+table); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE `+table+` (id int NOT NULL, label text NOT NULL, note text)`); err != nil {
		t.Fatalf("create: %v", err)
	}
	defer func() { _, _ = db.ExecContext(ctx, `DROP TABLE `+table) }()
	if _, err := db.ExecContext(ctx, `INSERT INTO `+table+`
		VALUES (1, 'a', NULL), (2, 'b', 'x'), (3, 'c', NULL), (4, 'd', 'y'), (5, 'e', 'z')`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	stmt := "SELECT id, label, note FROM " + table + " ORDER BY id"
	capped := CapStatement(EnginePostgreSQL, stmt, true, 3)
	res, err := Query(ctx, cfg, capped, 3)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if len(res.Columns) != 3 || res.Columns[2] != "note" {
		t.Fatalf("columns = %v, want id, label, note", res.Columns)
	}
	if len(res.Rows) != 3 || !res.Truncated {
		t.Fatalf("rows = %d truncated = %v, want 3 and truncated", len(res.Rows), res.Truncated)
	}
	if *res.Rows[0][0] != "1" || *res.Rows[0][1] != "a" || res.Rows[0][2] != nil {
		t.Fatalf("first row = %v, want 1/a/NULL", res.Rows[0])
	}
	if *res.Rows[1][2] != "x" {
		t.Fatalf("second row note = %v, want x", res.Rows[1][2])
	}

	// Exactly the limit is not truncation.
	exact, err := Query(ctx, cfg, stmt, 5)
	if err != nil {
		t.Fatalf("query exact: %v", err)
	}
	if len(exact.Rows) != 5 || exact.Truncated {
		t.Fatalf("rows = %d truncated = %v, want 5 and not truncated", len(exact.Rows), exact.Truncated)
	}

	// A statement the server rejects comes back as an error carrying its own
	// diagnostic.
	if _, err := Query(ctx, cfg, "SELECT * FROM interstorm_sqlsource_missing", 10); err == nil {
		t.Fatal("expected an error for a missing table")
	}

	tables, err := ListTables(ctx, cfg, 500)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	found := false
	for _, tbl := range tables {
		if tbl.Name == table {
			found = true
			if tbl.Schema != "public" {
				t.Fatalf("schema = %q, want public", tbl.Schema)
			}
		}
		if strings.HasPrefix(tbl.Schema, "pg_") {
			t.Fatalf("catalog schema %q leaked into the table list", tbl.Schema)
		}
	}
	if !found {
		t.Fatalf("%s is missing from the table list", table)
	}

	columns, err := TableColumns(ctx, cfg, "public", table, 500)
	if err != nil {
		t.Fatalf("table columns: %v", err)
	}
	if len(columns) != 3 || columns[0].Name != "id" || columns[2].Name != "note" {
		t.Fatalf("columns = %+v, want id, label, note", columns)
	}
	if columns[0].Nullable || !columns[2].Nullable {
		t.Fatalf("columns = %+v, want id NOT NULL and note nullable", columns)
	}
	if columns[0].DataType == "" {
		t.Fatalf("column %+v has no data type", columns[0])
	}
}

// liveConfig builds a Config from INTERSTORM_TEST_PG_DSN, or skips the test.
func liveConfig(t *testing.T) Config {
	t.Helper()
	raw := os.Getenv("INTERSTORM_TEST_PG_DSN")
	if raw == "" {
		t.Skip("INTERSTORM_TEST_PG_DSN is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse INTERSTORM_TEST_PG_DSN: %v", err)
	}
	host, portText, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatalf("INTERSTORM_TEST_PG_DSN host %q: %v", u.Host, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("INTERSTORM_TEST_PG_DSN port %q: %v", portText, err)
	}
	password := ""
	if u.User != nil {
		password, _ = u.User.Password()
	}
	return Config{
		Engine:   EnginePostgreSQL,
		Host:     host,
		Port:     port,
		Database: strings.TrimPrefix(u.Path, "/"),
		Username: u.User.Username(),
		Password: password,
		TLSMode:  "disable",
	}
}

// testTime is the fixed timestamp the cell test formats.
func testTime() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}
