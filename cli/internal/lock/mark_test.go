package lock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// A folder that holds a repo's lane records: they stay, and so does the folder.
func TestMarkLeavesOtherFilesAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "o", "app.lock")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "1.json"), []byte("{}\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	mark(t, dir, gone) // a dead holder's
	c, slept := fake(nil)
	l, err := Mark(t.Context(), c, dir, time.Second)
	if err != nil {
		t.Fatalf("Mark = %v", err)
	}
	want := []string{"1.json", "pid." + strconv.Itoa(os.Getpid()), "sub"}
	if got := marks(t, dir); !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
	if err := l.Drop(); err != nil {
		t.Errorf("Drop = %v", err)
	}
	if got := marks(t, dir); !slices.Equal(got, []string{"1.json", "sub"}) {
		t.Errorf("after Drop: %q", got)
	}
	if *slept != 0 {
		t.Errorf("took %s, want no wait", *slept)
	}
}

func TestMarkMakesTheFolderAndRemovesItWhenEmpty(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b.lock")
	c, _ := fake(nil)
	l, err := Mark(t.Context(), c, dir, time.Second)
	held(t, l, err)
}

func TestMarkWaitsForALiveHolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	theirs := mark(t, dir, strconv.Itoa(os.Getppid()))
	c, slept := fake(nil)
	if _, err := Mark(t.Context(), c, dir, 2*time.Second); !errors.Is(err, ErrHeld) {
		t.Errorf("Mark = %v, want ErrHeld", err)
	}
	if *slept < 2*time.Second || *slept > 3*time.Second {
		t.Errorf("gave up after %s, want 2s", *slept)
	}
	if got := marks(t, dir); !slices.Equal(got, []string{filepath.Base(theirs)}) {
		t.Errorf("marks = %q: the holder's must stay, and ours go", got)
	}
	c, _ = fake(func(time.Duration) { _ = os.Remove(theirs) })
	l, err := Mark(t.Context(), c, dir, 2*time.Second)
	held(t, l, err)
}

func TestMarkWhereNoneCanBeMade(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	c, _ := fake(nil)
	if _, err := Mark(t.Context(), c, filepath.Join(file, "l"), time.Minute); !errors.Is(err, ErrUnwritable) {
		t.Errorf("Mark = %v, want ErrUnwritable", err)
	}
	// A folder that can't be written in.
	if os.Getuid() == 0 {
		return
	}
	dir := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	if _, err := Mark(t.Context(), c, dir, time.Minute); !errors.Is(err, ErrUnwritable) {
		t.Errorf("Mark in a read-only folder = %v, want ErrUnwritable", err)
	}
}

func TestMarkStopsWithItsContext(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	mark(t, dir, strconv.Itoa(os.Getppid()))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c, _ := fake(nil)
	if _, err := Mark(ctx, c, dir, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("Mark = %v, want context.Canceled", err)
	}
}

// Its holder lets go after we made sure that the folder is there, and takes it with it: more often than
// the failures that count as a folder nobody can write in.
func TestMarkWhenTheFolderGoesAway(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "l")
	times := 0
	made = func() {
		if times++; times <= maxFailed+1 {
			if err := os.Remove(dir); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { made = func() {} })
	c, _ := fake(nil)
	l, err := Mark(t.Context(), c, dir, time.Minute)
	held(t, l, err)
	if times != maxFailed+2 {
		t.Errorf("made the folder %d times, want %d", times, maxFailed+2)
	}
}
