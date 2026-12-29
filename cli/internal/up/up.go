// Package up is hopper up: after this machine restarted, it brings each conductor and lane that hopper
// recorded back on its task. Rex resumes Claude Code in its pane by itself when its hook is installed;
// hopper opens again, with rex-pair and the saved conversation, only the sessions that didn't come back or
// came back without their rex-pair settings, and tells each resumed one that the machine restarted. It
// never touches a pane that runs something, never answers a question on a screen, and never runs a train
// command.
package up

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/restart"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

const (
	rexLimit  = 30 * time.Second // for each rex call
	openLimit = 3 * time.Minute  // for rex-pair open
	between   = 30 * time.Second // between two reads of a screen
	ghPoll    = time.Minute      // between two asks of a GitHub that is locked or can't be reached
	lockLimit = 30 * time.Second
)

// How many reads of a screen each wait has, 30 seconds apart.
const (
	startReads = 6  // 3 minutes for Claude to start in a new session, or a turn to begin
	idleReads  = 20 // 10 minutes for a resumed Claude to be idle
	turnReads  = 30 // 15 minutes for a lane's first turn to end
)

// The kinds of outcome, in the order the summary gives them.
const (
	back      = "back"
	cameBack  = "came back"
	running   = "running"
	waiting   = "waiting"
	leftAlone = "left alone"
	closed    = "closed"
	failed    = "failed"
	would     = "would"
)

var kinds = []string{would, back, cameBack, running, waiting, leftAlone, closed, failed}

type outcome struct{ kind, text string }

// upper is one run of hopper up.
type upper struct {
	ctx      context.Context
	env      run.Env
	dry      bool
	wait     bool // for Rex's server first, as at boot
	client   *gh.Client
	trains   map[string]string // repo: the train that is open on disk
	sessions []panes.Session
	out      []outcome
	notes    []string // lines about the machine: the hook, GitHub, damaged records, trains
	broke    bool     // a reopen failed
}

const usage = "usage: hopper up [--dry-run] [--wait] | hopper up install [--dry-run] | hopper up uninstall"

// Run is hopper up.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 && args[0] == "install" {
		return install(ctx, args[1:], env)
	}
	if len(args) > 0 && args[0] == "uninstall" {
		return uninstall(ctx, args[1:], env)
	}
	u := &upper{env: env, client: gh.New(env), trains: map[string]string{}}
	for _, arg := range args {
		switch arg {
		case "--dry-run":
			u.dry = true
		case "--wait":
			u.wait = true
		default:
			return env.Fail(run.Usage, usage)
		}
	}
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	u.ctx = ctx
	code := u.run()
	if err := lanes.Stopped(ctx); err != nil {
		return lanes.Exit(ctx, env, err)
	}
	return code
}

func (u *upper) run() int {
	for _, name := range []string{"rex", "rex-pair"} {
		if !proc.Find(name) {
			return u.env.Fail(run.Error, name+" isn't on PATH; hopper up needs it to bring sessions back.")
		}
	}
	if !gh.Available(u.env) {
		return u.env.Fail(run.Error, "gh isn't on PATH; hopper up needs it to check GitHub (https://cli.github.com).")
	}
	records, damaged, err := restart.All(u.env)
	if err != nil {
		return u.env.Fail(run.Error, err.Error()+"; check its permissions.")
	}
	for _, file := range damaged {
		u.notes = append(u.notes, "can't read the record "+file+"; delete it if it is old.")
	}
	if err := u.openTrains(); err != nil {
		return u.env.Fail(run.Error, err.Error())
	}
	if len(records) == 0 && len(u.trains) == 0 {
		u.printNotes()
		return u.env.Fail(run.Nothing, "nothing recorded: conductors record themselves with hopper wake register, lanes when they claim an item.")
	}
	if !u.dry {
		dir, err := u.env.StateDir()
		if err != nil {
			return u.env.Fail(run.Error, err.Error()+".")
		}
		if err := os.MkdirAll(dir, 0o777); err != nil {
			return u.env.Fail(run.Error, "can't create "+dir)
		}
		held, err := lock.Take(u.ctx, u.env.Clock, filepath.Join(dir, "up.lock"), lockLimit)
		if errors.Is(err, lock.ErrHeld) {
			return u.env.Fail(run.Nothing, "another hopper up is running; let it finish.")
		}
		if err != nil {
			return u.env.Fail(run.Error, fmt.Sprintf("can't take hopper up's lock (%v); try again.", err))
		}
		defer func() {
			if err := held.Drop(); err != nil {
				u.env.Note(fmt.Sprintf("can't let go of hopper up's lock (%v).", err))
			}
		}()
	}
	if u.wait {
		if code := u.waitForRex(); code != run.OK {
			return code
		}
	}
	u.hook()
	if !u.github() {
		return run.Error
	}
	if u.sessions, err = panes.Sessions(u.ctx, rexLimit); err != nil {
		return u.env.Fail(run.Error, fmt.Sprintf("rex couldn't list its sessions (%v); is Rex running?", err))
	}
	conductors := map[string]bool{}
	for _, r := range records {
		if u.ctx.Err() != nil {
			return run.Error
		}
		if kept := u.one(r); kept && r.Role == "conductor" {
			conductors[strings.ToLower(r.Repo)] = true
		}
	}
	for _, repo := range slices.Sorted(maps.Keys(u.trains)) {
		if train := u.trains[repo]; !conductors[repo] {
			u.notes = append(u.notes, fmt.Sprintf("%s has train %s open and no conductor hopper recorded; start one: "+
				"rex-pair open \"$(hopper train worktree %s)\" --name conductor-%s -- \"/hopper:conductor %s\"",
				repo, train, repo, filepath.Base(repo), repo))
		}
	}
	if code := u.summary(); code != run.OK {
		return code
	}
	if u.broke {
		return run.Error
	}
	return run.OK
}

// openTrains finds the trains that are open on disk, by repo.
func (u *upper) openTrains() error {
	state, err := u.env.StateDir()
	if err != nil {
		return errors.New(err.Error() + ".")
	}
	trains := state + "/trains"
	for _, repo := range trainstate.Enabled(trains) {
		for _, t := range trainstate.Read(trains + "/" + repo) {
			if t.Open() {
				u.trains[strings.ToLower(repo)] = t.ID
			}
		}
	}
	return nil
}

// hook says whether Rex can resume Claude Code by itself.
func (u *upper) hook() {
	state, err := panes.HookState(u.ctx, rexLimit)
	switch {
	case err != nil:
		u.notes = append(u.notes, fmt.Sprintf("couldn't ask Rex whether its hook for Claude Code is installed (%v); rex skill status tells.", err))
	case state != "current":
		u.notes = append(u.notes, "Rex's hook for Claude Code is "+state+", so Rex can't resume Claude after a restart; run rex skill setup --agent claude.")
	}
}

// github checks GitHub with a real call. A GitHub that can't be reached, or refuses the login, is said
// once, and then asked again every minute, quietly, until it works. A dry run asks once.
func (u *upper) github() bool {
	said := ""
	for {
		_, err := u.client.User(u.ctx)
		if err == nil {
			if said != "" {
				u.say("GitHub answers again; going on.")
			}
			return true
		}
		if u.ctx.Err() != nil {
			return false
		}
		why := "GitHub refuses hopper's login, as when the keyring is locked: sign in once on this machine (gh auth status may still say ok)"
		if errors.Is(err, gh.ErrUnreachable) {
			why = "GitHub can't be reached from here: check the network"
		}
		if u.dry {
			u.notes = append(u.notes, why+".")
			return true
		}
		if said != why {
			u.say(why + "; hopper up waits and goes on once it can.")
			said = why
		}
		if u.env.Clock.Sleep(u.ctx, ghPoll) != nil {
			return false
		}
	}
}

func (u *upper) add(kind string, r *restart.Record, format string, a ...any) {
	u.out = append(u.out, outcome{kind, label(r) + ": " + fmt.Sprintf(format, a...)})
}

// label names a record's session for the summary.
func label(r *restart.Record) string {
	what := r.Repo
	if r.Item != nil && r.Role == "lane" {
		what = *r.Item
	}
	return fmt.Sprintf("%s (%s %s)", r.Name, r.Role, what)
}

func (u *upper) say(text string) {
	// There is nowhere left to say that this failed.
	_, _ = io.WriteString(u.env.Stdout, "hopper up: "+text+"\n")
}

func (u *upper) printNotes() {
	for _, note := range u.notes {
		u.say(note)
	}
}

// summary prints what happened to each record, then the lines about the machine.
func (u *upper) summary() int {
	var b strings.Builder
	for _, kind := range kinds {
		for _, o := range u.out {
			if o.kind == kind {
				b.WriteString(kind + ": " + o.text + "\n")
			}
		}
	}
	for _, note := range u.notes {
		b.WriteString(note + "\n")
	}
	if _, err := io.WriteString(u.env.Stdout, b.String()); err != nil {
		return u.env.Fail(run.Error, fmt.Sprintf("can't print the summary: %v.", err))
	}
	return run.OK
}
