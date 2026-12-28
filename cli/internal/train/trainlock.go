package train

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// The train lock. One process at a time makes, departs or abandons a train of a repo, or bumps a car of one: they
// hold <repo dir>/train.lock from before they read any train's state until they end. The holder's mark in it has a
// note that says who it is, {pid, proc, doing, train, command}, for whoever comes second. A command from the train's
// settings has a mark of its own while it runs (train-exec): it goes on when hopper is killed, and the lock is held
// until it ends. It was train_lock in lib/hopper/cmd_depart.sh, until #346.

// trainLockWait is how long a train lock is waited for: two that start together both back off, and a folder that a
// crash left empty is cleared after 5 seconds.
const trainLockWait = 7 * time.Second

type trainLock struct {
	env   run.Env
	dir   string // the lock's folder
	doing string // assemble
	train string // the train it is about, or ""
	held  *lock.Lock
}

// heldText says why the train lock can't be had, from the holder's note, which may be nil.
func heldText(repo string, note *jsontext.Object) string {
	if note == nil {
		return fmt.Sprintf("another hopper command is working on a train of %s; try again in a minute.", repo)
	}
	who := "a train of " + repo
	if train := note.Get("train"); jsontext.Given(train) {
		who = "train " + jsontext.Text(train) + " of " + repo
	}
	doing, _ := note.Get("doing").(string)
	how, ok := map[string]string{
		"assemble": "being assembled by", "depart": "departing in", "abandon": "being abandoned by", "bump": "having a car bumped by",
	}[doing]
	if !ok {
		how = "held by"
	}
	return fmt.Sprintf("%s is %s process %s; wait until it ends.", who, how, jsontext.Text(note.Get("pid")))
}

// takeTrainLock takes the train lock of a repo whose folder is dir, or fails saying who has it.
func takeTrainLock(ctx context.Context, env run.Env, repo, dir, doing string) (*trainLock, error) {
	l := &trainLock{env: env, dir: dir + "/train.lock", doing: doing}
	self := strconv.Itoa(os.Getpid())
	if note := trainstate.Holder(ctx, l.dir, self); note != nil {
		return nil, lanes.Fail(run.Error, heldText(repo, note))
	}
	held, err := lock.Take(ctx, env.Clock, l.dir, trainLockWait)
	switch {
	case err == nil:
	case errors.Is(err, lock.ErrUnwritable):
		return nil, lanes.Fail(run.Error, "can't write in "+l.dir+"; check its permissions.")
	case ctx.Err() != nil:
		return nil, context.Cause(ctx)
	default:
		return nil, lanes.Fail(run.Error, heldText(repo, trainstate.Holder(ctx, l.dir, self)))
	}
	l.held = held
	l.note(ctx, "", os.Getpid())
	return l, nil
}

// note writes the holder's note of pid, which is hopper's own or a command's, for a train or none. It never fails a
// train. It is moved onto the mark from outside the lock's folder, where any other name counts as a mark.
func (l *trainLock) note(ctx context.Context, train string, pid int) {
	l.train = train
	mark := l.dir + "/pid." + strconv.Itoa(pid)
	if !trainstate.IsFile(mark) {
		return
	}
	writeNote(ctx, l.dir, mark, l.doing, train, pid, pid != os.Getpid())
}

// system is the machine's, for a mark's proc. Tests replace it, to try what macOS does.
var system = runtime.GOOS

// writeNote writes a note onto a mark that is there.
func writeNote(ctx context.Context, dir, mark, doing, train string, pid int, command bool) {
	var o jsontext.Object
	o.Set("pid", json.Number(strconv.Itoa(pid)))
	o.Set("proc", trainstate.ProcIDOn(ctx, system, strconv.Itoa(pid)))
	o.Set("doing", doing)
	o.Set("train", orNull(train))
	o.Set("command", command)
	tmp := fmt.Sprintf("%s/train-lock.%d.tmp", parentOf(dir), pid)
	if err := os.WriteFile(tmp, []byte(jsontext.Compact(&o)+"\n"), 0o666); err != nil {
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, mark); err != nil {
		_ = os.Remove(tmp)
	}
}

// parentOf is ${dir%/*}.
func parentOf(dir string) string {
	for i := len(dir) - 1; i >= 0; i-- {
		if dir[i] == '/' {
			return dir[:i]
		}
	}
	return dir
}

// clearDead removes the marks of the commands that have ended (lock_others): their pids are dead now.
func (l *trainLock) clearDead() {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	self := "pid." + strconv.Itoa(os.Getpid())
	for _, entry := range entries {
		name := entry.Name()
		if pid, ok := cutPid(name); ok && name != self && !lock.Alive(pid) {
			_ = os.Remove(l.dir + "/" + name)
		}
	}
}

func cutPid(name string) (string, bool) {
	if len(name) > 4 && name[:4] == "pid." {
		return name[4:], true
	}
	return "", false
}

// drop lets go of the lock, last of all.
func (l *trainLock) drop() {
	if l != nil && l.held != nil {
		_ = l.held.Drop()
	}
}

// RunProcID is train-proc-id PID, for the tests of the lock: which process has the pid now, as a mark's note says
// it (trainstate.ProcID), or nothing when that can't be told.
func RunProcID(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 || args[0] == "" || strings.Trim(args[0], "0123456789") != "" {
		return env.Fail(run.Usage, "train-proc-id takes one pid.")
	}
	if id := trainstate.ProcID(ctx, args[0]); id != "" {
		return say(env, id)
	}
	return run.OK
}
