package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestWritesGoThroughWrite fails when store code writes or opens a transaction on s.db
// anywhere but in write() and read().
func TestWritesGoThroughWrite(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	direct := map[string]bool{"Exec": true, "ExecContext": true, "Begin": true, "BeginTx": true}
	fset := token.NewFileSet()
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			allowed := fn.Recv != nil && (fn.Name.Name == "write" || fn.Name.Name == "read")
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !direct[sel.Sel.Name] {
					return true
				}
				if db, ok := sel.X.(*ast.SelectorExpr); ok && db.Sel.Name == "db" && !(allowed && strings.HasPrefix(sel.Sel.Name, "Begin")) {
					t.Errorf("%s: %s calls db.%s outside write()/read()", fset.Position(call.Pos()), fn.Name.Name, sel.Sel.Name)
				}
				return true
			})
		}
	}
}
