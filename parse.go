package showsql

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"go/types"
	"os"
	"strings"

	"github.com/pkg/errors"
	"gopkg.in/yaml.v3"
)

type SignatureData struct {
	StructName string // empty for plain functions
	MethodName string // name of the enclosing declaration for closures
	IsDecl     bool   // a declared function or method, not a closure
	IsGeneric  bool   // the receiver type has type parameters
	Arguments  []string
	Returns    []string
}

// ExtractSignature returns signatures of all functions in the file (declared
// functions, methods and closures) keyed by their position.
func ExtractSignature(file *ast.File) map[token.Pos]SignatureData {
	result := map[token.Pos]SignatureData{}

	var decl SignatureData // the enclosing declaration

	ast.Inspect(file, func(n ast.Node) bool {
		switch fn := n.(type) {
		case *ast.FuncDecl:
			structName, isGeneric := receiverTypeName(fn.Recv)
			decl = SignatureData{
				StructName: structName,
				MethodName: fn.Name.Name,
				IsDecl:     true,
				IsGeneric:  isGeneric,
			}
			result[fn.Pos()] = withFuncType(decl, fn.Type)
		case *ast.FuncLit:
			closure := SignatureData{StructName: decl.StructName, MethodName: decl.MethodName}
			result[fn.Pos()] = withFuncType(closure, fn.Type)
		}

		return true
	})

	return result
}

func withFuncType(data SignatureData, fnType *ast.FuncType) SignatureData {
	if fnType.Params != nil {
		for _, param := range fnType.Params.List {
			for range fieldCount(param) {
				data.Arguments = append(data.Arguments, exprToString(param.Type))
			}
		}
	}

	if fnType.Results != nil {
		for _, result := range fnType.Results.List {
			for range fieldCount(result) {
				data.Returns = append(data.Returns, exprToString(result.Type))
			}
		}
	}

	return data
}

// receiverTypeName returns the receiver type name without pointer and type
// parameters: "*Repo[T]" -> "Repo", true.
func receiverTypeName(recv *ast.FieldList) (string, bool) {
	if recv == nil || len(recv.List) == 0 {
		return "", false
	}

	expr := recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}

	isGeneric := false
	switch e := expr.(type) {
	case *ast.IndexExpr:
		expr, isGeneric = e.X, true
	case *ast.IndexListExpr:
		expr, isGeneric = e.X, true
	}

	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name, isGeneric
	}

	return "", isGeneric
}

// fieldCount returns the number of values declared by a field:
// "a, b int" declares two, an unnamed "int" declares one.
func fieldCount(field *ast.Field) int {
	if len(field.Names) == 0 {
		return 1
	}

	return len(field.Names)
}

// exprToString prints a type expression; a variadic "...T" becomes "T", since
// a single value of T is passed to it.
func exprToString(expr ast.Expr) string {
	if ellipsis, ok := expr.(*ast.Ellipsis); ok {
		return types.ExprString(ellipsis.Elt)
	}

	return types.ExprString(expr)
}

func getImports(file *ast.File) []string {
	result := make([]string, 0, len(file.Imports))

	for _, imp := range file.Imports {
		alias := ""
		if imp.Name != nil {
			alias = imp.Name.Name
		}

		currImport := ""
		if alias != "" {
			currImport = fmt.Sprintf("%s %s", alias, imp.Path.Value)
		} else {
			currImport = imp.Path.Value
		}

		result = append(result, currImport)
	}

	return result
}

func getSquirrelImport(allImports []string) string {
	result := "squirrel"

	for _, imp := range allImports {
		if !strings.Contains(imp, "github.com/Masterminds/squirrel") {
			continue
		}

		sl := strings.Split(imp, " ")
		if len(sl) > 1 {
			result = sl[0]
		}

		break
	}

	return result
}

var caseFunc = func(key, name string) bool {
	_, ok := QueriesMap[key][name]

	return ok
}

// QueriesMap holds the db method names by group; it is rebuilt from
// defaultQueries and the config file on every ParseMutationQueries call.
var QueriesMap = defaultQueries()

func defaultQueries() map[string]map[string]struct{} {
	return map[string]map[string]struct{}{
		"Exec": {
			"Exec":     {},
			"Query":    {},
			"QueryRow": {},
		},
		"Get": {
			"Get":    {},
			"Select": {},
		},
		"Execx": {
			"Execx":     {},
			"Queryx":    {},
			"QueryxRow": {},
		},
		"Getx": {
			"Getx":    {},
			"Selectx": {},
		},
	}
}

type CallData struct {
	// ParentFunc is the position of the enclosing function or closure
	ParentFunc     token.Pos
	IsSqlizer      bool
	SqlizerVarName string
	SqlVarName     string
	SqlArgsVarName string
	// RecvExpr is the expression the db method is called on, e.g. r.db
	RecvExpr string
	// SqlArgIdx is the index of the query (or Sqlizer) argument
	SqlArgIdx int
	// CheckStub means RecvExpr is a value, so at runtime the early return is
	// skipped when it is a generated stub
	CheckStub bool
	Pos       int
}

func GetCallData(
	node *ast.File,
	fset *token.FileSet,
	squirrelImport string,
) map[int]CallData {
	var (
		result = make(map[int]CallData)
		funcs  []token.Pos // positions of the enclosing functions
		stack  []ast.Node
	)

	ast.Inspect(node, func(n ast.Node) bool {
		if n == nil {
			switch stack[len(stack)-1].(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				funcs = funcs[:len(funcs)-1]
			}

			stack = stack[:len(stack)-1]

			return true
		}

		stack = append(stack, n)

		switch expr := n.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			funcs = append(funcs, n.Pos())
		case *ast.CallExpr:
			if len(funcs) == 0 {
				return true // package-level initialization
			}

			callData, ok := getCallData(expr, fset, squirrelImport)
			if !ok {
				return true
			}

			line := fset.Position(expr.Pos()).Line
			callData.ParentFunc = funcs[len(funcs)-1]
			callData.Pos = line
			result[line] = callData
		}

		return true
	})

	return result
}

func getCallData(expr *ast.CallExpr, fset *token.FileSet, squirrelImport string) (CallData, bool) {
	fun, ok := expr.Fun.(*ast.SelectorExpr)
	if !ok {
		return CallData{}, false
	}

	baseIdent := getBaseIdentifier(fun.X)
	if baseIdent == "" || baseIdent == squirrelImport {
		return CallData{}, false
	}

	var data CallData

	switch {
	case caseFunc("Exec", fun.Sel.Name):
		data.SqlArgIdx = 1
	case caseFunc("Get", fun.Sel.Name):
		data.SqlArgIdx = 2
	case caseFunc("Execx", fun.Sel.Name):
		data.SqlArgIdx = 1
		data.IsSqlizer = true
	case caseFunc("Getx", fun.Sel.Name):
		data.SqlArgIdx = 2
		data.IsSqlizer = true
	default:
		return CallData{}, false
	}

	name, ok := getArgumentName(expr, data.SqlArgIdx, fset)
	if !ok {
		return CallData{}, false
	}

	if data.IsSqlizer {
		data.SqlizerVarName = name
	} else {
		data.SqlVarName = name
		data.SqlArgsVarName = argsExpr(expr, data.SqlArgIdx+1, fset)
	}

	data.RecvExpr = exprSource(fun.X, fset)

	return data, true
}

// argsExpr returns an expression with the query arguments starting at index
// from: "args" for Exec(ctx, q, args...), "[]interface{}{id, name}" for
// Exec(ctx, q, id, name), "nil" when there are none.
func argsExpr(call *ast.CallExpr, from int, fset *token.FileSet) string {
	if from >= len(call.Args) {
		return "nil"
	}

	if call.Ellipsis.IsValid() && from == len(call.Args)-1 {
		return exprSource(call.Args[from], fset)
	}

	parts := make([]string, 0, len(call.Args)-from)
	for _, arg := range call.Args[from:] {
		parts = append(parts, exprSource(arg, fset))
	}

	return "[]interface{}{" + strings.Join(parts, ", ") + "}"
}

func getArgumentName(callExpr *ast.CallExpr, idx int, fset *token.FileSet) (string, bool) {
	if idx >= len(callExpr.Args) {
		return "", false
	}

	var buf bytes.Buffer
	err := printer.Fprint(&buf, fset, callExpr.Args[idx])
	if err != nil {
		return "", false
	}

	return buf.String(), true
}

func exprSource(expr ast.Expr, fset *token.FileSet) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, expr); err != nil {
		return ""
	}

	return buf.String()
}

func getBaseIdentifier(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return getBaseIdentifier(e.X)
	case *ast.CallExpr:
		return getBaseIdentifier(e.Fun)
	default:
		return ""
	}
}

type MutationQueries struct {
	Exec  []string `yaml:"exec"`
	Get   []string `yaml:"get"`
	Execx []string `yaml:"execx"`
	Getx  []string `yaml:"getx"`
}

const defaultQueriesFile = "scripts/showsql.yaml"

// ParseMutationQueries adds the db method names from the config file to the
// default ones. A missing default config is not an error.
func ParseMutationQueries(queriesFile string) error {
	QueriesMap = defaultQueries()

	path := defaultQueriesFile
	if queriesFile != "" {
		path = queriesFile
	}

	f, err := os.ReadFile(path)
	if err != nil {
		if queriesFile == "" && os.IsNotExist(err) {
			return nil
		}

		return errors.Wrap(err, "os.ReadFile")
	}

	var q MutationQueries

	if err := yaml.Unmarshal(f, &q); err != nil {
		return errors.Wrapf(err, "yaml.Unmarshal %s", path)
	}

	addQueries("Exec", q.Exec)
	addQueries("Get", q.Get)
	addQueries("Execx", q.Execx)
	addQueries("Getx", q.Getx)

	return nil
}

func addQueries(group string, names []string) {
	for _, name := range names {
		QueriesMap[group][name] = struct{}{}
	}
}
