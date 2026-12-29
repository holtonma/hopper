package screens

import (
	"strings"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                                  "plain",
		"\x1b[2Jwiped":                           "wiped",
		"a\x1b]8;;https://x\x07link\x1b]8;;\x07": "alink",
		"c1\u009b31mred":                         "c1red",
		"bidi\u202egnirts":                       "bidignirts",
		"nul\x00byte":                            "nulbyte",
		"two\nlines\r\nand\ttab":                 "two lines and tab",
		"bad\xff\xfeutf8":                        "badutf8",
		"  sep\u2028arated  ":                    "sep arated",
		"zero\u200bwidth":                        "zerowidth",
		"wide 漢字 é":                              "wide 漢字 é",
		"private\ue000use":                       "privateuse",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWidth(t *testing.T) {
	for _, tt := range []struct {
		in   string
		w    int
		cut3 string
	}{
		{"abc", 3, "abc"}, {"abcd", 4, "ab…"}, {"漢字漢", 6, "漢…"}, {"e\u0301e\u0301e\u0301e", 4, "e\u0301e\u0301…"},
		{"🚀x", 3, "🚀x"}, {"", 0, ""}, {"\U00020000", 2, "\U00020000"}, {"한국어", 6, "한…"},
	} {
		if got := Width(tt.in); got != tt.w {
			t.Errorf("Width(%q) = %d, want %d", tt.in, got, tt.w)
		}
		if got := Cut(tt.in, 3); got != tt.cut3 || Width(got) > 3 {
			t.Errorf("Cut(%q, 3) = %q, want %q", tt.in, got, tt.cut3)
		}
	}
	if Cut("abc", 0) != "" || Fit("ab", 4) != "ab  " || Right("ab", 4) != "  ab" || Fit("漢字漢", 5) != "漢字…" {
		t.Error("Cut, Fit or Right is off")
	}
}

// The keys move the cursor within its screen, open a repo, go back, refresh, show the help and quit.
func TestKeys(t *testing.T) {
	a := board(t)
	a.Draw(80, 24)
	press := func(k Key) Request { return a.Key(k) }
	home := &a.places[homeScreen]
	if r := press(Key{Name: KeyRune, Rune: 'r'}); r != (Request{Ask: AskRefresh}) {
		t.Errorf("r on Home = %v", r)
	}
	for _, k := range []Key{{Name: KeyEsc}, {Name: KeyBackspace}, {Name: KeyUp}, {Name: KeyRune, Rune: 'x'}} {
		if r := press(k); r != (Request{}) || a.Repo() != "" || home.cursor != 0 {
			t.Errorf("%v on Home = %v, cursor %d", k, r, home.cursor)
		}
	}
	press(Key{Name: KeyEnd})
	if home.cursor != 7 || home.key != "repo:example/shop" {
		t.Errorf("End: cursor %d %q (6 for you and 2 repos)", home.cursor, home.key)
	}
	press(Key{Name: KeyHome})
	press(Key{Name: KeyRune, Rune: 'j'})
	press(Key{Name: KeyRune, Rune: 'j'})
	if home.cursor != 2 {
		t.Errorf("j j: cursor %d", home.cursor)
	}
	press(Key{Name: KeyRune, Rune: 'k'})
	press(Key{Name: KeyPageDown})
	press(Key{Name: KeyPageDown})
	if home.cursor != 7 {
		t.Errorf("PgDn: cursor %d, want the last", home.cursor)
	}
	if r := press(Key{Name: KeyEnter}); r != (Request{Ask: AskOpenRepo, Repo: "example/shop"}) || a.Repo() != "example/shop" {
		t.Fatalf("Enter = %v", r)
	}
	a.Draw(80, 10)
	repo := &a.places[repoScreen]
	press(Key{Name: KeyPageDown})
	if repo.cursor != a.page-1 {
		t.Errorf("PgDn: cursor %d, page %d", repo.cursor, a.page)
	}
	press(Key{Name: KeyPageDown})
	press(Key{Name: KeyPageDown})
	if repo.cursor != 10 {
		t.Errorf("PgDn to the end: cursor %d, want 10 (7 items and 4 PRs)", repo.cursor)
	}
	f := a.Draw(80, 10)
	if !strings.Contains(text(f), "> #46") || !strings.Contains(text(f), "more above") {
		t.Errorf("the last PR isn't in sight:\n%s", text(f))
	}
	if r := press(Key{Name: KeyRune, Rune: 'o'}); r != (Request{Ask: AskBrowse, Repo: "example/shop", Number: 46, Pull: true}) {
		t.Errorf("o on a PR = %v", r)
	}
	if r := press(Key{Name: KeyEnter}); r != (Request{Ask: AskOpenItem, Repo: "example/shop", Number: 46, Pull: true}) {
		t.Errorf("Enter on a PR = %v", r)
	}
	if r := press(Key{Name: KeyRune, Rune: 'r'}); r != (Request{Ask: AskRefresh, Repo: "example/shop", Number: 46, Pull: true}) {
		t.Errorf("r on an item = %v", r)
	}
	if ref, open := a.Item(); !open || ref.Number != 46 || a.Repo() != "" {
		t.Errorf("Item() = %v %v", ref, open)
	}
	press(Key{Name: KeyEsc})
	if repo.cursor != 10 || a.Repo() != "example/shop" {
		t.Errorf("Esc from the item: cursor %d", repo.cursor)
	}
	press(Key{Name: KeyPageUp})
	press(Key{Name: KeyPageUp})
	press(Key{Name: KeyPageUp})
	if repo.cursor != 0 {
		t.Errorf("PgUp: cursor %d", repo.cursor)
	}
	if r := press(Key{Name: KeyRune, Rune: 'r'}); r != (Request{Ask: AskRefresh, Repo: "example/shop"}) {
		t.Errorf("r on a repo = %v", r)
	}
	press(Key{Name: KeyRune, Rune: '?'})
	if f := a.Draw(80, 24); !strings.Contains(text(f), "any key closes it") || !strings.Contains(text(f), "Running in a terminal.") {
		t.Errorf("help:\n%s", text(f))
	}
	if r := press(Key{Name: KeyRune, Rune: 'q'}); r != (Request{}) || a.help {
		t.Errorf("a key in the help = %v: it only closes the help", r)
	}
	press(Key{Name: KeyEsc})
	if a.Repo() != "" || home.cursor != 7 {
		t.Errorf("Esc: repo %q, cursor %d: back on Home where it was", a.Repo(), home.cursor)
	}
	press(Key{Name: KeyRune, Rune: '?'})
	if r := press(Key{Name: KeyCtrlC}); r.Ask != AskQuit {
		t.Errorf("Ctrl-C in the help = %v", r)
	}
	press(Key{Name: KeyEsc}) // closes the help
	if r := press(Key{Name: KeyRune, Rune: 'o'}); r != (Request{}) {
		t.Errorf("o on a repo's line = %v", r)
	}
	if r := press(Key{Name: KeyRune, Rune: 'q'}); r.Ask != AskQuit {
		t.Errorf("q = %v", r)
	}
}

func TestLoading(t *testing.T) {
	a := NewApp(now, "")
	if got := text(a.Draw(40, 5)); !strings.Contains(got, "Loading…") {
		t.Errorf("before the data:\n%s", got)
	}
	if r := a.Key(Key{Name: KeyEnter}); r != (Request{}) {
		t.Errorf("Enter without data = %v", r)
	}
	a.SnapshotFailed("can't \x1b[2Jread the board", now)
	got := text(a.Draw(80, 6))
	if !strings.Contains(got, "Nothing to show yet.") ||
		!strings.Contains(got, "Couldn't read the map at 14:05: can't read the board. Showing nothing yet.") {
		t.Errorf("a failed first read:\n%s", got)
	}
	a.SetSnapshot(&Snapshot{Repos: []Repo{}}, now)
	if got := text(a.Draw(80, 8)); !strings.Contains(got, "Loading the items…") || !strings.Contains(got, "Nothing in work.") ||
		strings.Contains(got, "board read") {
		t.Errorf("an empty snapshot:\n%s", got)
	}
	a.SetItems(nil, now)
	if got := text(a.Draw(80, 8)); !strings.Contains(got, "Nothing needs you.") {
		t.Errorf("nothing needs you:\n%s", got)
	}
}

// What couldn't be read is said in one line, and the last data stays.
func TestAlerts(t *testing.T) {
	a := board(t)
	at := now.Add(time.Minute)
	a.ItemsFailed("hopper list didn't finish in 1m30s", at)
	if got := a.alert(); got != "Couldn't read the items at 14:06: hopper list didn't finish in 1m30s. Showing what was read at 14:04." {
		t.Errorf("items: %q", got)
	}
	a.SetItems(a.items, at)
	a.snap.BoardError = "GitHub can't be reached"
	if got := a.alert(); got != "GitHub couldn't be read: GitHub can't be reached. Showing the board read at 14:02." {
		t.Errorf("board: %q", got)
	}
	a.snap.BoardReadAt = time.Time{}
	if got := a.alert(); got != "GitHub couldn't be read: GitHub can't be reached. Showing an older board." {
		t.Errorf("board without a time: %q", got)
	}
	a.snap.BoardError = ""
	to(t, a, "repo:example/shop")
	a.Key(Key{Name: KeyEnter})
	a.PullsFailed("example/shop", "GitHub didn't list all open pull requests", at)
	if got := a.alert(); !strings.HasPrefix(got, "Couldn't read the pull requests at 14:06") {
		t.Errorf("pulls: %q", got)
	}
	if !a.PullsReadAt("example/shop").Equal(now.Add(-20*time.Second)) || !a.PullsReadAt("o/none").IsZero() {
		t.Error("PullsReadAt is off")
	}
	a.SnapshotFailed("no map", at)
	if got := a.alert(); !strings.HasPrefix(got, "Couldn't read the map") {
		t.Errorf("the map's failure comes first: %q", got)
	}
}

func TestRepoScreenCases(t *testing.T) {
	a := board(t)
	to(t, a, "repo:example/blog")
	a.Key(Key{Name: KeyEnter}) // example/blog, whose pull requests aren't read yet
	got := text(a.Draw(80, 24))
	for _, want := range []string{
		"Trains: stopped; departures wait", "Last train 20261229-2: revert-failed", "PR #9", "Loading…", "Q1 Draft posts",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	a.SetPulls("example/blog", []Pull{}, now)
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "None open.") {
		t.Errorf("no pull requests:\n%s", got)
	}
	a.SetSnapshot(&Snapshot{Repos: []Repo{{Name: "example/blog"}}}, now) // the repo with nothing of its own
	a.SetItems([]Item{}, now)
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "Nothing on hopper's board.") {
		t.Errorf("no items:\n%s", got)
	}
	a.SetSnapshot(&Snapshot{Repos: []Repo{}}, now)
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "Not in the map's snapshot.") {
		t.Errorf("a repo that left the snapshot:\n%s", got)
	}
	a.SetPulls("example/blog", []Pull{{Number: 3, Title: "x", Checks: "none"}}, now)
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "#3    x") {
		t.Errorf("a pull request without a repo in the snapshot:\n%s", got)
	}
}

func TestTrainLines(t *testing.T) {
	for _, tt := range []struct {
		repo Repo
		want string
	}{
		{Repo{Signal: "off"}, "Trains: off"},
		{Repo{Signal: "wait", MergeOnly: true}, "Trains: wait; merge only, nothing to deploy"},
		{Repo{Signal: "wait", Enabled: true}, "Trains: wait\nAt the last check: 0 ready, 0 parked"},
		{Repo{Signal: "go", Train: &Train{ID: "1", Phase: "review", Cars: []Car{{}, {}}}}, "Trains: go, the deploy window is open\nOpen train 1: review, 2 cars"},
		{Repo{Signal: "wait", Assembly: &Assembly{ID: "2", Testing: 3}}, "Trains: wait\nPutting together train 2, testing 3"},
	} {
		if got := strings.Join(trainLines(&tt.repo), "\n"); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
	if trainCell(Repo{Signal: "wait", Assembly: &Assembly{}}) != "wait, building" {
		t.Error("an assembly is building")
	}
	for decision, want := range map[string]string{"approved": "approved", "changes_requested": "changes", "review_required": "to review", "": "-", "odd": "odd"} {
		if review(decision) != want {
			t.Errorf("review(%q) = %q", decision, review(decision))
		}
	}
	r := &Repo{Parked: []Car{{PR: 5}}}
	if carState(r, Pull{Number: 5}) != "parked" || carState(nil, Pull{Number: 5}) != "" || carState(r, Pull{Number: 6}) != "" {
		t.Error("carState is off")
	}
}

func TestAgo(t *testing.T) {
	for d, want := range map[time.Duration]string{
		10 * time.Second: "just now", 5 * time.Minute: "5 min ago", 3 * time.Hour: "3 h ago", 72 * time.Hour: "3 days ago",
	} {
		if got := ago(now.Add(-d), now); got != want {
			t.Errorf("ago(%s) = %q, want %q", d, got, want)
		}
	}
}

// In a pane too small to say what is left out, the cursor stays in sight.
func TestSmallWindow(t *testing.T) {
	a := NewApp(now, "")
	var rows []row
	for i := range 10 {
		rows = append(rows, row{"r", Plain, i})
	}
	if got := window(rows, 7, 2, new(int)); len(got) != 2 || got[1].pick != 7 {
		t.Errorf("window = %v", got)
	}
	if got := window(rows, 0, 2, new(int)); got[0].pick != 0 {
		t.Errorf("window = %v", got)
	}
	if got := window(rows, -1, 4, new(int)); len(got) != 4 || got[0].pick != 0 {
		t.Errorf("without a cursor: %v", got)
	}
	if got := text(a.Draw(10, 3)); !strings.Contains(got, "Make the …") {
		t.Errorf("too small:\n%s", got)
	}
}

func TestParseErrors(t *testing.T) {
	for _, text := range []string{`nope`, `{"v":1,"repos":[]}`, `{"v":2}`, `{"repos":[]}`} {
		if _, err := ParseSnapshot([]byte(text)); err == nil {
			t.Errorf("ParseSnapshot(%s) is no error", text)
		}
	}
	snap, err := ParseSnapshot([]byte(`{"v":2,"board":{"read_at":null,"error":"x\u001b"},"repos":[{"repo":"o/a","train":{"cars":[{"pr":1e30}]}}]}`))
	if err != nil || snap.BoardError != "x" || !snap.BoardReadAt.IsZero() || snap.Repos[0].Train.Cars[0].PR != 0 {
		t.Errorf("got %+v, %v", snap, err)
	}
	for _, text := range []string{`nope`, `null`, `[null]`, `{}`} {
		if _, err := ParseItems([]byte(text)); err == nil {
			t.Errorf("ParseItems(%s) is no error", text)
		}
		if _, err := ParsePulls([]byte(text)); err == nil {
			t.Errorf("ParsePulls(%s) is no error", text)
		}
	}
}

// The help starts at its top, also after the screen under it was scrolled, which keeps its place.
func TestHelpFromItsTop(t *testing.T) {
	a := board(t)
	to(t, a, "repo:example/shop")
	a.Key(Key{Name: KeyEnter})
	a.Key(Key{Name: KeyEnd})
	a.Draw(80, 8)
	before := a.places[repoScreen].offset
	a.Key(Key{Rune: '?'})
	if got := text(a.Draw(80, 8)); !strings.Contains(got, "↑ ↓ or k j   move") || strings.Contains(got, "more above") {
		t.Errorf("help:\n%s", got)
	}
	a.Key(Key{Rune: 'x'})
	if a.places[repoScreen].offset != before || before == 0 {
		t.Errorf("offset %d after the help, %d before", a.places[repoScreen].offset, before)
	}
}

func TestStoppedAndStoreRelease(t *testing.T) {
	a := board(t)
	a.snap.Repos[1].Counts.StoreRelease = 2
	got := needTexts(a)
	for _, want := range []string{"blog  departures are stopped: hopper train start example/blog",
		"shop  3 held for you (needs-owner 1, store-release 2)"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
}

// With one owner, Home leaves it out of names; with owners that differ, it keeps them.
func TestOwnerLeftOut(t *testing.T) {
	a := board(t)
	home := text(a.Draw(80, 24))
	for _, want := range []string{"  blog ", "> blog  train", "  shop#13  Pick a payment provider", "  shop PR #45  parked", "hopper train start example/blog"} {
		if !strings.Contains(home, want) {
			t.Errorf("one owner: no %q in\n%s", want, home)
		}
	}
	if strings.Contains(strings.ReplaceAll(home, "train start example/blog", ""), "example/") {
		t.Errorf("one owner, and still in a name:\n%s", home)
	}
	a.snap.Repos[1].Name = "other/shop"
	home = text(a.Draw(80, 24))
	for _, want := range []string{"  example/blog ", "  other/shop ", "example/shop#13  Pick"} {
		if !strings.Contains(home, want) {
			t.Errorf("two owners: no %q in\n%s", want, home)
		}
	}
	to(t, a, "repo:other/shop")
	a.Key(Key{Name: KeyEnter})
	if got := text(a.Draw(80, 24)); !strings.HasPrefix(got, "other/shop ") {
		t.Errorf("a repo's own screen keeps its whole name:\n%s", got)
	}
}

func needTexts(a *App) string {
	var texts []string
	for _, n := range a.needs() {
		texts = append(texts, n.text)
	}
	return strings.Join(texts, "\n")
}
