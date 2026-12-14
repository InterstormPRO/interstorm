package sqlsource

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// ResultSet is one statement's answer. Rows are already capped and
// stringified: a SQL NULL is a nil cell, so the caller can tell "no value"
// from the empty string.
type ResultSet struct {
	Columns   []string
	Rows      [][]*string
	Truncated bool
}

// Table is one table or view a connection exposes.
type Table struct {
	Schema string
	Name   string
}

// Column is one column of a table.
type Column struct {
	Name     string
	DataType string
	Nullable bool
}

// CapStatement wraps stmt so the server itself returns at most limit+1 rows;
// the extra row is how the caller learns the answer was cut. Wrapping happens
// for a plain SELECT without its own LIMIT/OFFSET/FETCH/TOP (see
// platform/sqlguard.Statement.Wrappable).
//
// The derived-table form works on PostgreSQL and MySQL. SQL Server is never
// wrapped: a derived table there cannot hold ORDER BY, so `SELECT * FROM
// (SELECT ... ORDER BY x) q` is invalid, and breaking a perfectly good query
// to save bandwidth is not a trade this connector makes. Its rows are capped
// by the reader instead.
func CapStatement(engine, stmt string, wrappable bool, limit int) string {
	if !wrappable || limit <= 0 {
		return stmt
	}
	switch engine {
	case EnginePostgreSQL, EngineMySQL:
		// The newlines matter: a trailing "-- comment" in stmt must not
		// comment out the closing parenthesis.
		return "SELECT * FROM (\n" + stmt + "\n) AS interstorm_query LIMIT " + strconv.Itoa(limit+1)
	}
	return stmt
}

// Query runs one statement and reads at most limit rows. It does not validate
// the statement — that is platform/sqlguard's job, and the connection's
// read-only account is the real guard.
func Query(ctx context.Context, cfg Config, stmt string, limit int) (ResultSet, error) {
	if limit <= 0 {
		return ResultSet{}, fmt.Errorf("sqlsource: row limit must be positive")
	}
	db, err := Open(cfg)
	if err != nil {
		return ResultSet{}, err
	}
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, stmt)
	if err != nil {
		return ResultSet{}, fmt.Errorf("sqlsource: query: %w", err)
	}
	defer func() { _ = rows.Close() }()

	columns, err := rows.Columns()
	if err != nil {
		return ResultSet{}, fmt.Errorf("sqlsource: query columns: %w", err)
	}
	out := ResultSet{Columns: columns, Rows: make([][]*string, 0, 16)}

	// Scan into one buffer of holders; every value is converted to a string
	// right after the scan, so one buffer serves every row.
	cells := make([]any, len(columns))
	holders := make([]any, len(columns))
	for i := range cells {
		holders[i] = &cells[i]
	}
	for rows.Next() {
		if len(out.Rows) == limit {
			// One row past the cap arrived, which is all we need to know.
			out.Truncated = true
			break
		}
		if err := rows.Scan(holders...); err != nil {
			return ResultSet{}, fmt.Errorf("sqlsource: query scan: %w", err)
		}
		row := make([]*string, len(columns))
		for i, cell := range cells {
			row[i] = cellString(cell)
		}
		out.Rows = append(out.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return ResultSet{}, fmt.Errorf("sqlsource: query rows: %w", err)
	}
	return out, nil
}

// cellString renders one scanned value for the agent. Drivers hand back
// []byte for most text and numeric types, string for a few, time.Time for
// dates; everything else (int64, float64, bool) goes through fmt.
func cellString(v any) *string {
	var s string
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		s = string(t)
	case string:
		s = t
	case time.Time:
		s = t.Format(time.RFC3339Nano)
	default:
		s = fmt.Sprint(v)
	}
	return &s
}

// ListTables returns up to limit tables and views, skipping each engine's own
// catalog schemas.
func ListTables(ctx context.Context, cfg Config, limit int) ([]Table, error) {
	stmt, args, err := listTablesQuery(cfg.Engine, limit)
	if err != nil {
		return nil, err
	}
	db, err := Open(cfg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlsource: list tables: %w", err)
	}
	defer func() { _ = rows.Close() }()

	tables := make([]Table, 0, 32)
	for rows.Next() {
		var t Table
		if err := rows.Scan(&t.Schema, &t.Name); err != nil {
			return nil, fmt.Errorf("sqlsource: list tables scan: %w", err)
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlsource: list tables rows: %w", err)
	}
	return tables, nil
}

// TableColumns returns up to limit columns of one table in declaration order.
func TableColumns(ctx context.Context, cfg Config, schema, table string, limit int) ([]Column, error) {
	stmt, args, err := tableColumnsQuery(cfg.Engine, schema, table, limit)
	if err != nil {
		return nil, err
	}
	db, err := Open(cfg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlsource: table columns: %w", err)
	}
	defer func() { _ = rows.Close() }()

	columns := make([]Column, 0, 32)
	for rows.Next() {
		var (
			c        Column
			nullable string
		)
		if err := rows.Scan(&c.Name, &c.DataType, &nullable); err != nil {
			return nil, fmt.Errorf("sqlsource: table columns scan: %w", err)
		}
		c.Nullable = nullable == "YES"
		columns = append(columns, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("sqlsource: table columns rows: %w", err)
	}
	return columns, nil
}

// listTablesQuery is each engine's information_schema read. The catalog
// schemas are filtered out here rather than in the caller, because every
// engine spells them differently.
func listTablesQuery(engine string, limit int) (string, []any, error) {
	switch engine {
	case EnginePostgreSQL:
		return `SELECT table_schema, table_name FROM information_schema.tables
			WHERE table_type IN ('BASE TABLE', 'VIEW')
			  AND table_schema NOT IN ('pg_catalog', 'information_schema')
			ORDER BY table_schema, table_name LIMIT $1`, []any{limit}, nil

	case EngineMySQL:
		return `SELECT table_schema, table_name FROM information_schema.tables
			WHERE table_type IN ('BASE TABLE', 'VIEW')
			  AND table_schema NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')
			ORDER BY table_schema, table_name LIMIT ?`, []any{limit}, nil

	case EngineSQLServer:
		return `SELECT TOP (@p1) table_schema, table_name FROM information_schema.tables
			WHERE table_type IN ('BASE TABLE', 'VIEW')
			  AND table_schema NOT IN ('sys', 'INFORMATION_SCHEMA')
			ORDER BY table_schema, table_name`, []any{limit}, nil
	}
	return "", nil, fmt.Errorf("sqlsource: unsupported engine %q", engine)
}

// tableColumnsQuery is each engine's column read; ordinal_position keeps the
// answer in the order the table declares.
func tableColumnsQuery(engine, schema, table string, limit int) (string, []any, error) {
	switch engine {
	case EnginePostgreSQL:
		return `SELECT column_name, data_type, is_nullable FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = $2
			ORDER BY ordinal_position LIMIT $3`, []any{schema, table, limit}, nil

	case EngineMySQL:
		return `SELECT column_name, data_type, is_nullable FROM information_schema.columns
			WHERE table_schema = ? AND table_name = ?
			ORDER BY ordinal_position LIMIT ?`, []any{schema, table, limit}, nil

	case EngineSQLServer:
		return `SELECT TOP (@p3) column_name, data_type, is_nullable FROM information_schema.columns
			WHERE table_schema = @p1 AND table_name = @p2
			ORDER BY ordinal_position`, []any{schema, table, limit}, nil
	}
	return "", nil, fmt.Errorf("sqlsource: unsupported engine %q", engine)
}
