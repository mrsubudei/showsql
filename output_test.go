package showsql

import (
	"bytes"
	"testing"
)

func TestFormatSQL(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  string
	}{
		{
			name:  "keywords start new lines",
			query: "SELECT id, name FROM users WHERE id = $1",
			want:  "\nSELECT id, name \nFROM users \nWHERE id = $1 ",
		},
		{
			name:  "extra whitespace from a raw string",
			query: "\n\tSELECT id\n\t\tFROM users\n",
			want:  "\nSELECT id \nFROM users ",
		},
		{
			name:  "nested parentheses are indented",
			query: "SELECT * FROM t WHERE id IN ( SELECT id FROM u )",
			want:  "\nSELECT * \nFROM t \nWHERE id IN ( \n\tSELECT id \n\tFROM u \n) ",
		},
		{
			name:  "join modifiers stay with JOIN",
			query: "SELECT * FROM a LEFT JOIN b ON b.id = a.id LEFT OUTER JOIN c ON c.id = a.id INNER JOIN d ON true",
			want: "\nSELECT * \nFROM a \nLEFT JOIN b \nON b.id = a.id \nLEFT OUTER JOIN c \nON c.id = a.id " +
				"\nINNER JOIN d \nON true ",
		},
		{
			name:  "keywords and spaces inside quotes are kept",
			query: `SELECT "from" FROM t WHERE name = 'select  from where'`,
			want:  "\nSELECT \"from\" \nFROM t \nWHERE name = 'select  from where' ",
		},
		{
			name:  "escaped quote",
			query: "SELECT * FROM t WHERE c = 'it''s by design'",
			want:  "\nSELECT * \nFROM t \nWHERE c = 'it''s by design' ",
		},
		{
			name:  "newline inside a literal is kept",
			query: "SELECT * FROM t WHERE x = 'a\nb'",
			want:  "\nSELECT * \nFROM t \nWHERE x = 'a\nb' ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatSQL(tt.query); got != tt.want {
				t.Errorf("FormatSQL()\n got: %q\nwant: %q", got, tt.want)
			}
		})
	}
}

func TestQueryWriter(t *testing.T) {
	var out bytes.Buffer
	w := newQueryWriter(&out)

	// a query line split between writes, a line of the user's code, an error
	// and a last line without a newline
	chunks := []string{
		"log: starting\n" + queryMarker + `{"sql":"DELETE FROM a WHERE id = ?",`,
		`"args":"[7]"}` + "\n" + queryMarker + `{"sql":"","args":"[]","err":"boom"}` + "\n",
		"log: done",
	}
	for _, c := range chunks {
		if _, err := w.Write([]byte(c)); err != nil {
			t.Fatal(err)
		}
	}

	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}

	want := "log: starting\n" +
		"\nsql:  \nDELETE \nFROM a \nWHERE id = ? \n\nargs:  [7]\n\n" +
		"\nerr:  boom\n\n" +
		"log: done"

	if out.String() != want {
		t.Errorf("output\n--- got:\n%q\n--- want:\n%q", out.String(), want)
	}
}
