package overview

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/rex"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/screens"
)

var start = time.Date(2026, 12, 29, 14, 5, 0, 0, time.UTC)

// recorder stands in for proc.Run: it answers each command from testdata/, and keeps what ran.
type recorder struct {
	mu   sync.Mutex
	ran  []proc.Cmd
	fail map[string]string // the first argument, to what the command says when it fails
}

func record(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{fail: map[string]string{}}
	old := runCmd
	t.Cleanup(func() { runCmd = old })
	runCmd = func(_ context.Context, c proc.Cmd) ([]byte, error) {
		r.mu.Lock()
		r.ran = append(r.ran, c)
		said, fails := r.fail[c.Args[0]]
		r.mu.Unlock()
		if fails {
			_, _ = c.Stderr.Write([]byte("hopper: building\nhopper: " + said + "\n"))
			return nil, errors.New("exit status 1")
		}
		name := map[string]string{"map": "map.json", "list": "list.json", "board-pulls": "pulls.json"}[c.Args[0]]
		return os.ReadFile(filepath.Join("..", "screens", "testdata", name))
	}
	return r
}

func (r *recorder) args() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.ran {
		out = append(out, strings.Join(c.Args, " "))
	}
	return out
}

// screen stands in for the terminal: it keeps the last frame.
type screen struct {
	mu       sync.Mutex
	last     screens.Frame
	frames   int
	forgot   int
	restored int
	drawErr  error
	sizeErr  error
}

func (s *screen) Size() (int, int, error) { return 80, 24, s.sizeErr }
func (s *screen) Draw(f screens.Frame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last, s.frames = f, s.frames+1
	return s.drawErr
}
func (s *screen) Forget()  { s.forgot++ }
func (s *screen) Restore() { s.restored++ }
func (s *screen) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.last.Lines, "\n")
}

// fakeClock is a clock that the test moves.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) clock() clock.Clock {
	return clock.Clock{
		Now: func() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now },
		Sleep: func(ctx context.Context, _ time.Duration) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}
}

func (c *fakeClock) add(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

// rig runs the board's loop with fakes, until the test says stop.
type rig struct {
	t      *testing.T
	b      *board
	s      *screen
	rec    *recorder
	clk    *fakeClock
	keys   chan screens.Key
	resize chan os.Signal
	tick   chan time.Time
	done   chan [2]any
	got    chan job
}

func newRig(t *testing.T, s *screen) *rig {
	t.Helper()
	g := &rig{t: t, s: s, rec: record(t), clk: &fakeClock{now: start}, keys: make(chan screens.Key),
		resize: make(chan os.Signal), tick: make(chan time.Time), done: make(chan [2]any, 1), got: make(chan job, 100)}
	env := run.Env{Getenv: func(string) string { return "" }, Stderr: &bytes.Buffer{}, Clock: g.clk.clock()}
	g.b = newBoard(env, rex.Place{}, s.Restore)
	g.b.onResult = func(j job) { g.got <- j }
	go func() {
		code, message := g.b.loop(t.Context(), s, g.keys, g.resize, g.tick)
		g.done <- [2]any{code, message}
	}()
	return g
}

// until waits for the screen to show a text.
func (g *rig) until(want string) {
	g.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(g.s.text(), want) {
		if time.Now().After(deadline) {
			g.t.Fatalf("the screen never showed %q:\n%s", want, g.s.text())
		}
		time.Sleep(time.Millisecond)
	}
}

func (g *rig) press(k screens.Key) { g.keys <- k }

// results waits for n results to be kept.
func (g *rig) results(n int) {
	g.t.Helper()
	for range n {
		select {
		case <-g.got:
		case <-time.After(10 * time.Second):
			g.t.Fatal("a result never came")
		}
	}
}

func (g *rig) end() (int, string) {
	g.t.Helper()
	select {
	case got := <-g.done:
		return got[0].(int), got[1].(string)
	case <-time.After(10 * time.Second):
		g.t.Fatal("the board didn't end")
	}
	return 0, ""
}

// The board runs only the commands in allowed, and each only when the plan says: the map and the list at the
// start, a repo's pull requests when it opens (but not again within a minute), everything on r, the map
// every minute and the list every five.
func TestAllowedCommands(t *testing.T) {
	g := newRig(t, &screen{})
	g.results(2)
	g.until("Pick a payment provider")
	g.press(screens.Key{Name: screens.KeyDown})
	g.press(screens.Key{Name: screens.KeyEnter})
	g.results(1)
	g.until("Pull requests (4), read 14:05")
	g.press(screens.Key{Name: screens.KeyEsc})
	g.press(screens.Key{Name: screens.KeyEnter}) // within the minute: kept
	g.press(screens.Key{Rune: 'r'})
	g.results(3)
	g.tick <- g.clk.add(30 * time.Second) // nothing is due
	g.tick <- g.clk.add(31 * time.Second) // the map
	g.results(1)
	g.tick <- g.clk.add(5 * time.Minute) // the map and the list
	g.results(2)
	g.resize <- os.Interrupt
	g.press(screens.Key{Rune: 'q'})
	if code, message := g.end(); code != run.OK || message != "" {
		t.Errorf("q ended it with %d, %q", code, message)
	}
	snap, items, pulls := "map --json --board-max-age 55", "list --all --json", "board-pulls example/shop"
	got := g.rec.args()
	want := []string{snap, items, pulls, snap, items, pulls, snap, snap, items}
	if slices.Sort(got); !slices.Equal(got, sorted(want)) {
		t.Errorf("ran %q, want %q", got, want)
	}
	for _, c := range g.rec.ran {
		if c.Name != "hopper" || !c.Self || c.Path != "" || c.Stdin != nil || c.Dir != "" || c.Env != nil || c.Timeout <= 0 {
			t.Errorf("ran %+v: only hopper itself, with a time limit", c)
		}
		if !slices.ContainsFunc(lists(), func(l []string) bool { return slices.Equal(l, c.Args) }) {
			t.Errorf("ran %q, which allowed doesn't list", c.Args)
		}
	}
	if g.s.forgot != 1 {
		t.Errorf("a resize redrew %d times", g.s.forgot)
	}
}

func sorted(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return out
}

// lists are every argument list allowed gives, for the repos of the test data.
func lists() [][]string {
	var out [][]string
	for _, j := range []job{{kind: snapshotKind}, {kind: itemsKind}, {kind: pullsKind, repo: "example/shop"}, {kind: pullsKind, repo: "example/blog"}} {
		args, _ := allowed(j.kind, j.repo)
		out = append(out, args)
	}
	return out
}

func TestAllowed(t *testing.T) {
	want := [][]string{{"map", "--json", "--board-max-age", "55"}, {"list", "--all", "--json"}, {"board-pulls", "example/shop"}, {"board-pulls", "example/blog"}}
	if got := lists(); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("allowed = %q", got)
	}
	for _, repo := range []string{"", "-x/y", "o", "o/a b", "o/a;rm"} {
		if args, err := allowed(pullsKind, repo); err == nil {
			t.Errorf("allowed(%q) = %q", repo, args)
		}
	}
	if _, err := allowed(kind(9), ""); err == nil {
		t.Error("an unknown kind is allowed")
	}
	if _, err := fetch(t.Context(), runCmd, pullsKind, "-o/x"); err == nil {
		t.Error("fetch takes an option for a repo")
	}
}

// What couldn't be read is said, and the last data stays; a fetch that fails says what the command said last.
func TestFailures(t *testing.T) {
	g := newRig(t, &screen{})
	g.until("Pick a payment provider")
	g.rec.mu.Lock()
	g.rec.fail["map"] = "can't read the board. Check: hopper doctor."
	g.rec.fail["list"] = "x"
	g.rec.mu.Unlock()
	g.press(screens.Key{Rune: 'r'})
	g.results(4)
	g.until("Couldn't read the map at 14:05: can't read the board. Check: hopper doctor. Sho…")
	g.until("Pick a payment provider")
	g.rec.mu.Lock()
	delete(g.rec.fail, "map")
	g.rec.fail["board-pulls"] = "y"
	g.rec.mu.Unlock()
	g.press(screens.Key{Name: screens.KeyDown})
	g.press(screens.Key{Name: screens.KeyEnter})
	g.results(1)
	g.press(screens.Key{Rune: 'r'})
	g.results(3)
	g.until("Couldn't read the items at 14:05: x. Showing what was read at 14:05.")
	g.rec.mu.Lock()
	delete(g.rec.fail, "list")
	g.rec.mu.Unlock()
	g.press(screens.Key{Rune: 'r'})
	g.results(3)
	g.until("Couldn't read the pull requests at 14:05: y. Showing nothing yet.")
	g.press(screens.Key{Name: screens.KeyCtrlC})
	g.end()

	old := runCmd
	defer func() { runCmd = old }()
	runCmd = func(context.Context, proc.Cmd) ([]byte, error) {
		return nil, errors.New("hopper didn't finish in 1m30s.")
	}
	if _, err := fetch(t.Context(), runCmd, snapshotKind, ""); err == nil || err.Error() != "hopper didn't finish in 1m30s" {
		t.Errorf("without a word on stderr: %v", err)
	}
	runCmd = func(context.Context, proc.Cmd) ([]byte, error) { return []byte("nope"), nil }
	b := newBoard(run.Env{Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, func() {})
	for _, k := range []kind{snapshotKind, itemsKind, pullsKind} {
		out, err := fetch(t.Context(), runCmd, k, "o/a")
		b.got(result{job: job{kind: k, repo: "o/a"}, out: out, err: err, at: start})
	}
	if text := strings.Join(b.app.Draw(80, 24).Lines, "\n"); !strings.Contains(text, "hopper map --json printed something that isn't") {
		t.Errorf("output that isn't JSON:\n%s", text)
	}
}

func TestDrawFails(t *testing.T) {
	g := newRig(t, &screen{drawErr: errors.New("gone"), sizeErr: errors.New("no size")})
	if code, message := g.end(); code != run.Error || !strings.Contains(message, "couldn't draw the board (gone)") {
		t.Errorf("got %d, %q", code, message)
	}
}

func TestEnds(t *testing.T) {
	g := newRig(t, &screen{})
	close(g.keys)
	if code, _ := g.end(); code != run.OK {
		t.Errorf("the end of the keys: %d", code)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := &screen{}
	b := newBoard(run.Env{Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, s.Restore)
	record(t)
	if code, _ := b.loop(ctx, s, nil, nil, nil); code != run.OK {
		t.Errorf("a signal: %d", code)
	}
}

func TestTicks(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	slept := make(chan struct{}, 1)
	env := run.Env{Clock: clock.Clock{Now: func() time.Time { return start }, Sleep: func(ctx context.Context, _ time.Duration) error {
		select {
		case slept <- struct{}{}:
			return nil
		default:
			<-ctx.Done()
			return ctx.Err()
		}
	}}}
	if got := <-ticks(ctx, env); !got.Equal(start) {
		t.Errorf("tick = %v", got)
	}
	cancel()
}

func TestRun(t *testing.T) {
	env := func(in, out any) (run.Env, *bytes.Buffer) {
		var stderr bytes.Buffer
		e := run.Env{Getenv: func(string) string { return "" }, Stderr: &stderr, Clock: clock.Real()}
		e.Stdin, _ = in.(*os.File)
		if e.Stdin == nil {
			e.Stdin = &bytes.Buffer{}
		}
		e.Stdout, _ = out.(*os.File)
		if e.Stdout == nil {
			e.Stdout = &bytes.Buffer{}
		}
		return e, &stderr
	}
	e, stderr := env(nil, nil)
	if code := Run(t.Context(), nil, e); code != run.Usage || !strings.Contains(stderr.String(), "needs a terminal") {
		t.Errorf("without a terminal: %d, %q", code, stderr)
	}
	if code := Run(t.Context(), []string{"x"}, e); code != run.Usage {
		t.Errorf("with an argument: %d", code)
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	oldTerminal, oldOpen := isTerminal, open
	defer func() { isTerminal, open = oldTerminal, oldOpen }()
	isTerminal = func(*os.File) bool { return true }
	open = func(*os.File, *os.File, bool) (terminal, error) {
		return nil, errors.New("can't read the terminal's settings")
	}
	e, stderr = env(r, w)
	if code := Run(t.Context(), nil, e); code != run.Error || !strings.Contains(stderr.String(), "can't read the terminal's settings; run it") {
		t.Errorf("a terminal that can't be opened: %d, %q", code, stderr)
	}

	s := &screen{}
	open = func(*os.File, *os.File, bool) (terminal, error) { return s, nil }
	record(t)
	if _, err := w.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	e, _ = env(r, w)
	if code := Run(t.Context(), nil, e); code != run.OK || s.restored != 1 {
		t.Errorf("q: %d, restored %d times", code, s.restored)
	}
	s.drawErr = errors.New("gone")
	e, stderr = env(r, w)
	if code := Run(t.Context(), nil, e); code != run.Error || s.restored != 2 || !strings.Contains(stderr.String(), "couldn't draw") {
		t.Errorf("a failed draw: %d, %q, restored %d times", code, stderr, s.restored)
	}
}

// A panic in a fetch puts the terminal back before it ends the program.
func TestPanicRestores(t *testing.T) {
	old := runCmd
	defer func() { runCmd = old }()
	runCmd = func(context.Context, proc.Cmd) ([]byte, error) { panic("broken") }
	restored := make(chan struct{})
	b := newBoard(run.Env{Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, func() { close(restored) })
	b.restore = func() {
		close(restored)
		runtimeGoexit()
	}
	b.start(t.Context(), job{kind: snapshotKind})
	select {
	case <-restored:
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal wasn't put back")
	}
}

// runtimeGoexit ends the fetch's goroutine instead of the panic going on, which would end the tests.
var runtimeGoexit = runtime.Goexit
