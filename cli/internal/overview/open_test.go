package overview

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/rex"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/screens"
)

func TestGithubURL(t *testing.T) {
	for _, c := range []struct {
		repo   string
		number int
		pull   bool
		want   string
	}{
		{"o/app", 13, false, "https://github.com/o/app/issues/13"},
		{"O.x/a-b_c", 45, true, "https://github.com/O.x/a-b_c/pull/45"},
		{"o/app", 1_000_000_000, false, "https://github.com/o/app/issues/1000000000"},
	} {
		if got, err := githubURL(c.repo, c.number, c.pull); err != nil || got != c.want {
			t.Errorf("githubURL(%q, %d) = %q, %v", c.repo, c.number, got, err)
		}
	}
	for _, c := range []struct {
		repo   string
		number int
	}{
		{"../evil", 1}, {"o/..", 1}, {"./x", 1}, {"o/.", 1}, {"-o/x", 1}, {"o", 1}, {"o/a/b", 1}, {"o/a?x=1", 1}, {"o/a#b", 1},
		{"o/a b", 1}, {"evil.com@o/x", 1}, {"o/app", 0}, {"o/app", -3}, {"o/app", 1_000_000_001}, {"", 1},
	} {
		if got, err := githubURL(c.repo, c.number, false); err == nil {
			t.Errorf("githubURL(%q, %d) = %q", c.repo, c.number, got)
		}
	}
}

// fakeOpener stands in for the system: its OS, which programs are installed, and starting one.
func fakeOpener(t *testing.T, os string, installed []string, startErr error) *[]proc.Cmd {
	t.Helper()
	oldOS, oldFind, oldStart := goos, findProgram, startProgram
	t.Cleanup(func() { goos, findProgram, startProgram = oldOS, oldFind, oldStart })
	var started []proc.Cmd
	goos = os
	findProgram = func(name string) bool { return slices.Contains(installed, name) }
	startProgram = func(c proc.Cmd) error {
		started = append(started, c)
		return startErr
	}
	return &started
}

func TestOpenerFor(t *testing.T) {
	both := []string{"open", "xdg-open"}
	for _, c := range []struct {
		os        string
		env       map[string]string
		installed []string
		want      string
	}{
		{"darwin", nil, both, "open"},
		{"darwin", nil, nil, ""},
		{"darwin", map[string]string{"SSH_CONNECTION": "1 2 3 4"}, both, ""},
		{"linux", map[string]string{"DISPLAY": ":0"}, both, "xdg-open"},
		{"linux", map[string]string{"WAYLAND_DISPLAY": "w"}, both, "xdg-open"},
		{"linux", nil, both, ""},
		{"linux", map[string]string{"DISPLAY": ":0", "SSH_TTY": "/dev/pts/1"}, both, ""},
		{"linux", map[string]string{"DISPLAY": ":0", "SSH_CLIENT": "x"}, both, ""},
		{"linux", map[string]string{"DISPLAY": ":0"}, []string{"open"}, ""},
		{"freebsd", map[string]string{"DISPLAY": ":0"}, both, "xdg-open"},
		{"windows", nil, both, ""},
	} {
		fakeOpener(t, c.os, c.installed, nil)
		if got := openerFor(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("%s %v %v: %q, want %q", c.os, c.env, c.installed, got, c.want)
		}
	}
}

func TestBrowse(t *testing.T) {
	display := map[string]string{"DISPLAY": ":0"}
	newB := func(env map[string]string) *board {
		return newBoard(run.Env{Getenv: func(k string) string { return env[k] }, Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, func() {})
	}
	shown := func(b *board) string { return strings.Join(b.app.Draw(80, 24).Lines, "\n") }

	started := fakeOpener(t, "linux", []string{"xdg-open"}, nil)
	b := newB(display)
	b.browse(screens.Request{Ask: screens.AskBrowse, Repo: "example/shop", Number: 45, Pull: true})
	want := []proc.Cmd{{Name: "xdg-open", Args: []string{"https://github.com/example/shop/pull/45"}}}
	if !slices.EqualFunc(*started, want, func(a, b proc.Cmd) bool {
		return a.Name == b.Name && slices.Equal(a.Args, b.Args) && a.Stdin == nil && a.Stderr == nil
	}) {
		t.Errorf("started %+v", *started)
	}
	if strings.Contains(shown(b), "copy this address") {
		t.Errorf("a browser was there:\n%s", shown(b))
	}
	if err := startOpener("sh", "x"); err == nil || len(*started) != 1 {
		t.Errorf("another opener: %v", err)
	}
	started2 := fakeOpener(t, "darwin", []string{"open"}, nil)
	newB(nil).browse(screens.Request{Ask: screens.AskBrowse, Repo: "o/app", Number: 2})
	if len(*started2) != 1 || (*started2)[0].Name != "open" || (*started2)[0].Args[0] != "https://github.com/o/app/issues/2" {
		t.Errorf("on macOS: %+v", *started2)
	}
	started = fakeOpener(t, "linux", []string{"xdg-open"}, nil)
	b = newB(display)
	b.browse(screens.Request{Ask: screens.AskBrowse, Repo: "example/shop", Number: 45, Pull: true})
	// An address the board wouldn't build: nothing starts, nothing is shown.
	b.browse(screens.Request{Ask: screens.AskBrowse, Repo: "../x", Number: 1})
	if len(*started) != 1 || strings.Contains(shown(b), "copy") {
		t.Errorf("a bad address: started %d", len(*started))
	}
	// The opener fails to start, and over ssh there is none: the address to copy, whole.
	started = fakeOpener(t, "linux", []string{"xdg-open"}, errors.New("no"))
	b = newB(display)
	b.browse(screens.Request{Ask: screens.AskBrowse, Repo: "example/shop", Number: 13})
	if len(*started) != 1 || !strings.Contains(shown(b), "https://github.com/example/shop/issues/13\n\nNo browser here: copy this address.") {
		t.Errorf("a failed start:\n%s", shown(b))
	}
	started = fakeOpener(t, "linux", []string{"xdg-open"}, nil)
	b = newB(map[string]string{"DISPLAY": ":0", "SSH_CONNECTION": "x"})
	b.browse(screens.Request{Ask: screens.AskBrowse, Repo: "example/shop", Number: 13})
	if len(*started) != 0 || !strings.Contains(shown(b), "https://github.com/example/shop/issues/13") {
		t.Errorf("over ssh: started %d\n%s", len(*started), shown(b))
	}
}

func TestRunItem(t *testing.T) {
	fakeGH(t, `case "$*" in *HopperBoardItem*'owner=o '*'name=app '*'number=7'*) ;; *) exit 9 ;; esac
echo '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","number":7,"title":"Fix <b>","state":"OPEN","createdAt":"2026-12-20T10:00:00Z",
  "body":"x","author":{"login":"a"},"labels":{"nodes":[]},"comments":{"totalCount":0,"nodes":[]},"closedByPullRequestsReferences":{"nodes":[]}}}}}'`)
	env, stdout, stderr := pullsEnv()
	if code := RunItem(t.Context(), []string{"o/app", "7"}, env); code != run.OK || stderr.Len() > 0 {
		t.Fatalf("got %d, %q", code, stderr)
	}
	d, err := screens.ParseDetail(stdout.Bytes())
	if err != nil || d.Number != 7 || d.Title != "Fix <b>" || d.Author != "a" {
		t.Errorf("printed %s: %+v, %v", stdout, d, err)
	}
	for _, args := range [][]string{nil, {"o/app"}, {"-o/x", "1"}, {"o/app", "0"}, {"o/app", "-1"}, {"o/app", "1e3"}, {"o/app", "12345678901"},
		{"o/app", "1000000001"}, {"o/app", ""}, {"o/app", "7", "x"}} {
		env, _, stderr := pullsEnv()
		if code := RunItem(t.Context(), args, env); code != run.Usage || !strings.Contains(stderr.String(), "takes one owner/repo and a number") {
			t.Errorf("%q: %d, %q", args, code, stderr)
		}
	}
	env, stdout, stderr = pullsEnv()
	if code := RunItem(t.Context(), []string{"o/app", "8"}, env); code != run.Error || stdout.Len() > 0 ||
		!strings.Contains(stderr.String(), "couldn't read o/app#8") {
		t.Errorf("a failed read: %d, %q", code, stderr)
	}
	t.Setenv("PATH", t.TempDir())
	env, _, stderr = pullsEnv()
	if code := RunItem(t.Context(), []string{"o/app", "7"}, env); code != run.Error || !strings.Contains(stderr.String(), "gh is needed") {
		t.Errorf("without gh: %d, %q", code, stderr)
	}
}
