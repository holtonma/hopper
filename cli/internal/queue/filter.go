package queue

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// filter is what the options of list, next and queue ask for.
type filter struct {
	labels []string // an item needs them all
	repo   string   // "" for every repo
	status string   // "" for every one
	done   bool     // finished items too
	all    bool     // the whole board
	scoped bool     // repo is the current one, and the user didn't name it
	limit  int      // 0 for no limit
	json   bool
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// parse reads the options of a command that takes the allowed ones. An error is the sentence for the
// user, about how the command was used.
func parse(command string, args []string, allowed ...string) (filter, error) {
	var f filter
	for len(args) > 0 {
		option := args[0]
		args = args[1:]
		if !slices.Contains(allowed, option) {
			return f, fmt.Errorf("unknown option for %[1]s: %[2]s (see hopper %[1]s --help)", command, option)
		}
		switch option {
		case "--json":
			f.json = true
			continue
		case "--all":
			f.all = true
			continue
		case "--done":
			f.done = true
			continue
		}
		if len(args) == 0 {
			return f, errors.New(option + " needs a value.")
		}
		value := args[0]
		args = args[1:]
		switch option {
		case "--label":
			f.labels = append(f.labels, value)
		case "--repo":
			if !refs.ValidRepo(value) {
				return f, errors.New("--repo takes owner/repo: " + value)
			}
			f.repo = value
		case "--status":
			var err error
			if f.status, err = statusName(value); err != nil {
				return f, err
			}
		case "--limit":
			if !digits.MatchString(value) {
				return f, errors.New("--limit takes a number: " + value)
			}
			var err error
			if f.limit, err = strconv.Atoi(value); err != nil {
				f.limit = math.MaxInt // more than there can be
			}
		}
	}
	return f, nil
}

// statusName returns the board's name of a status as it is written on the command line.
func statusName(slug string) (string, error) {
	switch jsontext.Lower(strings.TrimRight(slug, "\n")) {
	case "todo":
		return "Todo", nil
	case "in-progress", "in progress":
		return "In progress", nil
	case "needs-you", "needs you":
		return "Needs you", nil
	case "in-review", "in review":
		return "In review", nil
	case "done":
		return "Done", nil
	case "waiting":
		return "Waiting", nil
	}
	return "", fmt.Errorf("unknown status: %s (todo, in-progress, needs-you, in-review, done)", slug)
}

// scope settles which repo it is about: the one of --repo, every one with --all, and else the current
// one, when there is one. It tells the user when it chose the current one. An error is the sentence for
// the user, without its full stop.
func (f *filter) scope(ctx context.Context, env run.Env, client *gh.Client) error {
	if f.repo != "" && f.all {
		return errors.New("use --repo or --all, not both")
	}
	if f.repo != "" || f.all {
		return nil
	}
	repo, err := client.CurrentRepo(ctx)
	if err != nil || repo == "" {
		return nil // not in a GitHub repo: the whole board
	}
	f.repo, f.scoped = repo, true
	env.Note(fmt.Sprintf("showing %s only (--all for the whole board)", repo))
	return nil
}

// of returns the items that the filter lets through, in the order that order puts them.
func (f *filter) of(b *board.Board, order func([]board.Item) []board.Item) []board.Item {
	var found []board.Item
	for _, item := range b.Items {
		if f.lets(item) {
			found = append(found, item)
		}
	}
	found = order(found)
	if f.limit > 0 && len(found) > f.limit {
		found = found[:f.limit]
	}
	return found
}

func (f *filter) lets(item board.Item) bool {
	if item.Archived || !f.done && item.Done() {
		return false
	}
	if f.repo != "" && jsontext.Lower(item.Repo) != jsontext.Lower(f.repo) {
		return false
	}
	for _, label := range f.labels {
		if !slices.ContainsFunc(item.Labels, func(has string) bool { return jsontext.Lower(has) == jsontext.Lower(label) }) {
			return false
		}
	}
	status := "Todo" // what the board leaves empty
	if item.Status != nil {
		status = *item.Status
	}
	return f.status == "" || jsontext.Lower(status) == jsontext.Lower(f.status)
}
