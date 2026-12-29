package slots

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// With this set to a state folder, the test binary takes a slot there, says so, and holds it until its stdin ends.
const holderOf = "SLOTS_TEST_HOLDER"

func TestMain(m *testing.M) {
	if state := os.Getenv(holderOf); state != "" {
		os.Exit(hold(state))
	}
	os.Exit(m.Run())
}

func hold(state string) int {
	env := run.Env{Getenv: func(name string) string {
		return map[string]string{"XDG_STATE_HOME": state, "XDG_CONFIG_HOME": state + "/config"}[name]
	}, Clock: clock.Real()}
	slot, err := Take(context.Background(), env, Request{Who: "holder"}, nil)
	if err != nil {
		fmt.Println(err)
		return 1
	}
	fmt.Println("held", slot.N)
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

// box is a state and config folder of its own, and a clock that moves on by a millisecond each time it is read and
// only yields when it waits.
type box struct {
	dir string
	env run.Env
	set map[string]string
	mu  sync.Mutex
}

func newBox(t *testing.T) *box {
	t.Helper()
	b := &box{dir: t.TempDir()}
	b.set = map[string]string{"HOME": b.dir, "XDG_STATE_HOME": b.dir + "/state", "XDG_CONFIG_HOME": b.dir + "/config"}
	var ticks atomic.Int64
	start := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	b.env = run.Env{
		Getenv: func(name string) string {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.set[name]
		},
		Clock: clock.Clock{
			Now: func() time.Time { return start.Add(time.Duration(ticks.Add(1)) * time.Millisecond) },
			Sleep: func(ctx context.Context, d time.Duration) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Millisecond):
					return nil
				}
			},
		},
	}
	return b
}

func (b *box) setenv(name, value string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.set[name] = value
}

func (b *box) config(t *testing.T, text string) {
	t.Helper()
	if err := os.MkdirAll(b.dir+"/config/hopper", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.dir+"/config/hopper/config", []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

func (b *box) line() string { return b.dir + "/state/hopper/slots/waiting" }

func (b *box) take(t *testing.T, r Request) *Slot {
	t.Helper()
	slot, err := Take(t.Context(), b.env, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	return slot
}

func (b *box) read(t *testing.T) Status {
	t.Helper()
	status, err := Read(b.env)
	if err != nil {
		t.Fatal(err)
	}
	return status
}

func release(t *testing.T, slot *Slot) {
	t.Helper()
	if err := slot.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestLimit(t *testing.T) {
	b := newBox(t)
	if n, err := Limit(b.env); n != Default || err != nil {
		t.Errorf("no config: got %d, %v", n, err)
	}
	for text, want := range map[string]int{"owner=me\n": 3, "slots=\n": 3, "slots=5\n": 5, "slots=1\nslots=64\n": 64} {
		b.config(t, text)
		if n, err := Limit(b.env); n != want || err != nil {
			t.Errorf("%q: got %d, %v", text, n, err)
		}
	}
	for _, bad := range []string{"0", "abc", "65", "+1", " 3", "-2", "99999999999999999999"} {
		b.config(t, "slots="+bad+"\n")
		n, err := Limit(b.env)
		if err == nil || !strings.Contains(err.Error(), "slots="+bad+" in "+b.dir+"/config/hopper/config must be") {
			t.Errorf("%q: got %d, %v", bad, n, err)
		}
		if _, err := Take(t.Context(), b.env, Request{}, nil); err == nil {
			t.Errorf("%q: Take took a slot", bad)
		}
		if _, err := Read(b.env); err == nil {
			t.Errorf("%q: Read had no error", bad)
		}
	}
}

func TestTakeAndRelease(t *testing.T) {
	b := newBox(t)
	b.setenv("HOPPER_NOW", "1000")
	if s := b.read(t); s.Limit != 3 || len(s.Slots) != 3 || s.InUse() != 0 || len(s.Waiting) != 0 || s.Now != 1000 {
		t.Errorf("before anything: %+v", s)
	}
	slot := b.take(t, Request{Who: "lane-2", Command: "make test", Dir: "/work"})
	if slot.N != 1 || slot.Nested() {
		t.Errorf("got slot %d, nested %v", slot.N, slot.Nested())
	}
	s := b.read(t)
	if s.InUse() != 1 || s.Slots[0].Free || s.Slots[0].Holder == nil || !s.Slots[1].Free {
		t.Fatalf("held: %+v", s)
	}
	h := *s.Slots[0].Holder
	if h.Pid != os.Getpid() || h.Who != "lane-2" || h.Command != "make test" || h.Dir != "/work" || h.Since != 1000 || h.Train {
		t.Errorf("holder: %+v", h)
	}
	if entries, err := os.ReadDir(b.line()); err != nil || len(entries) != 0 {
		t.Errorf("the line after taking: %v, %v", entries, err)
	}
	second := b.take(t, Request{})
	if second.N != 2 {
		t.Errorf("the second got slot %d", second.N)
	}
	release(t, slot)
	release(t, slot) // twice is nothing
	if s := b.read(t); s.InUse() != 1 || !s.Slots[0].Free || s.Slots[1].Free {
		t.Errorf("after release: %+v", s)
	}
	release(t, second)
}

func TestTheLimitHoldsUnderParallelCallers(t *testing.T) {
	b := newBox(t)
	var holding, most atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Go(func() {
			slot, err := Take(t.Context(), b.env, Request{Who: fmt.Sprint("caller-", i)}, nil)
			if err != nil {
				errs <- err
				return
			}
			now := holding.Add(1)
			for {
				was := most.Load()
				if now <= was || most.CompareAndSwap(was, now) {
					break
				}
			}
			time.Sleep(2 * time.Millisecond)
			holding.Add(-1)
			errs <- slot.Release()
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if most.Load() > 3 || most.Load() < 1 {
		t.Errorf("at most %d held at once", most.Load())
	}
	if s := b.read(t); s.InUse() != 0 || len(s.Waiting) != 0 {
		t.Errorf("after all: %+v", s)
	}
}

// waitFor takes a slot in the background, and returns when it waits in line.
func waitFor(t *testing.T, b *box, ctx context.Context, r Request) chan *Slot {
	t.Helper()
	got := make(chan *Slot, 1)
	joined := make(chan struct{})
	go func() {
		slot, err := Take(ctx, b.env, r, func(s Status, ahead int) { close(joined) })
		if err != nil {
			t.Error(err)
		}
		got <- slot
	}()
	select {
	case <-joined:
	case slot := <-got:
		t.Fatalf("%s didn't wait: %+v", r.Who, slot)
	}
	return got
}

func TestTrainsGoFirst(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=1\n")
	first := b.take(t, Request{Who: "lane-1"})
	lane := waitFor(t, b, t.Context(), Request{Who: "lane-2"})
	train := waitFor(t, b, t.Context(), Request{Who: "train o/app 1", Train: true})
	s := b.read(t)
	if len(s.Waiting) != 2 || s.Waiting[0].Who != "train o/app 1" || s.Waiting[1].Who != "lane-2" {
		t.Fatalf("the line: %+v", s.Waiting)
	}
	release(t, first)
	slot := <-train
	if slot.N != 1 {
		t.Errorf("the train got slot %d", slot.N)
	}
	select {
	case got := <-lane:
		t.Fatalf("the lane got a slot while the train held it: %+v", got)
	default:
	}
	release(t, slot)
	release(t, <-lane)
}

func TestTheOrderOfTheLine(t *testing.T) {
	b := newBox(t)
	for _, w := range []Record{
		{Pid: 3, Nanos: 5, Seq: 1, Who: "c"}, {Pid: 2, Nanos: 5, Seq: 2, Who: "b2"}, {Pid: 2, Nanos: 5, Seq: 1, Who: "b1"},
		{Pid: 9, Nanos: 1, Seq: 1, Who: "a"}, {Pid: 9, Nanos: 9, Seq: 1, Who: "train", Train: true},
	} {
		joinAs(t, b, w)
	}
	var order []string
	for _, w := range b.read(t).Waiting {
		order = append(order, w.Who)
	}
	if strings.Join(order, " ") != "train a b1 b2 c" {
		t.Errorf("got %v", order)
	}
}

// joinAs puts a live waiter with that record in line, held until the test ends.
func joinAs(t *testing.T, b *box, rec Record) {
	t.Helper()
	if err := os.MkdirAll(b.line(), 0o777); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(fmt.Sprintf("%s/%d-%d-%d.json", b.line(), rec.Nanos, rec.Pid, rec.Seq))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if got, err := lock(f, syscall.LOCK_EX); !got || err != nil {
		t.Fatal(got, err)
	}
	if err := write(f, rec); err != nil {
		t.Fatal(err)
	}
}

func TestADeadHolderFreesItsSlot(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=1\n")
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), holderOf+"="+b.dir+"/state")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "held 1\n" {
		t.Fatalf("the holder said %q, %v", line, err)
	}
	s := b.read(t)
	if s.InUse() != 1 || s.Slots[0].Holder == nil || s.Slots[0].Holder.Pid != cmd.Process.Pid {
		t.Fatalf("while it holds: %+v", s)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if s := b.read(t); s.InUse() != 0 {
		t.Errorf("after kill -9: %+v", s)
	}
	release(t, b.take(t, Request{}))
}

func TestDeadWaitersLeaveTheLine(t *testing.T) {
	b := newBox(t)
	if err := os.MkdirAll(b.line(), 0o777); err != nil {
		t.Fatal(err)
	}
	dead := b.line() + "/1-99999-1.json"
	fresh := b.line() + "/.new-99999-2"
	old := b.line() + "/.new-99999-3"
	other := b.line() + "/notes.txt"
	for _, name := range []string{dead, fresh, old, other} {
		if err := os.WriteFile(name, []byte(`{"pid": 99999}`), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	now := b.env.Clock.Now()
	if err := os.Chtimes(fresh, now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(old, now.Add(-2*time.Minute), now.Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if s := b.read(t); len(s.Waiting) != 0 {
		t.Errorf("the line: %+v", s.Waiting)
	}
	// Reading changes nothing; the next Take clears up.
	for _, name := range []string{dead, fresh, old, other} {
		if _, err := os.Stat(name); err != nil {
			t.Errorf("Read removed %s", name)
		}
	}
	release(t, b.take(t, Request{}))
	for name, want := range map[string]bool{dead: false, fresh: true, old: false, other: true} {
		if _, err := os.Stat(name); (err == nil) != want {
			t.Errorf("%s there: %v, want %v", name, err == nil, want)
		}
	}
	// A waiter's own file that isn't JSON yet is passed over.
	joinAs(t, b, Record{Pid: 1, Nanos: 2, Seq: 3})
	if err := os.WriteFile(b.line()+"/2-1-3.json", []byte("{"), 0o666); err != nil {
		t.Fatal(err)
	}
	if s := b.read(t); len(s.Waiting) != 0 {
		t.Errorf("a half-written record: %+v", s.Waiting)
	}
}

func TestWaitingCanBeCancelled(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=1\n")
	first := b.take(t, Request{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := Take(ctx, b.env, Request{Who: "lane-2"}, func(s Status, ahead int) {
			if s.InUse() != 1 || ahead != 0 || len(s.Waiting) != 1 {
				t.Errorf("told %+v, %d ahead", s, ahead)
			}
			cancel()
		})
		done <- err
	}()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if entries, err := os.ReadDir(b.line()); err != nil || len(entries) != 0 {
		t.Errorf("the line after cancelling: %v, %v", entries, err)
	}
	if _, err := Take(ctx, b.env, Request{}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("an ended context: %v", err)
	}
	release(t, first)
}

func TestAWaiterBehindOthersLetsThemGoFirst(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=1\n")
	joinAs(t, b, Record{Pid: 1, Nanos: 1, Seq: 1, Who: "ahead"}) // alive, and never takes it
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	var ahead int
	_, err := Take(ctx, b.env, Request{Who: "behind"}, func(s Status, n int) { ahead = n })
	if !errors.Is(err, context.DeadlineExceeded) || ahead != 1 {
		t.Errorf("got %v with %d ahead", err, ahead)
	}
	if s := b.read(t); s.InUse() != 0 {
		t.Errorf("a slot was taken: %+v", s)
	}
}

func TestANestedRunKeepsItsSlot(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=1\n")
	outer := b.take(t, Request{})
	b.setenv(EnvName, "1")
	inner := b.take(t, Request{})
	if inner.N != 1 || !inner.Nested() {
		t.Errorf("got slot %d, nested %v", inner.N, inner.Nested())
	}
	release(t, inner)
	if s := b.read(t); s.InUse() != 1 {
		t.Errorf("the nested release let go: %+v", s)
	}
	release(t, outer)
	// Without a holder, or with a value that names no slot, it is no nested run.
	for _, value := range []string{"1", "0", "../x", "2", "65", "01"} {
		b.setenv(EnvName, value)
		slot := b.take(t, Request{})
		if slot.Nested() || slot.N != 1 {
			t.Errorf("%q: got slot %d, nested %v", value, slot.N, slot.Nested())
		}
		release(t, slot)
	}
}

func TestSlotsAboveTheLimit(t *testing.T) {
	b := newBox(t)
	b.config(t, "slots=3\n")
	one, two, three := b.take(t, Request{}), b.take(t, Request{Who: "two"}), b.take(t, Request{})
	release(t, three)
	b.config(t, "slots=1\n")
	s := b.read(t)
	if s.Limit != 1 || len(s.Slots) != 2 || s.Slots[1].N != 2 || s.Slots[1].Free || s.Slots[1].Holder.Who != "two" {
		t.Errorf("got %+v", s)
	}
	release(t, one)
	release(t, two)
	if s := b.read(t); len(s.Slots) != 1 {
		t.Errorf("after: %+v", s)
	}
}

func TestAHolderStillWriting(t *testing.T) {
	b := newBox(t)
	if err := os.MkdirAll(b.dir+"/state/hopper/slots", 0o777); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(b.dir + "/state/hopper/slots/slot.2")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got, err := lock(f, syscall.LOCK_EX); !got || err != nil {
		t.Fatal(got, err)
	}
	s := b.read(t)
	if s.Slots[1].Free || s.Slots[1].Holder != nil || s.InUse() != 1 {
		t.Errorf("got %+v", s)
	}
}

func TestAStateFolderThatCantBeWritten(t *testing.T) {
	b := newBox(t)
	if err := os.WriteFile(b.dir+"/file", nil, 0o666); err != nil {
		t.Fatal(err)
	}
	b.setenv("XDG_STATE_HOME", b.dir+"/file")
	if _, err := Take(t.Context(), b.env, Request{}, nil); err == nil || !strings.Contains(err.Error(), "can't make") {
		t.Errorf("Take: %v", err)
	}
	if _, err := Read(b.env); err == nil || !strings.Contains(err.Error(), "can't read") {
		t.Errorf("Read: %v", err)
	}
	b.setenv("XDG_STATE_HOME", "")
	b.setenv("HOME", "")
	if _, err := Take(t.Context(), b.env, Request{}, nil); err == nil {
		t.Error("Take without HOME")
	}
	if _, err := Read(b.env); err == nil {
		t.Error("Read without HOME")
	}
}

func TestABadNow(t *testing.T) {
	b := newBox(t)
	b.setenv("HOPPER_NOW", "soon")
	if _, err := Take(t.Context(), b.env, Request{}, nil); err == nil {
		t.Error("Take")
	}
	if _, err := Read(b.env); err == nil {
		t.Error("Read")
	}
}

func TestALineThatCantBeWritten(t *testing.T) {
	b := newBox(t)
	if err := os.MkdirAll(b.line(), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.line()+"/1-99999-1.json", nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(b.line(), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(b.line(), 0o777) })
	if _, err := Take(t.Context(), b.env, Request{}, nil); err == nil || !strings.Contains(err.Error(), "can't write in") {
		t.Errorf("Take: %v", err)
	}
	if s, err := Read(b.env); err != nil || len(s.Waiting) != 0 { // it removes nothing, so it can read
		t.Errorf("Read: %+v, %v", s, err)
	}
	if err := os.Chmod(b.line(), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.line()+"/.new-99999-9", nil, 0o666); err != nil {
		t.Fatal(err)
	}
	old := b.env.Clock.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(b.line()+"/.new-99999-9", old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(b.line(), 0o555); err != nil {
		t.Fatal(err)
	}
	if _, err := waiters(b.env, b.dir+"/state/hopper/slots", true); err == nil || !strings.Contains(err.Error(), "can't remove") {
		t.Errorf("clearing up: %v", err)
	}
	if err := os.Chmod(b.line(), 0o333); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(b.env); err == nil || !strings.Contains(err.Error(), "can't read") {
		t.Errorf("Read of a line that can't be listed: %v", err)
	}
}

func TestASlotThatCantBeOpened(t *testing.T) {
	b := newBox(t)
	if err := os.MkdirAll(b.dir+"/state/hopper/slots/slot.1", 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Take(t.Context(), b.env, Request{}, nil); err == nil || !strings.Contains(err.Error(), "can't open") {
		t.Errorf("Take: %v", err)
	}
	if entries, err := os.ReadDir(b.line()); err != nil || len(entries) != 0 {
		t.Errorf("the line after: %v, %v", entries, err)
	}
}
