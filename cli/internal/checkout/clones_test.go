package checkout

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/run"
)

// failing puts a git on PATH that does this instead when its arguments match the pattern.
func failing(t *testing.T, pattern, instead string) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in " + pattern + ") " + instead + " ;; esac\nPATH='" + os.Getenv("PATH") + "' exec git \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func TestAnswer(t *testing.T) {
	p := newPlace(t)
	p.clone("app")
	app := p.home + "/app"
	if out, ok, err := Answer(t.Context(), app, "config", "--get", "remote.origin.url"); err != nil || !ok || out != "git@github.com:O/App.git" {
		t.Errorf("got %q, %v, %v", out, ok, err)
	}
	for _, no := range [][]string{
		{"config", "--get", "a.b"}, {"rev-parse", "-q", "--verify", "refs/heads/no"}, {"symbolic-ref", "-q", "refs/remotes/origin/HEAD"},
	} {
		if out, ok, err := Answer(t.Context(), app, no...); err != nil || ok {
			t.Errorf("%q: got %q, %v, %v", no, out, ok, err)
		}
	}
	// Only exit code 1 is a no.
	for _, instead := range []string{"exit 2", "exit 128", "kill -9 $$", "kill -TERM $$"} {
		t.Run(instead, func(t *testing.T) {
			failing(t, "*config*", instead)
			if out, ok, err := Answer(t.Context(), app, "config", "--get", "a.b"); err == nil || ok {
				t.Errorf("got %q, %v", out, ok)
			}
			if release, err := IsRelease(t.Context(), app); err == nil {
				t.Errorf("IsRelease gave %v", release)
			}
		})
	}
	t.Setenv("PATH", t.TempDir())
	if _, _, err := Answer(t.Context(), app, "config", "--get", "a.b"); err == nil {
		t.Error("without git there is no answer")
	}
}

// A default branch that can't be read is never taken for main.
func TestDefaultBranchThatCannotBeRead(t *testing.T) {
	p := newPlace(t)
	p.clone("app")
	p.git("-C", "app", "update-ref", "refs/remotes/origin/main", "HEAD")
	failing(t, "*symbolic-ref*", "exit 128")
	if branch, err := DefaultBranch(t.Context(), p.home+"/app"); err == nil {
		t.Errorf("got %q", branch)
	}
}

func TestRepo(t *testing.T) {
	p := newPlace(t)
	p.clone("app")
	p.git("init", "-q", "bare")
	app := p.home + "/app"
	for dir, want := range map[string]string{app: "O/App", p.home + "/bare": ""} {
		if repo, err := Repo(t.Context(), dir); err != nil || repo != want {
			t.Errorf("%s: got %q, %v", dir, repo, err)
		}
	}
	p.git("-C", "app", "config", "url./x/.insteadOf", "git@github.com:")
	if repo, err := Repo(t.Context(), app); err != nil || repo != "O/App" {
		t.Errorf("rewritten: got %q, %v", repo, err)
	}
	failing(t, "*config*", "exit 3")
	if repo, err := Repo(t.Context(), app); err == nil {
		t.Errorf("got %q", repo)
	}
}

func TestClones(t *testing.T) {
	p := newPlace(t)
	for _, dir := range []string{"git/app", "git/b", "else/where", "git/web", "git/release", "git/odd"} {
		p.clone(dir)
	}
	p.git("-C", "git/web", "remote", "set-url", "origin", "git@github.com:o/web.git")
	p.git("-C", "git/odd", "remote", "set-url", "origin", "/somewhere")
	p.git("-C", "git/release", "config", "hopper.releaseFolder", "true")
	p.git("-C", "git/app", "worktree", "add", "-q", p.home+"/git/app-x")
	if err := os.MkdirAll(p.home+"/git/broken/.git", 0o777); err != nil {
		t.Fatal(err)
	}
	// A broken config breaks the clone's worktrees too. The config names this clone, and it is under a root.
	p.clone("git/unread")
	p.git("-C", "git/unread", "worktree", "add", "-q", p.home+"/git/unread-x")
	if err := os.WriteFile(p.home+"/git/unread/.git/config", []byte("[broken\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	unopened := ""
	for _, dir := range []string{"unread", "broken", "unread-x"} {
		unopened += "hopper: git can't open " + p.home + "/git/" + dir + ", so it is left out; run git status there to see why.\n"
	}
	p.clone("here")
	t.Chdir(p.home + "/here")
	t.Setenv("HOME", p.home)
	clones := func(repo string) string {
		t.Helper()
		p.stderr.Reset()
		env := run.Env{Stderr: &p.stderr, Getenv: func(name string) string { return map[string]string{"HOME": p.home}[name] }}
		p.config = "checkout.o/app=~/else/where\ncheckout.o/gone=~/gone\ncheckout.o/unread=~/git/unread\n"
		if _, err := p.find(t.Context()); err != nil {
			t.Fatal(err)
		}
		p.stderr.Reset()
		cfg, err := config.Load(env)
		if err != nil {
			t.Fatal(err)
		}
		found := Clones(t.Context(), env, cfg, repo)
		return strings.ReplaceAll(strings.Join(found, " "), p.home+"/", "")
	}
	if got := clones("o/app"); got != "here else/where git/app-x git/b" || p.stderr.String() != unopened {
		t.Errorf("one repo: got %s, %q", got, &p.stderr)
	}
	if got := clones(""); got != "else/where git/app-x git/b git/web" || p.stderr.String() != unopened {
		t.Errorf("all: got %s, %q", got, &p.stderr)
	}
	// Of a clone with a worktree, the first folder by name is taken.
	// What isn't known to be no release folder is left out.
	failing(t, "*/git/b*releaseFolder*", "exit 128")
	if got := clones(""); slices.Contains(strings.Fields(got), "git/b") || !strings.Contains(p.stderr.String(), "git config failed in "+p.home+"/git/b") {
		t.Errorf("a failing git: got %s, %q", got, &p.stderr)
	}
}

// A git that hangs takes a minute each time it is asked, so a folder listed more than once is asked about once.
func TestClonesAsksOnce(t *testing.T) {
	p := newPlace(t)
	p.clone("git/app")
	if err := os.Symlink(p.home+"/git/app", p.home+"/link"); err != nil {
		t.Fatal(err)
	}
	p.config = "checkout.o/app=~/git/app\ncheckout.o/link=~/link\n"
	if _, err := p.find(t.Context()); err != nil {
		t.Fatal(err)
	}
	p.stderr.Reset()
	env := run.Env{Stderr: &p.stderr, Getenv: func(name string) string { return map[string]string{"HOME": p.home}[name] }}
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // gives the same error as a git that takes too long
	got := Clones(ctx, env, cfg, "")
	want := "hopper: git didn't answer in " + p.home + "/git/app; check that folder and try again. It is left out.\n"
	if len(got) != 0 || p.stderr.String() != want {
		t.Errorf("got %q, %q, want only %q", got, &p.stderr, want)
	}
}

// The clone that we are in is under a root too. When git hangs in it, it isn't asked a second time (#326).
func TestClonesAsksOnceAboutTheCurrentOne(t *testing.T) {
	p := newPlace(t)
	p.clone("git/app")
	inside := p.home + "/git/app/sub"
	outside := p.home + "/elsewhere"
	for _, dir := range []string{inside, outside} {
		if err := os.MkdirAll(dir, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	env := run.Env{Stderr: &p.stderr, Getenv: func(name string) string { return map[string]string{"HOME": p.home}[name] }}
	cfg, err := config.Load(env)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // gives the same error as a git that takes too long
	slow := func(dir string) string {
		return "hopper: git didn't answer in " + p.home + dir + "; check that folder and try again."
	}
	for dir, want := range map[string]string{
		inside:  slow("/git/app/sub") + " It is left out.\n",
		outside: slow("/elsewhere") + "\n" + slow("/git/app") + " It is left out.\n",
	} {
		t.Chdir(dir)
		p.stderr.Reset()
		if got := Clones(ctx, env, cfg, "o/app"); len(got) != 0 || p.stderr.String() != want {
			t.Errorf("in %s: got %q, %q, want only %q", dir, got, &p.stderr, want)
		}
	}
}
