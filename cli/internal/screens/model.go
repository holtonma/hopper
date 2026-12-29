package screens

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// What the screens draw, read from hopper's own commands: hopper map --json (docs/map.md), hopper list
// --all --json and hopper board-pulls. Nothing here decides an order or a state: it is shown as those
// commands give it. Every text is Clean.

// Snapshot is hopper map --json.
type Snapshot struct {
	Generated   time.Time
	BoardReadAt time.Time // when the board was last read from GitHub; zero when unknown
	BoardError  string    // why the last try to read it failed, or ""
	Repos       []Repo
}

// Repo is one repo of the snapshot.
type Repo struct {
	Name      string
	Enabled   bool
	Signal    string // off, stop, go or wait
	MergeOnly bool
	Counts    Counts
	Lanes     []Lane
	Ready     []Car // at the last train check
	Parked    []Car
	Train     *Train
	Assembly  *Assembly
	LastTrain *LastTrain
}

// Counts are hopper's counts of a repo's items.
type Counts struct {
	Queued, InProgress, InReview, NeedsYou, Waiting, Takeable int
	// Held for the owner, by label.
	NeedsOwner, OwnerTask, StoreRelease int
}

// Lane is an item that a lane has claimed on this machine.
type Lane struct {
	Lane string // "" for a claim without a name
	Ref  string
}

// Car is a pull request of a train, or one the last check found ready or parked.
type Car struct {
	PR      int
	Title   string
	Item    string
	Reasons []string
}

// Train is the repo's open train.
type Train struct {
	ID, Phase string
	Working   bool
	Cars      []Car
	ReleasePR int
}

// Assembly is a train being put together.
type Assembly struct {
	ID      string
	Testing int
}

// LastTrain is the latest train that finished.
type LastTrain struct{ ID, Status string }

// Item is one item of hopper list --json.
type Item struct {
	Ref, Kind, Repo string
	Number          int
	Title           string
	Priority        string // "" when it has none
	Status          string // "" is Todo
	Queue           *float64
}

// Pull is one open pull request of hopper board-pulls.
type Pull struct {
	Number int
	Title  string
	Draft  bool
	Checks string
	Review string
}

// ParseSnapshot reads what hopper map --json printed.
func ParseSnapshot(text []byte) (*Snapshot, error) {
	var in struct {
		V           *int
		GeneratedAt string `json:"generated_at"`
		Board       *struct {
			ReadAt *string `json:"read_at"`
			Error  *string
		}
		Repos *[]struct {
			Repo      string
			Enabled   *bool
			Signal    string
			MergeOnly bool `json:"merge_only"`
			Hopper    struct {
				Queued     int
				InProgress int `json:"in_progress"`
				InReview   int `json:"in_review"`
				NeedsYou   int `json:"needs_you"`
				Waiting    int
				Todo       struct {
					Takeable int
					Held     map[string]int
				}
			}
			Lanes []struct {
				Lane *string
				Ref  string
			}
			Platform struct {
				Ready, Parked []car
			}
			Train *struct {
				ID, Phase string
				Working   bool
				Cars      []car
				ReleasePR *float64 `json:"release_pr"`
			}
			Assembling *struct {
				ID      string
				Testing []float64
			}
			LastTrain *struct{ ID, Status string } `json:"last_train"`
		}
	}
	if err := json.Unmarshal(text, &in); err != nil {
		return nil, errors.New("hopper map --json printed something that isn't its JSON; run it to see what it says")
	}
	if in.V == nil || *in.V != 2 || in.Repos == nil {
		return nil, errors.New("hopper map --json gave a format this board doesn't know; update hopper and run it again")
	}
	s := &Snapshot{}
	s.Generated, _ = time.Parse(time.RFC3339, in.GeneratedAt)
	if in.Board != nil {
		if in.Board.ReadAt != nil {
			s.BoardReadAt, _ = time.Parse(time.RFC3339, *in.Board.ReadAt)
		}
		if in.Board.Error != nil {
			s.BoardError = Clean(*in.Board.Error)
		}
	}
	for _, r := range *in.Repos {
		repo := Repo{
			Name: Clean(r.Repo), Enabled: r.Enabled != nil && *r.Enabled, Signal: Clean(r.Signal), MergeOnly: r.MergeOnly,
			Counts: Counts{
				Queued: r.Hopper.Queued, InProgress: r.Hopper.InProgress, InReview: r.Hopper.InReview,
				NeedsYou: r.Hopper.NeedsYou, Waiting: r.Hopper.Waiting, Takeable: r.Hopper.Todo.Takeable,
				NeedsOwner: r.Hopper.Todo.Held["needs-owner"], OwnerTask: r.Hopper.Todo.Held["owner-task"],
				StoreRelease: r.Hopper.Todo.Held["store-release"],
			},
			Ready: cars(r.Platform.Ready), Parked: cars(r.Platform.Parked),
		}
		for _, l := range r.Lanes {
			lane := Lane{Ref: Clean(l.Ref)}
			if l.Lane != nil {
				lane.Lane = Clean(*l.Lane)
			}
			repo.Lanes = append(repo.Lanes, lane)
		}
		if t := r.Train; t != nil {
			repo.Train = &Train{ID: Clean(t.ID), Phase: Clean(t.Phase), Working: t.Working, Cars: cars(t.Cars)}
			if t.ReleasePR != nil {
				repo.Train.ReleasePR = whole(*t.ReleasePR)
			}
		}
		if a := r.Assembling; a != nil {
			repo.Assembly = &Assembly{ID: Clean(a.ID), Testing: len(a.Testing)}
		}
		if l := r.LastTrain; l != nil {
			repo.LastTrain = &LastTrain{ID: Clean(l.ID), Status: Clean(l.Status)}
		}
		s.Repos = append(s.Repos, repo)
	}
	return s, nil
}

type car struct {
	PR      *float64
	Title   *string
	Item    *string
	Reasons []string
}

func cars(in []car) []Car {
	var out []Car
	for _, c := range in {
		one := Car{}
		if c.PR != nil {
			one.PR = whole(*c.PR)
		}
		if c.Title != nil {
			one.Title = Clean(*c.Title)
		}
		if c.Item != nil {
			one.Item = Clean(*c.Item)
		}
		for _, reason := range c.Reasons {
			one.Reasons = append(one.Reasons, Clean(reason))
		}
		out = append(out, one)
	}
	return out
}

func whole(f float64) int {
	if math.IsNaN(f) || f < 0 || f > math.MaxInt32 {
		return 0
	}
	return int(f)
}

// ParseItems reads what hopper list --all --json printed, in its order.
func ParseItems(text []byte) ([]Item, error) {
	var in []*struct {
		Ref, Kind, Repo string
		Number          float64
		Title           string
		Priority        *string
		Status          *string
		Queue           *float64
	}
	if err := json.Unmarshal(text, &in); err != nil || in == nil {
		return nil, errors.New("hopper list --json printed something that isn't its JSON; run it to see what it says")
	}
	items := []Item{}
	for _, i := range in {
		if i == nil {
			return nil, errors.New("hopper list --json gave an empty item; run it to see what it says")
		}
		item := Item{Ref: Clean(i.Ref), Kind: Clean(i.Kind), Repo: Clean(i.Repo), Number: whole(i.Number), Title: Clean(i.Title), Queue: i.Queue}
		if i.Priority != nil {
			item.Priority = Clean(*i.Priority)
		}
		if i.Status != nil {
			item.Status = Clean(*i.Status)
		}
		items = append(items, item)
	}
	return items, nil
}

// ParsePulls reads what hopper board-pulls printed.
func ParsePulls(text []byte) ([]Pull, error) {
	var in []*struct {
		Number float64
		Title  string
		Draft  bool
		Checks string
		Review string
	}
	if err := json.Unmarshal(text, &in); err != nil || in == nil {
		return nil, errors.New("hopper board-pulls printed something that isn't its JSON")
	}
	pulls := []Pull{}
	for _, p := range in {
		if p == nil {
			return nil, errors.New("hopper board-pulls gave an empty pull request")
		}
		pulls = append(pulls, Pull{Number: whole(p.Number), Title: Clean(p.Title), Draft: p.Draft, Checks: Clean(p.Checks), Review: Clean(p.Review)})
	}
	return pulls, nil
}

// sameRepo compares repo names as GitHub does, without case.
func sameRepo(a, b string) bool { return strings.EqualFold(a, b) }

// status is an item's status as hopper list prints it: Todo when it has none.
func status(item Item) string {
	if item.Status == "" {
		return "Todo"
	}
	return item.Status
}

func needsYou(item Item) bool { return strings.EqualFold(item.Status, "needs you") }

// shortRef is #12, or PR #12, for an item of the repo being shown.
func shortRef(item Item) string {
	if item.Kind == "pr" {
		return fmt.Sprintf("PR #%d", item.Number)
	}
	return fmt.Sprintf("#%d", item.Number)
}

// Detail is an issue or a pull request, as hopper board-item gives it.
type Detail struct {
	Pull          bool
	Number        int
	Title, State  string
	Author        string
	Created       time.Time
	Labels        []string
	Body          []string // its lines, Clean but for their indent
	CommentsTotal int
	Comments      []Comment // the newest first
	Pulls         []DetailPull
}

// Comment is one comment.
type Comment struct {
	Author string
	At     time.Time
	Body   []string
}

// DetailPull is a pull request with its checks and review.
type DetailPull struct {
	Number    int
	Title     string
	State     string
	Draft     bool
	Checks    string
	Review    string
	Runs      []Check
	RunsTotal int
}

// Check is one check, with a word as DetailPull.Checks has.
type Check struct{ Name, State string }

// ParseDetail reads what hopper board-item printed.
func ParseDetail(text []byte) (*Detail, error) {
	var in *struct {
		Kind          string
		Number        float64
		Title, State  string
		Author        string
		CreatedAt     string `json:"created_at"`
		Body          string
		Labels        []string
		CommentsTotal float64 `json:"comments_total"`
		Comments      []*struct {
			Author    string
			CreatedAt string `json:"created_at"`
			Body      string
		}
		Pulls []*struct {
			Number         float64
			Title, State   string
			Draft          bool
			Checks, Review string
			CheckRuns      []*struct{ Name, State string } `json:"check_runs"`
			CheckRunsTotal float64                         `json:"check_runs_total"`
		}
	}
	if err := json.Unmarshal(text, &in); err != nil || in == nil || in.Kind != "issue" && in.Kind != "pr" {
		return nil, errors.New("hopper board-item printed something that isn't its JSON")
	}
	d := &Detail{Pull: in.Kind == "pr", Number: whole(in.Number), Title: Clean(in.Title), State: Clean(in.State),
		Author: Clean(in.Author), Body: CleanLines(in.Body), CommentsTotal: whole(in.CommentsTotal)}
	d.Created, _ = time.Parse(time.RFC3339, in.CreatedAt)
	for _, l := range in.Labels {
		d.Labels = append(d.Labels, Clean(l))
	}
	for i := len(in.Comments) - 1; i >= 0; i-- { // GitHub gives the oldest of them first
		c := in.Comments[i]
		if c == nil {
			continue
		}
		one := Comment{Author: Clean(c.Author), Body: CleanLines(c.Body)}
		one.At, _ = time.Parse(time.RFC3339, c.CreatedAt)
		d.Comments = append(d.Comments, one)
	}
	for _, p := range in.Pulls {
		if p == nil {
			continue
		}
		pull := DetailPull{Number: whole(p.Number), Title: Clean(p.Title), State: Clean(p.State), Draft: p.Draft,
			Checks: Clean(p.Checks), Review: Clean(p.Review), RunsTotal: whole(p.CheckRunsTotal)}
		for _, c := range p.CheckRuns {
			if c != nil {
				pull.Runs = append(pull.Runs, Check{Name: Clean(c.Name), State: Clean(c.State)})
			}
		}
		d.Pulls = append(d.Pulls, pull)
	}
	return d, nil
}
