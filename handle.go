package showsql

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/pkg/errors"
	"golang.org/x/tools/imports"
)

type Flags struct {
	KeepGenerated bool
	AllIntsZero   bool
	AllStrsEmpty  bool
	AllboolsFalse bool
	AllTimeEmpty  bool
	ElemsCount    int
	// Stdout and Stderr receive the output of the generated program
	// (os.Stdout and os.Stderr when nil)
	Stdout io.Writer
	Stderr io.Writer
}

func Handle(
	fileName, callMethodName string,
	flags Flags,
) error {
	if flags.Stdout == nil {
		flags.Stdout = os.Stdout
	}

	if flags.Stderr == nil {
		flags.Stderr = os.Stderr
	}

	// filepath.Walk yields cleaned paths, so "./repo/x.go" must become "repo/x.go"
	fileName = filepath.Clean(fileName)

	if !strings.HasSuffix(fileName, ".go") {
		return errors.New("this is not .go file")
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, fileName, nil, parser.AllErrors)
	if err != nil {
		return errors.Wrap(err, "parser.ParseFile")
	}

	allImports := getImports(file)

	signatureDataMap := ExtractSignature(file)

	signatureData, err := getSignatureData(signatureDataMap, callMethodName)
	if err != nil {
		return err
	}

	srcDir := filepath.Dir(fileName)

	generateData := GenerateData{
		StructName:     signatureData.StructName,
		CallMethodName: signatureData.MethodName,
		Arguments:      signatureData.Arguments,
		ArgExprs:       make([]string, len(signatureData.Arguments)),
		Imports:        allImports,
	}

	if n := len(signatureData.Returns); n > 0 && signatureData.Returns[n-1] == "error" {
		generateData.ReturnsError = true
		generateData.Blanks = make([]struct{}, n-1)
	}

	// database calls are detected by the types of their arguments, so the
	// package must load
	stubPlan, err := BuildStubs(srcDir, signatureData.StructName, signatureData.MethodName)
	if err != nil {
		return errors.Wrap(err, "load package")
	}

	if len(stubPlan.ArgExprs) == len(generateData.Arguments) {
		generateData.ArgExprs = stubPlan.ArgExprs
	}

	generateData.HasReceiver = stubPlan.HasReceiver

	// database calls are rewritten in all files of the package: the method may
	// call a wrapper declared in another file
	calls, signatures, err := packageCalls(stubPlan, fileName, file, fset)
	if err != nil {
		return err
	}

	destDir := "cmd/showsql_tmp"
	_, statErr := os.Stat(filepath.Dir(destDir))
	cmdDirExisted := statErr == nil

	deleteTmpFolder(destDir, false)

	if err := CopyAndModifyFiles(srcDir, destDir, calls, signatures); err != nil {
		return errors.Wrap(err, "CopyAndModifyFiles")
	}

	if !flags.KeepGenerated {
		defer deleteTmpFolder(destDir, !cmdDirExisted)
	}

	if err := os.WriteFile(destDir+"/showsql_stubs.go", stubPlan.File, 0644); err != nil {
		return errors.Wrap(err, "os.WriteFile")
	}

	if err := GeneratePopulatingFile(flags, destDir+"/showsql_populate.go"); err != nil {
		return errors.Wrap(err, "GeneratePopulatingFile")
	}

	if err := GeneratePrintingFile(destDir + "/showsql_print.go"); err != nil {
		return errors.Wrap(err, "GeneratePrintingFile")
	}

	mainFilePath := destDir + "/main.go"
	if err := GenerateMainFile(generateData, mainFilePath); err != nil {
		return errors.Wrap(err, "GenerateMainFile")
	}

	formattedData, err := imports.Process(mainFilePath, nil, nil)
	if err != nil {
		return errors.Wrap(err, "imports.Process")
	}

	err = os.WriteFile(mainFilePath, formattedData, 0644)
	if err != nil {
		return errors.Wrap(err, "os.WriteFile")
	}

	err = executeMain(destDir, flags.Stdout, flags.Stderr)

	return errors.Wrap(err, "executeMain")
}

// packageCalls returns the database calls and the function signatures of
// each file of the package, keyed by the file name without directory. The
// target file is already parsed.
func packageCalls(
	plan *StubPlan,
	fileName string,
	file *ast.File,
	fset *token.FileSet,
) (map[string]map[int]CallData, map[string]map[token.Pos]SignatureData, error) {
	calls := map[string]map[int]CallData{}
	signatures := map[string]map[token.Pos]SignatureData{}
	total := 0

	for _, path := range plan.Files {
		base := filepath.Base(path)

		f := file
		if base != filepath.Base(fileName) {
			var err error

			f, err = parser.ParseFile(fset, path, nil, parser.AllErrors)
			if err != nil {
				return nil, nil, errors.Wrap(err, "parser.ParseFile")
			}
		}

		fileCalls := ClassifyCalls(path, GetCallData(f, fset), plan)
		calls[base] = fileCalls
		signatures[base] = ExtractSignature(f)
		total += len(fileCalls)
	}

	if total == 0 {
		return nil, nil, errors.New("there is no database calls in this package")
	}

	return calls, signatures, nil
}

// buildNoticeDelay is how long the build may take before showsql tells that
// it is still building (the first run compiles all dependencies).
var buildNoticeDelay = 3 * time.Second

func executeMain(destDir string, stdout, stderr io.Writer) error {
	bin := filepath.Join(destDir, "showsql_bin")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}

	build := exec.Command("go", "build", "-o", bin, "./"+destDir)
	build.Stdout = stderr
	build.Stderr = stderr

	notice := time.AfterFunc(buildNoticeDelay, func() {
		_, _ = fmt.Fprintln(stderr, "showsql: building the generated program; the first run compiles all dependencies and may take a while...")
	})

	err := build.Run()
	notice.Stop()

	if err != nil {
		return errors.Wrapf(err, "build of the generated program failed, run with -k to inspect %s", destDir)
	}

	absBin, err := filepath.Abs(bin)
	if err != nil {
		return errors.Wrap(err, "filepath.Abs")
	}

	cmd := exec.Command(absBin)
	// stream the output, so panics and the queries printed before a panic
	// are visible
	out := newQueryWriter(stdout)
	cmd.Stdout = out
	cmd.Stderr = stderr

	err = cmd.Run()
	if flushErr := out.Flush(); flushErr != nil && err == nil {
		err = flushErr
	}

	if err != nil {
		return errors.Wrapf(err, "generated program failed, run with -k to inspect %s", destDir)
	}

	return nil
}

// deleteTmpFolder removes the generated directory and, if showsql created
// it, the parent cmd directory (only when it is empty).
func deleteTmpFolder(destDir string, removeParent bool) {
	if err := os.RemoveAll(destDir); err != nil {
		fmt.Fprintf(os.Stderr, "showsql: remove %s: %v\n", destDir, err)
	}

	if removeParent {
		_ = os.Remove(filepath.Dir(destDir)) // fails if not empty
	}
}

// getSignatureData finds the method to call; callMethodName is "Method" or
// "Struct.Method" (needed when several types in the file have the method).
func getSignatureData(signatureDataMap map[token.Pos]SignatureData, callMethodName string) (SignatureData, error) {
	structName, methodName := "", callMethodName
	if i := strings.LastIndex(callMethodName, "."); i >= 0 {
		structName, methodName = callMethodName[:i], callMethodName[i+1:]
	}

	var found []SignatureData
	for _, data := range signatureDataMap {
		if !data.IsDecl || data.StructName == "" || data.MethodName != methodName {
			continue
		}

		if structName != "" && data.StructName != structName {
			continue
		}

		found = append(found, data)
	}

	switch len(found) {
	case 0:
		return SignatureData{}, fmt.Errorf("there is no %s method", callMethodName)
	case 1:
		if found[0].IsGeneric {
			return SignatureData{}, fmt.Errorf("%s.%s: methods of generic types are not supported", found[0].StructName, methodName)
		}

		return found[0], nil
	}

	names := make([]string, 0, len(found))
	for _, data := range found {
		names = append(names, data.StructName)
	}
	sort.Strings(names)

	return SignatureData{}, fmt.Errorf("method %s is declared on several types: %s; use -m=%s.%s",
		methodName, strings.Join(names, ", "), names[0], methodName)
}

// Version returns the module version set by "go install ...@version".
func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" {
		return "(devel)"
	}

	return info.Main.Version
}

func CheckGoModExists() bool {
	_, err := os.Stat("go.mod")

	return err == nil || !os.IsNotExist(err)
}
