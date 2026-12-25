package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/holtonma/hopper/cli/"

// sources calls check with every Go file of the program that isn't a test.
func sources(t *testing.T, check func(name string, file *ast.File)) {
	t.Helper()
	seen := 0
	err := filepath.WalkDir(".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		seen++
		check(filepath.ToSlash(name), file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 5 {
		t.Fatalf("found only %d source files", seen)
	}
}

func goMod(t *testing.T, name string) (directives []string, version string) {
	t.Helper()
	text, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(text)) {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		directives = append(directives, fields[0])
		if fields[0] == "go" {
			version = fields[1]
		}
	}
	return directives, version
}

// CI and go-checks install the one version map/go.mod names.
func TestGoVersionIsTheMaps(t *testing.T) {
	_, ours := goMod(t, "go.mod")
	_, maps := goMod(t, "../map/go.mod")
	if ours == "" || ours != maps {
		t.Errorf("cli/go.mod names Go %q and map/go.mod %q; keep them the same", ours, maps)
	}
}

// The one library from outside, which the owner allowed for the guard alone (#94): it reads shell
// commands. Nothing else may come in, and nothing else may use it.
func TestOneLibraryForTheGuard(t *testing.T) {
	const library, version, user = "mvdan.cc/sh/v3", "v3.15.0", "internal/guard/"
	text, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if directives, _ := goMod(t, "go.mod"); !slices.Equal(directives, []string{"module", "go", "require"}) ||
		!strings.Contains(string(text), "\nrequire "+library+" "+version+"\n") {
		t.Errorf("go.mod has %q; cli/ uses the standard library and %s %s only, so ask the owner before adding anything", text, library, version)
	}
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(sums)) {
		if !strings.HasPrefix(line, library+" "+version) {
			t.Errorf("go.sum has %q; keep only the lines of %s (go mod tidy adds what its own tests need)", line, library)
		}
	}
	used := false
	sources(t, func(name string, file *ast.File) {
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if first, _, _ := strings.Cut(path, "/"); !strings.Contains(first, ".") || strings.HasPrefix(path, module) {
				continue
			}
			if !strings.HasPrefix(path, library+"/") || !strings.HasPrefix(name, user) {
				t.Errorf("%s imports %s; only %s may use a library from outside, and only %s", name, path, user, library)
			}
			used = true
		}
	})
	if !used {
		t.Errorf("no file imports %s, so this test checks nothing; update it", library)
	}
}

// Only internal/proc starts other programs: it takes an argument list, never a shell string, and
// insists on a time limit. Elsewhere the program's name must be written out, so it is easy to see
// what hopper runs, and gh is for internal/gh alone.
func TestWhoStartsAProcess(t *testing.T) {
	const starter, github, pather = "internal/proc/", "internal/gh/", "internal/livemap/"
	started, asked := false, false
	sources(t, func(name string, file *ast.File) {
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if path == "os/exec" && strings.HasPrefix(name, starter) {
				started = true
			} else if path == "os/exec" || path == "plugin" || path == "C" {
				t.Errorf("%s imports %s; only %s may start a process", name, path, starter)
			}
			if path == module+"internal/proc" && spec.Name != nil {
				t.Errorf("%s renames internal/proc; import it as proc, so this test sees its use", name)
			}
		}
		for _, used := range selectors(file) {
			// proc.Exec becomes another program, and nothing else may: train-exec becomes the train's command, so the
			// train lock's mark is its own (#343), and hopper map becomes its server (proc.Become, #347).
			if used == "syscall.Exec" && strings.HasPrefix(name, starter) {
				continue
			}
			if used == "os.StartProcess" || used == "syscall.Exec" || used == "syscall.ForkExec" || used == "syscall.StartProcess" {
				t.Errorf("%s uses %s; only %s may start a process, with os/exec (or replace this one with proc.Exec)", name, used, starter)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if n.Value == `"HOPPER_GH"` {
					asked = true
					if !strings.HasPrefix(name, github) {
						t.Errorf("%s names HOPPER_GH; only %s runs gh", name, github)
					}
				}
			case *ast.CompositeLit:
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Cmd" && !strings.HasPrefix(name, github) {
					if program := programName(n); program == "" || program == "gh" {
						t.Errorf("%s runs %q; write the program's name out in proc.Cmd{Name: ...}, and leave gh to %s", name, program, github)
					}
				}
				// A program that isn't on PATH: only the map runs those, its server and hopper's own program.
				if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Cmd" && hasKey(n, "Path") && !strings.HasPrefix(name, pather) {
					t.Errorf("%s gives a proc.Cmd a Path; only %s may", name, pather)
				}
			}
			return true
		})
	})
	if !started || !asked {
		t.Errorf("no file imports os/exec or names HOPPER_GH, so this test checks nothing; update it")
	}
}

// hasKey says whether a composite literal sets the field key.
func hasKey(lit *ast.CompositeLit, key string) bool {
	for _, element := range lit.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if k, ok := pair.Key.(*ast.Ident); ok && k.Name == key {
				return true
			}
		}
	}
	return false
}

// programName is the Name of a proc.Cmd, or "" when it isn't written out.
func programName(cmd *ast.CompositeLit) string {
	for _, element := range cmd.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.Ident); ok && key.Name == "Name" {
				if text, ok := pair.Value.(*ast.BasicLit); ok {
					name, _ := strconv.Unquote(text.Value)
					return name
				}
			}
		}
	}
	return ""
}

// The events log is a record, never the basis for a decision (#56): only internal/events may open
// it, and what other packages can use of that package is the command and the writer.
func TestOnlyEventsReadsTheLog(t *testing.T) {
	const home = "internal/events/"
	allowed := []string{"events.Run", "events.RunAppend", "events.RunReport", "events.RunCollisions", "events.Append", "events.Event", "events.InReview", "events.DisplayPath"}
	// What is only to be shown may be read by what shows it, and by nothing else: the count by the status
	// line, and the log itself by the map's server, which hopper map hands its path.
	only := map[string]string{"events.InReview": "internal/train/statusline.go", "events.DisplayPath": "internal/livemap/serve.go"}
	usedBy := map[string]bool{}
	named := false
	sources(t, func(name string, file *ast.File) {
		if strings.HasPrefix(name, home) {
			for _, decl := range file.Decls {
				for _, exported := range exportedNames(decl) {
					if !slices.Contains(allowed, "events."+exported) {
						t.Errorf("%s exports %s; other packages may only append to the log, run the command and count for the status line", name, exported)
					}
				}
			}
		}
		for shown, shows := range only {
			if slices.Contains(selectors(file), shown) {
				usedBy[shown] = true
				if name != shows {
					t.Errorf("%s uses %s; only %s may, to show it", name, shown, shows)
				}
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if text, ok := n.(*ast.BasicLit); ok && strings.Contains(text.Value, "events.jsonl") {
				named = true
				if !strings.HasPrefix(name, home) {
					t.Errorf("%s names the events log; only %s may open it", name, home)
				}
			}
			return true
		})
		for _, spec := range file.Imports {
			if path, _ := strconv.Unquote(spec.Path.Value); path == module+"internal/events" && spec.Name != nil {
				t.Errorf("%s renames internal/events; import it as events, so this test sees its use", name)
			}
		}
	})
	for shown := range only {
		if !usedBy[shown] {
			t.Errorf("nothing uses %s; delete it, and its exception here", shown)
		}
	}
	if !named {
		t.Errorf("no file names events.jsonl, so this test checks nothing; update it")
	}
}

func selectors(file *ast.File) []string {
	var found []string
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok {
				found = append(found, x.Name+"."+sel.Sel.Name)
			}
		}
		return true
	})
	return found
}

func exportedNames(decl ast.Decl) []string {
	var names []*ast.Ident
	switch decl := decl.(type) {
	case *ast.FuncDecl:
		if decl.Recv == nil { // a method is reached only through an exported type
			names = append(names, decl.Name)
		}
	case *ast.GenDecl:
		for _, spec := range decl.Specs {
			switch spec := spec.(type) {
			case *ast.TypeSpec:
				names = append(names, spec.Name)
			case *ast.ValueSpec:
				names = append(names, spec.Names...)
			}
		}
	}
	var exported []string
	for _, name := range names {
		if name.IsExported() {
			exported = append(exported, name.Name)
		}
	}
	return exported
}
