// Package overview is hopper board: every repo in work in one terminal pane, and a repo's prioritized
// list. It only looks. Its data comes from hopper's own read-only commands (fetch.go), its screens from
// internal/screens, the terminal from internal/term, and what it knows of Rex from internal/rex.
package overview

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/rex"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/screens"
	"github.com/holtonma/hopper/cli/internal/term"
)

// How often the snapshot is read again in the background (the items follow each snapshot), and how long a
// repo's pull requests and an item's text are kept before opening their screen reads them again.
const (
	snapshotEvery = 60 * time.Second
	pullsKept     = 60 * time.Second
)

// A repo's open issues are kept for the board's life. Opening them reads them again when they are older than
// issuesKept, and while they are on the screen they are read again every issuesEvery.
const (
	issuesKept  = 2 * time.Minute
	issuesEvery = 5 * time.Minute
)

// Run is hopper board.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "board takes no arguments (see hopper board --help).")
	}
	in, inFile := env.Stdin.(*os.File)
	out, outFile := env.Stdout.(*os.File)
	if !inFile || !outFile || !isTerminal(in) || !isTerminal(out) {
		return env.Fail(run.Usage, "hopper board needs a terminal: run it in "+rex.Places+".")
	}
	t, err := open(in, out, term.Color(env.Getenv))
	if err != nil {
		return env.Fail(run.Error, err.Error()+"; run it in "+rex.Places+".")
	}
	code, message := func() (int, string) {
		defer t.Restore()
		ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		resize := make(chan os.Signal, 1)
		signal.Notify(resize, term.ResizeSignal)
		defer signal.Stop(resize)
		b := newBoard(env, rex.Detect(env.Getenv), t.Restore)
		return b.loop(ctx, t, term.Keys(ctx, in, env.Clock), resize, ticks(ctx, env))
	}()
	if message != "" {
		return env.Fail(code, message)
	}
	return code
}

// isTerminal and open are term's; the tests replace them.
var isTerminal = term.IsTerminal

var open = func(in, out *os.File, color bool) (terminal, error) { return term.Open(in, out, color) }

// terminal is where the board draws.
type terminal interface {
	Size() (int, int, error)
	Draw(screens.Frame) error
	Forget()
	Restore()
}

// ticks sends the time once a second.
func ticks(ctx context.Context, env run.Env) <-chan time.Time {
	c := make(chan time.Time)
	go func() {
		for env.Clock.Sleep(ctx, time.Second) == nil {
			select {
			case c <- env.Clock.Now():
			case <-ctx.Done():
				return
			}
		}
	}()
	return c
}

// job is one command to run.
type job struct {
	kind   kind
	repo   string
	number int    // of an item
	age    string // of a snapshot: BoardMaxAge or KeptAge
	cursor string // of a page of issues: "" for the first
}

type result struct {
	job
	out []byte
	err error
	at  time.Time
}

type board struct {
	env     run.Env
	app     *screens.App
	restore func()
	runs    runner
	browser browser
	results chan result
	running map[job]bool
	started map[kind]time.Time
	// itemsAgain says that a snapshot came while the items were being read: they are read once more after.
	itemsAgain bool
	// issuesLoading says that a load of a repo's issues runs, by its lower-cased name, and issuesStarted
	// when its last one started: a failure never brings a new load before issuesEvery.
	issuesLoading map[string]bool
	issuesStarted map[string]time.Time
	fetches       sync.WaitGroup
	// onResult, when set, hears of each result after it is kept: for the tests.
	onResult func(job)
}

func newBoard(env run.Env, place rex.Place, restore func()) *board {
	return &board{
		env: env, app: screens.NewApp(env.Clock.Now(), place.Words()), restore: restore,
		runs: runCmd, browser: system(env), results: make(chan result), running: map[job]bool{}, started: map[kind]time.Time{},
		issuesLoading: map[string]bool{}, issuesStarted: map[string]time.Time{},
	}
}

// loop draws the board and acts on keys, data and the time until it is told to quit or ctx ends. It returns
// the exit code, and a message for after the terminal is back.
func (b *board) loop(ctx context.Context, t terminal, keys <-chan screens.Key, resize <-chan os.Signal, tick <-chan time.Time) (int, string) {
	ctx, cancel := context.WithCancel(ctx)
	defer b.fetches.Wait()
	defer cancel() // stops the commands still running, which are then waited for
	// The kept board first, at once; its items, and then a fresh read, follow it (got).
	b.start(ctx, job{kind: snapshotKind, age: KeptAge})
	for {
		if err := draw(t, b.app); err != nil {
			return run.Error, fmt.Sprintf("couldn't draw the board (%v); check the terminal and run it again.", err)
		}
		select {
		case <-ctx.Done():
			return run.OK, ""
		case k, open := <-keys:
			if !open {
				return run.OK, ""
			}
			if quit := b.key(ctx, k); quit {
				return run.OK, ""
			}
		case r := <-b.results:
			b.got(ctx, r)
		case <-resize:
			t.Forget()
		case now := <-tick:
			b.app.Now = now
			if now.Sub(b.started[snapshotKind]) >= snapshotEvery {
				b.start(ctx, fresh)
			}
			if repo := b.app.IssuesRepo(); repo != "" && now.Sub(b.issuesStarted[strings.ToLower(repo)]) >= issuesEvery {
				b.start(ctx, job{kind: issuesKind, repo: repo})
			}
		}
	}
}

// key acts on a key; it says whether the board should quit.
func (b *board) key(ctx context.Context, k screens.Key) bool {
	b.app.Now = b.env.Clock.Now()
	req := b.app.Key(k)
	switch req.Ask {
	case screens.AskQuit:
		return true
	case screens.AskRefresh:
		b.start(ctx, fresh)
		switch {
		case req.Issues:
			b.start(ctx, job{kind: issuesKind, repo: req.Repo})
		case req.Number > 0:
			b.start(ctx, job{kind: itemKind, repo: req.Repo, number: req.Number})
		case req.Repo != "":
			b.start(ctx, job{kind: pullsKind, repo: req.Repo})
		}
	case screens.AskOpenRepo:
		if read := b.app.PullsReadAt(req.Repo); read.IsZero() || b.app.Now.Sub(read) >= pullsKept {
			b.start(ctx, job{kind: pullsKind, repo: req.Repo})
		}
	case screens.AskOpenItem:
		ref := screens.Ref{Repo: req.Repo, Number: req.Number}
		if read := b.app.DetailReadAt(ref); read.IsZero() || b.app.Now.Sub(read) >= pullsKept {
			b.start(ctx, job{kind: itemKind, repo: req.Repo, number: req.Number})
		}
	case screens.AskOpenIssues:
		if b.app.IssuesStale(req.Repo, b.app.Now, issuesKept) {
			b.start(ctx, job{kind: issuesKind, repo: req.Repo})
		}
	case screens.AskBrowse:
		b.browse(req)
	}
	return false
}

// fresh is the snapshot of every minute: the board GitHub gave at most BoardMaxAge seconds ago.
var fresh = job{kind: snapshotKind, age: BoardMaxAge}

// start runs a job, unless the same one is still running. One snapshot runs at a time, whatever its age, so
// that a slow first read is never joined by a second; items asked for while they are read are read again
// once they come.
func (b *board) start(ctx context.Context, j job) {
	if j.kind == snapshotKind && (b.running[fresh] || b.running[job{kind: snapshotKind, age: KeptAge}]) {
		return
	}
	if j.kind == issuesKind && j.cursor == "" { // a new load of a repo's issues: one at a time
		key := strings.ToLower(j.repo)
		if b.issuesLoading[key] {
			return
		}
		b.issuesLoading[key], b.issuesStarted[key] = true, b.env.Clock.Now()
		b.app.SetIssuesLoading(j.repo, true)
	}
	if b.running[j] {
		if j.kind == itemsKind {
			b.itemsAgain = true
		}
		return
	}
	b.running[j] = true
	b.started[j.kind] = b.env.Clock.Now()
	if j == fresh {
		b.app.SetReading(true)
	}
	b.fetches.Add(1)
	go func() {
		defer b.fetches.Done()
		defer func() {
			if p := recover(); p != nil {
				b.restore() // the terminal first, so the trace can be read
				panic(p)
			}
		}()
		out, err := fetch(ctx, b.runs, j)
		select {
		case b.results <- result{job: j, out: out, err: err, at: b.env.Clock.Now()}:
		case <-ctx.Done():
		}
	}()
}

// got keeps what a job read, or why it failed.
func (b *board) got(ctx context.Context, r result) {
	b.running[r.job] = false
	if b.onResult != nil {
		defer b.onResult(r.job)
	}
	b.app.Now = r.at
	switch r.kind {
	case snapshotKind:
		b.app.SetReading(false)
		// The items come from the board this snapshot used, kept or failed; after the kept one, a fresh read.
		defer b.start(ctx, job{kind: itemsKind})
		if r.age == KeptAge {
			defer b.start(ctx, fresh)
		}
		snap, err := parse(r, screens.ParseSnapshot)
		if err != nil {
			b.app.SnapshotFailed(err.Error(), r.at)
			return
		}
		b.app.SetSnapshot(snap, r.at)
	case itemsKind:
		if b.itemsAgain {
			b.itemsAgain = false
			defer b.start(ctx, job{kind: itemsKind})
		}
		items, err := parse(r, screens.ParseItems)
		if err != nil {
			b.app.ItemsFailed(err.Error(), r.at)
			return
		}
		b.app.SetItems(items, r.at)
	case pullsKind:
		pulls, err := parse(r, screens.ParsePulls)
		if err != nil {
			b.app.PullsFailed(r.repo, err.Error(), r.at)
			return
		}
		b.app.SetPulls(r.repo, pulls, r.at)
	case itemKind:
		ref := screens.Ref{Repo: r.repo, Number: r.number}
		d, err := parse(r, screens.ParseDetail)
		if err != nil {
			b.app.DetailFailed(ref, err.Error(), r.at)
			return
		}
		b.app.SetDetail(ref, d, r.at)
	case issuesKind:
		page, err := parse(r, screens.ParseIssues)
		if err != nil {
			b.issuesLoading[strings.ToLower(r.repo)] = false
			b.app.IssuesFailed(r.repo, err.Error(), r.at)
			return
		}
		if next := b.app.SetIssuesPage(r.repo, r.cursor, page, r.at); next != "" {
			b.start(ctx, job{kind: issuesKind, repo: r.repo, cursor: next})
			return
		}
		b.issuesLoading[strings.ToLower(r.repo)] = false
	}
}

func parse[T any](r result, read func([]byte) (T, error)) (T, error) {
	if r.err != nil {
		var none T
		return none, r.err
	}
	return read(r.out)
}

// draw draws the open screen at the terminal's size; 80 by 24 when that can't be told.
func draw(t terminal, app *screens.App) error {
	w, h, err := t.Size()
	if err != nil {
		w, h = 80, 24
	}
	return t.Draw(app.Draw(w, h))
}
