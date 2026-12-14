// Package sqlguard decides whether a statement an agent asked to run may be
// sent to an external data connection.
//
// The real guard is the dedicated read-only account the administrator creates
// on the target server (see internal/platform/sqlsource); this package is the
// second line of defense, so a bug or a prompt-injected agent cannot turn the
// sql_* tools into a write path. It is a small hand-written lexer rather than
// a parser: it only needs to know which words are real SQL words and which sit
// inside strings, comments or quoted identifiers.
//
// The rules it enforces:
//
//   - exactly one statement; a single trailing semicolon is tolerated;
//   - the statement starts with SELECT, WITH, SHOW or EXPLAIN;
//   - no write or administrative keyword anywhere, including inside a CTE —
//     WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d is valid PostgreSQL;
//   - no MySQL executable comment (/*! ... */), which the server runs even
//     though it looks like a comment to every lexer;
//   - balanced quotes, brackets, parentheses and dollar quotes.
//
// What it deliberately does not do: understand the dialect. A statement that
// passes here can still be rejected by the server, and the server's message is
// what the agent then sees.
//
// Two readability choices in the lexer are deliberate. Backslash is not an
// escape inside single quotes, even though MySQL honours it by default: reading
// E'\'; DELETE ...' the strict way ends the string early, so the DELETE is
// seen and refused — the fail-closed direction. And MySQL's '#' line comment is
// not recognised at all, because PostgreSQL and SQL Server treat '#' as an
// operator, so text after it would be code the guard never looked at.
package sqlguard

import (
	"errors"
	"fmt"
	"strings"
)

// MaxQueryLength bounds the statement text itself. Everything past it is a
// paste accident, not a query an agent needs.
const MaxQueryLength = 20000

// Refusals. Callers wrap them in their own domain error and show the text to
// the agent, so every message says what to do instead of only what failed.
var (
	ErrEmpty              = errors.New("sqlguard: the statement is empty")
	ErrTooLong            = fmt.Errorf("sqlguard: the statement is longer than %d characters", MaxQueryLength)
	ErrUnterminated       = errors.New("sqlguard: a comment, string or quoted identifier is not closed")
	ErrUnbalanced         = errors.New("sqlguard: the parentheses are not balanced")
	ErrMultipleStatements = errors.New("sqlguard: exactly one statement is allowed")
	ErrNotReadOnly        = errors.New("sqlguard: the statement must start with SELECT, WITH, SHOW or EXPLAIN")
	ErrForbiddenKeyword   = errors.New("sqlguard: the statement uses a keyword that is not allowed in a read-only query")
	ErrExecutableComment  = errors.New("sqlguard: MySQL executable comments (/*! ... */) are not allowed")
)

// ForbiddenError names the keyword that made a statement unacceptable, so the
// agent learns which word to remove instead of guessing.
type ForbiddenError struct {
	Word string
}

// Error implements error.
func (e *ForbiddenError) Error() string {
	return fmt.Sprintf("sqlguard: %s is not allowed in a read-only query", e.Word)
}

// Is lets errors.Is(err, ErrForbiddenKeyword) match a ForbiddenError.
func (e *ForbiddenError) Is(target error) bool { return target == ErrForbiddenKeyword }

// Statement is a validated statement.
type Statement struct {
	// SQL is the statement as the agent wrote it, trimmed, without the
	// trailing semicolon. Comments are left in place: they are inert for
	// every accepted statement (the executable kind is refused above).
	SQL string
	// Verb is the statement's first word, upper-cased.
	Verb string
	// Wrappable reports whether SQL can be used as a derived table —
	// SELECT * FROM (SQL) AS interstorm_query LIMIT n — which is how the row cap
	// reaches the server instead of only the reader. A statement that already
	// bounds itself with LIMIT/OFFSET/FETCH/TOP, and anything that is not a
	// plain SELECT (WITH, SHOW, EXPLAIN), is not wrapped.
	Wrappable bool
}

// readVerbs are the statements the tools accept. SHOW and EXPLAIN are reads in
// every supported dialect that has them.
var readVerbs = map[string]bool{
	"SELECT":  true,
	"WITH":    true,
	"SHOW":    true,
	"EXPLAIN": true,
}

// forbiddenWords are the words that make a statement a write, a DDL change, a
// transaction control or a server-side administration call. They are refused
// at any parenthesis depth, because a CTE can wrap a write.
//
// SET, USE and ANALYZE are deliberately absent: SET appears in GROUPING SETS,
// ANALYZE in EXPLAIN ANALYZE, and neither can write on its own. A bare
// `SET x = 1` is refused anyway by the verb whitelist.
var forbiddenWords = map[string]bool{
	"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "UPSERT": true,
	"REPLACE": true, "TRUNCATE": true, "CREATE": true, "ALTER": true, "DROP": true,
	"RENAME": true, "GRANT": true, "REVOKE": true, "CALL": true, "EXEC": true,
	"EXECUTE": true, "COPY": true, "LOAD": true, "INTO": true, "COMMENT": true,
	"VACUUM": true, "REFRESH": true, "ATTACH": true, "DETACH": true, "PRAGMA": true,
	"BEGIN": true, "COMMIT": true, "ROLLBACK": true, "SAVEPOINT": true,
	"LOCK": true, "UNLOCK": true, "SHUTDOWN": true, "KILL": true,
}

// functionWords are forbidden words that are also ordinary function names in
// at least one dialect. A word immediately followed by "(" is a call, not a
// statement keyword: REPLACE(name, 'a', 'b') is a string function, while
// REPLACE INTO t is a write. EXEC is not exempt — EXEC ('...') is SQL Server's
// dynamic SQL.
var functionWords = map[string]bool{"REPLACE": true, "INSERT": true, "TRUNCATE": true}

// topLevelBounders are the words that make a SELECT bound itself. A statement
// carrying one at depth 0 is executed as written; the reader still caps it.
var topLevelBounders = map[string]bool{"LIMIT": true, "OFFSET": true, "FETCH": true, "TOP": true}

// Validate checks query and returns the statement to send. Every refusal is
// one of the sentinels above (or a *ForbiddenError, which matches
// ErrForbiddenKeyword).
func Validate(query string) (Statement, error) {
	if len(query) > MaxQueryLength {
		return Statement{}, ErrTooLong
	}
	tokens, err := scan(query)
	if err != nil {
		return Statement{}, err
	}
	kept, cut, err := stripTerminator(tokens, len(query))
	if err != nil {
		return Statement{}, err
	}
	if len(kept) == 0 {
		return Statement{}, ErrEmpty
	}

	verb, ok := firstWord(kept)
	if !ok {
		return Statement{}, ErrNotReadOnly
	}
	if !readVerbs[verb] {
		if forbiddenWords[verb] {
			return Statement{}, &ForbiddenError{Word: verb}
		}
		return Statement{}, ErrNotReadOnly
	}

	for i, tok := range kept {
		if !tok.word {
			continue
		}
		word := strings.ToUpper(tok.text)
		if !forbiddenWords[word] {
			continue
		}
		if functionWords[word] && i+1 < len(kept) && kept[i+1].text == "(" {
			continue
		}
		return Statement{}, &ForbiddenError{Word: word}
	}

	stmt := Statement{SQL: strings.TrimSpace(query[:cut]), Verb: verb}
	if verb == "SELECT" {
		stmt.Wrappable = !hasTopLevelWord(kept, topLevelBounders)
	}
	return stmt, nil
}

// firstWord returns the upper-cased first token when it is a bare word.
func firstWord(tokens []token) (string, bool) {
	if len(tokens) == 0 || !tokens[0].word {
		return "", false
	}
	return strings.ToUpper(tokens[0].text), true
}

// hasTopLevelWord reports whether tokens hold one of words outside every
// parenthesis. A LIMIT inside a subquery does not bound the outer statement.
func hasTopLevelWord(tokens []token, words map[string]bool) bool {
	for _, tok := range tokens {
		if tok.word && tok.depth == 0 && words[strings.ToUpper(tok.text)] {
			return true
		}
	}
	return false
}

// stripTerminator accepts one optional trailing semicolon and refuses anything
// else after a semicolon. It returns the tokens without that semicolon and the
// byte offset where the statement text ends (the semicolon, or the end of the
// query when there is none).
func stripTerminator(tokens []token, queryLen int) (kept []token, cut int, err error) {
	last := -1
	for i := range tokens {
		if tokens[i].text != ";" {
			continue
		}
		if last >= 0 {
			return nil, 0, ErrMultipleStatements
		}
		last = i
	}
	if last < 0 {
		return tokens, queryLen, nil
	}
	if last != len(tokens)-1 {
		return nil, 0, ErrMultipleStatements
	}
	return tokens[:last], tokens[last].pos, nil
}

// token is one lexed fragment: a bare word, a quoted run, a punctuation mark
// or a statement terminator.
type token struct {
	text  string
	word  bool
	depth int
	pos   int
}

// scan lexes query, skipping whitespace and comments and keeping quoted runs
// as opaque single tokens.
func scan(query string) ([]token, error) {
	tokens := make([]token, 0, 32)
	depth := 0
	for i := 0; i < len(query); {
		c := query[i]
		switch {
		case isSpace(c):
			i++

		case c == '-' && i+1 < len(query) && query[i+1] == '-':
			for i < len(query) && query[i] != '\n' {
				i++
			}

		case c == '/' && i+1 < len(query) && query[i+1] == '*':
			if i+2 < len(query) && query[i+2] == '!' {
				// MySQL runs this "comment" as SQL.
				return nil, ErrExecutableComment
			}
			end := strings.Index(query[i+2:], "*/")
			if end < 0 {
				return nil, ErrUnterminated
			}
			i += 2 + end + 2

		case c == '\'' || c == '"' || c == '`':
			end, err := quotedEnd(query, i, c)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{text: query[i:end], depth: depth, pos: i})
			i = end

		case c == '[':
			end, err := quotedEnd(query, i, ']')
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{text: query[i:end], depth: depth, pos: i})
			i = end

		case c == '$':
			end, ok, err := dollarEnd(query, i)
			if err != nil {
				return nil, err
			}
			if !ok {
				tokens = append(tokens, token{text: "$", depth: depth, pos: i})
				i++
				continue
			}
			tokens = append(tokens, token{text: query[i:end], depth: depth, pos: i})
			i = end

		case c == '(':
			tokens = append(tokens, token{text: "(", depth: depth, pos: i})
			depth++
			i++

		case c == ')':
			if depth == 0 {
				return nil, ErrUnbalanced
			}
			depth--
			tokens = append(tokens, token{text: ")", depth: depth, pos: i})
			i++

		case c == ';':
			tokens = append(tokens, token{text: ";", depth: depth, pos: i})
			i++

		case isWordByte(c):
			start := i
			for i < len(query) && isWordByte(query[i]) {
				i++
			}
			tokens = append(tokens, token{text: query[start:i], word: true, depth: depth, pos: start})

		default:
			tokens = append(tokens, token{text: query[i : i+1], depth: depth, pos: i})
			i++
		}
	}
	if depth != 0 {
		return nil, ErrUnbalanced
	}
	return tokens, nil
}

// quotedEnd returns the offset just past the quoted run that starts at i, where
// close is the matching quote. A doubled close quote is an escaped quote and
// continues the run.
func quotedEnd(query string, i int, close byte) (int, error) {
	for j := i + 1; j < len(query); j++ {
		if query[j] != close {
			continue
		}
		if j+1 < len(query) && query[j+1] == close {
			j++
			continue
		}
		return j + 1, nil
	}
	return 0, ErrUnterminated
}

// dollarEnd handles PostgreSQL dollar quoting: $tag$ ... $tag$. ok is false
// when the '$' at i does not open a quoted run — a bare '$' or a positional
// placeholder such as $1.
func dollarEnd(query string, i int) (end int, ok bool, err error) {
	j := i + 1
	for j < len(query) && isWordByte(query[j]) {
		j++
	}
	if j >= len(query) || query[j] != '$' {
		return 0, false, nil
	}
	tag := query[i : j+1]
	idx := strings.Index(query[j+1:], tag)
	if idx < 0 {
		return 0, false, ErrUnterminated
	}
	return j + 1 + idx + len(tag), true, nil
}

// isSpace reports whether c is SQL whitespace.
func isSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\f', '\v':
		return true
	}
	return false
}

// isWordByte reports whether c can be part of a bare word. Bytes of 0x80 and
// above are letters in UTF-8, so a quoted-free identifier in any language is
// one word.
func isWordByte(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c >= 0x80:
		return true
	}
	return false
}
