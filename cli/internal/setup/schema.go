// Package setup is hopper init, hopper doctor and hopper install-skill: setting up the project and its
// fields, checking that everything hopper needs is there, and putting the /hopper skill in place.
package setup

import (
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// The options that hopper's single-select fields need.
var (
	priorities = []gh.FieldOption{
		{Name: "P0", Color: "RED", Description: "Drop everything"},
		{Name: "P1", Color: "ORANGE", Description: "Next up"},
		{Name: "P2", Color: "YELLOW", Description: "Soon"},
		{Name: "P3", Color: "GRAY", Description: "Someday"},
	}
	statuses = []gh.FieldOption{
		{Name: "Todo", Color: "GRAY"},
		{Name: "In progress", Color: "YELLOW"},
		{Name: "Needs you", Color: "RED", Description: "Waiting on a person"},
		{Name: "In review", Color: "BLUE"},
		{Name: "Done", Color: "GREEN"},
	}
)

// step is what init has to do to one of the project's fields.
type step struct {
	Field   string
	Action  string // ok, create, add or incompatible
	Type    string // what hopper needs
	Has     string // the type it has, for incompatible
	ID      string // the field's, for add
	Missing []string
	Options []gh.FieldOption // all of them, for create and add; nil for a field that has none
}

// plan returns what init has to do to the board's fields. Existing options keep their IDs, and names are
// compared without case, so GitHub's "In Progress" counts as "In progress".
func plan(b *board.Board) []step {
	return []step{need(b, "Priority", "SINGLE_SELECT", priorities), need(b, "Status", "SINGLE_SELECT", statuses),
		need(b, "Queue", "NUMBER", nil)}
}

func need(b *board.Board, name, kind string, want []gh.FieldOption) step {
	var f *board.Field
	for i := range b.Fields {
		if b.Fields[i].Name == name {
			f = &b.Fields[i]
			break
		}
	}
	switch {
	case f == nil:
		return step{Field: name, Action: "create", Type: kind, Options: want}
	case f.Type != kind:
		return step{Field: name, Action: "incompatible", Type: kind, Has: f.Type}
	case kind != "SINGLE_SELECT":
		return step{Field: name, Action: "ok"}
	}
	have := map[string]bool{}
	for _, o := range f.Options {
		have[jsontext.Lower(o.Name)] = true
	}
	var missing []gh.FieldOption
	for _, o := range want {
		if !have[jsontext.Lower(o.Name)] {
			missing = append(missing, o)
		}
	}
	if len(missing) == 0 {
		return step{Field: name, Action: "ok"}
	}
	s := step{Field: name, Action: "add", ID: f.ID, Options: []gh.FieldOption{}}
	for _, o := range f.Options {
		s.Options = append(s.Options, gh.FieldOption{ID: o.ID, Name: o.Name, Color: o.Color, Description: o.Description})
	}
	for _, o := range missing {
		s.Missing = append(s.Missing, o.Name)
		s.Options = append(s.Options, o)
	}
	return s
}

// problems returns one line per field that hopper can't use, or "".
func problems(steps []step) string {
	var lines []string
	for _, s := range steps {
		if s.Action == "incompatible" {
			lines = append(lines, "The "+s.Field+" field is "+s.Has+", but Hopper needs "+s.Type+
				". Rename or delete it in the project settings, then run hopper init again.")
		}
	}
	return strings.Join(lines, "\n")
}
