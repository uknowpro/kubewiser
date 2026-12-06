// Package sourcecode discovers explicitly supported dependencies in local source.
package sourcecode

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/uknowpro/kubewiser/internal/manifest"
)

type HTTPHint struct {
	File    string
	Line    int
	Address string
}

func ScanGoHTTP(ctx context.Context, path string) ([]HTTPHint, int, error) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return nil, 0, fmt.Errorf("Go source requires a local regular file or directory")
	}
	flags := token.NewFileSet()
	var hints []HTTPHint
	skipped, files, total := 0, 0, 0
	err = filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("cannot walk Go source")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if name != path && (entry.Name() == "vendor" || entry.Name() == "testdata" || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		files++
		if files > 2000 {
			return fmt.Errorf("Go source file limit exceeded")
		}
		content, err := manifest.ReadBounded(name, 1<<20)
		if err != nil {
			return fmt.Errorf("cannot read bounded Go source")
		}
		total += len(content)
		if total > 16<<20 {
			return fmt.Errorf("Go source total size limit exceeded")
		}
		file, err := parser.ParseFile(flags, name, content, parser.ParseComments)
		if err != nil {
			skipped++
			return nil
		}
		if ast.IsGenerated(file) {
			return nil
		}
		aliases := map[string]bool{}
		for _, imported := range file.Imports {
			importPath, _ := strconv.Unquote(imported.Path.Value)
			if importPath != "net/http" {
				continue
			}
			alias := "http"
			if imported.Name != nil {
				alias = imported.Name.Name
			}
			if alias != "." && alias != "_" {
				aliases[alias] = true
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := selector.X.(*ast.Ident)
			if !ok || pkg.Obj != nil || !aliases[pkg.Name] {
				return true
			}
			i, supported := httpURLIndex(selector.Sel.Name)
			if !supported || i >= len(call.Args) {
				return true
			}
			literal, ok := call.Args[i].(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				skipped++
				return true
			}
			addr, err := strconv.Unquote(literal.Value)
			if err == nil {
				hints = append(hints, HTTPHint{File: filepath.Base(name), Line: flags.Position(literal.Pos()).Line, Address: addr})
			}
			return len(hints) <= 10000
		})
		if len(hints) > 10000 {
			return fmt.Errorf("Go source dependency limit exceeded")
		}
		return nil
	})
	if err == nil && files == 0 {
		err = fmt.Errorf("no supported Go source files")
	}
	return hints, skipped, err
}

func httpURLIndex(name string) (int, bool) {
	switch name {
	case "Get", "Head", "Post", "PostForm":
		return 0, true
	case "NewRequest":
		return 1, true
	case "NewRequestWithContext":
		return 2, true
	default:
		return 0, false
	}
}
