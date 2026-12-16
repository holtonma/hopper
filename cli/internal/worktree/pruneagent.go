package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/launchd"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

const utc = "2006-01-02T15:04:05Z"

var utcTime = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)

// report is the daily run: one prunable event for the desk, at most once a day, when something can be
// removed. It goes by the clock and not by HOPPER_NOW, as the event itself does.
func (p *pruner) report(ctx context.Context) error {
	at := p.env.Clock.Now().UTC()
	now := at.Format(utc)
	text := p.summary()
	if text == "" {
		return write(p.env, now+" nothing to prune\n")
	}
	text += ", merged and idle"
	if err := write(p.env, now+" "+text+"\n"); err != nil {
		return err
	}
	state, err := p.env.StateDir()
	if err != nil {
		return err
	}
	// When the last event was recorded. It decides only whether to notify again. A broken time, or one in the
	// future, doesn't count: one push too many is better than none.
	file := state + "/prune.notified"
	if last, err := os.ReadFile(file); err == nil {
		last := strings.TrimRight(string(last), "\n")
		if utcTime.MatchString(last) && last > at.Add(-20*time.Hour).Format(utc) && last <= now {
			return nil
		}
	}
	notify := true
	events.Append(ctx, p.env, events.Event{
		Kind: "prunable", Text: text + ": hopper worktree prune --all lists them", Notify: &notify,
	})
	err = os.MkdirAll(state, 0o777)
	if err == nil {
		err = files.Publish(file, now+"\n")
	}
	if err != nil {
		p.env.Note(fmt.Sprintf("couldn't write %s, so the next report may notify again; check its permissions.", file))
	}
	return nil
}

// pruneAgent is the daily run for launchd.
func pruneAgent(hopper, path, log string) launchd.Agent {
	return launchd.Agent{
		Label: "com.github.holtonma.hopper.prune", Path: path, Log: log, Wait: true,
		Args: []string{hopper, "worktree", "prune", "--report"},
		Schedule: `<key>StartCalendarInterval</key>
  <dict><key>Hour</key><integer>9</integer><key>Minute</key><integer>0</integer></dict>`,
	}
}

func pruneInstall(ctx context.Context, env run.Env, dry bool) error {
	home := env.Getenv("HOPPER_HOME") // set by lib/hopper/go.sh
	if home == "" {
		return failed("can't tell where hopper is installed; run this as hopper worktree prune --install.")
	}
	hopper := home + "/bin/hopper"
	programs := []string{hopper}
	for _, name := range []string{"jq", "gh", "git", "lsof"} {
		path, err := proc.Path(name)
		if err != nil {
			return failed("%s isn't on PATH; install it first.", name)
		}
		programs = append(programs, path)
	}
	path := launchd.SearchPath(append(programs, "/usr/sbin/lsof")...)
	state, err := env.StateDir()
	if err != nil {
		return err
	}
	agent := pruneAgent(hopper, path, state+"/prune.log")
	if !launchd.OnMac(ctx) {
		if !dry { // cron's shell opens the log
			if err := os.MkdirAll(filepath.Dir(agent.Log), 0o777); err != nil {
				return failed("can't create %s; check its permissions.", filepath.Dir(agent.Log))
			}
		}
		return write(env, "launchd is macOS only. Add this line with crontab -e:\n"+
			fmt.Sprintf("0 9 * * * PATH=%s %s worktree prune --report >>%s 2>&1\n", path, hopper, agent.Log))
	}
	if dry {
		return write(env, agent.Plist())
	}
	file, err := agent.Install(ctx, env, env.Stderr)
	if err != nil {
		return failed("%s", err)
	}
	return write(env, fmt.Sprintf("installed %s: hopper worktree prune --report every day at 9:00 (log: %s). It never removes anything.\n", file, agent.Log))
}

func pruneUninstall(ctx context.Context, env run.Env) error {
	if !launchd.OnMac(ctx) {
		return nothing("hopper doesn't change your crontab: delete the line with 'hopper worktree prune --report' with crontab -e.")
	}
	file, err := pruneAgent("", "", "").Uninstall(ctx, env)
	if errors.Is(err, launchd.ErrNone) {
		return nothing("the prune agent isn't installed.")
	}
	if err != nil {
		return failed("%s", err)
	}
	return write(env, "removed "+file+"\n")
}
