package screens

import (
	"fmt"
	"slices"
	"strings"
)

// An item's screen: an issue's or a pull request's title, where it stands on hopper's board and which lane
// holds it, its pull requests with their checks and review, its text, and its newest comments. It has no
// cursor: the keys scroll it.

func (a *App) itemRows(w int) []row {
	ref := a.item
	d := a.detailOf(ref)
	var rows []row
	add := func(text string, style Style, indent int) {
		for _, l := range Wrap(text, max(1, w-indent)) {
			rows = append(rows, line(strings.Repeat(" ", indent)+l, style))
		}
	}
	item := a.boardItem(ref)
	title := ""
	switch {
	case d.loaded:
		title = d.d.Title
	case item != nil:
		title = item.Title
	}
	if title != "" {
		add(title, Heading, 0)
	}
	add(a.standing(ref, item, d), Plain, 0)
	if !d.loaded {
		if d.err == "" {
			rows = append(rows, line("Loading…", Dim))
		}
		return rows
	}
	it := d.d
	opened := "Opened by " + it.Author
	if !it.Created.IsZero() {
		opened += " on " + it.Created.In(a.Now.Location()).Format("2006-01-02")
	}
	add(opened, Dim, 0)
	if len(it.Labels) > 0 {
		add("Labels: "+strings.Join(it.Labels, ", "), Dim, 0)
	}

	rows = append(rows, line("", Plain))
	if it.Pull {
		rows = append(rows, line("Checks and review", Heading))
	} else {
		rows = append(rows, line(fmt.Sprintf("Pull requests (%d)", len(it.Pulls)), Heading))
		if len(it.Pulls) == 0 {
			rows = append(rows, line("  None open.", Plain))
		}
	}
	for _, p := range it.Pulls {
		if !it.Pull {
			add(fmt.Sprintf("#%d %s", p.Number, p.Title), Plain, 2)
		}
		words := []string{"checks " + p.Checks, "review: " + review(p.Review)}
		if p.Draft {
			words = append(words, "draft")
		}
		if p.State != "open" {
			words = append(words, p.State)
		}
		add(strings.Join(words, " · "), Plain, 4)
		for _, group := range runGroups(p.Runs, it.Pull) {
			add(group, Plain, 4)
		}
		if p.RunsTotal > len(p.Runs) {
			add(fmt.Sprintf("and %d more checks", p.RunsTotal-len(p.Runs)), Dim, 4)
		}
	}

	rows = append(rows, line("", Plain), line("Text", Heading))
	if len(it.Body) == 0 {
		rows = append(rows, line("  No text.", Dim))
	}
	for _, l := range it.Body {
		add(l, Plain, 2)
	}

	rows = append(rows, line("", Plain))
	if it.CommentsTotal == 0 {
		rows = append(rows, line("Comments (0)", Heading), line("  None.", Dim))
		return rows
	}
	rows = append(rows, line(fmt.Sprintf("Newest comments (%d of %d)", len(it.Comments), it.CommentsTotal), Heading))
	for i, c := range it.Comments {
		if i > 0 {
			rows = append(rows, line("", Plain))
		}
		who := c.Author
		if !c.At.IsZero() {
			who += ", " + c.At.In(a.Now.Location()).Format("2006-01-02 15:04")
		}
		add(who, Dim, 2)
		if len(c.Body) == 0 {
			add("(no text)", Dim, 4)
		}
		for _, l := range c.Body {
			add(l, Plain, 4)
		}
	}
	return rows
}

// standing is the item's line of where it stands: issue or pull request and its state, then its status,
// priority and place in hopper's queue, and the lane that holds it.
func (a *App) standing(ref Ref, item *Item, d *detail) string {
	kind := "Issue"
	if ref.Pull {
		kind = "Pull request"
	}
	words := []string{kind}
	if d.loaded && d.d.State != "" {
		words[0] += ", " + d.d.State
	}
	if item == nil {
		return strings.Join(append(words, "not on hopper's board"), " · ")
	}
	words = append(words, status(*item))
	if item.Priority != "" {
		words = append(words, item.Priority)
	}
	if item.Queue != nil {
		words = append(words, fmt.Sprintf("Q%d", int(*item.Queue)))
	}
	if r := a.snapRepo(ref.Repo); r != nil {
		for _, l := range r.Lanes {
			if strings.EqualFold(l.Ref, item.Ref) {
				name := l.Lane
				if name == "" {
					name = "claimed"
				}
				words = append(words, "lane "+name)
			}
		}
	}
	return strings.Join(words, " · ")
}

// runGroups names a pull request's checks by how they stand, failing first: only those that aren't passing
// for an issue's pull request, and all of them for a pull request's own screen.
func runGroups(runs []Check, all bool) []string {
	order := []string{"failing", "pending"}
	if all {
		order = append(order, "passing")
	}
	names := map[string][]string{}
	var others []string
	for _, c := range runs {
		if _, ok := names[c.State]; !ok && !slices.Contains(order, c.State) && (all || c.State != "passing") {
			others = append(others, c.State)
		}
		names[c.State] = append(names[c.State], c.Name)
	}
	var out []string
	for _, state := range append(order, others...) {
		if len(names[state]) > 0 && (all || state != "passing" && state != "skipped" && state != "neutral" && state != "none") {
			out = append(out, state+": "+strings.Join(names[state], ", "))
		}
	}
	return out
}
