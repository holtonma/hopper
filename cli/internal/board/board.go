// Package board is the GitHub Project that hopper keeps its queue on: its fields and its items, in
// the order of the board.
//
// Load reads it from GitHub every time, and keeps nothing: a command loads it once and passes it
// on, and loads it again after a write. What couldn't be read whole is an error, never a shorter
// board.
package board

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Board is the project as it was when it was read.
type Board struct {
	ProjectID string  `json:"project_id"`
	Title     string  `json:"title"`
	URL       string  `json:"url"`
	Fields    []Field `json:"fields"`
	Items     []Item  `json:"items"`
}

// Field is a field of the project. Only a single-select one has options.
type Field struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Options []Option `json:"options"`
}

// Option is a choice of a single-select field.
type Option struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// Item is an issue or a pull request on the board. Drafts aren't here.
type Item struct {
	ItemID    string   `json:"item_id"`
	ContentID string   `json:"content_id"` // of the issue or pull request itself
	Kind      string   `json:"kind"`       // issue or pr
	Repo      string   `json:"repo"`
	Number    int      `json:"number"`
	Ref       string   `json:"ref"` // owner/repo#12
	Title     string   `json:"title"`
	URL       string   `json:"url"`
	State     string   `json:"state"` // OPEN, CLOSED, or MERGED for a pull request
	Labels    []string `json:"labels"`
	LabelsCut bool     `json:"labels_cut"` // it has more than were read
	Priority  *string  `json:"priority"`   // P0 to P3, or nil
	// Status is the board's, or nil, with two exceptions. What is closed or merged is Done. A Todo
	// item with an open blocker is Waiting, which no board has: so nothing has to be written for
	// it to become Todo again.
	Status      *string   `json:"status"`
	BoardStatus *string   `json:"board_status"` // what the board itself says
	Queue       *float64  `json:"queue"`        // its place in the queue, or nil
	QueueText   string    `json:"-"`            // the same as GitHub wrote it (2.0), for printing
	Archived    bool      `json:"archived"`     // still on the project, but hidden
	Position    int       `json:"position"`     // in the board's own order, counted before any filter
	Blockers    []Blocker `json:"blockers"`
}

// Blocker is an issue that GitHub's "blocked by" names, open or closed.
type Blocker struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Ref   string `json:"ref"`
}

// page is one answer to the project query.
type page struct {
	Errors []struct{ Message string }
	Data   struct {
		RepositoryOwner *struct {
			ProjectV2 *struct {
				ID, Title, URL string
				Fields         struct {
					Nodes []struct {
						ID, Name, DataType string
						Options            []Option
					}
				}
				Items *struct {
					PageInfo *struct {
						HasNextPage *bool
						EndCursor   string
					}
					Nodes []node
				}
			}
		}
	}
}

// labelsRead is how many labels of an item a page has at most: labels(first: 100) in gh/project.go.
const labelsRead = 100

type named struct{ Name *string }

type node struct {
	ID         string
	IsArchived bool
	Content    *struct {
		Typename   string `json:"__typename"`
		ID         string
		Number     int
		Title      string
		URL        string
		State      string
		Repository repository
		Labels     *struct {
			TotalCount *int
			Nodes      []named
		}
		BlockedBy *struct {
			Nodes []*struct {
				ID         string
				Number     int
				State      string
				Repository repository
			}
		}
	}
	Priority, Status named
	Queue            struct{ Number *number }
}

type repository struct{ NameWithOwner string }

// number is a JSON number and how it was written. Text isn't one: json.Number would take "2".
type number struct {
	value float64
	text  string
}

func (n *number) UnmarshalJSON(text []byte) error {
	value, err := strconv.ParseFloat(string(text), 64)
	if err != nil {
		return fmt.Errorf("%s isn't a number", text)
	}
	*n = number{value, string(text)}
	return nil
}

// Load reads the whole project. An error is the sentence for the user; what gh said about it is on
// stderr already.
func Load(ctx context.Context, env run.Env, client *gh.Client, project config.Project) (*Board, error) {
	b := &Board{Fields: []Field{}, Items: []Item{}}
	position, cursor := 0, ""
	used := map[string]bool{"": true} // a cursor that comes back would have us read for ever
	for {
		text, err := client.ProjectPage(ctx, project.Owner, project.Number, cursor)
		if errors.Is(err, gh.ErrUnreachable) {
			return nil, unreachable(fmt.Sprintf("can't reach GitHub to read project %s of %s; try again in a few minutes.", project.Number, project.Owner))
		}
		if err != nil {
			return nil, fmt.Errorf("can't read project %s of %s. Check: hopper doctor", project.Number, project.Owner)
		}
		var p page
		if err := json.Unmarshal([]byte(text), &p); err != nil {
			return nil, incomplete(project, err.Error())
		}
		if len(p.Errors) > 0 {
			return nil, incomplete(project, p.Errors[0].Message)
		}
		if p.Data.RepositoryOwner == nil || p.Data.RepositoryOwner.ProjectV2 == nil {
			return nil, fmt.Errorf("project %s of %s was not found. Check: hopper doctor", project.Number, project.Owner)
		}
		read := p.Data.RepositoryOwner.ProjectV2
		if read.Items == nil || read.Items.Nodes == nil || read.Items.PageInfo == nil || read.Items.PageInfo.HasNextPage == nil {
			return nil, incomplete(project, "a part of GitHub's answer is missing")
		}
		if cursor == "" {
			if read.Fields.Nodes == nil {
				return nil, incomplete(project, "the project's fields are missing")
			}
			b.ProjectID, b.Title, b.URL = read.ID, read.Title, read.URL
			for _, f := range read.Fields.Nodes {
				if f.ID != "" {
					b.Fields = append(b.Fields, Field{ID: f.ID, Name: f.Name, Type: f.DataType, Options: f.Options})
				}
			}
		}
		for _, n := range read.Items.Nodes {
			item, ok, err := n.item(position)
			if err != nil {
				return nil, incomplete(project, err.Error())
			}
			if ok {
				b.Items = append(b.Items, item)
			}
			position++
		}
		if !*read.Items.PageInfo.HasNextPage {
			break
		}
		next := read.Items.PageInfo.EndCursor
		if used[next] {
			return nil, incomplete(project, "GitHub says there are more items, but not where")
		}
		used[next] = true
		cursor = next
	}
	for _, item := range b.Items {
		if item.LabelsCut {
			env.Note(item.Ref + " has more than 100 labels; only the first 100 are used.")
		}
	}
	return b, nil
}

// unreachable is the sentence for a GitHub that can't be reached, as load_project in
// lib/hopper/items.sh says it. It is gh.ErrUnreachable too, for a command that can wait for that.
type unreachable string

func (u unreachable) Error() string { return string(u) }

func (u unreachable) Is(err error) bool { return err == gh.ErrUnreachable }

// incomplete is the sentence for a project that GitHub didn't give whole.
func incomplete(project config.Project, why string) error {
	return fmt.Errorf("can't read all of project %s of %s: %s. Try again, or check: hopper doctor", project.Number, project.Owner, why)
}

// item returns a node as an Item. A draft, or something we may not see, is none. An error says what
// GitHub left out: without all its labels, an item would be missing from what --label finds.
func (n node) item(position int) (Item, bool, error) {
	c := n.Content
	if c == nil || c.Typename != "Issue" && c.Typename != "PullRequest" {
		return Item{}, false, nil
	}
	if c.Labels == nil || c.Labels.Nodes == nil || c.Labels.TotalCount == nil || *c.Labels.TotalCount < 0 {
		return Item{}, false, fmt.Errorf("the labels of %s are missing", ref(c.Repository, c.Number))
	}
	count, came := *c.Labels.TotalCount, len(c.Labels.Nodes)
	if came < min(count, labelsRead) {
		return Item{}, false, fmt.Errorf("only %d of the %d labels of %s came", came, count, ref(c.Repository, c.Number))
	}
	item := Item{
		ItemID: n.ID, ContentID: c.ID, Kind: "issue", Repo: c.Repository.NameWithOwner, Number: c.Number,
		Ref: ref(c.Repository, c.Number), Title: c.Title, URL: c.URL, State: c.State,
		Labels: []string{}, LabelsCut: count > came,
		Priority: n.Priority.Name, Status: n.Status.Name, BoardStatus: n.Status.Name,
		Archived: n.IsArchived, Position: position, Blockers: []Blocker{},
	}
	if c.Typename == "PullRequest" {
		item.Kind = "pr"
	}
	if place := n.Queue.Number; place != nil {
		item.Queue, item.QueueText = &place.value, place.text
	}
	for _, label := range c.Labels.Nodes {
		if label.Name == nil {
			return Item{}, false, fmt.Errorf("a label of %s has no name", item.Ref)
		}
		item.Labels = append(item.Labels, *label.Name)
	}
	if c.BlockedBy != nil && c.BlockedBy.Nodes != nil {
		for _, b := range c.BlockedBy.Nodes {
			if b == nil { // one that we may not see
				continue
			}
			if b.State == "" {
				return Item{}, false, fmt.Errorf("a blocker of %s has no state", item.Ref)
			}
			item.Blockers = append(item.Blockers, Blocker{ID: b.ID, State: b.State, Ref: ref(b.Repository, b.Number)})
		}
	} else if item.Kind == "issue" {
		// Taken for none, an issue that has to wait would look ready. The query doesn't ask for those
		// of a pull request.
		return Item{}, false, fmt.Errorf("the blockers of %s are missing", item.Ref)
	}
	if item.closed() {
		item.Status = new("Done")
	} else if (n.Status.Name == nil || strings.EqualFold(*n.Status.Name, "todo")) && len(item.OpenBlockers()) > 0 {
		item.Status = new("Waiting")
	}
	return item, true, nil
}

func ref(repo repository, number int) string {
	return refs.Ref{Repo: repo.NameWithOwner, Number: number}.String()
}

func (i Item) closed() bool { return i.State == "CLOSED" || i.State == "MERGED" }

// OpenBlockers returns the open issues that the item is blocked by, whatever its Status.
func (i Item) OpenBlockers() []Blocker {
	var open []Blocker
	for _, b := range i.Blockers {
		if b.State == "OPEN" {
			open = append(open, b)
		}
	}
	return open
}

// Done says whether the item is finished.
func (i Item) Done() bool {
	return i.closed() || i.Status != nil && strings.EqualFold(*i.Status, "done")
}

// WaitingFor returns the refs of the open issues that a Waiting item waits for.
func (i Item) WaitingFor() []string {
	if i.Status == nil || *i.Status != "Waiting" {
		return nil
	}
	var refs []string
	for _, b := range i.OpenBlockers() {
		refs = append(refs, b.Ref)
	}
	return refs
}

// Find returns the item of a ref. GitHub ignores the case of a repo, and so does this. Archived
// items count.
func (b *Board) Find(ref refs.Ref) (Item, bool) {
	for _, item := range b.Items {
		if strings.EqualFold(item.Ref, ref.String()) {
			return item, true
		}
	}
	return Item{}, false
}

// FieldID returns the ID of a field. An error is the sentence for the user.
func (b *Board) FieldID(name string) (string, error) {
	for _, f := range b.Fields {
		if f.Name == name {
			return f.ID, nil
		}
	}
	return "", fmt.Errorf("the project has no %s field. Run: hopper init", name)
}

// OptionID returns the ID of a field's option, whatever case its name is in. An error is the
// sentence for the user.
func (b *Board) OptionID(field, name string) (string, error) {
	for _, f := range b.Fields {
		if f.Name != field {
			continue
		}
		for _, option := range f.Options {
			if strings.EqualFold(option.Name, name) {
				return option.ID, nil
			}
		}
		break
	}
	return "", fmt.Errorf("the %s field has no option %q. Run: hopper init", field, name)
}

// ByPriority returns the items in the backlog's order: P0 to P3, then those without a priority,
// and as on the board within each.
func ByPriority(items []Item) []Item {
	return slices.SortedStableFunc(slices.Values(items), func(a, b Item) int {
		return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(a.Position, b.Position))
	})
}

func (i Item) rank() int {
	order := []string{"P0", "P1", "P2", "P3"}
	if i.Priority != nil {
		if at := slices.Index(order, strings.ToUpper(*i.Priority)); at >= 0 {
			return at
		}
	}
	return len(order)
}

// ByQueue returns the items that are in the queue, in its order.
func ByQueue(items []Item) []Item {
	queued := slices.DeleteFunc(slices.Clone(items), func(i Item) bool { return i.Queue == nil })
	slices.SortStableFunc(queued, func(a, b Item) int { return cmp.Compare(*a.Queue, *b.Queue) })
	return queued
}
