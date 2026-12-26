package showsql

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"
)

// queryMarker starts the lines with queries printed by the generated program.
const queryMarker = "\x1eshowsql:"

// queryWriter passes the output of the generated program to w, replacing
// query lines (queryMarker + JSON) with formatted queries.
type queryWriter struct {
	w   io.Writer
	buf []byte
}

func newQueryWriter(w io.Writer) *queryWriter {
	return &queryWriter{w: w}
}

func (q *queryWriter) Write(p []byte) (int, error) {
	q.buf = append(q.buf, p...)

	for {
		i := bytes.IndexByte(q.buf, '\n')
		if i < 0 {
			break
		}

		line := q.buf[:i+1]
		if err := q.writeLine(line); err != nil {
			return 0, err
		}

		q.buf = q.buf[i+1:]
	}

	return len(p), nil
}

// Flush writes the last line without a trailing newline.
func (q *queryWriter) Flush() error {
	if len(q.buf) == 0 {
		return nil
	}

	err := q.writeLine(q.buf)
	q.buf = nil

	return err
}

func (q *queryWriter) writeLine(line []byte) error {
	rest, ok := bytes.CutPrefix(line, []byte(queryMarker))
	if !ok {
		_, err := q.w.Write(line)

		return err
	}

	var record struct {
		SQL  string `json:"sql"`
		Args string `json:"args"`
		Err  string `json:"err"`
	}

	if err := json.Unmarshal(rest, &record); err != nil {
		_, err := q.w.Write(line) // not ours after all

		return err
	}

	var out string
	if record.Err != "" {
		out = fmt.Sprintf("\nerr:  %s\n\n", record.Err)
	} else {
		out = fmt.Sprintf("\nsql:  %s\n\nargs:  %s\n\n", FormatSQL(record.SQL), record.Args)
	}

	_, err := io.WriteString(q.w, out)

	return err
}

// keywords start a new line.
var keywords = map[string]struct{}{
	"SELECT": {}, "INSERT": {}, "DELETE": {}, "FROM": {}, "WHERE": {}, "GROUP": {},
	"HAVING": {}, "ORDER": {}, "LIMIT": {}, "OFFSET": {}, "RETURNING": {}, "BEGIN": {},
	"COMMIT": {}, "ROLLBACK": {}, "FOR": {}, "OVER": {}, "WITH": {}, "SET": {},
	"USING": {}, "JOIN": {}, "LEFT": {}, "RIGHT": {}, "INNER": {}, "FULL": {},
	"CROSS": {}, "NATURAL": {}, "CASE": {}, "WHEN": {}, "THEN": {}, "ELSE": {},
	"END": {}, "UNION": {}, "INTERSECT": {}, "EXCEPT": {}, "DO": {}, "SHOW": {},
	"CREATE": {}, "ALTER": {}, "DROP": {}, "TRUNCATE": {}, "ON": {}, "VALUES": {},
}

// FormatSQL pretty-prints a query: keywords start new lines, nested
// parentheses are indented with tabs.
// joinModifiers are the words before JOIN: "LEFT JOIN" stays on one line.
var joinModifiers = map[string]bool{
	"LEFT": true, "RIGHT": true, "INNER": true, "FULL": true,
	"CROSS": true, "NATURAL": true, "OUTER": true,
}

func FormatSQL(query string) string {
	var sb strings.Builder

	nestingLevel := 0
	prev := ""
	for _, word := range splitWords(query) {
		upper := strings.ToUpper(word)
		afterModifier := joinModifiers[prev] && (upper == "JOIN" || upper == "OUTER")
		prev = upper

		if _, ok := keywords[upper]; ok && !afterModifier {
			sb.WriteString("\n")
			sb.WriteString(strings.Repeat("\t", max(nestingLevel, 0)))
		}

		if word == ")" || word == ")," {
			sb.WriteString("\n")
			nestingLevel--
		}

		sb.WriteString(word)
		sb.WriteByte(' ')

		if word == "(" {
			nestingLevel++
		}
	}

	return sb.String()
}

// splitWords splits a query by whitespace. Quoted strings and identifiers
// ('a b', "Order") are kept intact: whitespace and keywords inside them are
// not touched.
func splitWords(query string) []string {
	var (
		words []string
		word  strings.Builder
		quote rune // the opening quote while inside quotes
	)

	runes := []rune(query)
	for i := 0; i < len(runes); i++ {
		r := runes[i]

		switch {
		case quote != 0:
			word.WriteRune(r)

			if r == quote {
				// a doubled quote ('it''s') is an escaped quote
				if i+1 < len(runes) && runes[i+1] == quote {
					word.WriteRune(runes[i+1])
					i++
				} else {
					quote = 0
				}
			}
		case r == '\'' || r == '"':
			quote = r
			word.WriteRune(r)
		case unicode.IsSpace(r):
			if word.Len() > 0 {
				words = append(words, word.String())
				word.Reset()
			}
		default:
			word.WriteRune(r)
		}
	}

	if word.Len() > 0 {
		words = append(words, word.String())
	}

	return words
}
