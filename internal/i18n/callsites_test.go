package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var indexed = regexp.MustCompile(`%\[(\d+)\]`)

// verbCount returns how many arguments a message consumes.
func verbCount(s string) int {
	if m := indexed.FindAllStringSubmatch(s, -1); len(m) > 0 {
		hi := 0
		for _, x := range m {
			if n, _ := strconv.Atoi(x[1]); n > hi {
				hi = n
			}
		}
		return hi
	}
	return len(verb.FindAllString(s, -1))
}

// TestCallSites parses every Go file in the module and checks that each
// i18n.T / i18n.Errorf call uses a known key with the right number of arguments.
func TestCallSites(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	checked := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "build" || d.Name() == "dist" || strings.HasPrefix(d.Name(), ".")) && p != root {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			// i18n.T(key, args...), i18n.Errorf(key, args...) and the app's
			// tr(err, key, args...) helper.
			args := call.Args
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "tr" && len(args) > 1 {
				args = args[1:]
			} else {
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || (sel.Sel.Name != "T" && sel.Sel.Name != "Errorf") {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "i18n" || len(args) == 0 {
					return true
				}
			}
			lit, ok := args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			key, _ := strconv.Unquote(lit.Value)
			pos := fset.Position(call.Pos())
			m, ok := messages[key]
			if !ok {
				t.Errorf("%s: unknown message key %q", pos, key)
				return true
			}
			want := 0
			for _, lang := range Languages {
				want = max(want, verbCount(m[lang]))
			}
			if got := len(args) - 1; want != got {
				t.Errorf("%s: %q expects %d args, got %d", pos, key, want, got)
			}
			checked++
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 20 {
		t.Fatalf("only %d call sites checked; is the walk broken?", checked)
	}
}
