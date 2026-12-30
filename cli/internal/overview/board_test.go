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
	fail map[string]string        // the first argument, to what the command says when it fails
	hold map[string]chan struct{} // the whole argument list, to what it waits for before it answers
}

func record(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{fail: map[string]string{}, hold: map[string]chan struct{}{}}
	old := runCmd
	t.Cleanup(func() { runCmd = old })
	runCmd = func(_ context.Context, c proc.Cmd) ([]byte, error) {
		r.mu.Lock()
		r.ran = append(r.ran, c)
		said, fails := r.fail[c.Args[0]]
		wait := r.hold[strings.Join(c.Args, " ")]
		r.mu.Unlock()
		if wait != nil {
			<-wait
		}
		if fails {
			_, _ = c.Stderr.Write([]byte("hopper: building\nhopper: " + said + "\n"))
			return nil, errors.New("exit status 1")
		}
		name := map[string]string{"map": "map.json", "board-items": "list.json", "board-pulls": "pulls.json", "board-item": "item.json",
			"board-issues": "issues.json"}[c.Args[0]]
		if c.Args[0] == "board-issues" && len(c.Args) == 3 {
			name = "issues-2.json"
		}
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

// newRig starts a board with no browser: o shows the address. newRigWith gives it one.
func newRig(t *testing.T, s *screen) *rig {
	t.Helper()
	w, _ := fakeBrowser("linux", nil, nil, nil)
	return newRigWith(t, s, w)
}

func newRigWith(t *testing.T, s *screen, w browser) *rig {
	t.Helper()
	g := &rig{t: t, s: s, rec: record(t), clk: &fakeClock{now: start}, keys: make(chan screens.Key),
		resize: make(chan os.Signal), tick: make(chan time.Time), done: make(chan [2]any, 1), got: make(chan job, 100)}
	env := run.Env{Getenv: func(string) string { return "" }, Stderr: &bytes.Buffer{}, Clock: g.clk.clock()}
	g.b = newBoard(env, rex.Place{}, s.Restore)
	g.b.browser = w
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

// The board runs only the commands in allowed, and each only when the plan says: the kept map at the start,
// then a fresh one, the items after each map, a repo's pull requests when it opens (but not again within a
// minute), an item when it opens, everything on the screen on r, and the map every minute. o starts the
// browser, or shows the address, and is none of those commands, on every OS.
func TestAllowedCommands(t *testing.T) {
	t.Run("with a browser", func(t *testing.T) {
		w, started := fakeBrowser("darwin", nil, []string{"open"}, nil)
		allowedCommands(t, w, func(g *rig) {
			deadline := time.Now().Add(time.Minute)
			for len(started.list()) == 0 && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			got := started.list()
			if want := []string{"https://github.com/example/shop/issues/14"}; len(got) != 1 || got[0].Name != "open" || !slices.Equal(got[0].Args, want) {
				t.Errorf("o started %+v", got)
			}
			if strings.Contains(g.s.text(), "copy this address") {
				t.Errorf("a browser was there:\n%s", g.s.text())
			}
		})
	})
	t.Run("without one", func(t *testing.T) {
		w, started := fakeBrowser("linux", nil, []string{"xdg-open"}, nil)
		allowedCommands(t, w, func(g *rig) {
			g.until("https://github.com/example/shop/issues/14")
			if got := started.list(); len(got) != 0 {
				t.Errorf("o started %+v", got)
			}
			g.press(screens.Key{Rune: 'x'})
		})
	})
}

func allowedCommands(t *testing.T, w browser, afterO func(*rig)) {
	g := newRigWith(t, &screen{}, w)
	g.results(4) // the kept map, its items, the fresh map, its items
	g.until("Pick a payment provider")
	g.press(screens.Key{Name: screens.KeyEnd}) // the last repo: example/shop
	g.press(screens.Key{Name: screens.KeyEnter})
	g.results(1)
	g.until("Pull requests (4), read 14:05")
	g.press(screens.Key{Name: screens.KeyEsc})
	g.press(screens.Key{Name: screens.KeyEnter}) // within the minute: kept
	g.press(screens.Key{Name: screens.KeyDown})
	g.press(screens.Key{Name: screens.KeyEnter}) // example/shop#14
	g.results(1)
	g.until("Shoppers ask for it.")
	g.press(screens.Key{Rune: 'r'})
	g.results(3) // the map, its items, the item
	g.press(screens.Key{Rune: 'o'})
	afterO(g)
	g.tick <- g.clk.add(30 * time.Second) // nothing is due
	g.tick <- g.clk.add(31 * time.Second) // the map, and its items
	g.results(2)
	g.tick <- g.clk.add(5 * time.Minute)
	g.results(2)
	// All of the repo's open issues: both pages when they open, the item, a reload with r and on the tick, none
	// within the 2 minutes they are kept, and none on the tick of another screen.
	g.press(screens.Key{Name: screens.KeyEsc})
	g.press(screens.Key{Rune: 'a'})
	g.results(2)
	g.until("All 15 open issues")
	g.press(screens.Key{Rune: '/'})
	for _, r := range "cache" {
		g.press(screens.Key{Rune: r})
	}
	g.until("2 of 15 match")
	g.press(screens.Key{Name: screens.KeyEnter}) // #21
	g.results(1)
	g.press(screens.Key{Name: screens.KeyEsc})
	g.until("search \"cache\" · 2 of 15 match")
	g.press(screens.Key{Rune: 'r'})
	g.results(4) // the map, its items, both pages
	g.tick <- g.clk.add(time.Minute)
	g.results(2)
	g.tick <- g.clk.add(5 * time.Minute)
	g.results(4)
	g.press(screens.Key{Name: screens.KeyEsc})
	g.press(screens.Key{Name: screens.KeyEsc})
	g.press(screens.Key{Rune: 'a'}) // kept
	g.until("All 15 open issues")
	g.press(screens.Key{Name: screens.KeyEsc})
	g.tick <- g.clk.add(5 * time.Minute)
	g.results(2)
	g.resize <- os.Interrupt
	g.press(screens.Key{Rune: 'q'})
	if code, message := g.end(); code != run.OK || message != "" {
		t.Errorf("q ended it with %d, %q", code, message)
	}
	kept, snap, items := "map --json --board-max-age 999999", "map --json --board-max-age 55", "board-items"
	pulls, item := "board-pulls example/shop", "board-item example/shop 14"
	issues, issues2 := "board-issues example/shop", "board-issues example/shop "+page2
	got := g.rec.args()
	want := []string{kept, items, snap, items, pulls, item, snap, items, item, snap, items, snap, items,
		issues, issues2, "board-item example/shop 21", snap, items, issues, issues2, snap, items, snap, items, issues, issues2,
		snap, items}
	if slices.Sort(got); !slices.Equal(got, sorted(want)) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if g.rec.args()[0] != kept {
		t.Errorf("the first command is %q, want the kept map", g.rec.args()[0])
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

// A slow first read of the map is never joined by a second, however long it takes; the board says it is
// loading, and the items come after it.
func TestOneSnapshotAtATime(t *testing.T) {
	rec := record(t)
	release := make(chan struct{})
	rec.hold["map --json --board-max-age 999999"] = release
	s := &screen{}
	g := &rig{t: t, s: s, rec: rec, clk: &fakeClock{now: start}, keys: make(chan screens.Key),
		resize: make(chan os.Signal), tick: make(chan time.Time), done: make(chan [2]any, 1), got: make(chan job, 100)}
	env := run.Env{Getenv: func(string) string { return "" }, Stderr: &bytes.Buffer{}, Clock: g.clk.clock()}
	g.b = newBoard(env, rex.Place{}, s.Restore)
	g.b.onResult = func(j job) { g.got <- j }
	go func() {
		code, message := g.b.loop(t.Context(), s, g.keys, g.resize, g.tick)
		g.done <- [2]any{code, message}
	}()
	g.until("Loading…")
	g.tick <- g.clk.add(61 * time.Second)
	g.tick <- g.clk.add(30 * time.Second)
	g.press(screens.Key{Rune: 'r'})
	if got := rec.args(); !slices.Equal(got, []string{"map --json --board-max-age 999999"}) {
		t.Errorf("while the first map is read: %q", got)
	}
	close(release)
	g.results(4)
	g.until("Pick a payment provider")
	g.press(screens.Key{Rune: 'q'})
	g.end()
	if got := rec.args(); len(got) != 4 || got[0] != "map --json --board-max-age 999999" {
		t.Errorf("ran %q", got)
	}
}

// Items asked for while they are read are read once more after, so they follow the latest map.
func TestItemsAgain(t *testing.T) {
	rec := record(t)
	b := newBoard(run.Env{Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, func() {})
	ctx := t.Context()
	b.running[job{kind: itemsKind}] = true
	b.start(ctx, job{kind: itemsKind})
	if !b.itemsAgain || len(rec.args()) != 0 {
		t.Fatalf("again %v, ran %q", b.itemsAgain, rec.args())
	}
	b.got(ctx, result{job: job{kind: itemsKind}, out: []byte("[]"), at: start})
	r := <-b.results
	if r.kind != itemsKind || b.itemsAgain {
		t.Errorf("got %v, again %v", r.job, b.itemsAgain)
	}
	b.got(ctx, r)
	b.fetches.Wait()
}

func sorted(list []string) []string {
	out := slices.Clone(list)
	slices.Sort(out)
	return out
}

// lists are every argument list allowed gives, for the repos and items of the test data.
func lists() [][]string {
	var out [][]string
	for _, j := range []job{{kind: snapshotKind, age: KeptAge}, fresh, {kind: itemsKind}, {kind: pullsKind, repo: "example/shop"},
		{kind: pullsKind, repo: "example/blog"}, {kind: itemKind, repo: "example/shop", number: 14},
		{kind: issuesKind, repo: "example/shop"}, {kind: issuesKind, repo: "example/shop", cursor: page2},
		{kind: itemKind, repo: "example/shop", number: 21}} {
		args, _ := allowed(j)
		out = append(out, args)
	}
	return out
}

// page2 is the cursor of the second page of testdata/issues.json.
const page2 = "Y3Vyc29yOnYyOpHOAAAAHg=="

func TestAllowed(t *testing.T) {
	want := [][]string{{"map", "--json", "--board-max-age", "999999"}, {"map", "--json", "--board-max-age", "55"}, {"board-items"},
		{"board-pulls", "example/shop"}, {"board-pulls", "example/blog"}, {"board-item", "example/shop", "14"},
		{"board-issues", "example/shop"}, {"board-issues", "example/shop", page2}, {"board-item", "example/shop", "21"}}
	if got := lists(); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("allowed = %q", got)
	}
	for _, repo := range []string{"", "-x/y", "o", "o/a b", "o/a;rm"} {
		if args, err := allowed(job{kind: pullsKind, repo: repo}); err == nil {
			t.Errorf("allowed(%q) = %q", repo, args)
		}
		if args, err := allowed(job{kind: itemKind, repo: repo, number: 1}); err == nil {
			t.Errorf("allowed(item of %q) = %q", repo, args)
		}
		if args, err := allowed(job{kind: issuesKind, repo: repo}); err == nil {
			t.Errorf("allowed(issues of %q) = %q", repo, args)
		}
	}
	for _, n := range []int{0, -1, maxNumber + 1} {
		if args, err := allowed(job{kind: itemKind, repo: "o/a", number: n}); err == nil {
			t.Errorf("allowed(item %d) = %q", n, args)
		}
	}
	for _, age := range []string{"", "0", "60", "--x"} {
		if args, err := allowed(job{kind: snapshotKind, age: age}); err == nil {
			t.Errorf("allowed(map of age %q) = %q", age, args)
		}
	}
	for _, cursor := range []string{"-x", "a b", strings.Repeat("a", 257), "a;b", "a\nb", "é"} {
		if args, err := allowed(job{kind: issuesKind, repo: "o/a", cursor: cursor}); err == nil {
			t.Errorf("allowed(issues after %q) = %q", cursor, args)
		}
	}
	if _, err := allowed(job{kind: issuesKind, repo: "o/a", cursor: strings.Repeat("a", 256)}); err != nil {
		t.Error("a cursor of 256 letters is refused")
	}
	if _, err := allowed(job{kind: kind(9)}); err == nil {
		t.Error("an unknown kind is allowed")
	}
	if _, err := fetch(t.Context(), runCmd, job{kind: pullsKind, repo: "-o/x"}); err == nil {
		t.Error("fetch takes an option for a repo")
	}
}

// What couldn't be read is said, and the last data stays; a fetch that fails says what the command said last.
func TestFailures(t *testing.T) {
	g := newRig(t, &screen{})
	g.results(4)
	g.until("Pick a payment provider")
	g.rec.mu.Lock()
	g.rec.fail["map"] = "can't read the board. Check: hopper doctor."
	g.rec.fail["board-items"] = "x"
	g.rec.mu.Unlock()
	g.press(screens.Key{Rune: 'r'})
	g.results(2) // the map, and the items after it
	g.until("Couldn't read the map at 14:05: can't read the board. Check: hopper doctor. Sho…")
	g.until("Pick a payment provider")
	g.rec.mu.Lock()
	delete(g.rec.fail, "map")
	g.rec.fail["board-pulls"] = "y"
	g.rec.fail["board-item"] = "z"
	g.rec.mu.Unlock()
	g.press(screens.Key{Name: screens.KeyEnd})
	g.press(screens.Key{Name: screens.KeyEnter})
	g.results(1)
	g.press(screens.Key{Rune: 'r'})
	g.results(3)
	g.until("Couldn't read the items at 14:05: x. Showing what was read at 14:05.")
	g.rec.mu.Lock()
	delete(g.rec.fail, "board-items")
	g.rec.mu.Unlock()
	g.press(screens.Key{Rune: 'r'})
	g.results(3)
	g.until("Couldn't read the pull requests at 14:05: y. Showing nothing yet.")
	g.press(screens.Key{Name: screens.KeyEnter})
	g.results(1)
	g.until("Couldn't read the item at 14:05: z. Showing nothing yet.")
	g.press(screens.Key{Name: screens.KeyCtrlC})
	g.end()

	old := runCmd
	defer func() { runCmd = old }()
	runCmd = func(context.Context, proc.Cmd) ([]byte, error) {
		return nil, errors.New("hopper didn't finish in 1m30s.")
	}
	if _, err := fetch(t.Context(), runCmd, fresh); err == nil || err.Error() != "hopper didn't finish in 1m30s" {
		t.Errorf("without a word on stderr: %v", err)
	}
	runCmd = func(context.Context, proc.Cmd) ([]byte, error) { return []byte("nope"), nil }
	b := newBoard(run.Env{Clock: (&fakeClock{now: start}).clock()}, rex.Place{}, func() {})
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // what got starts after these ends at once
	for _, j := range []job{fresh, {kind: itemsKind}, {kind: pullsKind, repo: "o/a"}, {kind: itemKind, repo: "o/a", number: 1}} {
		out, err := fetch(t.Context(), runCmd, j)
		b.got(ctx, result{job: j, out: out, err: err, at: start})
	}
	b.fetches.Wait()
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
	b.start(t.Context(), fresh)
	select {
	case <-restored:
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal wasn't put back")
	}
}

// runtimeGoexit ends the fetch's goroutine instead of the panic going on, which would end the tests.
var runtimeGoexit = runtime.Goexit

// One load of a repo's issues at a time: r, a second open and the tick start none while one runs.
func TestIssuesOneLoadAtATime(t *testing.T) {
	g := newRig(t, &screen{})
	g.results(4)
	g.until("Pick a payment provider")
	release := make(chan struct{})
	g.rec.mu.Lock()
	g.rec.hold["board-issues example/shop"] = release
	g.rec.mu.Unlock()
	g.press(screens.Key{Name: screens.KeyEnd})
	g.press(screens.Key{Name: screens.KeyEnter})
	g.results(1) // its pull requests
	g.press(screens.Key{Rune: 'a'})
	g.until("Reading the open issues…")
	g.press(screens.Key{Rune: 'r'})
	g.results(2) // the map and its items, but no second load
	g.press(screens.Key{Name: screens.KeyEsc})
	g.press(screens.Key{Rune: 'a'})
	g.tick <- g.clk.add(10 * time.Minute)
	g.results(2)
	close(release)
	g.results(2)
	g.until("All 15 open issues")
	g.press(screens.Key{Rune: 'q'})
	g.end()
	n := 0
	for _, a := range g.rec.args() {
		if a == "board-issues example/shop" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("read the first page %d times: %q", n, g.rec.args())
	}
}

// A load that fails keeps what was shown and says so, and is tried again on the tick only after 5 minutes,
// or when the screen is opened again.
func TestIssuesFailureWaits(t *testing.T) {
	g := newRig(t, &screen{})
	g.results(4)
	g.until("Pick a payment provider")
	g.press(screens.Key{Name: screens.KeyEnd})
	g.press(screens.Key{Name: screens.KeyEnter})
	g.results(1)
	g.press(screens.Key{Rune: 'a'})
	g.results(2)
	g.until("All 15 open issues")
	g.rec.mu.Lock()
	g.rec.fail["board-issues"] = "couldn't read the open issues of example/shop (no network); check gh auth status and try again."
	g.rec.mu.Unlock()
	g.press(screens.Key{Rune: 'r'})
	g.results(3)
	g.until("Couldn't read the issues at 14:05: couldn't read the open issues of example/sho…")
	g.until("All 15 open issues · * on hopper's board (7)") // the whole list stays, and says it is whole
	for range 3 {
		g.tick <- g.clk.add(time.Second) // no retry every second
	}
	g.tick <- g.clk.add(5 * time.Minute)
	g.results(3) // the map, its items, and the issues again
	g.press(screens.Key{Name: screens.KeyEsc})
	g.press(screens.Key{Rune: 'a'}) // the last load failed: opening tries again
	g.results(1)
	g.press(screens.Key{Rune: 'q'})
	g.end()
	n := 0
	for _, a := range g.rec.args() {
		if a == "board-issues example/shop" {
			n++
		}
	}
	if n != 4 {
		t.Errorf("read the first page %d times, want 4: %q", n, g.rec.args())
	}
}
