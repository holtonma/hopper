package up

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/restart"
	"github.com/holtonma/hopper/cli/internal/run"
)

// The fakes read what Rex has from files in $HOME/rex, named by a block or session with : as _, and log what
// they are trustScreen in $HOME/rex.log and $HOME/rex-pair.log. Nothing reaches the real rex, rex-pair, gh or Claude.
var fakes = map[string]string{
	"rex": `f() { printf '%s' "$1" | tr ':' '_'; }
d="$HOME/rex"
case "$1 $2" in
  "ls --json") cat "$d/sessions.json" ;;
  "block ls") cat "$d/blocks-$(f "$4").json" 2>/dev/null || { echo "Error: session not found" >&2; exit 3; } ;;
  "block call")
    b="$(f "$4")"
    case "$7" in
      process) cat "$d/process-$b.json" 2>/dev/null || { echo "Error: block target \"$4\" not found" >&2; exit 3; } ;;
      program_resume_records) cat "$d/resume-$b.json" 2>/dev/null || echo '{"records":[]}' ;;
      program_status) cat "$d/status-$b.json" 2>/dev/null || echo '{"records":[]}' ;;
    esac ;;
  "server status") echo "server status $3 $4" >>"$HOME/rex.log"
    n="$(cat "$d/server-down" 2>/dev/null || echo 0)"
    if [ "$n" -gt 0 ]; then echo $((n - 1)) >"$d/server-down"; echo "Error: no server" >&2; exit 1; fi
    cat "$d/server.json" ;;
  "skill status") [ -e "$d/skill-fails" ] && { echo "Error: unknown command" >&2; exit 1; }
    cat "$d/skill.json" ;;
  capture*) b="$(f "$3")"
    if [ -d "$d/screens-$b" ] && [ -n "$(ls "$d/screens-$b")" ]; then
      first="$(ls "$d/screens-$b" | head -n 1)"; cat "$d/screens-$b/$first"; mv "$d/screens-$b/$first" "$d/screen-$b"
    else cat "$d/screen-$b" 2>/dev/null || exit 3; fi ;;
  kill*) echo "kill $2" >>"$HOME/rex.log"; [ -e "$d/kill-fails" ] && { echo "Error: no" >&2; exit 1; }
    [ ! -e "$d/after-kill.json" ] || cp "$d/after-kill.json" "$d/sessions.json" ;;
  send*) [ -e "$d/send-fails" ] && { echo "Error: gone" >&2; exit 1; }
    echo "$1 $3 $6" >>"$HOME/rex.log" ;;
  *) echo "$*" >>"$HOME/rex.log" ;;
esac`,
	"loginctl":  `echo "$*" >>"$HOME/loginctl.log"; [ ! -e "$HOME/loginctl-fails" ] || exit 1; cat "$HOME/linger"`,
	"launchctl": `echo "$*" >>"$HOME/launchctl.log"`,
	"rex-pair": `{ pwd; for a in "$@"; do echo "[$a]"; done; echo "REX_PAIR=${REX_PAIR-unset} REX_BLOCK=${REX_BLOCK-unset} REX_PAIR_FOO=${REX_PAIR_FOO-unset} AGY=${REX_PAIR_AGY_MODEL-unset}"; echo; } >>"$HOME/rex-pair.log"
[ -e "$HOME/rex-pair-fails" ] && { echo "rex-pair: rex new failed. Is the Rex app running?" >&2; exit 1; }
[ ! -d "$HOME/after-open" ] || cp "$HOME"/after-open/* "$HOME/rex/"`,
	"gh": `if [ "$1" = auth ]; then echo "$*" >>"$HOME/gh.log"; cat "$HOME/gh-auth" 2>/dev/null; exit "$(cat "$HOME/gh-auth-exit" 2>/dev/null || echo 0)"; fi
n="$(cat "$HOME/gh-fails" 2>/dev/null || echo 0)"
if [ "$n" -gt 0 ]; then echo $((n - 1)) >"$HOME/gh-fails"; cat "$HOME/gh-says" >&2; exit 1; fi
echo octocat`,
}

const (
	sid         = "session:old"
	cb          = "block:c" // Claude's block
	rb          = "block:r" // the review pane
	nsid        = "session:new"
	ncb         = "block:nc"
	nrb         = "block:nr"
	idle        = "⏺ Done.\n\n────────\n❯ \x1b[2mTry \"edit\"\x1b[0m\n────────\n  footer\n"
	busy        = "✻ Working… (esc to interrupt)\n\n────────\n❯ \n────────\n  esc to interrupt\n"
	trustScreen = "Do you trust the files in this folder?\n\n❯ 1. Yes, proceed\n  2. No, exit\n"
)

type box struct {
	t              *testing.T
	home, app      string
	now            time.Time
	slept          int
	stdout, stderr strings.Builder
	cancelAfter    int // the sleep that ends the context, or 0
}

func newBox(t *testing.T) *box {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(home)
	b := &box{t: t, home: home, app: home + "/git/app", now: time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)}
	for name, script := range fakes {
		b.write("bin/"+name, "#!/bin/sh\n"+script+"\n")
	}
	for name, value := range map[string]string{
		"HOME": home, "PATH": home + "/bin:/usr/bin:/bin", "XDG_STATE_HOME": home + "/state", "HOPPER_GH": home + "/bin/gh",
		"REX_PAIR": "1", "REX_BLOCK": "block:caller", "REX_PAIR_FOO": "x", "HOPPER_RETRY_SECONDS": "0",
	} {
		t.Setenv(name, value)
	}
	if err := os.MkdirAll(b.app, 0o777); err != nil {
		t.Fatal(err)
	}
	b.write("rex/server.json", `{"pid":7,"started_at":"2026-12-29T09:00:00Z"}`)
	b.write("rex/skill.json", `{"harnesses":[{"id":"claude","items":[{"kind":"skill","state":"current"},{"kind":"hook","state":"current"}]}]}`)
	b.sessions(sid, "conductor-app")
	b.blocks(sid, cb, rb)
	b.shell(rb, 30)
	before := environOf
	t.Cleanup(func() { environOf = before })
	environOf = func(pid int) ([]string, bool) {
		if pid == 30 {
			return []string{"REX_PAIR_REPO=" + b.app, "REX_PAIR_LANE=2", "REX_PAIR_LANE_REPO=o/app"}, true
		}
		return nil, true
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

func under(id string) string { return strings.ReplaceAll(id, ":", "_") }

func (b *box) sessions(pairs ...string) { b.write("rex/sessions.json", sessionsJSON(pairs...)) }

func sessionsJSON(pairs ...string) string {
	var all []string
	for i := 0; i+1 < len(pairs); i += 2 {
		all = append(all, `{"session_id":"`+pairs[i]+`","label":"`+pairs[i+1]+`"}`)
	}
	return `{"sessions":[` + strings.Join(all, ",") + `]}`
}

func blocksJSON(ids ...string) string {
	var all []string
	for _, id := range ids {
		all = append(all, `{"block_id":"`+id+`"}`)
	}
	return `{"blocks":[` + strings.Join(all, ",") + `]}`
}

func (b *box) blocks(session string, ids ...string) {
	b.write("rex/blocks-"+under(session)+".json", blocksJSON(ids...))
}

func procJSON(name string, pid int) string {
	return `{"pid":` + strconv.Itoa(pid) + `,"user_id":1,"name":"` + name + `"}`
}

func (b *box) process(block, child string, childPID int, fg string, fgPID int) {
	b.write("rex/process-"+under(block)+".json", `{"last_exit":null,"child":`+procJSON(child, childPID)+`,"foreground":`+procJSON(fg, fgPID)+`}`)
}

func (b *box) shell(block string, pid int) { b.process(block, "zsh", pid, "zsh", pid) }

func (b *box) resume(block string, pid int, env ...string) {
	list, _ := json.Marshal(env)
	b.write("rex/resume-"+under(block)+".json", `{"records":[{"owner":{"pid":`+strconv.Itoa(pid)+`,"name":"2.1.332"},"program":"claude",`+
		`"reported_at":"2026-12-29T14:00:00Z","chosen":true,"trusted":true,"rule":"claude",`+
		`"command":["claude","--resume","conv-1","--model","opus"],"env":`+string(list)+`}]}`)
}

func (b *box) screen(block, text string) { b.write("rex/screen-"+under(block), text) }

// record writes a record as a conductor or lane would.
func (b *box) record(r restart.Record) *restart.Record {
	b.t.Helper()
	if err := restart.Save(b.env(), &r); err != nil {
		b.t.Fatal(err)
	}
	return &r
}

func pid(n int) *int        { return &n }
func text(s string) *string { return &s }

func (b *box) conductor() restart.Record {
	return restart.Record{
		Role: "conductor", Repo: "o/app", Dir: b.app, Session: sid, Name: "conductor-app", Block: cb, Pane: rb,
		Reviewer: text("agy"), ReviewerEnv: map[string]string{"REX_PAIR_AGY_MODEL": "gemini"}, Effort: text("high"),
		Conversation: "conv-1", PID: pid(5), Recorded: "2026-12-29T10:00:00Z",
	}
}

func (b *box) lane() restart.Record {
	r := b.conductor()
	r.Role, r.Name, r.Lane, r.Greenlight, r.Reviewer, r.Effort, r.Model = "lane", "lane-app-2", pid(2), true, nil, nil, text("opus")
	r.Fallback, r.Item = text("codex"), text("o/app#12")
	return r
}

func (b *box) env() run.Env {
	b.stdout.Reset()
	b.stderr.Reset()
	return run.Env{Getenv: os.Getenv, Stdout: &b.stdout, Stderr: &b.stderr, Clock: clock.Clock{
		Now: func() time.Time { return b.now },
		Sleep: func(ctx context.Context, d time.Duration) error {
			b.slept++
			b.now = b.now.Add(d)
			if b.cancelAfter > 0 && b.slept >= b.cancelAfter {
				return context.Canceled
			}
			return ctx.Err()
		},
	}}
}

// up runs hopper up and checks its exit code; it returns what it printed.
func (b *box) up(code int, args ...string) string {
	b.t.Helper()
	env := b.env()
	if got := Run(b.t.Context(), args, env); got != code {
		b.t.Fatalf("hopper up %v exits %d, want %d\nstdout:\n%s\nstderr:\n%s", args, got, code, &b.stdout, &b.stderr)
	}
	return b.stdout.String()
}

func (b *box) has(out string, parts ...string) {
	b.t.Helper()
	for _, part := range parts {
		if !strings.Contains(out, part) {
			b.t.Errorf("no %q in\n%s", part, out)
		}
	}
}

func (b *box) hasNot(out string, parts ...string) {
	b.t.Helper()
	for _, part := range parts {
		if strings.Contains(out, part) {
			b.t.Errorf("%q in\n%s", part, out)
		}
	}
}

// opens makes rex-pair's open give a new session, whose Claude has pid 900.
func (b *box) opens(label string) {
	b.write("after-open/sessions.json", sessionsJSON(nsid, label))
	b.write("after-open/blocks-"+under(nsid)+".json", blocksJSON(nrb, ncb))
	b.write("after-open/process-"+under(ncb)+".json", `{"child":`+procJSON("claude", 900)+`,"foreground":`+procJSON("claude", 900)+`}`)
	b.write("after-open/process-"+under(nrb)+".json", `{"child":`+procJSON("zsh", 901)+`,"foreground":`+procJSON("zsh", 901)+`}`)
	b.write("after-open/screen-"+under(ncb), idle)
	b.write("rex/after-kill.json", sessionsJSON())
}

func (b *box) saved(session string) *restart.Record {
	b.t.Helper()
	all, _, err := restart.All(b.env())
	if err != nil {
		b.t.Fatal(err)
	}
	for _, r := range all {
		if r.Session == session {
			return r
		}
	}
	return nil
}

func TestUsageAndNeeds(t *testing.T) {
	b := newBox(t)
	b.up(run.Usage, "--now")
	b.up(run.Nothing)
	b.has(b.stderr.String(), "nothing recorded: conductors record themselves with hopper wake register")
	t.Setenv("HOPPER_GH", "")
	t.Setenv("PATH", b.home+"/bin")
	b.remove("bin/gh")
	b.record(b.conductor())
	b.up(run.Error)
	b.has(b.stderr.String(), "gh isn't on PATH")
	t.Setenv("PATH", b.home+"/none")
	b.up(run.Error)
	b.has(b.stderr.String(), "rex isn't on PATH")
}

func TestAnEmptyPaneIsOpenedAgain(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.shell(cb, 10)
	b.opens("conductor-app")
	out := b.up(run.OK)
	b.has(out, "back: conductor-app (conductor o/app): Claude didn't come back; opened it again in its conversation, and told it")
	if got := b.read("rex.log"); got != "kill "+sid+"\n" {
		t.Errorf("rex was trustScreen to change\n%s", got)
	}
	want := b.app + "\n[open]\n[" + b.app + "]\n[--name]\n[conductor-app]\n[--reviewer]\n[agy]\n[--]\n[--effort]\n[high]\n[--resume]\n[conv-1]\n" +
		"[hopper up: this machine restarted and this session was resumed; nothing that ran before it is running now. " +
		"Check where things stand first (hopper train status o/app), then go on with /hopper:conductor o/app.]\n" +
		"REX_PAIR=unset REX_BLOCK=unset REX_PAIR_FOO=unset AGY=gemini\n\n"
	if got := b.read("rex-pair.log"); got != want {
		t.Errorf("rex-pair got\n%s\nwant\n%s", got, want)
	}
	if b.saved(sid) != nil {
		t.Error("the old record must go")
	}
	r := b.saved(nsid)
	if r == nil || r.Block != ncb || r.Pane != nrb || r.PID == nil || *r.PID != 900 || r.Pending || r.Recorded != "2026-12-29T15:00:00Z" {
		t.Fatalf("the new record is %+v", r)
	}
	// Twice: the second run starts nothing.
	out = b.up(run.OK)
	b.has(out, "running: conductor-app (conductor o/app): Claude runs in it, as before")
	if got := b.read("rex-pair.log"); got != want {
		t.Errorf("a second run opened again:\n%s", got)
	}
}

func TestDryRun(t *testing.T) {
	b := newBox(t)
	r := b.conductor()
	r.Greenlight, r.Fallback, r.Max, r.Reviewer, r.Effort, r.Model = true, text("codex,claude"), text("1"), nil, nil, text("opus")
	b.record(r)
	before := b.read("state/hopper/restart/session_old.json")
	b.shell(cb, 10)
	b.write("gh-fails", "1")
	b.write("gh-says", "HTTP 401: Bad credentials")
	out := b.up(run.OK, "--dry-run")
	b.has(out, "would: conductor-app (conductor o/app): Claude didn't come back, so: rex-pair open "+b.app+
		" --name conductor-app --greenlight --fallback codex,claude --max 1 -- --model opus --resume conv-1 'hopper up: this machine",
		"GitHub refuses hopper's login")
	if b.read("rex.log") != "" || b.read("rex-pair.log") != "" || b.slept != 0 {
		t.Errorf("a dry run changed something: %s %s, slept %d", b.read("rex.log"), b.read("rex-pair.log"), b.slept)
	}
	if b.read("state/hopper/restart/session_old.json") != before {
		t.Error("a dry run changed the record")
	}
	if _, err := os.Stat(b.home + "/state/hopper/up.lock"); err == nil {
		t.Error("a dry run takes no lock")
	}
}

func TestALaneWithAnItem(t *testing.T) {
	b := newBox(t)
	b.sessions(sid, "lane-app-2")
	b.record(b.lane())
	b.write("state/hopper/lanes/o/app/12.json", `{"lane":"lane-2","ref":"o/app#12","claimed_at":"2026-12-29T09:00:00Z","block":"block:c"}`)
	b.shell(cb, 10)
	b.opens("lane-app-2")
	// Claude starts the lane prompt's turn, which stops, and is idle after it.
	for i, screen := range []string{"starting\n", "starting\n", busy, busy, idle} {
		b.write("rex/screens-"+under(ncb)+"/"+strconv.Itoa(i), screen)
	}
	out := b.up(run.OK)
	b.has(out, "back: lane-app-2 (lane o/app#12): Claude didn't come back; opened it again in its conversation, and told it that the machine restarted")
	b.has(b.read("rex-pair.log"), "[open]\n["+b.app+"]\n[--greenlight]\n[--lane]\n[2]\n[--]\n[--model]\n[opus]\n[--resume]\n[conv-1]\nREX_PAIR=unset")
	b.has(b.read("rex.log"), "send block:nc hopper up: this machine restarted and this lane was resumed",
		"(git status, hopper brief o/app#12, rex-pair status), then go on with o/app#12 from where you were.")
}

func TestALaneThatNeverStops(t *testing.T) {
	b := newBox(t)
	b.sessions(sid, "lane-app-2")
	b.record(b.lane())
	b.write("state/hopper/lanes/o/app/12.json", `{"lane":"lane-2","ref":"o/app#12","claimed_at":"2026-12-29T09:00:00Z"}`)
	b.shell(cb, 10)
	b.opens("lane-app-2")
	b.write("after-open/screen-"+under(ncb), busy)
	out := b.up(run.OK)
	b.has(out, "opened it again, but it wasn't told about the restart; tell it yourself: hopper up:")
	b.hasNot(b.read("rex.log"), "send ")
}

func TestALaneBetweenItems(t *testing.T) {
	b := newBox(t)
	b.sessions(sid, "lane-app-2")
	r := b.lane()
	r.Model, r.Item = nil, nil
	b.record(r)
	b.shell(cb, 10)
	b.opens("lane-app-2")
	out := b.up(run.OK)
	b.has(out, "back: lane-app-2 (lane o/app): Claude didn't come back; opened it again, fresh: it had no item in progress")
	b.has(b.read("rex-pair.log"), "[open]\n["+b.app+"]\n[--greenlight]\n[--lane]\n[2]\nREX_PAIR=unset")
}

func resumed(b *box) {
	b.process(cb, "zsh", 10, "2.1.332", 20)
	b.resume(cb, 20, "REX_PAIR=1", "REX_PAIR_SESSION="+sid, "REX_PAIR_PANE="+rb)
	b.screen(cb, idle)
}

func TestRexResumedIt(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	resumed(b)
	out := b.up(run.OK)
	b.has(out, "came back: conductor-app (conductor o/app): Rex resumed it with its settings, and it was told that the machine restarted")
	b.has(b.read("rex.log"), "send block:c hopper up: this machine restarted", "send-key block:c")
	if r := b.saved(sid); r.PID == nil || *r.PID != 20 {
		t.Errorf("the record must have the new pid: %+v", r)
	}
	if b.read("rex-pair.log") != "" {
		t.Error("nothing is opened")
	}
	out = b.up(run.OK)
	b.has(out, "running: conductor-app")
	if strings.Count(b.read("rex.log"), "send ") != 1 {
		t.Errorf("told twice:\n%s", b.read("rex.log"))
	}
}

func TestRexResumedItBusy(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	resumed(b)
	b.screen(cb, busy)
	out := b.up(run.OK)
	b.has(out, "came back: conductor-app (conductor o/app): Rex resumed it, but Claude stayed busy, so it wasn't told; tell it yourself")
	if r := b.saved(sid); *r.PID != 5 {
		t.Error("a session that wasn't told keeps its old pid, so the next run tries again")
	}
}

func TestRexResumedItWithoutItsSettings(t *testing.T) {
	for _, tt := range []struct {
		name, missing string
		change        func(b *box)
	}{
		{"claude", "Claude's REX_PAIR_SESSION", func(b *box) { b.resume(cb, 20, "REX_PAIR=1") }},
		{"no record", "Claude's rex-pair settings (Rex has no record of them)", func(b *box) { b.write("rex/resume-block_c.json", `{"records":[]}`) }},
		{"greenlight", "Claude's REX_PAIR_GREENLIGHT", func(b *box) {
			r := b.conductor()
			r.Greenlight = true
			b.record(r)
		}},
		{"review pane", "the review pane's REX_PAIR_REPO", func(b *box) { b.shell(rb, 31) }},
		{"elsewhere", "the review pane's settings (they can't be read on this machine", func(b *box) {
			environOf = func(int) ([]string, bool) { return nil, false }
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := newBox(t)
			b.record(b.conductor())
			resumed(b)
			tt.change(b)
			b.opens("conductor-app")
			out := b.up(run.OK)
			b.has(out, "back: conductor-app (conductor o/app): Rex resumed it without "+tt.missing)
			b.has(b.read("rex.log"), "kill "+sid)
		})
	}
	// Busy: left alone.
	b := newBox(t)
	b.record(b.conductor())
	resumed(b)
	b.resume(cb, 20)
	b.screen(cb, busy)
	out := b.up(run.OK)
	b.has(out, "left alone: conductor-app (conductor o/app): Rex resumed it without Claude's REX_PAIR, and Claude is busy, so hopper left it")
	// Its review pane runs something.
	b.screen(cb, idle)
	b.process(rb, "zsh", 30, "vim", 33)
	out = b.up(run.OK)
	b.has(out, "but vim runs in its review pane")
	// A dry run says what it would do.
	out = b.up(run.OK, "--dry-run")
	b.has(out, "would: conductor-app (conductor o/app): Rex resumed it without Claude's REX_PAIR, so once Claude is idle: rex-pair open "+b.app+" --name conductor-app --reviewer agy -- --effort high --resume conv-1")
	if b.read("rex.log") != "" {
		t.Errorf("rex was trustScreen to change: %s", b.read("rex.log"))
	}
}

func TestAQuestionIsNeverAnswered(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	resumed(b)
	b.screen(cb, trustScreen)
	out := b.up(run.OK)
	b.has(out, "waiting: conductor-app (conductor o/app): Rex resumed Claude, and a trust or permission question is on its screen")
	if b.read("rex.log") != "" {
		t.Errorf("something was typed: %s", b.read("rex.log"))
	}
	// One after opening again.
	b = newBox(t)
	b.record(b.conductor())
	b.shell(cb, 10)
	b.opens("conductor-app")
	b.write("after-open/screen-"+under(ncb), trustScreen)
	out = b.up(run.OK)
	b.has(out, "waiting: conductor-app (conductor o/app): Claude didn't come back; opened it again, and a trust or permission question is on its screen")
}

func TestIsQuestion(t *testing.T) {
	for screen, want := range map[string]bool{
		trustScreen:                          true,
		idle:                                 false,
		"Do you want to proceed?\n\n" + idle: false, // in the conversation, above an empty box
		"Do you want to proceed?\n  Yes\n":   false, // no menu
		"\x1b[1mDo you want to make this edit?\x1b[0m\r\n│ ❯ 1. Yes\n": true,
	} {
		if got := isQuestion(screen); got != want {
			t.Errorf("isQuestion(%q) = %t", screen, got)
		}
	}
}

func TestWhatIsLeftAlone(t *testing.T) {
	for _, tt := range []struct {
		name, want string
		change     func(b *box)
	}{
		{"label", "that session is named other now", func(b *box) { b.sessions(sid, "other") }},
		{"blocks", "rex couldn't list its panes", func(b *box) { b.remove("rex/blocks-session_old.json") }},
		{"block", "its Claude pane block:c isn't in that session any more", func(b *box) { b.blocks(sid, rb) }},
		{"unreadable", "rex couldn't tell what runs in its Claude pane", func(b *box) { b.remove("rex/process-block_c.json") }},
		{"program", "vim runs in its Claude pane", func(b *box) { b.process(cb, "zsh", 10, "vim", 11) }},
		{"bash command", "bash runs in its Claude pane", func(b *box) { b.process(cb, "zsh", 10, "bash", 11) }},
		{"review", "Claude didn't come back, but vim runs in its review pane", func(b *box) {
			b.shell(cb, 10)
			b.process(rb, "zsh", 30, "vim", 33)
		}},
		{"other pane", "Claude didn't come back, but rex couldn't tell what runs in its pane block:x", func(b *box) {
			b.shell(cb, 10)
			b.blocks(sid, cb, rb, "block:x")
		}},
		{"folder", "Claude didn't come back, but its folder " + "/gone is gone", func(b *box) {
			r := b.conductor()
			r.Dir = "/gone"
			b.record(r)
			b.shell(cb, 10)
		}},
		{"no pid", "Claude runs in it, and hopper can't tell whether it started again", func(b *box) {
			r := b.conductor()
			r.PID = nil
			b.record(r)
			resumed(b)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := newBox(t)
			b.record(b.conductor())
			b.process(cb, "claude", 5, "claude", 5) // as rex-pair started it: Claude is the block's own program
			tt.change(b)
			out := b.up(run.OK)
			b.has(out, "left alone: conductor-app (conductor o/app): "+tt.want)
			if b.read("rex.log") != "" || b.read("rex-pair.log") != "" {
				t.Errorf("something was changed: %s %s", b.read("rex.log"), b.read("rex-pair.log"))
			}
		})
	}
}

func (b *box) remove(name string) {
	b.t.Helper()
	if err := os.RemoveAll(name); err != nil {
		b.t.Fatal(err)
	}
}

func TestALiveSessionIsRunning(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.process(cb, "claude", 5, "claude", 5)
	out := b.up(run.OK)
	b.has(out, "running: conductor-app (conductor o/app): Claude runs in it, as before")
	// Running a Bash command, Claude is the child and a shell is in the foreground: still the same Claude.
	b.process(cb, "2.1.332", 5, "bash", 40)
	out = b.up(run.OK)
	b.has(out, "running: conductor-app (conductor o/app): Claude runs in it, as before")
	if b.read("rex.log") != "" {
		t.Errorf("a live session was changed: %s", b.read("rex.log"))
	}
}

func TestClosedAndPending(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.sessions()
	out := b.up(run.OK)
	b.has(out, "closed: conductor-app (conductor o/app): Rex no longer has its session, so it stays closed")
	if b.saved(sid) != nil {
		t.Error("a closed session's record goes")
	}
	// A reopen that failed after its kill is tried again, without a kill.
	r := b.conductor()
	r.Pending = true
	b.record(r)
	b.opens("conductor-app")
	out = b.up(run.OK)
	b.has(out, "back: conductor-app (conductor o/app): hopper ended its session, and opening it again didn't finish; opened it again")
	if b.read("rex.log") != "" {
		t.Errorf("nothing to end: %s", b.read("rex.log"))
	}
}

func TestOpeningFails(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.shell(cb, 10)
	b.write("rex/after-kill.json", sessionsJSON())
	b.write("rex-pair-fails", "")
	out := b.up(run.Error)
	b.has(out, "failed: conductor-app (conductor o/app): Claude didn't come back, and rex-pair open failed: rex-pair: rex new failed. Is the Rex app running? (hopper up tries again next time)")
	if r := b.saved(sid); r == nil || !r.Pending {
		t.Fatalf("the record must stay, pending: %+v", r)
	}
	b.remove("rex-pair-fails")
	b.opens("conductor-app")
	out = b.up(run.OK)
	b.has(out, "back: conductor-app")
	if strings.Count(b.read("rex.log"), "kill") != 1 {
		t.Errorf("ended twice: %s", b.read("rex.log"))
	}
	// rex can't end the session.
	b = newBox(t)
	b.record(b.conductor())
	b.shell(cb, 10)
	b.write("rex/kill-fails", "")
	out = b.up(run.Error)
	b.has(out, "failed: conductor-app (conductor o/app): Claude didn't come back, but rex couldn't end its session")
	if r := b.saved(sid); r.Pending {
		t.Error("a session that is still there isn't pending")
	}
	// Opened, but Rex doesn't list it.
	b = newBox(t)
	b.record(b.conductor())
	b.shell(cb, 10)
	b.write("rex/after-kill.json", sessionsJSON())
	out = b.up(run.OK)
	b.has(out, "rex-pair opened it again, but rex doesn't list a session conductor-app: look in Rex")
	// Opened, but Claude doesn't start.
	b = newBox(t)
	b.record(b.conductor())
	b.shell(cb, 10)
	b.opens("conductor-app")
	b.write("after-open/process-"+under(ncb)+".json", `{"child":`+procJSON("zsh", 900)+`,"foreground":`+procJSON("zsh", 900)+`}`)
	out = b.up(run.OK)
	b.has(out, "waiting: conductor-app (conductor o/app): Claude didn't come back; rex-pair opened it again, but Claude didn't start in it within 3 minutes")
}

func TestGitHub(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.process(cb, "claude", 5, "claude", 5)
	b.write("gh-fails", "3")
	b.write("gh-says", "HTTP 401: Bad credentials")
	out := b.up(run.OK)
	if strings.Count(out, "GitHub refuses hopper's login") != 1 {
		t.Errorf("said once:\n%s", out)
	}
	b.has(out, "keyring is locked: sign in once on this machine (gh auth status may still say ok); hopper up waits and goes on once it can.\n",
		"GitHub answers again; going on.", "running: conductor-app")
	if b.slept != 3 {
		t.Errorf("slept %d times", b.slept)
	}
	b.write("gh-fails", "3") // a read is tried 3 times
	b.write("gh-says", "error connecting to api.github.com")
	out = b.up(run.OK, "--dry-run")
	b.has(out, "GitHub can't be reached from here: check the network.")
	// Stopped while waiting: the lock goes.
	b.write("gh-fails", "9")
	b.slept, b.cancelAfter = 0, 2
	b.up(run.Error)
	if _, err := os.Stat(b.home + "/state/hopper/up.lock"); err == nil {
		t.Error("the lock must go")
	}
}

func TestHookAndTrainsAndDamage(t *testing.T) {
	b := newBox(t)
	b.write("rex/skill.json", `{"harnesses":[{"id":"claude","items":[{"kind":"hook","state":"missing"}]}]}`)
	b.write("state/hopper/trains/o/app/enabled", "")
	b.write("state/hopper/trains/o/app/runs/20261229-1/state.json", `{"status":"open"}`)
	b.write("state/hopper/restart/x.json", "{")
	out := b.up(run.OK)
	b.has(out, "Rex's hook for Claude Code is missing, so Rex can't resume Claude after a restart; run rex skill setup --agent claude.",
		"o/app has train 20261229-1 open and no conductor hopper recorded; start one: rex-pair open \"$(hopper train worktree o/app)\" --name conductor-app -- \"/hopper:conductor o/app\"",
		"can't read the record "+b.home+"/state/hopper/restart/x.json")
	b.write("rex/skill-fails", "")
	b.record(b.conductor())
	b.shell(cb, 10)
	b.opens("conductor-app")
	out = b.up(run.OK)
	b.has(out, "couldn't ask Rex whether its hook for Claude Code is installed")
	b.hasNot(out, "has train 20261229-1 open and no conductor")
	b.has(b.read("rex-pair.log"), "(hopper train status o/app; train 20261229-1 is open)")
	if strings.Count(b.read("state/hopper/restart/x.json"), "{") != 1 {
		t.Error("a damaged record is left as it is")
	}
}

func TestNothingAndTheLock(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.process(cb, "claude", 5, "claude", 5)
	b.write("state/hopper/up.lock/pid."+strconv.Itoa(os.Getppid()), "")
	b.up(run.Nothing)
	b.has(b.stderr.String(), "another hopper up is running; let it finish.")
	b.remove("state/hopper/up.lock")
	b.remove("rex/sessions.json")
	b.up(run.Error)
	b.has(b.stderr.String(), "rex couldn't list its sessions")
}

func TestOpenArgsAndShown(t *testing.T) {
	r := &restart.Record{Dir: "/a b", Name: "c", Conversation: "x"}
	if got := shown(openArgs(r, "it's", true)); got != "rex-pair open '/a b' --name c -- --resume x 'it'\\''s'" {
		t.Errorf("shown: %s", got)
	}
	names := unset()
	for _, name := range []string{"REX_PAIR", "REX_PAIR_FOO", "HOPPER_HOME", "CLAUDE_PID"} {
		found := false
		for _, n := range names {
			found = found || n == name
		}
		if !found && (name != "REX_PAIR_FOO" || os.Getenv(name) != "") {
			t.Errorf("%s isn't unset", name)
		}
	}
}

func TestOddCases(t *testing.T) {
	// Only a damaged record: nothing to do, and it says so.
	b := newBox(t)
	b.write("state/hopper/restart/x.json", "{")
	b.up(run.Nothing)
	b.has(b.stdout.String(), "can't read the record")
	// A dry run leaves a closed session's record.
	b = newBox(t)
	b.record(b.conductor())
	b.sessions()
	b.has(b.up(run.OK, "--dry-run"), "closed: conductor-app")
	if b.saved(sid) == nil {
		t.Error("a dry run removes nothing")
	}
	// A program without a name.
	b.sessions(sid, "conductor-app")
	b.write("rex/process-block_c.json", `{"child":{"pid":1,"user_id":1,"name":""},"foreground":{"pid":2,"user_id":1,"name":""}}`)
	b.has(b.up(run.OK), "something hopper can't name runs in its Claude pane")
	// The review pane can't be read.
	b.record(b.conductor())
	resumed(b)
	b.remove("rex/process-block_r.json")
	b.has(b.up(run.OK), "Rex resumed it without the review pane's settings (rex couldn't read it), but rex couldn't tell what runs in its pane block:r")
	// No screen: never idle.
	b.shell(rb, 30)
	resumed(b)
	b.remove("rex/screen-block_c")
	b.has(b.up(run.OK), "Claude stayed busy, so it wasn't told")
	// The note can't be typed.
	resumed(b)
	b.write("rex/send-fails", "")
	b.has(b.up(run.OK), "Rex resumed it, but rex couldn't type the note")
	// No state folder.
	t.Setenv("HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	b.up(run.Error)
	b.has(b.stderr.String(), "neither XDG_STATE_HOME nor HOME is set")
}

func TestALaneNoteThatCantBeTyped(t *testing.T) {
	b := newBox(t)
	b.sessions(sid, "lane-app-2")
	b.record(b.lane())
	b.write("state/hopper/lanes/o/app/12.json", `{"lane":"lane-2","ref":"o/app#12","claimed_at":"2026-12-29T09:00:00Z"}`)
	b.shell(cb, 10)
	b.opens("lane-app-2")
	for i, screen := range []string{"starting\n", "starting\n", busy, idle} {
		b.write("rex/screens-"+under(ncb)+"/"+strconv.Itoa(i), screen)
	}
	b.write("rex/send-fails", "")
	b.has(b.up(run.OK), "opened it again, but rex couldn't type the note")
}

// Audit 1: a question that shows only after Claude started, or in the middle of a wait, is reported.
func TestALateQuestion(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.shell(cb, 10)
	b.opens("conductor-app")
	b.write("rex/screens-"+under(ncb)+"/0", "starting\n")
	b.write("rex/screens-"+under(ncb)+"/1", trustScreen)
	b.has(b.up(run.OK), "waiting: conductor-app (conductor o/app): Claude didn't come back; opened it again, and a trust or permission question")
	// Claude never shows its prompt.
	b = newBox(t)
	b.record(b.conductor())
	b.shell(cb, 10)
	b.opens("conductor-app")
	b.write("after-open/screen-"+under(ncb), "starting\n")
	b.has(b.up(run.OK), "opened it again, but Claude didn't show its prompt within 3 minutes: look at it")
	// Resumed, busy, then asking.
	b = newBox(t)
	b.record(b.conductor())
	resumed(b)
	b.write("rex/screens-"+under(cb)+"/0", busy)
	b.write("rex/screens-"+under(cb)+"/1", busy)
	b.write("rex/screens-"+under(cb)+"/2", trustScreen)
	b.has(b.up(run.OK), "waiting: conductor-app (conductor o/app): Rex resumed Claude, and a trust or permission question is on its screen")
	if strings.Contains(b.read("rex.log"), "send") {
		t.Error("nothing is typed at a question")
	}
	// A lane asks during its first turn.
	b = newBox(t)
	b.sessions(sid, "lane-app-2")
	b.record(b.lane())
	b.write("state/hopper/lanes/o/app/12.json", `{"lane":"lane-2","ref":"o/app#12","claimed_at":"2026-12-29T09:00:00Z"}`)
	b.shell(cb, 10)
	b.opens("lane-app-2")
	b.write("rex/screens-"+under(ncb)+"/0", busy)
	b.write("rex/screens-"+under(ncb)+"/1", busy)
	b.write("rex/screens-"+under(ncb)+"/2", trustScreen)
	b.has(b.up(run.OK), "waiting: lane-app-2 (lane o/app#12): Claude didn't come back; opened it again, and a trust or permission question")
	// The lane's turn ended before hopper looked: it is told.
	b = newBox(t)
	b.sessions(sid, "lane-app-2")
	b.record(b.lane())
	b.write("state/hopper/lanes/o/app/12.json", `{"lane":"lane-2","ref":"o/app#12","claimed_at":"2026-12-29T09:00:00Z"}`)
	b.shell(cb, 10)
	b.opens("lane-app-2")
	b.write("rex/screens-"+under(ncb)+"/0", busy)
	b.write("rex/screens-"+under(ncb)+"/1", idle)
	b.has(b.up(run.OK), "opened it again in its conversation, and told it that the machine restarted")
}

// Audit 1: an idle wait is one read every 30 seconds, and a dry run shows the command, or the folder that is gone.
func TestWaitsAndDryRuns(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	resumed(b)
	b.screen(cb, busy)
	b.up(run.OK)
	if b.slept != idleReads-1 {
		t.Errorf("slept %d times for %d reads", b.slept, idleReads)
	}
	b = newBox(t)
	r := b.conductor()
	r.Dir = "/gone"
	b.record(r)
	resumed(b)
	b.resume(cb, 20)
	b.has(b.up(run.OK, "--dry-run"), "left alone: conductor-app (conductor o/app): Rex resumed it without Claude's REX_PAIR, but its folder /gone is gone")
	// Open trains are named in order.
	b = newBox(t)
	for _, repo := range []string{"o/web", "o/app", "a/zed"} {
		b.write(trainsDir+repo+"/enabled", "")
		b.write(trainsDir+repo+"/runs/1/state.json", `{"status":"open"}`)
	}
	out := b.up(run.OK)
	if a, o, w := strings.Index(out, "a/zed has"), strings.Index(out, "o/app has"), strings.Index(out, "o/web has"); !(a >= 0 && a < o && o < w) {
		t.Errorf("not in order:\n%s", out)
	}
}

const trainsDir = "state/hopper/" + "trains/"
