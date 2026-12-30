package overview

import (
	"errors"
	"slices"
	"strings"
	"sync"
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

// fakeBrowser stands in for the system: its OS, its environment, which programs are installed, and starting
// one, which it only writes down.
func fakeBrowser(os string, env map[string]string, installed []string, startErr error) (browser, *opened) {
	started := &opened{}
	return browser{
		goos:   os,
		getenv: func(k string) string { return env[k] },
		find:   func(name string) bool { return slices.Contains(installed, name) },
		start: func(c proc.Cmd) error {
			started.mu.Lock()
			defer started.mu.Unlock()
			started.cmds = append(started.cmds, c)
			return startErr
		},
	}, started
}

// opened is what a fakeBrowser started. The board starts it on its own goroutine.
type opened struct {
	mu   sync.Mutex
	cmds []proc.Cmd
}

func (o *opened) list() []proc.Cmd {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.cmds)
}

func TestOpener(t *testing.T) {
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
		w, _ := fakeBrowser(c.os, c.env, c.installed, nil)
		if got := w.opener(); got != c.want {
			t.Errorf("%s %v %v: %q, want %q", c.os, c.env, c.installed, got, c.want)
		}
	}
}

// Both ways o can go, a browser and the address to copy, on each OS the board knows, whatever OS the tests
// run on.
func TestBrowse(t *testing.T) {
	display := map[string]string{"DISPLAY": ":0"}
	ssh := map[string]string{"DISPLAY": ":0", "SSH_CONNECTION": "x"}
	both := []string{"open", "xdg-open"}
	pull := screens.Request{Ask: screens.AskBrowse, Repo: "example/shop", Number: 45, Pull: true}
	issue := screens.Request{Ask: screens.AskBrowse, Repo: "example/shop", Number: 13}
	const pullURL, issueURL = "https://github.com/example/shop/pull/45", "https://github.com/example/shop/issues/13"
	for _, c := range []struct {
		name     string
		os       string
		env      map[string]string
		startErr error
		req      screens.Request
		opener   string // what starts, or "" for the address
		url      string
	}{
		{"macOS opens it", "darwin", nil, nil, pull, "open", pullURL},
		{"Linux with a display opens it", "linux", display, nil, issue, "xdg-open", issueURL},
		{"BSD with a display opens it", "openbsd", display, nil, pull, "xdg-open", pullURL},
		{"macOS over ssh shows it", "darwin", ssh, nil, issue, "", issueURL},
		{"Linux over ssh shows it", "linux", ssh, nil, issue, "", issueURL},
		{"Linux without a display shows it", "linux", nil, nil, pull, "", pullURL},
		{"Windows shows it", "windows", display, nil, issue, "", issueURL},
		{"an opener that fails shows it", "darwin", nil, errors.New("no"), issue, "open", issueURL},
	} {
		w, started := fakeBrowser(c.os, c.env, both, c.startErr)
		b := newBoard(run.Env{Getenv: func(string) string { return "" }, Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, func() {})
		b.browser = w
		b.browse(c.req)
		shown := strings.Join(b.app.Draw(80, 24).Lines, "\n")
		if c.opener == "" && len(started.list()) != 0 {
			t.Errorf("%s: started %+v", c.name, started.list())
		}
		if c.opener != "" {
			want := []proc.Cmd{{Name: c.opener, Args: []string{c.url}}}
			if !slices.EqualFunc(started.list(), want, func(a, b proc.Cmd) bool {
				return a.Name == b.Name && slices.Equal(a.Args, b.Args) && !a.Self && a.Path == "" && a.Stdin == nil &&
					a.Stderr == nil && a.Dir == "" && a.Env == nil
			}) {
				t.Errorf("%s: started %+v", c.name, started.list())
			}
		}
		if address := c.opener == "" || c.startErr != nil; address != strings.Contains(shown, c.url+"\n\nNo browser here: copy this address.") {
			t.Errorf("%s: the address shown is %v:\n%s", c.name, !address, shown)
		}
	}
	// An address the board wouldn't build: nothing starts, nothing is shown. Nor does another opener.
	w, started := fakeBrowser("darwin", nil, both, nil)
	b := newBoard(run.Env{Getenv: func(string) string { return "" }, Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, func() {})
	b.browser = w
	b.browse(screens.Request{Ask: screens.AskBrowse, Repo: "../x", Number: 1})
	if len(started.list()) != 0 || strings.Contains(strings.Join(b.app.Draw(80, 24).Lines, "\n"), "copy") {
		t.Errorf("a bad address: started %d", len(started.list()))
	}
	if err := w.startOpener("sh", "x"); err == nil || len(started.list()) != 0 {
		t.Errorf("another opener: %v", err)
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
