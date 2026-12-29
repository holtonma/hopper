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
	shown, more, _ := a.homePicks(body)
	rows := []row{line(fmt.Sprintf("Needs you (%d)", len(a.needs())), Heading)}
	pick := 0
	for _, n := range shown {
		rows = append(rows, row{n.text, Plain, pick})
		pick++
	}
	if more > 0 {
		rows = append(rows, row{fmt.Sprintf("… and %d more: Enter shows them all", more), Dim, pick})
		pick++
	}
	if !a.itemsSeen {
		rows = append(rows, line("  Loading the items…", Dim))
	} else if len(shown) == 0 {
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
	for _, r := range a.snap.Repos {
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
		rows = append(rows, row{text, Plain, pick})
		pick++
	}
	return rows
}

// homePicks are what Home shows of Needs you in a body of that many lines, how many it leaves out, and the
// lines the cursor can be on: those, the line that opens all of them when some are left out, and the repos.
// Needs you takes at most half the pane, so the repos are in sight too.
func (a *App) homePicks(body int) (shown []need, more int, picks []pick) {
	if a.snap == nil {
		return nil, 0, nil
	}
	shown = a.needs()
	if room := max(1, body/2-2); len(shown) > room+1 {
		more, shown = len(shown)-room, shown[:room]
	}
	for _, n := range shown {
		picks = append(picks, n.pick())
	}
	if more > 0 {
		picks = append(picks, pick{key: "more", more: true})
	}
	for _, r := range a.snap.Repos {
		picks = append(picks, pick{key: "repo:" + strings.ToLower(r.Name), repo: r.Name})
	}
	return shown, more, picks
}

// need is one thing that waits for the owner: about an issue or a pull request, or else about a repo.
type need struct {
	text   string
	repo   string
	number int // 0 for the repo
	pull   bool
}

func (n need) pick() pick {
	k := pick{key: "need:" + strings.ToLower(n.repo) + "#" + strconv.Itoa(n.number) + ":" + n.text, repo: n.repo}
	if n.number > 0 {
		k.ref = &Ref{Repo: n.repo, Number: n.number, Pull: n.pull}
	}
	return k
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

// needs lists what waits for the owner, across repos.
func (a *App) needs() []need {
	if a.snap == nil {
		return nil
	}
	short := a.shorter()
	var out []need
	for _, r := range a.snap.Repos {
		if r.LastTrain != nil && r.LastTrain.Status == "revert-failed" {
			out = append(out, need{text: short(r.Name) + "  train " + r.LastTrain.ID + ": the revert failed, production may be broken", repo: r.Name})
		}
		if r.Signal == "stop" {
			out = append(out, need{text: short(r.Name) + "  departures are stopped: hopper train start " + r.Name, repo: r.Name})
		}
	}
	for _, item := range a.items {
		if needsYou(item) {
			out = append(out, need{text: short(item.Ref) + "  " + item.Title, repo: item.Repo, number: item.Number, pull: item.Kind == "pr"})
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
			out = append(out, need{text: text, repo: r.Name, number: max(0, c.PR), pull: true})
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
			out = append(out, need{text: fmt.Sprintf("%s  %d held for you (%s)", short(r.Name), n, strings.Join(held, ", ")), repo: r.Name})
		}
	}
	return out
}

// needsRows is the Needs you screen: every one.
func (a *App) needsRows() []row {
	all := a.needs()
	if len(all) == 0 {
		return []row{line("Nothing needs you.", Plain)}
	}
	var rows []row
	for i, n := range all {
		rows = append(rows, row{n.text, Plain, i})
	}
	return rows
}
