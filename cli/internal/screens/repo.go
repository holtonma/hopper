package screens

import (
	"fmt"
	"math"
	"strings"
)

// A repo's screen: its train, its prioritized list in hopper list's order with priority, status and the lane
// that holds each item, and its open pull requests with checks and review.

func (a *App) repoRows(w int) []row {
	r := a.snapRepo(a.repo)
	var rows []row
	if r == nil {
		rows = append(rows, line("Not in the map's snapshot.", Plain))
	} else {
		for _, text := range trainLines(r) {
			rows = append(rows, line(text, Plain))
		}
	}
	items := a.repoItems()
	rows = append(rows, line("", Plain), line(fmt.Sprintf("Items (%d)", len(items)), Heading))
	wide := w >= fullWidth
	title := max(8, w-2-itemColumns)
	if !wide {
		title = max(4, w-2-3-8-1-11)
	}
	if wide && len(items) > 0 {
		rows = append(rows, line("  "+Fit("", 3)+Fit("", 8)+Fit("title", title)+" "+Fit("status", 12)+" "+"lane", Dim))
	}
	if !a.itemsSeen {
		rows = append(rows, line("  Loading…", Dim))
	} else if len(items) == 0 {
		rows = append(rows, line("  Nothing on hopper's board.", Plain))
	}
	lanes := map[string]string{}
	if r != nil {
		for _, l := range r.Lanes {
			name := l.Lane
			if name == "" {
				name = "claimed"
			}
			lanes[strings.ToLower(l.Ref)] = name
		}
	}
	for i, item := range items {
		text := item.Title
		if item.Queue != nil {
			text = fmt.Sprintf("Q%d %s", int(math.Floor(*item.Queue)), text)
		}
		pri := item.Priority
		if pri == "" {
			pri = "-"
		}
		line := Fit(pri, 3) + Fit(shortRef(item), 8) + Fit(text, title) + " " + Fit(status(item), 11)
		if wide {
			line = Fit(pri, 3) + Fit(shortRef(item), 8) + Fit(text, title) + " " + Fit(status(item), 12) + " " + Cut(lanes[strings.ToLower(item.Ref)], 8)
		}
		rows = append(rows, row{line, Plain, i})
	}

	p := a.pullsOf(a.repo)
	heading := fmt.Sprintf("Pull requests (%d)", len(p.list))
	if p.loaded {
		heading += ", read " + a.clock(p.at)
	}
	rows = append(rows, line("", Plain), line(heading, Heading))
	switch {
	case !p.loaded && p.err == "":
		rows = append(rows, line("  Loading…", Dim))
	case p.loaded && len(p.list) == 0:
		rows = append(rows, line("  None open.", Plain))
	}
	ptitle := max(8, w-2-pullColumns)
	for i, pull := range p.list {
		state := carState(r, pull)
		text := Fit(fmt.Sprintf("#%d", pull.Number), 6) + Fit(pull.Title, max(4, w-2-6-1-8)) + " " + pull.Checks
		if wide {
			text = Fit(fmt.Sprintf("#%d", pull.Number), 6) + Fit(pull.Title, ptitle) + " " + Fit(pull.Checks, 8) + " " +
				Fit(review(pull.Review), 9) + " " + state
		}
		rows = append(rows, row{text, Plain, len(items) + i})
	}
	return rows
}

// How wide the columns of an item's and a pull request's line are, without the title.
const (
	itemColumns = 3 + 8 + 1 + 12 + 1 + 8
	pullColumns = 6 + 1 + 8 + 1 + 9 + 1 + 16
)

// review is GitHub's review decision in a word.
func review(decision string) string {
	switch decision {
	case "approved":
		return "approved"
	case "changes_requested":
		return "changes"
	case "review_required":
		return "to review"
	case "":
		return "-"
	}
	return decision
}

// carState is what the trains know of a pull request: on the open train, ready, or parked and why.
func carState(r *Repo, pull Pull) string {
	if pull.Draft {
		return "draft"
	}
	if r == nil {
		return ""
	}
	if r.Train != nil {
		for _, c := range r.Train.Cars {
			if c.PR == pull.Number {
				return "on the train"
			}
		}
	}
	for _, c := range r.Ready {
		if c.PR == pull.Number {
			return "ready"
		}
	}
	for _, c := range r.Parked {
		if c.PR == pull.Number {
			if len(c.Reasons) == 0 {
				return "parked"
			}
			return "parked: " + strings.Join(c.Reasons, "; ")
		}
	}
	return ""
}

// trainLines say how the repo's trains stand.
func trainLines(r *Repo) []string {
	var out []string
	switch r.Signal {
	case "off":
		out = append(out, "Trains: off")
	case "stop":
		out = append(out, "Trains: stopped; departures wait until the owner starts them again")
	case "go":
		out = append(out, "Trains: go, the deploy window is open")
	default:
		out = append(out, "Trains: "+r.Signal)
	}
	if t := r.Train; t != nil {
		text := fmt.Sprintf("Open train %s: %s, %s", t.ID, t.Phase, plural(len(t.Cars), "car"))
		if t.ReleasePR > 0 {
			text += fmt.Sprintf(", release PR #%d", t.ReleasePR)
		}
		if t.Working {
			text += ", departing now"
		}
		out = append(out, text)
	}
	if s := r.Assembly; s != nil {
		out = append(out, fmt.Sprintf("Putting together train %s, testing %d", s.ID, s.Testing))
	}
	if r.MergeOnly {
		out[0] += "; merge only, nothing to deploy"
	}
	if r.Enabled {
		out = append(out, fmt.Sprintf("At the last check: %d ready, %d parked", len(r.Ready), len(r.Parked)))
	}
	if l := r.LastTrain; l != nil {
		out = append(out, "Last train "+l.ID+": "+l.Status)
	}
	return out
}
