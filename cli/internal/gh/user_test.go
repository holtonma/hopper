package gh

import (
	"errors"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

func TestUser(t *testing.T) {
	f := newFake(t, "echo octocat")
	if login, err := f.User(t.Context()); err != nil || login != "octocat" {
		t.Errorf("got %q, %v", login, err)
	}
	f.want([]string{"api", "user", "--jq", ".login"})
	f = newFake(t, "echo 'HTTP 401: Bad credentials' >&2; exit 1")
	if _, err := f.User(t.Context()); err == nil || errors.Is(err, ErrUnreachable) || f.stderr.Len() > 0 {
		t.Errorf("a refused login: %v, %q", err, &f.stderr)
	}
	f = newFake(t, "echo 'error connecting to api.github.com' >&2; exit 1")
	if _, err := f.User(t.Context()); !errors.Is(err, ErrUnreachable) || len(f.calls()) != tries || f.stderr.Len() > 0 {
		t.Errorf("a GitHub out of reach: %v, %d calls, %q", err, len(f.calls()), &f.stderr)
	}
	if _, err := newFake(t, "").User(t.Context()); !errors.Is(err, ErrNoLogin) {
		t.Errorf("no login: %v", err)
	}
}

func TestAvailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if Available(run.Env{Getenv: func(string) string { return "" }}) {
		t.Error("there is no gh")
	}
	if !Available(run.Env{Getenv: func(string) string { return "/my/gh" }}) {
		t.Error("HOPPER_GH is a gh")
	}
}
