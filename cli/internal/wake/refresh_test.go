package wake

import (
	"os"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	asked    = stateDir + "/block_a.refresh"
	idle     = `{"records":[{"id":"x","state":"working"},{"state":"idle"}]}`
	noTrain  = `[{"repo":"o/app","open_train":null,"working":null,"last_train":{"status":"shipped"}}]`
	rule     = "────────"
	prompt   = "/hopper:conductor o/app --since 12 --trains 3"
	accepted = "block:a gets a fresh context within about 5 minutes; end your turn now, and start nothing more\n"
	cleared  = "block:a (conductor): sent /clear for a fresh context\n"
	started  = "block:a (conductor): sent " + prompt + "\n"
)

// conductor is a box with a registered, idle conductor whose fake rex keeps what is typed in the input box
// until Enter, and a wake run a minute ago. Files that change it: draft is the text in the box, hint
// the dim one in an empty box, above what is over it, no-enter and no-send make rex fail.
func conductor(t *testing.T) *box {
	t.Helper()
	b := newBox(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	b.write("bin/hopper", "#!/bin/sh\n[ \"$*\" = 'train status o/app --json' ] || exit 9\ncat \"$HOME/train\"\n")
	b.write("train", noTrain)
	b.write("status", idle)
	b.write("above", "⏺ Train shipped.\n")
	b.write("rex-capture", `shot() {
cat "$HOME/above"
printf '\033[0m\033[38;2;136;136;136m`+rule+`\033[0m\r\n❯ '
if [ -s "$HOME/draft" ]; then fold -w 30 "$HOME/draft"; echo; else printf '\033[0m\033[2m%s\033[0m\r\n' "$(cat "$HOME/hint" 2>/dev/null)"; fi
printf '`+rule+`\r\n\033[2C\033[0mauto mode on\n'
}
escape=$(printf '\033')
case "$*" in *' --format vt') shot ;; *) shot | sed "s/$escape\[[0-9;]*[A-Za-z]//g" | tr -d '\r' ;; esac
exit 0`)
	b.write("rex-send", `[ ! -e "$HOME/no-send" ] || exit 1
printf '%s' "$6" >"$HOME/draft"`)
	b.write("rex-send-key", `[ ! -e "$HOME/no-enter" ] || exit 1
echo "$(cat "$HOME/draft")" >>"$HOME/entered"; rm -f "$HOME/draft"`)
	b.write(stateFile, `{"block":"block:a","role":"conductor","repo":"o/app","registered":"2026-12-11T10:00:00Z","paused":null}`)
	b.write(stateDir+"/.passed", "1797015540\n")
	return b
}

func (b *box) ask() {
	b.t.Helper()
	b.want(run.OK, accepted, "", "refresh", "--repo", "o/app", "--since", "12", "--trains", "3")
}

func (b *box) entered(want string) {
	b.t.Helper()
	if got := b.read("entered"); got != want {
		b.t.Errorf("entered %q, want %q", got, want)
	}
}

func (b *box) waiting(want bool) {
	b.t.Helper()
	if isFile(asked) != want {
		b.t.Errorf("a request is there: %t, want %t", !want, want)
	}
}

func TestRefreshAfterEachEnd(t *testing.T) {
	for _, end := range []string{"shipped", "abandoned", "reverted"} {
		t.Run(end, func(t *testing.T) {
			b := conductor(t)
			b.write("train", strings.Replace(noTrain, "shipped", end, 1))
			b.write("hint", `Try "fix the bug"`)
			b.ask()
			b.want(run.OK, "block:a  conductor  o/app  refresh waiting\n", "", "list")
			b.at(5, "", "") // the old waits end first
			b.entered("")
			b.at(60, cleared+started, "")
			b.entered("/clear\n" + prompt + "\n")
			b.waiting(false)
			b.at(360, "", "")
			b.entered("/clear\n" + prompt + "\n")
			b.want(run.OK, "block:a  conductor  o/app\n", "", "list")
		})
	}
}

func TestRefreshRefused(t *testing.T) {
	for name, tt := range map[string]struct {
		file, text string
		code       int
		says       string
	}{
		"an open train":       {"train", strings.Replace(noTrain, `"open_train":null`, `"open_train":{"id":"1"}`, 1), 3, "is open"},
		"a depart":            {"train", strings.Replace(noTrain, `"working":null`, `"working":{"doing":null,"pid":4}`, 1), 3, "is open"},
		"an older status":     {"train", strings.Replace(noTrain, `"working":null,`, "", 1), 1, "doesn't say working"},
		"no repo":             {"train", `[]`, 1, "gave 0 repos"},
		"two repos":           {"train", `[{},{}]`, 1, "gave 2 repos"},
		"another repo":        {"train", strings.Replace(noTrain, "o/app", "o/b", 1), 1, "another repo"},
		"no list":             {"train", `x`, 1, "gave no list"},
		"a failing status":    {"bin/hopper", "#!/bin/sh\nexit 1\n", 1, "can't tell whether"},
		"no report":           {"status", "", 3, "doesn't report"},
		"a lane":              {stateFile, `{"block":"block:a","role":"lane","repo":"o/app"}`, 3, "isn't registered"},
		"a damaged pane":      {stateFile, `{`, 3, "isn't registered"},
		"another repo's":      {stateFile, `{"block":"block:a","role":"conductor","repo":"o/b"}`, 3, "isn't registered"},
		"an agent that ended": {stateDir + "/.passed", "1797014700\n", 3, "hopper wake install"},
		"a damaged mark":      {stateDir + "/.passed", "x", 3, "hopper wake install"},
	} {
		t.Run(name, func(t *testing.T) {
			b := conductor(t)
			b.write(tt.file, tt.text)
			b.says(tt.code, tt.says, "refresh", "--repo", "o/app")
			b.waiting(false)
		})
	}
}

func TestRefreshUsage(t *testing.T) {
	b := conductor(t)
	for part, args := range map[string][]string{
		"usage:":                {"refresh"},
		"usage: hopper":         {"refresh", "--cancel", "--repo", "o/app"},
		"needs a value":         {"refresh", "--repo"},
		"takes owner/repo":      {"refresh", "--repo", "x; y"},
		"--since takes a":       {"refresh", "--repo", "o/app", "--since", "1 --x"},
		"--trains takes a":      {"refresh", "--repo", "o/app", "--trains", "-1"},
		"unknown option for wa": {"refresh", "--now"},
	} {
		b.says(run.Usage, part, args...)
	}
	t.Setenv("HOPPER_NOW", "x")
	b.says(run.Error, "HOPPER_NOW", "refresh", "--repo", "o/app")
	t.Setenv("HOPPER_NOW", "")
	b.remove(stateDir)
	b.says(run.Nothing, "no pane is registered", "refresh", "--cancel")
	t.Setenv("REX_BLOCK", "")
	b.says(run.Nothing, "REX_BLOCK", "refresh", "--repo", "o/app")
	t.Setenv("REX_BLOCK", "block:a")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	b.says(run.Error, "set HOME", "refresh", "--repo", "o/app")
}

func TestNothingIsTypedInABusyPane(t *testing.T) {
	waits := "block:a (conductor): a fresh context waits: the pane isn't idle\n"
	for name, tt := range map[string]struct{ file, text, says string }{
		"working":        {"status", `{"records":[{"state":"working"}]}`, waits},
		"a question":     {"status", `{"records":[{"state":"blocked"}]}`, waits},
		"no report":      {"status", "", waits},
		"going on":       {"above", "esc to interrupt\n", waits},
		"a draft":        {"draft", "no more trains tonight", "block:a (conductor): a fresh context waits: there is a draft in the input box\n"},
		"rex that fails": {"rex-block", "exit 1", waits},
		"unknown trains": {"train", "[]", "block:a (conductor): a fresh context waits: can't tell whether a train is open (hopper train status gave 0 repos)\n"},
	} {
		t.Run(name, func(t *testing.T) {
			b := conductor(t)
			b.ask()
			b.write(tt.file, tt.text)
			b.at(60, tt.says, "")
			b.at(360, "", "")
			b.entered("")
			b.waiting(true)
		})
	}
}

func TestTheOldContextGoesOn(t *testing.T) {
	const off = offText + "\n"
	t.Run("a train opened", func(t *testing.T) {
		b := conductor(t)
		b.ask()
		b.write("train", strings.Replace(noTrain, `"open_train":null`, `"open_train":{"id":"1"}`, 1))
		// Typing it fails: the request stays, or nobody would tell the conductor.
		b.write("no-send", "")
		b.at(60, "", "hopper: couldn't type in block:a; trying again next run.\n")
		b.remove("no-send")
		b.write("no-enter", "")
		b.at(360, "", `hopper: typed "`+offText+`" in block:a but couldn't press Enter; trying again next run.`+"\n")
		b.remove("no-enter")
		b.at(660, "block:a (conductor): no fresh context, a train is open; told it to go on\n", "")
		b.entered(off)
		b.waiting(false)
	})
	t.Run("busy for three runs", func(t *testing.T) {
		b := conductor(t)
		b.ask()
		b.write("status", `{"records":[{"state":"working"}]}`)
		for i := range int64(3) {
			b.now = t1400 + 60 + 300*i
			if code := Run(t.Context(), []string{"run"}, b.env()); code != run.OK {
				t.Error(code)
			}
		}
		b.write("status", idle)
		b.at(960, "block:a (conductor): no fresh context, it had to wait for too long; told it to go on\n", "")
		b.entered(off)
	})
}

// The time at a limit doesn't count, and the limit is dealt with first.
func TestRefreshAfterALimit(t *testing.T) {
	b := conductor(t)
	b.ask()
	b.write("above", limit+"\n")
	const paused = "block:a (conductor): usage limit, resuming after 15:00\n"
	b.at(60, "", "")
	b.at(360, paused, "")
	b.at(3720, "block:a (conductor): sent continue\n", "")
	b.write("above", "⏺ Nothing to do.\n")
	b.at(4020, "", "")
	b.at(4320, cleared+started, "")
	b.entered("continue\n/clear\n" + prompt + "\n")
}

func TestEnterThatFailed(t *testing.T) {
	b := conductor(t)
	b.ask()
	b.write("no-enter", "")
	b.at(60, "", `hopper: typed "/clear" in block:a but couldn't press Enter; trying again next run.`+"\n")
	b.says(run.Error, "already typed", "refresh", "--cancel")
	b.remove("no-enter")
	// Enter works for /clear, and not for the prompt.
	b.write("rex-send-key", b.read("rex-send-key")+"\n[ -e \"$HOME/once\" ] || : >\"$HOME/no-enter\"")
	waits := "block:a (conductor): a fresh context waits: cleared, but the prompt couldn't be entered yet\n"
	b.at(360, cleared+waits, `hopper: typed "`+prompt+`" in block:a but couldn't press Enter; trying again next run.`+"\n")
	b.entered("/clear\n")
	if got := b.read("draft"); got != prompt {
		t.Errorf("the box has %q", got)
	}
	b.says(run.Error, "already typed", "refresh", "--cancel")
	b.remove("no-enter")
	b.write("once", "")
	b.at(660, started, "")
	b.entered("/clear\n" + prompt + "\n")
	b.waiting(false)
}

func TestStuckAfterClear(t *testing.T) {
	b := conductor(t)
	b.ask()
	b.write("rex-send-key", b.read("rex-send-key")+"\necho '{\"records\":[{\"state\":\"working\"}]}' >\"$HOME/status\"")
	b.at(60, cleared+"block:a (conductor): a fresh context waits: cleared, but the prompt couldn't be entered yet\n", "")
	b.at(360, "", "")
	b.wantKinds("")
	b.at(960, "", "")
	b.at(1260, "", "")
	b.wantKinds("refresh-failed")
	if got := b.read("state/hopper/events.jsonl"); !strings.Contains(got, "type there: "+prompt) || !strings.Contains(got, `"repo":"o/app"`) {
		t.Errorf("the event is %s", got)
	}
	b.write("status", "") // no report: the same screen twice will do now
	b.at(1560, started, "")
	b.entered("/clear\n" + prompt + "\n")
}

func TestNoReportAndAMovingScreen(t *testing.T) {
	b := conductor(t)
	b.write(asked, `{"repo":"o/app","asked":1,"cleared":1797015600,"why":"cleared, but the prompt couldn't be entered yet"}`)
	b.write("status", "")
	b.write("rex-capture", "echo x >>\"$HOME/above\"\n"+b.read("rex-capture"))
	b.at(60, "", "")
	b.entered("")
	b.write("rex-capture", "exit 1")
	b.at(360, "", "hopper: couldn't read block:a with rex (no message); it stays registered, trying again next run.\n")
}

func TestFailedStatusCountsAsIdle(t *testing.T) {
	b := conductor(t)
	b.ask()
	b.write("status", `{"records":[{"state":"failed"}]}`)
	b.at(60, cleared+started, "")
}

// The owner started the conductor by hand while the pass waited: the new context removed the request.
func TestARequestThatIsGoneStaysGone(t *testing.T) {
	for name, remove := range map[string]string{
		"a busy pane":  "echo x >>\"$HOME/above\"\n", // never the same twice
		"an idle pane": "",
	} {
		t.Run(name, func(t *testing.T) {
			b := conductor(t)
			b.ask()
			if remove != "" {
				b.write("rex-send-key", b.read("rex-send-key")+"\n: >\"$HOME/status\"")
			}
			b.write("rex-capture", remove+`[ ! -e "$HOME/entered" ] || rm -f "$HOME/`+asked+`"`+"\n"+b.read("rex-capture"))
			b.at(60, cleared, "")
			b.entered("/clear\n")
			b.waiting(false)
			b.at(360, "", "")
			b.entered("/clear\n")
		})
	}
}

func TestTheOwnerHearsOfAPaneThatStaysBusy(t *testing.T) {
	b := conductor(t)
	b.ask()
	b.write("status", "")
	b.at(60, "block:a (conductor): a fresh context waits: the pane isn't idle\n", "")
	b.at(360, "", "")
	b.wantKinds("")
	b.at(660, "", "")
	b.at(960, "", "")
	b.wantKinds("refresh-failed")
	if got := b.read("state/hopper/events.jsonl"); !strings.Contains(got, "runs no trains") {
		t.Errorf("the event is %s", got)
	}
}

// Rex that fails after /clear ends the wait at once: the other panes want their turn.
func TestRexFailsAfterClear(t *testing.T) {
	b := conductor(t)
	b.ask()
	b.write("rex-capture", `[ ! -e "$HOME/entered" ] || { echo x >>"$HOME/looks"; exit 1; }`+"\n"+b.read("rex-capture"))
	b.at(60, cleared+"block:a (conductor): a fresh context waits: cleared, but the prompt couldn't be entered yet\n", "")
	if got := b.read("looks"); got != "x\n" {
		t.Errorf("looked %q", got)
	}
	b.waiting(true)
}

func TestCancelWhenNothingWasTyped(t *testing.T) {
	b := conductor(t)
	b.ask()
	b.write("no-send", "")
	b.at(60, "", "hopper: couldn't type in block:a; trying again next run.\n")
	b.want(run.OK, "cancelled the refresh of block:a\n", "", "refresh", "--cancel")
	b.waiting(false)
}

func TestCancel(t *testing.T) {
	b := conductor(t)
	b.says(run.Nothing, "no refresh is waiting", "refresh", "--cancel")
	b.ask()
	b.want(run.OK, "cancelled the refresh of block:a\n", "", "refresh", "--cancel")
	b.at(60, "", "")
	b.entered("")
	b.write(asked+"/x", "")
	b.says(run.Error, "can't remove", "refresh", "--cancel")
	b.says(run.Error, "can't write", "refresh", "--repo", "o/app")
}

func TestRequestsThatAreLeftOver(t *testing.T) {
	b := conductor(t)
	b.ask()
	b.want(run.OK, "registered block:a as a conductor; hopper wake run resumes it after a usage limit\n", "", "register", "--role", "conductor")
	b.waiting(false)
	b.write(asked, `{}`)
	b.want(run.OK, "unregistered block:a\n", "", "unregister")
	b.waiting(false)
	b = conductor(t)
	for _, damaged := range []string{`{`, `{"repo":"o/app","since":"1; x"}`, `{"repo":"o/app","trains":"x"}`, `{"repo":"x"}`} {
		b.write(asked, damaged)
		b.says(run.OK, "removed it", "run")
		b.waiting(false)
	}
	b.ask()
	b.write("rex-capture", `echo "Error: block target \"$5\" not found" >&2; exit 3`)
	b.at(60, "block:a is gone; unregistered it\n", "")
	b.waiting(false)
}

// Whatever can't be removed is named, and stops nothing.
func TestRequestsThatCantBeRemoved(t *testing.T) {
	b := conductor(t)
	b.write(asked+"/x", "")
	b.says(run.OK, "can't remove", "run")
	b.says(run.OK, "can't remove the old refresh", "register", "--role", "conductor")
	b.says(run.Error, "can't remove its refresh", "unregister")
	b = conductor(t)
	b.write(asked+"/x", "")
	b.write("rex-capture", `echo "Error: block target \"$5\" not found" >&2; exit 3`)
	b.says(run.OK, "can't remove the refresh of block:a", "run")
}

func TestStateThatCantBeWritten(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write everywhere")
	}
	b := conductor(t)
	b.ask()
	// The folder turns read-only under the pass, which has its lock by then.
	b.write("rex-block", `chmod 555 "$HOME/`+stateDir+`"`)
	t.Cleanup(func() { _ = os.Chmod(b.home+"/"+stateDir, 0o777) })
	b.now = t1400 + 60
	b.says(run.OK, "couldn't write", "run")
	b.says(run.Error, "can't write in", "run")
	b.says(run.Error, "couldn't lock", "refresh", "--cancel")
	b.entered("")
}

func TestRefreshOnlyWhenLarge(t *testing.T) {
	const transcript = ".claude/projects/-app/s1.jsonl"
	usage := func(read string, more string) string {
		return `{"type":"assistant",` + more + `"message":{"usage":{"input_tokens":2,"cache_read_input_tokens":` + read + `,"cache_creation_input_tokens":8}}}` + "\n"
	}
	for name, tt := range map[string]struct {
		lines, config, registered string
		code                      int
		says                      string
	}{
		"large":               {usage("5", "") + usage("119990", ""), "", "", 0, ""},
		"small":               {usage("900000", "") + usage("119989", ""), "", "", 3, "isn't large yet"},
		"a subagent's":        {usage("119990", "") + usage("9", `"isSidechain":true,`) + "{\"usage\"\n\n" + usage("-10", ""), "", "", 0, ""},
		"by the config":       {usage("60000", ""), "refresh_tokens=60000\n", "", 0, ""},
		"a limit too low":     {usage("60000", ""), "refresh_tokens=59999\n", "", 1, "must be a whole number from 60000"},
		"no number":           {usage("60000", ""), "refresh_tokens=many\n", "", 1, "must be a whole number"},
		"just registered":     {usage("900000", ""), "", "2026-12-11T18:31:00Z", 3, "isn't large yet"},
		"unknown and old":     {"{}\n", "", "2026-12-11T13:00:00Z", 0, ""},
		"unknown and not old": {"{}\n", "", "2026-12-11T13:01:00Z", 3, "isn't large yet"},
	} {
		t.Run(name, func(t *testing.T) {
			b := conductor(t)
			t.Setenv("CLAUDE_CODE_SESSION_ID", "s1")
			b.write(transcript, tt.lines)
			b.write(".config/hopper/config", tt.config)
			if tt.config == "" {
				b.remove(".config/hopper/config")
			}
			if tt.registered != "" {
				b.write(stateFile, strings.Replace(b.read(stateFile), "2026-12-11T10:00:00Z", tt.registered, 1))
			}
			b.says(tt.code, tt.says, "refresh", "--repo", "o/app", "--if-large")
			b.waiting(tt.code == run.OK)
		})
	}
	t.Run("no transcript", func(t *testing.T) {
		b := conductor(t)
		for _, id := range []string{"", "../x", "s2"} {
			t.Setenv("CLAUDE_CODE_SESSION_ID", id)
			if n, ok := contextTokens(b.env()); ok {
				t.Errorf("%q has %d tokens", id, n)
			}
		}
		b.write(".claude/projects/-app/s2.jsonl/x", "")
		if _, ok := contextTokens(b.env()); ok {
			t.Error("a folder is no transcript")
		}
		b.write(".config/hopper/config/x", "")
		b.says(run.Error, "can't read hopper's config", "refresh", "--repo", "o/app", "--if-large")
	})
}

// The menu of commands is above the box while /clear is in it (Claude Code 2.1.347, as rex captured it).
func TestReadBoxUnderTheCommandMenu(t *testing.T) {
	scr, box := readBox("⏺ Done.\n\n  ❯ /clear                          Start a new session with empty context;\n" +
		"                                    loops carry over, and the old one stays i…\n" +
		rule + "\n❯ /clear\n" + rule + "\n  ⏵⏵ auto mode on (shift+tab to cycle)\n")
	if box != clearText || !scr.prompt || scr.auto {
		t.Errorf("box %q, prompt %t, auto %t", box, scr.prompt, scr.auto)
	}
}

// As rex captured them from Claude Code 2.1.347.
func TestReadBox(t *testing.T) {
	const bar, footer = "\x1b[0m\x1b[38;2;136;136;136m────────────\x1b[0m\r\n", "\x1b[2C\x1b[0m\x1b[38;2;255;193;7m⏵⏵ auto mode on\x1b[0m\x1b[38;2;168;168;168m (shift+tab to cycle)\x1b[0m"
	for name, tt := range map[string]struct {
		in, box string
		prompt  bool
	}{
		"empty":           {"❯ \r\n", "", true},
		"a hint":          {"❯ \x1b[0m\x1b[2mTry \"edit cmd_depart.sh to…\"\x1b[0m\r\n", "", true},
		"the same, typed": {"❯ Try \"a thing\"\r\n", `Try"athing"`, true},
		"wrapped":         {"❯ /hopper:conductor o/a-long-name\r\n\x1b[2C--since 1\r\n", "/hopper:conductoro/a-long-name--since1", true},
		"colors":          {"❯ \x1b[38;2;2;2;2ma\x1b[48;5;2mb\x1b[1;2mc\x1b[22md\x1b[C\x1b[Ke\r\n", "abde", true},
		"an unsent clear": {"❯ /clear\r\n", "/clear", true},
		"no box":          {"$ ls\r\n", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			scr, box := readBox("⏺ Done.\r\n\r\n" + bar + tt.in + bar + footer)
			if box != tt.box || scr.prompt != tt.prompt {
				t.Errorf("box %q, prompt %t; want %q, %t", box, scr.prompt, tt.box, tt.prompt)
			}
			if tt.prompt && scr.line != "Done." {
				t.Errorf("the last message is %q", scr.line)
			}
		})
	}
}

// A request is in the folder of the panes, also with a .. after a link in XDG_STATE_HOME. The whole path is
// compared as it is: a filepath call on it would hide a difference.
func TestRequestIsBesideThePane(t *testing.T) {
	env := run.Env{Getenv: func(name string) string {
		return map[string]string{"XDG_STATE_HOME": "/h/link/.."}[name]
	}}
	dir, err := panes(env)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := env.RefreshFile("block:a"), dir+"/block_a.refresh"; got != want {
		t.Errorf("the request is %q, want %q", got, want)
	}
}
