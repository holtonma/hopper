package slow

import (
	"regexp"
	"strings"
	"unicode"
)

const (
	notRecorded = "not recorded"
	review      = "review"
	conflict    = "conflict"
	limit       = "limit"
)

// reason is why an event happened. fromText is true when the event has no reason of its own, so it
// was worked out from hopper's wording and the order of the events.
type reason struct {
	name     string
	fromText bool
}

// wording is one fixed text of hopper's, and the reason it stands for.
type wording struct {
	text *regexp.Regexp
	name string
}

var (
	bumpPrefix = regexp.MustCompile(`^(\S+) bumped from train \S+: `)
	bumpTexts  = []wording{
		{regexp.MustCompile(`^\S+ conflicts with the default branch`), conflict},
		{regexp.MustCompile(`^\S+ was in [0-9]+ trains whose CI failed`), "train-ci"},
		{regexp.MustCompile(`^The train's tests failed with `), "train-tests"},
		{regexp.MustCompile(`^Train ((plan|audit|review) )*HOLD`), review},
	}
	parkTexts = []wording{
		{regexp.MustCompile(`^Train exclusion:`), "exclusion"},
	}
	abandonPrefix = regexp.MustCompile(`^(no train|train \S+ abandoned): `)
	abandonTexts  = []wording{
		{regexp.MustCompile(`^the default branch moved`), "base-moved"},
		{regexp.MustCompile(` kept moving while the train was tested`), "base-moved"},
		{regexp.MustCompile(`^a car changed: `), "car-changed"},
		{regexp.MustCompile(`^CI `), "ci"},
		{regexp.MustCompile(`^the PR's head moved`), "ci"},
		{regexp.MustCompile(`^(every car was bumped|no car is left)`), "no-cars"},
		{regexp.MustCompile(` changed on \S+ meanwhile`), "settings-changed"},
		{regexp.MustCompile(`^the tests fail on .* without any car`), "base-broken"},
	}
	stopTexts = []wording{
		{regexp.MustCompile(`^departures stopped: train \S+ failed: deploy failed`), "deploy"},
		{regexp.MustCompile(`^departures stopped: train \S+ failed:`), "train-failed"},
		{regexp.MustCompile(`prove nothing`), "checks-unproven"},
	}
)

// own returns the reason that the event itself gives, if it does. Any value counts. The names worked out
// from text are the same ones where they can be, so old and new events add up.
func own(ev Event) (reason, bool) {
	name := show(ev.Reason, 40)
	return reason{name: name}, name != ""
}

func match(texts []wording, text string) string {
	for _, w := range texts {
		if w.text.MatchString(text) {
			return w.name
		}
	}
	return ""
}

// orNotRecorded is a reason from the text, or that there is none.
func orNotRecorded(name string) reason {
	if name == "" {
		return reason{name: notRecorded}
	}
	return reason{name: name, fromText: true}
}

// bumpReason takes the train the car was on, or nil when it was bumped from none.
func bumpReason(ev Event, t *train) reason {
	if r, ok := own(ev); ok {
		return r
	}
	switch {
	case strings.HasPrefix(ev.Train, "conflict-"):
		return orNotRecorded(conflict)
	case strings.HasPrefix(ev.Train, "ci-"):
		return orNotRecorded("ci")
	}
	name := match(bumpTexts, bumpPrefix.ReplaceAllString(ev.Text, ""))
	if name == "" && t != nil && !t.atCI {
		// Only the conductor bumps a car between the assembly and CI, for a finding of the train's review.
		name = review
	}
	return orNotRecorded(name)
}

// collided says whether a bumped car conflicted with the default branch, perhaps beside other problems.
// The text counts only for an event without a reason of its own, as in lane collisions: a review's words can mention
// a conflict too.
func collided(ev Event, r reason) bool {
	if ev.Conflict != nil {
		return *ev.Conflict
	}
	if r.name == conflict {
		return true
	}
	_, hasReason := own(ev)
	return !hasReason && strings.Contains(ev.Text, "it conflicts with the default branch")
}

func parkReason(ev Event) reason {
	if r, ok := own(ev); ok {
		return r
	}
	return orNotRecorded(match(parkTexts, ev.Text))
}

func abandonReason(ev Event, t *train) reason {
	if r, ok := own(ev); ok {
		return r
	}
	text := abandonPrefix.ReplaceAllString(ev.Text, "")
	if text == "abandoned by the conductor" {
		if t != nil && t.reviewBump {
			return orNotRecorded(review)
		}
		return orNotRecorded("conductor")
	}
	name := match(abandonTexts, text)
	if name == "" && t != nil && t.atCI {
		name = "ci" // the failed check's own words
	}
	return orNotRecorded(name)
}

func stopReason(ev Event) reason {
	if r, ok := own(ev); ok {
		return r
	}
	if name := match(stopTexts, ev.Text); name != "" {
		return orNotRecorded(name)
	}
	return orNotRecorded("manual")
}

// show makes text from the log safe to print: one line, nothing invisible, at most limit characters.
func show(text string, limit int) string {
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, text))
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit])
	}
	return text
}
