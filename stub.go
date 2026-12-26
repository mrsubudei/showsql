package showsql

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/pkg/errors"
	"golang.org/x/tools/go/packages"
)

// StubPlan describes the generated interface stubs for one method call.
type StubPlan struct {
	// ArgExprs holds a Go expression for each method argument; an empty
	// string means "use the default populating logic".
	ArgExprs []string
	// HasReceiver reports that the stubs file defines showsqlReceiver(),
	// which returns the receiver with populated fields.
	HasReceiver bool
	// Calls holds type information about calls made through a selector in
	// all files of the package, keyed by callKey: "store.go:42:r.db".
	Calls map[string]CallInfo
	// Files are the Go files of the package (absolute paths)
	Files []string
	// File is the content of the generated stubs file (package main).
	File []byte
}

// BuildStubs loads the package in srcDir with full type information, finds
// method methodName of type structName and generates a stub implementation for
// every interface used by its arguments. Stub methods call function
// arguments (callbacks) and return non-nil values: populated values, nested
// stubs for interfaces and nil for error.
func BuildStubs(srcDir, structName, methodName string) (*StubPlan, error) {
	if srcDir == "" {
		srcDir = "."
	}

	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedTypes | packages.NeedImports | packages.NeedModule | packages.NeedFiles |
			packages.NeedSyntax | packages.NeedTypesInfo,
		Dir: srcDir,
	}

	pkgs, err := packages.Load(cfg, ".")
	if err != nil {
		return nil, errors.Wrap(err, "packages.Load")
	}

	if len(pkgs) == 0 {
		return nil, errors.New("package not found")
	}

	pkg := pkgs[0]
	if len(pkg.Errors) > 0 {
		return nil, errors.Errorf("package %s has errors: %v", pkg.PkgPath, pkg.Errors[0])
	}

	obj := pkg.Types.Scope().Lookup(structName)
	if obj == nil {
		return nil, errors.Errorf("type %s not found", structName)
	}

	found, _, _ := types.LookupFieldOrMethod(types.NewPointer(obj.Type()), true, pkg.Types, methodName)
	fn, ok := found.(*types.Func)
	if !ok {
		return nil, errors.Errorf("method %s.%s not found", structName, methodName)
	}

	modulePath := ""
	if pkg.Module != nil {
		modulePath = pkg.Module.Path
	}

	g := &stubGen{
		target:          pkg.Types,
		modulePath:      modulePath,
		placeholder:     detectPlaceholder(pkg.GoFiles),
		fset:            pkg.Fset,
		dirPlaceholders: map[string]string{},
		importer:        modulePath + "/cmd/showsql_tmp",
		imports:         map[string]string{},
		names:           map[string]bool{},
		stubs:           map[string]*stubType{},
	}

	sig := fn.Type().(*types.Signature)
	plan := &StubPlan{
		ArgExprs: make([]string, sig.Params().Len()),
		Calls:    collectCalls(pkg),
		Files:    pkg.GoFiles,
	}

	for i := 0; i < sig.Params().Len(); i++ {
		t := sig.Params().At(i).Type()
		if sig.Variadic() && i == sig.Params().Len()-1 {
			t = t.(*types.Slice).Elem()
		}

		if isContext(t) || !isNonEmptyInterface(t) {
			continue
		}

		if name, ok := g.stubFor(t); ok {
			plan.ArgExprs[i] = "&" + name + "{}"
		}
	}

	if expr, ok := g.receiverExpr(obj.Type()); ok {
		g.extra = fmt.Sprintf("func showsqlReceiver() %s {\n\treturn %s\n}\n\n", g.typeStr(obj.Type()), expr)
		plan.HasReceiver = true
	}

	file, err := g.render()
	if err != nil {
		return nil, errors.Wrap(err, "render")
	}

	plan.File = file

	return plan, nil
}

type stubType struct {
	name  string
	typ   types.Type
	iface *types.Interface
}

type stubGen struct {
	target      *types.Package
	modulePath  string
	placeholder string // squirrel placeholder format used in the package, e.g. Dollar
	fset        *token.FileSet
	// dirPlaceholders caches the placeholder formats found in other packages
	dirPlaceholders map[string]string
	extra           string // additional generated code (receiver constructor)
	importer        string
	imports         map[string]string // path -> alias
	names           map[string]bool   // used aliases
	stubs           map[string]*stubType
	order           []*stubType
}

// stubFor returns the name of the stub type implementing t, generating it
// if needed. It fails when the interface cannot be implemented from package
// main (unexported methods of a foreign package, unnameable types).
func (g *stubGen) stubFor(t types.Type) (string, bool) {
	key := types.TypeString(t, nil)
	if s, ok := g.stubs[key]; ok {
		return s.name, true
	}

	iface, ok := t.Underlying().(*types.Interface)
	if !ok {
		return "", false
	}

	for i := 0; i < iface.NumMethods(); i++ {
		m := iface.Method(i)
		if !m.Exported() && m.Pkg() != g.target {
			return "", false
		}

		if !g.nameable(m.Type(), map[types.Type]bool{}) {
			return "", false
		}
	}

	s := &stubType{
		name:  fmt.Sprintf("showsqlStub%d", len(g.order)),
		typ:   t,
		iface: iface,
	}
	g.stubs[key] = s
	g.order = append(g.order, s)

	return s.name, true
}

func (g *stubGen) render() ([]byte, error) {
	var body bytes.Buffer

	// stubs may register new stubs while rendering (interfaces in results),
	// so iterate by index
	for i := 0; i < len(g.order); i++ {
		s := g.order[i]

		fmt.Fprintf(&body, "// %s implements %s\n", s.name, types.TypeString(s.typ, nil))
		fmt.Fprintf(&body, "type %s struct{}\n\n", s.name)
		fmt.Fprintf(&body, "var _ %s = (*%s)(nil)\n\n", g.typeStr(s.typ), s.name)
		fmt.Fprintf(&body, "func (*%s) showsqlStub() {}\n\n", s.name)

		for j := 0; j < s.iface.NumMethods(); j++ {
			g.renderMethod(&body, s.name, s.iface.Method(j))
		}
	}

	helpers := strings.ReplaceAll(stubHelpers, "reflect.", g.imp("reflect", "reflect")+".")

	var out bytes.Buffer
	out.WriteString("// Code generated by showsql. DO NOT EDIT.\n\npackage main\n\n")

	paths := make([]string, 0, len(g.imports))
	for p := range g.imports {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	if len(paths) > 0 {
		out.WriteString("import (\n")
		for _, p := range paths {
			fmt.Fprintf(&out, "\t%s %q\n", g.imports[p], p)
		}
		out.WriteString(")\n\n")
	}

	out.WriteString(helpers)
	out.WriteString(g.extra)
	out.Write(body.Bytes())

	formatted, err := format.Source(out.Bytes())
	if err != nil {
		return out.Bytes(), errors.Wrap(err, "format.Source")
	}

	return formatted, nil
}

const stubHelpers = `
// showsqlFillInto populates the value ptr points to (keeps the zero value on
// failure). No generics: the module may use a Go version before 1.18.
func showsqlFillInto(ptr interface{}) {
	defer func() { _ = recover() }()

	v := reflect.ValueOf(ptr).Elem()

	populated := reflect.ValueOf(ShowsqlPopulate(v.Interface()))
	if populated.IsValid() && populated.Type().AssignableTo(v.Type()) {
		v.Set(populated)
	}
}

// showsqlIsStub reports whether the value returned by recv is a generated
// stub; a panic while evaluating recv means it is not.
func showsqlIsStub(recv func() interface{}) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()

	_, ok = recv().(interface{ showsqlStub() })

	return ok
}

`

func (g *stubGen) renderMethod(w *bytes.Buffer, stubName string, m *types.Func) {
	sig := m.Type().(*types.Signature)

	fmt.Fprintf(w, "func (s *%s) %s%s {\n", stubName, m.Name(), g.signatureStr(sig))
	g.renderBody(w, sig)
	w.WriteString("}\n\n")
}

// funcLiteral returns a function literal of signature sig, which calls its
// callbacks and returns safe values (like stub methods).
func (g *stubGen) funcLiteral(sig *types.Signature) string {
	var w bytes.Buffer

	fmt.Fprintf(&w, "func%s {\n", g.signatureStr(sig))
	g.renderBody(&w, sig)
	w.WriteString("}")

	return w.String()
}

// signatureStr returns "(p0 T0, p1 ...T1) (R0, R1)".
func (g *stubGen) signatureStr(sig *types.Signature) string {
	params := sig.Params()

	paramStrs := make([]string, params.Len())
	for i := 0; i < params.Len(); i++ {
		t := params.At(i).Type()
		if sig.Variadic() && i == params.Len()-1 {
			paramStrs[i] = fmt.Sprintf("p%d ...%s", i, g.typeStr(t.(*types.Slice).Elem()))
		} else {
			paramStrs[i] = fmt.Sprintf("p%d %s", i, g.typeStr(t))
		}
	}

	results := sig.Results()
	resultStrs := make([]string, results.Len())
	for i := 0; i < results.Len(); i++ {
		resultStrs[i] = g.typeStr(results.At(i).Type())
	}

	resStr := ""
	switch len(resultStrs) {
	case 0:
	case 1:
		resStr = " " + resultStrs[0]
	default:
		resStr = " (" + strings.Join(resultStrs, ", ") + ")"
	}

	return "(" + strings.Join(paramStrs, ", ") + ")" + resStr
}

func (g *stubGen) renderBody(w *bytes.Buffer, sig *types.Signature) {
	params := sig.Params()

	// call callbacks so that code inside closures (transactions etc.) runs
	for i := 0; i < params.Len(); i++ {
		if sig.Variadic() && i == params.Len()-1 {
			continue
		}

		cb, ok := params.At(i).Type().Underlying().(*types.Signature)
		if !ok {
			continue
		}

		args, ok := g.callArgs(cb)
		if !ok {
			continue
		}

		fmt.Fprintf(w, "\tif p%d != nil {\n\t\tp%d(%s)\n\t}\n", i, i, strings.Join(args, ", "))
	}

	results := sig.Results()
	if results.Len() > 0 {
		vals := make([]string, results.Len())
		for i := 0; i < results.Len(); i++ {
			vals[i] = g.resultExpr(results.At(i).Type())
		}

		fmt.Fprintf(w, "\treturn %s\n", strings.Join(vals, ", "))
	}
}

func (g *stubGen) callArgs(sig *types.Signature) ([]string, bool) {
	n := sig.Params().Len()
	if sig.Variadic() {
		n-- // variadic part is left empty
	}

	args := make([]string, 0, n)
	for i := 0; i < n; i++ {
		t := sig.Params().At(i).Type()
		if !g.nameable(t, map[types.Type]bool{}) {
			return nil, false
		}

		args = append(args, g.valueExpr(t))
	}

	return args, true
}

// resultExpr is valueExpr for results of stub methods and functions: bool
// results are false, so "found in cache" / "already exists" branches are not
// taken and the code goes on to the queries.
func (g *stubGen) resultExpr(t types.Type) string {
	if basic, ok := t.Underlying().(*types.Basic); ok && basic.Kind() == types.Bool {
		return "false"
	}

	return g.valueExpr(t)
}

// valueExpr returns an expression producing a "safe" value of type t.
func (g *stubGen) valueExpr(t types.Type) string {
	switch {
	case isError(t):
		return "nil"
	case isContext(t):
		return g.imp("context", "context") + ".Background()"
	case isNonEmptyInterface(t):
		if name, ok := g.stubFor(t); ok {
			return "&" + name + "{}"
		}

		return "nil"
	case isInterface(t):
		return "nil"
	}

	return "func() (v " + g.typeStr(t) + ") { showsqlFillInto(&v); return }()"
}

func (g *stubGen) typeStr(t types.Type) string {
	return types.TypeString(t, func(p *types.Package) string {
		if p == g.target {
			return "" // target package is copied into package main
		}

		return g.imp(p.Path(), p.Name())
	})
}

func (g *stubGen) imp(path, name string) string {
	if alias, ok := g.imports[path]; ok {
		return alias
	}

	// prefixed aliases avoid clashes with identifiers of the copied package
	base := "showsql_" + name
	alias := base
	for i := 2; g.names[alias]; i++ {
		alias = fmt.Sprintf("%s%d", base, i)
	}

	g.names[alias] = true
	g.imports[path] = alias

	return alias
}

// nameable reports whether t can be written in package main of the module.
func (g *stubGen) nameable(t types.Type, seen map[types.Type]bool) bool {
	if seen[t] {
		return true
	}
	seen[t] = true

	switch t := t.(type) {
	case *types.Basic:
		return t.Kind() != types.Invalid
	case *types.Alias:
		if !g.objAccessible(t.Obj()) {
			return g.nameable(types.Unalias(t), seen)
		}

		return true
	case *types.Named:
		if !g.objAccessible(t.Obj()) {
			return false
		}

		args := t.TypeArgs()
		for i := 0; args != nil && i < args.Len(); i++ {
			if !g.nameable(args.At(i), seen) {
				return false
			}
		}

		return true
	case *types.Pointer:
		return g.nameable(t.Elem(), seen)
	case *types.Slice:
		return g.nameable(t.Elem(), seen)
	case *types.Array:
		return g.nameable(t.Elem(), seen)
	case *types.Map:
		return g.nameable(t.Key(), seen) && g.nameable(t.Elem(), seen)
	case *types.Chan:
		return g.nameable(t.Elem(), seen)
	case *types.Signature:
		for i := 0; i < t.Params().Len(); i++ {
			if !g.nameable(t.Params().At(i).Type(), seen) {
				return false
			}
		}

		for i := 0; i < t.Results().Len(); i++ {
			if !g.nameable(t.Results().At(i).Type(), seen) {
				return false
			}
		}

		return true
	case *types.Struct:
		for i := 0; i < t.NumFields(); i++ {
			f := t.Field(i)
			if !f.Exported() && f.Pkg() != g.target {
				return false
			}

			if !g.nameable(f.Type(), seen) {
				return false
			}
		}

		return true
	case *types.Interface:
		for i := 0; i < t.NumMethods(); i++ {
			m := t.Method(i)
			if !m.Exported() && m.Pkg() != g.target {
				return false
			}

			if !g.nameable(m.Type(), seen) {
				return false
			}
		}

		return true
	}

	// type parameters, tuples, unions
	return false
}

func (g *stubGen) objAccessible(obj *types.TypeName) bool {
	if obj.Pkg() == nil || obj.Pkg() == g.target {
		return true // universe scope or the copied package
	}

	return obj.Exported() && g.importAllowed(obj.Pkg().Path())
}

// importAllowed applies the internal packages rule for the generated package.
func (g *stubGen) importAllowed(path string) bool {
	idx := strings.LastIndex(path, "/internal/")
	switch {
	case strings.HasSuffix(path, "/internal"):
		idx = len(path) - len("/internal")
	case strings.HasPrefix(path, "internal/") || path == "internal":
		return !strings.Contains(path, ".") // std internal packages
	}

	if idx < 0 {
		return true
	}

	parent := path[:idx]

	return strings.HasPrefix(g.importer+"/", parent+"/")
}

func isError(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

func isContext(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}

	return named.Obj().Pkg().Path() == "context" && named.Obj().Name() == "Context"
}

func isInterface(t types.Type) bool {
	_, ok := t.Underlying().(*types.Interface)

	return ok
}

func isNonEmptyInterface(t types.Type) bool {
	iface, ok := t.Underlying().(*types.Interface)

	return ok && iface.NumMethods() > 0
}

const maxStructDepth = 5

// receiverExpr returns a composite literal of the receiver type with stubbed
// interface fields, function fields, filled scalar fields and recursively
// populated structs of the current module.
func (g *stubGen) receiverExpr(t types.Type) (string, bool) {
	named, ok := t.(*types.Named)
	if !ok || named.TypeParams().Len() > 0 {
		return "", false // generic receivers are not supported
	}

	st, ok := named.Underlying().(*types.Struct)
	if !ok {
		return "", false
	}

	return g.structLiteral(named, st, map[string]int{}, 0), true
}

// maxSameType limits how many times one struct type may repeat in the chain
// of nested literals (self-referencing types like linked lists).
const maxSameType = 2

func (g *stubGen) structLiteral(t types.Type, st *types.Struct, visiting map[string]int, depth int) string {
	key := types.TypeString(t, nil)
	visiting[key]++
	defer func() { visiting[key]-- }()

	var fields []string
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if !f.Exported() && f.Pkg() != g.target {
			continue // cannot set unexported fields of another package
		}

		if !g.nameable(f.Type(), map[types.Type]bool{}) {
			continue
		}

		// a builder field of a struct from another package, e.g. Builder of
		// pkg/postgres.Postgres set with PlaceholderFormat in its constructor
		if isSquirrelBuilder(f.Type()) && g.placeholder == "" {
			fields = append(fields, fmt.Sprintf("%s: %s,", f.Name(), g.builderExpr(g.fieldPlaceholder(f))))

			continue
		}

		if expr, ok := g.fieldExpr(f.Type(), visiting, depth); ok {
			fields = append(fields, fmt.Sprintf("%s: %s,", f.Name(), expr))
		}
	}

	if len(fields) == 0 {
		return g.typeStr(t) + "{}"
	}

	return g.typeStr(t) + "{\n" + strings.Join(fields, "\n") + "\n}"
}

// builderExpr returns squirrel.StatementBuilder with the placeholder format,
// the default one (?) when placeholder is empty.
func (g *stubGen) builderExpr(placeholder string) string {
	sq := g.imp(squirrelPath, "squirrel")
	if placeholder == "" {
		return sq + ".StatementBuilder"
	}

	return fmt.Sprintf("%s.StatementBuilder.PlaceholderFormat(%s.%s)", sq, sq, placeholder)
}

// fieldPlaceholder returns the placeholder format found in the sources of the
// package that declares field f.
func (g *stubGen) fieldPlaceholder(f *types.Var) string {
	file := g.fset.Position(f.Pos()).Filename
	if file == "" {
		return ""
	}

	dir := filepath.Dir(file)
	if p, ok := g.dirPlaceholders[dir]; ok {
		return p
	}

	files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
	g.dirPlaceholders[dir] = detectPlaceholder(files)

	return g.dirPlaceholders[dir]
}

// fieldExpr returns an expression for a struct field of type t; false means
// the field keeps its zero value.
func (g *stubGen) fieldExpr(t types.Type, visiting map[string]int, depth int) (string, bool) {
	switch {
	case isSquirrelBuilder(t):
		return g.builderExpr(g.placeholder), true
	case isError(t):
		return "", false
	case isContext(t):
		return g.valueExpr(t), true
	case isNonEmptyInterface(t):
		name, ok := g.stubFor(t)
		if !ok {
			return "", false
		}

		return "&" + name + "{}", true
	}

	switch u := t.Underlying().(type) {
	case *types.Basic:
		return g.valueExpr(t), true
	case *types.Signature:
		return g.funcLiteral(u), true
	case *types.Struct:
		if g.canExpand(t, visiting, depth) {
			return g.structLiteral(t, u, visiting, depth+1), true
		}
	case *types.Pointer:
		elem := u.Elem()
		st, ok := elem.Underlying().(*types.Struct)
		if ok && g.canExpand(elem, visiting, depth) {
			return "&" + g.structLiteral(elem, st, visiting, depth+1), true
		}
	}

	// third-party structs and pointers (*sql.DB, *zap.Logger...), slices,
	// maps and channels keep zero values: a zero value of a foreign type is
	// not safer than nil
	return "", false
}

// canExpand reports whether a struct type t should be populated recursively:
// anonymous structs and named structs of the current module.
func (g *stubGen) canExpand(t types.Type, visiting map[string]int, depth int) bool {
	if depth >= maxStructDepth || visiting[types.TypeString(t, nil)] >= maxSameType {
		return false
	}

	if _, anonymous := types.Unalias(t).(*types.Struct); anonymous {
		return true
	}

	return g.isModuleType(t)
}

// isModuleType reports whether t is a named type declared in the current module.
func (g *stubGen) isModuleType(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.Obj().Pkg() == nil || named.TypeParams().Len() > 0 {
		return false
	}

	path := named.Obj().Pkg().Path()

	return named.Obj().Pkg() == g.target ||
		(g.modulePath != "" && (path == g.modulePath || strings.HasPrefix(path, g.modulePath+"/")))
}

const squirrelPath = "github.com/Masterminds/squirrel"

func isSquirrelBuilder(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}

	return named.Obj().Pkg().Path() == squirrelPath && named.Obj().Name() == "StatementBuilderType"
}

var placeholderRe = regexp.MustCompile(`PlaceholderFormat\(\s*(?:\w+\.)?(Dollar|Question|Colon|AtP)\s*\)`)

// detectPlaceholder finds the squirrel placeholder format used in the package
// (usually set in a constructor, which showsql does not call).
func detectPlaceholder(files []string) string {
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}

		if m := placeholderRe.FindSubmatch(data); m != nil {
			return string(m[1])
		}
	}

	return ""
}

// CallInfo is type information about a call like x.Method(args).
type CallInfo struct {
	// ValueRecv means x is a value, not a package name
	ValueRecv bool
	// Squirrel means Method is declared in the squirrel package (a builder
	// method like Select, not a database call)
	Squirrel bool
	// AutoIdx is the index of the query argument found by its type, -1 when
	// the call does not look like a database call; AutoSqlizer means it is a
	// Sqlizer, not a string
	AutoIdx     int
	AutoSqlizer bool
	// AutoArgsIdx is the index of the query arguments for a string query: the
	// variable assigned from the same ToSql() call (sql, args, err :=
	// q.ToSql()), wherever it is; -1 when there is no such argument
	AutoArgsIdx int
	// RunsItself means the receiver is a squirrel builder that runs the
	// query: q.RunWith(db).QueryContext(ctx), q.QueryRow().Scan(&v)
	RunsItself bool
}

// squirrelRunMethods are the methods of squirrel builders that run the query
// with the runner set by RunWith.
var squirrelRunMethods = map[string]bool{
	"Exec": true, "ExecContext": true,
	"Query": true, "QueryContext": true,
	"QueryRow": true, "QueryRowContext": true,
	"Scan": true, "ScanContext": true,
}

// squirrelWithFuncs are the squirrel functions that run a Sqlizer.
var squirrelWithFuncs = map[string]bool{
	"ExecWith": true, "ExecContextWith": true,
	"QueryWith": true, "QueryContextWith": true,
	"QueryRowWith": true, "QueryRowContextWith": true,
}

// callKey identifies a call by the file name (without directory), line and
// receiver expression: "store.go:42:r.db".
func callKey(file string, line int, recv string) string {
	return fmt.Sprintf("%s:%d:%s", filepath.Base(file), line, recv)
}

// collectCalls returns type information about selector calls in all files of
// the package.
func collectCalls(pkg *packages.Package) map[string]CallInfo {
	result := map[string]CallInfo{}

	if pkg.TypesInfo == nil {
		return result
	}

	info := pkg.TypesInfo

	modulePath := ""
	if pkg.Module != nil {
		modulePath = pkg.Module.Path
	}

	for _, f := range pkg.Syntax {
		toSQLVars := toSQLVariables(f, info)

		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}

			sel, ok := callSelector(call)
			if !ok {
				return true
			}

			var ci CallInfo

			if tv, ok := info.Types[sel.X]; ok && tv.IsValue() {
				ci.ValueRecv = true
			}

			var obj types.Object
			if selection, ok := info.Selections[sel]; ok {
				obj = selection.Obj()
			} else {
				obj = info.Uses[sel.Sel] // package-level function
			}

			ci.Squirrel = obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == squirrelPath

			ci.AutoIdx, ci.AutoSqlizer, ci.AutoArgsIdx = autoQueryArg(call, obj, pkg.Types, modulePath, info, toSQLVars)

			if ci.Squirrel {
				switch name := sel.Sel.Name; {
				case squirrelRunMethods[name] && hasToSQL(info.TypeOf(sel.X)):
					ci.RunsItself = true
				case squirrelWithFuncs[name]:
					// sq.ExecWith(db, q): a database call with a Sqlizer argument
					for i, arg := range call.Args {
						if t := info.TypeOf(arg); t != nil && hasToSQL(t) {
							ci.Squirrel, ci.AutoIdx, ci.AutoSqlizer = false, i, true

							break
						}
					}
				}
			}

			pos := pkg.Fset.Position(call.Pos())
			key := callKey(pos.Filename, pos.Line, exprSource(sel.X, pkg.Fset))
			result[key] = ci

			return true
		})
	}

	return result
}

// autoQueryArg finds the query argument of a database call by its type,
// whatever the method is called:
//   - a Sqlizer (a value with a ToSql method, e.g. a squirrel builder), or
//   - a string variable assigned from ToSql(): sql, args, err := q.ToSql().
//
// To skip helpers, loggers and the like, the called function must return an
// error as its last result, or a single row with a Scan method (QueryRow of
// pgx and database/sql), and must not be declared in squirrel, in the
// standard library (except database/sql) or in the package itself (its code
// is executed and analyzed anyway; interface methods are allowed).
func autoQueryArg(
	call *ast.CallExpr,
	callee types.Object,
	target *types.Package,
	modulePath string,
	info *types.Info,
	toSQLVars map[types.Object]types.Object,
) (queryIdx int, sqlizer bool, argsIdx int) {
	sig, ok := info.TypeOf(call.Fun).(*types.Signature)
	if !ok || !returnsErrorOrRow(sig) {
		return -1, false, -1
	}

	if callee != nil && callee.Pkg() != nil {
		path := callee.Pkg().Path()

		switch {
		case path == squirrelPath:
			return -1, false, -1
		case callee.Pkg() == target && !isInterfaceMethod(callee):
			// a function or method with a body (a wrapper): it is executed
			// and the database call inside it is detected; methods of
			// interfaces declared in the package (type DB interface) are
			// database calls
			return -1, false, -1
		case isStdPackage(path, modulePath) && path != "database/sql":
			return -1, false, -1
		}
	}

	argObject := func(arg ast.Expr) types.Object {
		if ident, ok := ast.Unparen(arg).(*ast.Ident); ok {
			return info.ObjectOf(ident)
		}

		return nil
	}

	for i, arg := range call.Args {
		if t := info.TypeOf(arg); t != nil && hasToSQL(t) {
			return i, true, -1
		}
	}

	for i, arg := range call.Args {
		obj := argObject(arg)
		if obj == nil {
			continue
		}

		argsObj, ok := toSQLVars[obj]
		if !ok {
			continue
		}

		argsIdx := -1
		for j, other := range call.Args {
			if argsObj != nil && argObject(other) == argsObj {
				argsIdx = j

				break
			}
		}

		return i, false, argsIdx
	}

	// a string literal with SQL: the first argument or the first after the
	// context, the rest are the query arguments
	if i := sqlLiteralArg(call, info); i >= 0 {
		return i, false, -1
	}

	return -1, false, -1
}

// returnsErrorOrRow reports whether the last result of sig is an error, or
// sig returns a single value with a Scan method: QueryRow(...) pgx.Row and
// QueryRow(...) *sql.Row return the error from Scan.
func returnsErrorOrRow(sig *types.Signature) bool {
	results := sig.Results()

	switch {
	case results.Len() == 0:
		return false
	case isError(results.At(results.Len() - 1).Type()):
		return true
	case results.Len() == 1:
		obj, _, _ := types.LookupFieldOrMethod(results.At(0).Type(), true, nil, "Scan")
		_, ok := obj.(*types.Func)

		return ok
	}

	return false
}

// sqlLiteralArg returns the index of the query passed as a string constant
// that looks like SQL: Exec("UPDATE ...", args...) or Exec(ctx, "UPDATE ...",
// args...); -1 otherwise.
func sqlLiteralArg(call *ast.CallExpr, info *types.Info) int {
	idx := 0
	if len(call.Args) > 0 && isContext(info.TypeOf(call.Args[0])) {
		idx = 1
	}

	if idx >= len(call.Args) {
		return -1
	}

	tv, ok := info.Types[call.Args[idx]]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.String || !looksLikeSQL(constant.StringVal(tv.Value)) {
		return -1
	}

	return idx
}

var sqlStatementRe = regexp.MustCompile(
	`(?i)^\s*(select|insert|update|delete|with|merge|upsert|replace|call|truncate|create|alter|drop|values|show|explain)\b`)

// looksLikeSQL reports whether s starts with an SQL statement keyword.
func looksLikeSQL(s string) bool {
	return sqlStatementRe.MatchString(s)
}

// isInterfaceMethod reports whether obj is a method of an interface.
func isInterfaceMethod(obj types.Object) bool {
	fn, ok := obj.(*types.Func)
	if !ok {
		return false
	}

	recv := fn.Signature().Recv()

	return recv != nil && types.IsInterface(recv.Type())
}

// toSQLVariables returns the variables assigned from the first result of a
// ToSql() call in the file, mapped to the variable of the second result (the
// query arguments), nil when it is not assigned (sql, _, err := q.ToSql()).
func toSQLVariables(f *ast.File, info *types.Info) map[types.Object]types.Object {
	result := map[types.Object]types.Object{}

	object := func(expr ast.Expr) types.Object {
		if ident, ok := expr.(*ast.Ident); ok {
			return info.ObjectOf(ident) // nil for _
		}

		return nil
	}

	add := func(lhs []ast.Expr, rhs []ast.Expr) {
		if len(lhs) == 0 || len(rhs) != 1 || !isToSQLCall(rhs[0]) {
			return
		}

		sqlObj := object(lhs[0])
		if sqlObj == nil {
			return
		}

		var argsObj types.Object
		if len(lhs) > 1 {
			argsObj = object(lhs[1])
		}

		result[sqlObj] = argsObj
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.AssignStmt:
			add(s.Lhs, s.Rhs)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(s.Names))
			for i, name := range s.Names {
				lhs[i] = name
			}

			add(lhs, s.Values)
		}

		return true
	})

	return result
}

func isToSQLCall(expr ast.Expr) bool {
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}

	sel, ok := call.Fun.(*ast.SelectorExpr)

	return ok && sel.Sel.Name == "ToSql"
}

// hasToSQL reports whether t has a ToSql method (implements squirrel.Sqlizer).
func hasToSQL(t types.Type) bool {
	obj, _, _ := types.LookupFieldOrMethod(t, true, nil, "ToSql")
	_, ok := obj.(*types.Func)

	return ok
}

// isStdPackage reports whether path is a standard library package: its first
// element has no dot (fmt, database/sql), unlike github.com/... Packages of
// the current module are never standard, even when the module path has no dot
// (module test, module myapp).
func isStdPackage(path, modulePath string) bool {
	if modulePath != "" && (path == modulePath || strings.HasPrefix(path, modulePath+"/")) {
		return false
	}

	first, _, _ := strings.Cut(path, "/")

	return !strings.Contains(first, ".")
}
