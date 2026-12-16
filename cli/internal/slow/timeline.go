package slow

import (
	"regexp"
	"strings"
	"time"
)

// cause is what an item waits for.
type cause string

const (
	nothing    cause = "" // being built, shipped, or not known
	forTrain   cause = "train"
	forStart   cause = "stopped"
	forReview  cause = "review"
	forCI      cause = "ci"
	forDeploy  cause = "deploy"
	forRework  cause = "rework"
	forOwner   cause = "owner"
	forLimit   cause = "limit"
	byHandText       = "Reverted by hand, so not shipped: "
)

// span is a stretch of time that something took.
type span struct {
	cause    cause
	why      reason
	item     string
	repo     string
	train    string // the key of the train it was on, or that sent it back or stopped it; "" without one
	from, to time.Time
	wait     int // the same for the parts of one wait that stops interrupted
}

// item is an issue or PR, and what it waits for now.
type item struct {
	name  string
	now   span
	train string  // the train it is aboard, or the one that sent it back
	last  int     // its latest span in timeline.spans
	held  *rework // what a park interrupted
}

type rework struct {
	why   reason
	train string
}

type train struct {
	repo, id   string
	pr         string // its release PR
	cars       []string
	atCI       bool
	reviewBump bool
}

// timeline turns the events, in order, into spans.
type timeline struct {
	prs    map[string]string // a PR's key to its item's
	items  map[string]*item
	order  []*item
	trains map[string]*train
	stops  map[string]*span // by repo; "" is all repos
	panes  map[string]*span

	spans   []span // what items and panes waited for, with an end
	halts   []span // departures stopped
	unended []span // waits whose end the log doesn't show
}

var (
	inReview  = regexp.MustCompile(`^\S+ is In review: (\S+)$`)
	assembled = regexp.MustCompile(`^train \S+: (.+)$`)
	atStop    = regexp.MustCompile(`^train \S+ at (\S+)$`)
	queuedAt  = regexp.MustCompile(`^\S+ queued \(at [0-9]+\)$`)
	prURL     = regexp.MustCompile(`^https://github\.com/([^/\s]+/[^/\s]+)/pull/([0-9]+)/?$`)
)

// key is the one name of an issue or PR, however it was written.
func key(ref string) string {
	return strings.ToLower(prURL.ReplaceAllString(strings.TrimSpace(ref), "$1#$2"))
}

func newTimeline(events []Event) *timeline {
	t := &timeline{
		prs:    map[string]string{},
		items:  map[string]*item{},
		trains: map[string]*train{},
		stops:  map[string]*span{},
		panes:  map[string]*span{},
	}
	// First, since a lane may name an item's PR only later.
	for _, ev := range events {
		if ev.Ref == "" {
			continue
		}
		var found []string
		switch ev.Kind {
		case "in-review":
			found = inReview.FindStringSubmatch(ev.Text)
		case "bumped":
			found = bumpPrefix.FindStringSubmatch(ev.Text)
		}
		if found != nil {
			t.prs[key(found[1])] = key(ev.Ref)
		}
	}
	return t
}

// item returns the item of a ref or of a PR.
func (t *timeline) item(ref string) *item {
	name := key(ref)
	if of, ok := t.prs[name]; ok {
		name = of
	}
	it := t.items[name]
	if it == nil {
		it = &item{name: name, last: -1}
		t.items[name] = it
		t.order = append(t.order, it)
	}
	return it
}

// end closes what the item waits for.
func (t *timeline) end(it *item, at time.Time) {
	if it.now.cause != nothing {
		it.now.to = at
		it.last = len(t.spans)
		t.spans = append(t.spans, it.now)
	}
	it.now = span{}
}

// begin makes the item wait for something else from now on.
func (t *timeline) begin(it *item, c cause, why reason, ev Event) {
	t.end(it, ev.Time)
	it.now = span{cause: c, why: why, item: it.name, repo: ev.Repo, train: t.known(trainKey(ev)), from: ev.Time}
}

// known is the key of a train that was assembled, or "": a car sent back before any train names one that
// never was, like conflict-20261215.
func (t *timeline) known(name string) string {
	if t.trains[name] == nil {
		return ""
	}
	return name
}

func (t *timeline) sendBack(it *item, why reason, ev Event) {
	t.begin(it, forRework, why, ev)
	it.train, it.held = trainKey(ev), nil
}

func trainKey(ev Event) string { return ev.Repo + " " + ev.Train }

// aboard says whether the item is on the train now.
func (it *item) aboard(name string) bool {
	return it.train == name && it.onTrain()
}

func (it *item) onTrain() bool {
	return it.now.cause == forReview || it.now.cause == forCI || it.now.cause == forDeploy
}

// cars calls do with each item that is still aboard the event's train.
func (t *timeline) cars(ev Event, do func(*item)) {
	tr := t.trains[trainKey(ev)]
	if tr == nil {
		return
	}
	for _, name := range tr.cars {
		if it := t.items[name]; it.aboard(trainKey(ev)) {
			do(it)
		}
	}
}

func (t *timeline) claimed(ev Event) {
	it := t.item(ev.Ref)
	switch it.now.cause {
	case forOwner, forLimit:
		t.answered(it, ev)
	case forTrain: // taken back to work on
		t.end(it, ev.Time)
	}
}

// answered ends a park. Rework that it interrupted goes on.
func (t *timeline) answered(it *item, ev Event) {
	held := it.held
	if held == nil {
		t.end(it, ev.Time)
		return
	}
	t.begin(it, forRework, held.why, ev)
	it.now.train = t.known(held.train)
	it.train, it.held = held.train, nil
}

func (t *timeline) inReview(ev Event) {
	it := t.item(ev.Ref)
	if it.now.cause == forTrain || it.onTrain() {
		return
	}
	t.begin(it, forTrain, reason{}, ev)
	it.train, it.held = "", nil
}

func (t *timeline) parked(ev Event, why reason) {
	it := t.item(ev.Ref)
	if it.now.cause == forRework {
		it.held = &rework{why: it.now.why, train: it.train}
	}
	c := forOwner
	if why.name == limit {
		c = forLimit
	}
	t.begin(it, c, why, ev)
	it.train = ""
}

func (t *timeline) assembled(ev Event) {
	found := assembled.FindStringSubmatch(ev.Text)
	if found == nil || ev.Train == "" {
		return
	}
	tr := &train{repo: ev.Repo, id: show(ev.Train, 100), pr: show(ev.Ref, 100)}
	t.trains[trainKey(ev)] = tr
	for _, pr := range strings.Split(found[1], ", ") {
		it := t.item(pr)
		t.begin(it, forReview, reason{}, ev)
		it.train, it.held = trainKey(ev), nil
		tr.cars = append(tr.cars, it.name)
	}
}

// atStop is a train's first time at one of its stops.
func (t *timeline) atStop(ev Event) {
	found := atStop.FindStringSubmatch(ev.Text)
	if found == nil {
		return
	}
	next := nothing
	switch found[1] {
	case "ci":
		next = forCI
		if tr := t.trains[trainKey(ev)]; tr != nil {
			tr.atCI = true
		}
	case "merge", "deploy", "verify", "revert", "finish":
		next = forDeploy
	}
	if next == nothing {
		return
	}
	t.cars(ev, func(it *item) {
		if it.now.cause != next && it.now.cause != forDeploy {
			t.begin(it, next, reason{}, ev)
		}
	})
}

// bumped returns why, for the counts.
func (t *timeline) bumped(ev Event) reason {
	it := t.item(ev.Ref)
	tr := t.trains[trainKey(ev)]
	if !it.aboard(trainKey(ev)) {
		tr = nil
	}
	why := bumpReason(ev, tr)
	if tr != nil && why.name == review {
		tr.reviewBump = true
	}
	t.sendBack(it, why, ev)
	return why
}

// abandoned returns why, and how many cars were still aboard.
func (t *timeline) abandoned(ev Event) (why reason, aboard int) {
	why = abandonReason(ev, t.trains[trainKey(ev)])
	t.cars(ev, func(it *item) {
		aboard++
		if it.now.cause == forDeploy && it.last >= 0 && t.spans[it.last].cause == forCI {
			// GitHub refused the merge, so nothing was deployed: all of it was the wait to merge.
			t.spans[it.last].to = ev.Time
			it.now = span{}
		}
		t.begin(it, forTrain, reason{}, ev)
		it.train = ""
	})
	return why, aboard
}

// failed is a train whose merge was, or should have been, taken back. A later event of the same
// train finds nobody aboard, so it changes nothing.
func (t *timeline) failed(ev Event) {
	t.cars(ev, func(it *item) { t.sendBack(it, reason{name: "reverted"}, ev) })
}

func (t *timeline) shipped(ev Event) {
	tr := t.trains[trainKey(ev)]
	if tr == nil {
		return
	}
	out := map[string]bool{}
	if _, list, ok := strings.Cut(ev.Text, byHandText); ok {
		for _, pr := range strings.Split(list, ", ") {
			out[t.item(pr).name] = true
		}
	}
	for _, name := range tr.cars {
		it := t.items[name]
		// In rework after this train's revert: it was deployed again, and shipped.
		again := it.train == trainKey(ev) && it.now.cause == forRework && it.now.why.name == "reverted"
		switch {
		case out[name] && it.aboard(trainKey(ev)):
			t.sendBack(it, reason{name: "reverted by hand"}, ev)
		case !out[name] && (again || it.aboard(trainKey(ev))):
			t.end(it, ev.Time)
			it.train = ""
		}
	}
}

// stopped keeps the first reason when departures are stopped again.
func (t *timeline) stopped(ev Event) {
	if t.stops[ev.Repo] == nil {
		t.stops[ev.Repo] = &span{cause: forStart, why: stopReason(ev), repo: ev.Repo, train: t.known(trainKey(ev)), from: ev.Time}
	}
}

func (t *timeline) started(ev Event) {
	if s := t.stops[ev.Repo]; s != nil {
		s.to = ev.Time
		t.halts = append(t.halts, *s)
		delete(t.stops, ev.Repo)
	}
}

func (t *timeline) paused(ev Event) {
	pane, _, _ := strings.Cut(ev.Text, " hit a usage limit")
	if before := t.panes[pane]; before != nil {
		// Somebody continued it by hand, and nothing says when.
		t.unended = append(t.unended, *before)
	}
	t.panes[pane] = &span{cause: forLimit, why: reason{name: "session paused"}, item: show(pane, 100), repo: ev.Repo, from: ev.Time}
}

func (t *timeline) resumed(ev Event) {
	pane, _, _ := strings.Cut(ev.Text, " is working again")
	if s := t.panes[pane]; s != nil {
		s.to = ev.Time
		t.spans = append(t.spans, *s)
		delete(t.panes, pane)
	}
}

// finish ends the timeline at now. A stop in force counts up to now. Other waits without an end are
// kept apart: an item merged by hand leaves no event, so its wait would grow for ever.
func (t *timeline) finish(now time.Time) {
	for _, s := range t.stops {
		s.to = now
		t.halts = append(t.halts, *s)
	}
	for _, it := range t.order {
		if it.now.cause == nothing {
			continue
		}
		t.unended = append(t.unended, it.now)
	}
	for _, s := range t.panes {
		t.unended = append(t.unended, *s)
	}
	t.splitAtStops()
}

// canBeStopped is for waits that go on because departures are stopped: no train leaves then.
func (s span) canBeStopped() bool {
	return s.cause == forTrain || s.cause == forReview || s.cause == forCI
}

// holds says whether a stop is for the train that a wait is for.
func (s span) holds(wait span) bool { return s.repo == "" || s.repo == wait.repo }

// causeAt is what a wait without an end was for at a time: a stop in force then comes first.
func (t *timeline) causeAt(s span, at time.Time) cause {
	for _, halt := range t.halts {
		if s.canBeStopped() && halt.holds(s) && halt.from.Before(at) && !halt.to.Before(at) {
			return forStart
		}
	}
	return s.cause
}

// splitAtStops gives the part of each wait in which departures were stopped to the stop.
func (t *timeline) splitAtStops() {
	sortSpans(t.halts)
	var split []span
	for i, s := range t.spans {
		s.wait = i
		if !s.canBeStopped() {
			split = append(split, s)
			continue
		}
		for _, halt := range t.halts {
			if !halt.holds(s) {
				continue
			}
			from, to := later(s.from, halt.from), earlier(s.to, halt.to)
			if !from.Before(to) {
				continue
			}
			if s.from.Before(from) {
				before := s
				before.to = from
				split = append(split, before)
			}
			during := s
			during.cause, during.why, during.train, during.from, during.to = forStart, halt.why, halt.train, from, to
			split = append(split, during)
			s.from = to
		}
		if s.from.Before(s.to) {
			split = append(split, s)
		}
	}
	t.spans = split
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
