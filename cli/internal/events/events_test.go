package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// With this set, the test binary is a writer: see TestWritersAtOnce.
const writer = "EVENTS_TEST_WRITER"

const perWriter = 50

func TestMain(m *testing.M) {
	if name := os.Getenv(writer); name != "" {
		env := run.Env{Getenv: os.Getenv, Stdout: os.Stdout, Stderr: os.Stderr, Clock: clock.Real()}
		for i := range perWriter {
			Append(context.Background(), env, Event{Kind: name, Text: longText(i)})
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func longText(i int) string { return fmt.Sprint(i, strings.Repeat("x", 5000)) }

const epoch = 1_800_000_000

// box is a state folder of its own, with a clock that only sleeping moves.
type box struct {
	t              *testing.T
	dir            string
	slept          time.Duration
	onSleep        func()
	stdout, stderr strings.Builder
}

func newBox(t *testing.T, lines ...string) *box {
	t.Helper()
	b := &box{t: t, dir: t.TempDir()}
	if len(lines) > 0 {
		b.add(strings.Join(lines, "\n") + "\n")
	}
	return b
}

func (b *box) path(name string) string { return filepath.Join(b.dir, "hopper", name) }

func (b *box) mkdir(path string) {
	b.t.Helper()
	if err := os.MkdirAll(path, 0o777); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) emptyFile(path string) {
	b.t.Helper()
	if err := os.WriteFile(path, nil, 0o666); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) add(text string) {
	b.t.Helper()
	b.mkdir(b.path(""))
	file, err := os.OpenFile(b.path("events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		b.t.Fatal(err)
	}
	_, err = file.WriteString(text)
	if err := errors.Join(err, file.Close()); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) env() run.Env {
	return run.Env{
		Getenv: func(name string) string { return map[string]string{"XDG_STATE_HOME": b.dir}[name] },
		Stdout: &b.stdout, Stderr: &b.stderr,
		Clock: clock.Clock{
			Now: func() time.Time { return time.Unix(epoch, 0).Add(b.slept) },
			Sleep: func(ctx context.Context, d time.Duration) error {
				b.slept += d
				if b.onSleep != nil {
					b.onSleep()
				}
				return ctx.Err()
			},
		},
	}
}

// homeless is an environment with neither HOME nor XDG_STATE_HOME.
func (b *box) homeless() run.Env {
	env := b.env()
	env.Getenv = func(string) string { return "" }
	return env
}

// run checks what hopper events does with args; stderr is a part of it.
func (b *box) run(args []string, code int, stdout, stderr string) {
	b.t.Helper()
	b.stdout.Reset()
	b.stderr.Reset()
	got := Run(b.t.Context(), args, b.env())
	if got != code || b.stdout.String() != stdout || !strings.Contains(b.stderr.String(), stderr) ||
		(stderr == "") != (b.stderr.Len() == 0) {
		b.t.Errorf("events %q = %d\nstdout %q\nstderr %q\nwant %d\nstdout %q\nstderr %q",
			args, got, &b.stdout, &b.stderr, code, stdout, stderr)
	}
}

var three = []string{
	`{"time":"T1","kind":"shipped","repo":"o/app","ref":"o/app#9","text":"one","train":"1","notify":true}`,
	`{"time":"T2","kind":"parked","repo":"O/Web","ref":null,"text":"two"}`,
	`{"time":"T3","kind":"stopped","repo":null,"text":null}`,
}

const (
	line1 = "T1  shipped  o/app  o/app#9  one\n"
	line2 = "T2  parked  O/Web  two\n"
	line3 = "T3  stopped  -  null\n"
)

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"--since"}, "--since needs a value."},
		{[]string{"--since", "x"}, "--since takes a line number: x"},
		{[]string{"--since", "-1"}, "--since takes a line number: -1"},
		{[]string{"--wait", "1.5"}, "--wait takes seconds: 1.5"},
		{[]string{"--repo", "app"}, "--repo takes owner/repo: app"},
		{[]string{"--repo", "a/b/c"}, "--repo takes owner/repo: a/b/c"},
		{[]string{"--as", "me"}, "--as takes desk."},
		{[]string{"append"}, "unknown option for events: append (see hopper --help)"},
		{[]string{"--end", "--json"}, "--end goes on its own."},
		{[]string{"--desk-alive", "--json"}, "--desk-alive goes on its own."},
		{[]string{"--since", "x", "--nope"}, "--since takes a line number: x"},
	}
	for _, tt := range tests {
		newBox(t, three...).run(tt.args, run.Usage, "", "hopper: "+tt.want+"\n")
	}
}

func TestList(t *testing.T) {
	tests := []struct {
		args string
		code int
		want string
	}{
		{"", 0, line1 + line2 + line3},
		{"--since 1", 0, line2 + line3},
		{"--since 002", 0, line3},
		{"--since 3", 3, ""},
		{"--since 99999999999999999999", 3, ""},
		{"--repo o/WEB", 0, line2},
		{"--kind parked,shipped", 0, line1 + line2},
		{"--kind shipped --kind parked", 0, line2},
		{"--kind shipped --repo o/web", 3, ""},
		{"--json", 0, `{"end":3,"events":[` + strings.Join(three, ",") + "]}\n"},
		{"--json --since 2", 0, `{"end":3,"events":[` + three[2] + "]}\n"},
		{"--json --since 7", 3, `{"end":3,"events":[]}` + "\n"},
		{"--end", 0, "3\n\n"},
		{"--json --since 1 --end", 0, "3\n\n"},
	}
	for _, tt := range tests {
		newBox(t, three...).run(strings.Fields(tt.args), tt.code, tt.want, "")
	}
	newBox(t, three...).run([]string{"--kind", ""}, 0, line1+line2+line3, "")
}

func TestNoLog(t *testing.T) {
	b := newBox(t)
	b.run([]string{"--end"}, 0, "0\n", "")
	b.run(nil, 3, "", "")
	b.run([]string{"--json"}, 3, `{"end":0,"events":[]}`+"\n", "")
	b.mkdir(b.path("events.jsonl"))
	b.run([]string{"--end"}, 0, "0\n", "")
}

func TestALogThatCantBeRead(t *testing.T) {
	b := newBox(t)
	b.emptyFile(b.path(""))
	b.run([]string{"--end"}, 1, "", "can't read the events log; check the file")
	b.run([]string{"--json"}, 1, "", "can't read the events log; check the file")
	b.stderr.Reset()
	if code := Run(t.Context(), nil, b.homeless()); code != 1 || !strings.Contains(b.stderr.String(), "set HOME") {
		t.Errorf("without HOME: %d, %q", code, &b.stderr)
	}
}

type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, errors.New("broken") }

func TestOutputThatCantBeWritten(t *testing.T) {
	env := newBox(t, three...).env()
	env.Stdout = broken{}
	for _, args := range [][]string{nil, {"--end"}} {
		if code := Run(t.Context(), args, env); code != 1 {
			t.Errorf("events %q = %d, want 1", args, code)
		}
	}
}

func TestDamage(t *testing.T) {
	tests := []struct{ name, log, args, want string }{
		{"lines that aren't events", "junk\n\n[1]\n\"x\"\nnull\n{\"k\":1}\n", "", `{"k":1}`},
		{"events before the damage", "{\"k\":1} junk\njunk {\"k\":2}\n{\"k\":3}{\"k\":4}\n", "", `{"k":1},{"k":3},{"k":4}`},
		{"an event over two lines", "{\"k\":\n1}\n", "", `{"k":1}`},
		{"the same beside damage", "{\"k\":\n1}\njunk\n", "", ``},
		{"a line still being written", "{\"k\":1}\n{\"k\":2}", "", `{"k":1}`},
		{"a repo that isn't text", "{\"repo\":5}\n{\"repo\":\"o/a\"}\n", "--repo o/a", `{"repo":"o/a"}`},
		{"and others on its line", "{\"repo\":5}{\"repo\":\"o/a\"} junk\n", "--repo o/a", `{"repo":"o/a"}`},
		{"a kind that isn't text", "{\"kind\":5}\n{\"kind\":[\"a\"]}\n{\"kind\":\"a\"}\n", "--kind a", `{"kind":"a"}`},
		{"the last of a repeated key counts", "{\"kind\":\"a\",\"kind\":\"b\"}\n", "--kind b", `{"kind":"b"}`},
		{"and the first doesn't", "{\"kind\":\"a\",\"kind\":\"b\"}\n", "--kind a", ``},
		{"no kind is the empty kind", "{\"kind\":null}\n{\"kind\":false}\n{\"x\":1}\n", "--kind a,", `{"kind":null},{"kind":false},{"x":1}`},
		{"other fields stay", "{\"kind\":\"a\",\"pr\":34,\"run\":12345678901234567890}\n", "", `{"kind":"a","pr":34,"run":12345678901234567890}`},
		{"only the case of ASCII is folded", "{\"repo\":\"o/K\"}\n", "--repo o/k", ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBox(t)
			b.add(tt.log)
			code := run.OK
			if tt.want == "" {
				code = run.Nothing
			}
			want := fmt.Sprintf(`{"end":%d,"events":[%s]}`, strings.Count(tt.log, "\n"), tt.want) + "\n"
			b.run(append(strings.Fields(tt.args), "--json"), code, want, "")
		})
	}
}

func TestWait(t *testing.T) {
	b := newBox(t, three...)
	b.run([]string{"--wait", "60"}, 0, line1+line2+line3, "")
	if b.slept != 0 {
		t.Errorf("waited %s though there was something", b.slept)
	}
	b.run([]string{"--since", "3", "--wait", "5", "--json"}, 3, `{"end":3,"events":[]}`+"\n", "")
	if b.slept != 5*time.Second {
		t.Errorf("waited %s, want 5s", b.slept)
	}
	b.slept = 0
	b.onSleep = func() {
		switch b.slept {
		case 4 * time.Second:
			b.add(`{"kind":"other"}` + "\n")
		case 8 * time.Second:
			b.add(`{"kind":"late","time":"T5","text":"x"}` + "\n")
		}
	}
	b.run([]string{"--since", "3", "--wait", "99999999999999999999", "--kind", "late"}, 0, "T5  late  -  x\n", "")
	if b.slept != 8*time.Second {
		t.Errorf("woke after %s, want 8s", b.slept)
	}
}

// A Mac that slept through the rest of the wait: the clock jumps.
func TestWaitEndsByTheClock(t *testing.T) {
	b := newBox(t)
	b.onSleep = func() { b.slept += time.Hour }
	b.run([]string{"--wait", "3600"}, 3, "", "")
	if b.slept > time.Hour+every {
		t.Errorf("waited %s, want it to end when the hour is over", b.slept)
	}
}

// The waits of a context that is about to be cleared end, or they would wake the next one (#281).
func TestWaitEndsWhenItsPaneIsRefreshed(t *testing.T) {
	for name, tt := range map[string]struct {
		pane   string
		before bool
		want   time.Duration
	}{
		"its own pane":       {"block:a", false, 2 * every},
		"another pane":       {"block:b", false, time.Minute},
		"no pane":            {"", false, time.Minute},
		"asked for long ago": {"block:a", true, time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBox(t, three...)
			t.Setenv("REX_BLOCK", tt.pane)
			t.Setenv("XDG_STATE_HOME", b.dir)
			e := b.env()
			e.Getenv = os.Getenv
			e.Stdout, e.Stderr = &b.stdout, &b.stderr
			state, err := e.StateDir()
			if err != nil {
				t.Fatal(err)
			}
			ask := func() {
				if err := os.MkdirAll(filepath.Join(state, "wake"), 0o777); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(state, "wake", "block_a.refresh"), nil, 0o666); err != nil {
					t.Fatal(err)
				}
			}
			if tt.before {
				ask()
			}
			b.onSleep = func() {
				if b.slept == 2*every {
					ask()
				}
			}
			if code := Run(t.Context(), []string{"--since", "3", "--wait", "60"}, e); code != 3 || b.slept != tt.want {
				t.Errorf("Run = %d after %s, want 3 after %s", code, b.slept, tt.want)
			}
		})
	}
}

func TestWaitStopsWithItsContext(t *testing.T) {
	b := newBox(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b.onSleep = cancel
	if code := Run(ctx, []string{"--wait", "60"}, b.env()); code != 1 || !strings.Contains(b.stderr.String(), "was stopped") {
		t.Errorf("Run = %d, %q", code, &b.stderr)
	}
	if b.slept != every {
		t.Errorf("went on for %s", b.slept)
	}
}

func TestDesk(t *testing.T) {
	b := newBox(t)
	alive := func(code int) {
		t.Helper()
		b.run([]string{"--desk-alive"}, code, "", "")
	}
	alive(1)
	b.run([]string{"--as", "desk", "--end"}, 0, "0\n", "")
	alive(1) // only listening counts
	b.run([]string{"--as", "desk"}, 3, "", "")
	alive(0)
	b.slept = deskFresh - time.Second
	alive(0)
	b.slept = deskFresh
	alive(1)
	// A long wait keeps the mark fresh.
	b.run([]string{"--as", "desk", "--wait", "7200"}, 3, "", "")
	alive(0)

	if err := os.Remove(b.path("desk.alive")); err != nil {
		t.Fatal(err)
	}
	b.mkdir(b.path("desk.alive"))
	b.run([]string{"--as", "desk"}, 3, "", "")
	alive(1)

	// A mark that can't be written in is still refreshed.
	if err := os.Remove(b.path("desk.alive")); err != nil {
		t.Fatal(err)
	}
	b.emptyFile(b.path("desk.alive"))
	if err := os.Chmod(b.path("desk.alive"), 0o444); err != nil {
		t.Fatal(err)
	}
	b.slept += 3 * deskFresh
	b.run([]string{"--as", "desk"}, 3, "", "")
	alive(0)

	spoiled := newBox(t)
	spoiled.mkdir(spoiled.path("events.jsonl"))
	if err := os.Symlink("missing/file", spoiled.path("desk.alive")); err != nil {
		t.Fatal(err)
	}
	spoiled.run([]string{"--as", "desk"}, 3, "", "hopper: couldn't mark the desk as running.\n")
	if deskAlive(b.homeless()) || markDesk(b.homeless()) == nil {
		t.Error("without HOME there is no desk")
	}
}

func TestAppend(t *testing.T) {
	b := newBox(t)
	b.slept = 90 * time.Second
	for _, args := range [][]string{
		{"shipped", "o/app", "o/app#9", "a <b> & \"c\"\n\té", "20261210-1", "true"},
		{"queued", "", "", "", "", "false"},
		{"parked", "o/app", "", "cut \xff off", "", ""},
	} {
		if code := RunAppend(t.Context(), args, b.env()); code != 0 || b.stderr.Len() > 0 {
			t.Errorf("RunAppend(%q) = %d, %q", args, code, &b.stderr)
		}
	}
	got, err := os.ReadFile(b.path("events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(epoch+90, 0).UTC().Format(time.RFC3339)
	want := `{"time":"` + at + `","kind":"shipped","repo":"o/app","ref":"o/app#9","text":"a <b> & \"c\"\n\t` + "é" + `","train":"20261210-1","notify":true}
{"time":"` + at + `","kind":"queued","repo":null,"ref":null,"text":"","train":null,"notify":false}
{"time":"` + at + `","kind":"parked","repo":"o/app","ref":null,"text":"cut ` + "�" + ` off","train":null}
`
	if string(got) != want {
		t.Errorf("the log is\n%s\nwant\n%s", got, want)
	}
	if _, err := os.Stat(b.path("events.jsonl.lock")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the lock is left: %v", err)
	}
	if code := RunAppend(t.Context(), []string{"k"}, b.env()); code != run.Usage {
		t.Errorf("RunAppend with too few arguments = %d", code)
	}
}

func TestAppendNeverFailsItsCaller(t *testing.T) {
	tests := []struct {
		name  string
		spoil func(b *box)
		want  string
	}{
		{"no folder", func(b *box) { b.emptyFile(b.path("")) }, " (no folder for %s).\n"},
		{"the log is a folder", func(b *box) { b.mkdir(b.path("events.jsonl")) }, " in %s.\n"},
		{"a live holder", func(b *box) {
			b.mkdir(b.path("events.jsonl.lock"))
			b.emptyFile(b.path("events.jsonl.lock/pid." + strconv.Itoa(os.Getppid())))
		}, " (can't lock %s.lock).\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBox(t)
			tt.spoil(b)
			code := RunAppend(t.Context(), []string{"k", "", "", "", "", ""}, b.env())
			want := "hopper: couldn't record the k event" + fmt.Sprintf(tt.want, b.path("events.jsonl"))
			if code != 0 || b.stderr.String() != want {
				t.Errorf("got %d, %q; want 0, %q", code, &b.stderr, want)
			}
		})
	}
	b := newBox(t)
	Append(t.Context(), b.homeless(), Event{Kind: "k"})
	if !strings.Contains(b.stderr.String(), "couldn't record the k event: neither") {
		t.Errorf("without HOME: %q", &b.stderr)
	}
}

// Several processes append at once: every line is there, whole, and each writer's in its order.
func TestWritersAtOnce(t *testing.T) {
	const writers = 6
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b := newBox(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	var running []*exec.Cmd
	outputs := make([]strings.Builder, writers)
	for i := range writers {
		cmd := exec.CommandContext(ctx, self)
		cmd.Env = append(os.Environ(), writer+"=w"+strconv.Itoa(i), "XDG_STATE_HOME="+b.dir)
		cmd.Stdout, cmd.Stderr = &outputs[i], &outputs[i]
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		running = append(running, cmd)
	}
	for i, cmd := range running {
		if err := cmd.Wait(); err != nil || outputs[i].Len() > 0 {
			t.Errorf("writer %d: %v, %q", i, err, &outputs[i])
		}
	}
	text, err := os.ReadFile(b.path("events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	next := map[string]int{}
	for line := range strings.Lines(string(text)) {
		var ev struct{ Kind, Text string }
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("a mixed line: %v: %.80q", err, line)
		}
		if want := longText(next[ev.Kind]); ev.Text != want {
			t.Fatalf("%s wrote %.10q, want %.10q", ev.Kind, ev.Text, want)
		}
		next[ev.Kind]++
	}
	if len(next) != writers {
		t.Errorf("%d writers are in the log, want %d", len(next), writers)
	}
	for name, n := range next {
		if n != perWriter {
			t.Errorf("%s has %d lines, want %d", name, n, perWriter)
		}
	}
}
