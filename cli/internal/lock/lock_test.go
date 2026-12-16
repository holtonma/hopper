package lock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
)

const gone = "999999999" // above every system's largest pid

// fake is a clock that doesn't wait. step runs at each sleep, with the time slept before it.
func fake(step func(slept time.Duration)) (clock.Clock, *time.Duration) {
	slept := new(time.Duration)
	return clock.Clock{
		Now: func() time.Time { return time.Unix(0, 0).Add(*slept) },
		Sleep: func(ctx context.Context, d time.Duration) error {
			if step != nil {
				step(*slept)
			}
			*slept += d
			return ctx.Err()
		},
	}, slept
}

func mark(t *testing.T, dir, pid string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "pid."+pid)
	if err := os.WriteFile(name, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	return name
}

func marks(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// held checks that the lock is ours alone, lets go of it, and checks that nothing is left.
func held(t *testing.T, l *Lock, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("Take = %v", err)
	}
	if got, want := marks(t, l.dir), []string{"pid." + strconv.Itoa(os.Getpid())}; !slices.Equal(got, want) {
		t.Errorf("marks = %q, want %q", got, want)
	}
	if err := l.Drop(); err != nil {
		t.Errorf("Drop = %v", err)
	}
	if _, err := os.Stat(l.dir); !missing(err) {
		t.Errorf("the folder is left: %v", err)
	}
}

func TestFresh(t *testing.T) {
	c, slept := fake(nil)
	l, err := Take(t.Context(), c, filepath.Join(t.TempDir(), "l"), time.Second)
	if err == nil && l.How() != "fresh" {
		t.Errorf("How = %q, want fresh", l.How())
	}
	held(t, l, err)
	if *slept != 0 {
		t.Errorf("a free lock took %s", *slept)
	}
}

func TestALiveHolderKeepsIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	theirs := mark(t, dir, strconv.Itoa(os.Getppid()))
	c, slept := fake(nil)
	if _, err := Take(t.Context(), c, dir, 9*time.Second); !errors.Is(err, ErrHeld) {
		t.Errorf("Take = %v, want ErrHeld", err)
	}
	if *slept < 9*time.Second || *slept > 10*time.Second {
		t.Errorf("gave up after %s, want 9s", *slept)
	}
	if got := marks(t, dir); !slices.Equal(got, []string{filepath.Base(theirs)}) {
		t.Errorf("marks = %q: the holder's must stay, and ours go", got)
	}
}

func TestWaitsForALiveHolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	theirs := mark(t, dir, strconv.Itoa(os.Getppid()))
	c, _ := fake(func(slept time.Duration) {
		if slept > time.Second {
			_ = os.Remove(theirs)
			_ = os.Remove(dir)
		}
	})
	l, err := Take(t.Context(), c, dir, 9*time.Second)
	held(t, l, err)
}

func TestTakesOverFromADeadHolder(t *testing.T) {
	for _, pid := range []string{gone, "x", "0", "-1"} {
		dir := filepath.Join(t.TempDir(), "l")
		mark(t, dir, pid)
		c, slept := fake(nil)
		l, err := Take(t.Context(), c, dir, time.Second)
		if err == nil && l.How() != "dead" {
			t.Errorf("pid.%s: How = %q, want dead", pid, l.How())
		}
		held(t, l, err)
		if *slept != 0 {
			t.Errorf("pid.%s: took %s, want no wait", pid, *slept)
		}
	}
}

func TestAMarkOfAnEarlierProcessWithOurPid(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	mark(t, dir, strconv.Itoa(os.Getpid()))
	c, _ := fake(nil)
	l, err := Take(t.Context(), c, dir, 9*time.Second)
	held(t, l, err)
}

func TestAnAbandonedFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	c, slept := fake(nil)
	l, err := Take(t.Context(), c, dir, 9*time.Second)
	if err == nil && l.How() != "abandoned" {
		t.Errorf("How = %q, want abandoned", l.How())
	}
	held(t, l, err)
	if *slept < abandoned || *slept > abandoned+time.Second {
		t.Errorf("took an empty folder after %s, want %s: its maker may still be writing its mark", *slept, abandoned)
	}
}

// Another process marks the same folder as we do, as when its mkdir also reported success (#51):
// we see it, take back only our own mark, and leave its lock alone.
func TestBothBackOff(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	l := &Lock{dir: dir, mark: mark(t, dir, strconv.Itoa(os.Getpid()))}
	theirs := mark(t, dir, strconv.Itoa(os.Getppid()))
	if who, err := l.others(); who != live || err != nil {
		t.Errorf("others = %v, %v, want live", who, err)
	}
	for range 2 { // the second time without our mark
		if err := l.clear(); err != nil {
			t.Errorf("clear = %v", err)
		}
		if got := marks(t, dir); !slices.Equal(got, []string{filepath.Base(theirs)}) {
			t.Errorf("marks = %q: only ours may go", got)
		}
	}
}

func TestUnwritable(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	c, _ := fake(nil)
	for _, dir := range []string{filepath.Join(root, "missing", "l"), filepath.Join(file, "l"), file} {
		if _, err := Take(t.Context(), c, dir, 9*time.Second); !errors.Is(err, ErrUnwritable) {
			t.Errorf("Take(%s) = %v, want ErrUnwritable", dir, err)
		}
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("a file in the lock's place must stay: %v", err)
	}
}

func TestStopsWithItsContext(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	mark(t, dir, strconv.Itoa(os.Getppid()))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Take(ctx, clock.Real(), dir, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("Take = %v, want the context's error", err)
	}
	// The process may take locks again.
	l, err := Take(t.Context(), clock.Real(), dir+"2", time.Second)
	held(t, l, err)
}

func TestOneGoroutineAtATime(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	var wg sync.WaitGroup
	inside := 0
	for range 20 {
		wg.Go(func() {
			l, err := Take(t.Context(), clock.Real(), dir, time.Minute)
			if err != nil {
				t.Errorf("Take = %v", err)
				return
			}
			inside++ // the race detector sees two at once
			if err := l.Drop(); err != nil {
				t.Errorf("Drop = %v", err)
			}
		})
	}
	wg.Wait()
	if inside != 20 {
		t.Errorf("%d had the lock, want 20", inside)
	}
}

// during runs step the first time the folder is made, before our mark is in it.
func during(t *testing.T, step func()) {
	first := true
	made = func() {
		if first {
			first = false
			step()
		}
	}
	t.Cleanup(func() { made = func() {} })
}

// A lock that was cleared, and taken by another, between our making the folder and our mark (#27).
func TestAnotherProcessMarksTheFolderWeMade(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	var theirs string
	during(t, func() { theirs = mark(t, dir, strconv.Itoa(os.Getppid())) })
	sawTheirs := false
	c, _ := fake(func(slept time.Duration) {
		if got := marks(t, filepath.Dir(dir)); slept == 0 && len(got) == 1 {
			sawTheirs = slices.Equal(marks(t, dir), []string{filepath.Base(theirs)})
		}
		if slept > time.Second {
			_ = os.Remove(theirs)
			_ = os.Remove(dir)
		}
	})
	l, err := Take(t.Context(), c, dir, 9*time.Second)
	held(t, l, err)
	if !sawTheirs {
		t.Error("we must take back our mark, and leave theirs, before waiting")
	}
}

func TestAWaiterClearsTheFolderBeforeOurMark(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	during(t, func() {
		if err := os.Remove(dir); err != nil {
			t.Error(err)
		}
	})
	c, _ := fake(nil)
	l, err := Take(t.Context(), c, dir, time.Second)
	held(t, l, err)
}

func TestNoPermission(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write anywhere")
	}
	c, _ := fake(nil)
	// Folders that can be made, and not written in.
	dir := filepath.Join(t.TempDir(), "l")
	tries := 0
	made = func() {
		tries++
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { made = func() {} })
	if _, err := Take(t.Context(), c, dir, 9*time.Second); !errors.Is(err, ErrUnwritable) || tries != maxFailed {
		t.Errorf("Take = %v after %d tries, want ErrUnwritable after %d", err, tries, maxFailed)
	}
	if _, err := os.Stat(dir); !missing(err) {
		t.Errorf("the folder is left: %v", err)
	}
	made = func() {}

	// A dead holder's mark that can't be deleted, and marks that can't be listed.
	mark(t, dir, gone)
	for _, mode := range []os.FileMode{0o500, 0o300} {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := Take(t.Context(), c, dir, 9*time.Second); !errors.Is(err, ErrUnwritable) {
			t.Errorf("Take in a folder with mode %o = %v, want ErrUnwritable", mode, err)
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

// hopper wake run writes events while it holds its own lock.
func TestAnotherLockWhileOneIsHeld(t *testing.T) {
	dir := t.TempDir()
	first, err := Take(t.Context(), clock.Real(), filepath.Join(dir, "a"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Take(t.Context(), clock.Real(), filepath.Join(dir, "b"), time.Second)
	held(t, second, err)
	held(t, first, nil)
}

// A .. after a link is the parent of where the link leads: the mark goes into the folder that was made.
func TestAParentAfterALink(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/far/away", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"/far/away", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	l, err := Take(t.Context(), clock.Real(), dir+"/link/../x.lock", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got := marks(t, dir+"/far/x.lock"); len(got) != 1 {
		t.Errorf("marks %q, want ours", got)
	}
	held(t, l, nil)
}
