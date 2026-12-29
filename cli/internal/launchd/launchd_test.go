package launchd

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

// box is a HOME with fakes of launchctl and uname. The file running has how often print still finds the agent,
// and fail-<command> makes that command fail.
type box struct {
	t      *testing.T
	home   string
	slept  time.Duration
	stderr strings.Builder
}

func newBox(t *testing.T) *box {
	t.Helper()
	b := &box{t: t, home: t.TempDir()}
	t.Setenv("HOME", b.home)
	t.Setenv("PATH", b.home+"/bin:"+os.Getenv("PATH"))
	b.program("uname", `cat "$HOME/system"`)
	b.program("launchctl", `echo "$1" >>"$HOME/calls"
[ ! -e "$HOME/fail-$1" ] || { echo "Load failed" >&2; exit 1; }
if [ "$1" = print ]; then
  n="$(cat "$HOME/running" 2>/dev/null || echo 0)"
  [ "$n" -gt 0 ] || exit 113
  echo $((n - 1)) >"$HOME/running"
fi
echo "$1 done"`)
	return b
}

func (b *box) program(name, script string) {
	b.write("bin/"+name, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(b.home+"/bin/"+name, 0o777); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) write(name, text string) {
	b.t.Helper()
	file := filepath.Join(b.home, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o666); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) calls() string {
	b.t.Helper()
	text, err := os.ReadFile(b.home + "/calls")
	if err != nil {
		b.t.Fatal(err)
	}
	if err := os.Remove(b.home + "/calls"); err != nil {
		b.t.Fatal(err)
	}
	return strings.ReplaceAll(strings.TrimSpace(string(text)), "\n", " ")
}

func (b *box) env() run.Env {
	b.stderr.Reset()
	return run.Env{Getenv: os.Getenv, Stderr: &b.stderr, Clock: clock.Clock{Sleep: func(ctx context.Context, d time.Duration) error {
		b.slept += d
		return ctx.Err()
	}}}
}

func (b *box) agent() Agent {
	return Agent{Label: "a.b", Path: "/x&y:/bin", Log: b.home + "/state/a.log", Args: []string{"/opt/<h>", "go"}, Schedule: "<key>When</key>"}
}

func TestOnMac(t *testing.T) {
	b := newBox(t)
	b.write("system", "Darwin\n")
	if !OnMac(t.Context()) {
		t.Error("Darwin is a Mac")
	}
	b.write("system", "Linux\n")
	if OnMac(t.Context()) {
		t.Error("Linux isn't")
	}
}

func TestSearchPath(t *testing.T) {
	if got := SearchPath("/a/hopper", "/b/jq", "/a/gh", "/usr/bin/git"); got != "/a:/b:/usr/bin:/bin" {
		t.Errorf("got %s", got)
	}
}

func TestPlist(t *testing.T) {
	b := newBox(t)
	want := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>a.b</string>
  <key>ProgramArguments</key>
  <array><string>/opt/&lt;h&gt;</string><string>go</string></array>
  <key>When</key>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>/x&amp;y:/bin</string></dict>
  <key>StandardOutPath</key><string>` + b.home + `/state/a.log</string>
  <key>StandardErrorPath</key><string>` + b.home + `/state/a.log</string>
</dict>
</plist>
`
	if got := b.agent().Plist(); got != want {
		t.Errorf("got %s", got)
	}
}

func TestInstall(t *testing.T) {
	b := newBox(t)
	want := b.home + "/Library/LaunchAgents/a.b.plist"
	var out strings.Builder
	file, err := b.agent().Install(t.Context(), b.env(), &out)
	if err != nil || file != want || out.String() != "bootstrap done\n" || b.calls() != "bootout bootstrap" {
		t.Errorf("got %q, %v, %q", file, err, &out)
	}
	if text, err := os.ReadFile(want); err != nil || string(text) != b.agent().Plist() {
		t.Errorf("wrote %q, %v", text, err)
	}

	// One that must wait doesn't load the agent before the old process has gone.
	waits := b.agent()
	waits.Wait = true
	b.write("running", "3")
	if _, err := waits.Install(t.Context(), b.env(), &out); err != nil || b.slept != 300*time.Millisecond ||
		b.calls() != "bootout print print print print bootstrap" {
		t.Errorf("it waited %s: %v", b.slept, err)
	}
	b.write("running", "999")
	b.slept = 0
	if _, err := waits.Install(t.Context(), b.env(), &out); err == nil || b.slept != 30*time.Second ||
		err.Error() != "the agent a.b is still stopping after 30 seconds; run this command again in a minute." ||
		strings.Contains(b.calls(), "bootstrap") {
		t.Errorf("it waited %s: %v", b.slept, err)
	}
	if _, err := waits.Uninstall(t.Context(), b.env()); err == nil {
		t.Error("an agent that doesn't stop can't be uninstalled")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := waits.Install(ctx, b.env(), &out); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestInstallFails(t *testing.T) {
	b := newBox(t)
	file := b.home + "/Library/LaunchAgents/a.b.plist"
	fails := func(want string) {
		t.Helper()
		if _, err := b.agent().Install(t.Context(), b.env(), &strings.Builder{}); err == nil || err.Error() != want {
			t.Errorf("got %v, want %s", err, want)
		}
	}
	if _, err := b.agent().Install(t.Context(), b.env(), full{}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Errorf("got %v", err)
	}
	b.write("fail-bootstrap", "")
	fails("launchctl couldn't load " + file + "; see its message above.")
	if b.stderr.String() != "Load failed\n" {
		t.Errorf("launchctl's own words are lost: %q", &b.stderr)
	}
	if err := os.RemoveAll(b.home + "/Library"); err != nil {
		t.Fatal(err)
	}
	b.write("Library/LaunchAgents/a.b.plist/x", "")
	fails("can't write " + file)
	if err := os.RemoveAll(b.home + "/Library"); err != nil {
		t.Fatal(err)
	}
	b.write("Library", "a file")
	fails("can't create " + b.home + "/Library/LaunchAgents")
}

func TestUninstall(t *testing.T) {
	b := newBox(t)
	if _, err := b.agent().Uninstall(t.Context(), b.env()); !errors.Is(err, ErrNone) {
		t.Errorf("got %v", err)
	}
	file := "Library/LaunchAgents/a.b.plist"
	b.write(file, "x")
	if got, err := b.agent().Uninstall(t.Context(), b.env()); err != nil || got != b.home+"/"+file || b.calls() != "bootout" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := os.Stat(b.home + "/" + file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file is still there: %v", err)
	}
}

func TestPlistWithEnv(t *testing.T) {
	a := Agent{Label: "a.b", Path: "/bin", Log: "/l", Args: []string{"x"}, Env: []Var{{"A", "1&2"}, {"B_C", "<d>"}}}
	if want := "<dict><key>PATH</key><string>/bin</string><key>A</key><string>1&amp;2</string><key>B_C</key><string>&lt;d&gt;</string></dict>"; !strings.Contains(a.Plist(), want) {
		t.Errorf("got %s", a.Plist())
	}
	if f := a.File(run.Env{Getenv: func(string) string { return "/h" }}); f != "/h/Library/LaunchAgents/a.b.plist" {
		t.Errorf("File = %q", f)
	}
}

func TestPid(t *testing.T) {
	b := newBox(t)
	b.program("launchctl", `[ -e "$HOME/loaded" ] || exit 113
printf 'gui/1/a.b = {\n\tstate = running\n\tpid = %s\n}\n' "$(cat "$HOME/loaded")"`)
	if pid := b.agent().Pid(t.Context()); pid != "" {
		t.Errorf("not loaded, pid %q", pid)
	}
	b.write("loaded", "4242")
	if pid := b.agent().Pid(t.Context()); pid != "4242" {
		t.Errorf("pid %q", pid)
	}
	b.write("loaded", "x1")
	if pid := b.agent().Pid(t.Context()); pid != "" {
		t.Errorf("a pid that isn't one: %q", pid)
	}
}

func TestWrite(t *testing.T) {
	b := newBox(t)
	a := b.agent()
	a.Log = b.home + "/state/x/a.log"
	file, err := a.Write(b.env())
	if err != nil || file != b.home+"/Library/LaunchAgents/a.b.plist" {
		t.Fatalf("got %q, %v", file, err)
	}
	if text, err := os.ReadFile(file); err != nil || string(text) != a.Plist() {
		t.Errorf("the file has %q, %v", text, err)
	}
	if info, err := os.Stat(b.home + "/state/x"); err != nil || !info.IsDir() {
		t.Errorf("no folder for the log: %v", err)
	}
	if _, err := os.Stat(b.home + "/calls"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Write ran launchctl: %v", err)
	}
	b.write("state2", "a file")
	a.Log = b.home + "/state2/a.log"
	if _, err := a.Write(b.env()); err == nil || err.Error() != "can't create "+b.home+"/state2" {
		t.Errorf("got %v", err)
	}
}
