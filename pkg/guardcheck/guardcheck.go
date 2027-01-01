// Package guardcheck lets a service's tests pin "every RPC is guarded" so a
// handler added later without an authorisation call fails CI instead of being
// reachable by any authenticated caller.
//
// It is a static check: for each method of a generated Connect handler
// interface that the receiver implements, the method body (following calls to
// other methods on the same receiver) must call one of the guard names.
package guardcheck

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// Unguarded returns, sorted, the handler's methods declared on receiver in the
// non-test files of dir that never reach a call to one of guards. Methods
// listed in exempt are skipped; methods the receiver does not declare (for
// example ones promoted from an embedded Unimplemented handler) are not
// checked. It errors if receiver declares no methods at all, which would
// otherwise make a typo in the receiver name pass silently.
func Unguarded(dir, receiver string, handler reflect.Type, guards, exempt []string) ([]string, error) {
	files, err := parseNonTestFiles(token.NewFileSet(), dir)
	if err != nil {
		return nil, fmt.Errorf("guardcheck: parse %s: %w", dir, err)
	}

	decls := map[string]*ast.FuncDecl{}
	for _, file := range files {
		for _, d := range file.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if ok && fd.Recv != nil && fd.Body != nil && receiverName(fd) == receiver {
				decls[fd.Name.Name] = fd
			}
		}
	}
	if len(decls) == 0 {
		return nil, fmt.Errorf("guardcheck: receiver %q declares no methods in %s", receiver, dir)
	}

	var out []string
	for i := 0; i < handler.NumMethod(); i++ {
		name := handler.Method(i).Name
		fd, ok := decls[name]
		if !ok || slices.Contains(exempt, name) {
			continue
		}
		if !reachesGuard(fd, decls, guards, map[string]bool{}) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, nil
}

func receiverName(fd *ast.FuncDecl) string {
	t := fd.Recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

func reachesGuard(fd *ast.FuncDecl, decls map[string]*ast.FuncDecl, guards []string, seen map[string]bool) bool {
	if seen[fd.Name.Name] {
		return false
	}
	seen[fd.Name.Name] = true
	found := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := calleeName(call)
		if slices.Contains(guards, name) {
			found = true
			return false
		}
		if next, ok := decls[name]; ok && reachesGuard(next, decls, guards, seen) {
			found = true
			return false
		}
		return true
	})
	return found
}

func calleeName(call *ast.CallExpr) string {
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel.Name
	case *ast.Ident:
		return f.Name
	}
	return ""
}

// parseNonTestFiles parses every non-test .go file directly in dir. Like the deprecated parser.ParseDir it
// ignores build constraints, so a file for any platform is checked.
func parseNonTestFiles(fset *token.FileSet, dir string) ([]*ast.File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}
