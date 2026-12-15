package wake

import (
	"os"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

const units = ".config/systemd/user"

func TestInstallRefuses(t *testing.T) {
	b := newBox(t)
	b.says(run.Usage, "usage: hopper wake install", "install", "x")
	b.says(run.Usage, "usage: hopper wake uninstall", "uninstall", "x")
	t.Setenv("HOPPER_HOME", "")
	b.says(run.Error, "can't tell where hopper is installed", "install")
	t.Setenv("HOPPER_HOME", "/opt/hopper")
	t.Setenv("PATH", b.home+"/bin")
	b.remove("bin/rex")
	b.says(run.Error, "rex isn't on PATH", "install")
	b.remove("bin/jq")
	b.says(run.Error, "jq isn't on PATH", "install")
	if calls := b.read("calls"); calls != "" {
		t.Errorf("it asked systemd: %s", calls)
	}
}

func TestSystemd(t *testing.T) {
	b := newBox(t)
	state := b.home + `/s "%h\`
	t.Setenv("XDG_STATE_HOME", state)
	log := b.home + `/s "%%h\/hopper/wake.log`
	service := `[Unit]
Description=hopper wake run: resume sessions stopped at a usage limit

[Service]
Type=oneshot
TimeoutStartSec=4min
Environment="PATH=/opt/hopper/bin:` + b.home + `/bin:/usr/bin:/bin"
Environment="XDG_STATE_HOME=` + b.home + `/s \"%%h\\"
Environment="TZ=America/New_York"
ExecStart="/opt/hopper/bin/hopper" wake run
StandardOutput=append:` + log + `
StandardError=append:` + log + `
`
	dir := b.home + "/" + units
	b.want(run.OK, "# "+dir+"/hopper-wake.service\n"+service+"\n# "+dir+"/hopper-wake.timer\n"+timer, "", "install", "--dry-run")
	if _, err := os.Stat(".config"); err == nil {
		t.Error("a dry run wrote something")
	}
	installed := "reloaded\ninstalled " + dir + "/hopper-wake.timer: hopper wake run every 5 minutes (log: " + state + "/hopper/wake.log)\n"
	b.want(run.OK, installed, "", "install")
	if b.read(units+"/hopper-wake.timer") != timer || b.read(units+"/hopper-wake.service") != service {
		t.Error("what is installed isn't what the dry run shows")
	}
	b.write("linger", "no\n")
	b.write("crontab", "# hopper wake run\n  # hopper wake run\n")
	b.want(run.OK, installed+"Lingering is off, so the timer stops when you log out. To keep it running: loginctl enable-linger\n", "", "install")
	b.remove("linger")
	b.write("crontab", "1 2 * * * x\n*/5 * * * * /x/hopper wake run\n")
	b.want(run.OK, installed+"Couldn't tell whether lingering is on; if it's off, the timer stops when you log out. To turn it on: loginctl enable-linger\n"+
		"Your crontab runs hopper wake run too; remove that line with crontab -e\n", "", "install")

	b.write("fail-is-active", "")
	b.says(run.Error, "systemd couldn't stop hopper-wake.timer, so its files were kept", "uninstall")
	b.remove("fail-is-active")
	b.want(run.OK, "reloaded\nremoved "+dir+"/hopper-wake.timer\n", "", "uninstall")
	b.want(run.Nothing, "", "hopper: the wake agent isn't installed.\n", "uninstall")
	b.write("active", "")
	b.want(run.OK, "reloaded\nstopped hopper-wake.timer; its files were already gone\n", "", "uninstall")
}

func TestSystemdFails(t *testing.T) {
	b := newBox(t)
	for step, what := range map[string]string{
		"daemon-reload": "reload its units", "enable": "enable hopper-wake.timer", "restart": "start hopper-wake.timer",
	} {
		b.write("fail-"+step, "")
		b.says(run.Error, "systemd couldn't "+what+"; see its message above.", "install")
		if !strings.Contains(b.stderr.String(), "Failed to "+step) {
			t.Errorf("systemd's own words are lost: %s", &b.stderr)
		}
		if step == "daemon-reload" {
			b.says(run.Error, "systemd couldn't reload its units", "uninstall")
		}
		b.remove("fail-" + step)
	}
	b.remove(".config")
	b.write(units+"/hopper-wake.service/x", "")
	b.says(run.Error, "can't write "+b.home+"/"+units+"/hopper-wake.service", "install")
	b.write(units+"/hopper-wake.timer", "")
	b.says(run.Error, "can't remove hopper-wake's files in "+b.home+"/"+units, "uninstall")
	b.remove(".config")
	b.write(".config", "a file")
	b.says(run.Error, "can't create "+b.home+"/"+units, "install")
}

func TestNoSystemd(t *testing.T) {
	b := newBox(t)
	b.want(run.Nothing, "", "hopper: the wake agent isn't installed.\n", "uninstall")
	b.write(units+"/hopper-wake.timer", "")
	b.write("no-systemd", "")
	cron := "no systemd user session here. Add this line with crontab -e:\n*/5 * * * * PATH=/opt/hopper/bin:" + b.home +
		"/bin:/usr/bin:/bin /opt/hopper/bin/hopper wake run >>" + b.home + "/state/hopper/wake.log 2>&1\n"
	b.want(run.OK, cron, "", "install")
	b.want(run.OK, cron, "", "install", "--dry-run")
	b.want(run.OK, "couldn't reach systemd, so a timer that is already running stops at the next logout or reboot\nremoved "+
		b.home+"/"+units+"/hopper-wake.timer\n", "", "uninstall")
	b.says(run.Nothing, "if you installed it with another XDG_CONFIG_HOME, set that", "uninstall")
}

// A shell with its own XDG_CONFIG_HOME: the units go where systemd looks, and uninstall clears both.
func TestAnotherConfigHome(t *testing.T) {
	b := newBox(t)
	t.Setenv("XDG_CONFIG_HOME", b.home+"/cfg")
	b.says(run.OK, "", "install")
	if !isFile(units+"/hopper-wake.timer") || isFile("cfg/systemd/user/hopper-wake.timer") {
		t.Error("systemd doesn't read the shell's folder")
	}
	b.write("cfg/systemd/user/hopper-wake.service", "")
	b.says(run.OK, "", "uninstall")
	if isFile(units+"/hopper-wake.timer") || isFile("cfg/systemd/user/hopper-wake.service") {
		t.Error("both folders must be cleared")
	}
}

func TestLaunchd(t *testing.T) {
	b := newBox(t)
	b.write("system", "Darwin\n")
	t.Setenv("HOPPER_HOME", "/opt/<h>&")
	file := b.home + "/Library/LaunchAgents/com.github.holtonma.hopper.wake.plist"
	b.want(run.Nothing, "", "hopper: the wake agent isn't installed.\n", "uninstall")
	b.says(run.OK, "", "install", "--dry-run")
	plist := b.stdout.String()
	for _, part := range []string{
		"<string>com.github.holtonma.hopper.wake</string>",
		"<string>/opt/&lt;h&gt;&amp;/bin/hopper</string><string>wake</string><string>run</string>",
		"<string>/opt/&lt;h&gt;&amp;/bin:" + b.home + "/bin:/usr/bin:/bin</string>",
		"<key>StandardErrorPath</key><string>" + b.home + "/state/hopper/wake.log</string>",
	} {
		if !strings.Contains(plist, part) {
			t.Errorf("the plist has no %s:\n%s", part, plist)
		}
	}
	b.want(run.OK, "bootstrap done\ninstalled "+file+": hopper wake run every 5 minutes (log: "+b.home+"/state/hopper/wake.log)\n", "", "install")
	if b.read(file) != plist || b.read("calls") != "bootout\nbootstrap\n" {
		t.Errorf("wrote %s after %s", b.read(file), b.read("calls"))
	}
	b.write("fail-bootstrap", "")
	b.want(run.Error, "", "Load failed\nhopper: launchctl couldn't load "+file+"; see its message above.\n", "install")
	b.want(run.OK, "removed "+file+"\n", "", "uninstall")
	b.remove("Library")
	b.write(file+"/x", "")
	b.says(run.Error, "can't write "+file, "install")
	b.remove("Library")
	b.write("Library", "a file")
	b.says(run.Error, "can't create "+b.home+"/Library/LaunchAgents", "install")
}
