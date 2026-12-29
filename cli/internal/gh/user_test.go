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

func TestLoginStore(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		{"old gh", `echo 'github.com'; echo '  ✓ Logged in to github.com as octocat (/h/.config/gh/hosts.yml)' >&2`, "/h/.config/gh/hosts.yml"},
		{"one account", `printf 'github.com\n  ✓ Logged in to github.com account octocat (keyring)\n  - Active account: true\n'`, "keyring"},
		{"the active one second", `printf '  ✓ Logged in to github.com account a (keyring)\n  - Active account: false\n` +
			`  ✓ Logged in to github.com account b (GITHUB_TOKEN)\n  - Active account: true\n'`, "GITHUB_TOKEN"},
		{"gh fails for another account", `printf '  ✓ Logged in to github.com account a (/f/hosts.yml)\n  - Active account: true\n` +
			`  X Failed to log in to github.com account b (keyring)\n'; exit 1`, "/f/hosts.yml"},
	} {
		f := newFake(t, c.script)
		if got, err := f.LoginStore(t.Context()); err != nil || got != c.want {
			t.Errorf("%s: got %q, %v", c.name, got, err)
		}
		f.want([]string{"auth", "status", "--hostname", "github.com"})
	}
	if _, err := newFake(t, "echo 'You are not logged into any GitHub hosts.' >&2; exit 1").LoginStore(t.Context()); err == nil || errors.Is(err, ErrNoStore) {
		t.Errorf("gh fails: %v", err)
	}
	for name, script := range map[string]string{
		"the active one failed": `printf '  ✓ Logged in to github.com account a (/f/hosts.yml)\n  - Active account: false\n` +
			`  X Failed to log in to github.com account b (keyring)\n  - Active account: true\n'; exit 1`,
		"none said active": `printf '  ✓ Logged in to github.com account a (/f/hosts.yml)\n  - Active account: false\n'`,
	} {
		if got, err := newFake(t, script).LoginStore(t.Context()); err == nil {
			t.Errorf("%s: got %q", name, got)
		}
	}
	if _, err := newFake(t, "echo 'Logged in to github.com as a'").LoginStore(t.Context()); !errors.Is(err, ErrNoStore) {
		t.Errorf("no store named: %v", err)
	}
}
