package livemap

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// box is a HOME, a state folder, a checkout whose map server is built, the repo's mock gh, and fakes of
// uname (it prints the file system), launchctl (it logs to calls; the file loaded holds its pid) and scutil.
// What would become another program, or start one, is kept in ran instead.
type box struct {
	t                    *testing.T
	root, home, checkout string
	state, mock          string
	fixtures             string
	vars                 map[string]string
	stdout, stderr       strings.Builder
	now                  time.Time
	slept                time.Duration
	ran                  []proc.Cmd
	started              []proc.Cmd
}

func newBox(t *testing.T) *box {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fixtures, err := filepath.Abs("../../../test/fixtures/bin")
	if err != nil {
		t.Fatal(err)
	}
	b := &box{t: t, root: root, home: root + "/home", checkout: root + "/checkout", state: root + "/state", mock: root + "/gh",
		fixtures: fixtures, now: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	b.vars = map[string]string{"HOME": b.home, "XDG_STATE_HOME": b.state, "HOPPER_HOME": b.checkout}
	t.Setenv("MOCK_GH_DIR", b.mock)
	t.Setenv("MOCK_GH_LOG", root+"/gh.log")
	t.Setenv("PATH", root+"/bin:"+fixtures+":"+os.Getenv("PATH"))
	b.program("uname", `cat "`+root+`/system" 2>/dev/null || echo Linux`)
	b.program("scutil", `cat "`+root+`/hostname"`)
	b.program("launchctl", `echo "$*" >>"`+root+`/calls"
case "$1" in
  print) [ -e "`+root+`/loaded" ] || exit 113; printf '\tpid = %s\n' "$(cat "`+root+`/loaded")" ;;
  bootout) rm -f "`+root+`/loaded" ;;
  bootstrap) [ ! -e "`+root+`/fail-bootstrap" ] || { echo no >&2; exit 5; }; echo 1 >"`+root+`/loaded" ;;
esac`)
	b.write(root+"/gh/auth-status.err", "  - Token scopes: 'project'\n")
	b.write(b.home+"/.config/hopper/config", "owner=o\nproject=1\n")
	b.board()
	// The map's server, built from this checkout.
	b.write(b.checkout+"/map/main.go", "package main\n")
	old := b.now.Add(-time.Hour)
	for _, p := range []string{b.checkout + "/map/main.go", b.checkout + "/map"} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	b.write(b.state+"/hopper/map/hopper-map", "#!/bin/sh\n")
	if err := os.Chmod(b.state+"/hopper/map/hopper-map", 0o755); err != nil {
		t.Fatal(err)
	}
	b.write(b.state+"/hopper/map/hopper-map.src", b.checkout+"\n")
	become = func(c proc.Cmd) error { b.ran = append(b.ran, c); return nil }
	start = func(c proc.Cmd) error { b.started = append(b.started, c); return nil }
	t.Cleanup(func() { become, start = proc.Become, proc.Start })
	return b
}

// withoutGo leaves PATH with the box's programs, the mock gh, the real jq and the system's folders, where Go
// usually isn't. A runner may keep jq and gh elsewhere (macOS has gh in Homebrew's folder), so both are kept.
func (b *box) withoutGo() {
	b.t.Helper()
	jq, err := proc.Path("jq")
	if err != nil {
		b.t.Skip("jq isn't on PATH")
	}
	if err := os.Symlink(jq, b.root+"/bin/jq"); err != nil {
		b.t.Fatal(err)
	}
	b.t.Setenv("PATH", b.root+"/bin:"+b.fixtures+":/usr/bin:/bin")
}

func (b *box) program(name, script string) {
	b.write(b.root+"/bin/"+name, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(b.root+"/bin/"+name, 0o755); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) write(path, text string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) read(path string) string {
	text, _ := os.ReadFile(path)
	return string(text)
}

// item is one item of the board, a node of GitHub's answer; more is added to it.
func item(ref, more string) string {
	repo, number, _ := strings.Cut(ref, "#")
	return `{"id":"I` + number + `","isArchived":false,"content":{"__typename":"Issue","id":"C` + number + `","number":` + number +
		`,"title":"T` + number + `","url":"u/` + number + `","state":"OPEN","repository":{"nameWithOwner":"` + repo +
		`"},"labels":{"totalCount":0,"nodes":[]},"blockedBy":{"nodes":[]}}` + more + `}`
}

// board answers the board read with these items.
func (b *box) board(nodes ...string) {
	b.write(b.mock+"/HopperProject.out", `{"data":{"repositoryOwner":{"projectV2":{"id":"P","title":"Hopper","url":"https://board",
	"fields":{"nodes":[]},"items":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[`+strings.Join(nodes, ",")+`]}}}}}`)
}

func (b *box) env() run.Env {
	b.stdout.Reset()
	b.stderr.Reset()
	return run.Env{Getenv: func(k string) string { return b.vars[k] }, Stdout: &b.stdout, Stderr: &b.stderr,
		Clock: clock.Clock{Now: func() time.Time { return b.now }, Sleep: func(ctx context.Context, d time.Duration) error {
			b.slept += d
			return ctx.Err()
		}}}
}

func (b *box) run(args ...string) int { return Run(context.Background(), args, b.env()) }

// want checks the exit code and what was said.
func (b *box) want(code, got int, stdout, stderr string) {
	b.t.Helper()
	if got != code || b.stdout.String() != stdout || b.stderr.String() != stderr {
		b.t.Errorf("exit %d\nstdout %q\nstderr %q\nwant %d\nstdout %q\nstderr %q", got, &b.stdout, &b.stderr, code, stdout, stderr)
	}
}

// snapshot runs map --json and returns what it printed, decoded.
func (b *box) snapshot(args ...string) map[string]any {
	b.t.Helper()
	if code := b.run(append([]string{"--json"}, args...)...); code != 0 {
		b.t.Fatalf("map --json %v: %d %s", args, code, &b.stderr)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(b.stdout.String()), &v); err != nil {
		b.t.Fatal(err)
	}
	return v
}

// pick returns a part of a snapshot as compact JSON.
func pick(v any, path ...any) string {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			v = v.(map[string]any)[k]
		case int:
			v = v.([]any)[k]
		}
	}
	text, _ := json.Marshal(v)
	return string(text)
}

// port returns a port that nothing listens on, and one that something does.
func ports(t *testing.T) (free, used string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	used = strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	t.Cleanup(func() { _ = l.Close() })
	m, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	free = strconv.Itoa(m.Addr().(*net.TCPAddr).Port)
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	return free, used
}
