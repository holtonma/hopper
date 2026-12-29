package screens

import (
	"fmt"
	"strconv"
	"strings"
)

// The Home screen: what needs the owner, first: a revert that failed, stopped departures (only the owner
// starts them again), items with the status Needs you, parked cars, and Todo items held for the owner by
// needs-owner, owner-task or store-release. Then one line per repo of the snapshot, in its order, with its
// train and its counts.

// fullWidth is the narrowest pane that gets every column of a repo's line.
const fullWidth = 64

// shorter leaves the owner out of repo names and refs when every repo of the snapshot has the same one, so
// titles get the room; with owners that differ, names stay whole.
func (a *App) shorter() func(string) string {
	owner := ""
	for i, r := range a.snap.Repos {
		o, _, _ := strings.Cut(r.Name, "/")
		if i > 0 && !strings.EqualFold(o, owner) {
			return func(name string) string { return name }
		}
		owner = o
	}
	return func(name string) string {
		if o, rest, ok := strings.Cut(name, "/"); ok && strings.EqualFold(o, owner) {
			return rest
		}
		return name
	}
}

func (a *App) homeBody(w, body int) []row {
	if a.snap == nil {
		if a.snapSrc.err != "" {
			return []row{line("Nothing to show yet.", Plain)}
		}
		return []row{line("Loading…", Plain)}
	}
	short := a.shorter()
	needs := a.needsYou()
	rows := []row{line(fmt.Sprintf("Needs you (%d)", len(needs)), Heading)}
	// At most half the pane, so the repos are in sight too.
	shown := len(needs)
	if room := max(1, body/2-1); shown > room+1 {
		shown = room
	}
	for _, text := range needs[:shown] {
		rows = append(rows, line("  "+text, Plain))
	}
	if more := len(needs) - shown; more > 0 {
		rows = append(rows, line(fmt.Sprintf("  … and %d more", more), Dim))
	}
	if !a.itemsSeen {
		rows = append(rows, line("  Loading the items…", Dim))
	} else if len(needs) == 0 {
		rows = append(rows, line("  Nothing needs you.", Plain))
	}
	rows = append(rows, line("", Plain), line(fmt.Sprintf("Repos (%d)", len(a.snap.Repos)), Heading))
	if len(a.snap.Repos) == 0 {
		return append(rows, line("  Nothing in work.", Plain))
	}
	name := max(8, w-2-repoColumns)
	if w >= fullWidth {
		rows = append(rows, line("  "+Fit("", name)+" "+Fit("train", 12)+
			Right("lanes", 6)+Right("ready", 6)+Right("doing", 6)+Right("review", 7)+Right("you", 5), Dim))
	}
	for i, r := range a.snap.Repos {
		var text string
		if w >= fullWidth {
			text = Fit(short(r.Name), name) + " " + Fit(trainCell(r), 12) + num(len(r.Lanes), 6) + num(r.Counts.Takeable, 6) +
				num(r.Counts.InProgress, 6) + num(r.Counts.InReview, 7) + num(r.Counts.NeedsYou, 5)
		} else {
			tail := trainCell(r)
			if r.Counts.NeedsYou > 0 {
				tail += fmt.Sprintf(", %d for you", r.Counts.NeedsYou)
			}
			text = Fit(short(r.Name), max(4, w-3-Width(tail))) + " " + tail
		}
		rows = append(rows, row{text, Plain, i})
	}
	return rows
}

// repoColumns is how wide a repo's line is without its name.
const repoColumns = 1 + 12 + 6 + 6 + 6 + 7 + 5

func num(n, w int) string { return Right(strconv.Itoa(n), w) }

// trainCell is a repo's train in a word or two: the signal, and the open train's phase.
func trainCell(r Repo) string {
	switch {
	case r.Train != nil:
		return r.Signal + ", " + r.Train.Phase
	case r.Assembly != nil:
		return r.Signal + ", building"
	}
	return r.Signal
}

// needsYou lists what waits for the owner, across repos.
func (a *App) needsYou() []string {
	short := a.shorter()
	var out []string
	for _, r := range a.snap.Repos {
		if r.LastTrain != nil && r.LastTrain.Status == "revert-failed" {
			out = append(out, short(r.Name)+"  train "+r.LastTrain.ID+": the revert failed, production may be broken")
		}
		if r.Signal == "stop" {
			out = append(out, short(r.Name)+"  departures are stopped: hopper train start "+r.Name)
		}
	}
	for _, item := range a.items {
		if needsYou(item) {
			out = append(out, short(item.Ref)+"  "+item.Title)
		}
	}
	for _, r := range a.snap.Repos {
		for _, c := range r.Parked {
			text := fmt.Sprintf("%s PR #%d  parked", short(r.Name), c.PR)
			if len(c.Reasons) > 0 {
				text += ": " + strings.Join(c.Reasons, "; ")
			}
			if c.Title != "" {
				text += "  " + c.Title
			}
			out = append(out, text)
		}
	}
	for _, r := range a.snap.Repos {
		var held []string
		if r.Counts.NeedsOwner > 0 {
			held = append(held, fmt.Sprintf("needs-owner %d", r.Counts.NeedsOwner))
		}
		if r.Counts.OwnerTask > 0 {
			held = append(held, fmt.Sprintf("owner-task %d", r.Counts.OwnerTask))
		}
		if r.Counts.StoreRelease > 0 {
			held = append(held, fmt.Sprintf("store-release %d", r.Counts.StoreRelease))
		}
		if n := r.Counts.NeedsOwner + r.Counts.OwnerTask + r.Counts.StoreRelease; n > 0 {
			out = append(out, fmt.Sprintf("%s  %d held for you (%s)", short(r.Name), n, strings.Join(held, ", ")))
		}
	}
	return out
}
