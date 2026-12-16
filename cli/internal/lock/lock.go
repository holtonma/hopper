// Package lock is hopper's lock between processes. It follows lock_take and lock_drop in
// lib/hopper/common.sh exactly, because shell and Go commands take the same locks.
//
// A lock is a folder holding pid.<holder's pid>. A process makes the folder, writes its own mark,
// then lists the marks, and has the lock only if no other live process has one: of two contenders,
// at least the later writer sees the other. Making the folder can't decide by itself, since some
// systems' mkdir command reports success to both of two racing shells (#51). Only a dead process's
// own mark is ever deleted, and rmdir refuses a folder with a mark in it, so clearing up after a
// dead holder can't hit a live one.
package lock

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
)

const (
	poll      = 20 * time.Millisecond
	abandoned = 5 * time.Second // a folder empty this long was left by a crash
	maxFailed = 5               // marks that couldn't be written
)

var (
	// ErrHeld says that another process had the lock for the whole wait.
	ErrHeld = errors.New("another process holds the lock")
	// ErrUnwritable says that the lock can't be made there.
	ErrUnwritable = errors.New("the lock can't be written")
)

// folders has a *sync.Mutex for each lock's folder. It lets one goroutine at a time hold or wait for
// that lock, because marks are named by process. Another lock can be taken while one is held.
var folders sync.Map

func goroutines(dir string) *sync.Mutex {
	mutex, _ := folders.LoadOrStore(filepath.Clean(dir), new(sync.Mutex))
	return mutex.(*sync.Mutex)
}

// made runs between making the folder and marking it, where tests let another process come in.
var made = func() {}

// Lock is a lock that is held.
type Lock struct{ dir, mark, how string }

// How says how the lock was got, as LOCK_HOW in lib/hopper/common.sh: fresh, dead (a dead holder's
// mark was cleared) or abandoned (a folder that stayed empty too long was cleared).
func (l *Lock) How() string { return l.how }

// Take takes the lock at dir, waiting up to limit for it.
func Take(ctx context.Context, c clock.Clock, dir string, limit time.Duration) (*Lock, error) {
	goroutines(dir).Lock()
	// As text: filepath.Join takes a .. after a link for another folder than the one made at dir.
	l := &Lock{dir: dir, mark: dir + "/pid." + strconv.Itoa(os.Getpid())}
	if err := l.take(ctx, c, limit); err != nil {
		goroutines(dir).Unlock()
		return nil, err
	}
	return l, nil
}

// Drop lets go of the lock.
func (l *Lock) Drop() error {
	defer goroutines(l.dir).Unlock()
	return l.clear()
}

func (l *Lock) take(ctx context.Context, c clock.Clock, limit time.Duration) error {
	// From a dead process that had our pid.
	if err := os.Remove(l.mark); err != nil && !missing(err) {
		return fmt.Errorf("%w: %w", ErrUnwritable, err)
	}
	var waited, empty time.Duration
	failed := 0
	l.how = "fresh"
	for {
		pause := poll
		err := os.Mkdir(l.dir, 0o777)
		switch {
		case err == nil:
			empty = 0
			made()
			markErr := os.WriteFile(l.mark, nil, 0o666)
			if markErr == nil {
				failed = 0
				who, err := l.others()
				if err == nil && who == dead {
					l.how = "dead"
				}
				if err == nil && who != live {
					return nil
				}
				l.how = "fresh"
				if err := errors.Join(err, l.clear()); err != nil {
					return fmt.Errorf("%w: %w", ErrUnwritable, err)
				}
				// Both back off: don't meet again in step.
				pause += rand.N(2 * poll)
				break
			}
			// Without the folder, a waiter cleared it before our mark: try again.
			if _, err := os.Stat(l.dir); err == nil {
				if failed++; failed >= maxFailed {
					return errors.Join(fmt.Errorf("%w: %w", ErrUnwritable, markErr), rmdir(l.dir))
				}
				if err := rmdir(l.dir); err != nil {
					return fmt.Errorf("%w: %w", ErrUnwritable, err)
				}
			}
		case errors.Is(err, fs.ErrExist):
			failed = 0
			who, err := l.others()
			if err != nil {
				return fmt.Errorf("%w: %w", ErrUnwritable, err)
			}
			switch who {
			case live:
				empty = 0
				l.how = "fresh"
			case dead: // its holder died: clear it now
				empty, pause = 0, 0
				l.how = "dead"
			case nobody: // just made, or left by a crash
				empty += poll
			}
			if who == dead || empty > abandoned {
				if who != dead {
					l.how = "abandoned"
				}
				empty = 0
				if err := rmdir(l.dir); err != nil {
					return fmt.Errorf("%w: %w", ErrUnwritable, err)
				}
			}
		default:
			return fmt.Errorf("%w: %w", ErrUnwritable, err)
		}
		if waited >= limit {
			return ErrHeld
		}
		// Counted, not measured, so a machine that slept doesn't come back to a lost wait. A
		// cleared lock counts too, or marks of dead processes could keep this going for ever.
		waited += max(pause, time.Millisecond)
		if err := c.Sleep(ctx, pause); err != nil {
			return err
		}
	}
}

type holder int

const (
	nobody holder = iota
	live
	dead // only dead processes had marks, and those are gone now
)

// others says who else has a mark in the folder.
func (l *Lock) others() (holder, error) {
	entries, err := os.ReadDir(l.dir)
	if err != nil && !missing(err) {
		return nobody, err
	}
	who := nobody
	for _, entry := range entries {
		pid, ok := strings.CutPrefix(entry.Name(), "pid.")
		mark := l.dir + "/" + entry.Name()
		if !ok || mark == l.mark {
			continue
		}
		if Alive(pid) {
			return live, nil
		}
		if err := os.Remove(mark); err != nil && !missing(err) {
			return nobody, err
		}
		who = dead
	}
	return who, nil
}

// Alive is kill -0 for the pid in a mark's name: a process of another user doesn't count, because locks are one user's and
// the pid has been given out again.
func Alive(pid string) bool {
	n, err := strconv.Atoi(pid)
	return err == nil && n > 0 && syscall.Kill(n, 0) == nil
}

// clear removes our mark and the folder. Without our mark it does nothing: an empty folder may be
// another process's, just made.
func (l *Lock) clear() error {
	if err := os.Remove(l.mark); missing(err) {
		return nil
	} else if err != nil {
		return err
	}
	return rmdir(l.dir)
}

// rmdir removes a folder only when it is empty; one that isn't, or is gone, is another process's.
func rmdir(dir string) error {
	err := syscall.Rmdir(dir)
	if err == nil || errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) || missing(err) {
		return nil
	}
	return err
}

func missing(err error) bool { return errors.Is(err, fs.ErrNotExist) }
