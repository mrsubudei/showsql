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

	// ArgSources is the source code of the call arguments
	ArgSources []string
	// HasEllipsis means the last argument is passed as args...
	HasEllipsis bool
	// NameIdx is the query argument index by the method name (QueriesMap),
	// -1 when the name is not known
	NameIdx     int
	NameSqlizer bool
}

// setQuery sets the query (or Sqlizer) argument and the query arguments:
// argument argsIdx, or everything after the query when argsIdx is -1.
func (d *CallData) setQuery(idx int, sqlizer bool, argsIdx int) bool {
	if idx < 0 || idx >= len(d.ArgSources) {
		return false
	}

	d.SqlArgIdx, d.IsSqlizer = idx, sqlizer
	d.SqlizerVarName, d.SqlVarName, d.SqlArgsVarName = "", "", ""

	if sqlizer {
		d.SqlizerVarName = d.ArgSources[idx]
	} else {
		d.SqlVarName = d.ArgSources[idx]

		if argsIdx >= 0 && argsIdx < len(d.ArgSources) {
			d.SqlArgsVarName = d.ArgSources[argsIdx]
		} else {
			d.SqlArgsVarName = argsExpr(d.ArgSources, idx+1, d.HasEllipsis)
		}
	}

	return true
}

// GetCallData returns the candidates for database calls by line: method and
// package function calls with arguments. Which of them are database calls is
// decided by ClassifyCalls.
func GetCallData(
	node *ast.File,
	fset *token.FileSet,
	squirrelImport string,
) map[int][]CallData {
	var (
		result = make(map[int][]CallData)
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

			// outer calls are visited first, so they go first
			line := fset.Position(expr.Pos()).Line
			callData.ParentFunc = funcs[len(funcs)-1]
			callData.Pos = line
			result[line] = append(result[line], callData)
		}

		return true
	})

	return result
}

func getCallData(expr *ast.CallExpr, fset *token.FileSet, squirrelImport string) (CallData, bool) {
	fun, ok := expr.Fun.(*ast.SelectorExpr)
	if !ok || len(expr.Args) == 0 {
		return CallData{}, false
	}

	baseIdent := getBaseIdentifier(fun.X)
	if baseIdent == "" || baseIdent == squirrelImport {
		return CallData{}, false
	}

	data := CallData{
		RecvExpr:    exprSource(fun.X, fset),
		HasEllipsis: expr.Ellipsis.IsValid(),
		NameIdx:     -1,
	}

	for _, arg := range expr.Args {
		data.ArgSources = append(data.ArgSources, exprSource(arg, fset))
	}

	switch {
	case caseFunc("Exec", fun.Sel.Name):
		data.NameIdx = 1
	case caseFunc("Get", fun.Sel.Name):
		data.NameIdx = 2
	case caseFunc("Execx", fun.Sel.Name):
		data.NameIdx, data.NameSqlizer = 1, true
	case caseFunc("Getx", fun.Sel.Name):
		data.NameIdx, data.NameSqlizer = 2, true
	}

	if data.NameIdx >= len(data.ArgSources) {
		data.NameIdx = -1
	}

	return data, true
}

// ClassifyCalls keeps the database calls among the candidates, at most one
// per line (the outermost). With type information (plan != nil) a call is
// detected automatically by its arguments, see CallInfo.AutoIdx; otherwise,
// and when automatic detection finds nothing, by the method name.
func ClassifyCalls(candidates map[int][]CallData, plan *StubPlan) map[int]CallData {
	result := make(map[int]CallData)

	for line, calls := range candidates {
		for _, cd := range calls {
			var (
				ci      CallInfo
				hasInfo bool
			)

			if plan != nil {
				ci, hasInfo = plan.Calls[fmt.Sprintf("%d:%s", line, cd.RecvExpr)]
			}

			ok := false

			switch {
			case hasInfo && ci.Squirrel:
				// builder methods like psql.Select("a", "b", "c")
			case hasInfo && ci.AutoIdx >= 0:
				ok = cd.setQuery(ci.AutoIdx, ci.AutoSqlizer, ci.AutoArgsIdx)
			case cd.NameIdx >= 0:
				idx := cd.NameIdx

				// a query in a string literal wherever it is: the positions
				// of the config groups assume ctx as the first argument
				if hasInfo && !cd.NameSqlizer && ci.SQLConstIdx >= 0 {
					idx = ci.SQLConstIdx
				}

				if !hasInfo || ci.IsQueryArg(idx, cd.NameSqlizer) {
					ok = cd.setQuery(idx, cd.NameSqlizer, -1)
				}
			}

			if !ok {
				continue
			}

			cd.CheckStub = hasInfo && ci.ValueRecv
			result[line] = cd

			break
		}
	}

	return result
}

// argsExpr returns an expression with the query arguments starting at index
// from: "args" for Exec(ctx, q, args...), "[]interface{}{id, name}" for
// Exec(ctx, q, id, name), "nil" when there are none.
func argsExpr(args []string, from int, hasEllipsis bool) string {
	if from >= len(args) {
		return "nil"
	}

	if hasEllipsis && from == len(args)-1 {
		return args[from]
	}

	return "[]interface{}{" + strings.Join(args[from:], ", ") + "}"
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
