package screens

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func pageOf(t *testing.T, name string) *IssuesPage {
	t.Helper()
	text, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParseIssues(text)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// issuesBoard is the made-up board on the open issues of example/shop, with both pages read.
func issuesBoard(t *testing.T) *App {
	t.Helper()
	a := board(t)
	a.Draw(80, 24)
	to(t, a, "repo:example/shop")
	a.Key(Key{Name: KeyEnter})
	if r := a.Key(Key{Rune: 'a'}); r != (Request{Ask: AskOpenIssues, Repo: "example/shop"}) {
		t.Fatalf("a on the repo = %v", r)
	}
	a.SetIssuesLoading("example/shop", true)
	if next := a.SetIssuesPage("example/shop", "", pageOf(t, "issues.json"), now.Add(-90*time.Second)); next != "Y3Vyc29yOnYyOpHOAAAAHg==" {
		t.Fatalf("next = %q", next)
	}
	if next := a.SetIssuesPage("example/shop", "Y3Vyc29yOnYyOpHOAAAAHg==", pageOf(t, "issues-2.json"), now.Add(-80*time.Second)); next != "" {
		t.Fatalf("after the last page, next = %q", next)
	}
	return a
}

func TestIssuesScreens(t *testing.T) {
	for _, size := range []struct{ w, h int }{{80, 24}, {40, 10}, {20, 4}} {
		suffix := "-" + strconv.Itoa(size.w) + "x" + strconv.Itoa(size.h)
		a := issuesBoard(t)
		golden(t, "issues"+suffix, a.Draw(size.w, size.h), size.w, size.h)
		a.Key(Key{Rune: '/'})
		for _, r := range "cache" {
			a.Key(Key{Rune: r})
		}
		golden(t, "issues-typing"+suffix, a.Draw(size.w, size.h), size.w, size.h)
		a.Key(Key{Name: KeyEsc})
		a.Key(Key{Rune: 'l'})
		golden(t, "labels"+suffix, a.Draw(size.w, size.h), size.w, size.h)
		to(t, a, "label:web")
		a.Key(Key{Name: KeyEnter})
		a.Key(Key{Rune: '/'})
		for _, r := range "the" {
			a.Key(Key{Rune: r})
		}
		a.Key(Key{Name: KeyDown})
		a.Key(Key{Name: KeyEnter}) // ends the typing and opens #27
		if _, ok := a.Item(); ok {
			a.Key(Key{Name: KeyEsc})
		}
		golden(t, "issues-filtered"+suffix, a.Draw(size.w, size.h), size.w, size.h)
	}
}

// Everything about a load: shown as it comes the first time, kept whole while it is read again, the cut
// and the failures said plainly.
func TestIssuesLoad(t *testing.T) {
	a := board(t)
	a.Draw(80, 24)
	to(t, a, "repo:example/shop")
	a.Key(Key{Name: KeyEnter})
	a.Key(Key{Rune: 'a'})
	if !a.IssuesStale("example/shop", now, time.Minute) || a.IssuesRepo() != "example/shop" {
		t.Fatal("never read, the issues are stale")
	}
	if got := text(a.Draw(80, 10)); !strings.Contains(got, "No issues read yet") || !strings.Contains(got, "Loading…") {
		t.Errorf("before anything:\n%s", got)
	}
	a.SetIssuesLoading("example/shop", true)
	if got := text(a.Draw(80, 10)); !strings.Contains(got, "Reading the open issues…") || !strings.Contains(got, "reading…") {
		t.Errorf("while the first page is read:\n%s", got)
	}
	a.SetIssuesPage("example/shop", "", pageOf(t, "issues.json"), now.Add(-time.Minute))
	golden(t, "issues-loading-80x10", a.Draw(80, 10), 80, 10)
	a.IssuesFailed("example/shop", "couldn't read the open issues of example/shop (timeout)", now)
	golden(t, "issues-failed-80x10", a.Draw(80, 10), 80, 10)
	if !a.IssuesStale("example/shop", now, time.Hour) {
		t.Error("a first load that failed isn't stale")
	}
	if got := text(a.Draw(80, 4)); strings.Contains(got, "Couldn't") || !strings.Contains(got, "of 15 open issues loaded") {
		t.Errorf("at 4 lines the alert gives way to the line that says what is shown:\n%s", got)
	}

	// The reload after it gathers apart: what was shown stays until it ends.
	a.SetIssuesLoading("example/shop", true)
	a.SetIssuesPage("example/shop", "", &IssuesPage{Total: 9, Next: "x", Issues: []Issue{{Number: 12, Title: "Twelve"}}}, now)
	if got := text(a.Draw(80, 24)); !strings.Contains(got, "#30") || strings.Contains(got, "#12 ") {
		t.Errorf("a reload showed its first page:\n%s", got)
	}
	a.SetIssuesPage("example/shop", "x", &IssuesPage{Total: 9, Issues: []Issue{{Number: 3, Title: "Three"}}}, now)
	if got := text(a.Draw(80, 24)); strings.Contains(got, "#30") || !strings.Contains(got, "#3 ") || !strings.Contains(got, "All 2 open issues") {
		t.Errorf("a reload that ended:\n%s", got)
	}
	if a.IssuesStale("example/shop", now.Add(time.Minute), 2*time.Minute) || !a.IssuesStale("example/shop", now.Add(2*time.Minute), 2*time.Minute) {
		t.Error("whole issues are kept for 2 minutes")
	}
	// A failed reload keeps the whole list, and says what it shows.
	a.SetIssuesLoading("example/shop", true)
	a.SetIssuesPage("example/shop", "", &IssuesPage{Total: 1, Next: "y", Issues: []Issue{{Number: 1, Title: "One"}}}, now.Add(time.Minute))
	a.IssuesFailed("example/shop", "no network", now.Add(time.Minute))
	got := text(a.Draw(80, 24))
	if !strings.Contains(got, "#3 ") || strings.Contains(got, "#1 ") || !strings.Contains(got, "Couldn't read the issues at 14:06: no network. Showing what was read at 14:05.") {
		t.Errorf("a failed reload:\n%s", got)
	}
	if !a.IssuesStale("example/shop", now.Add(time.Minute), time.Hour) {
		t.Error("after a failed load the issues are stale")
	}
	// A reload that fails on its first page leaves a whole list whole.
	a.SetIssuesLoading("example/shop", true)
	a.IssuesFailed("example/shop", "no network", now.Add(time.Minute))
	if got := a.issuesLine(); got != "All 2 open issues · * on hopper's board (0)" {
		t.Errorf("after a reload failed at once: %q", got)
	}
	// A page of a load that isn't running changes nothing.
	if next := a.SetIssuesPage("example/shop", "z", &IssuesPage{Total: 1, Next: "w", Issues: []Issue{{Number: 1}}}, now); next != "" || len(a.issuesOf("example/shop").list) != 2 {
		t.Error("a stray page was kept")
	}
}

// At most MaxIssuePages pages; when GitHub has more, the screen says so.
func TestIssuesCut(t *testing.T) {
	a := issuesBoard(t)
	next := ""
	for page := range MaxIssuePages {
		var list []Issue
		for i := range 100 {
			n := 2000 - page*100 - i
			list = append(list, Issue{Number: n, Title: fmt.Sprintf("Issue %d", n)})
		}
		if next = a.SetIssuesPage("example/shop", next, &IssuesPage{Total: 1234, Next: "c" + strconv.Itoa(page), Issues: list}, now); page < MaxIssuePages-1 && next == "" {
			t.Fatalf("stopped after page %d", page+1)
		}
	}
	if next != "" {
		t.Fatalf("read on after %d pages: %q", MaxIssuePages, next)
	}
	golden(t, "issues-cut-80x10", a.Draw(80, 10), 80, 10)
}

func TestIssuesKeys(t *testing.T) {
	a := issuesBoard(t)
	a.Draw(80, 24)
	// Typed, every key is a letter of the search: q, j, o, r, a, l, ? and /.
	a.Key(Key{Rune: '/'})
	for _, r := range "qjoral?/ " {
		if req := a.Key(Key{Rune: r}); req != (Request{}) {
			t.Errorf("%q while typing = %v", r, req)
		}
	}
	for _, r := range []rune{'\u009b', '\u202e', '\ue000', '\t'} { // C1, bidi, private use, a tab
		a.Key(Key{Rune: r})
	}
	if a.query != "qjoral?/ " || a.screen != issuesScreen || a.help {
		t.Errorf("query %q, screen %d, help %v", a.query, a.screen, a.help)
	}
	if got := a.issuesLine(); got != "Search: qjoral?/ _ · No match" {
		t.Errorf("the line says %q", got)
	}
	for range 9 {
		a.Key(Key{Name: KeyBackspace})
	}
	a.Key(Key{Rune: '1'})
	a.Key(Key{Rune: '2'})
	if got := a.issuesLine(); got != "Search: 12_ · 1 of 15 match" {
		t.Errorf("12 matches %q", got)
	}
	a.Key(Key{Name: KeyBackspace})
	a.Key(Key{Name: KeyBackspace})
	a.Key(Key{Name: KeyBackspace}) // on an empty search, typing ends
	if a.typing {
		t.Error("Backspace on an empty search goes on typing")
	}
	a.Key(Key{Rune: '/'})
	for range maxQuery + 5 {
		a.Key(Key{Rune: 'é'})
	}
	if n := len([]rune(a.query)); n != maxQuery {
		t.Errorf("the search has %d letters, want at most %d", n, maxQuery)
	}
	if r := a.Key(Key{Name: KeyCtrlC}); r.Ask != AskQuit {
		t.Error("Ctrl-C while typing doesn't quit")
	}
	// Esc: the search first, then back.
	a.Key(Key{Name: KeyEsc})
	if a.typing || a.query != "" || a.screen != issuesScreen {
		t.Errorf("Esc while typing: typing %v, query %q, screen %d", a.typing, a.query, a.screen)
	}
	a.Key(Key{Rune: '/'})
	a.Key(Key{Rune: 'z'})
	a.Key(Key{Rune: 'z'})
	a.Key(Key{Name: KeyEnter}) // nothing matches: nothing opens
	if a.typing || a.screen != issuesScreen {
		t.Errorf("Enter on no match: typing %v, screen %d", a.typing, a.screen)
	}
	if got := a.issuesLine(); got != `search "zz" · No match` {
		t.Errorf("the line says %q", got)
	}
	a.Key(Key{Name: KeyBackspace}) // not typing: Backspace is Esc, and clears the search
	if a.query != "" || a.screen != issuesScreen {
		t.Errorf("Backspace with a search: query %q, screen %d", a.query, a.screen)
	}
	// Enter opens the item; Esc comes back to the same line, with the same search and label.
	a.Key(Key{Rune: 'l'})
	to(t, a, "label:bug")
	a.Key(Key{Name: KeyEnter})
	a.Key(Key{Rune: '/'})
	a.Key(Key{Rune: 's'})
	a.Key(Key{Name: KeyDown})
	if r := a.Key(Key{Name: KeyEnter}); r != (Request{Ask: AskOpenItem, Repo: "example/shop", Number: 15}) {
		t.Fatalf("Enter on the second bug = %v", r)
	}
	if r := a.Key(Key{Rune: 'o'}); r != (Request{Ask: AskBrowse, Repo: "example/shop", Number: 15}) {
		t.Errorf("o on the item = %v", r)
	}
	a.Key(Key{Name: KeyEsc})
	if a.screen != issuesScreen || a.label != "bug" || a.query != "s" || a.places[issuesScreen].key != "issue:15" {
		t.Errorf("back: screen %d, label %q, query %q, line %q", a.screen, a.label, a.query, a.places[issuesScreen].key)
	}
	if r := a.Key(Key{Rune: 'o'}); r != (Request{Ask: AskBrowse, Repo: "example/shop", Number: 15}) {
		t.Errorf("o on the list = %v", r)
	}
	if r := a.Key(Key{Rune: 'r'}); r != (Request{Ask: AskRefresh, Repo: "example/shop", Issues: true}) {
		t.Errorf("r on the issues = %v", r)
	}
	// A reload keeps the cursor on its issue.
	a.SetIssuesPage("example/shop", "", &IssuesPage{Total: 3, Issues: []Issue{{Number: 40, Title: "New", Labels: []string{"bug"}}, {Number: 29, Title: "s", Labels: []string{"bug"}}, {Number: 15, Title: "Send", Labels: []string{"bug"}}}}, now)
	if p := a.places[issuesScreen]; p.key != "issue:15" || p.cursor != 1 {
		t.Errorf("after a reload the cursor is on %q (%d)", p.key, p.cursor)
	}
	// The label filter: Esc keeps it; its picker starts on it; No label filter clears it.
	a.Key(Key{Name: KeyEsc}) // the search
	a.Key(Key{Rune: 'l'})
	if a.places[labelScreen].key != "label:bug" {
		t.Errorf("the picker starts on %q", a.places[labelScreen].key)
	}
	if r := a.Key(Key{Rune: 'r'}); r != (Request{Ask: AskRefresh, Repo: "example/shop", Issues: true}) {
		t.Errorf("r on the labels = %v", r)
	}
	if a.IssuesRepo() != "example/shop" {
		t.Error("the label filter is about the issues")
	}
	a.Key(Key{Name: KeyEsc})
	if a.screen != issuesScreen || a.label != "bug" {
		t.Errorf("Esc in the picker: screen %d, label %q", a.screen, a.label)
	}
	a.Key(Key{Name: KeyEsc})
	if a.screen != repoScreen || a.IssuesRepo() != "" {
		t.Errorf("the second Esc is back on screen %d", a.screen)
	}
	// The same repo keeps its filter; another starts without one.
	a.Key(Key{Rune: 'a'})
	if a.label != "bug" {
		t.Error("the same repo lost its label")
	}
	a.Key(Key{Rune: 'l'})
	to(t, a, "label:")
	a.Key(Key{Name: KeyEnter})
	if a.label != "" || a.screen != issuesScreen {
		t.Errorf("No label filter: label %q, screen %d", a.label, a.screen)
	}
	a.Key(Key{Rune: 'l'})
	to(t, a, "label:bug")
	a.Key(Key{Name: KeyEnter})
	a.Key(Key{Name: KeyEsc})
	a.Key(Key{Name: KeyEsc})
	a.Key(Key{Name: KeyEsc})
	to(t, a, "repo:example/blog")
	a.Key(Key{Name: KeyEnter})
	a.Key(Key{Rune: 'a'})
	if a.label != "" || a.query != "" || a.places[issuesScreen] != (place{}) {
		t.Errorf("another repo: label %q, query %q, place %+v", a.label, a.query, a.places[issuesScreen])
	}
	// a, / and l do nothing elsewhere.
	a.Key(Key{Name: KeyEsc})
	a.Key(Key{Name: KeyEsc})
	for _, r := range "a/l" {
		if req := a.Key(Key{Rune: r}); req != (Request{}) || a.screen != homeScreen || a.typing {
			t.Errorf("%q on Home = %v, screen %d", r, req, a.screen)
		}
	}
}

// The help is drawn over the issues without their line, and says the new keys.
func TestIssuesHelp(t *testing.T) {
	a := issuesBoard(t)
	a.Key(Key{Rune: '?'})
	got := text(a.Draw(80, 30))
	if strings.Contains(got, "open issues") && strings.Contains(got, "on hopper's board") {
		t.Errorf("the help shows the issues' line:\n%s", got)
	}
	for _, want := range []string{"a            a repo's open issues", "/            search", "l            filter"} {
		if !strings.Contains(got, want) {
			t.Errorf("the help doesn't say %q:\n%s", want, got)
		}
	}
}

func TestFootersFit(t *testing.T) {
	for _, f := range footers {
		if Width(f) > 80 {
			t.Errorf("%q is %d columns", f, Width(f))
		}
	}
}

func TestLabelsCut(t *testing.T) {
	a := issuesBoard(t)
	a.SetIssuesPage("example/shop", "", &IssuesPage{Total: 2, Issues: []Issue{{Number: 2, Title: "Two", Labels: []string{"b", "a"}, LabelsCut: true}, {Number: 1, Title: "One"}}}, now)
	a.Key(Key{Rune: 'l'})
	got := text(a.Draw(80, 10))
	if !strings.Contains(got, "only their first 20 are counted") || strings.Index(got, "a 1") > strings.Index(got, "b 1") {
		t.Errorf("the labels:\n%s", got)
	}
	a.SetIssuesPage("example/shop", "", &IssuesPage{Total: 1, Issues: []Issue{{Number: 1, Title: "One"}}}, now)
	if got := text(a.Draw(80, 10)); !strings.Contains(got, "The loaded issues have no labels.") {
		t.Errorf("no labels:\n%s", got)
	}
	a.Key(Key{Name: KeyEsc})
	a.SetIssuesPage("example/shop", "", &IssuesPage{Total: 0}, now)
	if got := text(a.Draw(80, 10)); !strings.Contains(got, "No open issues.") || !strings.Contains(got, "All 0 open issues") {
		t.Errorf("none open:\n%s", got)
	}
}

func TestParseIssues(t *testing.T) {
	p := pageOf(t, "issues-2.json")
	if p.Total != 15 || p.Next != "" || len(p.Issues) != 8 {
		t.Fatalf("got %+v", p)
	}
	if got := p.Issues[4].Labels; len(got) != 1 || got[0] != "bug" {
		t.Errorf("a label of control characters stayed: %q", got)
	}
	if got := p.Issues[7].Title; got != "Old prices stay in the cache" {
		t.Errorf("the title is %q", got)
	}
	for _, bad := range []string{"", "nope", "null", `{"issues":[]}`, `{"total":1}`, `{"total":1,"issues":[null]}`} {
		if _, err := ParseIssues([]byte(bad)); err == nil {
			t.Errorf("%q gave no error", bad)
		}
	}
}
