// Package slots is the machine's build slots: how many heavy runs (a whole test suite, a release build) go at once,
// across every repo and checkout of this user on the machine. The limit is slots=N in hopper's config, 3 when unset.
//
// A slot is a file, slots/slot.<n> in hopper's state folder, and whoever holds a flock on it holds the slot. The
// system lets go of a flock when its process ends, also after kill -9, so a holder that crashed never keeps a slot,
// and no pid can be taken for another process's. The lock is close-on-exec: the command run in a slot, and the
// daemons it may leave behind, never inherit it. The holder writes who it is into the file.
//
// Waiters stand in line in slots/waiting/, one file each, which its waiter holds a flock on, so a file that can be
// locked is a dead waiter's. Trains go first, then whoever came first. A waiter takes a free slot only when every
// waiter ahead of it has one too, so racing waiters can cost each other a poll, but never the order or the limit,
// which the flock alone keeps.
package slots

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	// Default is the number of slots when the config doesn't say.
	Default = 3
	// Most is the highest number of slots the config may set.
	Most = 64
	// EnvName is the setting that tells a command which slot it runs in, so that a hopper slot run inside it doesn't
	// wait for another. Not HOPPER_SLOT, which names a train's or a lane's test database.
	EnvName = "HOPPER_BUILD_SLOT"

	poll     = time.Second
	newGrace = time.Minute // a waiter's file, before it is locked and named, is left alone this long
)

var (
	whole = regexp.MustCompile(`^[1-9][0-9]*$`)
	// slotName is a slot's file, waiterName a waiter's.
	slotName   = regexp.MustCompile(`^slot\.([1-9][0-9]*)$`)
	waiterName = regexp.MustCompile(`^[0-9]+-[0-9]+-[0-9]+\.json$`)
	// seq tells apart the waiters of one process.
	seq atomic.Uint64
)

// Request is who asks for a slot, and for what.
type Request struct {
	Train   bool   // trains go first
	Who     string // a lane, a train, or ""
	Command string
	Dir     string
}

// Record is what a holder or a waiter writes about itself.
type Record struct {
	Pid     int    `json:"pid"`
	Who     string `json:"who"`
	Train   bool   `json:"train"`
	Command string `json:"command"`
	Dir     string `json:"dir"`
	Since   int64  `json:"since"` // seconds
	Nanos   int64  `json:"nanos"` // when a waiter joined the line, for its place
	Seq     uint64 `json:"seq"`
}

// Slot is a slot that is held.
type Slot struct {
	N      int
	file   *os.File
	nested bool
}

// Nested says that the slot is the caller's own, which it was already in, so Release lets go of nothing.
func (s *Slot) Nested() bool { return s.nested }

// Release lets go of the slot.
func (s *Slot) Release() error {
	if s.nested || s.file == nil {
		return nil
	}
	err := s.file.Truncate(0)
	if closed := s.file.Close(); err == nil {
		err = closed
	}
	s.file = nil
	if err != nil {
		return fmt.Errorf("couldn't let go of build slot %d cleanly; it is free anyway: %w", s.N, err)
	}
	return nil
}

// State is one slot as Read found it. A held slot whose holder hasn't written its record yet has no Holder.
type State struct {
	N      int
	Free   bool
	Holder *Record
}

// Status is the slots and the line, as they were.
type Status struct {
	Limit   int
	Now     int64 // seconds
	Slots   []State
	Waiting []Record
}

// InUse is how many slots are held.
func (s Status) InUse() int {
	held := 0
	for _, slot := range s.Slots {
		if !slot.Free {
			held++
		}
	}
	return held
}

// Limit is the number of slots: slots=N in the config, or Default. An error is the sentence for the user.
func Limit(env run.Env) (int, error) {
	c, err := config.Load(env)
	if err != nil {
		return 0, err
	}
	value, found := c.Get("slots")
	if !found || value == "" {
		return Default, nil
	}
	n, err := strconv.Atoi(value)
	if !whole.MatchString(value) || err != nil || n > Most {
		return 0, fmt.Errorf("slots=%s in %s must be a whole number from 1 to %d; fix it there", value, c.File, Most)
	}
	return n, nil
}

// folder is the slots' folder, made when it isn't there.
func folder(env run.Env) (string, error) {
	state, err := env.StateDir()
	if err != nil {
		return "", err
	}
	dir := state + "/slots"
	if err := os.MkdirAll(dir+"/waiting", 0o777); err != nil {
		return "", fmt.Errorf("can't make %s for the build slots; check its permissions", dir)
	}
	return dir, nil
}

// Take waits for a slot, in line, and returns it. waiting, if given, is told once when there is none free, with the
// slots as they are and how many wait ahead. A caller that runs in a slot already (EnvName) gets that one back
// without waiting. When ctx ends, Take leaves the line and returns ctx's error.
func Take(ctx context.Context, env run.Env, r Request, waiting func(s Status, ahead int)) (*Slot, error) {
	limit, err := Limit(env)
	if err != nil {
		return nil, err
	}
	dir, err := folder(env)
	if err != nil {
		return nil, err
	}
	if n, ok := nestedIn(env, dir); ok {
		return &Slot{N: n, nested: true}, nil
	}
	me, err := join(env, dir, r)
	if err != nil {
		return nil, err
	}
	defer me.leave()
	told := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		slot, ahead, err := me.try(env, dir, limit)
		if err != nil || slot != nil {
			return slot, err
		}
		if !told && waiting != nil {
			told = true
			if status, err := Read(env); err == nil {
				waiting(status, ahead)
			}
		}
		if err := env.Clock.Sleep(ctx, poll); err != nil {
			return nil, err
		}
	}
}

// nestedIn says which slot the caller already runs in: the one EnvName names, when it is held.
func nestedIn(env run.Env, dir string) (int, bool) {
	value := env.Getenv(EnvName)
	if !whole.MatchString(value) {
		return 0, false
	}
	n, err := strconv.Atoi(value)
	if err != nil || n > Most {
		return 0, false
	}
	held, _, err := probe(slotFile(dir, n))
	return n, err == nil && held
}

func slotFile(dir string, n int) string { return dir + "/slot." + strconv.Itoa(n) }

// waiter is our place in line.
type waiter struct {
	file *os.File
	name string
	rec  Record
}

// join puts us in line: a file locked before anything is written in it, then named for its place.
func join(env run.Env, dir string, r Request) (*waiter, error) {
	since, err := env.Unix()
	if err != nil {
		return nil, err
	}
	n := seq.Add(1)
	pid := os.Getpid()
	line := dir + "/waiting/"
	fresh := fmt.Sprintf("%s.new-%d-%d", line, pid, n)
	cant := fmt.Errorf("can't write in %s, where the build slots' line is; check its permissions", line)
	f, err := os.OpenFile(fresh, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return nil, cant
	}
	rec := Record{Pid: pid, Who: r.Who, Train: r.Train, Command: r.Command, Dir: r.Dir, Since: since,
		Nanos: env.Clock.Now().UnixNano(), Seq: n}
	if got, err := lock(f, syscall.LOCK_EX); err != nil || !got {
		return nil, errors.Join(cant, f.Close(), os.Remove(fresh))
	}
	name := fmt.Sprintf("%s%d-%d-%d.json", line, rec.Nanos, pid, n)
	if err := write(f, rec); err != nil || os.Rename(fresh, name) != nil {
		return nil, errors.Join(cant, f.Close(), os.Remove(fresh))
	}
	return &waiter{file: f, name: name, rec: rec}, nil
}

// leave takes us out of the line: the file goes before its lock, so nobody takes it for a dead waiter's.
func (w *waiter) leave() {
	_ = os.Remove(w.name) // a file left behind is unlocked now, and the next to look removes it
	_ = w.file.Close()
}

// try takes a free slot, when every waiter ahead of us can have one too. It returns how many wait ahead.
func (w *waiter) try(env run.Env, dir string, limit int) (*Slot, int, error) {
	line, err := waiters(env, dir, true)
	if err != nil {
		return nil, 0, err
	}
	ahead := slices.IndexFunc(line, func(e entry) bool { return e.name == w.name })
	if ahead < 0 { // never, while we hold our file's lock
		ahead = len(line)
	}
	place := ahead
	for n := 1; n <= limit; n++ {
		f, err := os.OpenFile(slotFile(dir, n), os.O_RDWR|os.O_CREATE, 0o666)
		if err != nil {
			return nil, 0, fmt.Errorf("can't open %s, a build slot; check its permissions", slotFile(dir, n))
		}
		got, err := lock(f, syscall.LOCK_EX)
		if err != nil || !got {
			if closed := f.Close(); err == nil {
				err = closed
			}
			if err != nil {
				return nil, 0, fmt.Errorf("can't lock %s, a build slot: %w", slotFile(dir, n), err)
			}
			continue
		}
		if place > 0 { // free, but for a waiter ahead of us
			place--
			if err := f.Close(); err != nil {
				return nil, 0, err
			}
			continue
		}
		since, err := env.Unix()
		if err != nil {
			return nil, 0, errors.Join(err, f.Close())
		}
		me := w.rec
		me.Since = since
		if err := f.Truncate(0); err != nil {
			return nil, 0, errors.Join(err, f.Close())
		}
		if err := write(f, me); err != nil {
			return nil, 0, errors.Join(fmt.Errorf("can't write who holds %s", slotFile(dir, n)), f.Close())
		}
		return &Slot{N: n, file: f}, ahead, nil
	}
	return nil, ahead, nil
}

// entry is a live waiter.
type entry struct {
	name string
	rec  Record
}

// waiters are the live waiters, in their order. With clean, the files of dead ones are removed; else they are
// passed over, so that reading the line changes nothing.
func waiters(env run.Env, dir string, clean bool) ([]entry, error) {
	line := dir + "/waiting/"
	entries, err := os.ReadDir(line)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("can't read %s, the build slots' line; check its permissions", line)
	}
	var live []entry
	for _, e := range entries {
		name := line + e.Name()
		switch {
		case strings.HasPrefix(e.Name(), ".new-"):
			if !clean {
				continue
			}
			info, err := e.Info()
			if err != nil || env.Clock.Now().Sub(info.ModTime()) <= newGrace {
				continue
			}
			if held, _, err := probe(name); err == nil && !held {
				if err := remove(name); err != nil {
					return nil, err
				}
			}
		case waiterName.MatchString(e.Name()):
			held, text, err := probe(name)
			if err != nil {
				return nil, err
			}
			if !held {
				if !clean {
					continue
				}
				if err := remove(name); err != nil {
					return nil, err
				}
				continue
			}
			var rec Record
			if json.Unmarshal(text, &rec) == nil {
				live = append(live, entry{name: name, rec: rec})
			}
		}
	}
	slices.SortFunc(live, func(a, b entry) int {
		x, y := a.rec, b.rec
		switch {
		case x.Train != y.Train:
			if x.Train {
				return -1
			}
			return 1
		case x.Nanos != y.Nanos:
			return cmp.Compare(x.Nanos, y.Nanos)
		case x.Pid != y.Pid:
			return cmp.Compare(x.Pid, y.Pid)
		}
		return cmp.Compare(x.Seq, y.Seq)
	})
	return live, nil
}

func remove(name string) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("can't remove %s, which a process that ended left; check its permissions", name)
	}
	return nil
}

// Read returns the slots and the line as they are now: the slots up to the limit, and any above it that are still
// held (the limit went down), then the waiters in order. It changes nothing: the files of dead waiters stay until
// the next Take removes them.
func Read(env run.Env) (Status, error) {
	limit, err := Limit(env)
	if err != nil {
		return Status{}, err
	}
	now, err := env.Unix()
	if err != nil {
		return Status{}, err
	}
	state, err := env.StateDir()
	if err != nil {
		return Status{}, err
	}
	dir := state + "/slots"
	status := Status{Limit: limit, Now: now}
	numbers := []int{}
	for n := 1; n <= limit; n++ {
		numbers = append(numbers, n)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Status{}, fmt.Errorf("can't read %s, the build slots; check its permissions", dir)
	}
	for _, e := range entries {
		if m := slotName.FindStringSubmatch(e.Name()); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil && n > limit {
				numbers = append(numbers, n)
			}
		}
	}
	slices.Sort(numbers)
	for _, n := range numbers {
		held, text, err := probe(slotFile(dir, n))
		if err != nil {
			return Status{}, err
		}
		if !held && n > limit {
			continue
		}
		s := State{N: n, Free: !held}
		var rec Record
		if held && json.Unmarshal(text, &rec) == nil {
			s.Holder = &rec
		}
		status.Slots = append(status.Slots, s)
	}
	line, err := waiters(env, dir, false)
	if err != nil {
		return Status{}, err
	}
	for _, e := range line {
		status.Waiting = append(status.Waiting, e.rec)
	}
	return status, nil
}

// probe says whether someone holds a lock on the file, and if so, what is written in it. A file that isn't there is
// held by nobody.
func probe(name string) (held bool, text []byte, err error) {
	f, err := os.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, fmt.Errorf("can't read %s; check its permissions", name)
	}
	defer f.Close()
	got, err := lock(f, syscall.LOCK_SH)
	if err != nil {
		return false, nil, fmt.Errorf("can't lock %s: %w", name, err)
	}
	if got {
		return false, nil, nil // closing lets go
	}
	text, err = io.ReadAll(f)
	if err != nil {
		return true, nil, nil // held; who by can't be told
	}
	return true, text, nil
}

// lock tries to lock f without waiting. got is false when another holds it.
func lock(f *os.File, how int) (got bool, err error) {
	err = syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return false, nil
	}
	return false, err
}

// write puts a record into f, from its start, as one line.
func write(f *os.File, rec Record) error {
	text, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(append(text, '\n'), 0)
	return err
}
