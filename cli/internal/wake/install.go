package wake

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// agent is what runs hopper wake run every 5 minutes.
type agent struct {
	hopper string // bin/hopper
	path   string // the PATH it gets
	log    string
}

func install(ctx context.Context, args []string, env run.Env) int {
	dry := false
	if len(args) > 0 && args[0] != "" {
		if dry = args[0] == "--dry-run"; !dry {
			return env.Fail(run.Usage, "usage: hopper wake install [--dry-run]")
		}
	}
	home := env.Getenv("HOPPER_HOME") // set by lib/hopper/go.sh
	if home == "" {
		return env.Fail(run.Error, "can't tell where hopper is installed; run this as hopper wake install.")
	}
	jq, err := proc.Path("jq")
	if err != nil {
		return env.Fail(run.Error, "jq isn't on PATH; install it first.")
	}
	rex, err := proc.Path("rex")
	if err != nil {
		return env.Fail(run.Error, "rex isn't on PATH; hopper wake needs it to read and resume panes.")
	}
	a := agent{hopper: home + "/bin/hopper"}
	a.path = agentPath(a.hopper, jq, rex)
	if a.log, err = logFile(env); err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	switch {
	case onMac(ctx) && dry:
		return print(env, a.plist())
	case onMac(ctx):
		return a.installLaunchd(ctx, env)
	case !hasSystemd(ctx):
		return say(env, "no systemd user session here. Add this line with crontab -e:\n"+
			fmt.Sprintf("*/5 * * * * PATH=%s %s wake run >>%s 2>&1", a.path, a.hopper, a.log))
	case dry:
		return a.showUnits(ctx, env)
	}
	return a.installSystemd(ctx, env)
}

func uninstall(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "usage: hopper wake uninstall")
	}
	if onMac(ctx) {
		return uninstallLaunchd(ctx, env)
	}
	return uninstallSystemd(ctx, env)
}

// onMac asks uname, not Go, so that the tests can be on either system.
func onMac(ctx context.Context) bool {
	out, err := proc.Run(ctx, proc.Cmd{Name: "uname", Args: []string{"-s"}, Timeout: time.Minute})
	return err == nil && strings.TrimSpace(string(out)) == "Darwin"
}

// agentPath is the PATH for the agent: the folders of hopper, jq and rex, then /usr/bin:/bin. The PATH that
// launchd, systemd or cron gives a job may have none of them. All are absolute: a relative entry in the
// shell's PATH means another folder there.
func agentPath(programs ...string) string {
	var dirs []string
	for _, program := range append(programs, "/usr/bin/.", "/bin/.") {
		if dir := filepath.Dir(program); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return strings.Join(dirs, ":")
}
