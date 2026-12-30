package overview

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/rex"
	"github.com/holtonma/hopper/cli/internal/run"
)

// reached is set when a test gets to the system's browser.
var reached atomic.Bool

// TestMain puts a trap in the place of the system's browser before any test runs, and fails the run when a
// test got to it: no test may start the real open or xdg-open, nor depend on this machine's OS or
// environment (#377). A test gives its board a fakeBrowser instead.
func TestMain(m *testing.M) {
	system = trap
	code := m.Run()
	if reached.Load() {
		fmt.Fprintln(os.Stderr, "a test reached the system's browser; give its board a fakeBrowser.")
		code = 1
	}
	os.Exit(code)
}

// trap is a browser with no opener, which says so if anything asks it anyway.
func trap(run.Env) browser {
	return browser{
		goos: "trap",
		getenv: func(string) string {
			reached.Store(true)
			return ""
		},
		find: func(string) bool {
			reached.Store(true)
			return false
		},
		start: func(proc.Cmd) error {
			reached.Store(true)
			return errors.New("a test reached the system's browser")
		},
	}
}

func TestTheTrapIsSet(t *testing.T) {
	if w := system(run.Env{}); w.goos != "trap" {
		t.Fatalf("the tests run with the system's browser (%q); TestMain must set the trap", w.goos)
	}
	if b := newBoard(run.Env{Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, func() {}); b.browser.goos != "trap" {
		t.Errorf("a new board has the browser %q, not system's", b.browser.goos)
	}
}

// The real OS, proc.Find and proc.Start are named only in system, and system is replaced only by TestMain,
// so the trap above is the only way a test could get to them.
func TestOnlySystemReachesTheRealOpener(t *testing.T) {
	names, err := filepath.Glob("*.go")
	if err != nil || len(names) == 0 {
		t.Fatalf("no sources: %v", err)
	}
	for _, name := range names {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, problem := range realOpeners(file, strings.HasSuffix(name, "_test.go")) {
			t.Errorf("%s: %s", name, problem)
		}
	}
	planted := []struct{ src, want string }{
		{`package p; var _ = runtime.GOOS`, "runtime.GOOS"},
		{`package p; func f() { _ = proc.Start }`, "proc.Start"},
		{`package p; var w = browser{find: proc.Find}`, "proc.Find"},
		{`package p; var system = func() { _ = proc.Start }`, ""},
	}
	for _, c := range planted {
		file, err := parser.ParseFile(token.NewFileSet(), "x.go", c.src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(realOpeners(file, false), "; "); c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q", c.src, got)
		}
	}
	for _, src := range []string{`package p; func TestX() { system = nil }`, `package p; func f() { _ = proc.Start }`} {
		file, err := parser.ParseFile(token.NewFileSet(), "x_test.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(realOpeners(file, true)) == 0 {
			t.Errorf("a test file %s is let through", src)
		}
	}
}

// realOpeners names each way a file gets to the real opener outside system: the OS, proc.Find and
// proc.Start, and in a test file also setting system anywhere but in TestMain.
func realOpeners(file *ast.File, test bool) []string {
	var problems []string
	var walk func(n ast.Node, in string) bool
	walk = func(n ast.Node, in string) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			if !test && len(n.Names) == 1 && n.Names[0].Name == "system" {
				return false // the one place that may
			}
		case *ast.FuncDecl:
			ast.Inspect(n.Body, func(m ast.Node) bool { return walk(m, n.Name.Name) })
			return false
		case *ast.AssignStmt:
			for _, lhs := range n.Lhs {
				if id, ok := lhs.(*ast.Ident); ok && id.Name == "system" && (!test || in != "TestMain") {
					problems = append(problems, "sets system in "+in+"; only TestMain may, to the trap")
				}
			}
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok {
				if used := x.Name + "." + n.Sel.Name; used == "runtime.GOOS" || used == "proc.Find" || used == "proc.Start" {
					problems = append(problems, "names "+used+"; only system may, and a test gives a fakeBrowser")
				}
			}
		}
		return true
	}
	ast.Inspect(file, func(n ast.Node) bool { return walk(n, "") })
	return problems
}
