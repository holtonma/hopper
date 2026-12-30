package screens

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A repo's open issues: all of them, those on hopper's board and those not, the newest first, with a search
// as you type over number and title, and a filter by label. They come from hopper board-issues, one page of
// 100 at a time, and are kept for the board's life.

// MaxIssuePages is how many pages of issues one load reads at most: the newest 1000. When GitHub has more,
// the screen says so.
const MaxIssuePages = 10

// maxQuery is how long a search may be, in characters.
const maxQuery = 100

// Issue is one open issue of hopper board-issues.
type Issue struct {
	Number int
	Title  string
	Labels []string
	// LabelsCut says that it has more labels than GitHub gave (its first 20).
	LabelsCut bool
}

// IssuesPage is one page of hopper board-issues.
type IssuesPage struct {
	Total  int
	Next   string // the cursor of the next page, or "" after the last
	Issues []Issue
}

// ParseIssues reads what hopper board-issues printed.
func ParseIssues(text []byte) (*IssuesPage, error) {
	var in *struct {
		Total  *float64
		Next   string
		Issues []*struct {
			Number      float64
			Title       string
			Labels      []string
			LabelsTotal float64 `json:"labels_total"`
		}
	}
	if err := json.Unmarshal(text, &in); err != nil || in == nil || in.Total == nil || in.Issues == nil {
		return nil, errors.New("hopper board-issues printed something that isn't its JSON")
	}
	p := &IssuesPage{Total: whole(*in.Total), Next: in.Next}
	for _, i := range in.Issues {
		if i == nil {
			return nil, errors.New("hopper board-issues gave an empty issue")
		}
		issue := Issue{Number: whole(i.Number), Title: Clean(i.Title), LabelsCut: whole(i.LabelsTotal) > len(i.Labels)}
		for _, l := range i.Labels {
			if l := Clean(l); l != "" { // a label of nothing but control characters would be taken for no filter
				issue.Labels = append(issue.Labels, l)
			}
		}
		p.Issues = append(p.Issues, issue)
	}
	return p, nil
}

// issues are a repo's open issues as the board keeps them.
type issues struct {
	source
	list    []Issue // what is shown
	total   int     // how many GitHub says are open
	whole   bool    // the last load ended: list is all GitHub gave, up to the page cap
	cut     bool    // GitHub had more than MaxIssuePages pages
	loading bool    // a load runs

	// The load that runs: its pages gather here. A first load shows them as they come; a reload replaces the
	// list only when it ends.
	gather []Issue
	seen   map[int]bool
	pages  int
	early  bool // a first load: the pages are shown as they come
}

func (a *App) issuesOf(repo string) *issues {
	key := strings.ToLower(repo)
	s, ok := a.issues[key]
	if !ok {
		s = &issues{}
		a.issues[key] = s
	}
	return s
}

// SetIssuesLoading says that a load of a repo's issues starts, or has ended.
func (a *App) SetIssuesLoading(repo string, loading bool) {
	s := a.issuesOf(repo)
	s.loading = loading
	if loading {
		s.early = s.at.IsZero() && len(s.list) == 0
	}
}

// SetIssuesPage keeps a page of a repo's issues, read after cursor ("" for the first page) at a time. It
// returns the cursor of the page to read next, or "" when the load has ended.
func (a *App) SetIssuesPage(repo, cursor string, p *IssuesPage, at time.Time) string {
	s := a.issuesOf(repo)
	if cursor == "" {
		s.gather, s.seen, s.pages = nil, map[int]bool{}, 0
		s.early = s.at.IsZero() && len(s.list) == 0
	}
	if s.seen == nil { // a page of a load that isn't running: nothing to add it to
		return ""
	}
	for _, issue := range p.Issues {
		if !s.seen[issue.Number] { // an issue opened while the pages are read moves the others down a place
			s.seen[issue.Number] = true
			s.gather = append(s.gather, issue)
		}
	}
	s.pages++
	next := p.Next
	if s.pages >= MaxIssuePages {
		next = ""
	}
	if s.early || next == "" {
		s.list, s.total, s.at, s.err = slices.Clone(s.gather), p.Total, at, ""
	}
	if next == "" {
		s.whole, s.cut, s.loading, s.early = true, p.Next != "", false, false
		s.gather, s.seen = nil, nil
	}
	a.settle()
	return next
}

// IssuesFailed says why a load of a repo's issues failed. What was shown stays: the last whole list, or the
// pages a first load got, which stay marked as not whole.
func (a *App) IssuesFailed(repo, err string, at time.Time) {
	s := a.issuesOf(repo)
	s.err, s.errAt = Clean(err), at
	s.loading, s.gather, s.seen = false, nil, nil
	if s.early {
		s.whole = false
	}
}

// IssuesStale says whether opening a repo's issues should read them: never read, the last load failed or
// didn't end, or they are older than kept.
func (a *App) IssuesStale(repo string, now time.Time, kept time.Duration) bool {
	s := a.issuesOf(repo)
	return s.at.IsZero() || !s.whole || s.err != "" || now.Sub(s.at) >= kept
}

// IssuesRepo is the repo whose issues, or label filter, are on the screen, or "".
func (a *App) IssuesRepo() string {
	if a.screen == issuesScreen || a.screen == labelScreen {
		return a.repo
	}
	return ""
}

// openIssues opens the open repo's issues. Another repo's start without a search or a filter.
func (a *App) openIssues() Request {
	if !strings.EqualFold(a.issuesRepo, a.repo) {
		a.places[issuesScreen] = place{}
		a.query, a.typing, a.label, a.issuesRepo = "", false, "", a.repo
	}
	a.open(issuesScreen)
	a.settle()
	return Request{Ask: AskOpenIssues, Repo: a.repo}
}

// openLabels opens the label filter, with the cursor on the label in use.
func (a *App) openLabels() {
	a.open(labelScreen)
	a.places[labelScreen] = place{key: "label:" + strings.ToLower(a.label)}
	a.settle()
}

// typeKey acts on a key while a search is typed; it says whether the key is taken.
func (a *App) typeKey(k Key) bool {
	switch k.Name {
	case KeyRune:
		if unicode.IsPrint(k.Rune) && !unicode.Is(unicode.Co, k.Rune) && utf8.RuneCountInString(a.query) < maxQuery {
			a.query += string(k.Rune)
			a.settle()
		}
		return true
	case KeyBackspace:
		if a.query == "" {
			a.typing = false
		} else {
			_, size := utf8.DecodeLastRuneInString(a.query)
			a.query = a.query[:len(a.query)-size]
			a.settle()
		}
		return true
	case KeyEsc:
		a.query, a.typing = "", false
		a.settle()
		return true
	case KeyEnter:
		a.typing = false // and Enter opens the line under the cursor
	}
	return false
}

// shownIssues are the open repo's issues that the label and the search let through, in GitHub's order.
func (a *App) shownIssues() []Issue {
	all := a.issuesOf(a.repo).list
	if a.label == "" && a.query == "" {
		return all
	}
	query := strings.ToLower(a.query)
	var out []Issue
	for _, issue := range all {
		if a.label != "" && !slices.ContainsFunc(issue.Labels, func(l string) bool { return strings.EqualFold(l, a.label) }) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower("#"+strconv.Itoa(issue.Number)+" "+issue.Title), query) {
			continue
		}
		out = append(out, issue)
	}
	return out
}

func (a *App) issuePicks() []pick {
	var out []pick
	for _, issue := range a.shownIssues() {
		out = append(out, pick{key: "issue:" + strconv.Itoa(issue.Number), ref: &Ref{Repo: a.repo, Number: issue.Number}})
	}
	return out
}

// labelCount is a label of the loaded issues and how many have it.
type labelCount struct {
	name string
	n    int
}

// labels are the labels of the open repo's loaded issues, the most used first, then by name.
func (a *App) labels() (out []labelCount, cut bool) {
	at := map[string]int{}
	for _, issue := range a.issuesOf(a.repo).list {
		cut = cut || issue.LabelsCut
		for _, l := range issue.Labels {
			key := strings.ToLower(l)
			if i, ok := at[key]; ok {
				out[i].n++
				continue
			}
			at[key] = len(out)
			out = append(out, labelCount{l, 1})
		}
	}
	slices.SortStableFunc(out, func(x, y labelCount) int {
		return cmp.Or(cmp.Compare(y.n, x.n), cmp.Compare(strings.ToLower(x.name), strings.ToLower(y.name)))
	})
	return out, cut
}

func (a *App) labelPicks() []pick {
	none := ""
	out := []pick{{key: "label:", label: &none}}
	all, _ := a.labels()
	for _, l := range all {
		name := l.name
		out = append(out, pick{key: "label:" + strings.ToLower(name), label: &name})
	}
	return out
}

// onBoard is how many of the issues are on hopper's board.
func (a *App) onBoard(list []Issue) int {
	n := 0
	for _, issue := range list {
		if a.boardItem(Ref{Repo: a.repo, Number: issue.Number}) != nil {
			n++
		}
	}
	return n
}

// issuesLine is the line under the header of the issues: what is filtered, and how many are shown.
func (a *App) issuesLine() string {
	s := a.issuesOf(a.repo)
	shown := a.shownIssues()
	match := "No match"
	if len(shown) > 0 {
		match = fmt.Sprintf("%d of %d match", len(shown), len(s.list))
	}
	if a.typing {
		return "Search: " + a.query + "_ · " + match // the query is only printable characters
	}
	var parts []string
	if a.label != "" {
		parts = append(parts, "Label "+a.label)
	}
	if a.query != "" {
		parts = append(parts, fmt.Sprintf("search %q", a.query))
	}
	if len(parts) > 0 {
		return strings.Join(append(parts, match), " · ")
	}
	switch {
	case s.at.IsZero() && len(s.list) == 0 && s.loading:
		return "Reading the open issues…"
	case s.at.IsZero() && len(s.list) == 0:
		return "No issues read yet"
	}
	all := fmt.Sprintf("All %d open issues", len(s.list))
	if !s.whole || s.cut {
		all = fmt.Sprintf("%d of %d open issues loaded", len(s.list), s.total)
	}
	return all + fmt.Sprintf(" · * on hopper's board (%d)", a.onBoard(s.list))
}

// issuesAge says when the issues on the screen were read.
func (a *App) issuesAge() string {
	s := a.issuesOf(a.repo)
	age := ""
	if !s.at.IsZero() {
		age = "issues read " + a.clock(s.at) + ", " + ago(s.at, a.Now)
	}
	if s.loading {
		if age == "" {
			return "reading…"
		}
		age += ", reading…"
	}
	return age
}

// issuesRows are the open repo's issues that the filters let through.
func (a *App) issuesRows(w int) []row {
	s := a.issuesOf(a.repo)
	var rows []row
	switch {
	case s.cut:
		rows = append(rows, line(fmt.Sprintf("Showing the newest %d of %d; search and the label filter cover only these.", len(s.list), s.total), Dim))
	case !s.whole && len(s.list) > 0 && s.loading:
		rows = append(rows, line(fmt.Sprintf("Loaded %d of %d, reading more…", len(s.list), s.total), Dim))
	case !s.whole && len(s.list) > 0:
		rows = append(rows, line(fmt.Sprintf("Loaded %d of %d; the rest couldn't be read: r tries again.", len(s.list), s.total), Dim))
	}
	shown := a.shownIssues()
	switch {
	case s.at.IsZero() && len(s.list) == 0 && s.err == "":
		return append(rows, line("Loading…", Dim))
	case s.at.IsZero() && len(s.list) == 0:
		return append(rows, line("Nothing to show yet.", Plain))
	case len(s.list) == 0:
		return append(rows, line("No open issues.", Plain))
	case len(shown) == 0:
		return append(rows, line("No issue matches.", Plain))
	}
	for i, issue := range shown {
		mark, pri, state := "  ", "", ""
		if item := a.boardItem(Ref{Repo: a.repo, Number: issue.Number}); item != nil {
			mark, pri, state = "* ", item.Priority, status(*item)
			if pri == "" {
				pri = "-"
			}
		}
		number := "#" + strconv.Itoa(issue.Number)
		var text string
		if w >= fullWidth {
			text = mark + Fit(number, 7) + Fit(issue.Title, max(8, w-2-issueColumns)) + " " + Fit(pri, 3) + " " + Cut(state, 12)
		} else {
			tail := strings.TrimSpace(pri + " " + state)
			text = mark + Fit(number, 6) + Fit(issue.Title, max(4, w-2-2-6-1-Width(tail))) + " " + tail
		}
		rows = append(rows, row{text, Plain, i})
	}
	return rows
}

// issueColumns is how wide an issue's line is without its title, at full width.
const issueColumns = 2 + 7 + 1 + 3 + 1 + 12

// labelRows are the label filter: none, then each label with how many of the loaded issues have it.
func (a *App) labelRows(w int) []row {
	all, cut := a.labels()
	var rows []row
	if cut {
		rows = append(rows, line("Some issues have more than 20 labels; only their first 20 are counted.", Dim))
	}
	now := func(on bool) string {
		if on {
			return "  (now)"
		}
		return ""
	}
	rows = append(rows, row{"No label filter" + now(a.label == ""), Plain, 0})
	for i, l := range all {
		tail := " " + strconv.Itoa(l.n) + now(strings.EqualFold(l.name, a.label))
		rows = append(rows, row{Fit(l.name, max(4, min(40, w-2-Width(tail)))) + tail, Plain, i + 1})
	}
	if len(all) == 0 {
		rows = append(rows, line("The loaded issues have no labels.", Plain))
	}
	return rows
}
