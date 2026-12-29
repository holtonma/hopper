package screens

import "time"

// KeyName is a key that the board knows.
type KeyName int

// The keys. KeyRune is a printable character, in Key.Rune.
const (
	KeyRune KeyName = iota
	KeyUp
	KeyDown
	KeyPageUp
	KeyPageDown
	KeyHome
	KeyEnd
	KeyEnter
	KeyEsc
	KeyBackspace
	KeyCtrlC
)

// Key is one key press.
type Key struct {
	Name KeyName
	Rune rune
}

// Bound are the keys the board acts on, for checking them against what a host takes for itself.
var Bound = []Key{
	{Name: KeyUp}, {Name: KeyDown}, {Name: KeyPageUp}, {Name: KeyPageDown}, {Name: KeyHome}, {Name: KeyEnd},
	{Name: KeyEnter}, {Name: KeyEsc}, {Name: KeyBackspace}, {Name: KeyCtrlC},
	{Rune: 'k'}, {Rune: 'j'}, {Rune: 'r'}, {Rune: '?'}, {Rune: 'q'},
}

// Ask is what the board should do after a key.
type Ask int

// What a key can ask for.
const (
	AskNothing Ask = iota
	AskQuit
	AskRefresh  // everything the screen shows
	AskOpenRepo // a repo's screen was opened: its pull requests are needed
)

// Request is what a key asks for, and of which repo.
type Request struct {
	Ask  Ask
	Repo string
}

type screen int

const (
	homeScreen screen = iota
	repoScreen
)

// source is how one kind of data was loaded.
type source struct {
	at    time.Time // when it was last loaded
	err   string    // why the last try failed, or ""
	errAt time.Time
}

type pulls struct {
	source
	list   []Pull
	loaded bool
}

// App is the board: its data, which screen is open, and where the cursor is.
type App struct {
	Now   time.Time
	Where string // in a terminal, in a Rex pane: for the help

	snap      *Snapshot
	snapSrc   source
	items     []Item
	itemsSeen bool
	itemsSrc  source
	pulls     map[string]*pulls

	screen     screen
	repo       string
	help       bool
	homeCursor int
	repoCursor int
	offset     int
	page       int // the lines of the body at the last Draw
}

// NewApp returns a board without data yet.
func NewApp(now time.Time, where string) *App {
	return &App{Now: now, Where: where, pulls: map[string]*pulls{}, page: 10}
}

// SetSnapshot keeps a snapshot read at a time.
func (a *App) SetSnapshot(s *Snapshot, at time.Time) {
	a.snap, a.snapSrc = s, source{at: at}
	a.clamp()
}

// SnapshotFailed says why the snapshot couldn't be read; the last one is kept.
func (a *App) SnapshotFailed(err string, at time.Time) {
	a.snapSrc.err, a.snapSrc.errAt = Clean(err), at
}

// SetItems keeps the items read at a time.
func (a *App) SetItems(items []Item, at time.Time) {
	a.items, a.itemsSeen, a.itemsSrc = items, true, source{at: at}
	a.clamp()
}

// ItemsFailed says why the items couldn't be read; the last ones are kept.
func (a *App) ItemsFailed(err string, at time.Time) {
	a.itemsSrc.err, a.itemsSrc.errAt = Clean(err), at
}

// SetPulls keeps a repo's pull requests read at a time.
func (a *App) SetPulls(repo string, list []Pull, at time.Time) {
	a.pulls[repo] = &pulls{source: source{at: at}, list: list, loaded: true}
	a.clamp()
}

// PullsFailed says why a repo's pull requests couldn't be read; the last ones are kept.
func (a *App) PullsFailed(repo, err string, at time.Time) {
	p := a.pullsOf(repo)
	p.err, p.errAt = Clean(err), at
}

// PullsReadAt is when a repo's pull requests were last read; zero when never.
func (a *App) PullsReadAt(repo string) time.Time { return a.pullsOf(repo).at }

// Repo is the repo whose screen is open, or "" on Home.
func (a *App) Repo() string {
	if a.screen == repoScreen {
		return a.repo
	}
	return ""
}

func (a *App) pullsOf(repo string) *pulls {
	p, ok := a.pulls[repo]
	if !ok {
		p = &pulls{}
		a.pulls[repo] = p
	}
	return p
}

// Key acts on a key and says what the board should do next.
func (a *App) Key(k Key) Request {
	if k.Name == KeyCtrlC {
		return Request{Ask: AskQuit}
	}
	if a.help {
		a.help = false
		return Request{}
	}
	if k.Name == KeyRune {
		switch k.Rune {
		case 'q':
			return Request{Ask: AskQuit}
		case '?':
			a.help = true
			return Request{}
		case 'r':
			return Request{Ask: AskRefresh, Repo: a.Repo()}
		case 'k':
			k.Name = KeyUp
		case 'j':
			k.Name = KeyDown
		default:
			return Request{}
		}
	}
	cursor, count := &a.homeCursor, a.picks()
	if a.screen == repoScreen {
		cursor = &a.repoCursor
	}
	switch k.Name {
	case KeyUp:
		*cursor--
	case KeyDown:
		*cursor++
	case KeyPageUp:
		*cursor -= max(1, a.page-1)
	case KeyPageDown:
		*cursor += max(1, a.page-1)
	case KeyHome:
		*cursor = 0
	case KeyEnd:
		*cursor = count - 1
	case KeyEnter:
		if a.screen == homeScreen && a.snap != nil && a.homeCursor < len(a.snap.Repos) {
			a.screen, a.repo, a.repoCursor, a.offset = repoScreen, a.snap.Repos[a.homeCursor].Name, 0, 0
			return Request{Ask: AskOpenRepo, Repo: a.repo}
		}
	case KeyEsc, KeyBackspace:
		if a.screen == repoScreen {
			a.screen, a.offset = homeScreen, 0
		}
	}
	a.clamp()
	return Request{}
}

// picks is how many lines of the open screen the cursor can be on.
func (a *App) picks() int {
	if a.screen == homeScreen {
		return a.countHome()
	}
	return a.countRepo()
}

func (a *App) clamp() {
	for _, c := range []struct {
		cursor *int
		n      int
	}{{&a.homeCursor, a.countHome()}, {&a.repoCursor, a.countRepo()}} {
		*c.cursor = min(*c.cursor, c.n-1)
		*c.cursor = max(*c.cursor, 0)
	}
}

func (a *App) countHome() int {
	if a.snap == nil {
		return 0
	}
	return len(a.snap.Repos)
}

func (a *App) countRepo() int {
	if a.repo == "" {
		return 0
	}
	return len(a.repoItems()) + len(a.pullsOf(a.repo).list)
}

// repoItems are the items of the open repo, in hopper list's order.
func (a *App) repoItems() []Item {
	var out []Item
	for _, item := range a.items {
		if sameRepo(item.Repo, a.repo) {
			out = append(out, item)
		}
	}
	return out
}

// snapRepo is the open repo in the snapshot, or nil.
func (a *App) snapRepo() *Repo {
	if a.snap == nil {
		return nil
	}
	for i := range a.snap.Repos {
		if sameRepo(a.snap.Repos[i].Name, a.repo) {
			return &a.snap.Repos[i]
		}
	}
	return nil
}
