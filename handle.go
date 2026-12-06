package showsql

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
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
}

func Handle(
	fileName, callMethodName string,
	flags Flags,
) error {
	ParseMutationQueries(flags.QueriesFile)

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

	removedCallDataMap := removeExtraCalls(callDataMap)

	signatureDataMap := ExtractSignature(file)

	destDir := "cmd/showsql_tmp"
	deleteTmpFolder(destDir)

	srcDir := cutFileName(fileName)
	if err := CopyAndModifyFiles(srcDir, destDir, fileName, removedCallDataMap, signatureDataMap); err != nil {
		return errors.Wrap(err, "CopyAndModifyFiles")
	}

	if !flags.KeepGenerated {
		defer deleteTmpFolder(destDir)
	}

	signatureData, hasSignatureData := getSignatureData(signatureDataMap, callMethodName)
	if !hasSignatureData {
		return fmt.Errorf("there is no %s method", callMethodName)
	}

	generateData := GenerateData{
		StructName:     signatureData.StructName,
		CallMethodName: callMethodName,
		Arguments:      signatureData.Arguments,
		ArgExprs:       make([]string, len(signatureData.Arguments)),
		Imports:        allImports,
	}

	stubPlan, err := BuildStubs(srcDir, signatureData.StructName, callMethodName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "showsql: interface stubs are disabled: %v\n", err)
	} else if len(stubPlan.ArgExprs) == len(generateData.Arguments) {
		generateData.ArgExprs = stubPlan.ArgExprs
		generateData.HasReceiver = stubPlan.HasReceiver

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

	output, err := cmd.CombinedOutput()
	if err != nil {
		return errors.Wrap(err, "cmd.CombinedOutput")
	}

	fmt.Print(string(output))

	return errors.Wrap(err, "cmd.CombinedOutput")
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

func cutFileName(fileName string) string {
	sl := strings.Split(fileName, "/")

	return string(strings.Join(sl[:len(sl)-1], "/"))
}

func getSignatureData(signatureDataMap map[string]SignatureData, callMethodName string) (SignatureData, bool) {
	for k, data := range signatureDataMap {
		if data.MethodName == callMethodName && strings.Contains(k, "1") {
			return data, true
		}
	}

	return SignatureData{}, false
}

func CheckGoModExists() bool {
	_, err := os.Stat("go.mod")

	return err == nil || !os.IsNotExist(err)
}

func removeExtraCalls(callDataMap map[int]CallData) map[int]CallData {
	var result = make(map[int]CallData, len(callDataMap))

	m := make(map[string][]CallData, len(callDataMap))

	for _, val := range callDataMap {
		key := removeSuffixNumber(val.ParentMethodName)
		m[key] = append(m[key], val)
	}

	for _, val := range m {
		sort.Slice(val, func(i, j int) bool {
			return val[i].Pos < val[j].Pos
		})

		first := val[0]
		result[first.Pos] = first
	}

	return result
}
