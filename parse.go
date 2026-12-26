package showsql

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"go/types"
	"strings"
)

type SignatureData struct {
	StructName string // empty for plain functions
	MethodName string // name of the enclosing declaration for closures
	IsDecl     bool   // a declared function or method, not a closure
	IsGeneric  bool   // the receiver type has type parameters
	Arguments  []string
	Returns    []string
	// LocalTypes are the type names not visible at the package level: type
	// parameters and types declared inside the enclosing declaration
	LocalTypes map[string]bool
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
				LocalTypes: localTypes(fn),
			}
			result[fn.Pos()] = withFuncType(decl, fn.Type)
		case *ast.FuncLit:
			closure := SignatureData{
				StructName: decl.StructName,
				MethodName: decl.MethodName,
				LocalTypes: decl.LocalTypes,
			}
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

// localTypes returns the type parameters of fn (including the receiver ones)
// and the types declared in its body.
func localTypes(fn *ast.FuncDecl) map[string]bool {
	result := map[string]bool{}

	addFields := func(list *ast.FieldList) {
		if list == nil {
			return
		}

		for _, field := range list.List {
			for _, name := range field.Names {
				result[name.Name] = true
			}
		}
	}

	addFields(fn.Type.TypeParams)

	// func (r *Repo[K, V]) Get(...)
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		expr := fn.Recv.List[0].Type
		if star, ok := expr.(*ast.StarExpr); ok {
			expr = star.X
		}

		var indices []ast.Expr
		switch e := expr.(type) {
		case *ast.IndexExpr:
			indices = []ast.Expr{e.Index}
		case *ast.IndexListExpr:
			indices = e.Indices
		}

		for _, index := range indices {
			if ident, ok := index.(*ast.Ident); ok {
				result[ident.Name] = true
			}
		}
	}

	if fn.Body != nil {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if spec, ok := n.(*ast.TypeSpec); ok {
				result[spec.Name.Name] = true
			}

			return true
		})
	}

	return result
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

			callData, ok := getCallData(expr, fset)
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

// getCallData returns a candidate for a call like x.F(...). Squirrel calls
// and calls without arguments are candidates too: a builder may run the
// query itself (q.RunWith(db).Exec(), sq.ExecWith(db, q)); ClassifyCalls
// decides by the types.
func getCallData(expr *ast.CallExpr, fset *token.FileSet) (CallData, bool) {
	fun, ok := callSelector(expr)
	if !ok || getBaseIdentifier(fun.X) == "" {
		return CallData{}, false
	}

	data := CallData{
		RecvExpr:    exprSource(fun.X, fset),
		HasEllipsis: expr.Ellipsis.IsValid(),
	}

	for _, arg := range expr.Args {
		data.ArgSources = append(data.ArgSources, exprSource(arg, fset))
	}

	return data, true
}

// ClassifyCalls keeps the database calls among the candidates, at most one
// per line (the outermost). A call is detected by its arguments, see
// CallInfo.AutoIdx.
func ClassifyCalls(fileName string, candidates map[int][]CallData, plan *StubPlan) map[int]CallData {
	result := make(map[int]CallData)

	for line, calls := range candidates {
		for _, cd := range calls {
			ci, ok := plan.Calls[callKey(fileName, line, cd.RecvExpr)]
			if !ok {
				continue
			}

			switch {
			case ci.RunsItself:
				// q.RunWith(db).QueryContext(ctx): the receiver is the query;
				// the runner is never a stub, so the method returns early
				cd.SqlArgIdx, cd.IsSqlizer, cd.SqlizerVarName = -1, true, cd.RecvExpr
			case ci.Squirrel || ci.AutoIdx < 0:
				continue
			case !cd.setQuery(ci.AutoIdx, ci.AutoSqlizer, ci.AutoArgsIdx):
				continue
			default:
				cd.CheckStub = ci.ValueRecv
			}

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

// callSelector returns the selector of a call like x.F(...), including
// generic functions with explicit type arguments: pkg.F[T](...).
func callSelector(call *ast.CallExpr) (*ast.SelectorExpr, bool) {
	fun := call.Fun

	switch e := fun.(type) {
	case *ast.IndexExpr:
		fun = e.X
	case *ast.IndexListExpr:
		fun = e.X
	}

	sel, ok := fun.(*ast.SelectorExpr)

	return sel, ok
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
