package overview

import (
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
// only fetch.go builds a proc.Cmd, for hopper itself; only pulls.go uses gh, and of gh's Client only
// BoardPulls; nothing imports a package that changes the board, the queue, the trains or a session; nothing
// writes a file; and only internal/rex knows of Rex.
var boardPackages = []string{"../overview", "../screens", "../term", "../rex"}

const module = "github.com/holtonma/hopper/cli/"

// What changes something, or runs something: none of the board's packages may import these.
var forbidden = []string{
	"os/exec", "plugin", "unsafe", "net/http", module + "internal/files", module + "internal/lanes",
	module + "internal/queue", module + "internal/train", module + "internal/trainstate", module + "internal/board",
	module + "internal/events", module + "internal/panes", module + "internal/wake", module + "internal/restart",
	module + "internal/up", module + "internal/desk", module + "internal/livemap", module + "internal/slots",
	module + "internal/worktree", module + "internal/lock", module + "internal/notes", module + "internal/setup",
}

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
	if !slices.Contains(methods, "BoardPulls") || !slices.Contains(methods, "GraphQL") {
		t.Fatalf("gh's Client has no BoardPulls or GraphQL: %v; update this test", methods)
	}
	return methods
}

func TestTheBoardOnlyLooks(t *testing.T) {
	methods := clientMethods(t)
	cmds := 0
	for _, src := range boardSources(t) {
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
			if path == module+"internal/gh" && src.name != "../overview/pulls.go" {
				t.Errorf("%s imports gh; only overview/pulls.go may", src.name)
			}
			if path == module+"internal/proc" && src.name != "../overview/fetch.go" {
				t.Errorf("%s imports proc; only overview/fetch.go may", src.name)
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
						t.Errorf("%s uses %s; the board uses gh.New, gh.Installed and Client.BoardPulls only", src.name, used)
					}
				}
				if slices.Contains(methods, n.Sel.Name) && n.Sel.Name != "BoardPulls" && src.name == "../overview/pulls.go" {
					t.Errorf("%s calls %s of gh's Client; the board calls only BoardPulls", src.name, n.Sel.Name)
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
	if cmds != 1 {
		t.Errorf("the board builds %d proc.Cmd, want one, in fetch.go", cmds)
	}
}

var rexWord = regexp.MustCompile(`(?i)\brex\b|REX_`)

// checkCmd checks the one proc.Cmd: hopper itself, the arguments that allowed gives, and nothing else that
// could change what runs.
func checkCmd(t *testing.T, name string, lit *ast.CompositeLit) {
	t.Helper()
	if name != "../overview/fetch.go" {
		t.Errorf("%s builds a proc.Cmd; only overview/fetch.go may", name)
	}
	keys := map[string]string{}
	for _, element := range lit.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			t.Errorf("%s: a proc.Cmd without its field names", name)
			continue
		}
		key := pair.Key.(*ast.Ident).Name
		switch v := pair.Value.(type) {
		case *ast.BasicLit:
			keys[key] = v.Value
		case *ast.Ident:
			keys[key] = v.Name
		default:
			keys[key] = "?"
		}
	}
	if keys["Name"] != `"hopper"` || keys["Self"] != "true" || keys["Args"] != "args" {
		t.Errorf("%s: proc.Cmd %v; want hopper itself, with the args that allowed gives", name, keys)
	}
	for key := range keys {
		if !slices.Contains([]string{"Name", "Self", "Args", "Stderr", "Timeout"}, key) {
			t.Errorf("%s: proc.Cmd sets %s; only Name, Self, Args, Stderr and Timeout", name, key)
		}
	}
}

// The test sees what it must: a forbidden import, a write and a second Cmd would each fail it.
func TestTheBoardOnlyLooksSeesProblems(t *testing.T) {
	src := `package overview
import ("os"; "github.com/holtonma/hopper/cli/internal/lanes"; "github.com/holtonma/hopper/cli/internal/proc")
func f() { os.WriteFile("x", nil, 0); _ = proc.Cmd{Name: "sh"}; _ = lanes.X; _ = "REX_BLOCK" }`
	file, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			path, _ := strconv.Unquote(n.Path.Value)
			if slices.Contains(forbidden, path) {
				found = append(found, "import")
			}
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && x.Name == "os" && slices.Contains(writes, n.Sel.Name) {
				found = append(found, "write")
			}
		case *ast.CompositeLit:
			found = append(found, "cmd")
		case *ast.BasicLit:
			if rexWord.MatchString(n.Value) {
				found = append(found, "rex")
			}
		}
		return true
	})
	if got := strings.Join(found, " "); got != "import write cmd rex" {
		t.Errorf("found %q", got)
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
