package showsql

import "testing"

func TestIsStdPackage(t *testing.T) {
	tests := []struct {
		path, module string
		want         bool
	}{
		{"fmt", "github.com/me/app", true},
		{"database/sql", "github.com/me/app", true},
		{"github.com/Masterminds/squirrel", "github.com/me/app", false},
		{"github.com/me/app/repo", "github.com/me/app", false},
		// module paths without a dot
		{"test/faq_questions", "test", false},
		{"test", "test", false},
		{"fmt", "test", true},
		{"testing", "test", true}, // a std package with the module name as a prefix
	}

	for _, tt := range tests {
		if got := isStdPackage(tt.path, tt.module); got != tt.want {
			t.Errorf("isStdPackage(%q, %q) = %v, want %v", tt.path, tt.module, got, tt.want)
		}
	}
}

func TestLooksLikeSQL(t *testing.T) {
	tests := map[string]bool{
		"SELECT * FROM t":           true,
		"  update users set x = 1":  true,
		"\n\tWITH t AS (SELECT 1)":  true,
		"DELETE FROM t WHERE id=$1": true,
		"select failed":             true, // only the first word is checked
		"users.select":              false,
		"selection":                 false,
		"str1":                      false,
		"":                          false,
	}

	for s, want := range tests {
		if got := looksLikeSQL(s); got != want {
			t.Errorf("looksLikeSQL(%q) = %v, want %v", s, got, want)
		}
	}
}
