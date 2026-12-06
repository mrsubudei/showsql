package showsql

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/eiannone/keyboard"
	"github.com/pkg/errors"
)

// Navigate lets the user choose a file and a method with arrow keys and then
// prints the queries of the method.
func Navigate(flags Flags) error {
	fileName, method, err := pickMethod()
	if err != nil || method == "" {
		return err
	}

	clearScreen()
	// the command to run the same without navigation
	command := append([]string{"showsql", "-p=" + shellQuote(fileName), "-m=" + shellQuote(method)},
		flags.CommandArgs()...)
	fmt.Printf("%s\n\n", strings.Join(command, " "))

	return Handle(fileName, method, flags)
}

// pickMethod returns the chosen file and method; an empty method means the
// user exited. The keyboard is closed before returning, so the output of the
// generated program is not printed in raw terminal mode.
func pickMethod() (string, string, error) {
	if err := keyboard.Open(); err != nil {
		return "", "", errors.Wrap(err, "keyboard.Open")
	}
	defer func() { _ = keyboard.Close() }()

	currentPath := "."

	for {
		entries, err := listDirectoriesAndFiles(currentPath)
		if err != nil {
			return "", "", errors.Wrap(err, "listDirectoriesAndFiles")
		}

		idx, ok, err := chooseItem(entries)
		if err != nil || !ok {
			return "", "", err
		}

		path := filepath.Join(currentPath, entries[idx])
		if !strings.HasSuffix(path, ".go") {
			currentPath = path

			continue
		}

		methods, err := getAllMethods(path)
		if err != nil {
			return "", "", errors.Wrap(err, "getAllMethods")
		}

		idx, ok, err = chooseItem(methods)
		if err != nil || !ok {
			return "", "", err
		}

		if idx == 0 { // ".."
			continue
		}

		return path, methods[idx], nil
	}
}

// chooseItem shows items and returns the index of the chosen one; false means
// the user pressed Esc.
func chooseItem(items []string) (int, bool, error) {
	selected := 0

	for {
		clearScreen()

		for i, item := range items {
			if i == selected {
				fmt.Printf("-> %s\n", item)
			} else {
				fmt.Printf("   %s\n", item)
			}
		}

		_, key, err := keyboard.GetKey()
		if err != nil {
			return 0, false, errors.Wrap(err, "keyboard.GetKey")
		}

		switch key {
		case keyboard.KeyArrowUp:
			selected--
			if selected < 0 {
				selected = len(items) - 1
			}
		case keyboard.KeyArrowDown:
			selected++
			if selected >= len(items) {
				selected = 0
			}
		case keyboard.KeyEnter:
			return selected, true, nil
		case keyboard.KeyEsc, keyboard.KeyCtrlC:
			return 0, false, nil
		}
	}
}

func listDirectoriesAndFiles(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, errors.Wrap(err, "os.ReadDir")
	}

	dirs := []string{".."}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") || (!entry.IsDir() && !strings.HasSuffix(entry.Name(), ".go")) {
			continue
		}

		dirs = append(dirs, entry.Name())
	}

	return dirs, nil
}

func clearScreen() {
	fmt.Print("\033[H\033[2J")
}

// getAllMethods returns ".." followed by the exported methods of the file.
// A method declared on several types is shown as "Struct.Method".
func getAllMethods(fileName string) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, fileName, nil, parser.AllErrors)
	if err != nil {
		return nil, errors.Wrap(err, "parser.ParseFile")
	}

	structsByMethod := map[string][]string{}
	for _, data := range ExtractSignature(file) {
		if !data.IsDecl || data.StructName == "" || data.IsGeneric ||
			!unicode.IsUpper([]rune(data.MethodName)[0]) {
			continue
		}

		structsByMethod[data.MethodName] = append(structsByMethod[data.MethodName], data.StructName)
	}

	var methods []string
	for method, structs := range structsByMethod {
		if len(structs) == 1 {
			methods = append(methods, method)

			continue
		}

		for _, s := range structs {
			methods = append(methods, s+"."+method)
		}
	}

	sort.Strings(methods)

	return append([]string{".."}, methods...), nil
}

// CommandArgs returns the command line flags that differ from the defaults.
func (f Flags) CommandArgs() []string {
	var args []string

	for _, flag := range []struct {
		set  bool
		name string
	}{
		{f.KeepGenerated, "-k"},
		{f.AllIntsZero, "-i"},
		{f.AllStrsEmpty, "-s"},
		{f.AllboolsFalse, "-b"},
		{f.AllTimeEmpty, "-t"},
	} {
		if flag.set {
			args = append(args, flag.name)
		}
	}

	if f.ElemsCount != 1 {
		args = append(args, fmt.Sprintf("-n=%d", f.ElemsCount))
	}

	if f.QueriesFile != "" {
		args = append(args, "-f="+shellQuote(f.QueriesFile))
	}

	return args
}

var shellSafeRe = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// shellQuote quotes s for a shell when it contains spaces or special
// characters: my dir/x.go -> 'my dir/x.go'.
func shellQuote(s string) string {
	if shellSafeRe.MatchString(s) {
		return s
	}

	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
