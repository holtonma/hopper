package wake

import (
	"context"
	"errors"
	"fmt"

	"github.com/holtonma/hopper/cli/internal/launchd"
	"github.com/holtonma/hopper/cli/internal/run"
)

const label = "com.github.holtonma.hopper.wake"

func (a agent) launchd() launchd.Agent {
	return launchd.Agent{
		Label: label, Path: a.path, Log: a.log, Args: []string{a.hopper, "wake", "run"},
		Schedule: "<key>StartInterval</key><integer>300</integer>\n  <key>RunAtLoad</key><true/>",
	}
}

func (a agent) installLaunchd(ctx context.Context, env run.Env) int {
	file, err := a.launchd().Install(ctx, env, env.Stdout)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return say(env, fmt.Sprintf("installed %s: hopper wake run every 5 minutes (log: %s)", file, a.log))
}

func uninstallLaunchd(ctx context.Context, env run.Env) int {
	file, err := agent{}.launchd().Uninstall(ctx, env)
	if errors.Is(err, launchd.ErrNone) {
		return env.Fail(run.Nothing, "the wake agent isn't installed.")
	}
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return say(env, "removed "+file)
}
