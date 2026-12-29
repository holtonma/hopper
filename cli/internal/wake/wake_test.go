package wake

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// t1400 is 14:00 in New York on 11 December 2026, a Friday.
const t1400 = 1797015600

const limit = "You've hit your 5-hour limit · resets 3pm (America/New_York)"

// box is an empty HOME that we are in, with a fake of every program that wake runs, so that no test
// reaches the real ones.
type box struct {
	t              *testing.T
	home           string
	now            int64
	getenv         func(string) string
	stdout, stderr strings.Builder
}

// The files in HOME that tests give the fakes: rex-<command> runs first in rex, screen is the screen of
// every block (without it no block exists), and fail-<command> makes systemctl or launchctl fail.
var fakes = map[string]string{
	"rex": `[ ! -e "$HOME/rex-$1" ] || . "$HOME/rex-$1"
case "$1" in
  capture) cat "$HOME/screen" 2>/dev/null || { echo "Error: block target \"$5\" not found" >&2; exit 3; } ;;
  block) cat "$HOME/status" 2>/dev/null ;;
  *) echo "$*" >>"$HOME/rex.log" ;;
esac`,
	"jq":    `exit 1`,
	"uname": `cat "$HOME/system"`,
	"systemctl": `shift
echo "$*" >>"$HOME/calls"
[ ! -e "$HOME/no-systemd" ] || exit 1
[ ! -e "$HOME/fail-$1" ] || { echo "Failed to $1" >&2; exit 1; }
case "$1" in
  show) if [ "$3" = UnitPath ]; then echo "/run/systemd/user $HOME/.config/systemd/user"
    elif [ -e "$HOME/.config/systemd/user/$5" ]; then echo "$HOME/.config/systemd/user/$5"; fi ;;
  daemon-reload) echo reloaded ;;
  restart) : >"$HOME/active" ;;
  stop) rm -f "$HOME/active" ;;
  is-active) [ -e "$HOME/active" ] && echo active || { echo inactive; exit 4; } ;;
esac`,
	"launchctl": `echo "$1" >>"$HOME/calls"
[ ! -e "$HOME/fail-$1" ] || { echo "Load failed" >&2; exit 1; }
echo "$1 done"`,
	"loginctl": `cat "$HOME/linger" 2>/dev/null`,
	"crontab":  `cat "$HOME/crontab" 2>/dev/null`,
}

func newBox(t *testing.T) *box {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(home)
	b := &box{t: t, home: home, now: t1400, getenv: os.Getenv}
	for name, script := range fakes {
		b.write("bin/"+name, "#!/bin/sh\n"+script+"\n")
	}
	b.write("system", "Linux\n")
	b.write("linger", "yes\n")
	for name, value := range map[string]string{
		"HOME": home, "PATH": home + "/bin:" + os.Getenv("PATH"), "TZ": "America/New_York", "HOPPER_HOME": "/opt/hopper",
		"XDG_STATE_HOME": home + "/state", "XDG_CONFIG_HOME": "", "HOPPER_NOW": "", "REX_BLOCK": "block:a", "REX_PAIR": "",
		"GIT_CEILING_DIRECTORIES": filepath.Dir(home), "GIT_CONFIG_GLOBAL": "/dev/null",
	} {
		t.Setenv(name, value)
	}
	return b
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
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		b.t.Fatal(err)
	}
	return string(text)
}

func (b *box) remove(names ...string) {
	b.t.Helper()
	for _, name := range names {
		if err := os.RemoveAll(name); err != nil {
			b.t.Fatal(err)
		}
	}
}

func (b *box) env() run.Env {
	b.stdout.Reset()
	b.stderr.Reset()
	return run.Env{Getenv: b.getenv, Stdout: &b.stdout, Stderr: &b.stderr, Clock: clock.Clock{
		Now:   func() time.Time { return time.Unix(b.now, 0) },
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}}
}

// want runs hopper wake with these arguments and checks all that it says.
func (b *box) want(code int, stdout, stderr string, args ...string) {
	b.t.Helper()
	got := Run(b.t.Context(), args, b.env())
	if got != code || b.stdout.String() != stdout || b.stderr.String() != stderr {
		b.t.Errorf("wake %q = %d\n%s%s, want %d\n%s%s", args, got, &b.stdout, &b.stderr, code, stdout, stderr)
	}
}

// says runs hopper wake and checks its exit code and a part of what it says on stderr.
func (b *box) says(code int, part string, args ...string) {
	b.t.Helper()
	if got := Run(b.t.Context(), args, b.env()); got != code || !strings.Contains(b.stderr.String(), part) {
		b.t.Errorf("wake %q = %d, %q, want %d and %q", args, got, &b.stderr, code, part)
	}
}

// show puts a Claude Code pane on the screen.
func (b *box) show(text string) {
	b.t.Helper()
	b.write("screen", "⏺ Earlier output.\n\n"+text+"\n\n────────\n❯ \n────────\n  ~/git/app · 12% context\n")
}

const (
	stateDir  = "state/hopper/wake"
	stateFile = stateDir + "/block_a.json"
)

func TestUnknown(t *testing.T) {
	b := newBox(t)
	b.says(run.Usage, "no such wake command")
	b.says(run.Usage, "no such wake command", "nope")
}

func TestRegister(t *testing.T) {
	b := newBox(t)
	b.show("all good")
	b.want(run.OK, "registered block:a as a lane; hopper wake run resumes it after a usage limit\n", "", "register", "--role", "lane")
	want := `{
  "block": "block:a",
  "role": "lane",
  "repo": null,
  "dir": "` + b.home + `",
  "registered": "2026-12-11T19:00:00Z",
  "paused": null
}
`
	if got := b.read(stateFile); got != want {
		t.Errorf("the state is\n%s, want\n%s", got, want)
	}
	// In a repo, reached through a link.
	b.write("app/.git/config", "[remote \"origin\"]\n\turl = git@github.com:O/App.git\n")
	b.write("app/.git/HEAD", "ref: refs/heads/main\n")
	for _, dir := range []string{"app/.git/objects", "app/.git/refs"} {
		if err := os.Mkdir(dir, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("app", "link"); err != nil {
		t.Fatal(err)
	}
	t.Chdir("link")
	b.want(run.OK, "registered b/.. as a desk for o/app; hopper wake run resumes it after a usage limit\n", "",
		"register", "--role", "desk", "--block", "b/..")
	if got := b.read(b.home + "/" + stateDir + "/b_...json"); !strings.Contains(got, `"dir": "`+b.home+`/app"`) {
		t.Errorf("the folder must be the real one: %s", got)
	}
	b.want(run.OK, "b/..  desk  o/app\nblock:a  lane\n", "", "list")
}

func TestRegisterRefuses(t *testing.T) {
	b := newBox(t)
	for _, tt := range []struct {
		code       int
		part, args string
	}{
		{run.Usage, "needs --role lane, conductor or desk.", ""},
		{run.Usage, "--role needs lane", "--role"},
		{run.Usage, "needs --role", "--role boss"},
		{run.Usage, "--block needs", "--role lane --block"},
		{run.Usage, "unknown option for wake register: -x", "-x"},
		{run.Error, "Rex can't find block:a;", "--role lane"},
	} {
		b.says(tt.code, tt.part, append([]string{"register"}, strings.Fields(tt.args)...)...)
	}
	b.write("rex-capture", "echo 'Error: refused' >&2; exit 1\n")
	b.says(run.Error, "couldn't read block:a with rex (Error: refused); try again.", "register", "--role", "lane")
	b.write("rex-capture", "exit 1\n")
	b.says(run.Error, "with rex (no message)", "register", "--role", "lane")
	b.remove("rex-capture")
	b.show("fine")
	b.write("state", "a file")
	b.says(run.Error, "can't create "+b.home+"/"+stateDir, "register", "--role", "lane")
	b.remove("state")
	b.write(stateFile+"/x", "a folder in its place")
	b.says(run.Error, "can't write "+b.home+"/"+stateFile, "register", "--role", "lane")
	b.want(run.Nothing, "", "hopper: block:a isn't registered.\n", "unregister")
	t.Setenv("REX_BLOCK", "")
	b.says(run.Nothing, "resume after limits needs rex", "register", "--role", "lane")
}

func TestUnregister(t *testing.T) {
	b := newBox(t)
	b.write(stateFile, "{}")
	b.want(run.OK, "unregistered block:a\n", "", "unregister")
	b.want(run.Nothing, "", "hopper: block:a isn't registered.\n", "unregister", "--block", "block:a")
	b.says(run.Usage, "--block needs", "unregister", "--block")
	b.says(run.Usage, "unknown option for wake unregister: x", "unregister", "x")
	b.says(run.Usage, "needs --block (or REX_BLOCK)", "unregister", "--block", "")
}

// A file that can't be read doesn't hide the other panes.
func TestList(t *testing.T) {
	b := newBox(t)
	b.want(run.OK, "", "", "list")
	b.want(run.OK, "[]\n", "", "list", "--json")
	b.says(run.Usage, "usage: hopper wake list", "list", "x")
	b.write(stateDir+"/a.json", `{"block": "a", "role": "lane", "paused": {"reset_local": "15:00", "sent": true}}`)
	b.write(stateDir+"/b.json", `{"block": "b", "role": "desk", "repo": "o/b", "paused": {"reset_local": "16:00"}}`)
	b.write(stateDir+"/c.json", `broken`)
	b.write(stateDir+"/d.json", `{} {}`)
	b.write(stateDir+"/e.json", `7`)
	b.write(stateDir+"/.f.json", `{}`)
	b.want(run.OK, "a  lane  paused until 15:00 (continue sent)\nb  desk  o/b  paused until 16:00\n", "", "list")
	b.want(run.OK, `[{"block":"a","role":"lane","paused":{"reset_local":"15:00","sent":true}},`+
		`{"block":"b","role":"desk","repo":"o/b","paused":{"reset_local":"16:00"}},7]`+"\n", "", "list", "--json")
}

// An empty answer would say that nothing is registered.
func TestPanesFolderThatCantBeRead(t *testing.T) {
	b := newBox(t)
	b.want(run.OK, "[]\n", "", "list", "--json")
	b.write(stateDir, "not a folder")
	b.says(run.Error, "can't read the registered panes", "list", "--json")
	if b.stdout.String() != "" {
		t.Errorf("list printed %q", &b.stdout)
	}
	if os.Geteuid() == 0 {
		return // root can read everything
	}
	b.remove(stateDir)
	b.register()
	if err := os.Chmod(stateDir, 0o300); err != nil {
		t.Fatal(err)
	}
	b.says(run.Error, "can't read the registered panes", "run")
	// The names can be read, but not the files.
	if err := os.Chmod(stateDir, 0o400); err != nil {
		t.Fatal(err)
	}
	b.says(run.Error, "can't read the registered panes", "list", "--json")
	if err := os.Chmod(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestLog(t *testing.T) {
	b := newBox(t)
	const log = "state/hopper/wake.log"
	b.says(run.Nothing, "the wake log is empty", "log")
	b.write(log, "")
	b.says(run.Nothing, "the wake log is empty", "log")
	b.write(log, "1\n2\n3\n")
	b.want(run.OK, "1\n2\n3\n", "", "log")
	b.want(run.OK, "2\n3\n", "", "log", "-n", "2")
	b.write(log, "1\n2\n3")
	b.want(run.OK, "2\n3", "", "log", "-n", "2")
	for _, args := range []string{"-n", "-n 0", "-n x", "-n 1 2", "5", "-n 1000000"} {
		b.says(run.Usage, "usage: hopper wake log", append([]string{"log"}, strings.Fields(args)...)...)
	}
	b.remove(log)
	b.write(log+"/x", "")
	b.says(run.Error, "can't read the wake log", "log")
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

// Without HOME there is no place for the state, and a closed stdout is an error.
func TestNowhere(t *testing.T) {
	b := newBox(t)
	b.show("fine")
	b.getenv = func(name string) string {
		if name == "HOPPER_HOME" || name == "REX_BLOCK" {
			return "x"
		}
		return ""
	}
	for _, args := range []string{"register --role lane", "unregister", "list", "run", "log", "install"} {
		b.says(run.Error, "set HOME", strings.Fields(args)...)
	}
	env := b.env()
	env.Getenv, env.Stdout = os.Getenv, brokenWriter{}
	if code := Run(t.Context(), []string{"list", "--json"}, env); code != run.Error || !strings.Contains(b.stderr.String(), "can't print the answer") {
		t.Errorf("a stdout that fails: %d, %s", code, &b.stderr)
	}
}

// A conductor's register also keeps the record hopper up reads; unregister drops it. A desk has none.
func TestRegisterRecordsForUp(t *testing.T) {
	b := newBox(t)
	b.show("all good")
	b.write("rex-ls", `cat "$HOME/sessions"; exit 0`)
	b.write("sessions", `{"sessions":[{"session_id":"session:s","label":"conductor-app"}]}`)
	for name, value := range map[string]string{
		"REX_PAIR": "1", "REX_PAIR_SESSION": "session:s", "REX_PAIR_PANE": "block:r", "REX_PAIR_REPO": b.home,
		"CLAUDE_CODE_SESSION_ID": "conv", "CLAUDE_PID": "7", "REX_PAIR_LANE_REPO": "O/Lane",
	} {
		t.Setenv(name, value)
	}
	const record = "state/hopper/restart/session_s.json"
	b.want(run.OK, "registered block:a as a desk; hopper wake run resumes it after a usage limit\n", "", "register", "--role", "desk")
	if b.read(record) != "" {
		t.Error("a desk has no record")
	}
	b.want(run.OK, "registered block:a as a conductor; hopper wake run resumes it after a usage limit\n",
		"hopper: hopper up can't bring this session back after a restart: the repo on GitHub isn't known here.\n", "register", "--role", "conductor")
	b.want(run.OK, "registered block:a as a lane; hopper wake run resumes it after a usage limit\n", "", "register", "--role", "lane")
	if got := b.read(record); !strings.Contains(got, `"role": "lane"`) || !strings.Contains(got, `"repo": "o/lane"`) || !strings.Contains(got, `"pid": 7`) {
		t.Errorf("the record is %s", got)
	}
	b.want(run.OK, "unregistered block:a\n", "", "unregister")
	if b.read(record) != "" {
		t.Error("unregister drops the record")
	}
}
