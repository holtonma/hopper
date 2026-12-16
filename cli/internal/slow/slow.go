// Package slow works out what slows the lanes and trains down, by time lost, from hopper's events.
// It only calculates and prints: internal/events reads the log and runs it as hopper report slow.
package slow

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// Event is one event of the log. Missing fields are empty.
type Event struct {
	Time                                 time.Time
	Kind, Repo, Ref, Train, Text, Reason string
	// Conflict is whether a bumped car really conflicted, or nil when the event doesn't say.
	Conflict *bool
}

// Version is that of the JSON. It goes up when a field is renamed, removed or means something else,
// and stays when one is added.
const Version = 1

// Period is the time to report on. Now is when the log was read: what happened between To and Now
// still says how the waits of the period ended.
type Period struct {
	From, To, Now time.Time
	// Before is where the period to compare with starts. From Before to From is as long as the period is
	// when it is over.
	Before time.Time
	// Trend is how many periods of that length to add up in short, up to this one.
	Trend int
}

// Report is what hopper report slow says. Hours have one decimal, and times are in UTC.
type Report struct {
	Version         int       `json:"version"`
	From            time.Time `json:"from"`
	To              time.Time `json:"to"` // not included
	Repo            *string   `json:"repo"`
	Causes          []Cause   `json:"causes"`
	Biggest         []string  `json:"biggest"`
	Previous        Previous  `json:"previous"`
	Weeks           []Week    `json:"weeks"`
	Totals                    // of the trains and the collisions
	ReasonsFromText int       `json:"reasons_from_text"`
	Skipped         int       `json:"skipped"`
	Events          int       `json:"events"`
	Repos           []string  `json:"repos"`   // all that the log names, whatever the report is for
	Periods         []Short   `json:"periods"` // up to this one, the oldest first; empty unless asked for
	Issues          *Issues   `json:"issues"`  // null unless asked for; Make never fills it
}

// Short is one period of a trend.
type Short struct {
	From       time.Time          `json:"from"`
	To         time.Time          `json:"to"`
	Partial    bool               `json:"partial"` // it isn't over yet
	Covered    bool               `json:"covered"` // false when the log began later than this period
	Events     int                `json:"events"`
	ItemHours  map[string]float64 `json:"item_hours"`
	Collisions Collisions         `json:"collisions"`
}

// Issues are the open issues that were made from a report before. Error says why GitHub didn't tell.
type Issues struct {
	Error *string `json:"error"`
	Open  []Issue `json:"open"`
}

// Issue is an open issue about a cause.
type Issue struct {
	Cause  string `json:"cause"`
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// Totals are the counts that both periods have.
type Totals struct {
	Trains     Trains     `json:"trains"`
	Collisions Collisions `json:"collisions"`
}

// Previous is the period before, for comparison.
type Previous struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// Covered is false when the log began later than this period, so it shows too little.
	Covered bool            `json:"covered"`
	Causes  []PreviousCause `json:"causes"`
	Totals
}

// PreviousCause is a Cause of the period before, in short.
type PreviousCause struct {
	Cause      string  `json:"cause"`
	ItemHours  float64 `json:"item_hours"`
	ClockHours float64 `json:"clock_hours"`
	Times      int     `json:"times"`
}

// Cause is one thing that items waited for.
type Cause struct {
	Cause string `json:"cause"`
	// ItemHours counts every waiting item; ClockHours counts time once, however many waited.
	ItemHours  float64  `json:"item_hours"`
	ClockHours float64  `json:"clock_hours"`
	Times      int      `json:"times"`
	Open       int      `json:"open"` // items whose wait has no end in the log; its hours aren't counted
	Reasons    []Reason `json:"reasons"`
	Items      []Item   `json:"items"` // all of them, the most hours first
	// Repos and Trains are where those hours were, the most first.
	Repos  []RepoHours `json:"repos"`
	Trains []Train     `json:"trains"`
}

// RepoHours is a repo's part of a cause.
type RepoHours struct {
	Repo      string  `json:"repo"`
	ItemHours float64 `json:"item_hours"`
}

// Train is one that items were on while they waited, or that sent them back or stopped departures.
type Train struct {
	Repo      string  `json:"repo"`
	Train     string  `json:"train"`
	PR        string  `json:"pr"` // its release PR, like o/app#12, or empty
	ItemHours float64 `json:"item_hours"`
}

// Reason is a part of a cause.
type Reason struct {
	Reason    string  `json:"reason"`
	ItemHours float64 `json:"item_hours"`
	Times     int     `json:"times"`
	FromText  int     `json:"from_text"`
}

// Count is how often a reason was given.
type Count struct {
	Reason   string `json:"reason"`
	Times    int    `json:"times"`
	FromText int    `json:"from_text"`
}

// Item is an issue, a PR or a session, with the hours it waited.
type Item struct {
	Item      string   `json:"item"`
	ItemHours float64  `json:"item_hours"`
	Times     int      `json:"times"`
	Reasons   []string `json:"reasons"`
	Open      bool     `json:"open"` // it has a wait without an end too, which isn't in the hours
}

// Week starts on a Monday, in UTC. Partial: the report doesn't cover all of it.
type Week struct {
	Week       string             `json:"week"`
	Partial    bool               `json:"partial"`
	ItemHours  map[string]float64 `json:"item_hours"`
	Collisions Collisions         `json:"collisions"`
}

// Trains counts what became of the trains.
type Trains struct {
	Assembled     int     `json:"assembled"`
	Shipped       int     `json:"shipped"`
	Reverted      int     `json:"reverted"`
	RevertFailed  int     `json:"revert_failed"`
	Abandoned     int     `json:"abandoned"`
	NoTrain       int     `json:"no_train"`     // assemblies that made none
	CarsHeldUp    int     `json:"cars_held_up"` // aboard an abandoned train, and not bumped from it
	AbandonedWhy  []Count `json:"abandoned_reasons"`
	NoTrainReason []Count `json:"no_train_reasons"`
}

// Collisions counts the cars sent back for a conflict with the default branch.
type Collisions struct {
	Bumps    int      `json:"bumps"`
	InReview int      `json:"in_review"`
	Rate     *float64 `json:"rate"` // bumps per time an item went In review
}

var causes = []cause{forTrain, forStart, forReview, forCI, forDeploy, forRework, forOwner, forLimit}

// IsCause says whether a report has a cause of that name.
func IsCause(name string) bool { return slices.Contains(causes, cause(name)) }

// maker collects a report while the events pass.
type maker struct {
	Report
	from, to  time.Time
	now       time.Time
	first     time.Time // the start of the first week
	abandoned map[string]*Reason
	noTrain   map[string]*Reason
}

// Make reports on a period. repo is empty for all repos. skipped is how many lines of the log the
// caller had to leave out, the damaged ones included. Events from before the period still count for what began then.
func Make(events []Event, repo string, p Period, skipped int) Report {
	repo = strings.ToLower(repo)
	var chosen []Event
	repos := map[string]bool{}
	for _, ev := range events {
		ev.Repo = strings.ToLower(ev.Repo)
		if ev.Repo != "" {
			repos[ev.Repo] = true
		}
		forAll := ev.Repo == "" && (ev.Kind == "stopped" || ev.Kind == "started")
		if repo != "" && ev.Repo != repo && !forAll {
			continue
		}
		if ev.Time.After(p.Now) {
			skipped++ // from a clock that is ahead
			continue
		}
		chosen = append(chosen, ev)
	}
	slices.SortStableFunc(chosen, func(a, b Event) int { return a.Time.Compare(b.Time) })

	r := makeOne(chosen, p.From, p.To, p.Now)
	r.Version, r.Skipped = Version, skipped
	if repo != "" {
		r.Repo = &repo
	}
	before := makeOne(chosen, p.Before, p.Before.Add(p.To.Sub(p.From)), p.Now)
	r.Previous = Previous{
		From: before.From, To: before.To, Totals: before.Totals,
		Covered: len(chosen) > 0 && !chosen[0].Time.After(p.Before),
	}
	for _, c := range before.Causes {
		r.Previous.Causes = append(r.Previous.Causes, PreviousCause{c.Cause, c.ItemHours, c.ClockHours, c.Times})
	}
	r.Repos = append([]string{}, slices.Sorted(maps.Keys(repos))...)
	r.Periods = trend(chosen, p)
	return r
}

// trend adds up the periods before this one, and this one, in short.
func trend(events []Event, p Period) []Short {
	list := []Short{}
	length := p.From.Sub(p.Before)
	for back := p.Trend - 1; back >= 0; back-- {
		from := p.From.Add(-time.Duration(back) * length)
		end := from.Add(length)
		r := makeOne(events, from, earlier(end, p.Now), p.Now)
		one := Short{
			From: r.From, To: r.To, Events: r.Events, Collisions: r.Collisions,
			Partial: end.After(p.Now), Covered: len(events) > 0 && !events[0].Time.After(from),
			ItemHours: map[string]float64{},
		}
		for _, c := range r.Causes {
			one.ItemHours[c.Cause] = c.ItemHours
		}
		list = append(list, one)
	}
	return list
}

// Waited says whether anything waited in the period.
func (r Report) Waited() bool {
	return slices.ContainsFunc(r.Causes, func(c Cause) bool { return c.ItemHours > 0 })
}

// makeOne reports on one period, without the one before.
func makeOne(events []Event, from, to, now time.Time) Report {
	m := &maker{from: from, to: to, now: now, abandoned: map[string]*Reason{}, noTrain: map[string]*Reason{}}
	m.From, m.To, m.Weeks = from.UTC(), to.UTC(), []Week{}
	if len(events) > 0 {
		m.makeWeeks(later(from, events[0].Time)) // not those before the log began
	}
	t := newTimeline(events)
	for _, ev := range events {
		m.take(t, ev)
	}
	t.finish(now)
	m.Trains.AbandonedWhy, m.Trains.NoTrainReason = counts(m.abandoned), counts(m.noTrain)
	m.Collisions.setRate()
	for i := range m.Weeks {
		m.Weeks[i].Collisions.setRate()
	}
	m.addCauses(t)
	return m.Report
}

// covers says whether an event belongs to the period. One that is up to now has the events of now too.
func (m *maker) covers(at time.Time) bool {
	return !at.Before(m.from) && (at.Before(m.to) || m.to.Equal(m.now))
}

// take puts one event in the timeline and the counts.
func (m *maker) take(t *timeline, ev Event) {
	counts := m.covers(ev.Time)
	if counts {
		m.Events++
	}
	count := func(n *int) {
		if counts {
			*n++
		}
	}
	because := func(why reason) {
		if counts && why.fromText {
			m.ReasonsFromText++
		}
	}
	switch ev.Kind {
	case "assembled":
		t.assembled(ev)
		count(&m.Trains.Assembled)
	case "stop":
		t.atStop(ev)
	case "shipped":
		t.shipped(ev)
		count(&m.Trains.Shipped)
	case "reverted":
		t.failed(ev)
		count(&m.Trains.Reverted)
	case "revert-failed":
		t.failed(ev)
		count(&m.Trains.RevertFailed)
	case "abandoned":
		why, aboard := t.abandoned(ev)
		because(why)
		if !counts {
			return
		}
		if strings.HasPrefix(ev.Text, "no train: ") {
			m.Trains.NoTrain++
			tally(m.noTrain, why, 0, 1)
		} else {
			m.Trains.Abandoned++
			m.Trains.CarsHeldUp += aboard
			tally(m.abandoned, why, 0, 1)
		}
	case "stopped":
		t.stopped(ev)
		because(stopReason(ev))
	case "started":
		t.started(ev)
	case "paused":
		t.paused(ev)
	case "resumed":
		t.resumed(ev)
	default:
		if ev.Ref != "" {
			m.takeItem(t, ev, count, because)
		}
	}
}

// takeItem is take for the events of one item.
func (m *maker) takeItem(t *timeline, ev Event, count func(*int), because func(reason)) {
	week := m.week(ev.Time)
	switch ev.Kind {
	case "in-review":
		t.inReview(ev)
		count(&m.Collisions.InReview)
		count(&week.Collisions.InReview)
	case "bumped":
		why := t.bumped(ev)
		because(why)
		if collided(ev, why) {
			count(&m.Collisions.Bumps)
			count(&week.Collisions.Bumps)
		}
	case "parked":
		why := parkReason(ev)
		because(why)
		t.parked(ev, why)
	case "claimed":
		t.claimed(ev)
	case "queued":
		// Other changes to the queue or the order say nothing about an answer.
		if it := t.item(ev.Ref); queuedAt.MatchString(ev.Text) && (it.now.cause == forOwner || it.now.cause == forLimit) {
			t.answered(it, ev)
		}
	}
}

func (c *Collisions) setRate() {
	if c.InReview > 0 {
		rate := math.Round(100*float64(c.Bumps)/float64(c.InReview)) / 100
		c.Rate = &rate
	}
}

const weekLong = 7 * 24 * time.Hour

func monday(at time.Time) time.Time {
	at = at.UTC()
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
}

func (m *maker) makeWeeks(first time.Time) {
	m.first = monday(first)
	for start := m.first; start.Before(m.to); start = start.Add(weekLong) {
		m.Weeks = append(m.Weeks, Week{
			Week:      start.Format(time.DateOnly),
			Partial:   start.Before(first) || start.Add(weekLong).After(m.to),
			ItemHours: map[string]float64{},
		})
	}
}

// week returns the week of a time; one outside the report gets a week that isn't shown.
func (m *maker) week(at time.Time) *Week {
	i := int(monday(at).Sub(m.first) / weekLong)
	if !m.covers(at) || i >= len(m.Weeks) {
		return &Week{}
	}
	return &m.Weeks[i]
}

// cut limits a span to a stretch of time. ok is false when it has no part in that.
func (s span) cut(from, to time.Time) (_ span, ok bool) {
	if s.from.Equal(s.to) {
		return s, !s.from.Before(from) && s.from.Before(to)
	}
	s.from, s.to = later(s.from, from), earlier(s.to, to)
	return s, s.from.Before(s.to)
}

// tally adds to a reason's hours and times.
func tally(all map[string]*Reason, why reason, spent time.Duration, times int) {
	r := all[why.name]
	if r == nil {
		r = &Reason{Reason: why.name}
		all[why.name] = r
	}
	r.ItemHours += spent.Hours()
	r.Times += times
	if why.fromText {
		r.FromText += times
	}
}

// reasons lists them, the most hours first.
func reasons(all map[string]*Reason) []Reason {
	list := []Reason{}
	for _, r := range all {
		r.ItemHours = tenth(r.ItemHours)
		list = append(list, *r)
	}
	slices.SortFunc(list, func(a, b Reason) int {
		return cmp.Or(cmp.Compare(b.ItemHours, a.ItemHours), cmp.Compare(b.Times, a.Times), cmp.Compare(a.Reason, b.Reason))
	})
	return list
}

// counts is reasons for what took no time of its own.
func counts(all map[string]*Reason) []Count {
	list := []Count{}
	for _, r := range reasons(all) {
		list = append(list, Count{r.Reason, r.Times, r.FromText})
	}
	return list
}

func tenth(hours float64) float64 { return math.Round(hours*10) / 10 }

func (m *maker) addCauses(t *timeline) {
	totals := map[cause]time.Duration{}
	for _, c := range causes {
		one, total := m.oneCause(t, c)
		m.Causes = append(m.Causes, one)
		totals[c] = total
	}
	ranked := slices.Clone(causes)
	slices.SortStableFunc(ranked, func(a, b cause) int { return cmp.Compare(totals[b], totals[a]) })
	m.Biggest = []string{}
	for _, c := range ranked[:3] {
		if totals[c] > 0 {
			m.Biggest = append(m.Biggest, string(c))
		}
	}
}

// oneCause adds up the spans of a cause, and puts its hours in the weeks.
func (m *maker) oneCause(t *timeline, c cause) (Cause, time.Duration) {
	var total time.Duration
	var clock []span
	why, waited, seen := map[string]*Reason{}, waits{}, map[int]bool{}
	where := map[string]float64{}
	trains := map[string]*Train{}
	on := func(name string, spent time.Duration) {
		tr := t.trains[name]
		if tr == nil {
			return
		}
		if trains[name] == nil {
			trains[name] = &Train{Repo: tr.repo, Train: tr.id, PR: tr.pr}
		}
		trains[name].ItemHours += spent.Hours()
	}
	out := Cause{Cause: string(c)}
	for _, s := range t.spans {
		s, ok := s.cut(m.from, m.to)
		if !ok || s.cause != c {
			continue
		}
		spent := s.to.Sub(s.from)
		total += spent
		// A wait that goes on after a stop is the same one, but each stop is another.
		again := seen[s.wait] && c != forStart
		seen[s.wait] = true
		waited.add(s, spent, again)
		on(s.train, spent)
		if s.repo != "" {
			where[s.repo] += spent.Hours()
		}
		if c != forStart { // a stop is counted once, not per item
			clock = append(clock, s)
			if !again {
				out.Times++
			}
			if s.why.name != "" {
				tally(why, s.why, spent, 1)
			}
		} else {
			tally(why, s.why, spent, 0)
		}
		m.addToWeeks(s)
	}
	if c == forStart {
		for _, s := range t.halts {
			if s, ok := s.cut(m.from, m.to); ok {
				clock = append(clock, s)
				out.Times++
				tally(why, s.why, 0, 1)
				on(s.train, 0)
			}
		}
	}
	for _, s := range t.unended {
		if s.from.Before(m.to) && t.causeAt(s, m.to) == c {
			waited.of(s.item).Open = true
		}
	}
	for i := range m.Weeks {
		m.Weeks[i].ItemHours[string(c)] = tenth(m.Weeks[i].ItemHours[string(c)])
	}
	out.ItemHours, out.ClockHours = tenth(total.Hours()), tenth(together(clock).Hours())
	out.Reasons, out.Items = reasons(why), waited.list()
	out.Repos, out.Trains = repoHours(where), trainHours(trains)
	for _, it := range out.Items {
		if it.Open {
			out.Open++
		}
	}
	return out, total
}

// repoHours has the most hours first.
func repoHours(all map[string]float64) []RepoHours {
	list := []RepoHours{}
	for repo, hours := range all {
		list = append(list, RepoHours{repo, tenth(hours)})
	}
	slices.SortFunc(list, func(a, b RepoHours) int {
		return cmp.Or(cmp.Compare(b.ItemHours, a.ItemHours), cmp.Compare(a.Repo, b.Repo))
	})
	return list
}

// trainHours has the most hours first.
func trainHours(all map[string]*Train) []Train {
	list := []Train{}
	for _, tr := range all {
		tr.ItemHours = tenth(tr.ItemHours)
		list = append(list, *tr)
	}
	slices.SortFunc(list, func(a, b Train) int {
		return cmp.Or(cmp.Compare(b.ItemHours, a.ItemHours), cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Train, b.Train))
	})
	return list
}

func (m *maker) addToWeeks(s span) {
	start := m.first
	for i := range m.Weeks {
		if part, ok := s.cut(start, start.Add(weekLong)); ok {
			m.Weeks[i].ItemHours[string(s.cause)] += part.to.Sub(part.from).Hours()
		}
		start = start.Add(weekLong)
	}
}

// waits has an Item for each name.
type waits map[string]*Item

func (w waits) of(name string) *Item {
	name = show(name, 100)
	if w[name] == nil {
		w[name] = &Item{Item: name, Reasons: []string{}}
	}
	return w[name]
}

func (w waits) add(s span, spent time.Duration, again bool) {
	it := w.of(s.item)
	it.ItemHours += spent.Hours()
	if !again {
		it.Times++
	}
	if s.why.name != "" && !slices.Contains(it.Reasons, s.why.name) {
		it.Reasons = append(it.Reasons, s.why.name)
	}
}

// list has the most hours first.
func (w waits) list() []Item {
	list := []Item{}
	for _, it := range w {
		it.ItemHours = tenth(it.ItemHours)
		list = append(list, *it)
	}
	slices.SortFunc(list, func(a, b Item) int {
		return cmp.Or(cmp.Compare(b.ItemHours, a.ItemHours), cmp.Compare(a.Item, b.Item))
	})
	return list
}

func sortSpans(spans []span) {
	slices.SortFunc(spans, func(a, b span) int {
		return cmp.Or(a.from.Compare(b.from), a.to.Compare(b.to), cmp.Compare(a.repo, b.repo))
	})
}

// together is how long at least one of the spans went on.
func together(spans []span) (sum time.Duration) {
	sortSpans(spans)
	var until time.Time
	for _, s := range spans {
		if from := later(s.from, until); from.Before(s.to) {
			sum += s.to.Sub(from)
			until = s.to
		}
	}
	return sum
}
