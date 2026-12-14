package sqlguard

import (
	"errors"
	"strings"
	"testing"
)

// TestValidateAccepts pins the statements the tools must keep working: the
// four read verbs, words that only look dangerous inside strings and quoted
// identifiers, and the function spellings of REPLACE/INSERT/TRUNCATE.
func TestValidateAccepts(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		wantVerb  string
		wantSQL   string
		wrappable bool
	}{
		{
			name:      "plain select",
			query:     "SELECT 1",
			wantVerb:  "SELECT",
			wantSQL:   "SELECT 1",
			wrappable: true,
		},
		{
			name:      "lower case, trailing terminator, padding",
			query:     "  select * from t;  ",
			wantVerb:  "SELECT",
			wantSQL:   "select * from t",
			wrappable: true,
		},
		{
			name:      "forbidden word inside a string",
			query:     "SELECT * FROM t WHERE name = 'delete from t'",
			wantVerb:  "SELECT",
			wantSQL:   "SELECT * FROM t WHERE name = 'delete from t'",
			wrappable: true,
		},
		{
			name:      "forbidden word as a quoted identifier",
			query:     `SELECT "delete" FROM t`,
			wantVerb:  "SELECT",
			wantSQL:   `SELECT "delete" FROM t`,
			wrappable: true,
		},
		{
			name:      "postgres dollar quoting",
			query:     "SELECT $$delete$$",
			wantVerb:  "SELECT",
			wantSQL:   "SELECT $$delete$$",
			wrappable: true,
		},
		{
			name:      "with is a read but is not wrapped",
			query:     "WITH x AS (SELECT 1) SELECT * FROM x",
			wantVerb:  "WITH",
			wantSQL:   "WITH x AS (SELECT 1) SELECT * FROM x",
			wrappable: false,
		},
		{
			name:     "show",
			query:    "SHOW TABLES",
			wantVerb: "SHOW",
			wantSQL:  "SHOW TABLES",
		},
		{
			name:     "explain analyze",
			query:    "EXPLAIN ANALYZE SELECT 1",
			wantVerb: "EXPLAIN",
			wantSQL:  "EXPLAIN ANALYZE SELECT 1",
		},
		{
			name:      "mysql replace is a function",
			query:     "SELECT REPLACE(name, 'a', 'b') FROM t",
			wantVerb:  "SELECT",
			wantSQL:   "SELECT REPLACE(name, 'a', 'b') FROM t",
			wrappable: true,
		},
		{
			name:      "a limit inside a subquery does not bound the outer one",
			query:     "SELECT * FROM (SELECT 1 LIMIT 1) x",
			wantVerb:  "SELECT",
			wantSQL:   "SELECT * FROM (SELECT 1 LIMIT 1) x",
			wrappable: true,
		},
		{
			name:      "comments are inert and kept",
			query:     "SELECT /*+ hint */ 1 -- done",
			wantVerb:  "SELECT",
			wantSQL:   "SELECT /*+ hint */ 1 -- done",
			wrappable: true,
		},
		{
			name:      "text after the terminator is a comment, not code",
			query:     "SELECT 1;\n-- done",
			wantVerb:  "SELECT",
			wantSQL:   "SELECT 1",
			wrappable: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stmt, err := Validate(tc.query)
			if err != nil {
				t.Fatalf("Validate(%q) = %v, want no error", tc.query, err)
			}
			if stmt.Verb != tc.wantVerb {
				t.Fatalf("Verb = %q, want %q", stmt.Verb, tc.wantVerb)
			}
			if stmt.SQL != tc.wantSQL {
				t.Fatalf("SQL = %q, want %q", stmt.SQL, tc.wantSQL)
			}
			if stmt.Wrappable != tc.wrappable {
				t.Fatalf("Wrappable = %v, want %v", stmt.Wrappable, tc.wrappable)
			}
		})
	}
}

// TestValidateRefuses pins the refusals, including the ways a write could hide
// from a naive grep: inside a CTE, behind an INTO, or in a MySQL executable
// comment.
func TestValidateRefuses(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  error
	}{
		{name: "empty", query: "", want: ErrEmpty},
		{name: "blank", query: "   \n\t", want: ErrEmpty},
		{name: "only a terminator", query: ";", want: ErrEmpty},
		{name: "too long", query: strings.Repeat("SELECT 1 ", 2500), want: ErrTooLong},
		{name: "delete", query: "DELETE FROM t", want: ErrForbiddenKeyword},
		{name: "write inside a cte", query: "WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d", want: ErrForbiddenKeyword},
		{name: "select into", query: "SELECT * INTO new_t FROM t", want: ErrForbiddenKeyword},
		{name: "select for update", query: "SELECT 1 FOR UPDATE", want: ErrForbiddenKeyword},
		{name: "truncate", query: "TRUNCATE TABLE t", want: ErrForbiddenKeyword},
		{name: "exec is never a function", query: "EXEC ('DROP TABLE t')", want: ErrForbiddenKeyword},
		{name: "two statements", query: "SELECT 1; SELECT 2", want: ErrMultipleStatements},
		{name: "trailing comma statement", query: "SELECT 1; SELECT 2;", want: ErrMultipleStatements},
		{name: "mysql executable comment", query: "SELECT 1 /*! ; DROP TABLE t */", want: ErrExecutableComment},
		{name: "unterminated string", query: "SELECT 'abc", want: ErrUnterminated},
		{name: "unterminated comment", query: "SELECT 1 /* abc", want: ErrUnterminated},
		{name: "unbalanced open", query: "SELECT (1", want: ErrUnbalanced},
		{name: "unbalanced close", query: "SELECT 1)", want: ErrUnbalanced},
		{name: "set is not a read verb", query: "SET x = 1", want: ErrNotReadOnly},
		{name: "quoting the verb does not work", query: `"SELECT" 1`, want: ErrNotReadOnly},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Validate(tc.query)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Validate(%q) = %v, want %v", tc.query, err, tc.want)
			}
		})
	}
}

// TestValidateNamesTheKeyword keeps the refusal actionable: the agent is told
// which word to remove, and the message still matches the sentinel.
func TestValidateNamesTheKeyword(t *testing.T) {
	_, err := Validate("SELECT * FROM orders FOR UPDATE")
	if !errors.Is(err, ErrForbiddenKeyword) {
		t.Fatalf("err = %v, want ErrForbiddenKeyword", err)
	}
	var forbidden *ForbiddenError
	if !errors.As(err, &forbidden) || forbidden.Word != "UPDATE" {
		t.Fatalf("err = %v, want a ForbiddenError naming UPDATE", err)
	}
	if !strings.Contains(err.Error(), "UPDATE") {
		t.Fatalf("message %q does not name the keyword", err.Error())
	}
}
