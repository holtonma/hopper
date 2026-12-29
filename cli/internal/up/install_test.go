package up

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/launchd"
)

// installBox is a box for hopper up install, on Linux unless mac says otherwise: lingering on, gh's login in its
// own file, and Rex's hook current.
func installBox(t *testing.T, mac bool) *box {
	t.Helper()
	b := newBox(t)
	t.Setenv("HOPPER_HOME", "/opt/hopper")
	b.write("linger", "yes\n")
	b.write("gh-auth", "github.com\n  ✓ Logged in to github.com account octocat (/h/.config/gh/hosts.yml)\n  - Active account: true\n")
	before := onMac
	t.Cleanup(func() { onMac, uid = before, os.Getuid })
	onMac = func(context.Context) bool { return mac }
	uid = func() int { return 1001 }
	return b
}

func TestInstallOnLinux(t *testing.T) {
	b := installBox(t, false)
	t.Setenv("TZ", "Europe/Oslo")
	t.Setenv("GH_CONFIG_DIR", b.home+"/gh 100%")
	t.Setenv("PATH", b.home+"/bin:/opt/tools/bin:/usr/bin:/bin:rel")
	if err := os.Rename(b.home+"/bin/rex-pair", b.home+"/rex-pair"); err != nil {
		t.Fatal(err)
	}
	b.write("rel/rex-pair", "#!/bin/sh\n")
	out := b.up(0, "install")
	b.has(out,
		"#   systemctl --user enable hopper-up.service\n# Not --now:",
		"# hopper-up.service\n[Unit]\n",
		"After=rex.socket rex.service\n",
		"Type=simple\nExecStart=\"/opt/hopper/bin/hopper\" up --wait\n",
		"Environment=\"PATH=/opt/hopper/bin:"+b.home+"/bin:/opt/tools/bin:/usr/bin:/bin:"+b.home+"/rel\"\n",
		"Environment=\"XDG_STATE_HOME="+b.home+"/state\"\n",
		"Environment=\"TZ=Europe/Oslo\"\n",
		"Environment=\"GH_CONFIG_DIR="+b.home+"/gh 100%%\"\n",
		"SuccessExitStatus=3\n\n[Install]\nWantedBy=default.target\n",
	)
	b.hasNot(out, "--now\n", "hopper up install:", "Type=oneshot")
	b.has(b.stderr.String(),
		"hopper up install: ok: lingering is on, so systemd starts the service at boot, without a login\n",
		"hopper up install: ok: gh keeps its login in its own file /h/.config/gh/hosts.yml, which a boot doesn't lock\n",
		"hopper up install: ok: Rex's hook for Claude Code is installed",
		"hopper up install: also: Rex's server must start by itself too",
	)
	if got := b.read("loginctl.log"); got != "show-user 1001 --property=Linger --value\n" {
		t.Errorf("loginctl ran as %q", got)
	}
	if got := b.read("gh.log"); got != "auth status --hostname github.com\n" {
		t.Errorf("gh auth ran as %q", got)
	}
	if dry := b.up(0, "install", "--dry-run"); dry != out {
		t.Errorf("--dry-run prints something else:\n%s", dry)
	}
	b.up(3, "uninstall")
	b.has(b.stderr.String(), "hopper: hopper didn't install the systemd service, so remove it yourself: "+
		"systemctl --user disable hopper-up.service, then delete hopper-up.service in ~/.config/systemd/user.\n")
}

func TestInstallPathEnds(t *testing.T) {
	b := installBox(t, false)
	t.Setenv("PATH", b.home+"/bin")
	b.has(b.up(0, "install"), "Environment=\"PATH=/opt/hopper/bin:"+b.home+"/bin:/usr/bin:/bin\"\n")
}

func TestInstallOnAMac(t *testing.T) {
	b := installBox(t, true)
	b.write("gh-auth", "  ✓ Logged in to github.com account octocat (keyring)\n")
	plist := b.up(0, "install", "--dry-run")
	b.has(plist,
		"<key>Label</key><string>com.github.holtonma.hopper.up</string>",
		"<string>/opt/hopper/bin/hopper</string><string>up</string><string>--wait</string>",
		"<key>RunAtLoad</key><true/>",
		"<key>StandardOutPath</key><string>"+b.home+"/state/hopper/up.log</string>",
	)
	b.hasNot(plist, "StartInterval", "KeepAlive")
	b.has(b.stderr.String(),
		"hopper up install: note: on a Mac it runs after you log in",
		"hopper up install: ok: gh keeps its login in the keychain, which opens when you log in",
	)
	if b.read("loginctl.log") != "" {
		t.Error("a Mac asked loginctl")
	}
	file := b.home + "/Library/LaunchAgents/com.github.holtonma.hopper.up.plist"
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("--dry-run wrote the agent: %v", err)
	}
	out := b.up(0, "install")
	if out != "installed "+file+": hopper up runs once after each login, not now (log: "+b.home+"/state/hopper/up.log)\n" {
		t.Errorf("got %q", out)
	}
	if text := b.read(file); text != plist {
		t.Errorf("the agent is\n%s", text)
	}
	if b.read("launchctl.log") != "" {
		t.Errorf("install loaded the agent: %q", b.read("launchctl.log"))
	}
	// uninstall needs neither HOPPER_HOME nor rex, rex-pair or gh.
	t.Setenv("HOPPER_HOME", "")
	for _, name := range []string{"rex", "rex-pair", "gh"} {
		if err := os.Remove(b.home + "/bin/" + name); err != nil {
			t.Fatal(err)
		}
	}
	if out := b.up(0, "uninstall"); out != "removed "+file+"\n" {
		t.Errorf("got %q", out)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the agent is still there: %v", err)
	}
	b.up(3, "uninstall")
	b.has(b.stderr.String(), "hopper: the up agent isn't installed.\n")
}

func TestInstallFails(t *testing.T) {
	b := installBox(t, true)
	b.write("Library", "a file")
	b.up(1, "install")
	b.has(b.stderr.String(), "hopper: can't create "+b.home+"/Library/LaunchAgents.\n")
	if err := os.Remove(b.home + "/Library"); err != nil {
		t.Fatal(err)
	}
	b.write("Library/LaunchAgents/com.github.holtonma.hopper.up.plist", "")
	agents := b.home + "/Library/LaunchAgents"
	if err := os.Chmod(agents, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(agents, 0o777) })
	b.up(1, "uninstall")
	b.has(b.stderr.String(), "hopper: can't remove "+agents+"/com.github.holtonma.hopper.up.plist\n")
}

func TestInstallChecks(t *testing.T) {
	for _, c := range []struct {
		name  string
		mac   bool
		setup func(b *box)
		want  string
	}{
		{"lingering off", false, func(b *box) { b.write("linger", "no\n") },
			"not yet: lingering is off, so the service would run only once you log in; turn it on with loginctl enable-linger\n"},
		{"lingering odd", false, func(b *box) { b.write("linger", "Linger=yes\n") },
			"can't tell: can't tell whether lingering is on; check with loginctl show-user\n"},
		{"loginctl fails", false, func(b *box) { b.write("loginctl-fails", "") },
			"can't tell: can't tell whether lingering is on"},
		{"login refused", false, func(b *box) { b.write("gh-fails", "1"); b.write("gh-says", "HTTP 401: Bad credentials") },
			"not yet: GitHub refuses gh's login now; sign in with gh auth login first\n"},
		{"GitHub out of reach", false, func(b *box) { b.write("gh-fails", "9"); b.write("gh-says", "error connecting to api.github.com") },
			"not yet: GitHub can't be reached from here now; check the network\n"},
		{"keyring on Linux", false, func(b *box) { b.write("gh-auth", "  ✓ Logged in to github.com account a (keyring)\n") },
			"not yet: gh keeps its login in the system keyring, which stays locked after a boot until you sign in, " +
				"and hopper up waits until then; gh auth login --insecure-storage keeps it in gh's own file instead\n"},
		{"GITHUB_TOKEN", false, func(b *box) {
			b.write("gh-auth", "  ✓ Logged in to github.com account a (keyring)\n  - Active account: false\n"+
				"  ✓ Logged in to github.com account b (GITHUB_TOKEN)\n  - Active account: true\n")
			b.write("gh-auth-exit", "1")
		}, "not yet: your shell hands gh its login in GITHUB_TOKEN, which the service won't have; log in with gh auth login --insecure-storage\n"},
		{"GH_TOKEN on a Mac", true, func(b *box) { b.write("gh-auth", "  ✓ Logged in to github.com account a (GH_TOKEN)\n") },
			"not yet: your shell hands gh its login in GH_TOKEN, which the service won't have; log in with gh auth login\n"},
		{"gh says something else", false, func(b *box) { b.write("gh-auth", "  ✓ Logged in to github.com account a (somewhere else)\n") },
			"can't tell: can't tell where gh keeps its login (gh auth status says somewhere else)\n"},
		{"gh names nothing", false, func(b *box) { b.write("gh-auth", "not logged in\n"); b.write("gh-auth-exit", "1") },
			"can't tell: can't tell where gh keeps its login; gh auth status tells\n"},
		{"hook missing", false, func(b *box) {
			b.write("rex/skill.json", `{"harnesses":[{"id":"claude","items":[{"kind":"hook","state":"missing"}]}]}`)
		}, "not yet: Rex's hook for Claude Code is missing, so Rex can't resume Claude after a restart; run rex skill setup --agent claude\n"},
		{"rex can't tell", false, func(b *box) { b.write("rex/skill-fails", "") },
			"can't tell: couldn't ask Rex whether its hook for Claude Code is installed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := installBox(t, c.mac)
			c.setup(b)
			out := b.up(0, "install", "--dry-run")
			b.has(b.stderr.String(), "hopper up install: "+c.want)
			b.hasNot(out, "hopper up install")
		})
	}
}

func TestInstallErrors(t *testing.T) {
	b := installBox(t, false)
	t.Setenv("PATH", b.home+"/bin") // no gh of the machine's
	b.up(2, "install", "--now")
	b.has(b.stderr.String(), "hopper: usage: hopper up install [--dry-run]\n")
	b.up(2, "uninstall", "x")
	b.has(b.stderr.String(), "hopper: usage: hopper up uninstall\n")
	b.up(2, "--now")
	b.has(b.stderr.String(), "hopper: usage: hopper up [--dry-run] [--wait] | hopper up install [--dry-run] | hopper up uninstall\n")
	for _, name := range []string{"gh", "rex-pair", "rex"} {
		if err := os.Remove(b.home + "/bin/" + name); err != nil {
			t.Fatal(err)
		}
		b.up(1, "install")
		want := name + " isn't on PATH; hopper up needs it to bring sessions back.\n"
		if name == "gh" {
			want = "gh isn't on PATH; hopper up needs it to check GitHub (https://cli.github.com).\n"
		}
		b.has(b.stderr.String(), "hopper: "+want)
	}
	t.Setenv("HOPPER_HOME", "")
	b.up(1, "install")
	b.has(b.stderr.String(), "hopper: can't tell where hopper is installed; run this as hopper up install.\n")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	b.up(1, "install")
	if b.stderr.Len() == 0 {
		t.Error("no state folder says nothing")
	}
}

func TestUnitAgent(t *testing.T) {
	a := launchd.Agent{Args: []string{`/a "b"\c`, "up", "--wait"}, Path: "/x"}
	if got := unit(a); !strings.Contains(got, `ExecStart="/a \"b\"\\c" up --wait`+"\n") {
		t.Errorf("got\n%s", got)
	}
}

// The waits of --wait, on the fake clock.
func TestWaitForRex(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.process(cb, "zsh", 40, "claude", 5)
	start := b.now
	out := b.up(0, "--dry-run", "--wait")
	if b.slept != 0 || b.now != start {
		t.Errorf("a server up for hours: slept %d times", b.slept)
	}
	b.hasNot(out, "waiting for Rex", "giving Rex")
	b.has(out, "running: conductor-app")
	if !strings.Contains(b.read("rex.log"), "server status --json --autostart=false\n") {
		t.Errorf("rex ran as %q", b.read("rex.log"))
	}

	b.write("rex/server.json", `{"pid":7,"started_at":"2026-12-29T14:59:30Z"}`)
	out = b.up(0, "--dry-run", "--wait")
	b.has(out, "hopper up: giving Rex 2 minutes to resume its sessions.\n")
	if b.now.Sub(start) != 90*time.Second {
		t.Errorf("waited %s for a server up 30 seconds", b.now.Sub(start))
	}

	start = b.now
	b.write("rex/server.json", `{"pid":7,"started_at":"2027-01-29T00:00:00Z"}`)
	b.up(0, "--dry-run", "--wait")
	if b.now.Sub(start) != 2*time.Minute {
		t.Errorf("waited %s for a server that started ahead of the clock", b.now.Sub(start))
	}

	start = b.now
	b.write("rex/server.json", `{"pid":7,"started_at":"?"}`)
	b.write("rex/server-down", "2")
	out = b.up(0, "--dry-run", "--wait")
	if strings.Count(out, "waiting for Rex's server to start.") != 1 || b.now.Sub(start) != 20*time.Second+2*time.Minute {
		t.Errorf("waited %s:\n%s", b.now.Sub(start), out)
	}

	start = b.now
	b.write("rex/server-down", "1000")
	b.up(1, "--wait")
	b.has(b.stderr.String(), "hopper: Rex's server didn't start within 15 minutes; start it (rex server start), then run hopper up.\n")
	if b.now.Sub(start) != 15*time.Minute {
		t.Errorf("gave up after %s", b.now.Sub(start))
	}
	b.hasNot(b.stdout.String(), "running:")
}

func TestWaitCancelled(t *testing.T) {
	b := newBox(t)
	b.record(b.conductor())
	b.write("rex/server-down", "1000")
	b.cancelAfter = 3
	if code := Run(t.Context(), []string{"--wait"}, b.env()); code == 0 {
		t.Errorf("a cancelled wait exits 0")
	}
	b.slept = 0
	b.write("rex/server-down", "0")
	b.write("rex/server.json", `{"pid":7,"started_at":"`+b.now.Format(time.RFC3339)+`"}`)
	b.cancelAfter = 1
	if code := Run(t.Context(), []string{"--wait"}, b.env()); code == 0 {
		t.Errorf("a cancelled settle exits 0")
	}
}
