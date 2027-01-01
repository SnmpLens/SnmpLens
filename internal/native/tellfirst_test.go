package native

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// What a goroutine finds is told before the window is changed by it (model.post): a frame
// that falls between the two has the button back and nothing said, and whoever waits for the
// one reads that the other never came. So nothing is told after something was posted, in
// the statements of one block.
func TestWhatIsFoundIsSaidBeforeItChangesAnything(t *testing.T) {
	files := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	// calls is the method a call is of: post for u.m.post(…).
	calls := func(n ast.Node) string {
		if c, ok := n.(*ast.CallExpr); ok {
			if s, ok := c.Fun.(*ast.SelectorExpr); ok {
				return s.Sel.Name
			}
		}
		return ""
	}
	tells := func(s ast.Stmt) (found bool) {
		ast.Inspect(s, func(n ast.Node) bool {
			if _, later := n.(*ast.FuncLit); later {
				return false // run another time
			}
			found = found || calls(n) == "tell" || calls(n) == "failed"
			return !found
		})
		return found
	}
	posted := 0
	look := func(list []ast.Stmt) {
		at := token.NoPos
		for _, s := range list {
			if at != token.NoPos && tells(s) {
				t.Errorf("%s: told after the change posted at %s", files.Position(s.Pos()), files.Position(at))
			}
			if x, ok := s.(*ast.ExprStmt); ok && calls(x.X) == "post" {
				at = x.Pos()
				posted++
			}
		}
	}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch b := n.(type) {
			case *ast.BlockStmt:
				look(b.List)
			case *ast.CaseClause:
				look(b.Body)
			case *ast.CommClause:
				look(b.Body)
			}
			return true
		})
	}
	if posted < 100 {
		t.Errorf("only %d changes posted were found: the test no longer reads what it should", posted)
	}
}
