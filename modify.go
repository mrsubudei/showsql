package showsql

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"

	"github.com/pkg/errors"
)

// CopyAndModifyFiles copies the Go files of srcDir to destDir and inserts the
// printing code before the database calls of each file (calls and signatures
// are keyed by the file name without directory).
func CopyAndModifyFiles(
	srcDir, destDir string,
	calls map[string]map[int]CallData,
	signatures map[string]map[token.Pos]SignatureData,
) error {
	err := os.MkdirAll(destDir, os.ModePerm)
	if err != nil {
		return errors.Wrap(err, "os.MkdirAll: failed to create destination directory")
	}

	err = filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return errors.Wrap(err, "filepath.Walk")
		}

		if info.IsDir() && path != srcDir {
			return filepath.SkipDir
		}

		relPath, err := filepath.Rel(srcDir, path)
		if err != nil {
			return errors.Wrap(err, "filepath.Rel")
		}

		destPath := filepath.Join(destDir, relPath)

		base := filepath.Base(path)
		err = copyFile(path, destPath, calls[base], signatures[base])

		return errors.Wrap(err, "copyFile")
	})

	return errors.Wrap(err, "filepath.Walk")
}

func copyFile(
	src, dest string,
	callDataMap map[int]CallData,
	signatureMap map[token.Pos]SignatureData,
) (err error) {
	if !strings.HasSuffix(src, ".go") {
		return nil
	}

	file, err := os.Open(src)
	if err != nil {
		return errors.Wrap(err, "os.Open")
	}
	defer func() { _ = file.Close() }() // read-only: nothing to lose

	f, err := os.OpenFile(dest, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return errors.Wrap(err, "os.OpenFile")
	}

	// a write error may be reported only by Close
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = errors.Wrap(closeErr, "f.Close")
		}
	}()

	writer := bufio.NewWriter(f)
	scanner := bufio.NewScanner(file)

	lineNumber := 0
	isPackage := true

	// zero values of the results are declared with package-level aliases: in
	// the function body a parameter may shadow the package of the result type
	// (func Create(group *group.Group) (*group.Group, error))
	var aliases strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		lineNumber++

		if isPackage && strings.Contains(line, "package") && !strings.Contains(line, "/") {
			_, err := writer.WriteString("package main\n")
			if err != nil {
				return errors.Wrap(err, "writer.WriteString")
			}

			isPackage = false

			continue
		}

		callData, hasCallData := callDataMap[lineNumber]
		if !hasCallData {
			_, err := writer.WriteString(line + "\n")
			if err != nil {
				return errors.Wrap(err, "writer.WriteString")
			}

			continue
		}

		signatureData, hasSignatureData := signatureMap[callData.ParentFunc]
		if !hasSignatureData {
			// unsupported function (e.g. generic receiver): leave the call as is,
			// it only matters if the target method reaches it
			_, err := writer.WriteString(line + "\n")
			if err != nil {
				return errors.Wrap(err, "writer.WriteString")
			}

			continue
		}

		returns := make([]string, len(signatureData.Returns))
		for i, typ := range signatureData.Returns {
			returns[i] = typ
			if mentionsAny(typ, signatureData.LocalTypes) {
				continue // not visible at the package level
			}

			returns[i] = fmt.Sprintf("showsqlRet%d_%d", lineNumber, i)
			fmt.Fprintf(&aliases, "type %s = %s\n", returns[i], typ)
		}

		if err := addPrintLines(writer, callData, returns); err != nil {
			return errors.Wrap(err, "addPrintLines")
		}

		_, err := writer.WriteString(line + "\n")
		if err != nil {
			return errors.Wrap(err, "writer.WriteString")
		}
	}

	if aliases.Len() > 0 {
		if _, err := writer.WriteString("\n" + aliases.String()); err != nil {
			return errors.Wrap(err, "writer.WriteString")
		}
	}

	if err := writer.Flush(); err != nil {
		return errors.Wrap(err, "writer.Flush")
	}

	err = scanner.Err()

	return errors.Wrap(err, "scanner.Err")
}

// mentionsAny reports whether the type expression typ uses one of names.
// An expression that cannot be parsed is treated as using them.
func mentionsAny(typ string, names map[string]bool) bool {
	expr, err := parser.ParseExpr(typ)
	if err != nil {
		return true
	}

	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if ident, ok := n.(*ast.Ident); ok && names[ident.Name] {
			found = true
		}

		return !found
	})

	return found
}

// addPrintLines prints the query before a db call. Then, if the db call is
// made on a generated stub, the call is executed (the stub does nothing) and
// the method goes on to the next queries; otherwise the method returns early,
// since there is no database connection.
func addPrintLines(writer *bufio.Writer, callData CallData, returns []string) error {
	var sb strings.Builder

	if callData.IsSqlizer {
		fmt.Fprintf(&sb, "ShowsqlPrintSqlizer(%s)\n", callData.SqlizerVarName)
	} else {
		fmt.Fprintf(&sb, "ShowsqlPrint(%s, %s, nil)\n", callData.SqlVarName, callData.SqlArgsVarName)
	}

	if callData.CheckStub {
		fmt.Fprintf(&sb, "if !showsqlIsStub(func() interface{} { return %s }) {\n", callData.RecvExpr)
	} else {
		sb.WriteString("{\n")
	}

	args := make([]string, 0, len(returns))
	for i, val := range returns {
		fmt.Fprintf(&sb, "var showsqlArg%d %s\n", i, val)
		args = append(args, fmt.Sprintf("showsqlArg%d", i))
	}

	fmt.Fprintf(&sb, "return %s\n}\n", strings.Join(args, ", "))

	_, err := writer.WriteString(sb.String())

	return errors.Wrap(err, "writer.WriteString")
}
