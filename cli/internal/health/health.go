// Package health is hopper health: it measures the machine that lanes share, and writes one event when a problem
// starts and one when it ends (#360). A problem is the load or the waiting on the disk over a limit for some
// minutes, a disk running out of space, or a job that an agent started running for hours. It only reads the
// machine (internal/machine): it never stops a process or deletes a file.
package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/machine"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	usage      = "usage: hopper health [--json] | hopper health check | hopper health install [--dry-run] | hopper health uninstall"
	lockLimit  = 30 * time.Second
	staleCheck = 3 * 60 // seconds after which the last check is old
)

// For the tests: the machine that is measured, and its name.
var (
	reader   = machine.Real
	hostname = os.Hostname
)

// Run is hopper health.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) == 0 {
		return status(env, false)
	}
	switch {
	case len(args) == 1 && args[0] == "--json":
		return status(env, true)
	case len(args) == 1 && args[0] == "check":
		return check(ctx, env)
	case args[0] == "install":
		return install(ctx, args[1:], env)
	case args[0] == "uninstall":
		return uninstall(ctx, args[1:], env)
	}
	return env.Fail(run.Usage, "unknown health command: "+strings.Join(args, " ")+" ("+usage+")")
}

// host is this machine's name, up to its first dot.
func host() string {
	name, err := hostname()
	if err != nil || name == "" {
		return "this machine"
	}
	name, _, _ = strings.Cut(name, ".")
	return name
}

// folder is where the checks keep their state.
func folder(env run.Env) (string, error) {
	state, err := env.StateDir()
	if err != nil {
		return "", err
	}
	return state + "/health", nil
}

// setup reads the config, the limits and the time.
func setup(env run.Env) (*config.Config, Limits, int64, error) {
	c, err := config.Load(env)
	if err != nil {
		return nil, Limits{}, 0, err
	}
	l, err := readLimits(c)
	if err != nil {
		return nil, Limits{}, 0, err
	}
	now, err := env.Unix()
	return c, l, now, err
}

// watched are the paths whose filesystems are watched: HOME's, the checkouts', the temporary folder's, and the
// config's health.disk ones, which must be there.
func watched(env run.Env, c *config.Config, l Limits) []machine.Watch {
	var paths []machine.Watch
	if home := env.Getenv("HOME"); home != "" {
		paths = append(paths, machine.Watch{Path: home})
	}
	for _, root := range c.Roots() {
		paths = append(paths, machine.Watch{Path: root})
	}
	tmp := env.Getenv("TMPDIR")
	if tmp == "" {
		tmp = "/tmp"
	}
	paths = append(paths, machine.Watch{Path: tmp})
	for _, dir := range l.Disks {
		paths = append(paths, machine.Watch{Path: dir, Must: true})
	}
	return paths
}

// measure takes one sample of the machine, and its processes.
func measure(env run.Env, c *config.Config, l Limits, now int64) (Sample, Processes) {
	r := reader()
	s := Sample{At: now, Threads: r.Threads, Disks: r.Disks(watched(env, c, l))}
	if v, ok := r.Load(); ok {
		s.Load = &v
	}
	for _, m := range []struct {
		name string
		to   **float64
	}{{"io", &s.IO}, {"cpu", &s.CPU}, {"memory", &s.Memory}} {
		if v, ok := r.Pressure(m.name); ok {
			*m.to = &v
		}
	}
	var ps Processes
	ps.List, ps.Uptime, ps.OK = r.Processes()
	return s, ps
}

// load reads the state the checks keep. None is an empty one; one that can't be read is a note, and then empty.
func load(env run.Env, dir string) State {
	text, err := os.ReadFile(dir + "/state.json")
	if errors.Is(err, fs.ErrNotExist) {
		return State{}
	}
	var st State
	if err == nil {
		err = json.Unmarshal(text, &st)
	}
	if err != nil {
		env.Note("can't read " + dir + "/state.json, so the health check starts again from nothing.")
		return State{}
	}
	return st
}

// check is hopper health check: one sample, and the events for what started or ended.
func check(ctx context.Context, env run.Env) int {
	c, l, now, err := setup(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	dir, err := folder(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return env.Fail(run.Error, "can't create "+dir+"; check that it can be written.")
	}
	held, err := lock.Take(ctx, env.Clock, dir+"/check.lock", lockLimit)
	if errors.Is(err, lock.ErrHeld) {
		return env.Fail(run.Error, "another hopper health check has run for over 30 seconds; try again in a minute.")
	}
	if err != nil {
		return env.Fail(run.Error, "can't take the lock in "+dir+"; check that it can be written.")
	}
	defer func() { _ = held.Drop() }() // a lock left behind is cleared by the next check, as its holder is gone
	s, ps := measure(env, c, l, now)
	name := host()
	next, changes := decide(load(env, dir), s, ps, l, name)
	text, err := json.Marshal(next)
	if err != nil {
		return env.Fail(run.Error, "can't save the health check's state ("+err.Error()+"); report it as a hopper bug.")
	}
	if err := files.Publish(dir+"/state.json", string(text)+"\n"); err != nil {
		return env.Fail(run.Error, "can't write "+dir+"/state.json; check that it can be written.")
	}
	for _, ch := range changes {
		events.Append(ctx, env, events.Event{Kind: ch.kind, Text: ch.text, More: ch.more(name)})
		if _, err := fmt.Fprintln(env.Stdout, ch.text); err != nil {
			return env.Fail(run.Error, "can't print what the health check found.")
		}
	}
	return run.OK
}
