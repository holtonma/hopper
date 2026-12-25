// Package candidates has the items that a lane may take, the order it takes them in, and what their comments
// say about that. hopper lane next takes the first one, and hopper desk brief shows the first few.
package candidates

import (
	"cmp"
	"slices"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// holds are the labels that keep an item from the lanes.
var holds = []string{"owner-task", "needs-owner", "store-release", "wontfix"}

// Item is an item that a lane may take, and what lane next says about it.
type Item struct {
	board.Item
	Said
	Why  string
	Pull *gh.Pull // an issue's open pull request
}

// Todo are the items of a repo that a lane may take: those in Todo without a label that holds them
// back.
func Todo(b *board.Board, repo string) []board.Item {
	var items []board.Item
	for _, item := range Eligible(b, repo) {
		if Hold(item) == "" {
			items = append(items, item)
		}
	}
	return items
}

// Eligible are the items of a repo in Todo that aren't archived or done, held back or not. The map counts
// them.
func Eligible(b *board.Board, repo string) []board.Item {
	var items []board.Item
	for _, item := range b.Items {
		if !item.Archived && !item.Done() && jsontext.Lower(item.Repo) == jsontext.Lower(repo) &&
			jsontext.Lower(or(item.Status, "Todo")) == "todo" {
			items = append(items, item)
		}
	}
	return items
}

// Hold returns the label that holds an item back from the lanes, or "". With several, the first of holds.
func Hold(item board.Item) string {
	for _, hold := range holds {
		if labelled(item, hold) {
			return hold
		}
	}
	return ""
}

func labelled(item board.Item, label string) bool {
	return slices.ContainsFunc(item.Labels, func(has string) bool { return jsontext.Lower(has) == label })
}

// Order puts items in the order that lanes take them: those that a train sent back, the queue, those
// labelled ready-for-claude, and the rest; by place in the queue, priority and the board's order in each.
// The map uses it without comments.
func Order(repo string, items []board.Item, about map[string]gh.LaneItem) []Item {
	var order []Item
	for _, item := range board.ByPriority(items) {
		info := about[item.ContentID]
		next := Item{Item: item, Said: listen(info.Comments, item), Why: "priority"}
		if open := gh.OpenPulls(repo, info.Pulls); item.Kind == "issue" && len(open) > 0 {
			next.Pull = &open[0]
		}
		switch {
		case next.Bump != nil:
			next.Why = "bump"
		case item.Queue != nil:
			next.Why = "queue"
		case labelled(item, "ready-for-claude"):
			next.Why = "ready-for-claude"
		}
		order = append(order, next)
	}
	ranks := []string{"bump", "queue", "ready-for-claude", "priority"}
	slices.SortStableFunc(order, func(a, b Item) int {
		if c := cmp.Compare(slices.Index(ranks, a.Why), slices.Index(ranks, b.Why)); c != 0 {
			return c
		}
		switch {
		case a.Queue != nil && b.Queue != nil:
			return cmp.Compare(*a.Queue, *b.Queue)
		case a.Queue != nil:
			return -1
		case b.Queue != nil:
			return 1
		}
		return 0
	})
	return order
}

func or(text *string, other string) string {
	if text == nil {
		return other
	}
	return *text
}
