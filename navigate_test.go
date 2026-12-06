package showsql

import (
	"reflect"
	"testing"
)

func TestFlagsCommandArgs(t *testing.T) {
	tests := []struct {
		name  string
		flags Flags
		want  []string
	}{
		{name: "defaults", flags: Flags{ElemsCount: 1}, want: nil},
		{
			name: "all set",
			flags: Flags{
				KeepGenerated: true, AllIntsZero: true, AllStrsEmpty: true,
				AllboolsFalse: true, AllTimeEmpty: true, ElemsCount: 3,
				QueriesFile: "scripts/my queries.yaml",
			},
			want: []string{"-k", "-i", "-s", "-b", "-t", "-n=3", "-f='scripts/my queries.yaml'"},
		},
		{name: "zero elements", flags: Flags{ElemsCount: 0}, want: []string{"-n=0"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.flags.CommandArgs(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CommandArgs() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	tests := map[string]string{
		"internal/repo/store.go": "internal/repo/store.go",
		"UserRepo.GetByID":       "UserRepo.GetByID",
		"my repo/store.go":       "'my repo/store.go'",
		"it's.go":                `'it'\''s.go'`,
	}

	for in, want := range tests {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
