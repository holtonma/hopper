package panes

import (
	"os"
	"strings"
	"testing"
	"time"
)

// rexAnswers is a fake rex that prints $HOME/answer, or fails with $HOME/fail's words, and logs its arguments.
const rexAnswers = `#!/bin/sh
echo "$*" >>"$HOME/rex.log"
[ ! -e "$HOME/fail" ] || { cat "$HOME/fail" >&2; exit 1; }
cat "$HOME/answer" 2>/dev/null`

func TestSessionsAndBlocks(t *testing.T) {
	b := newBox(t)
	b.write("bin/rex", rexAnswers)
	ctx := t.Context()
	b.write("answer", `{"sessions":[{"session_id":"session:a","label":"lane-app-1"}]}`)
	if got, err := Sessions(ctx, fakeLimit); err != nil || len(got) != 1 || got[0] != (Session{"session:a", "lane-app-1"}) {
		t.Errorf("sessions: %v, %v", got, err)
	}
	b.write("answer", `{}`)
	if _, err := Sessions(ctx, fakeLimit); err == nil {
		t.Error("no list is an error")
	}
	b.write("answer", `{"blocks":[{"block_id":"block:a"},{"block_id":"block:b"}]}`)
	if got, err := Blocks(ctx, fakeLimit, "session:a"); err != nil || strings.Join(got, " ") != "block:a block:b" {
		t.Errorf("blocks: %v, %v", got, err)
	}
	b.write("answer", `{}`)
	if _, err := Blocks(ctx, fakeLimit, "session:a"); err == nil {
		t.Error("no list is an error")
	}
	b.write("answer", `not json`)
	if _, err := Blocks(ctx, fakeLimit, "session:a"); err == nil || !strings.Contains(err.Error(), "isn't its JSON") {
		t.Errorf("not JSON: %v", err)
	}
	b.write("fail", "Error:   session\n  not found\n")
	if _, err := Sessions(ctx, fakeLimit); err == nil || !strings.HasSuffix(err.Error(), ": Error: session not found") {
		t.Errorf("rex's words: %v", err)
	}
	b.write("fail", "")
	if _, err := Sessions(ctx, fakeLimit); err == nil || strings.Contains(err.Error(), "not found") {
		t.Errorf("without words: %v", err)
	}
	if err := Kill(ctx, fakeLimit, "session:a"); err == nil {
		t.Error("a kill that fails is an error")
	}
	b.remove("fail")
	if err := Kill(ctx, fakeLimit, "session:a"); err != nil {
		t.Error(err)
	}
	if err := Send(ctx, fakeLimit, "block:a", "hi"); err != nil {
		t.Error(err)
	}
	want := "ls --json\nls --json\nblock ls -s session:a --short=false --json\nblock ls -s session:a --short=false --json\n" +
		"block ls -s session:a --short=false --json\nls --json\nls --json\nkill session:a\nkill session:a\n" +
		"send -s block:a -b block:a hi\nsend-key -s block:a -b block:a enter\n"
	if got := b.read("rex.log"); got != want {
		t.Errorf("rex got\n%s, want\n%s", got, want)
	}
	b.write("fail", "no")
	if err := Send(ctx, fakeLimit, "block:a", "hi"); err == nil {
		t.Error("a send that fails is an error")
	}
	if oneLine(strings.Repeat("x", 300)) != strings.Repeat("x", 199)+"…" {
		t.Error("a long text is cut")
	}
}

func TestWhatRunsInABlock(t *testing.T) {
	b := newBox(t)
	b.write("bin/rex", rexAnswers)
	ctx := t.Context()
	b.write("answer", `{"child":{"pid":1,"name":"zsh","argv0":"-zsh"},"foreground":{"pid":2,"name":"2.1.332"}}`)
	p, err := Process(ctx, fakeLimit, "block:a")
	if err != nil || p.Child.PID != 1 || p.Foreground.Name != "2.1.332" {
		t.Fatalf("process: %+v, %v", p, err)
	}
	if p.AtPrompt(nil) || p.Claude(nil) != p.Foreground {
		t.Error("Claude in the foreground")
	}
	b.write("answer", `{"records":[{"program":"vim","owner":{"pid":3}},{"program":"claude","owner":{"pid":2},"chosen":true,"trusted":true,`+
		`"command":["claude","--model=opus","--resume","x"],"env":["REX_PAIR=1","A=b=c"]}]}`)
	r, err := ResumeRecord(ctx, fakeLimit, "block:a")
	if err != nil || r == nil || r.Owner.PID != 2 || r.Flag("--model") != "opus" || r.Flag("--resume") != "x" || r.Flag("--effort") != "" {
		t.Fatalf("resume record: %+v, %v", r, err)
	}
	if v, ok := Value(r.Env, "A"); !ok || v != "b=c" {
		t.Errorf("A is %q", v)
	}
	if _, ok := Value(r.Env, "REX"); ok {
		t.Error("REX isn't set")
	}
	var none *Resume
	if none.Flag("--model") != "" {
		t.Error("no record has no flag")
	}
	b.write("answer", `{"records":[{"program":"claude"}]}`)
	if r, err := ResumeRecord(ctx, fakeLimit, "block:a"); err != nil || r != nil {
		t.Errorf("none chosen: %v, %v", r, err)
	}
	b.write("fail", "x")
	if _, err := ResumeRecord(ctx, fakeLimit, "block:a"); err == nil {
		t.Error("a failure is an error")
	}
	shell := &Proc{PID: 1, Name: "zsh"}
	claude := &Resume{Program: "claude"}
	claude.Owner.PID = 1
	for _, tt := range []struct {
		p      Processes
		record *Resume
		prompt bool
		claude bool
	}{
		{Processes{Child: shell, Foreground: shell}, nil, true, false},
		{Processes{Child: shell}, nil, true, false},
		{Processes{Child: shell, Foreground: shell}, claude, false, false},
		{Processes{Child: shell, Foreground: &Proc{PID: 4, Name: "vim"}}, nil, false, false},
		{Processes{Child: &Proc{PID: 5, Name: "claude"}, Foreground: &Proc{PID: 5, Name: "claude"}}, nil, false, true},
		{Processes{Child: &Proc{PID: 5, Name: "node", Path: "/x/claude"}}, nil, false, true},
		{Processes{Child: &Proc{PID: 6, Name: "bwrap"}}, &Resume{Program: "claude"}, false, false},
		{Processes{}, nil, false, false},
	} {
		if got := tt.p.AtPrompt(tt.record); got != tt.prompt {
			t.Errorf("AtPrompt(%+v) = %t", tt.p, got)
		}
		if got := tt.p.Claude(tt.record) != nil; got != tt.claude {
			t.Errorf("Claude(%+v) = %t", tt.p, got)
		}
	}
	for _, p := range []Proc{{Name: "bash"}, {Argv0: "-zsh"}, {Path: "/bin/fish"}, {Name: "x", Argv0: "/usr/bin/dash"}} {
		if !IsShell(&p) {
			t.Errorf("%+v is a shell", p)
		}
	}
	if IsClaude(&Proc{Name: "vim"}, &Resume{Program: "claude"}) {
		t.Error("a pid of 0 matches no record")
	}
	if IsShell(nil) || IsShell(&Proc{Name: "claude"}) {
		t.Error("not shells")
	}
}

func TestHookState(t *testing.T) {
	b := newBox(t)
	b.write("bin/rex", rexAnswers)
	ctx := t.Context()
	for answer, want := range map[string]string{
		`{"harnesses":[{"id":"codex","items":[{"kind":"hook","state":"current"}]},{"id":"claude","items":[{"kind":"skill","state":"current"},{"kind":"hook","state":"outdated"}]}]}`: "outdated",
		`{"harnesses":[]}`: "missing",
		`{"harnesses":[{"id":"claude","items":[{"kind":"skill","state":"current"}]}]}`: "missing",
	} {
		b.write("answer", answer)
		if got, err := HookState(ctx, fakeLimit); err != nil || got != want {
			t.Errorf("%s: %q, %v", answer, got, err)
		}
	}
	b.write("fail", "unknown command")
	if _, err := HookState(ctx, fakeLimit); err == nil {
		t.Error("a failure is an error")
	}
}

func (b *box) remove(name string) {
	b.t.Helper()
	if err := os.Remove(name); err != nil {
		b.t.Fatal(err)
	}
}

func TestRexServer(t *testing.T) {
	b := newBox(t)
	b.write("bin/rex", rexAnswers)
	ctx := t.Context()
	b.write("answer", `{"pid":12,"started_at":"2026-12-29T16:05:41.882379177Z","session_count":3}`)
	s, err := RexServer(ctx, fakeLimit)
	if err != nil || s.PID != 12 || !s.Started.Equal(time.Date(2026, 12, 29, 16, 5, 41, 882379177, time.UTC)) {
		t.Errorf("got %+v, %v", s, err)
	}
	b.write("answer", `{"pid":12,"started_at":"soon"}`)
	if s, err := RexServer(ctx, fakeLimit); err != nil || s.PID != 12 || !s.Started.IsZero() {
		t.Errorf("an odd start: %+v, %v", s, err)
	}
	b.write("answer", `{"pid":0}`)
	if _, err := RexServer(ctx, fakeLimit); err == nil {
		t.Error("no pid is an error")
	}
	b.write("fail", "Error: no server\n")
	if _, err := RexServer(ctx, fakeLimit); err == nil || !strings.Contains(err.Error(), "no server") {
		t.Errorf("no server: %v", err)
	}
	if log := b.read("rex.log"); !strings.HasPrefix(log, "server status --json --autostart=false\n") {
		t.Errorf("rex ran as %q", log)
	}
}

// fakeLimit is how long a test lets the fake rex (a shell script) take. It is the test's, not the product's:
// each caller passes its own limit. A busy machine, as GitHub's Mac runners are, can take over a second just
// to start a shell, so a second was too little (#377).
const fakeLimit = time.Minute
