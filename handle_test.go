package showsql

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "update golden files")

// TestHandle runs showsql on the scenarios in testdata/project and compares
// the output with testdata/golden/<name>.golden.
//
// Regenerate the golden files after an intended change of the output:
//
//	go test -run TestHandle -update
func TestHandle(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test: runs go run for every scenario")
	}

	tests := []struct {
		name string
		// dir is the module in testdata, "project" when empty
		dir    string
		file   string
		method string
		flags  Flags
		// wantErr is a substring of the expected error; the output is not
		// compared when it is set
		wantErr string
		// wantStderr is a substring of the expected stderr (empty by default)
		wantStderr string
	}{
		// call detection
		{
			name: "method_error_before_query", file: "builder/builder.go", method: "Validate",
			wantStderr: "showsql: no query was printed, the method returned an error: invalid name str1",
		},
		{name: "builder_methods_are_not_db_calls", file: "builder/builder.go", method: "Load"},
		{name: "separate_args", file: "builder/builder.go", method: "Args"},

		// signatures
		{name: "grouped_named_results", file: "signature/signature.go", method: "Count"},
		{name: "unnamed_params", file: "signature/signature.go", method: "Unnamed"},
		{name: "closures_on_same_level", file: "signature/signature.go", method: "Grouped"},
		{name: "param_shadows_package", file: "shadow/shadow.go", method: "Create"},
		{name: "result_shadows_package", file: "shadow/shadow.go", method: "Write"},
		{name: "local_and_generic_result_types", file: "shadow/shadow.go", method: "Local"},
		{name: "underscore_in_name", file: "signature/signature.go", method: "Sync_all"},
		{name: "pointers_to_named_types", file: "signature/signature.go", method: "List"},

		// detection by arguments
		{name: "auto_detect_by_args", file: "auto/auto.go", method: "Load"},
		{name: "generic_function_call", file: "auto/generic.go", method: "Generic"},
		{name: "generic_function_two_type_args", file: "auto/generic.go", method: "GenericMap"},
		{name: "sqlizer_before_dest", file: "auto/auto.go", method: "First"},
		{name: "mixed_argument_order", file: "order/order.go", method: "Mixed"},
		{name: "query_row_on_interface", file: "row/row.go", method: "Get"},
		{name: "query_row_on_concrete_type", file: "row/row.go", method: "GetFromPool"},
		{name: "no_context", file: "noctx/noctx.go", method: "Load"},
		{name: "no_context_literal", file: "noctx/noctx.go", method: "Literal"},
		{name: "no_context_const", file: "noctx/noctx.go", method: "Const"},
		{name: "literal_not_first_is_skipped", file: "noctx/noctx.go", method: "LiteralAfterDest"},

		// squirrel runs the query itself
		{name: "run_with_query_context", file: "runwith/runwith.go", method: "List"},
		{name: "run_with_query_row_scan", file: "runwith/runwith.go", method: "Get"},
		{name: "run_with_exec_from_package", file: "runwith/runwith.go", method: "Delete"},
		{name: "exec_context_with", file: "runwith/runwith.go", method: "Update"},

		// wrappers in another file of the package
		{name: "wrapper_in_another_file", file: "wrap/users.go", method: "GetByID"},
		{name: "wrapper_in_another_file_on_interface", file: "wrap/users.go", method: "Archive"},

		// several db calls
		{name: "all_calls_printed", file: "multi/multi.go", method: "Sync"},
		{name: "concrete_db_stops_after_first", file: "multi/multi.go", method: "Raw"},

		// generated code in a module before generics
		{name: "go_1_17_module", dir: "oldgo", file: "repo/repo.go", method: "Archive"},

		// stubs and fields
		{name: "interface_args", file: "argstubs/argstubs.go", method: "Archive"},
		{name: "not_stubbable_interface_arg", file: "argstubs/argstubs.go", method: "WithTB"},
		{name: "receiver_fields", file: "fields/fields.go", method: "Archive"},
		{name: "placeholder_from_another_package", file: "pgrepo/pgrepo.go", method: "GetByID"},
		{name: "stub_bool_is_false", file: "cache/cache.go", method: "Load"},

		// paths and method names
		{name: "dot_slash_path", file: "./builder/builder.go", method: "Args"},
		{name: "file_in_module_root", file: "store.go", method: "Drop"},
		{name: "type_and_method", file: "ambiguous/ambiguous.go", method: "order_repo.Save"},

		// populating flags
		{
			name: "zero_values_flags", file: "builder/builder.go", method: "Args",
			flags: Flags{AllIntsZero: true, AllStrsEmpty: true},
		},

		// errors
		{
			name: "ambiguous_method", file: "ambiguous/ambiguous.go", method: "Save",
			wantErr: "method Save is declared on several types: order_repo, user_repo; use -m=order_repo.Save",
		},
		{name: "generic_receiver", file: "multi/multi.go", method: "Run", wantErr: "methods of generic types are not supported"},
		{name: "plain_function", file: "multi/multi.go", method: "deleteAll", wantErr: "there is no deleteAll method"},
		{name: "unknown_method", file: "builder/builder.go", method: "Nope", wantErr: "there is no Nope method"},
		{name: "not_go_file", file: "go.mod", method: "Load", wantErr: "this is not .go file"},
	}

	// the build notice would make stderr depend on the build cache
	buildNoticeDelay = time.Hour

	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}

	goldenDir := filepath.Join(testdata, "golden")

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tt.dir
			if dir == "" {
				dir = "project"
			}

			// Handle works with paths relative to the module root
			t.Chdir(filepath.Join(testdata, dir))

			var stdout, stderr bytes.Buffer

			flags := tt.flags
			if flags.ElemsCount == 0 {
				flags.ElemsCount = 1
			}
			flags.Stdout = &stdout
			flags.Stderr = &stderr

			err := Handle(tt.file, tt.method, flags)

			if _, statErr := os.Stat("cmd"); statErr == nil {
				t.Errorf("cmd directory is left after the run")
			}

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("Handle: %v\nstderr:\n%s", err, stderr.String())
			}

			switch {
			case tt.wantStderr != "" && !strings.Contains(stderr.String(), tt.wantStderr):
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			case tt.wantStderr == "" && stderr.Len() > 0:
				t.Errorf("unexpected stderr:\n%s", stderr.String())
			}

			golden := filepath.Join(goldenDir, tt.name+".golden")
			if *update {
				if err := os.WriteFile(golden, stdout.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}

				return
			}

			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("read golden file (run with -update to create it): %v", err)
			}

			if got := stdout.String(); got != string(want) {
				t.Errorf("output mismatch\n--- got:\n%s\n--- want:\n%s", got, want)
			}
		})
	}
}
