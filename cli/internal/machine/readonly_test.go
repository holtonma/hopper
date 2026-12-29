package machine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The package only reads: what it may use of os and syscall, and what it must not import.
var (
	osReads      = []string{"ReadFile", "ReadDir", "Readlink", "Stat", "Getuid"}
	syscallReads = []string{"Statfs", "Statfs_t", "Stat_t"}
	never        = []string{"os/exec", "github.com/holtonma/hopper/cli/internal/proc",
		"github.com/holtonma/hopper/cli/internal/files", "github.com/holtonma/hopper/cli/internal/events",
		"github.com/holtonma/hopper/cli/internal/lock", "unsafe"}
)

// writes returns what a file uses that could change a file, run a program or stop a process.
func writes(name, src string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var problems []string
	local := map[string]string{}
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		if slices.Contains(never, imported) {
			problems = append(problems, "imports "+imported)
		}
		as := path.Base(imported)
		if spec.Name != nil {
			as = spec.Name.Name
		}
		local[as] = imported
	}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok {
			switch local[id.Name] {
			case "os":
				if !slices.Contains(osReads, sel.Sel.Name) {
					problems = append(problems, "os."+sel.Sel.Name)
				}
				return true
			case "syscall":
				if !slices.Contains(syscallReads, sel.Sel.Name) {
					problems = append(problems, "syscall."+sel.Sel.Name)
				}
				return true
			}
		}
		if sel.Sel.Name == "Kill" || sel.Sel.Name == "Signal" {
			problems = append(problems, "."+sel.Sel.Name)
		}
		return true
	})
	return problems, nil
}

func TestOnlyReads(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		problems, err := writes(e.Name(), string(src))
		if err != nil {
			t.Fatal(err)
		}
		if len(problems) > 0 {
			t.Errorf("%s may change something: %v", e.Name(), problems)
		}
		checked++
	}
	if checked == 0 {
		t.Error("no file was checked")
	}
}

// The check itself finds what it is for.
func TestTheCheckFindsWrites(t *testing.T) {
	src := `package x
import (
	"os"
	sys "syscall"
	"os/exec"
	"github.com/holtonma/hopper/cli/internal/files"
)
func f(p *os.Process) {
	_ = os.WriteFile("a", nil, 0)
	_ = os.RemoveAll("a")
	_ = sys.Kill(1, 9)
	_ = p.Signal(nil)
	_ = p.Kill()
	_, _ = os.ReadFile("a")
	_ = exec.Command
	_ = files.Publish
}`
	problems, err := writes("x.go", src)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"imports os/exec", "imports github.com/holtonma/hopper/cli/internal/files", "os.Process",
		"os.WriteFile", "os.RemoveAll", "syscall.Kill", ".Signal", ".Kill"}
	if !slices.Equal(problems, want) {
		t.Errorf("found %q, want %q", problems, want)
	}
	if _, err := writes("bad.go", "not go"); err == nil {
		t.Error("a file that isn't Go gave no error")
	}
}
