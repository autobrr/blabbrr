package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

const giveUpAdvice = "a channel send that nothing receives blocks forever; put it in a select with ctx.Done(), a stop channel or a default"

func TestEveryChannelSendCanGiveUp(t *testing.T) {
	checked := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			checked++
			for _, position := range stuckSends(t, path) {
				t.Errorf("%s: %s", position, giveUpAdvice)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked == 0 {
		t.Fatal("no Go files were checked, so the rule proved nothing")
	}
}

func TestStuckSendsAreFound(t *testing.T) {
	found := stuckSendsIn(t, "probe.go", `package probe

func bare(out chan int) { out <- 1 }

func alone(out chan int) {
	select {
	case out <- 1:
	}
}

func guarded(out chan int, stop chan struct{}) {
	select {
	case out <- 1:
	case <-stop:
	}
}

func dropping(out chan int) {
	select {
	case out <- 1:
	default:
	}
}
`)
	if len(found) != 2 || found[0].Line != 3 || found[1].Line != 7 {
		t.Fatalf("want the sends on lines 3 and 7, got %v", found)
	}
}

func stuckSends(t *testing.T, path string) []token.Position {
	t.Helper()
	return stuckSendsIn(t, path, nil)
}

func stuckSendsIn(t *testing.T, path string, source any) []token.Position {
	t.Helper()
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, path, source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var stuck []token.Position
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		send, ok := node.(*ast.SendStmt)
		if ok && !canGiveUp(send, stack) {
			stuck = append(stuck, files.Position(send.Pos()))
		}
		return true
	})
	return stuck
}

func canGiveUp(send *ast.SendStmt, stack []ast.Node) bool {
	if len(stack) < 3 {
		return false
	}
	clause, inClause := stack[len(stack)-1].(*ast.CommClause)
	if !inClause || clause.Comm != ast.Stmt(send) {
		return false
	}
	choice, inSelect := stack[len(stack)-3].(*ast.SelectStmt)
	return inSelect && len(choice.Body.List) > 1
}
