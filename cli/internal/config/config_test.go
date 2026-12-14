package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

// load reads a config with this text, with HOME=/h and these variables.
func load(t *testing.T, text string, vars map[string]string) *Config {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "hopper", "config")
	if err := os.MkdirAll(filepath.Dir(file), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
	c, err := Load(run.Env{Getenv: func(name string) string {
		if v, ok := vars[name]; ok {
			return v
		}
		return map[string]string{"HOME": "/h", "XDG_CONFIG_HOME": dir}[name]
	}})
	if err != nil || c.File != file {
		t.Fatalf("Load = %+v, %v", c, err)
	}
	return c
}

func TestWhereItIs(t *testing.T) {
	home := t.TempDir()
	c, err := Load(run.Env{Getenv: func(name string) string { return map[string]string{"HOME": home}[name] }})
	if err != nil || c.File != home+"/.config/hopper/config" {
		t.Errorf("under HOME: %+v, %v", c, err)
	}
	if _, found := c.Get("owner"); found {
		t.Error("a config that isn't there has no owner")
	}
	if _, err := Load(run.Env{Getenv: func(string) string { return "" }}); err == nil {
		t.Error("without HOME there is no config")
	}
	if err := os.MkdirAll(c.File, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(run.Env{Getenv: func(string) string { return home + "/.config" }}); err == nil {
		t.Error("one that can't be read must be an error, not an empty config")
	}
}

func TestProject(t *testing.T) {
	const text = "# owner=x\nowner=first\nowner=o=1\nother=1\nproject=7" // no last line end
	tests := []struct {
		name, text string
		vars       map[string]string
		want       Project
		err        string
	}{
		{"the last one wins", text, nil, Project{"o=1", "7"}, ""},
		{"variables", text, map[string]string{"HOPPER_OWNER": "v", "HOPPER_PROJECT": "9"}, Project{"v", "9"}, ""},
		{"empty variables", text, map[string]string{"HOPPER_OWNER": "", "HOPPER_PROJECT": ""}, Project{"o=1", "7"}, ""},
		{"nothing", "", nil, Project{}, "no Hopper project is set up yet. Run: hopper init"},
		{"half", "owner=o\nproject=\n", nil, Project{}, "no Hopper project is set up yet. Run: hopper init"},
		{"not a number", "owner=o\nproject=1a\n", nil, Project{}, "is not a number: 1a"},
	}
	for _, tt := range tests {
		got, err := load(t, tt.text, tt.vars).Project()
		if got != tt.want || (err == nil) != (tt.err == "") || err != nil && !strings.Contains(err.Error(), tt.err) {
			t.Errorf("%s: %+v, %v", tt.name, got, err)
		}
	}
}

func TestHasProject(t *testing.T) {
	for text, want := range map[string]bool{"": false, "owner=o": false, "owner=\nproject=1": false, "owner=o\nproject=x": true} {
		if got := load(t, text, nil).HasProject(); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
	if !load(t, "owner=o", map[string]string{"HOPPER_PROJECT": "1"}).HasProject() {
		t.Error("a variable counts")
	}
}

func TestRoots(t *testing.T) {
	if got := load(t, "root=\nowner=o\n", nil).Roots(); !slices.Equal(got, []string{"/h/git"}) {
		t.Errorf("without a root: %q", got)
	}
	got := load(t, "root=~\nroot=~/a b\nroot=/x\nroot=~y/z\n", nil).Roots()
	if want := []string{"/h", "/h/a b", "/x", "~y/z"}; !slices.Equal(got, want) {
		t.Errorf("Roots = %q, want %q", got, want)
	}
}

func TestCheckout(t *testing.T) {
	c := load(t, "checkout.O/App=/one\ncheckout.o/app=~/two=2\ncheckout.o/empty=\ncheckout.o/none\n", nil)
	for repo, want := range map[string]string{"o/APP": "~/two=2", "o/empty": ""} {
		if dir, found := c.Checkout(repo); !found || dir != want {
			t.Errorf("Checkout(%s) = %q, %v", repo, dir, found)
		}
	}
	for _, repo := range []string{"o/none", "o/other"} {
		if dir, found := c.Checkout(repo); found {
			t.Errorf("Checkout(%s) = %q", repo, dir)
		}
	}
}
