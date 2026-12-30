package screens

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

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
	{Rune: 'k'}, {Rune: 'j'}, {Rune: 'r'}, {Rune: 'o'}, {Rune: '?'}, {Rune: 'q'}, {Rune: 'a'}, {Rune: '/'}, {Rune: 'l'},
}

// Ask is what the board should do after a key.
type Ask int

// What a key can ask for.
const (
	AskNothing    Ask = iota
	AskQuit           //
	AskRefresh        // everything the screen shows
	AskOpenRepo       // a repo's screen was opened: its pull requests are needed
	AskOpenItem       // an item's screen was opened: its text is needed
	AskBrowse         // the item or pull request of Number in Repo, in a browser
	AskOpenIssues     // a repo's open issues were opened: they are needed, unless kept
)

// Request is what a key asks for, and of what: a repo, or an issue or pull request of it.
type Request struct {
	Ask    Ask
	Repo   string
	Number int  // 0 when it is about a repo
	Pull   bool // Number is a pull request
	Issues bool // with AskRefresh: the open issues of Repo, not its pull requests
}

type screen int

const (
	homeScreen screen = iota
	needsScreen
	repoScreen
	itemScreen
	issuesScreen
	labelScreen
	screenCount
)

// place is where a screen is: the line the cursor is on, by its number and its key, and how far it is
// scrolled.
type place struct {
	cursor int
	key    string
	offset int
}

// Ref is an issue or a pull request of a repo.
type Ref struct {
	Repo   string
	Number int
	Pull   bool
}

func (r Ref) key() string { return strings.ToLower(r.Repo) + "#" + strconv.Itoa(r.Number) }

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

type detail struct {
	source
	d      *Detail
	loaded bool
}

// App is the board: its data, which screen is open, and where the cursor is on each.
type App struct {
	Now   time.Time
	Where string // in a terminal, in a Rex pane: for the help

	snap      *Snapshot
	snapSrc   source
	items     []Item
	itemsSeen bool
	itemsSrc  source
	pulls     map[string]*pulls
	details   map[string]*detail
	issues    map[string]*issues
	reading   bool // a fresh snapshot is being read

	screen  screen
	back    []screen // the screens to go back to, the last one first
	repo    string   // whose screen is open, or was last
	item    Ref      // whose screen is open, or was last
	places  [screenCount]place
	help    bool
	address string // the address to show, when there is no browser
	page    int    // the lines of the body at the last Draw

	// The issues screen: whose it was last, and its search and label filter.
	issuesRepo string
	query      string
	typing     bool // the search is being typed
	label      string
}

// NewApp returns a board without data yet.
func NewApp(now time.Time, where string) *App {
	return &App{Now: now, Where: where, pulls: map[string]*pulls{}, details: map[string]*detail{}, issues: map[string]*issues{}, page: 10}
}

// SetSnapshot keeps a snapshot read at a time.
func (a *App) SetSnapshot(s *Snapshot, at time.Time) {
	a.snap, a.snapSrc = s, source{at: at}
	a.settle()
}

// SnapshotFailed says why the snapshot couldn't be read; the last one is kept.
func (a *App) SnapshotFailed(err string, at time.Time) {
	a.snapSrc.err, a.snapSrc.errAt = Clean(err), at
}

// SetReading says whether a fresh snapshot is being read, for the header.
func (a *App) SetReading(reading bool) { a.reading = reading }

// SetItems keeps the items read at a time.
func (a *App) SetItems(items []Item, at time.Time) {
	a.items, a.itemsSeen, a.itemsSrc = items, true, source{at: at}
	a.settle()
}

// ItemsFailed says why the items couldn't be read; the last ones are kept.
func (a *App) ItemsFailed(err string, at time.Time) {
	a.itemsSrc.err, a.itemsSrc.errAt = Clean(err), at
}

// SetPulls keeps a repo's pull requests read at a time.
func (a *App) SetPulls(repo string, list []Pull, at time.Time) {
	a.pulls[strings.ToLower(repo)] = &pulls{source: source{at: at}, list: list, loaded: true}
	a.settle()
}

// PullsFailed says why a repo's pull requests couldn't be read; the last ones are kept.
func (a *App) PullsFailed(repo, err string, at time.Time) {
	p := a.pullsOf(repo)
	p.err, p.errAt = Clean(err), at
}

// PullsReadAt is when a repo's pull requests were last read; zero when never.
func (a *App) PullsReadAt(repo string) time.Time { return a.pullsOf(repo).at }

// SetDetail keeps an issue's or a pull request's text read at a time.
func (a *App) SetDetail(r Ref, d *Detail, at time.Time) {
	a.details[r.key()] = &detail{source: source{at: at}, d: d, loaded: true}
}

// DetailFailed says why an item couldn't be read; what was read before is kept.
func (a *App) DetailFailed(r Ref, err string, at time.Time) {
	d := a.detailOf(r)
	d.err, d.errAt = Clean(err), at
}

// DetailReadAt is when an item was last read; zero when never.
func (a *App) DetailReadAt(r Ref) time.Time { return a.detailOf(r).at }

// ShowAddress shows an address to copy, in place of the screen, until the next key.
func (a *App) ShowAddress(url string) { a.address = Clean(url) }

// Repo is the repo whose screen is open, or "" elsewhere.
func (a *App) Repo() string {
	if a.screen == repoScreen {
		return a.repo
	}
	return ""
}

// Item is the item whose screen is open, and whether one is.
func (a *App) Item() (Ref, bool) { return a.item, a.screen == itemScreen }

func (a *App) pullsOf(repo string) *pulls {
	p, ok := a.pulls[strings.ToLower(repo)]
	if !ok {
		p = &pulls{}
		a.pulls[strings.ToLower(repo)] = p
	}
	return p
}

func (a *App) detailOf(r Ref) *detail {
	d, ok := a.details[r.key()]
	if !ok {
		d = &detail{}
		a.details[r.key()] = d
	}
	return d
}

// pick is a line the cursor can be on: what Enter opens, and what o opens in a browser.
type pick struct {
	key  string
	repo string // the repo's screen, when ref is nil and more is false
	ref  *Ref   // an issue or a pull request
	more bool   // the line that opens all of Needs you
	// label is a label to filter the issues by ("" for none), on the label filter.
	label *string
}

// picks are the lines of a screen that the cursor can be on, in order.
func (a *App) picks(s screen) []pick {
	switch s {
	case homeScreen:
		_, _, picks := a.homePicks(a.page)
		return picks
	case needsScreen:
		var out []pick
		for _, n := range a.needs() {
			out = append(out, n.pick())
		}
		return out
	case repoScreen:
		return a.repoPicks()
	case issuesScreen:
		return a.issuePicks()
	case labelScreen:
		return a.labelPicks()
	}
	return nil
}

// settle puts the cursor of each list back on the line it was on, by its key, after the data or the size
// changed; when that line is gone, it stays at the same place in the list.
func (a *App) settle() {
	for _, s := range []screen{homeScreen, needsScreen, repoScreen, issuesScreen, labelScreen} {
		p, picks := &a.places[s], a.picks(s)
		if i := slices.IndexFunc(picks, func(k pick) bool { return k.key == p.key }); p.key != "" && i >= 0 {
			p.cursor = i
		}
		p.cursor = max(0, min(p.cursor, len(picks)-1))
		p.key = ""
		if len(picks) > 0 {
			p.key = picks[p.cursor].key
		}
	}
}

// open goes to a screen; Esc comes back.
func (a *App) open(s screen) {
	a.back = append(a.back, a.screen)
	a.screen = s
	if s == itemScreen {
		a.places[itemScreen] = place{}
	}
}

// openPick opens what a line is about.
func (a *App) openPick(k pick) Request {
	switch {
	case k.label != nil:
		a.label = *k.label
		a.back1()
	case k.more:
		a.open(needsScreen)
		a.places[needsScreen] = place{}
		a.settle()
	case k.ref != nil:
		a.item = *k.ref
		a.open(itemScreen)
		return Request{Ask: AskOpenItem, Repo: k.ref.Repo, Number: k.ref.Number, Pull: k.ref.Pull}
	case k.repo != "":
		if a.screen == repoScreen && strings.EqualFold(a.repo, k.repo) {
			return Request{}
		}
		if !strings.EqualFold(a.repo, k.repo) {
			a.places[repoScreen] = place{}
		}
		a.repo = k.repo
		a.open(repoScreen)
		a.settle()
		return Request{Ask: AskOpenRepo, Repo: k.repo}
	}
	return Request{}
}

// Key acts on a key and says what the board should do next.
func (a *App) Key(k Key) Request {
	if k.Name == KeyCtrlC {
		return Request{Ask: AskQuit}
	}
	if a.help || a.address != "" {
		a.help, a.address = false, ""
		return Request{}
	}
	if a.screen == issuesScreen && a.typing && a.typeKey(k) {
		return Request{}
	}
	if k.Name == KeyRune {
		switch k.Rune {
		case 'q':
			return Request{Ask: AskQuit}
		case '?':
			a.help = true
			return Request{}
		case 'a':
			if a.screen == repoScreen && a.repo != "" {
				return a.openIssues()
			}
			return Request{}
		case '/':
			if a.screen == issuesScreen {
				a.typing = true
			}
			return Request{}
		case 'l':
			if a.screen == issuesScreen {
				a.openLabels()
			}
			return Request{}
		case 'r':
			if a.screen == issuesScreen || a.screen == labelScreen {
				return Request{Ask: AskRefresh, Repo: a.repo, Issues: true}
			}
			if a.screen == itemScreen {
				return Request{Ask: AskRefresh, Repo: a.item.Repo, Number: a.item.Number, Pull: a.item.Pull}
			}
			return Request{Ask: AskRefresh, Repo: a.Repo()}
		case 'o':
			return a.browse()
		case 'k':
			k.Name = KeyUp
		case 'j':
			k.Name = KeyDown
		default:
			return Request{}
		}
	}
	if k.Name == KeyEsc || k.Name == KeyBackspace {
		if a.screen == issuesScreen && a.query != "" { // the search first, then back
			a.query = ""
			a.settle()
			return Request{}
		}
		a.back1()
		return Request{}
	}
	p := &a.places[a.screen]
	step := max(1, a.page-1)
	if a.screen == itemScreen { // no cursor: the keys scroll
		switch k.Name {
		case KeyUp:
			p.offset--
		case KeyDown:
			p.offset++
		case KeyPageUp:
			p.offset -= step
		case KeyPageDown:
			p.offset += step
		case KeyHome:
			p.offset = 0
		case KeyEnd:
			p.offset = 1 << 30 // the drawing keeps it to the end
		}
		p.offset = max(0, p.offset)
		return Request{}
	}
	picks := a.picks(a.screen)
	switch k.Name {
	case KeyUp:
		p.cursor--
	case KeyDown:
		p.cursor++
	case KeyPageUp:
		p.cursor -= step
	case KeyPageDown:
		p.cursor += step
	case KeyHome:
		p.cursor = 0
	case KeyEnd:
		p.cursor = len(picks) - 1
	case KeyEnter:
		if p.cursor < len(picks) {
			return a.openPick(picks[p.cursor])
		}
	}
	p.cursor = max(0, min(p.cursor, len(picks)-1))
	if len(picks) > 0 {
		p.key = picks[p.cursor].key
	}
	return Request{}
}

// back1 goes back to the screen before.
func (a *App) back1() {
	if n := len(a.back); n > 0 {
		a.screen, a.back = a.back[n-1], a.back[:n-1]
		a.settle()
	}
}

// browse asks for the item or pull request on the screen, or under the cursor, in a browser.
func (a *App) browse() Request {
	if a.screen == itemScreen {
		return Request{Ask: AskBrowse, Repo: a.item.Repo, Number: a.item.Number, Pull: a.item.Pull}
	}
	picks := a.picks(a.screen)
	if c := a.places[a.screen].cursor; c < len(picks) && picks[c].ref != nil {
		r := picks[c].ref
		return Request{Ask: AskBrowse, Repo: r.Repo, Number: r.Number, Pull: r.Pull}
	}
	return Request{}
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

func (a *App) repoPicks() []pick {
	var out []pick
	if a.repo == "" {
		return nil
	}
	for _, item := range a.repoItems() {
		out = append(out, pick{key: "item:" + strings.ToLower(item.Ref), ref: &Ref{Repo: item.Repo, Number: item.Number, Pull: item.Kind == "pr"}})
	}
	for _, p := range a.pullsOf(a.repo).list {
		out = append(out, pick{key: "pull:" + strconv.Itoa(p.Number), ref: &Ref{Repo: a.repo, Number: p.Number, Pull: true}})
	}
	return out
}

// snapRepo is a repo in the snapshot, or nil.
func (a *App) snapRepo(name string) *Repo {
	if a.snap == nil {
		return nil
	}
	for i := range a.snap.Repos {
		if sameRepo(a.snap.Repos[i].Name, name) {
			return &a.snap.Repos[i]
		}
	}
	return nil
}

// boardItem is an item of hopper list, or nil.
func (a *App) boardItem(r Ref) *Item {
	for i := range a.items {
		if sameRepo(a.items[i].Repo, r.Repo) && a.items[i].Number == r.Number {
			return &a.items[i]
		}
	}
	return nil
}
