package candidates

import (
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
)

func TestOrder(t *testing.T) {
	item := func(ref string, position int, more func(*board.Item)) board.Item {
		i := board.Item{Ref: ref, Repo: "O/App", Kind: "issue", ContentID: "C" + ref, State: "OPEN", Position: position}
		if more != nil {
			more(&i)
		}
		return i
	}
	queued := func(at float64) func(*board.Item) { return func(i *board.Item) { i.Queue = &at } }
	labels := func(names ...string) func(*board.Item) { return func(i *board.Item) { i.Labels = names } }
	b := &board.Board{Items: []board.Item{
		item("last", 0, nil),
		item("p0", 1, func(i *board.Item) { i.Priority = new("P0") }),
		item("second", 2, queued(2)),
		item("first", 3, queued(1.5)),
		item("ready", 4, labels("Ready-For-Claude")),
		item("bumped", 5, nil),
		item("held", 6, labels("Needs-Owner")),
		item("busy", 7, func(i *board.Item) { i.Status = new("In progress") }),
		item("closed", 8, func(i *board.Item) { i.State = "CLOSED" }),
		item("archived", 9, func(i *board.Item) { i.Archived = true }),
		item("other", 10, func(i *board.Item) { i.Repo = "o/web" }),
		item("bumped-queued", 11, queued(9)),
	}}
	bump := gh.LaneItem{Comments: []gh.Comment{{Body: "Train bump: CI"}}}
	open := gh.Pull{Number: 8, State: "OPEN"}
	open.Repository.NameWithOwner = "o/app"
	got := Order("o/app", Todo(b, "o/app"), map[string]gh.LaneItem{
		"Cbumped": bump, "Cbumped-queued": bump, "Cp0": {Pulls: []gh.Pull{open}},
	})
	var said []string
	for _, i := range got {
		text := i.Ref + " " + i.Why
		if i.Pull != nil {
			text += " " + i.Pull.Ref()
		}
		said = append(said, text)
	}
	const want = "bumped-queued bump, bumped bump, first queue, second queue, ready ready-for-claude, p0 priority o/app#8, last priority"
	if strings.Join(said, ", ") != want {
		t.Errorf("got\n%s, want\n%s", strings.Join(said, ", "), want)
	}
}
