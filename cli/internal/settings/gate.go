package settings

import (
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// What the trains' gate and next ask of the settings.

// Required returns the checks that a pull request needs to be ready.
func (s *Settings) Required() []string { return texts(object(s.doc.Get("ci")).Get("required")) }

// OptionalWhenSkipped returns the required checks that also pass when GitHub reports them as skipped.
func (s *Settings) OptionalWhenSkipped() []string {
	return texts(object(s.doc.Get("ci")).Get("optional_when_skipped"))
}

// MergeOnly says whether the repo has nowhere to deploy: its trains end once the merge's checks on the
// default branch are green.
func (s *Settings) MergeOnly() bool { return object(s.doc.Get("deploy")).Get("none") == true }

// RerunsCI says whether failed CI that a deploy waits for is run again.
func (s *Settings) RerunsCI() bool { return object(s.doc.Get("deploy")).Get("rerun_failed_ci") == true }

// MergeRules returns the rule of each file that is merged without judgment.
func (s *Settings) MergeRules() map[string]string {
	rules := map[string]string{}
	given := object(object(s.doc.Get("trains")).Get("merge_rules"))
	for _, path := range given.Keys() {
		rules[path] = jsontext.Text(given.Get(path))
	}
	return rules
}

// CarsPerTrain returns how many cars a train has at most.
func (s *Settings) CarsPerTrain() int {
	return int(number(object(s.doc.Get("trains")).Get("cars_per_train")))
}

// Every returns how long after a train the next one leaves, also when it isn't full.
func (s *Settings) Every() time.Duration {
	return time.Duration(number(object(s.doc.Get("trains")).Get("every_hours")) * float64(time.Hour))
}

// Exclusions say which pull requests only the owner can merge.
type Exclusions struct {
	Paths           []string // patterns, as in a shell's case
	Labels, Markers []string
	DependabotMajor bool
	// Migrations are patterns of files that may only be added, without these words in them.
	Migrations, Forbid []string
}

// Exclusions returns the exclusions. A pattern or word with line ends in it is one for each line.
func (s *Settings) Exclusions() Exclusions {
	given := object(s.doc.Get("exclusions"))
	migrations := object(given.Get("migrations"))
	return Exclusions{
		Paths: perLine(given.Get("paths")), Labels: texts(given.Get("labels")), Markers: texts(given.Get("markers")),
		DependabotMajor: given.Get("dependabot_major") != false,
		Migrations:      perLine(migrations.Get("paths")), Forbid: perLine(migrations.Get("forbid")),
	}
}

func texts(v any) []string {
	var all []string
	for _, text := range list(v) {
		all = append(all, jsontext.Text(text))
	}
	return all
}

func perLine(v any) []string {
	var all []string
	for _, text := range texts(v) {
		for line := range strings.SplitSeq(text, "\n") {
			if line != "" {
				all = append(all, line)
			}
		}
	}
	return all
}

// opens is how far ahead NextOpening looks.
const opens = 8

// NextOpening returns the first time from at on when the deploy window is open. ok is false when there is
// none in sight. Only the times when the window can open are tried: the start of each open window on
// each of the next 8 days, and the end of each blackout.
func (s *Settings) NextOpening(at time.Time) (opening time.Time, ok bool) {
	if s.Window(at).Open {
		return at, true
	}
	windows := object(s.doc.Get("windows"))
	consider := func(stamp string) {
		t, valid := wallTime(stamp, s.zone)
		if valid && t.After(at) && (!ok || t.Before(opening)) && s.Window(t).Open {
			opening, ok = t, true
		}
	}
	for day := range opens + 1 {
		date := s.dayAfter(at, day)
		for _, w := range list(windows.Get("open")) {
			consider(date + "T" + strings.TrimSpace(jsontext.Text(object(w).Get("from"))))
		}
	}
	for _, b := range list(windows.Get("blackouts")) {
		consider(strings.TrimSpace(jsontext.Text(object(b).Get("to"))))
	}
	return opening, ok
}

// NextMidnight returns when the day after the one at at starts where the deploy window is.
func (s *Settings) NextMidnight(at time.Time) time.Time {
	midnight, _ := wallTime(s.dayAfter(at, 1)+"T00:00", s.zone)
	return midnight
}

// dayAfter returns the date some days after a time, by the calendar: a day can have 23 or 25 hours.
func (s *Settings) dayAfter(at time.Time, days int) string {
	local := at.In(s.zone)
	return time.Date(local.Year(), local.Month(), local.Day()+days, 12, 0, 0, 0, time.UTC).Format(time.DateOnly)
}

// wallTime returns the first time that a clock in zone shows stamp (2006-01-02T15:04). When a clock change
// skips that, it is the first time after the change.
func wallTime(stamp string, zone *time.Location) (time.Time, bool) {
	const layout = "2006-01-02T15:04"
	wall, err := time.Parse(layout, stamp)
	if err != nil {
		return time.Time{}, false
	}
	// Both offsets that it can have: the one in use a day before, and the one a day after.
	_, before := wall.Add(-24 * time.Hour).In(zone).Zone()
	_, after := wall.Add(24 * time.Hour).In(zone).Zone()
	early := wall.Add(-time.Duration(max(before, after)) * time.Second).In(zone)
	late := wall.Add(-time.Duration(min(before, after)) * time.Second).In(zone)
	for _, t := range []time.Time{early, late} {
		if t.Format(layout) == stamp {
			return t, true
		}
	}
	change, _ := late.ZoneBounds()
	return change, true
}
