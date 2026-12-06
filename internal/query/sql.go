package query

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ErrSQLOff is returned by SQL, and by the sql tool, unless Options.AllowSQL is set.
var ErrSQLOff = errors.New("free-form queries are turned off; turn them on in sully's settings first")

// Limits for SQL.
const (
	DefaultSQLRows = 100
	// maxCell is the most bytes of one text value SQL returns; longer values are cut and end in "…".
	maxCell = 4000
)

// SQL runs one read-only query that a person or a model wrote, and returns its column names and rows.
// It is off unless Options.AllowSQL is set.
//
// The statement must be a single SELECT (or WITH ... SELECT). Anything that could change the index or
// reach outside it is refused before it runs, and the handle is read-only in any case. At most maxRows
// rows come back (100 when maxRows is 0, never more than 1000), the query is stopped after
// Options.SQLTimeout, and binary values are returned as "(N bytes)".
//
// Unlike every other method, a free-form query sees all of the index's tables as they are: it is not
// limited to accounts that are turned on, and it also sees mail that left its folder and was put aside
// under "(elsewhere)". The index never holds body text, so neither can a result.
func (e *Engine) SQL(ctx context.Context, selectStmt string, maxRows int) (cols []string, rows [][]any, err error) {
	if !e.opts.AllowSQL {
		return nil, nil, ErrSQLOff
	}
	stmt, err := checkSelect(selectStmt)
	if err != nil {
		return nil, nil, err
	}
	if maxRows <= 0 {
		maxRows = DefaultSQLRows
	}
	return e.runSelect(ctx, stmt, min(maxRows, maxLimit))
}

// runSelect runs a statement that checkSelect has passed, with the time limit and the row cap.
func (e *Engine) runSelect(ctx context.Context, stmt string, maxRows int) ([]string, [][]any, error) {
	caller := ctx
	ctx, cancel := context.WithTimeout(ctx, e.opts.SQLTimeout)
	defer cancel()
	fail := func(err error) ([]string, [][]any, error) {
		if caller.Err() != nil {
			return nil, nil, fmt.Errorf("the query was stopped: %w", caller.Err())
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, nil, fmt.Errorf("the query took longer than %s and was stopped; make it narrower", e.opts.SQLTimeout)
		}
		return nil, nil, fmt.Errorf("the query did not run: %w", err)
	}
	result, err := e.ro.QueryContext(ctx, stmt)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = result.Close() }()
	cols, err := result.Columns()
	if err != nil {
		return fail(err)
	}
	rows := [][]any{}
	for len(rows) < maxRows && result.Next() {
		values := make([]any, len(cols))
		targets := make([]any, len(cols))
		for i := range values {
			targets[i] = &values[i]
		}
		if err := result.Scan(targets...); err != nil {
			return fail(err)
		}
		for i, v := range values {
			values[i] = plainValue(v)
		}
		rows = append(rows, values)
	}
	if err := result.Err(); err != nil {
		return fail(err)
	}
	return cols, rows, nil
}

// plainValue turns what the database returned into something safe to print and to send as JSON.
func plainValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return fmt.Sprintf("(%d bytes)", len(x))
	case string:
		if len(x) > maxCell {
			cut := maxCell
			for cut > 0 && !utf8.RuneStart(x[cut]) {
				cut--
			}
			return x[:cut] + "…"
		}
		return x
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	default:
		return v
	}
}

// refusedWords may not appear anywhere in a free-form query outside a quoted text value: statements
// that write, statements that reach other files, and settings. They are refused even where SQLite would
// read them as a column name; put such a name in a text value or pick another.
var refusedWords = map[string]string{
	"insert": "changes the index", "update": "changes the index", "delete": "changes the index", "into": "changes the index",
	"create": "changes the index", "drop": "changes the index", "alter": "changes the index",
	"vacuum": "rewrites the index", "reindex": "rewrites the index", "analyze": "rewrites the index",
	"attach": "opens another file", "detach": "opens another file", "load_extension": "loads other code",
	"pragma": "changes settings", "begin": "starts a transaction", "commit": "ends a transaction", "rollback": "ends a transaction",
	"savepoint": "starts a transaction", "release": "ends a transaction",
}

// checkSelect decides whether a free-form query may run, and returns it without its closing ";".
//
// It reads the statement the way SQLite does, just far enough to know what is a quoted text value
// ('...'), what is a quoted name ("...", `...`, [...]) and what is neither. Outside quotes, a ";", a
// comment or a refused word ends it. Quoted names are checked for refused words too, because SQLite
// lets a quoted name stand for a function.
func checkSelect(stmt string) (string, error) {
	stmt = strings.TrimSpace(stmt)
	stmt = strings.TrimSpace(strings.TrimSuffix(stmt, ";"))
	if stmt == "" {
		return "", errors.New("the query is empty; write one SELECT")
	}
	if !utf8.ValidString(stmt) {
		return "", errors.New("the query is not readable text")
	}
	for i := 0; i < len(stmt); i++ {
		if c := stmt[i]; c < ' ' && c != '\t' && c != '\n' && c != '\r' {
			return "", errors.New("the query has a character that cannot be typed; remove it")
		}
	}
	var code strings.Builder // the statement with text values blanked and quoted names unquoted
	for i := 0; i < len(stmt); {
		c := stmt[i]
		switch {
		case c == '\'' || c == '"' || c == '`' || c == '[':
			closer := c
			if c == '[' {
				closer = ']'
			}
			end, ok := quotedEnd(stmt, i+1, closer, c != '[')
			if !ok {
				return "", errors.New("the query has a quote that is never closed")
			}
			code.WriteByte(' ')
			if c != '\'' {
				code.WriteString(stmt[i+1 : end])
			}
			code.WriteByte(' ')
			i = end + 1
		case c == ';':
			return "", errors.New("only one query at a time: remove the \";\" and what follows it")
		case c == '-' && i+1 < len(stmt) && stmt[i+1] == '-', c == '/' && i+1 < len(stmt) && stmt[i+1] == '*':
			return "", errors.New("comments are not allowed in a query; remove the \"--\" or \"/*\"")
		default:
			code.WriteByte(c)
			i++
		}
	}
	words := strings.FieldsFunc(strings.ToLower(code.String()), func(r rune) bool {
		return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	bare := strings.TrimSpace(strings.ToLower(stmt))
	if !startsWithWord(bare, "select") && !startsWithWord(bare, "with") {
		return "", errors.New("a query must start with SELECT (or WITH ... SELECT); nothing else is allowed")
	}
	for _, word := range words {
		if why, refused := refusedWords[word]; refused {
			return "", fmt.Errorf("a query may only read: %q %s and is not allowed", word, why)
		}
		if strings.HasPrefix(word, "pragma_") {
			return "", fmt.Errorf("a query may only read mail data: %q reads settings and is not allowed", word)
		}
	}
	if !replaceIsAFunction(strings.ToLower(code.String())) {
		return "", errors.New("a query may only read: \"replace\" changes the index and is not allowed (the replace(...) function is fine)")
	}
	return stmt, nil
}

// quotedEnd returns the index of the quote that closes a quoted run starting at start. With doubling, a
// doubled closer (” or "") is part of the run, as in SQLite.
func quotedEnd(s string, start int, closer byte, doubling bool) (int, bool) {
	for i := start; i < len(s); i++ {
		if s[i] != closer {
			continue
		}
		if doubling && i+1 < len(s) && s[i+1] == closer {
			i++
			continue
		}
		return i, true
	}
	return 0, false
}

// startsWithWord reports whether s begins with word and the word ends there.
func startsWithWord(s, word string) bool {
	if !strings.HasPrefix(s, word) {
		return false
	}
	if len(s) == len(word) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[len(word):])
	return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

// replaceIsAFunction reports whether every "replace" in the (lowercased) code is the function
// replace(...) and never the statement REPLACE.
func replaceIsAFunction(code string) bool {
	for from := 0; ; {
		i := strings.Index(code[from:], "replace")
		if i < 0 {
			return true
		}
		start := from + i
		end := start + len("replace")
		from = end
		// Part of a longer name ("replacement", "to_replace")? Then it is not the word.
		if start > 0 && isWordByte(code[start-1]) || end < len(code) && isWordByte(code[end]) {
			continue
		}
		if !strings.HasPrefix(strings.TrimLeft(code[end:], " \t\r\n"), "(") {
			return false
		}
	}
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 0x80
}
