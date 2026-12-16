package checkout

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTop(t *testing.T) {
	p := newPlace(t)
	p.clone("real/app\n")
	if err := os.Mkdir(filepath.Join(p.home, "real/app\n/sub"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real/app\n/sub", filepath.Join(p.home, "link")); err != nil {
		t.Fatal(err)
	}
	// A line end in the folder's name is part of it.
	if top, ok, err := Top(t.Context(), filepath.Join(p.home, "link")); err != nil || !ok || top != filepath.Join(p.home, "real/app\n") {
		t.Errorf("got %q, %v, %v", top, ok, err)
	}
	for _, dir := range []string{p.home, filepath.Join(p.home, "none"), filepath.Join(p.home, "real/app\n/.git")} {
		if top, ok, err := Top(t.Context(), dir); err != nil || ok {
			t.Errorf("%s: got %q, %v, %v", dir, top, ok, err)
		}
	}
}

func TestDefaultBranch(t *testing.T) {
	p := newPlace(t)
	p.clone("app")
	app := filepath.Join(p.home, "app")
	for _, step := range []struct {
		git  []string
		want string
	}{
		{[]string{"status"}, ""},
		{[]string{"update-ref", "refs/remotes/origin/master", "HEAD"}, "master"},
		{[]string{"update-ref", "refs/remotes/origin/main", "HEAD"}, "main"},
		{[]string{"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/release/2"}, "release/2"},
	} {
		p.git(append([]string{"-C", "app"}, step.git...)...)
		if got, err := DefaultBranch(t.Context(), app); err != nil || got != step.want {
			t.Errorf("after %q: got %q, %v, want %q", step.git, got, err, step.want)
		}
	}
}

// No answer in time is an error, and never "there is none".
func TestAGitThatIsStopped(t *testing.T) {
	p := newPlace(t)
	p.clone("app")
	app := filepath.Join(p.home, "app")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Ask(ctx, app, "status"); err == nil {
		t.Error("Ask has an answer")
	}
	if _, _, err := Top(ctx, app); err == nil {
		t.Error("Top has an answer")
	}
	if _, err := DefaultBranch(ctx, app); err == nil {
		t.Error("DefaultBranch has an answer")
	}
	if _, err := IsMain(ctx, app); err == nil {
		t.Error("IsMain has an answer")
	}

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho half; echo said >&2; exec sleep 60\n"), 0o777); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for _, writes := range []bool{false, true} {
		g := Git{Dir: app, Args: []string{"gc"}, Limit: time.Second, Writes: writes}
		if err := g.Run(t.Context()); !errors.Is(err, ErrSlow) || g.Out != "half\n" || g.Said != "said\n" {
			t.Errorf("got %v, %q, %q", err, g.Out, g.Said)
		}
	}
}
