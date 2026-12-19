package wake

import (
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/run"
)

// at runs one pass, so many seconds after 14:00, and checks what it says.
func (b *box) at(seconds int64, stdout, stderr string) {
	b.t.Helper()
	b.now = t1400 + seconds
	b.want(run.OK, stdout, stderr, "run")
}

func (b *box) kinds() string {
	b.t.Helper()
	var kinds []string
	for line := range strings.Lines(b.read("state/hopper/events.jsonl")) {
		_, rest, _ := strings.Cut(line, `"kind":"`)
		kind, _, _ := strings.Cut(rest, `"`)
		kinds = append(kinds, kind)
	}
	return strings.Join(kinds, ",")
}

func (b *box) wantKinds(want string) {
	b.t.Helper()
	if got := b.kinds(); got != want {
		b.t.Errorf("the events are %q, want %q", got, want)
	}
}

func (b *box) register() {
	b.t.Helper()
	b.write(stateFile, `{"block":"block:a","role":"lane","repo":"o/app","paused":null}`)
}

const (
	noted     = "block:a (lane): usage limit, resuming after 15:00\n"
	continued = "block:a (lane): sent continue\n"
)

func TestFromLimitToResumed(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show(limit)
	b.at(0, "", "")
	if got := b.read(stateFile); !strings.Contains(got, "\n  \"screen\": \"") {
		t.Errorf("the state must be indented and have the screen: %s", got)
	}
	b.at(59, "", "")
	b.at(300, noted, "")
	b.at(3719, "", "")
	b.at(3720, continued, "")
	if got := b.read("rex.log"); got != "send -s block:a -b block:a continue\nsend-key -s block:a -b block:a enter\n" {
		t.Errorf("sent %q", got)
	}
	// Still at the limit: nothing shows that it goes on.
	b.at(4020, "", "")
	b.at(4320, "", "")
	b.wantKinds("paused,continued")
	b.show("⏺ On it.")
	b.write("status", `{"records":[{"id":"x","state":"idle"},{"state":"working"}]}`)
	b.at(4620, "", "")
	b.at(4920, "", "")
	b.wantKinds("paused,continued,resumed")
	if got := b.read(stateFile); got != `{"block":"block:a","role":"lane","repo":"o/app","paused":null}`+"\n" {
		t.Errorf("the pause must be forgotten: %s", got)
	}
}

// Right after the send the session works, with the banner still the last message.
func TestWorkingUnderTheBanner(t *testing.T) {
	for name, after := range map[string]struct{ screen, status, kinds string }{
		"then it goes on":   {"⏺ On it.", `{"records":[{"state":"working"}]}`, "paused,continued,resumed"},
		"then it is idle":   {"⏺ Done.", `{"records":[{"state":"idle"}]}`, "paused,continued"},
		"then it is as now": {limit, "", "paused,continued"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBox(t)
			b.register()
			b.show(limit)
			b.at(0, "", "")
			b.at(300, noted, "")
			b.at(3720, continued, "")
			b.write("status", `{"records":[{"state":"working"}]}`)
			b.at(4020, "", "")
			b.at(4320, "", "")
			b.wantKinds("paused,continued")
			b.show(after.screen)
			b.write("status", after.status)
			b.at(4620, "", "")
			b.at(4920, "", "")
			b.wantKinds(after.kinds)
		})
	}
}

// With a draft in the box the banner is still the last message, so working is no proof yet.
func TestADraftUnderTheBanner(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show(limit)
	b.at(0, "", "")
	b.at(300, noted, "")
	b.at(3720, continued, "")
	b.write("status", `{"records":[{"state":"working"}]}`)
	b.write("screen", "⏺ Earlier output.\n\n"+limit+"\n\n────────\n❯ a draft\n  of two lines\n────────\n  esc to interrupt\n")
	b.at(4020, "", "")
	b.wantKinds("paused,continued")
	b.write("screen", limit+"\n\n⏺ On it.\n\n────────\n❯ a draft\n────────\n  esc to interrupt\n")
	b.at(4320, "", "")
	b.wantKinds("paused,continued,resumed")
}

// A pattern that matches nothing at all is no banner on an empty screen.
func TestAnEmptyScreenIsNoBanner(t *testing.T) {
	b := newBox(t)
	b.write(".config/hopper/config", "wake_pattern=(Usage limit reached)?\n")
	b.register()
	b.write("screen", "────────\n❯ \n────────\n")
	b.at(0, "", "")
	b.at(300, "", "")
	b.wantKinds("")
}

func TestWhatIsNotResumed(t *testing.T) {
	b := newBox(t)
	for _, status := range []string{
		"", "nothing", "[]", `{}`, `{"records":[7]}`, `{"records":[{"state":null}]}`,
		`{"records":[{"state":"blocked"}]}`, `{"records":[{"state":"idle"}]}`,
	} {
		b.write(stateFile, `{"block":"block:a","role":"lane","paused":{"sent":true,"line":"x"}}`)
		b.write("status", status)
		b.show("Continuing automatically at 3pm")
		b.at(0, "", "")
		b.wantKinds("")
	}
	// Working, but continue was never sent.
	b.register()
	b.show("esc to interrupt")
	b.at(0, "", "")
	b.wantKinds("")
}

func TestTheSameBannerAgain(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show(limit)
	b.at(0, "", "")
	b.at(300, noted, "")
	b.at(3720, continued, "")
	b.at(7000, "", "")
	b.at(7319, "", "")
	b.at(7320, noted, "") // an hour after the send: tomorrow's
	b.at(90000, "", "")
	b.at(90120, continued, "")
}

func TestADateGetsOneContinue(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show("You've hit your Fable limit · resets Dec 11 at 3pm")
	b.at(0, "", "")
	b.at(300, noted, "")
	b.at(3720, continued, "")
	for _, s := range []int64{4020, 7500, 90000} {
		b.at(s, "", "")
	}
	b.show("You've hit your Fable limit · resets Dec 20 at 3pm")
	b.at(90300, "", "")
	b.at(90600, "block:a (lane): usage limit, resuming after 2026-12-20 15:00\n", "")
}

func TestAnUnreadableReset(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show("Usage limit reached.")
	b.at(0, "", "")
	b.at(300, "block:a (lane): usage limit, resuming after 14:30\n", "")
	if got := b.read("state/hopper/events.jsonl"); !strings.Contains(got, "14:30 (reset time unreadable; trying then)") {
		t.Errorf("the event must say so: %s", got)
	}
}

// A pause from a hopper that didn't keep the banner's text.
func TestAnOlderPause(t *testing.T) {
	for _, tt := range []struct{ name, paused, out string }{
		{"the same limit", `{"reset":1797019200,"guessed":false,"seen":1797015600,"sent":false}`, continued},
		{"sent", `{"reset":1797019200,"guessed":false,"seen":1797015600,"sent":true,"sent_at":1797019320}`, ""},
		{"sent, with no time", `{"reset":1797019200,"guessed":false,"seen":1797015600,"sent":true}`, ""},
		{"guessed", `{"reset":1797019200,"guessed":true,"seen":1797015600,"sent":false}`, noted},
		{"another", `{"reset":1797019260,"guessed":false,"seen":1797015600,"sent":false}`, noted},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := newBox(t)
			b.show(limit)
			b.write(stateFile, `{"block":"block:a","role":"lane","paused":`+tt.paused+`}`)
			b.at(3900, "", "")
			b.at(4200, tt.out, "")
		})
	}
}

func TestBusyAndLimitWords(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show(limit)
	b.write("status", `{"records":[{"state":"waiting"}]}`)
	said := "block:a (lane): limit words on screen, but not a limit banner over an empty, idle prompt; left alone: "
	b.at(0, said+limit+"\n", "")
	b.at(300, "", "")
	b.remove("status")
	b.show("a usage limit")
	b.at(600, said+"a usage limit\n", "")
	// The banner that was just handled isn't said again.
	b.write(stateFile, `{"block":"block:a","role":"lane","paused":{"sent":true,"line":"a usage limit"}}`)
	b.at(900, "", "")
}

func TestPanesThatCantBeRead(t *testing.T) {
	b := newBox(t)
	b.at(0, "", "") // no pane was ever registered
	b.write(stateDir+"/a.json", `broken`)
	b.write(stateDir+"/b.json", `{"role":"lane"}`)
	b.register()
	b.write("rex-capture", "echo 'Error: refused' >&2; exit 1\n")
	b.at(0, "", "hopper: couldn't read block:a with rex (Error: refused); it stays registered, trying again next run.\n")
	if got, err := panes.Files(stateDir); err != nil || len(got) != 1 {
		t.Errorf("only the good pane must stay: %q", got)
	}
	b.remove("rex-capture")
	b.at(0, "block:a is gone; unregistered it\n", "")
	if got, err := panes.Files(stateDir); err != nil || len(got) != 0 {
		t.Errorf("left: %q", got)
	}
}

func TestRexCantSend(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show(limit)
	b.at(0, "", "")
	b.at(300, noted, "")
	b.write("rex-send", "exit 1\n")
	b.at(3900, "", "hopper: couldn't send continue to block:a; trying again next run.\n")
	b.remove("rex-send")
	b.write("rex-send-key", "exit 1\n")
	b.at(4200, "", "hopper: typed continue in block:a but couldn't press Enter; press it there.\n")
	b.wantKinds("paused")
}

// An event is written only after the state that goes with it.
func TestNoEventWithoutItsState(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	b := newBox(t)
	// The folder becomes read-only during a rex command, when the pass has its lock already.
	unwritable := func(command string, seconds int64, part string) {
		t.Helper()
		before := b.kinds()
		b.write("rex-"+command, "chmod 500 '"+b.home+"/"+stateDir+"'\n")
		b.now = t1400 + seconds
		b.says(run.OK, part, "run")
		if b.stdout.Len() > 0 || b.kinds() != before || !strings.Contains(b.stderr.String(), "couldn't let go of the lock") {
			t.Errorf("at %d: said %q and %q, events %s", seconds, &b.stdout, &b.stderr, b.kinds())
		}
		if err := os.Chmod(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		b.remove("rex-"+command, stateDir+"/.run")
	}
	b.register()
	b.show(limit)
	b.at(0, "", "")
	unwritable("capture", 300, "couldn't write "+b.home+"/"+stateFile)
	b.at(600, noted, "")
	unwritable("send-key", 3900, "sent continue to block:a, but couldn't write")
	b.at(4200, continued, "")
	b.show("esc to interrupt")
	unwritable("capture", 4500, "couldn't write")
	b.at(4800, "", "")
	b.wantKinds("paused,continued,resumed")
	// The banner's text can't be added to an older pause.
	b.show(limit)
	b.write(stateFile, `{"block":"block:a","role":"lane","paused":{"reset":1797019200,"seen":1797015600}}`)
	b.at(4900, "", "")
	unwritable("capture", 5200, "couldn't write")
	// A pane that is gone, or whose file is broken, can't be forgotten.
	b.remove("screen")
	unwritable("capture", 5500, "block:a is gone, but")
	b.show(limit)
	b.register()
	b.write(stateDir+"/z.json", "broken")
	unwritable("capture", 5800, "/z.json, nor remove it")
	if err := os.Chmod(stateDir, 0o500); err != nil {
		t.Fatal(err)
	}
	b.says(run.Error, "can't write in "+b.home+"/"+stateDir+"; check its permissions.", "run")
	if err := os.Chmod(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestRunRefuses(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show(limit)
	b.says(run.Usage, "usage: hopper wake run", "run", "x")
	t.Setenv("HOPPER_NOW", "noon")
	b.says(run.Error, "HOPPER_NOW must be a time in seconds, not: noon", "run")
	t.Setenv("HOPPER_NOW", "1797015600")
	b.now = 0
	b.want(run.OK, "", "", "run")
	if got := b.read(stateFile); !strings.Contains(got, `"screen_at": 1797015600`) {
		t.Errorf("HOPPER_NOW must count: %s", got)
	}
	// Another pass, of a process that lives.
	b.write(fmt.Sprintf("%s/.run/pid.%d", stateDir, os.Getppid()), "")
	b.want(run.OK, "", "hopper: another hopper wake run is still going; this one did nothing.\n", "run")
	t.Setenv("PATH", b.home)
	b.says(run.Error, "rex isn't on PATH", "run")
	b.says(run.Nothing, "needs rex", "register", "--role", "lane")
}

func TestASignalStopsThePass(t *testing.T) {
	for name, want := range map[string]int{"INT": 130, "TERM": 143} {
		for _, command := range []string{"capture", "block"} {
			t.Run(name+" in "+command, func(t *testing.T) {
				b := newBox(t)
				b.register()
				b.write(stateDir+"/z.json", `{"block":"z","role":"lane"}`)
				b.show(limit)
				b.write("rex-"+command, "echo x >>\"$HOME/ran\"; kill -"+name+" $PPID; exec sleep 60\n")
				before := b.read(stateFile)
				b.want(want, "", "", "run")
				if b.read("ran") != "x\n" || b.read(stateFile) != before {
					t.Errorf("it went on after the signal: ran %q, state %s", b.read("ran"), b.read(stateFile))
				}
				if _, err := os.Stat(stateDir + "/.run"); err == nil {
					t.Error("the lock is left")
				}
			})
		}
	}
}

// Once continue is typed, a signal waits until Enter is pressed and that is noted.
func TestASignalDuringTheSend(t *testing.T) {
	b := newBox(t)
	b.register()
	b.show(limit)
	b.at(0, "", "")
	b.at(300, noted, "")
	// The signal is in before rex ends: it waits for this process to have taken it.
	b.write("rex-send", "kill -TERM $PPID\nsleep 0.2\n")
	b.now = t1400 + 3900
	b.want(143, continued, "", "run")
	if got := b.read("rex.log"); !strings.Contains(got, "send-key") {
		t.Errorf("continue is typed without Enter: %s", got)
	}
	b.wantKinds("paused,continued")
}

func TestASignalWhileWaitingForTheLock(t *testing.T) {
	b := newBox(t)
	b.register()
	b.write(fmt.Sprintf("%s/.run/pid.%d", stateDir, os.Getppid()), "")
	env := b.env()
	env.Clock.Sleep = func(ctx context.Context, _ time.Duration) error {
		if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if code := Run(t.Context(), []string{"run"}, env); code != 143 || b.stderr.Len() > 0 {
		t.Errorf("got %d, %s", code, &b.stderr)
	}
	if got := (signalled{syscall.SIGTERM}).Error(); !strings.HasPrefix(got, "stopped by ") {
		t.Errorf("the cause is %q", got)
	}
	ended, stop := context.WithCancel(t.Context())
	stop()
	if code := stopped(ended); code != run.Error {
		t.Errorf("ended by no signal: %d", code)
	}
}
