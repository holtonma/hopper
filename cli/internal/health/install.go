package health

import (
	"context"
	"errors"
	"strings"

	"github.com/holtonma/hopper/cli/internal/launchd"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// hopper health install runs hopper health check every minute: a launchd agent on macOS, and elsewhere a systemd
// timer that it prints for the user to install, as hopper map install does.

const label = "com.github.holtonma.hopper.health"

// passed is what the check gets from the shell that installs it, or it would read another config or write to
// another state folder.
var passed = []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "TZ"}

// For the tests: whether this is macOS. It asks uname.
var onMac = launchd.OnMac

func agent(env run.Env) (launchd.Agent, error) {
	state, err := env.StateDir()
	if err != nil {
		return launchd.Agent{}, err
	}
	home := env.Getenv("HOPPER_HOME") // set by lib/hopper/go.sh
	if home == "" {
		return launchd.Agent{}, errors.New("can't tell where hopper is installed; run this as hopper health install")
	}
	hopper := home + "/bin/hopper"
	programs := []string{hopper}
	if goTool, err := proc.Path("go"); err == nil { // after an update, hopper builds its program again
		programs = append(programs, goTool)
	}
	a := launchd.Agent{Label: label, Log: state + "/health.log", Args: []string{hopper, "health", "check"},
		Path:     launchd.SearchPath(programs...),
		Schedule: "<key>StartInterval</key><integer>60</integer>\n  <key>RunAtLoad</key><true/>"}
	for _, name := range passed {
		if value := env.Getenv(name); value != "" {
			a.Env = append(a.Env, launchd.Var{Name: name, Value: value})
		}
	}
	return a, nil
}

func say(env run.Env, text string) int {
	if _, err := env.Stdout.Write([]byte(text)); err != nil {
		return env.Fail(run.Error, "can't print what was done.")
	}
	return run.OK
}

func install(ctx context.Context, args []string, env run.Env) int {
	dry := false
	for _, arg := range args {
		if arg != "--dry-run" {
			return env.Fail(run.Usage, "usage: hopper health install [--dry-run]")
		}
		dry = true
	}
	a, err := agent(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if !onMac(ctx) {
		return say(env, units(a))
	}
	if dry {
		return say(env, a.Plist())
	}
	file, err := a.Install(ctx, env, env.Stderr)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return say(env, "installed "+file+": hopper health check every minute (log: "+a.Log+")\n")
}

func uninstall(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "usage: hopper health uninstall")
	}
	if !onMac(ctx) {
		return env.Fail(run.Nothing, "hopper didn't install the systemd timer, so remove it yourself: "+
			"systemctl --user disable --now hopper-health.timer, then delete hopper-health.service and hopper-health.timer "+
			"in ~/.config/systemd/user.")
	}
	a, err := agent(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	file, err := a.Uninstall(ctx, env)
	if errors.Is(err, launchd.ErrNone) {
		return env.Fail(run.Nothing, "the health agent isn't installed.")
	}
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return say(env, "removed "+file+"\n")
}

var forUnit = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%")

// units are the systemd service and timer that run the check every minute. The journal keeps what it prints.
func units(a launchd.Agent) string {
	var b strings.Builder
	b.WriteString(`# Save the two files below in ~/.config/systemd/user/, then run:
#   systemctl --user daemon-reload
#   systemctl --user enable --now hopper-health.timer
# To keep it running while you are logged out: loginctl enable-linger
# Its log: journalctl --user -u hopper-health

# hopper-health.service
[Unit]
Description=hopper health check: one measurement of this machine

[Service]
Type=oneshot
ExecStart="` + forUnit.Replace(a.Args[0]) + `" ` + strings.Join(a.Args[1:], " ") + `
Environment="PATH=` + forUnit.Replace(a.Path) + `"
`)
	for _, v := range a.Env {
		b.WriteString(`Environment="` + v.Name + "=" + forUnit.Replace(v.Value) + "\"\n")
	}
	b.WriteString(`
# hopper-health.timer
[Unit]
Description=hopper health check every minute

[Timer]
OnCalendar=*:*:00
AccuracySec=1s

[Install]
WantedBy=timers.target
`)
	return b.String()
}
