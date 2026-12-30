package screens

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCleanLines(t *testing.T) {
	got := CleanLines("\n\n  first\x1b[1m bold\x1b[0m\r\n\tsecond\u202e\n\n\n\nthird \u009b2Jx\u2028fourth\x1b]0;title\x1b\\ok\n\n")
	want := []string{"  first bold", "    second", "", "third x", "fourthok"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("CleanLines = %q, want %q", got, want)
	}
	if got := CleanLines(""); len(got) != 0 {
		t.Errorf("empty: %q", got)
	}
	for in, want := range map[string]string{
		"cut\x1b":                 "cut",
		"cut\x1b[12":              "cut",
		"osc\x1b]8;;u":            "osc",
		"c1 osc\u009d0;t\u009cok": "c1 oscok",
		"dcs\x1bPq#0\x1b\\ok":     "dcsok",
		"two\x1b(Bchars":          "twochars",
		"bel\x1b]0;t\x07ok":       "belok",
		"plain":                   "plain",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWrap(t *testing.T) {
	for _, tt := range []struct {
		in   string
		n    int
		want []string
	}{
		{"one two three", 7, []string{"one two", "three"}},
		{"  indented words here", 10, []string{"  indented", "  words", "  here"}},
		{"abcdefghij", 4, []string{"abcd", "efgh", "ij"}},
		{"漢字漢字漢", 4, []string{"漢字", "漢字", "漢"}},
		{"", 5, []string{""}},
		{"   ", 5, []string{""}},
		{"x", 0, nil},
		{"a bcdefgh", 3, []string{"a", "bcd", "efg", "h"}},
	} {
		if got := Wrap(tt.in, tt.n); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("Wrap(%q, %d) = %q, want %q", tt.in, tt.n, got, tt.want)
		}
	}
	if got := Pieces("https://github.com/o/r/issues/1", 10); strings.Join(got, "") != "https://github.com/o/r/issues/1" || len(got) != 4 {
		t.Errorf("Pieces = %q", got)
	}
	if got := Pieces("ab", 0); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("Pieces at 0 = %q", got)
	}
}

func TestParseDetail(t *testing.T) {
	for _, text := range []string{`nope`, `null`, `{}`, `{"kind":"x"}`} {
		if _, err := ParseDetail([]byte(text)); err == nil {
			t.Errorf("ParseDetail(%s) is no error", text)
		}
	}
	d, err := ParseDetail([]byte(`{"kind":"pr","number":5,"title":"T\u001b[2J","created_at":"x","comments":[null,{"author":"a","body":""}],
	  "pulls":[null,{"number":5,"check_runs":[null,{"name":"n","state":"passing"}]}]}`))
	if err != nil || !d.Pull || d.Title != "T" || !d.Created.IsZero() || len(d.Comments) != 1 || len(d.Pulls) != 1 || len(d.Pulls[0].Runs) != 1 {
		t.Errorf("got %+v, %v", d, err)
	}
	d = detailOf(t, "item.json")
	if d.Comments[0].Author != "sam" || d.Comments[1].Author != "ana" {
		t.Errorf("the newest comment comes first: %+v", d.Comments)
	}
}

// openItem opens example/shop's item of that number from its repo's screen.
func openItem(t *testing.T, a *App, key string) Request {
	t.Helper()
	if a.screen == homeScreen {
		to(t, a, "repo:example/shop")
		a.Key(Key{Name: KeyEnter})
	}
	to(t, a, key)
	return a.Key(Key{Name: KeyEnter})
}

// An item's screen scrolls, says what it is still loading or couldn't read, and Esc goes back to the line
// it came from.
func TestItemScreen(t *testing.T) {
	a := board(t)
	r := openItem(t, a, "item:example/shop#14")
	ref := Ref{Repo: r.Repo, Number: r.Number}
	got := text(a.Draw(80, 24))
	for _, want := range []string{"Search the catalogue by colour", "In progress · P1 · lane lane-1", "Loading…"} {
		if !strings.Contains(got, want) {
			t.Errorf("before its text: no %q in\n%s", want, got)
		}
	}
	a.DetailFailed(ref, "GitHub \x1b[31msaid no", now)
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "Couldn't read the item at 14:05: GitHub said no. Showing nothing yet.") || strings.Contains(got, "Loading…") {
		t.Errorf("a failed read:\n%s", got)
	}
	a.SetDetail(ref, detailOf(t, "item.json"), now)
	if !a.DetailReadAt(ref).Equal(now) || !a.DetailReadAt(Ref{Repo: "o/x", Number: 1}).IsZero() {
		t.Error("DetailReadAt is off")
	}
	a.Key(Key{Name: KeyEnd})
	got = text(a.Draw(80, 24))
	for _, want := range []string{"more above", "sam, 2026-12-29 11:02", "    Agreed. The list page first.", "ana, 2026-12-27 16:12"} {
		if !strings.Contains(got, want) {
			t.Errorf("at the end: no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "more below") || strings.Contains(got, ">") {
		t.Errorf("at the end, without a cursor:\n%s", got)
	}
	a.Key(Key{Name: KeyPageUp})
	a.Key(Key{Name: KeyUp})
	a.Key(Key{Name: KeyDown})
	a.Key(Key{Name: KeyPageDown})
	a.Key(Key{Name: KeyHome})
	if a.places[itemScreen].offset != 0 {
		t.Errorf("Home: offset %d", a.places[itemScreen].offset)
	}
	a.Key(Key{Name: KeyUp})
	if a.places[itemScreen].offset != 0 {
		t.Errorf("above the top: offset %d", a.places[itemScreen].offset)
	}
	if r := a.Key(Key{Rune: 'o'}); r != (Request{Ask: AskBrowse, Repo: "example/shop", Number: 14}) {
		t.Errorf("o = %v", r)
	}
	a.Key(Key{Name: KeyBackspace})
	if a.Repo() != "example/shop" || a.places[repoScreen].key != "item:example/shop#14" {
		t.Errorf("back on %q, at %q", a.Repo(), a.places[repoScreen].key)
	}
}

func TestItemScreenCases(t *testing.T) {
	a := board(t)
	r := openItem(t, a, "pull:45")
	ref := Ref{Repo: r.Repo, Number: r.Number, Pull: r.Pull}
	if !ref.Pull {
		t.Fatal("a PR's line opens a PR")
	}
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "Pull request · not on hopper's board") {
		t.Errorf("a PR not on the board:\n%s", got)
	}
	a.SetDetail(ref, &Detail{Pull: true, Number: 45, Title: "Bump", State: "merged", Author: "bot",
		Pulls: []DetailPull{{Number: 45, State: "merged", Draft: true, Checks: "passing", RunsTotal: 9,
			Runs: []Check{{"a", "passing"}, {"b", "skipped"}, {"c", "failing"}, {"d", "skipped"}}}}}, now)
	got := text(a.Draw(80, 24))
	for _, want := range []string{"Pull request, merged · not on hopper's board", "Opened by bot\n", "Checks and review",
		"checks passing · review: - · draft · merged", "failing: c", "passing: a", "skipped: b, d", "and 5 more checks", "No text.", "Comments (0)"} {
		if !strings.Contains(got, want) {
			t.Errorf("a PR: no %q in\n%s", want, got)
		}
	}
	a.Key(Key{Name: KeyEsc})
	r = openItem(t, a, "item:example/shop#20")
	a.SetDetail(Ref{Repo: r.Repo, Number: r.Number}, &Detail{Number: 20, Title: "Ask", State: "open", Author: "x", CommentsTotal: 1,
		Comments: []Comment{{Author: "y"}}}, now)
	got = text(a.Draw(80, 24))
	for _, want := range []string{"Issue, open · Todo · P2 · Q2", "Pull requests (0)", "None open.", "Newest comments (1 of 1)", "  y\n    (no text)"} {
		if !strings.Contains(got, want) {
			t.Errorf("an issue without a PR: no %q in\n%s", want, got)
		}
	}
	// A claim without a lane's name, and an item that has gone from the board.
	a.Key(Key{Name: KeyEsc})
	openItem(t, a, "item:example/shop#15")
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "lane claimed") {
		t.Errorf("a claim:\n%s", got)
	}
	a.SetItems([]Item{}, now)
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "Issue · not on hopper's board") {
		t.Errorf("gone from the board:\n%s", got)
	}
	if got := runGroups([]Check{{"x", "cancelled"}, {"y", "passing"}, {"z", "none"}}, false); !reflect.DeepEqual(got, []string{"cancelled: x"}) {
		t.Errorf("runGroups = %q", got)
	}
}

// All of Needs you: entered from Home, scrolled, and each line opens what it is about.
func TestNeedsYou(t *testing.T) {
	a := board(t)
	a.Draw(40, 10)
	to(t, a, "more")
	if r := a.Key(Key{Name: KeyEnter}); r != (Request{}) {
		t.Errorf("Enter on the more line = %v", r)
	}
	got := text(a.Draw(40, 6))
	if !strings.HasPrefix(got, "Needs you") || !strings.Contains(got, "more below") {
		t.Errorf("Needs you, scrolled:\n%s", got)
	}
	a.Key(Key{Name: KeyEnd})
	if got := text(a.Draw(40, 6)); !strings.Contains(got, "> shop  1 held") || !strings.Contains(got, "more above") {
		t.Errorf("Needs you, at its end:\n%s", got)
	}
	if r := a.Key(Key{Rune: 'o'}); r != (Request{}) {
		t.Errorf("o on a repo's line = %v", r)
	}
	if r := a.Key(Key{Name: KeyEnter}); r != (Request{Ask: AskOpenRepo, Repo: "example/shop"}) {
		t.Errorf("Enter on a held line = %v", r)
	}
	a.Key(Key{Name: KeyEsc})
	if a.screen != needsScreen || a.places[needsScreen].cursor != 5 {
		t.Errorf("back on %d at %d", a.screen, a.places[needsScreen].cursor)
	}
	a.Key(Key{Name: KeyHome})
	a.Key(Key{Name: KeyDown})
	a.Key(Key{Name: KeyDown})
	if r := a.Key(Key{Rune: 'o'}); r != (Request{Ask: AskBrowse, Repo: "example/shop", Number: 13}) {
		t.Errorf("o on an item = %v", r)
	}
	a.Key(Key{Name: KeyDown})
	if r := a.Key(Key{Name: KeyEnter}); r != (Request{Ask: AskOpenItem, Repo: "example/shop", Number: 45, Pull: true}) {
		t.Errorf("Enter on a parked car = %v", r)
	}
	a.Key(Key{Name: KeyEsc})
	a.Key(Key{Name: KeyEsc})
	if a.screen != homeScreen || a.places[homeScreen].key != "more" {
		t.Errorf("back on Home at %q", a.places[homeScreen].key)
	}
	// A car without a number is about its repo, and nothing needs you at all.
	a.snap.Repos[1].Parked[0].PR = 0
	for _, n := range a.needs() {
		if strings.Contains(n.text, "PR #0") && n.pick().ref != nil {
			t.Errorf("a car without a number opens an item: %+v", n)
		}
	}
	a.SetItems([]Item{}, now)
	a.SetSnapshot(&Snapshot{Repos: []Repo{}}, now)
	a.open(needsScreen)
	if got := text(a.Draw(40, 6)); !strings.Contains(got, "Nothing needs you.") {
		t.Errorf("nothing:\n%s", got)
	}
}

// The cursor stays on its line when the data changes, the pane changes or an alert comes and goes.
func TestCursorKeepsItsLine(t *testing.T) {
	a := board(t)
	a.Draw(80, 24)
	to(t, a, "repo:example/shop")
	a.SnapshotFailed("down", now)
	a.Draw(80, 24)
	if a.places[homeScreen].key != "repo:example/shop" {
		t.Errorf("an alert came: %q", a.places[homeScreen].key)
	}
	a.Draw(40, 10)
	if a.places[homeScreen].key != "repo:example/shop" || !strings.Contains(text(a.Draw(40, 10)), "> shop") {
		t.Errorf("a smaller pane: %q", a.places[homeScreen].key)
	}
	items := append([]Item{{Ref: "example/shop#99", Repo: "example/shop", Number: 99, Title: "New", Status: "Needs you"}}, a.items...)
	a.SetItems(items, now)
	if a.places[homeScreen].key != "repo:example/shop" {
		t.Errorf("one more needs you: %q", a.places[homeScreen].key)
	}
	// The line it was on is gone: it stays at the same place.
	to(t, a, "repo:example/blog")
	before := a.places[homeScreen].cursor
	a.snap.Repos = a.snap.Repos[1:]
	a.SetSnapshot(a.snap, now)
	if a.places[homeScreen].cursor != before || a.places[homeScreen].key != "repo:example/shop" {
		t.Errorf("gone: cursor %d %q", a.places[homeScreen].cursor, a.places[homeScreen].key)
	}
}

// Without a browser, the whole address is drawn, at any width, and any key goes back.
func TestShowAddress(t *testing.T) {
	url := "https://github.com/example/a-rather-long-repo-name/issues/123456"
	for _, size := range []struct{ w, h int }{{80, 24}, {20, 4}} {
		a := board(t)
		a.ShowAddress(url)
		f := a.Draw(size.w, size.h)
		if len(f.Lines) != size.h {
			t.Errorf("%dx%d: %d lines", size.w, size.h, len(f.Lines))
		}
		if got := strings.Join(f.Lines, ""); !strings.HasPrefix(got, url) {
			t.Errorf("%dx%d: the address isn't whole:\n%s", size.w, size.h, text(f))
		}
		if r := a.Key(Key{Rune: 'q'}); r != (Request{}) || a.address != "" {
			t.Errorf("a key: %v", r)
		}
	}
}

// The header says when the board is being read again, and only for a board a minute old or more.
func TestReading(t *testing.T) {
	a := board(t)
	a.SetReading(true)
	if got := text(a.Draw(80, 24)); !strings.Contains(strings.SplitN(got, "\n", 2)[0], "board read 14:02, 3 min ago, reading…") {
		t.Errorf("reading:\n%s", got)
	}
	a.snap.BoardReadAt = now.Add(-10 * time.Second)
	if got := a.age(); strings.Contains(got, "reading") {
		t.Errorf("a fresh board: %q", got)
	}
	a.SetReading(false)
}

// A pane whose header, alert and keys leave no room for a body draws none, on every screen.
func TestNoRoomForABody(t *testing.T) {
	a := board(t)
	a.SnapshotFailed("down", now)
	check := func(name string) {
		t.Helper()
		if f := a.Draw(20, 4); len(f.Lines) != 4 {
			t.Errorf("%s: %d lines", name, len(f.Lines))
		}
	}
	check("home")
	a.Draw(40, 10)
	to(t, a, "more")
	a.Key(Key{Name: KeyEnter})
	check("needs")
	a.Key(Key{Name: KeyEsc})
	to(t, a, "repo:example/shop")
	a.Key(Key{Name: KeyEnter})
	check("repo")
	a.Key(Key{Name: KeyEnter})
	check("item")
	if got := window([]row{line("a", Plain)}, 0, 0, new(int)); got != nil {
		t.Errorf("window at 0 = %v", got)
	}
}
