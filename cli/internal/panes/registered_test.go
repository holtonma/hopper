package panes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// box is a home folder that we are in, whose bin is first on PATH.
type box struct {
	t    *testing.T
	home string
}

func newBox(t *testing.T) *box {
	t.Helper()
	home := t.TempDir()
	t.Chdir(home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", home+"/state")
	t.Setenv("PATH", home+"/bin:"+os.Getenv("PATH"))
	return &box{t, home}
}

func (b *box) write(name, text string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o777); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) read(name string) string {
	b.t.Helper()
	text, err := os.ReadFile(name)
	if err != nil {
		b.t.Fatal(err)
	}
	return string(text)
}

// states asks for these blocks, one per line, and checks the answer.
func (b *box) states(blocks, want string) {
	b.t.Helper()
	got := "null"
	if states := States(b.t.Context(), strings.Split(blocks, "\n"), time.Second); states != nil {
		got = jsontext.Compact(states)
	}
	if got != want {
		b.t.Errorf("got\n%s, want\n%s", got, want)
	}
}

func TestRegistered(t *testing.T) {
	b := newBox(t)
	env := run.Env{Getenv: os.Getenv}
	got := func() string {
		t.Helper()
		all, err := Registered(env)
		if err != nil {
			return err.Error()
		}
		var found []string
		for _, pane := range all {
			text := jsontext.Compact(pane.JSON)
			if pane.Refresh {
				text += " refresh"
			}
			found = append(found, text)
		}
		return strings.Join(found, "|")
	}
	if all := got(); all != "" {
		t.Errorf("without a folder: %s", all)
	}
	const dir = "state/hopper/wake/"
	for name, text := range map[string]string{
		"a.json": `{"block":"a"}`, "a.refresh": "", "b.json": `{"block":"b"}`, "c.json": "5",
		"d.json": "nope", "e.json": "{} {}", "f.json": "", ".g.json": "{}", "h.txt": "{}", "i.json/x": "",
	} {
		b.write(dir+name, text)
	}
	if all, want := got(), `{"block":"a","refresh":true} refresh|{"block":"b"}|5`; all != want {
		t.Errorf("got %s, want %s", all, want)
	}
	if File("d", "block:a") != "d/block_a.json" {
		t.Error("a block's file has another name")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	b.write("state/hopper/wake", "not a folder")
	if all := got(); !strings.Contains(all, "can't read the registered panes") {
		t.Errorf("a file for a folder: %s", all)
	}
	env.Getenv = func(string) string { return "" }
	if all := got(); !strings.Contains(all, "set HOME") {
		t.Errorf("without HOME: %s", all)
	}
}
