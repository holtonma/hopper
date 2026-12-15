// Package lanes has the two locks that guard what hopper decides from the board, and the records of
// which lane has which item. The map and the desk brief read the records in lib/hopper/cmd_lane.sh.
//
//   - The lane lock, one per repo: who has which item (claim, lane next --claim), and every change of
//     an item's Status that can end a claim (status, done, shipped, hold --until), so that the lane
//     record they remove is never one that a claim has just written; and add, from putting an item on
//     the board until it has a Status.
//   - The board lock, one for the machine, as the queue is the whole board: the order of the items
//     (queue add, rm and clear, move).
//
// A command that needs both takes the lane lock first, then the board lock, so that two commands never
// wait for each other. Neither is reentrant.
package lanes

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Failure is an error that ends a command with its own exit code. A Message of "" says nothing.
type Failure struct {
	Code    int
	Message string
}

func (f *Failure) Error() string { return f.Message }

// Fail is a Failure.
func Fail(code int, message string) error { return &Failure{code, message} }

// Locks are the locks that one command holds. Release lets go of all of them.
type Locks struct {
	// HeldCode is the exit code when another command keeps a lock for too long.
	HeldCode int

	env   run.Env
	lane  *lock.Lock
	old   *lock.Lock
	board *lock.Lock
}

// New returns no locks yet, for env.
func New(env run.Env) *Locks { return &Locks{HeldCode: run.Error, env: env} }

// wait is how long to wait for either lock: HOPPER_LANE_LOCK_WAIT, whole seconds, 60 when unset.
func (l *Locks) wait() (time.Duration, error) {
	text := l.env.Getenv("HOPPER_LANE_LOCK_WAIT")
	if text == "" {
		text = "60"
	}
	seconds, err := strconv.Atoi(text)
	if err != nil || strings.Trim(text, "0123456789") != "" {
		return 0, Fail(run.Usage, "HOPPER_LANE_LOCK_WAIT takes whole seconds: "+text)
	}
	return time.Duration(seconds) * time.Second, nil
}

// Lane takes the lane lock of a repo.
func (l *Locks) Lane(ctx context.Context, repo string) error {
	if l.board != nil {
		return Fail(run.Error, "hopper took the board lock before the lane lock; please report this.")
	}
	limit, err := l.wait()
	if err != nil {
		return err
	}
	state, err := l.env.StateDir()
	if err != nil {
		return Fail(run.Error, err.Error())
	}
	lower := jsontext.Lower(repo)
	owner, name, _ := strings.Cut(lower, "/")
	parent := filepath.Join(state, "lane-locks", owner)
	if err := os.MkdirAll(parent, 0o777); err != nil {
		return Fail(run.Error, "can't create "+parent)
	}
	dir := filepath.Join(parent, name+".lock")
	held, err := lock.Take(ctx, l.env.Clock, dir, limit)
	if err != nil {
		return l.lockFailed(ctx, err, dir, repo)
	}
	l.lane = held
	// For a hopper started before the lock moved: it looks only in the old folder.
	old := filepath.Join(state, "lanes", lower+".lock")
	if l.old, err = lock.Mark(ctx, l.env.Clock, old, limit); err != nil {
		return l.lockFailed(ctx, err, old, repo)
	}
	l.Trace("lock " + held.How())
	return nil
}

func (l *Locks) lockFailed(ctx context.Context, err error, dir, repo string) error {
	switch {
	case errors.Is(err, lock.ErrUnwritable):
		return Fail(run.Error, "can't write in "+dir)
	case errors.Is(err, lock.ErrHeld):
		l.Trace("gave-up")
		return Fail(l.HeldCode, "another hopper command is holding the lock for "+repo+"; try again in a minute.")
	}
	return stoppedOr(ctx, err)
}

// Board takes the board lock.
func (l *Locks) Board(ctx context.Context) error {
	limit, err := l.wait()
	if err != nil {
		return err
	}
	parent, err := l.env.StateDir()
	if err != nil {
		return Fail(run.Error, err.Error())
	}
	if err := os.MkdirAll(parent, 0o777); err != nil {
		return Fail(run.Error, "can't create "+parent)
	}
	dir := filepath.Join(parent, "board.lock")
	held, err := lock.Take(ctx, l.env.Clock, dir, limit)
	switch {
	case err == nil:
		l.board = held
		return nil
	case errors.Is(err, lock.ErrUnwritable):
		return Fail(run.Error, "can't write in "+dir)
	case errors.Is(err, lock.ErrHeld):
		return Fail(l.HeldCode, "another hopper command is changing the queue; try again in a minute.")
	}
	return stoppedOr(ctx, err)
}

// ReleaseLane lets go of the lane lock, and leaves the board lock.
func (l *Locks) ReleaseLane() {
	if l.lane != nil && l.old != nil { // with one of them, it never had the whole lock
		l.Trace("release")
	}
	for _, held := range []**lock.Lock{&l.old, &l.lane} {
		if *held != nil {
			if err := (*held).Drop(); err != nil {
				l.env.Note(fmt.Sprintf("couldn't let go of a lock: %v; delete it by hand.", err))
			}
			*held = nil
		}
	}
}

// Release lets go of every lock held.
func (l *Locks) Release() {
	if l.board != nil {
		if err := l.board.Drop(); err != nil {
			l.env.Note(fmt.Sprintf("couldn't let go of the board lock: %v; delete it by hand.", err))
		}
		l.board = nil
	}
	l.ReleaseLane()
}

// Trace appends a line to HOPPER_LANE_TRACE, "<epoch> <pid> <event>", to see which lane held the lane
// lock when and how it got it. It never fails.
func (l *Locks) Trace(event string) {
	path := l.env.Getenv("HOPPER_LANE_TRACE")
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(file, "%d %d %s\n", l.env.Clock.Now().Unix(), os.Getpid(), event)
	_ = file.Close()
}

// ---- signals

type signalled struct{ syscall.Signal }

func (s signalled) Error() string { return "stopped by " + s.Signal.String() }

// Guard returns a context that Ctrl-C or TERM ends, so that a command lets go of its locks and stops,
// as the shell's trap did. Call stop when the command ends.
func Guard(ctx context.Context) (guarded context.Context, stop func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case s := <-signals:
			if s, ok := s.(syscall.Signal); ok {
				cancel(signalled{s})
			}
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		signal.Stop(signals)
		cancel(nil)
	}
}

// Stopped returns the Failure of a context that a signal ended: exit 130 for Ctrl-C and 143 for
// TERM, without a word. Otherwise nil.
func Stopped(ctx context.Context) error {
	if s, ok := errors.AsType[signalled](context.Cause(ctx)); ok {
		return &Failure{Code: 128 + int(s.Signal)}
	}
	return nil
}

// stoppedOr is Stopped, or else err as a Failure.
func stoppedOr(ctx context.Context, err error) error {
	if stopped := Stopped(ctx); stopped != nil {
		return stopped
	}
	return Fail(run.Error, err.Error()+".")
}

// Exit says what a command's error means for the user, and returns its exit code. A signal that
// ended ctx wins over the error it caused.
func Exit(ctx context.Context, env run.Env, err error) int {
	if err == nil {
		if stopped := Stopped(ctx); stopped != nil {
			return stopped.(*Failure).Code
		}
		return run.OK
	}
	if stopped := Stopped(ctx); stopped != nil {
		err = stopped
	}
	if f, ok := errors.AsType[*Failure](err); ok {
		if f.Message != "" {
			env.Note(f.Message)
		}
		return f.Code
	}
	return env.Fail(run.Error, err.Error())
}

// ---- lane names

var laneName = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// ValidName says whether a text can name a lane: 1 to 64 letters, digits, dots, colons, - or _, and
// not starting with -.
func ValidName(name string) bool { return laneName.MatchString(name) && !strings.HasPrefix(name, "-") }

// Name is the lane's name: the first valid one of flag (--lane), rex-pair's lane number, the Rex pane
// and HOPPER_LANE; else "".
func Name(flag string, getenv func(string) string) string {
	number := getenv("REX_PAIR_LANE")
	if number != "" {
		number = "lane-" + number
	}
	for _, name := range []string{flag, number, getenv("REX_BLOCK"), getenv("HOPPER_LANE")} {
		if ValidName(name) {
			return name
		}
	}
	return ""
}
