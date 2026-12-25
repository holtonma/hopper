package livemap

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/proc"
)

func (b *box) server() string { return b.state + "/hopper/map/hopper-map" }

func (b *box) token() string { return b.state + "/hopper/map/token" }

func TestServe(t *testing.T) {
	b := newBox(t)
	free, used := ports(t)
	b.want(0, b.run("--port", free), "", "")
	if len(b.ran) != 1 || b.ran[0].Name != "hopper-map" || b.ran[0].Path != b.server() ||
		strings.Join(b.ran[0].Args, " ") != "--hopper "+b.checkout+"/bin/hopper --events "+b.state+"/hopper/events.jsonl --port "+free {
		t.Errorf("ran %+v", b.ran)
	}
	self, _ := os.Executable()
	if len(b.started) != 1 || b.started[0].Path != self || strings.Join(b.started[0].Args, " ") !=
		"map-open "+strconv.Itoa(os.Getpid())+" "+free+" http://127.0.0.1:"+free+"/ xdg-open" {
		t.Logf("started %+v (xdg-open may not be here)", b.started)
	}
	// --no-open starts no browser; --lan makes a token once and doesn't show the link to a file.
	b.ran, b.started = nil, nil
	b.want(0, b.run("--port", free, "--no-open"), "", "")
	if len(b.started) != 0 {
		t.Errorf("--no-open started %+v", b.started)
	}
	b.ran = nil
	b.want(0, b.run("--lan", "--port", free), "", "")
	token := b.read(b.token())
	if len(token) != 44 || len(b.ran) != 1 || !strings.Contains(strings.Join(b.ran[0].Args, " "), "--lan --token-file "+b.token()+" --name ") {
		t.Errorf("token %q, ran %+v", token, b.ran)
	}
	b.want(0, b.run("--lan", "--port", free), "", "")
	if b.read(b.token()) != token {
		t.Error("a second --lan must keep the token")
	}
	// The link.
	b.ran = nil
	b.want(0, b.run("--link", "--port", free), "", "")
	if len(b.ran) != 1 || b.ran[0].Args[0] != "--link" {
		t.Errorf("--link ran %+v", b.ran)
	}
	b.want(0, b.run("--new-token"), "The map has a new private link; the old one and every device that used it are shut out.\n"+
		"To print the new link: hopper map --link (with the map's --port, if it has one).\n", "")
	if b.read(b.token()) == token {
		t.Error("--new-token must change it")
	}
	if err := os.Remove(b.token()); err != nil {
		t.Fatal(err)
	}
	b.want(1, b.run("--link"), "", "hopper: there is no private link yet; start the map with hopper map --lan first.\n")
	// A port in use.
	b.want(1, b.run("--port", used), "", "hopper: port "+used+" is in use. If that is the map, open http://127.0.0.1:"+used+"/; if not, pick another with hopper map --port N.\n")
	b.want(1, b.run("--lan", "--port", used), "", "hopper: port "+used+" is in use. If that is the map, stop it first; if not, pick another with hopper map --lan --port N.\n")
	// No project, and a server that can't be built.
	b.write(b.home+"/.config/hopper/config", "")
	if code := b.run("--port", free); code != 1 || !strings.Contains(b.stderr.String(), "hopper init") {
		t.Errorf("no project: %d %q", code, &b.stderr)
	}
	b.write(b.home+"/.config/hopper/config", "owner=o\nproject=1\n")
	b.write(b.checkout+"/map/new.go", "package main\n")
	b.withoutGo()
	if _, err := proc.Path("go"); err == nil {
		t.Skip("go is in /usr/bin")
	}
	b.want(1, b.run("--port", free), "", "hopper: the map needs Go: install it (brew install go, or https://go.dev/dl) and run hopper map again.\n")
	b.want(1, b.run("--link", "--port", free), "", "hopper: there is no private link yet; start the map with hopper map --lan first.\n")
	if err := newToken(b.env()); err != nil {
		t.Fatal(err)
	}
	b.want(1, b.run("--link", "--port", free), "", "hopper: the map needs Go: install it (brew install go, or https://go.dev/dl) and run hopper map again.\n")
}

func TestServeOnAMac(t *testing.T) {
	b := newBox(t)
	free, used := ports(t)
	b.write(b.root+"/system", "Darwin\n")
	b.write(b.root+"/hostname", "Mac\n")
	b.program("open", "exit 0")
	b.want(0, b.run("--port", free), "", "")
	if len(b.started) != 1 || b.started[0].Args[4] != "open" {
		t.Errorf("started %+v", b.started)
	}
	// The agent that map install set up holds the port.
	plist := b.home + "/Library/LaunchAgents/" + label + ".plist"
	b.write(plist, "<string>--port</string><string>"+used+"</string>\n")
	b.write(b.root+"/loaded", "1\n")
	b.want(1, b.run("--port", used), "", "hopper: the map that hopper map install set up is already running on port "+used+
		": open http://127.0.0.1:"+used+"/. To change its options, run hopper map install again; to stop it, hopper map uninstall.\n")
	b.write(plist, "<string>--lan</string><string>--port</string><string>"+used+"</string>\n")
	b.want(1, b.run("--port", used), "", "hopper: the map that hopper map install set up is already running on port "+used+
		": open the link that hopper map --link --port "+used+" prints. To change its options, run hopper map install again; to stop it, hopper map uninstall.\n")
	// Not when it is this very process, nor on another port, nor when it has no pid.
	b.write(b.root+"/loaded", strconv.Itoa(os.Getpid())+"\n")
	if agentHolds(context.Background(), b.env(), used) {
		t.Error("this process isn't the agent")
	}
	b.write(plist, "<key>x</key>\n")
	b.write(b.root+"/loaded", "1\n")
	if agentHolds(context.Background(), b.env(), used) || !agentHolds(context.Background(), b.env(), defaultPort) {
		t.Error("the agent is on the default port")
	}
}

func TestToken(t *testing.T) {
	b := newBox(t)
	if err := os.MkdirAll(b.token(), 0o700); err != nil {
		t.Fatal(err)
	}
	b.want(1, b.run("--new-token"), "", "hopper: "+b.token()+" is a folder; remove it and run this again.\n")
	if err := os.Remove(b.token()); err != nil {
		t.Fatal(err)
	}
	random = func([]byte) (int, error) { return 0, errors.New("no") }
	t.Cleanup(func() { random = rand.Read })
	b.want(1, b.run("--new-token"), "", "hopper: couldn't make a token; check that head, base64 and tr work here.\n")
	random = func(p []byte) (int, error) { return len(p), nil }
	publishPrivate = func(string, string) error { return errors.New("no") }
	t.Cleanup(func() { publishPrivate = files.PublishPrivate })
	b.want(1, b.run("--new-token"), "", "hopper: can't write the token in "+b.state+"/hopper/map; check that the folder is yours.\n")
	publishPrivate = files.PublishPrivate
	b.want(0, b.run("--new-token"), b.stdout.String(), "")
	if b.read(b.token()) != strings.Repeat("A", 43)+"\n" {
		t.Errorf("token %q", b.read(b.token()))
	}
	delete(b.vars, "HOME")
	delete(b.vars, "XDG_STATE_HOME")
	if err := newToken(b.env()); err == nil {
		t.Error("without HOME there is no map folder")
	}
	if err := link(context.Background(), b.env(), "1"); err == nil {
		t.Error("without HOME there is no link")
	}
	if _, err := build(context.Background(), b.env()); err == nil {
		t.Error("without HOME nothing is built")
	}
}

func TestInstallOnLinux(t *testing.T) {
	b := newBox(t)
	b.vars["HOPPER_OWNER"] = `o"x`
	b.vars["GH_CONFIG_DIR"] = b.home + "/gh 100%"
	b.want(0, b.run("install", "--lan", "--port", "9000", "--dry-run"), b.stdout.String(), "")
	out := b.stdout.String()
	for _, want := range []string{
		"[Service]\nExecStart=\"" + b.checkout + "/bin/hopper\" map --no-open --lan --port 9000\n",
		"Environment=\"XDG_STATE_HOME=" + b.state + "\"\n",
		"Environment=\"GH_CONFIG_DIR=" + b.home + "/gh 100%%\"\n",
		"Environment=\"HOPPER_OWNER=o\\\"x\"\n",
		"WantedBy=default.target\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	b.want(3, b.run("uninstall"), "", "hopper: hopper didn't install the systemd unit, so remove it yourself: systemctl --user disable --now hopper-map.service, then delete ~/.config/systemd/user/hopper-map.service.\n")
	b.withoutGo()
	if _, err := proc.Path("go"); err == nil {
		t.Skip("go is in /usr/bin")
	}
	b.want(1, b.run("install"), "", "hopper: go isn't on PATH; the always-on map needs it, so install it first.\n")
}

func TestInstallOnAMac(t *testing.T) {
	b := newBox(t)
	free, used := ports(t)
	b.write(b.root+"/system", "Darwin\n")
	plist := b.home + "/Library/LaunchAgents/" + label + ".plist"
	if code := b.run("install", "--dry-run"); code != 0 || !strings.Contains(b.stdout.String(), "<key>KeepAlive</key><true/>") {
		t.Errorf("--dry-run: %d %q", code, &b.stdout)
	}
	b.want(1, b.run("install", "--port", used), "", "hopper: port "+used+" is in use. If that is a map you started, stop it first; if not, pick another with hopper map install --port N.\n")
	// The port answers: the agent holds it now.
	b.write(b.root+"/loaded", "1\n")
	b.write(plist, "<string>--port</string><string>"+used+"</string>\n")
	b.want(0, b.run("install", "--port", used), "installed "+plist+": the map starts when you log in, and again when it stops (log: "+
		b.state+"/hopper/map.log).\nIt is at http://127.0.0.1:"+used+"/\n", "")
	b.want(0, b.run("install", "--port", used, "--lan"), "installed "+plist+": the map starts when you log in, and again when it stops (log: "+
		b.state+"/hopper/map.log).\nIt is on your network, port "+used+", for devices with the private link. To print the link: hopper map --link --port "+used+"\n", "")
	if b.read(b.token()) == "" {
		t.Error("--lan must make a token")
	}
	// One that never answers.
	b.slept = 0
	b.want(1, b.run("install", "--port", free), "installed "+plist+": the map starts when you log in, and again when it stops (log: "+
		b.state+"/hopper/map.log).\n", "hopper: the map doesn't answer on port "+free+" yet; the end of "+b.state+"/hopper/map.log may say why. launchd tries again every 30 seconds.\n")
	if b.slept != 10*time.Second {
		t.Errorf("waited %s", b.slept)
	}
	b.write(b.root+"/fail-bootstrap", "")
	if code := b.run("install", "--port", free); code != 1 || !strings.Contains(b.stderr.String(), "launchctl couldn't load") {
		t.Errorf("a failed bootstrap: %d %q", code, &b.stderr)
	}
	// Uninstall.
	b.want(0, b.run("uninstall"), "removed "+plist+"\n", "")
	b.want(3, b.run("uninstall"), "", "hopper: the map agent isn't installed.\n")
	// No project; a server that can't be built; a token that can't be made.
	b.write(b.home+"/.config/hopper/config", "")
	if code := b.run("install", "--port", free); code != 1 || !strings.Contains(b.stderr.String(), "hopper init") {
		t.Errorf("no project: %d %q", code, &b.stderr)
	}
	b.write(b.home+"/.config/hopper/config", "owner=o\nproject=x\n")
	if code := b.run("install", "--port", free); code != 1 {
		t.Errorf("a bad project: %d", code)
	}
	b.write(b.home+"/.config/hopper/config", "owner=o\nproject=1\n")
	if err := os.Remove(b.token()); err != nil {
		t.Fatal(err)
	}
	random = func([]byte) (int, error) { return 0, errors.New("no") }
	t.Cleanup(func() { random = rand.Read })
	if code := b.run("install", "--port", free, "--lan"); code != 1 || !strings.Contains(b.stderr.String(), "couldn't make a token") {
		t.Errorf("no token: %d %q", code, &b.stderr)
	}
	b.write(b.checkout+"/map/new.go", "package main\n")
	b.program("go", "exit 1")
	if code := b.run("install", "--port", free); code != 1 || !strings.Contains(b.stderr.String(), "couldn't build the map") {
		t.Errorf("no build: %d %q", code, &b.stderr)
	}
}

func TestRotateLog(t *testing.T) {
	b := newBox(t)
	log := b.state + "/hopper/map.log"
	b.write(log, "small\n")
	rotateLog(b.env())
	if b.read(log) != "small\n" {
		t.Error("a small log stays")
	}
	big := strings.Repeat("x", logMax+1)
	b.write(log, big)
	rotateLog(b.env())
	if b.read(log) != "" || b.read(log+".1") != big {
		t.Errorf("rotated: %d, %d", len(b.read(log)), len(b.read(log+".1")))
	}
	b.write(log, big)
	if err := os.Remove(log + ".1"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(log+".1/x", 0o777); err != nil {
		t.Fatal(err)
	}
	rotateLog(b.env())
	if b.stderr.String() != "hopper: couldn't shorten "+log+"; check its permissions.\n" {
		t.Errorf("stderr %q", &b.stderr)
	}
}

// When map.log and map.log.1 are one file, a link either way, nothing is touched and the log is said to be
// too big, as the shell's cp refused (train audit and diff audits 5 and 6 of #347). Writing the copy emptied both
// or, with map.log a link to map.log.1, left launchd writing to a file that no name leads to any more.
func TestRotateLogThroughALink(t *testing.T) {
	big := strings.Repeat("x", logMax+1)
	for _, tt := range []struct {
		name     string
		link     func(string, string) error
		reversed bool
	}{
		{"hard link", os.Link, false},
		{"log.1 a link to the log", os.Symlink, false},
		{"the log a link to log.1", os.Symlink, true},
	} {
		b := newBox(t)
		log := b.state + "/hopper/map.log"
		from, to := log, log+".1"
		if tt.reversed {
			from, to = to, from
		}
		b.write(from, big)
		if err := tt.link(from, to); err != nil {
			t.Fatal(err)
		}
		// launchd's descriptor, opened before the map starts.
		out, err := os.OpenFile(log, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		rotateLog(b.env())
		_, err = out.WriteString("after\n")
		if closed := out.Close(); err == nil {
			err = closed
		}
		if err != nil {
			t.Fatal(err)
		}
		if b.read(log) != big+"after\n" || b.read(log+".1") != big+"after\n" ||
			b.stderr.String() != "hopper: couldn't shorten "+log+"; check its permissions.\n" {
			t.Errorf("%s: %d, %d, %q", tt.name, len(b.read(log)), len(b.read(log+".1")), &b.stderr)
		}
	}
}

// The copy of a private log stays private: 0600, whatever the umask (diff audit 5).
func TestRotateLogKeepsItPrivate(t *testing.T) {
	b := newBox(t)
	log := b.state + "/hopper/map.log"
	b.write(log, strings.Repeat("x", logMax+1))
	if err := os.Chmod(log, 0o600); err != nil {
		t.Fatal(err)
	}
	rotateLog(b.env())
	if info, err := os.Stat(log + ".1"); err != nil || info.Mode().Perm() != 0o600 || b.read(log) != "" {
		t.Errorf("log.1: %v, %v", info, err)
	}
}

// Without HOME and XDG_STATE_HOME there is no log: nothing is rotated, and install and uninstall say what to set,
// instead of using /map.log (train audit of #347).
func TestNoStateFolder(t *testing.T) {
	b := newBox(t)
	delete(b.vars, "HOME")
	delete(b.vars, "XDG_STATE_HOME")
	const why = "neither XDG_STATE_HOME nor HOME is set, so there is no place for hopper's state; set HOME"
	if log, err := logFile(b.env()); log != "" || err == nil || err.Error() != why {
		t.Errorf("logFile: %q, %v", log, err)
	}
	rotateLog(b.env())
	if b.stderr.Len() != 0 {
		t.Errorf("rotateLog said %q", &b.stderr)
	}
	if _, err := agent(b.env()); err == nil || err.Error() != why {
		t.Errorf("agent: %v", err)
	}
	if agentHolds(context.Background(), b.env(), defaultPort) {
		t.Error("no agent holds a port without a state folder")
	}
	free, _ := ports(t)
	if code := b.run("install", "--port", free); code != 1 || !strings.Contains(b.stderr.String(), why) {
		t.Errorf("install: %d %q", code, &b.stderr)
	}
	b.write(b.root+"/system", "Darwin\n")
	b.want(1, b.run("uninstall"), "", "hopper: "+why+"\n")
}

func TestOpen(t *testing.T) {
	b := newBox(t)
	free, used := ports(t)
	self := strconv.Itoa(os.Getpid())
	run := func(args ...string) int { return RunOpen(context.Background(), args, b.env()) }
	for _, args := range [][]string{nil, {self, used, "u", "firefox"}} {
		b.want(2, run(args...), "", "hopper: map-open takes PID PORT URL open|xdg-open; it is for hopper map only.\n")
	}
	b.want(0, run(self, used, "http://x/", "open"), "", "")
	b.want(0, run(self, used, "http://y/", "xdg-open"), "", "")
	if len(b.ran) != 2 || b.ran[0].Name != "open" || b.ran[0].Args[0] != "http://x/" || b.ran[1].Name != "xdg-open" {
		t.Errorf("ran %+v", b.ran)
	}
	// The server went away, or never answered.
	b.ran = nil
	b.want(0, run("999999999", used, "u", "open"), "", "")
	b.slept = 0
	b.want(0, run(self, free, "u", "open"), "", "")
	if len(b.ran) != 0 || b.slept != 10*time.Second {
		t.Errorf("ran %+v, waited %s", b.ran, b.slept)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code := RunOpen(ctx, []string{self, free, "u", "open"}, b.env()); code != 0 {
		t.Errorf("cancelled: %d", code)
	}
	become = func(proc.Cmd) error { return errors.New("open: no") }
	b.want(1, run(self, used, "u", "open"), "", "hopper: open: no\n")
}
