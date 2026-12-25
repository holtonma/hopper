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

// A .. after a link is the parent of the folder that the link leads to, as it is for the shell.
func TestAParentAfterALink(t *testing.T) {
	dir := t.TempDir()
	for file, owner := range map[string]string{
		"far/hopper/config": "real", "hopper/config": "other", "far/.config/hopper/config": "real", ".config/hopper/config": "other",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("owner="+owner+"\n"), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "far", "in"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "far", "in"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"XDG_CONFIG_HOME": "/link/../hopper/config", "HOME": "/link/../.config/hopper/config"} {
		c, err := Load(run.Env{Getenv: func(v string) string { return map[string]string{name: dir + "/link/.."}[v] }})
		if err != nil {
			t.Fatal(err)
		}
		if owner, _ := c.Get("owner"); owner != "real" || c.File != dir+want {
			t.Errorf("%s: read %s, owner %q", name, c.File, owner)
		}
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

func TestCheckouts(t *testing.T) {
	c := load(t, "checkout.o/b=~/b\nowner=o\ncheckout.o/a=/a=1\ncheckout.o/none=\ncheckout.o/odd\n", nil)
	if got := c.Checkouts(); !slices.Equal(got, []string{"/h/b", "/a=1"}) {
		t.Errorf("got %q", got)
	}
}

func TestMachines(t *testing.T) {
	c := load(t, "machine=mini\t# the small one\nmachine=me@mini.local\nowner=o\n machine=no\nmachine=mini\nmachine=me@mini.local", nil)
	if got, err := c.Machines(); err != nil || !slices.Equal(got, []string{"mini", "me@mini.local"}) {
		t.Errorf("got %q, %v", got, err)
	}
	if got, err := load(t, "", nil).Machines(); err != nil || got != nil {
		t.Errorf("without one: %q, %v", got, err)
	}
	for _, host := range []string{"", "-oProxyCommand=x", "@mini", " mini", "mi/ni"} {
		c := load(t, "machine="+host+"\n", nil)
		if _, err := c.Machines(); err == nil || !strings.Contains(err.Error(), "machine= in "+c.File+" takes an ssh host, like mini or me@mini: ") {
			t.Errorf("machine=%s: %v", host, err)
		}
	}
}

func TestSet(t *testing.T) {
	c := load(t, "# mine\nbin=/old\n\nowner=o\nbin=/older", nil)
	if err := c.Set("bin", "/new"); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(c.File); string(text) != "# mine\n\nowner=o\nbin=/new\n" {
		t.Errorf("after Set: %q", text)
	}
	if err := c.WriteProject("p", "7"); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(c.File); string(text) != "# mine\n\nbin=/new\nowner=p\nproject=7\n" {
		t.Errorf("after WriteProject: %q", text)
	}
	if v, _ := c.Get("project"); v != "7" {
		t.Errorf("project = %q", v)
	}
	// A config folder that can't be made, and a config that can't be written.
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/file", nil, 0o666); err != nil {
		t.Fatal(err)
	}
	c = &Config{File: dir + "/file/hopper/config"}
	if err := c.Set("a", "b"); err == nil || err.Error() != "can't create "+dir+"/file/hopper" {
		t.Errorf("under a file: %v", err)
	}
	if err := os.MkdirAll(dir+"/hopper/config", 0o777); err != nil {
		t.Fatal(err)
	}
	c = &Config{File: dir + "/hopper/config"}
	if err := c.WriteProject("o", "1"); err == nil || err.Error() != "can't write "+dir+"/hopper/config" {
		t.Errorf("a folder in its place: %v", err)
	}
}

func TestPath(t *testing.T) {
	if _, err := Path(run.Env{Getenv: func(string) string { return "" }}); err == nil {
		t.Error("without HOME there is no config")
	}
	if p, err := Path(run.Env{Getenv: func(k string) string { return map[string]string{"HOME": "/h"}[k] }}); p != "/h/.config/hopper/config" || err != nil {
		t.Errorf("Path = %q, %v", p, err)
	}
}

func TestSetKeepsWhatWasWrittenSinceLoad(t *testing.T) {
	c := load(t, "owner=x\n", nil)
	// Another hopper writes while this one asks GitHub.
	if err := os.WriteFile(c.File, []byte("owner=x\nbin=/b\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteProject("o", "3"); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(c.File); string(text) != "bin=/b\nowner=o\nproject=3\n" {
		t.Errorf("after WriteProject: %q", text)
	}
	if err := os.Remove(c.File); err != nil {
		t.Fatal(err)
	}
	if err := c.Set("bin", "/c"); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(c.File); string(text) != "bin=/c\n" {
		t.Errorf("a config removed since Load: %q", text)
	}
}

// Written where it is read: a .. after a link is the link's parent (#347 audit).
func TestSetThroughALink(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/far/in", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"/far/in", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	c, err := Load(run.Env{Getenv: func(v string) string { return map[string]string{"XDG_CONFIG_HOME": dir + "/link/.."}[v] }})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.WriteProject("o", "1"); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(dir + "/far/hopper/config"); string(text) != "owner=o\nproject=1\n" {
		t.Errorf("far/hopper/config has %q", text)
	}
	if _, err := os.Stat(dir + "/hopper"); err == nil {
		t.Error("a folder was made beside the link")
	}
}

func TestAll(t *testing.T) {
	c := load(t, "health.disk=/a\nowner=o\nhealth.disk=\nhealth.disk=~/b\nhealth.disks=/c\n", nil)
	if got := c.All("health.disk"); !slices.Equal(got, []string{"/a", "~/b"}) {
		t.Errorf("All = %q", got)
	}
	if got := c.All("nothing"); got != nil {
		t.Errorf("none: %q", got)
	}
}
