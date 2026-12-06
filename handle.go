package showsql

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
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
}

func Handle(
	fileName, callMethodName string,
	flags Flags,
) error {
	ParseMutationQueries(flags.QueriesFile)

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

	signatureData, hasSignatureData := getSignatureData(signatureDataMap, callMethodName)
	if !hasSignatureData {
		return fmt.Errorf("there is no %s method", callMethodName)
	}

	srcDir := filepath.Dir(fileName)

	generateData := GenerateData{
		StructName:     signatureData.StructName,
		CallMethodName: callMethodName,
		Arguments:      signatureData.Arguments,
		ArgExprs:       make([]string, len(signatureData.Arguments)),
		Imports:        allImports,
	}

	stubPlan, err := BuildStubs(srcDir, fileName, signatureData.StructName, callMethodName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "showsql: interface stubs are disabled: %v\n", err)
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
	deleteTmpFolder(destDir)

	if err := CopyAndModifyFiles(srcDir, destDir, fileName, callDataMap, signatureDataMap); err != nil {
		return errors.Wrap(err, "CopyAndModifyFiles")
	}

	if !flags.KeepGenerated {
		defer deleteTmpFolder(destDir)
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

	err = executeMain(destDir)

	return errors.Wrap(err, "executeMain")
}

func executeMain(destDir string) error {
	cmd := exec.Command("go", "run", "./"+destDir)
	// stream the output, so compile errors, panics and the queries printed
	// before a panic are visible
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return errors.Wrapf(err, "generated program failed, run with -k to inspect %s", destDir)
	}

	return nil
}

func deleteTmpFolder(destDir string) error {
	cmd := exec.Command("rm", "-rf", "./"+destDir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Print(string(output))

		return errors.Wrap(err, "cmd.CombinedOutput")
	}

	return nil
}

func getSignatureData(signatureDataMap map[string]SignatureData, callMethodName string) (SignatureData, bool) {
	for k, data := range signatureDataMap {
		if data.StructName != "" && data.MethodName == callMethodName && strings.Contains(k, "1") {
			return data, true
		}
	}

	return SignatureData{}, false
}

func CheckGoModExists() bool {
	_, err := os.Stat("go.mod")

	return err == nil || !os.IsNotExist(err)
}
