package overview

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/rex"
	"github.com/holtonma/hopper/cli/internal/screens"
)

// The board only looks, as map/readonly_test.go proves for the map. Its packages are the four below. In them:
// only fetch.go and open.go build a proc.Cmd: fetch.go for hopper itself, with allowed's args, and open.go
// for open or xdg-open, with the address as its one argument, started with proc.Start; only pulls.go, item.go
// and issues.go use gh, and of gh's Client only BoardPulls, BoardItem and BoardIssues; nothing imports a package that changes the
// board, the queue, the trains or a session, or writes the kept board; nothing writes a file; and only
// internal/rex knows of Rex.
var boardPackages = []string{"../overview", "../screens", "../term", "../rex"}

const module = "github.com/holtonma/hopper/cli/"

// What changes something, or runs something: none of the board's packages may import these.
var forbidden = []string{
	"os/exec", "plugin", "unsafe", "net/http", module + "internal/files", module + "internal/lanes",
	module + "internal/queue", module + "internal/train", module + "internal/trainstate", module + "internal/board",
	module + "internal/events", module + "internal/panes", module + "internal/wake", module + "internal/restart",
	module + "internal/up", module + "internal/desk", module + "internal/livemap", module + "internal/slots",
	module + "internal/worktree", module + "internal/lock", module + "internal/notes", module + "internal/setup",
	module + "internal/keptboard", module + "internal/mapserver",
}

// What each file may use of gh and of proc, by name.
var (
	ghFiles = map[string][]string{
		"../overview/pulls.go": {"BoardPulls"}, "../overview/item.go": {"BoardItem"}, "../overview/issues.go": {"BoardIssues"},
	}
	procFiles = map[string][]string{"../overview/fetch.go": {"Cmd", "Run"}, "../overview/open.go": {"Cmd", "Find", "Start"}}
)

// unsafe is for the terminal's ioctl alone.
var allowedUnsafe = "../term/ioctl_unix.go"

// What os can write with.
var writes = []string{
	"Create", "CreateTemp", "OpenFile", "OpenRoot", "WriteFile", "Rename", "Remove", "RemoveAll", "Truncate",
	"Mkdir", "MkdirAll", "MkdirTemp", "Chmod", "Chown", "Lchown", "Chtimes", "Link", "Symlink", "CopyFS",
	"StartProcess", "Setenv", "Unsetenv", "Clearenv", "Chdir",
}

type source struct {
	name string
	file *ast.File
}

func boardSources(t *testing.T) []source {
	t.Helper()
	var all []source
	for _, dir := range boardPackages {
		names, err := filepath.Glob(dir + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, source{filepath.ToSlash(name), file})
		}
	}
	if len(all) < 10 {
		t.Fatalf("found only %d files of the board; update this test", len(all))
	}
	return all
}

// clientMethods are the methods of gh's Client.
func clientMethods(t *testing.T) []string {
	t.Helper()
	names, err := filepath.Glob("../gh/*.go")
	if err != nil {
		t.Fatal(err)
	}
	var methods []string
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv != nil && len(fn.Recv.List) == 1 {
				if star, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
					if id, ok := star.X.(*ast.Ident); ok && id.Name == "Client" {
						methods = append(methods, fn.Name.Name)
					}
				}
			}
		}
	}
	if !slices.Contains(methods, "BoardPulls") || !slices.Contains(methods, "BoardItem") || !slices.Contains(methods, "BoardIssues") ||
		!slices.Contains(methods, "GraphQL") {
		t.Fatalf("gh's Client has no BoardPulls, BoardItem, BoardIssues or GraphQL: %v; update this test", methods)
	}
	return methods
}

func TestTheBoardOnlyLooks(t *testing.T) {
	methods := clientMethods(t)
	cmds := 0
	for _, src := range boardSources(t) {
		cmds += checkSource(t, src, methods)
	}
	if cmds != 3 {
		t.Errorf("the board builds %d proc.Cmd, want three: one in fetch.go, and open and xdg-open in open.go", cmds)
	}
}

// reporter is what checkSource tells of what it finds: the test, or a list of what was found.
type reporter interface {
	Helper()
	Errorf(format string, args ...any)
}

// checkSource checks one file of the board, and returns how many proc.Cmd it builds.
func checkSource(t reporter, src source, methods []string) int {
	t.Helper()
	cmds := 0
	{
		imports := map[string]string{}
		for _, spec := range src.file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			as := filepath.Base(path)
			if spec.Name != nil {
				as = spec.Name.Name
			}
			imports[as] = path
			if slices.Contains(forbidden, path) && !(path == "unsafe" && src.name == allowedUnsafe) {
				t.Errorf("%s imports %s; the board only looks", src.name, path)
			}
			if _, ok := ghFiles[src.name]; path == module+"internal/gh" && !ok {
				t.Errorf("%s imports gh; only overview/pulls.go, overview/item.go and overview/issues.go may", src.name)
			}
			if _, ok := procFiles[src.name]; path == module+"internal/proc" && !ok {
				t.Errorf("%s imports proc; only overview/fetch.go and overview/open.go may", src.name)
			}
			if path == module+"internal/rex" && src.name != "../overview/board.go" {
				t.Errorf("%s imports rex; only overview/board.go wires it in", src.name)
			}
		}
		ast.Inspect(src.file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ImportSpec: // checked above
				return false
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok {
					used := imports[x.Name] + "." + n.Sel.Name
					if imports[x.Name] == "os" && slices.Contains(writes, n.Sel.Name) {
						t.Errorf("%s uses %s; the board writes no file", src.name, used)
					}
					if imports[x.Name] == module+"internal/gh" && n.Sel.Name != "New" && n.Sel.Name != "Installed" {
						t.Errorf("%s uses %s; the board uses gh.New, gh.Installed and Client.BoardPulls, BoardItem and BoardIssues only", src.name, used)
					}
					if imports[x.Name] == module+"internal/proc" && !slices.Contains(procFiles[src.name], n.Sel.Name) {
						t.Errorf("%s uses %s; it may use only %v of proc", src.name, used, procFiles[src.name])
					}
				}
				if allowedCalls, ok := ghFiles[src.name]; ok && slices.Contains(methods, n.Sel.Name) && !slices.Contains(allowedCalls, n.Sel.Name) {
					t.Errorf("%s calls %s of gh's Client; it calls only %v", src.name, n.Sel.Name, allowedCalls)
				}
			case *ast.CompositeLit:
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Cmd" {
					cmds++
					checkCmd(t, src.name, n)
				}
			case *ast.BasicLit:
				if n.Kind == token.STRING && rexWord.MatchString(n.Value) && !strings.HasPrefix(src.name, "../rex/") {
					t.Errorf("%s says %s; only internal/rex knows of Rex", src.name, n.Value)
				}
			}
			return true
		})
	}
	return cmds
}

var rexWord = regexp.MustCompile(`(?i)\brex\b|REX_`)

// checkCmd checks the two proc.Cmd: in fetch.go hopper itself, the arguments that allowed gives, and nothing
// else that could change what runs; in open.go the opener, with the address as its one argument, and
// nothing else.
func checkCmd(t reporter, name string, lit *ast.CompositeLit) {
	t.Helper()
	keys := cmdFields(t, name, lit)
	switch name {
	case "../overview/fetch.go":
		if keys["Name"] != `"hopper"` || keys["Self"] != "true" || keys["Args"] != "args" {
			t.Errorf("%s: proc.Cmd %v; want hopper itself, with the args that allowed gives", name, keys)
		}
		for key := range keys {
			if !slices.Contains([]string{"Name", "Self", "Args", "Stderr", "Timeout"}, key) {
				t.Errorf("%s: proc.Cmd sets %s; only Name, Self, Args, Stderr and Timeout", name, key)
			}
		}
	case "../overview/open.go":
		if len(keys) != 2 || keys["Name"] != `"open"` && keys["Name"] != `"xdg-open"` || keys["Args"] != "[]string{address}" {
			t.Errorf("%s: proc.Cmd %v; want the opener, with the address alone", name, keys)
		}
	default:
		t.Errorf("%s builds a proc.Cmd; only overview/fetch.go and overview/open.go may", name)
	}
}

// cmdFields are a proc.Cmd's fields, each as a short text of its value.
func cmdFields(t reporter, name string, lit *ast.CompositeLit) map[string]string {
	t.Helper()
	keys := map[string]string{}
	for _, element := range lit.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			t.Errorf("%s: a proc.Cmd without its field names", name)
			continue
		}
		key := pair.Key.(*ast.Ident).Name
		keys[key] = "?"
		switch v := pair.Value.(type) {
		case *ast.BasicLit:
			keys[key] = v.Value
		case *ast.Ident:
			keys[key] = v.Name
		case *ast.CompositeLit:
			array, isArray := v.Type.(*ast.ArrayType)
			if !isArray || array.Len != nil {
				continue
			}
			if elem, isIdent := array.Elt.(*ast.Ident); !isIdent || elem.Name != "string" {
				continue
			}
			var parts []string
			for _, e := range v.Elts {
				if id, ok := e.(*ast.Ident); ok {
					parts = append(parts, id.Name)
				} else {
					parts = append(parts, "?")
				}
			}
			keys[key] = "[]string{" + strings.Join(parts, ", ") + "}"
		}
	}
	return keys
}

// found keeps what checkSource tells.
type found []string

func (f *found) Helper() {}
func (f *found) Errorf(format string, args ...any) {
	*f = append(*f, fmt.Sprintf(format, args...))
}

// The test sees what it must: each of the planted files below breaks one rule, and checkSource says so.
func TestTheBoardOnlyLooksSeesProblems(t *testing.T) {
	head := `package overview
import ("os"; "github.com/holtonma/hopper/cli/internal/gh"; "github.com/holtonma/hopper/cli/internal/proc"; "github.com/holtonma/hopper/cli/internal/keptboard")
var _, _, _, _ = os.Args, gh.New, proc.Cmd{}, keptboard.File
`
	methods := []string{"BoardPulls", "BoardItem", "BoardIssues", "GraphQL"}
	for _, c := range []struct{ name, body, want string }{
		{"../overview/fetch.go", ``, "imports github.com/holtonma/hopper/cli/internal/keptboard"},
		{"../screens/x.go", ``, "imports gh; only"},
		{"../screens/y.go", ``, "imports proc; only"},
		{"../overview/fetch.go", `func f() { os.WriteFile("x", nil, 0) }`, "writes no file"},
		{"../overview/item.go", `func f(c *gh.Client) { c.BoardPulls(nil, "") }`, "calls BoardPulls of gh's Client"},
		{"../overview/pulls.go", `func f(c *gh.Client) { c.GraphQL(nil, "") }`, "calls GraphQL of gh's Client"},
		{"../overview/issues.go", `func f(c *gh.Client) { c.BoardItem(nil, "", 1) }`, "calls BoardItem of gh's Client"},
		{"../overview/item.go", `var x = gh.Other`, "uses github.com/holtonma/hopper/cli/internal/gh.Other"},
		{"../overview/open.go", `func f() { proc.Run(nil, proc.Cmd{Name: "open", Args: []string{address}}) }`, "may use only [Cmd Find Start] of proc"},
		{"../overview/open.go", `var _ = proc.Cmd{Name: "sh", Args: []string{"-c", address}}`, "want the opener, with the address alone"},
		{"../overview/open.go", `var _ = proc.Cmd{Name: opener, Args: []string{address}}`, "want the opener, with the address alone"},
		{"../overview/open.go", `var _ = proc.Cmd{Name: "open", Args: []string{address, extra}}`, "want the opener, with the address alone"},
		{"../overview/open.go", `var _ = proc.Cmd{Name: "xdg-open", Args: [1]string{address}}`, "want the opener, with the address alone"},
		{"../overview/open.go", `var _ = proc.Cmd{Name: "open", Args: []string{address}, Env: env}`, "want the opener, with the address alone"},
		{"../overview/fetch.go", `var _ = proc.Cmd{Name: "hopper", Self: true, Args: args, Dir: "/"}`, "only Name, Self, Args, Stderr and Timeout"},
		{"../overview/fetch.go", `var _ = proc.Cmd{Name: "sh", Self: true, Args: args}`, "want hopper itself"},
		{"../overview/board.go", `var _ = proc.Cmd{"hopper"}`, "without its field names"},
		{"../screens/z.go", `var _ = proc.Cmd{Name: "x"}`, "only overview/fetch.go and overview/open.go may"},
		{"../screens/z.go", `var _ = "REX_BLOCK"`, "only internal/rex knows of Rex"},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), c.name, head+c.body, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		var f found
		checkSource(&f, source{c.name, file}, methods)
		if !slices.ContainsFunc(f, func(s string) bool { return strings.Contains(s, c.want) }) {
			t.Errorf("%s %s: found %q, want %q", c.name, c.body, f, c.want)
		}
	}
	if !rexWord.MatchString(`"a Rex pane"`) || rexWord.MatchString(`"rexpair"`) {
		t.Error("rexWord is off")
	}
}

// The board binds none of the keys a host keeps for itself.
func TestNoReservedKeys(t *testing.T) {
	for _, k := range reservedKeys() {
		if slices.Contains(boundKeys(), k) {
			t.Errorf("the board binds %v, which Rex keeps", k)
		}
	}
	if _, err := os.Stat("../rex/rex.go"); err != nil {
		t.Fatal(err)
	}
}

func reservedKeys() []screens.Key { return rex.Reserved }
func boundKeys() []screens.Key    { return screens.Bound }
