package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const runner = "internal/hopper/" // the only package that may start a process

// startsProcesses returns what a file uses that could write a file, start a process outside the
// runner, or start one there in another way than its single exec.CommandContext call; and how
// many of those calls it has.
func startsProcesses(name, src string) (problems []string, calls int, err error) {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, 0, err
	}
	inRunner := strings.HasPrefix(name, runner)
	allowed := map[string][]string{"os/exec": {}, "syscall": {}}
	if inRunner {
		allowed["os/exec"] = []string{"CommandContext", "ExitError"}
		allowed["syscall"] = []string{"SysProcAttr", "Kill", "SIGKILL"}
	}
	if strings.HasPrefix(name, "internal/door/") {
		allowed["syscall"] = []string{"Stat_t", "O_NONBLOCK"} // who owns the token file, and opening it
	}
	if name == "main.go" {
		allowed["syscall"] = []string{"SIGTERM", "SIGHUP", "EADDRINUSE"}
	}

	// The map reads hopper's files itself, but never writes one.
	writes := []string{
		"Create", "CreateTemp", "OpenFile", "OpenRoot", "WriteFile", "Rename", "Remove", "RemoveAll", "Truncate",
		"Mkdir", "MkdirAll", "MkdirTemp", "Chmod", "Chown", "Lchown", "Chtimes", "Link", "Symlink", "CopyFS",
	}

	local := map[string]string{} // the name a package has in this file, to its path
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, 0, err
		}
		as := path.Base(imported)
		if spec.Name != nil {
			as = spec.Name.Name
		}
		local[as] = imported
		switch {
		case as == ".":
			problems = append(problems, "a dot import of "+imported)
		case imported == "plugin" || imported == "unsafe" || imported == "C" ||
			imported == "net/http/cgi": // it starts programs itself
			problems = append(problems, "an import of "+imported)
		case imported == "os/exec" && !inRunner:
			problems = append(problems, "an import of os/exec")
		}
	}
	// A name that is used other than before a dot may be declared here, as a variable for example,
	// and then it isn't the package.
	qualifiers, hidden := map[*ast.Ident]bool{}, map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr: // visited before its parts
			if x, ok := n.X.(*ast.Ident); ok {
				qualifiers[x] = true
			}
		case *ast.Ident:
			if !qualifiers[n] {
				hidden[n.Name] = true
			}
		}
		return true
	})
	// is says whether an expression is a name of a package, like os.O_RDONLY.
	is := func(e ast.Expr, imported, name string) bool {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != name {
			return false
		}
		x, ok := sel.X.(*ast.Ident)
		return ok && local[x.Name] == imported && !hidden[x.Name]
	}
	// onlyReads is true for os.OpenFile(..., os.O_RDONLY|syscall.O_NONBLOCK, 0), to the letter.
	onlyReads := func(call *ast.CallExpr) bool {
		if !is(call.Fun, "os", "OpenFile") || len(call.Args) != 3 {
			return false
		}
		how, ok := call.Args[1].(*ast.BinaryExpr)
		mode, literal := call.Args[2].(*ast.BasicLit)
		return ok && how.Op == token.OR && is(how.X, "os", "O_RDONLY") && is(how.Y, "syscall", "O_NONBLOCK") &&
			literal && mode.Value == "0"
	}
	var reads ast.Expr // the os.OpenFile of the last such call in the door, which is let through
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && strings.HasPrefix(name, "internal/door/") && onlyReads(call) {
			reads = call.Fun // visited next; the arguments are looked at as everywhere
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		imported := local[x.Name]
		used := imported + "." + sel.Sel.Name
		if names, checked := allowed[imported]; checked && !slices.Contains(names, sel.Sel.Name) {
			problems = append(problems, used)
		}
		if used == "os.StartProcess" || (imported == "os" && slices.Contains(writes, sel.Sel.Name) && sel != reads) {
			problems = append(problems, used)
		}
		if used == "os/exec.CommandContext" {
			calls++
		}
		return true
	})
	return problems, calls, nil
}

// The map is read-only: nothing writes a file, one place starts processes, and internal/hopper's tests prove that it
// runs only hopper's read-only commands.
func TestOnlyTheRunnerStartsProcesses(t *testing.T) {
	total := 0
	err := filepath.WalkDir(".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return err
		}
		src, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		problems, calls, err := startsProcesses(filepath.ToSlash(name), string(src))
		if err != nil {
			return err
		}
		for _, p := range problems {
			t.Errorf("%s has %s; nothing may write a file, and only %s may start a process, with its exec.CommandContext", name, p, runner)
		}
		total += calls
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 {
		t.Errorf("map/ uses exec.CommandContext %d times, want once, in %s", total, runner)
	}
}

func TestStartsProcesses(t *testing.T) {
	const in, out, door = "internal/hopper/x.go", "internal/server/x.go", "internal/door/x.go"
	const both = `("os"; "syscall")`
	tests := []struct{ name, file, imports, body, want string }{
		{"nothing", out, `"os"`, `os.Getpid()`, "[]"},
		{"the runner", in, `"os/exec"`, `exec.CommandContext(nil, "x")`, "[]"},
		{"reading a file", out, `"os"`, `os.Open("x")`, "[]"},
		{"writing a file", out, `"os"`, `os.WriteFile("x", nil, 0)`, "[os.WriteFile]"},
		{"opening one to write", in, `"os"`, `os.OpenFile("x", 0, 0)`, "[os.OpenFile]"},
		{"exec elsewhere", out, `"os/exec"`, `exec.CommandContext(nil, "x")`, "[an import of os/exec os/exec.CommandContext]"},
		{"Command", in, `"os/exec"`, `exec.Command("x")`, "[os/exec.Command]"},
		{"a Cmd", in, `"os/exec"`, `_ = exec.Cmd{Path: "x"}`, "[os/exec.Cmd]"},
		{"another name", in, `e "os/exec"`, `e.Command("x")`, "[os/exec.Command]"},
		{"a dot import", in, `. "os/exec"`, `Command("x")`, "[a dot import of os/exec]"},
		{"StartProcess", in, `"os"`, `os.StartProcess("x", nil, nil)`, "[os.StartProcess]"},
		{"syscall", in, `"syscall"`, `syscall.ForkExec("x", nil, nil)`, "[syscall.ForkExec]"},
		{"syscall elsewhere", out, `"syscall"`, `_ = syscall.SIGKILL`, "[syscall.SIGKILL]"},
		{"main's signals", "main.go", `"syscall"`, `_ = syscall.SIGHUP`, "[]"},
		{"main", "main.go", `"syscall"`, `syscall.Exec("x", nil, nil)`, "[syscall.Exec]"},
		{"a file's owner", "internal/door/x.go", `"syscall"`, `_ = syscall.Stat_t{}`, "[]"},
		{"a file's owner elsewhere", out, `"syscall"`, `_ = syscall.Stat_t{}`, "[syscall.Stat_t]"},
		{"the door", "internal/door/x.go", `"syscall"`, `syscall.Unlink("x")`, "[syscall.Unlink]"},
		{"the door's file", door, both, `os.OpenFile("x", os.O_RDONLY|syscall.O_NONBLOCK, 0)`, "[]"},
		{"the door's file elsewhere", out, both, `os.OpenFile("x", os.O_RDONLY|syscall.O_NONBLOCK, 0)`, "[os.OpenFile syscall.O_NONBLOCK]"},
		{"the door writing", door, both, `os.OpenFile("x", os.O_RDWR|syscall.O_NONBLOCK, 0)`, "[os.OpenFile]"},
		{"the door creating", door, both, `os.OpenFile("x", os.O_RDONLY|syscall.O_NONBLOCK|os.O_CREATE, 0)`, "[os.OpenFile]"},
		{"the door with a mode", door, both, `os.OpenFile("x", os.O_RDONLY|syscall.O_NONBLOCK, 0o600)`, "[os.OpenFile]"},
		{"the door with other flags", door, both, `how := os.O_RDONLY | syscall.O_NONBLOCK; os.OpenFile("x", how, 0)`, "[os.OpenFile]"},
		{"the door by another name", door, both, `f := os.OpenFile; f("x", os.O_RDONLY|syscall.O_NONBLOCK, 0)`, "[os.OpenFile]"},
		{"the door with a false syscall", door, both,
			`_ = syscall.Stat_t{}; { syscall := struct{ O_NONBLOCK int }{os.O_WRONLY}; os.OpenFile("x", os.O_RDONLY|syscall.O_NONBLOCK, 0) }`, "[os.OpenFile]"},
		{"a false syscall as a parameter", door, both,
			`func(syscall struct{ O_NONBLOCK int }) { os.OpenFile("x", os.O_RDONLY|syscall.O_NONBLOCK, 0) }(x)`, "[os.OpenFile]"},
		{"the door with a false os", door, both,
			`os := struct{ O_RDONLY int }{1}; os.OpenFile("x", os.O_RDONLY|syscall.O_NONBLOCK, 0)`, "[os.OpenFile]"},
		{"inside the door's call", door, both, `os.OpenFile(func() string { os.Remove("x"); return "" }(), os.O_RDONLY|syscall.O_NONBLOCK, 0)`, "[os.Remove]"},
		{"plugin", out, `"plugin"`, `plugin.Open("x")`, "[an import of plugin]"},
		{"cgi", in, `"net/http/cgi"`, `_ = cgi.Handler{Path: "x"}`, "[an import of net/http/cgi]"},
		{"cgo", out, `"C"`, `C.system(nil)`, "[an import of C]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := fmt.Sprintf("package x\nimport %s\nfunc f() { %s }\n", tt.imports, tt.body)
			got, _, err := startsProcesses(tt.file, src)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != tt.want {
				t.Errorf("startsProcesses = %v, want %s", got, tt.want)
			}
		})
	}
}
