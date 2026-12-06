package showsql

import (
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"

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
	QueriesFile   string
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

	if err := ParseMutationQueries(flags.QueriesFile); err != nil {
		return errors.Wrap(err, "ParseMutationQueries")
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
	squirrelImport := getSquirrelImport(allImports)

	callDataMap := GetCallData(file, fset, squirrelImport)
	if len(callDataMap) == 0 {
		return errors.New("there is no database calls in this file")
	}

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

	stubPlan, err := BuildStubs(srcDir, fileName, signatureData.StructName, signatureData.MethodName)
	if err != nil {
		_, _ = fmt.Fprintf(flags.Stderr, "showsql: interface stubs are disabled: %v\n", err)
	} else {
		if len(stubPlan.ArgExprs) == len(generateData.Arguments) {
			generateData.ArgExprs = stubPlan.ArgExprs
		}

		generateData.HasReceiver = stubPlan.HasReceiver

		for line, callData := range callDataMap {
			ci, ok := stubPlan.Calls[fmt.Sprintf("%d:%s", line, callData.RecvExpr)]
			if !ok {
				continue // no type information: keep the call
			}

			// squirrel builder methods (psql.Select("a", "b", "c")) and calls
			// without a query argument (cache.Get(ctx, key, &dst)) are not db calls
			if ci.Squirrel || !ci.IsQueryArg(callData.SqlArgIdx, callData.IsSqlizer) {
				delete(callDataMap, line)

				continue
			}

			callData.CheckStub = ci.ValueRecv
			callDataMap[line] = callData
		}

		if len(callDataMap) == 0 {
			return errors.New("there is no database calls in this file")
		}
	}

	destDir := "cmd/showsql_tmp"
	_, statErr := os.Stat(filepath.Dir(destDir))
	cmdDirExisted := statErr == nil

	deleteTmpFolder(destDir, false)

	if err := CopyAndModifyFiles(srcDir, destDir, fileName, callDataMap, signatureDataMap); err != nil {
		return errors.Wrap(err, "CopyAndModifyFiles")
	}

	if !flags.KeepGenerated {
		defer deleteTmpFolder(destDir, !cmdDirExisted)
	}

	if stubPlan != nil {
		if err := os.WriteFile(destDir+"/showsql_stubs.go", stubPlan.File, 0644); err != nil {
			return errors.Wrap(err, "os.WriteFile")
		}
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

func executeMain(destDir string, stdout, stderr io.Writer) error {
	cmd := exec.Command("go", "run", "./"+destDir)
	// stream the output, so compile errors, panics and the queries printed
	// before a panic are visible
	out := newQueryWriter(stdout)
	cmd.Stdout = out
	cmd.Stderr = stderr

	err := cmd.Run()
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
