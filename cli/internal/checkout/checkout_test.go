package checkout

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

func TestName(t *testing.T) {
	tests := []struct{ repo, title, want string }{
		{"o/app", "Automate search indexing: sitemap freshness, Console", "app-searchindexingsitemap"},
		{"o/app", "/sw.js gets a 404 every minute", "app-getsminute"},
		{"o/app", "Add the fix", "app-12"},
		{"o/app", "", "app-12"},
		{"o/app", "Café menu", "app-menu"},
		{"o/app", "no\u00a0break zero\u200bwidth line\u2028sep", "app-breaklinesep"},
		{"o/app", "App \u212aelvin kit", "app-kit"}, // the Kelvin sign is no k
		{"o/app", "Internationalization everywhere now", "app-internationalizationeverywhere"},
		{"o/My.App", "my app rocks", "my-app-rocks"},
		{"o/A_Very.Long_Repository-Name-That-Goes-On", "Golfers leaderboard internationalization", "a-very-long-repository-golfers"},
		{"o/abcdefghijklmnopqrstuvwxyz", "Internationalization", "abcdefghijklmnopqrstuvwx-12"},
		{"o/abcdefghijklmnopqrstuvwx-yz", "", "abcdefghijklmnopqrstuvwx-12"},
		{"o/---", "", "repo-12"},
	}
	for _, tt := range tests {
		got := Name(refs.Ref{Repo: tt.repo, Number: 12}, tt.title)
		if got != tt.want || len(got) > nameMax {
			t.Errorf("Name(%s, %q) = %q, want %q", tt.repo, tt.title, got, tt.want)
		}
	}
}

func TestOrigin(t *testing.T) {
	for url, want := range map[string]string{
		"git@github.com:o/app.git":                "o/app",
		"ssh://git@github.com/o/app/":             "o/app",
		"https://github.com/O/App":                "O/App",
		"http://github.com/o/app.git":             "o/app",
		"https://me:pw@github.com/o/app.git/":     "o/app",
		"https://a@github.com/b@github.com/o/app": "",
		"http://me@github.com/o/app":              "",
		"https://github.com/o/app/x":              "",
		"https://github.com.evil.com/o/app":       "",
		"git@gitlab.com:o/app.git":                "",
		"https://github.com/":                     "",
		"":                                        "",
	} {
		if got := origin(url); got != want {
			t.Errorf("origin(%s) = %q, want %q", url, got, want)
		}
	}
}

// place is a HOME with checkouts in it.
type place struct {
	t      *testing.T
	home   string
	config string
	stderr strings.Builder
}

func newPlace(t *testing.T) *place {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	return &place{t: t, home: home}
}

func (p *place) git(args ...string) {
	p.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = p.home
	if out, err := cmd.CombinedOutput(); err != nil {
		p.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
}

func (p *place) clone(dir string) {
	p.t.Helper()
	p.git("init", "-q", dir)
	p.git("-C", dir, "remote", "add", "origin", "git@github.com:O/App.git")
	p.git("-C", dir, "commit", "-q", "--allow-empty", "-m", "init")
}

func (p *place) find(ctx context.Context) (string, error) {
	p.t.Helper()
	p.stderr.Reset()
	env := run.Env{Stderr: &p.stderr, Getenv: func(name string) string { return map[string]string{"HOME": p.home}[name] }}
	file := filepath.Join(p.home, ".config", "hopper", "config")
	if err := os.MkdirAll(filepath.Dir(file), 0o777); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(p.config), 0o666); err != nil {
		p.t.Fatal(err)
	}
	cfg, err := config.Load(env)
	if err != nil {
		p.t.Fatal(err)
	}
	return Find(ctx, env, cfg, "o/app")
}

func (p *place) want(dir string) {
	p.t.Helper()
	if got, err := p.find(p.t.Context()); err != nil || got != filepath.Join(p.home, dir) {
		p.t.Errorf("found %q, %v, want %s", got, err, dir)
	}
}

func TestFind(t *testing.T) {
	p := newPlace(t)
	_, err := p.find(t.Context())
	if want := "no local checkout of o/app found under: " + p.home + "/git. Clone it, or set checkout.o/app=<dir> in " +
		p.home + "/.config/hopper/config"; !errors.Is(err, ErrNone) || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}

	p.clone("far/main")
	p.git("-C", "far/main", "worktree", "add", "-q", p.home+"/git/tree", "-b", "tree")
	p.git("init", "-q", "git/no-origin")
	if err := os.WriteFile(filepath.Join(p.home, "git", "file"), nil, 0o666); err != nil {
		t.Fatal(err)
	}
	p.want("git/tree")
	if want := "hopper: no main checkout of o/app found; using the worktree at " + p.home + "/git/tree\n"; p.stderr.String() != want {
		t.Errorf("said %q, want %q", &p.stderr, want)
	}

	p.clone("git/app-train")
	p.git("-C", "git/app-train", "config", "hopper.releaseFolder", "true")
	p.clone("git/.hidden")
	p.want("git/tree")
	p.clone("git/zz")
	p.want("git/zz")
	p.clone("git/app0")
	p.clone("git/app-lane1")
	p.want("git/app-lane1") // by byte with the slash: app-lane1/ is before app0/
	if p.stderr.Len() > 0 {
		t.Errorf("said %q", &p.stderr)
	}

	// Named like the repo, in a later root, and through a link with that name.
	if err := os.MkdirAll(filepath.Join(p.home, "links"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../far/main", filepath.Join(p.home, "links", "APP")); err != nil {
		t.Fatal(err)
	}
	p.config = "root=~/git\nroot=~/gone\nroot=~/links\n"
	p.want("far/main")

	p.config += "checkout.O/App=~/git/zz\n"
	p.want("git/zz")
	p.config += "checkout.o/app=~/nope\n"
	if _, err := p.find(t.Context()); err == nil || errors.Is(err, ErrNone) ||
		err.Error() != "the checkout set for o/app in "+p.home+"/.config/hopper/config doesn't exist: "+p.home+"/nope" {
		t.Errorf("got %v", err)
	}
}

func TestRelativeFolders(t *testing.T) {
	p := newPlace(t)
	p.clone("real/deep/app")
	if err := os.Symlink("real/deep", filepath.Join(p.home, "link")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(p.home)
	p.config = "root=link/../deep"
	p.want("real/deep/app")
	p.config = "checkout.o/app=link"
	p.want("real/deep")
	if dir, err := physical("nope"); err == nil {
		t.Errorf("got %q for a folder that isn't there", dir)
	}
}

func TestIsMain(t *testing.T) {
	p := newPlace(t)
	if err := os.Mkdir(p.home+"/dirs", 0o777); err != nil {
		t.Fatal(err)
	}
	p.git("init", "-q", "--separate-git-dir", p.home+"/dirs/app", "sep")
	if main, err := isMain(t.Context(), p.home+"/sep"); err != nil || !main {
		t.Errorf("with a separate git folder: %v, %v", main, err)
	}
	if main, err := isMain(t.Context(), p.home+"/nope"); err != nil || main {
		t.Errorf("no checkout: %v, %v", main, err)
	}
	// An old git repeats the options that it doesn't know.
	for _, says := range []string{"--git-dir\\n--git-common-dir\\n", ".git\\n", ".git\\n.git\\n.git\\n"} {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nprintf -- '"+says+"'\n"), 0o777); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin)
		if main, err := isMain(t.Context(), p.home+"/sep"); err != nil || main {
			t.Errorf("git says %s: %v, %v", says, main, err)
		}
	}
}

// Going on without git's answer could give the wrong checkout.
func TestGitThatDoesNotAnswer(t *testing.T) {
	p := newPlace(t)
	p.clone("git/app")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if dir, err := p.find(ctx); err == nil || errors.Is(err, ErrNone) || !strings.Contains(err.Error(), "git didn't answer in "+p.home+"/git/app") {
		t.Errorf("got %q, %v", dir, err)
	}
	if main, err := isMain(ctx, p.home+"/git/app"); err == nil {
		t.Errorf("got %v and no error", main)
	}
}
