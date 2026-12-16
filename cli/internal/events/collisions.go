package events

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	defaultDays   = 28
	collisionDays = 3650
	shown         = 10 // of each list, as text
)

// RunCollisions is hopper lane collisions: how often cars were sent back to their lanes because they
// conflicted with the default branch, and in which files. It only tells; nothing is decided from it.
func RunCollisions(_ context.Context, args []string, env run.Env) int {
	if len(args) == 0 || args[0] != "collisions" {
		return env.Fail(run.Usage, fmt.Sprintf("this program has no such lane command: %q. Use hopper itself (see hopper lane --help).", args))
	}
	o, problem := parseCollisions(args[1:])
	if problem != "" {
		return env.Fail(run.Usage, problem)
	}
	path, err := logFile(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	_, text, err := after(path, 0)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	now := env.Clock.Now().UTC()
	r := report{Days: o.days, Since: now.AddDate(0, 0, -o.days).Format(time.RFC3339), Repos: []*repoReport{}}
	found, _ := filter{repo: o.repo, kinds: []string{"bumped", "in-review", "duplicate"}}.events(text)
	r.count(found, now)
	out := r.text()
	if o.json {
		out, err = r.json()
		if err != nil {
			return env.Fail(run.Error, fmt.Sprintf("couldn't write the report as JSON: %v.", err))
		}
	}
	if _, err := fmt.Fprint(env.Stdout, out); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("couldn't print the report: %v.", err))
	}
	if len(r.Repos) == 0 {
		if !o.json {
			env.Note(fmt.Sprintf("no item went In review or collided in the last %d days.", o.days))
		}
		return run.Nothing
	}
	return run.OK
}

type collisionOptions struct {
	repo string // in lower case, or empty for every repo
	days int
	json bool
}

func parseCollisions(args []string) (o collisionOptions, problem string) {
	o.days = defaultDays
	for ; len(args) > 0; args = args[1:] {
		switch arg := args[0]; {
		case arg == "--json":
			o.json = true
		case arg == "--days":
			if len(args) < 2 {
				return o, "--days needs a value."
			}
			args = args[1:]
			days, err := strconv.Atoi(args[0])
			if err != nil || !digits.MatchString(args[0]) || days < 1 || days > collisionDays {
				return o, fmt.Sprintf("--days takes a number from 1 to %d: %s", collisionDays, args[0])
			}
			o.days = days
		case strings.HasPrefix(arg, "-"):
			return o, "unknown option for lane collisions: " + arg + " (see hopper lane --help)"
		case o.repo != "":
			return o, "lane collisions takes one owner/repo."
		case !refs.ValidRepo(arg):
			return o, "lane collisions takes owner/repo: " + arg
		default:
			o.repo = jsontext.Lower(arg)
		}
	}
	return o, ""
}

type report struct {
	Days  int           `json:"days"`
	Since string        `json:"since"`
	Repos []*repoReport `json:"repos"`
}

// tally is what is counted for a repo, and again for each of its weeks.
type tally struct {
	Collisions int `json:"collisions"`
	// Collisions that name no file: recorded before #256, or git couldn't try the merge. Some of
	// them may have merged cleanly.
	WithoutFiles  int      `json:"without_files"`
	MainOnlyMoved int      `json:"main_only_moved"` // sent back, though git merges it cleanly
	InReview      int      `json:"in_review"`
	Rate          *float64 `json:"rate"` // collisions for each time an item went In review
}

type repoReport struct {
	Repo string `json:"repo"`
	tally
	ItemsCollided int          `json:"items_collided"`
	ItemsInReview int          `json:"items_in_review"`
	ItemRate      *float64     `json:"item_rate"`
	Files         []fileCount  `json:"files"`
	Pairs         []pairCount  `json:"pairs"`
	Causes        []causeCount `json:"causes"`
	Items         []*itemCount `json:"items"`
	Duplicates    []duplicate  `json:"duplicates"`
	Weeks         []*week      `json:"weeks"`

	files, causes map[string]int
	pairs         map[[2]string]int
	items         map[string]*itemCount
	weeks         map[string]*week
}

type fileCount struct {
	Path  string `json:"path"`
	Count int    `json:"count"`
}

type pairCount struct {
	Paths [2]string `json:"paths"`
	Count int       `json:"count"`
}

type causeCount struct {
	PR    string `json:"pr"`
	Count int    `json:"count"`
}

type itemCount struct {
	Ref        string `json:"ref"`
	Collisions int    `json:"collisions"`
	InReview   int    `json:"in_review"`
}

type duplicate struct {
	Ref string `json:"ref"`
	Of  string `json:"duplicate_of"`
}

type week struct {
	Week string `json:"week"` // its Monday, in UTC
	tally
}

// count fills the report from the events of the last r.Days days before now.
func (r *report) count(found []*jsontext.Object, now time.Time) {
	since := now.AddDate(0, 0, -r.Days)
	repos := map[string]*repoReport{}
	for _, event := range found {
		at, err := time.Parse(time.RFC3339, text(event, "time"))
		name := lower(event, "repo")
		if err != nil || at.Before(since) || at.After(now) || name == "" {
			continue
		}
		repo := repos[name]
		if repo == nil {
			repo = &repoReport{
				Repo: name, Duplicates: []duplicate{}, files: map[string]int{}, causes: map[string]int{},
				pairs: map[[2]string]int{}, items: map[string]*itemCount{}, weeks: map[string]*week{},
			}
		}
		if repo.add(event, monday(at)) {
			repos[name] = repo
		}
	}
	for _, repo := range repos {
		repo.finish(monday(now))
		r.Repos = append(r.Repos, repo)
	}
	slices.SortFunc(r.Repos, func(a, b *repoReport) int { return cmp.Compare(a.Repo, b.Repo) })
}

// add counts one event in the week that starts on start, and says whether it was one to count.
func (r *repoReport) add(event *jsontext.Object, start time.Time) bool {
	ref := lower(event, "ref")
	switch text(event, "kind") {
	case "in-review":
		r.week(start).InReview++
		r.InReview++
		r.item(ref).InReview++
	case "duplicate":
		r.Duplicates = append(r.Duplicates, duplicate{Ref: ref, Of: lower(event, "duplicate_of")})
	default:
		c, ok := readCollision(event)
		if !ok {
			return false
		}
		for _, t := range []*tally{&r.tally, &r.week(start).tally} {
			switch {
			case c.clean:
				t.MainOnlyMoved++
			case len(c.paths) == 0:
				t.WithoutFiles++
				t.Collisions++
			default:
				t.Collisions++
			}
		}
		if c.clean {
			return true
		}
		r.item(ref).Collisions++
		for i, path := range c.paths {
			r.files[path]++
			for _, other := range c.paths[i+1:] { // sorted, so a pair has one order
				r.pairs[[2]string{path, other}]++
			}
		}
		for _, pr := range c.causes {
			r.causes[pr]++
		}
	}
	return true
}

func (r *repoReport) item(ref string) *itemCount {
	if r.items[ref] == nil {
		r.items[ref] = &itemCount{Ref: ref}
	}
	return r.items[ref]
}

func (r *repoReport) week(start time.Time) *week {
	name := start.Format(time.DateOnly)
	if r.weeks[name] == nil {
		r.weeks[name] = &week{Week: name}
	}
	return r.weeks[name]
}

// finish makes the lists, with every week from the first one counted to last.
func (r *repoReport) finish(last time.Time) {
	r.Files, r.Pairs, r.Causes, r.Items, r.Weeks = []fileCount{}, []pairCount{}, []causeCount{}, []*itemCount{}, []*week{}
	for path, n := range r.files {
		r.Files = append(r.Files, fileCount{path, n})
	}
	slices.SortFunc(r.Files, func(a, b fileCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Path, b.Path))
	})
	for paths, n := range r.pairs {
		r.Pairs = append(r.Pairs, pairCount{paths, n})
	}
	slices.SortFunc(r.Pairs, func(a, b pairCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), slices.Compare(a.Paths[:], b.Paths[:]))
	})
	for pr, n := range r.causes {
		r.Causes = append(r.Causes, causeCount{pr, n})
	}
	slices.SortFunc(r.Causes, func(a, b causeCount) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.PR, b.PR))
	})
	for _, item := range r.items {
		r.Items = append(r.Items, item)
		if item.Collisions > 0 {
			r.ItemsCollided++
		}
		if item.InReview > 0 {
			r.ItemsInReview++
		}
	}
	slices.SortFunc(r.Items, func(a, b *itemCount) int {
		return cmp.Or(cmp.Compare(b.Collisions, a.Collisions), cmp.Compare(a.Ref, b.Ref))
	})
	r.Rate, r.ItemRate = rate(r.Collisions, r.InReview), rate(r.ItemsCollided, r.ItemsInReview)
	first := last
	for name := range r.weeks {
		if start, err := time.Parse(time.DateOnly, name); err == nil && start.Before(first) {
			first = start
		}
	}
	for start := first; !start.After(last); start = start.AddDate(0, 0, 7) {
		w := r.week(start)
		w.Rate = rate(w.Collisions, w.InReview)
		r.Weeks = append(r.Weeks, w)
	}
}

// rate is n out of of, or nil when there is nothing to divide by.
func rate(n, of int) *float64 {
	if of == 0 {
		return nil
	}
	value := float64(n) / float64(of)
	return &value
}

// monday is the start of t's week, in UTC.
func monday(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day()-(int(t.Weekday())+6)%7, 0, 0, 0, 0, time.UTC)
}

type collision struct {
	clean         bool // git merges it without a conflict
	paths, causes []string
}

// What hopper wrote before bumps had a conflict field. The car's own name comes twice, which keeps
// out a review's findings that mention a conflict.
var oldConflict = regexp.MustCompile(`^(\S+) bumped from train \S+: (\S+) (?:` +
	`can't go in a train: (?:its required checks failed \(.*\), and )?it conflicts with the default branch\. Merge |` +
	`conflicts with the default branch(?: in .*)?\. Bring )`)

// readCollision returns what a bumped event says about a conflict, and whether it had one.
func readCollision(event *jsontext.Object) (c collision, ok bool) {
	conflict, ok := event.Get("conflict").(*jsontext.Object)
	if !ok {
		if event.Has("reason") {
			return c, false
		}
		match := oldConflict.FindStringSubmatch(text(event, "text"))
		return c, match != nil && match[1] == match[2]
	}
	c.clean = conflict.Get("real") == false
	paths, _ := conflict.Get("paths").([]any)
	for _, path := range paths {
		if path, ok := path.(string); ok {
			c.paths = append(c.paths, path)
		}
	}
	with, _ := conflict.Get("with").([]any)
	for _, cause := range with {
		if cause, ok := cause.(*jsontext.Object); ok && lower(cause, "pr") != "" {
			c.causes = append(c.causes, lower(cause, "pr"))
		}
	}
	c.paths, c.causes = unique(c.paths), unique(c.causes)
	return c, true
}

func unique(list []string) []string {
	slices.Sort(list)
	return slices.Compact(list)
}

// text is an event's text under key, or empty when it is anything else.
func text(event *jsontext.Object, key string) string {
	s, _ := event.Get(key).(string)
	return s
}

// lower is the same for a repo or a ref, which events have as they were typed.
func lower(event *jsontext.Object, key string) string { return jsontext.Lower(text(event, key)) }

func (r report) json() (string, error) {
	var b strings.Builder
	out := json.NewEncoder(&b)
	out.SetEscapeHTML(false)
	out.SetIndent("", "  ")
	err := out.Encode(r)
	return b.String(), err
}

func (r report) text() string {
	var b strings.Builder
	for i, repo := range r.Repos {
		if i > 0 {
			b.WriteByte('\n')
		}
		repo.write(&b, r.Days)
	}
	return b.String()
}

func (r *repoReport) write(b *strings.Builder, days int) {
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(b, format+"\n", args...) }
	say("%s, the last %d days", r.Repo, days)
	say("  collisions: %d, for %d times an item went In review (%s)", r.Collisions, r.InReview, percent(r.Rate))
	say("  items that collided: %d, of %d that went In review (%s)", r.ItemsCollided, r.ItemsInReview, percent(r.ItemRate))
	if r.MainOnlyMoved > 0 {
		say("  sent back though only the default branch had moved: %d (not counted above)", r.MainOnlyMoved)
	}
	if r.WithoutFiles > 0 {
		say("  collisions with no files recorded: %d (some of them may have merged cleanly)", r.WithoutFiles)
	}
	section(say, "files that collide most", r.Files, func(f fileCount) string {
		return fmt.Sprintf("%4d  %s", f.Count, plain(f.Path))
	})
	section(say, "files that collide together", r.Pairs, func(p pairCount) string {
		return fmt.Sprintf("%4d  %s + %s", p.Count, plain(p.Paths[0]), plain(p.Paths[1]))
	})
	section(say, "merged PRs that others collided with", r.Causes, func(c causeCount) string {
		return fmt.Sprintf("%4d  %s", c.Count, plain(c.PR))
	})
	collided := slices.DeleteFunc(slices.Clone(r.Items), func(i *itemCount) bool { return i.Collisions == 0 })
	section(say, "items that collided most", collided, func(i *itemCount) string {
		return fmt.Sprintf("%4d  %s", i.Collisions, plain(i.Ref))
	})
	section(say, "duplicates", r.Duplicates, func(d duplicate) string {
		return fmt.Sprintf("  %s of %s", plain(d.Ref), plain(d.Of))
	})
	say("  by week (from Monday, UTC):")
	for _, w := range r.Weeks {
		line := fmt.Sprintf("%s  %3d of %3d  %s", w.Week, w.Collisions, w.InReview, percent(w.Rate))
		if w.WithoutFiles > 0 {
			line += fmt.Sprintf("  (%d with no files recorded)", w.WithoutFiles)
		}
		say("    %s", line)
	}
}

// section writes the first lines of a list under a title, and nothing for an empty one.
func section[T any](say func(string, ...any), title string, list []T, line func(T) string) {
	if len(list) == 0 {
		return
	}
	say("  %s:", title)
	for _, entry := range list[:min(shown, len(list))] {
		say("  %s", line(entry))
	}
	if more := len(list) - shown; more > 0 {
		say("    and %d more (--json has them all)", more)
	}
}

func percent(rate *float64) string {
	if rate == nil {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", *rate*100)
}

// plain is a name for a terminal: without control characters, which a file's name can have.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}
