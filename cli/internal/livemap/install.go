package livemap

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/launchd"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// hopper map install keeps the map running without a terminal: a launchd agent on macOS, and elsewhere a
// systemd unit that it prints for the user to install.

const (
	label  = "com.github.holtonma.hopper.map"
	logMax = 1048576 // bytes
)

// passed is what the always-on map gets from the shell that installs it, or it could show another board, or
// use another login of gh.
var passed = []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "GH_CONFIG_DIR", "HOPPER_OWNER", "HOPPER_PROJECT"}

// logFile is the always-on map's log. Without a folder for hopper's state there is none: the error says
// what to set.
// distinct fails when path leads to the file that info describes. A path that leads nowhere is distinct.
func distinct(info os.FileInfo, path string) error {
	other, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if os.SameFile(info, other) {
		return errors.New(path + " is the log itself")
	}
	return nil
}

func logFile(env run.Env) (string, error) {
	state, err := env.StateDir()
	if err != nil {
		return "", err
	}
	return state + "/map.log", nil
}

// agent is the map's launchd agent, with what it runs.
func agent(env run.Env, words ...string) (launchd.Agent, error) {
	log, err := logFile(env)
	if err != nil {
		return launchd.Agent{}, err
	}
	a := launchd.Agent{Label: label, Log: log, Wait: true,
		Args: append([]string{home(env) + "/bin/hopper"}, words...),
		Schedule: `<key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>30</integer>`}
	for _, name := range passed {
		if value := env.Getenv(name); value != "" {
			a.Env = append(a.Env, launchd.Var{Name: name, Value: value})
		}
	}
	return a, nil
}

var portArg = regexp.MustCompile(`<string>--port</string><string>([0-9]*)</string>`)

// agentHolds says whether the agent that hopper map install set up serves on port now. Not when it is this
// very process, which then found something else on its port.
func agentHolds(ctx context.Context, env run.Env, port string) bool {
	a, err := agent(env)
	if err != nil {
		return false
	}
	text, err := os.ReadFile(a.File(env))
	if err != nil || !launchd.OnMac(ctx) {
		return false
	}
	at := defaultPort
	if m := portArg.FindSubmatch(text); m != nil && len(m[1]) > 0 {
		at = string(m[1])
	}
	if at != port {
		return false
	}
	pid := a.Pid(ctx)
	return pid != "" && pid != strconv.Itoa(os.Getpid())
}

func install(ctx context.Context, args []string, env run.Env) error {
	lan, dry, at := false, false, ""
	for len(args) > 0 {
		switch args[0] {
		case "--lan":
			lan = true
		case "--dry-run":
			dry = true
		case "--port":
			p, err := port(args)
			if err != nil {
				return err
			}
			at = p
			args = args[1:]
		default:
			return usage("unknown option for map install: " + args[0] + " (see hopper map --help)")
		}
		args = args[1:]
	}
	hopper := home(env) + "/bin/hopper"
	programs := []string{hopper}
	for _, tool := range []string{"jq", "gh", "go"} { // go: after an update, the agent builds the server again
		path, err := proc.Path(tool)
		if err != nil {
			return fail(tool + " isn't on PATH; the always-on map needs it, so install it first.")
		}
		programs = append(programs, path)
	}
	words := []string{"map", "--no-open"}
	if lan {
		words = append(words, "--lan")
	}
	if at != "" {
		words = append(words, "--port", at)
	}
	a, err := agent(env, words...)
	if err != nil {
		return fail(err.Error())
	}
	a.Path = launchd.SearchPath(programs...)
	if !launchd.OnMac(ctx) {
		_, err := env.Stdout.Write([]byte(unit(a)))
		return err
	}
	if dry {
		_, err := env.Stdout.Write([]byte(a.Plist()))
		return err
	}
	cfg, err := config.Load(env)
	if err != nil {
		return fail(err.Error())
	}
	if _, err := cfg.Project(); err != nil {
		return fail(err.Error())
	}
	if at == "" {
		at = defaultPort
	}
	if open(at) && !agentHolds(ctx, env, at) {
		return fail("port " + at + " is in use. If that is a map you started, stop it first; if not, pick another with hopper map install --port N.")
	}
	dir, err := build(ctx, env)
	if err != nil {
		return err
	}
	if lan {
		if _, err := os.Lstat(tokenFile(dir)); err != nil {
			if err := newToken(env); err != nil {
				return err
			}
		}
	}
	file, err := a.Install(ctx, env, env.Stderr)
	if err != nil {
		return fail(err.Error())
	}
	say(env, "installed "+file+": the map starts when you log in, and again when it stops (log: "+a.Log+").")
	answered := false
	for range tries {
		if answered = open(at); answered {
			break
		}
		if err := env.Clock.Sleep(ctx, pause); err != nil {
			return err
		}
	}
	if !answered {
		return fail("the map doesn't answer on port " + at + " yet; the end of " + a.Log + " may say why. launchd tries again every 30 seconds.")
	}
	if lan {
		say(env, "It is on your network, port "+at+", for devices with the private link. To print the link: hopper map --link --port "+at)
	} else {
		say(env, "It is at http://127.0.0.1:"+at+"/")
	}
	return nil
}

func uninstall(ctx context.Context, args []string, env run.Env) error {
	if len(args) > 0 {
		return usage("usage: hopper map uninstall")
	}
	if !launchd.OnMac(ctx) {
		return failure{run.Nothing, "hopper didn't install the systemd unit, so remove it yourself: systemctl --user disable --now hopper-map.service, then delete ~/.config/systemd/user/hopper-map.service."}
	}
	a, err := agent(env)
	if err != nil {
		return fail(err.Error())
	}
	file, err := a.Uninstall(ctx, env)
	if errors.Is(err, launchd.ErrNone) {
		return failure{run.Nothing, "the map agent isn't installed."}
	}
	if err != nil {
		return fail(err.Error())
	}
	say(env, "removed "+file)
	return nil
}

var forUnit = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%")

// unit is the systemd unit that keeps the agent's program running. It names no log file: the journal keeps
// the output, and limits it.
func unit(a launchd.Agent) string {
	var b strings.Builder
	b.WriteString(`# Save this as ~/.config/systemd/user/hopper-map.service, then run:
#   systemctl --user daemon-reload
#   systemctl --user enable --now hopper-map.service
# To keep it running while you are logged out: loginctl enable-linger
# Its log: journalctl --user -u hopper-map
[Unit]
Description=hopper map: the live map of hopper's repos and release trains

[Service]
ExecStart="` + forUnit.Replace(a.Args[0]) + `" ` + strings.Join(a.Args[1:], " ") + `
Restart=on-failure
RestartSec=30
Environment="PATH=` + forUnit.Replace(a.Path) + `"
`)
	for _, v := range a.Env {
		b.WriteString(`Environment="` + v.Name + "=" + forUnit.Replace(v.Value) + "\"\n")
	}
	b.WriteString("\n[Install]\nWantedBy=default.target\n")
	return b.String()
}

// rotateLog keeps one old copy of a log that got big. Not by renaming it: launchd opened it for this
// process already, for appending, and would go on writing to the renamed one. When log and log.1 are one
// file (a link either way), nothing is touched, as the shell's cp refused: writing the copy would replace
// the file that launchd writes to, or emptying the log would empty the copy. The copy is published whole
// and private, as the log may be. Without a state folder there is no log; what runs next says what to set.
func rotateLog(env run.Env) {
	log, err := logFile(env)
	if err != nil {
		return
	}
	info, err := os.Stat(log)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= logMax {
		return
	}
	err = distinct(info, log+".1")
	var text []byte
	if err == nil {
		text, err = os.ReadFile(log)
	}
	if err == nil {
		err = files.PublishPrivate(log+".1", string(text))
	}
	if err == nil {
		err = os.Truncate(log, 0)
	}
	if err != nil {
		env.Note("couldn't shorten " + log + "; check its permissions.")
	}
}
