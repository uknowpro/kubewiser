// Package sourcecode discovers explicitly supported dependencies in local source.
package sourcecode

import (
	"context"
	"fmt"
	"go/ast"
	"go/build/constraint"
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
	File        string
	Line        int
	Address     string
	Environment string
}

type GoHTTPOptions struct {
	IncludeTests     bool
	IncludeVendor    bool
	IncludeGenerated bool
}

func ScanGoHTTP(ctx context.Context, path string, options GoHTTPOptions) ([]HTTPHint, int, error) {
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
			base := strings.ToLower(entry.Name())
			if name != path && (base == "vendor" && !options.IncludeVendor ||
				base == "testdata" && !options.IncludeTests || strings.HasPrefix(base, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(name, ".go") ||
			strings.HasSuffix(name, "_test.go") && !options.IncludeTests {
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
		if ast.IsGenerated(file) && !options.IncludeGenerated {
			return nil
		}
		if info.IsDir() && requiresIgnoreBuildTag(file) {
			return nil
		}
		httpAliases := importAliases(file, "net/http", "http")
		osAliases := importAliases(file, "os", "os")
		changed := reassignedIdentifiers(file)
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
			if !ok || pkg.Obj != nil || !httpAliases[pkg.Name] {
				return true
			}
			i, supported := httpURLIndex(selector.Sel.Name)
			if !supported || i >= len(call.Args) {
				return true
			}
			hint := HTTPHint{File: filepath.Base(name), Line: flags.Position(call.Args[i].Pos()).Line}
			if value, ok := stringLiteral(call.Args[i]); ok {
				hint.Address = value
			} else if key, ok := environmentLookup(call.Args[i], osAliases, changed); ok {
				hint.Environment = key
			} else {
				skipped++
				return true
			}
			hints = append(hints, hint)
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

// A Go tool with the conventional ignore tag can still be run by naming its file.
func requiresIgnoreBuildTag(file *ast.File) bool {
	legacyIgnore := false
	for _, group := range file.Comments {
		if group.Pos() >= file.Package {
			break
		}
		for _, comment := range group.List {
			modern := constraint.IsGoBuild(comment.Text)
			if !modern && (group == file.Doc || !constraint.IsPlusBuild(comment.Text)) {
				continue
			}
			expr, _ := constraint.Parse(comment.Text)
			tag, ok := expr.(*constraint.TagExpr)
			ignore := ok && tag.Tag == "ignore"
			if modern {
				return ignore
			}
			legacyIgnore = legacyIgnore || ignore
		}
	}
	return legacyIgnore
}

func importAliases(file *ast.File, path, defaultName string) map[string]bool {
	aliases := map[string]bool{}
	for _, imported := range file.Imports {
		name, _ := strconv.Unquote(imported.Path.Value)
		if name != path {
			continue
		}
		alias := defaultName
		if imported.Name != nil {
			alias = imported.Name.Name
		}
		if alias != "." && alias != "_" {
			aliases[alias] = true
		}
	}
	return aliases
}

func stringLiteral(e ast.Expr) (string, bool) {
	value, ok := ast.Unparen(e).(*ast.BasicLit)
	if !ok || value.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(value.Value)
	return s, err == nil
}

func reassignedIdentifiers(file *ast.File) map[*ast.Object]bool {
	changed := map[*ast.Object]bool{}
	mark := func(e ast.Expr, initializer ast.Node) {
		id, ok := ast.Unparen(e).(*ast.Ident)
		if ok && id.Obj != nil && id.Obj.Decl != initializer {
			changed[id.Obj] = true
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				mark(lhs, n)
			}
		case *ast.RangeStmt:
			if n.Key != nil {
				mark(n.Key, n)
			}
			if n.Value != nil {
				mark(n.Value, n)
			}
		case *ast.IncDecStmt:
			mark(n.X, n)
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				mark(n.X, n)
			}
		}
		return true
	})
	return changed
}

func environmentLookup(arg ast.Expr, aliases map[string]bool, changed map[*ast.Object]bool) (string, bool) {
	e := ast.Unparen(arg)
	if id, ok := e.(*ast.Ident); ok && id.Obj != nil && !changed[id.Obj] {
		// Only local short declarations have a clear initialization order here.
		if decl, ok := id.Obj.Decl.(*ast.AssignStmt); ok && decl.Tok == token.DEFINE &&
			decl.End() < id.Pos() && len(decl.Lhs) == len(decl.Rhs) {
			for i, lhs := range decl.Lhs {
				if original, ok := lhs.(*ast.Ident); ok && original.Obj == id.Obj {
					e = ast.Unparen(decl.Rhs[i])
					break
				}
			}
		}
	}
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return "", false
	}
	fn, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "Getenv" {
		return "", false
	}
	pkg, ok := fn.X.(*ast.Ident)
	if !ok || pkg.Obj != nil || !aliases[pkg.Name] {
		return "", false
	}
	key, ok := stringLiteral(call.Args[0])
	return key, ok && key != "" && len(key) <= 253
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
