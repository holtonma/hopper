package slow

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Monday 2026-12-07, 00:00 UTC. Events are dated in hours from here.
var start = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

func at(hours float64) time.Time { return start.Add(time.Duration(hours * float64(time.Hour))) }

func ev(hours float64, kind, ref, train, text string) Event {
	return Event{Time: at(hours), Kind: kind, Repo: "o/app", Ref: ref, Train: train, Text: text}
}

func because(reason string, e Event) Event {
	e.Reason = reason
	return e
}

func inRepo(repo string, e Event) Event {
	e.Repo = repo
	return e
}

func reviewed(hours float64, n string) Event {
	return ev(hours, "in-review", "o/app#"+n, "", "o/app#"+n+" is In review: https://github.com/o/app/pull/"+n+"0")
}

func claimed(hours float64, n string) Event {
	return ev(hours, "claimed", "o/app#"+n, "", "o/app#"+n+" claimed by lane-1")
}

func parked(hours float64, n string) Event {
	return ev(hours, "parked", "o/app#"+n, "", "Lane park: which one?")
}

func built(hours float64, id, prs string) Event {
	return ev(hours, "assembled", "o/app#900", id, "train "+id+": "+prs)
}

func stopAt(hours float64, id, where string) Event {
	return ev(hours, "stop", "o/app#900", id, "train "+id+" at "+where)
}

func bumped(hours float64, n, id, text string) Event {
	return ev(hours, "bumped", "o/app#"+n, id, "o/app#"+n+"0 bumped from train "+id+": "+text)
}

func abandoned(hours float64, id, text string) Event {
	return ev(hours, "abandoned", "o/app#900", id, "train "+id+" abandoned: "+text)
}

func halted(hours float64) Event {
	return ev(hours, "stopped", "", "", "departures stopped for o/app: lunch")
}

func resumedTrains(hours float64) Event {
	return ev(hours, "started", "", "", "departures may resume for o/app")
}

func find(t *testing.T, r Report, c cause) Cause {
	t.Helper()
	for _, one := range r.Causes {
		if one.Cause == string(c) {
			return one
		}
	}
	t.Fatalf("the report has no cause %s", c)
	return Cause{}
}

func make100(events ...Event) Report { return Make(events, "", period(0, 100), 0) }

func period(from, to float64) Period {
	return Period{From: at(from), To: at(to), Now: at(to), Before: at(2*from - to)}
}

// Each case names the item-hours it expects; every other cause must have none.
func TestItemHours(t *testing.T) {
	const byConductor = "abandoned by the conductor"
	cases := map[string]struct {
		events []Event
		want   map[cause]float64
		open   map[cause]int
	}{
		"a train from review to shipped": {
			events: []Event{
				claimed(0, "1"), reviewed(1, "1"), built(3, "T1", "o/app#10"), stopAt(4, "T1", "gate"), stopAt(4, "T1", "review"),
				stopAt(5, "T1", "ci"), stopAt(8, "T1", "merge"), stopAt(9, "T1", "deploy"), ev(12, "shipped", "", "T1", "train T1 shipped abc: o/app#10"),
			},
			want: map[cause]float64{forTrain: 2, forReview: 2, forCI: 3, forDeploy: 4},
		},
		"refs in another case, and a PR that is the item": {
			events: []Event{
				ev(0, "in-review", "O/App#1", "", "O/App#1 is In review: https://github.com/O/App/pull/10"),
				ev(0, "in-review", "o/app#7", "", "o/app#7 is In review"),
				built(2, "T1", "o/app#10, o/app#7"), ev(3, "shipped", "", "T1", "train T1 shipped abc: o/app#10, o/app#7"),
			},
			want: map[cause]float64{forTrain: 4, forReview: 2},
		},
		"the PR as owner/repo#N": {
			events: []Event{ev(0, "in-review", "o/app#1", "", "o/app#1 is In review: o/app#10"), built(2, "T1", "o/app#10"), abandoned(3, "T1", "x")},
			want:   map[cause]float64{forTrain: 2, forReview: 1},
			open:   map[cause]int{forTrain: 1},
		},
		"a PR that only a later bump names": {
			events: []Event{
				ev(0, "in-review", "o/app#1", "", "o/app#1 is In review"), built(2, "T1", "o/app#10"),
				bumped(3, "1", "T1", "a finding"), reviewed(5, "1"),
			},
			want: map[cause]float64{forTrain: 2, forReview: 1, forRework: 2},
			open: map[cause]int{forTrain: 1},
		},
		"a bump takes one car, and the other waits again": {
			events: []Event{
				reviewed(0, "1"), reviewed(0, "2"), built(1, "T1", "o/app#10, o/app#20"), bumped(2, "1", "T1", "a finding"),
				abandoned(3, "T1", byConductor), reviewed(6, "1"), built(7, "T2", "o/app#10, o/app#20"),
			},
			want: map[cause]float64{forTrain: 2 + 4 + 1, forReview: 1 + 2, forRework: 4},
			open: map[cause]int{forReview: 2},
		},
		"In review twice is one wait": {
			events: []Event{reviewed(0, "1"), reviewed(5, "1"), built(6, "T1", "o/app#10")},
			want:   map[cause]float64{forTrain: 6},
			open:   map[cause]int{forReview: 1},
		},
		"a claim ends the wait for a train": {
			events: []Event{reviewed(0, "1"), claimed(4, "1")},
			want:   map[cause]float64{forTrain: 4},
		},
		"a park pauses the rework": {
			events: []Event{bumped(0, "1", "conflict-1", "x"), claimed(1, "1"), parked(2, "1"), claimed(10, "1"), reviewed(13, "1")},
			want:   map[cause]float64{forRework: 2 + 3, forOwner: 8},
			open:   map[cause]int{forTrain: 1},
		},
		"only going back in the queue answers a park": {
			events: []Event{
				parked(0, "1"), ev(1, "queued", "o/app#1", "", "o/app#1: priority P1"), ev(2, "queued", "o/app#1", "", "o/app#1 moved to the top"),
				ev(3, "queued", "o/app#1", "", "o/app#1 taken off the queue"), ev(9, "queued", "o/app#1", "", "o/app#1 queued (at 1)"),
				ev(10, "queued", "o/app#1", "", "o/app#1 queued (at 2)"),
			},
			want: map[cause]float64{forOwner: 9},
		},
		"a park for a usage limit": {
			events: []Event{because("limit", parked(0, "1")), claimed(5, "1")},
			want:   map[cause]float64{forLimit: 5},
		},
		"stopped while waiting, in review and in CI": {
			events: []Event{
				reviewed(0, "1"), halted(1), resumedTrains(3), built(4, "T1", "o/app#10"), halted(5), resumedTrains(8),
				stopAt(9, "T1", "ci"), halted(10), resumedTrains(14), stopAt(15, "T1", "merge"), halted(16), resumedTrains(17),
				ev(18, "shipped", "", "T1", "train T1 shipped abc: o/app#10"),
			},
			want: map[cause]float64{forTrain: 2, forStart: 2 + 3 + 4, forReview: 2, forCI: 2, forDeploy: 3},
		},
		"a stop for all repos, over one for this repo": {
			events: []Event{
				reviewed(0, "1"), inRepo("", halted(1)), halted(2), resumedTrains(5), inRepo("", resumedTrains(6)),
				inRepo("o/web", halted(7)), built(10, "T1", "o/app#10"),
			},
			want: map[cause]float64{forTrain: 5, forStart: 5},
			open: map[cause]int{forReview: 1},
		},
		"a stop in force": {
			events: []Event{reviewed(0, "1"), halted(1)},
			open:   map[cause]int{forStart: 1},
		},
		"GitHub refuses the merge, and the train is abandoned": {
			events: []Event{
				reviewed(0, "1"), built(1, "T1", "o/app#10"), stopAt(2, "T1", "ci"), stopAt(4, "T1", "merge"),
				abandoned(9, "T1", "the default branch moved since assembly"), claimed(10, "1"),
			},
			want: map[cause]float64{forTrain: 2, forReview: 1, forCI: 7},
		},
		"revert-failed, then reverted, and again after the item moved on": {
			events: []Event{
				reviewed(0, "1"), built(1, "T1", "o/app#10"), stopAt(2, "T1", "merge"), ev(5, "revert-failed", "", "T1", "x"),
				ev(6, "reverted", "", "T1", "x"), reviewed(9, "1"), ev(10, "reverted", "", "T1", "x"), built(12, "T2", "o/app#10"),
			},
			want: map[cause]float64{forTrain: 1 + 3, forReview: 1, forDeploy: 3, forRework: 4},
			open: map[cause]int{forReview: 1},
		},
		"reverted, then deployed again": {
			events: []Event{
				reviewed(0, "1"), built(1, "T1", "o/app#10"), stopAt(2, "T1", "deploy"), ev(5, "reverted", "", "T1", "x"),
				stopAt(6, "T1", "deploy"), ev(8, "shipped", "", "T1", "train T1 shipped abc: o/app#10"),
			},
			want: map[cause]float64{forTrain: 1, forReview: 1, forDeploy: 3, forRework: 3},
		},
		"a car reverted by hand": {
			events: []Event{
				built(0, "T1", "o/app#10, o/app#20"), stopAt(0, "T1", "merge"),
				ev(2, "shipped", "", "T1", "train T1 shipped abc: o/app#10. Reverted by hand, so not shipped: o/app#20"),
				ev(7, "in-review", "o/app#20", "", "o/app#20 is In review: https://github.com/o/app/pull/21"),
			},
			want: map[cause]float64{forDeploy: 4, forRework: 5},
			open: map[cause]int{forTrain: 1},
		},
		"a session continued by hand, then paused again": {
			events: []Event{
				ev(0, "paused", "", "", "lane b1 hit a usage limit; it resumes after 15:00"), ev(70, "paused", "", "", "lane b1 hit a usage limit; it resumes after 15:00"),
				ev(71, "paused", "", "", "lane b2 hit a usage limit; it resumes after 15:00"), ev(72, "resumed", "", "", "lane b1 is working again after its usage limit"),
				ev(73, "resumed", "", "", "lane b9 is working again after its usage limit"),
			},
			want: map[cause]float64{forLimit: 2},
			open: map[cause]int{forLimit: 2},
		},
		"events that fit nothing": {
			events: []Event{
				built(0, "", "o/app#10"), ev(0, "assembled", "", "T1", "odd"), stopAt(1, "T9", "ci"), ev(1, "stop", "", "T9", "odd"),
				ev(2, "shipped", "", "T9", "x"), ev(2, "reverted", "", "T9", "x"), resumedTrains(3), ev(3, "parked", "", "", "no ref"), ev(4, "ready", "", "", "2 cars ready"),
			},
		},
		"out of order": {
			events: []Event{built(3, "T1", "o/app#10"), reviewed(1, "1")},
			want:   map[cause]float64{forTrain: 2},
			open:   map[cause]int{forReview: 1},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := make100(c.events...)
			got, open := map[cause]float64{}, map[cause]int{}
			for _, one := range r.Causes {
				if one.ItemHours != 0 {
					got[cause(one.Cause)] = one.ItemHours
				}
				if one.Open != 0 {
					open[cause(one.Cause)] = one.Open
				}
			}
			if !maps.Equal(got, c.want) {
				t.Errorf("item-hours %v, want %v", got, c.want)
			}
			if !maps.Equal(open, c.open) {
				t.Errorf("still open %v, want %v", open, c.open)
			}
		})
	}
}

func TestBumpReasons(t *testing.T) {
	yes, no := true, false
	inTrain := func(e Event) []Event { return []Event{built(0, "T1", "o/app#10"), e} }
	afterCI := func(e Event) []Event { return []Event{built(0, "T1", "o/app#10"), stopAt(1, "T1", "ci"), e} }
	alone := func(e Event) []Event { return []Event{e} }
	with := func(conflict *bool, e Event) Event {
		e.Conflict = conflict
		return e
	}
	cases := map[string]struct {
		events    []Event
		want      string
		text      bool
		collision int
	}{
		"a conflict, sent back by the gate": {alone(bumped(2, "1", "conflict-20261207", "x")), "conflict", true, 1},
		"a conflict while assembling":       {alone(bumped(2, "1", "T1", "o/app#10 conflicts with the default branch in a.sh.")), "conflict", true, 1},
		"failed checks":                     {alone(bumped(2, "1", "ci-20261207", "its required checks failed (a)")), "ci", true, 0},
		"failed checks and a conflict":      {alone(bumped(2, "1", "ci-20261207", "its required checks failed (a), and it conflicts with the default branch.")), "ci", true, 1},
		"the train's CI":                    {afterCI(bumped(2, "1", "T1", "o/app#10 was in 2 trains whose CI failed (last: x).")), "train-ci", true, 0},
		"the train's tests":                 {alone(bumped(2, "1", "T1", "The train's tests failed with o/app#10 added")), "train-tests", true, 0},
		"a finding in free words":           {inTrain(bumped(2, "1", "T1", "lib/a.sh loses the lock")), "review", true, 0},
		"the conductor's usual words":       {afterCI(bumped(2, "1", "T1", "Train plan review HOLD, 1 finding")), "review", true, 0},
		"free words after CI":               {afterCI(bumped(2, "1", "T1", "lib/a.sh loses the lock")), notRecorded, false, 0},
		"a field wins over the text":        {inTrain(because("new\x1b-kind", bumped(2, "1", "T1", "x"))), "new-kind", false, 0},
		"a long field is cut":               {inTrain(because(strings.Repeat("é", 50), bumped(2, "1", "T1", "x"))), strings.Repeat("é", 40), false, 0},
		"a conflict by its field":           {alone(because("ci", with(&yes, bumped(2, "1", "T1", "x")))), "ci", false, 1},
		"a review's words on a conflict":    {inTrain(because("review", bumped(2, "1", "T1", "lib/a.sh loses the lock, and it conflicts with the default branch"))), "review", false, 0},
		"old words on a conflict":           {afterCI(bumped(2, "1", "T1", "lib/a.sh loses the lock, and it conflicts with the default branch")), notRecorded, false, 1},
		"only main had moved":               {alone(because("conflict", with(&no, bumped(2, "1", "T1", "x")))), "conflict", false, 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := make100(append(c.events, reviewed(5, "1"))...)
			got := find(t, r, forRework).Reasons
			fromText := 0
			if c.text {
				fromText = 1
			}
			if want := []Reason{{c.want, 3, 1, fromText}}; !slices.Equal(got, want) {
				t.Errorf("reasons %v, want %v", got, want)
			}
			if r.Collisions.Bumps != c.collision {
				t.Errorf("%d collisions, want %d", r.Collisions.Bumps, c.collision)
			}
			if r.ReasonsFromText != fromText {
				t.Errorf("%d reasons from text, want %d", r.ReasonsFromText, fromText)
			}
		})
	}
}

func TestAbandonReasons(t *testing.T) {
	cases := []struct{ text, want string }{
		{"the default branch moved since assembly", "base-moved"},
		{"a car changed: o/app#10 moved to abc", "car-changed"},
		{"CI test failure", "ci"},
		{"the PR's head moved", "ci"},
		{"a required check was skipped", "ci"},
		{"abandoned by the conductor", "conductor"}, // not ci, though the train was there
	}
	for _, c := range cases {
		r := make100(built(0, "T1", "o/app#10"), stopAt(1, "T1", "ci"), abandoned(2, "T1", c.text))
		if want := []Count{{c.want, 1, 1}}; !slices.Equal(r.Trains.AbandonedWhy, want) || r.Trains.CarsHeldUp != 1 {
			t.Errorf("%s: %+v, want %v and a car held up", c.text, r.Trains, want)
		}
	}
	none := []struct{ text, want string }{
		{"every car was bumped", "no-cars"},
		{"no car is left; merged into main by hand meanwhile: o/app#10", "no-cars"},
		{"main kept moving while the train was tested; run hopper train assemble o/app again", "base-moved"},
		{".hopper/conductor.json changed on main meanwhile; run hopper train assemble o/app again", "settings-changed"},
		{"the tests fail on main at abc without any car, so no car was bumped for it", "base-broken"},
		{"something new", notRecorded},
	}
	for _, c := range none {
		r := make100(ev(2, "abandoned", "", "T1", "no train: "+c.text))
		if r.Trains.Abandoned != 0 || r.Trains.NoTrain != 1 || r.Trains.NoTrainReason[0].Reason != c.want {
			t.Errorf("%s: %+v, want %s", c.text, r.Trains, c.want)
		}
	}
	r := make100(built(0, "T1", "o/app#10, o/app#20"), bumped(1, "1", "T1", "a finding"), abandoned(2, "T1", "abandoned by the conductor"),
		because("odd", abandoned(3, "T2", "x")))
	if r.Trains.Abandoned != 2 || r.Trains.AbandonedWhy[0].Reason != "odd" || r.Trains.AbandonedWhy[1].Reason != "review" || r.Trains.CarsHeldUp != 1 {
		t.Errorf("after a review: %+v", r.Trains)
	}
}

func TestParkAndStopReasons(t *testing.T) {
	r := make100(
		parked(0, "1"), claimed(1, "1"), ev(0, "parked", "o/app#2", "", "Train exclusion: x"), claimed(4, "2"), because("question", parked(0, "3")), claimed(2, "3"),
		halted(10), resumedTrains(11),
		ev(20, "stopped", "", "T1", "departures stopped: train T1 failed: deploy failed: x"), halted(21), resumedTrains(22),
		ev(30, "stopped", "", "T1", "departures stopped: train T1 failed: the page is wrong"), resumedTrains(33),
		ev(40, "stopped", "", "T1", "train T1 is merged, not reverted: its checks on main prove nothing."), resumedTrains(44),
		because("owner-revert", halted(50)), resumedTrains(55),
	)
	if got, want := find(t, r, forOwner).Reasons, []Reason{{"exclusion", 4, 1, 1}, {"question", 2, 1, 0}, {notRecorded, 1, 1, 0}}; !slices.Equal(got, want) {
		t.Errorf("parks: %v, want %v", got, want)
	}
	stops := find(t, r, forStart)
	want := []Reason{{"checks-unproven", 0, 1, 1}, {"deploy", 0, 1, 1}, {"manual", 0, 1, 1}, {"owner-revert", 0, 1, 0}, {"train-failed", 0, 1, 1}}
	if !slices.Equal(stops.Reasons, want) || stops.ClockHours != 1+2+3+4+5 || stops.Times != 5 || stops.ItemHours != 0 {
		t.Errorf("stops: %+v, want %v", stops, want)
	}
}

func TestClockHoursCountOnce(t *testing.T) {
	r := make100(parked(0, "1"), parked(1, "2"), parked(8, "3"), claimed(2, "2"), claimed(4, "1"), claimed(10, "3"), halted(95))
	owner := find(t, r, forOwner)
	if owner.ItemHours != 7 || owner.ClockHours != 6 || owner.Times != 3 {
		t.Errorf("owner: %+v", owner)
	}
	why := []string{notRecorded}
	want := []Item{{"o/app#1", 4, 1, why, false}, {"o/app#3", 2, 1, why, false}, {"o/app#2", 1, 1, why, false}}
	if !reflect.DeepEqual(owner.Items, want) {
		t.Errorf("items: %v, want %v", owner.Items, want)
	}
	if stop := find(t, r, forStart); stop.ClockHours != 5 {
		t.Errorf("a stop in force counts up to now: %+v", stop)
	}
	if want := []string{"owner"}; !slices.Equal(r.Biggest, want) {
		t.Errorf("biggest %v, want %v", r.Biggest, want)
	}
}

func TestWaitSplitByAStopIsOneTime(t *testing.T) {
	r := make100(reviewed(0, "1"), halted(1), resumedTrains(2), built(5, "T1", "o/app#10"))
	if got := find(t, r, forTrain); got.Times != 1 || got.ItemHours != 4 {
		t.Errorf("train: %+v", got)
	}
}

func TestWindowAndWeeks(t *testing.T) {
	// Parked on Thursday and answered a week later; the report begins on Friday.
	r := Make([]Event{parked(72, "1"), reviewed(100, "2"), bumped(170, "2", "conflict-1", "x"), claimed(240, "1"), halted(400)}, "", period(96, 264), 3)
	if got := find(t, r, forOwner); got.ItemHours != 144 {
		t.Errorf("owner: %+v, want only the hours in the report", got)
	}
	if r.Skipped != 4 || r.Events != 3 {
		t.Errorf("skipped %d and counted %d events; an event from the future is skipped", r.Skipped, r.Events)
	}
	if len(r.Weeks) != 2 {
		t.Fatalf("weeks: %+v", r.Weeks)
	}
	a, b := r.Weeks[0], r.Weeks[1]
	if a.Week != "2026-12-07" || !a.Partial || a.ItemHours["owner"] != 72 || a.Collisions.InReview != 1 || *a.Collisions.Rate != 0 {
		t.Errorf("first week: %+v", a)
	}
	if b.Week != "2026-12-14" || !b.Partial || b.ItemHours["owner"] != 72 || b.Collisions.Bumps != 1 || b.Collisions.Rate != nil {
		t.Errorf("second week: %+v", b)
	}
	if *r.Collisions.Rate != 1 {
		t.Errorf("rate %v, want 1", *r.Collisions.Rate)
	}
	whole := Make([]Event{parked(0, "1"), claimed(1, "1")}, "", period(-500, 168), 0)
	if len(whole.Weeks) != 1 || whole.Weeks[0].Partial {
		t.Errorf("weeks before the log began aren't shown: %+v", whole.Weeks)
	}
}

func TestOneRepo(t *testing.T) {
	events := []Event{
		reviewed(0, "1"), inRepo("O/Web", ev(0, "parked", "o/web#1", "", "x")), inRepo("", halted(1)), inRepo("", resumedTrains(3)),
		inRepo("", ev(3, "queued", "", "", "queue cleared (2 items)")), built(4, "T1", "o/app#10"), inRepo("o/web", claimed(5, "9")),
	}
	r := Make(events, "O/App", period(0, 100), 0)
	if *r.Repo != "o/app" || r.Events != 4 || find(t, r, forStart).ItemHours != 2 || find(t, r, forOwner).Open != 0 {
		t.Errorf("one repo: %+v", r)
	}
}

func TestOutput(t *testing.T) {
	r := Make([]Event{
		reviewed(0, "1"), built(2, "T1", "o/app#10"), bumped(3, "1", "T1", "a finding"), abandoned(4, "T1", "abandoned by the conductor"), reviewed(9, "1"),
		ev(20, "parked", "o/app#5\x1b[31m", "", "x"), ev(21, "claimed", "o/app#5\x1b[31m", "", "x"),
		ev(30, "bumped", "o/app#6", "conflict-1", "x"), ev(31, "bumped", "o/app#6", "conflict-1", "x"), ev(32, "in-review", "o/app#6", "", "x"),
	}, "o/app", period(0, 100), 1)
	var out bytes.Buffer
	if err := r.Text(&out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"What slowed things down: o/app, 2026-12-07 00:00 to 2026-12-11 04:00 (UTC)\n",
		"  1. rework after a bump or revert: 8.0\n",
		"(2 times)", "(once)",
		"     most: o/app#1 6.0, o/app#6 2.0\n",
		"2026-12-07* ",
		"1 assembled, 0 shipped, 0 reverted, 0 revert failed, 1 abandoned (review 1)\n",
		"Conflicts with the default branch: 2 cars sent back, for 3 times an item went In review (0.67 each)\n",
		"- 4 reasons were worked out",
		"- 1 lines of the log were left out",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the text lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Error("a control character from the log was printed")
	}
	out.Reset()
	if err := r.JSON(&out); err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(out.Bytes(), &back); err != nil || back.Causes[5].ItemHours != 8 || back.Trains.Abandoned != 1 {
		t.Errorf("the JSON doesn't read back: %v\n%s", err, out.String())
	}
}

func TestEmpty(t *testing.T) {
	r := make100()
	var out bytes.Buffer
	if err := errors.Join(r.JSON(&out), r.Text(&out)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"repo":null`, `"biggest":[]`, `"weeks":[]`, `"reasons":[],"items":[]`, `"abandoned_reasons":[]`, "all repos", "nothing waited"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("an empty report lacks %s:\n%s", want, out.String())
		}
	}
}

type broken struct{}

func (broken) Write([]byte) (int, error) { return 0, errors.New("the disk is full") }

func TestPrintErrors(t *testing.T) {
	r := make100()
	if r.JSON(broken{}) == nil || r.Text(broken{}) == nil {
		t.Error("a failed write must be an error")
	}
}

// A week in the past: what happened later says how its waits ended, and counts for nothing else.
func TestPastPeriod(t *testing.T) {
	events := []Event{
		parked(10, "1"), reviewed(160, "2"), parked(167, "3"), // the first week
		claimed(170, "1"), claimed(178, "3"), bumped(190, "2", "conflict-1", "x"), halted(200), // the second
		parked(340, "4"), // the third
	}
	first := Period{From: at(0), To: at(168), Now: at(400), Before: at(-168)}
	second := Period{From: at(168), To: at(336), Now: at(400), Before: at(0)}
	a, b := Make(events, "", first, 0), Make(events, "", second, 0)
	if owner := find(t, a, forOwner); owner.ItemHours != 158+1 || owner.Open != 0 || owner.Times != 2 {
		t.Errorf("first week, owner: %+v", owner)
	}
	if a.Events != 3 || a.Collisions.Bumps != 0 || len(a.Weeks) != 1 || !a.Weeks[0].Partial || a.Skipped != 0 {
		t.Errorf("first week: %+v", a)
	}
	// Partial, since the log began in it.
	if a.Previous.Covered || len(a.Previous.Causes) != len(causes) {
		t.Errorf("before the log began: %+v", a.Previous)
	}
	owner := find(t, b, forOwner)
	if owner.ItemHours != 2+10 || owner.Open != 0 { // #4 was parked after the week
		t.Errorf("second week, owner: %+v", owner)
	}
	if stop := find(t, b, forStart); stop.ClockHours != 136 {
		t.Errorf("a stop counts up to the end of the period: %+v", stop)
	}
	if rework := find(t, b, forRework); rework.Open != 1 || !rework.Items[0].Open || rework.Items[0].ItemHours != 0 {
		t.Errorf("an item that still waits is listed: %+v", rework)
	}
	if b.Previous.Covered || !b.Previous.From.Equal(at(0)) || !b.Previous.To.Equal(at(168)) || b.Previous.Collisions.InReview != 1 {
		t.Errorf("the week before: %+v", b.Previous)
	}
	for i, c := range b.Previous.Causes {
		if was := a.Causes[i]; c != (PreviousCause{was.Cause, was.ItemHours, was.ClockHours, was.Times}) {
			t.Errorf("the week before has %+v, but its own report %+v", c, was)
		}
	}
	if !Make(append([]Event{claimed(0, "9")}, events...), "", second, 0).Previous.Covered {
		t.Error("a log from the period's start covers it")
	}
}

// A stop before the period still leaves one wait in it, and a stop after the period isn't in it at all.
func TestStopsOutsideThePeriod(t *testing.T) {
	events := []Event{reviewed(0, "1"), halted(10), resumedTrains(11), halted(50), resumedTrains(51), built(90, "T1", "o/app#10"), reviewed(20, "2"), halted(200)}
	r := Make(events, "", Period{From: at(20), To: at(168), Now: at(300), Before: at(-128)}, 0)
	train := find(t, r, forTrain)
	if train.Times != 1 || train.ItemHours != 69 || train.Open != 1 || len(train.Items) != 2 || train.Items[0].Times != 1 {
		t.Errorf("train: %+v", train)
	}
	if stop := find(t, r, forStart); stop.Open != 0 || len(stop.Items) != 1 {
		t.Errorf("a later stop: %+v", stop)
	}
	r = Make(events, "", Period{From: at(168), To: at(300), Now: at(300), Before: at(36)}, 0)
	if stop := find(t, r, forStart); stop.Open != 2 || find(t, r, forTrain).Open != 0 {
		t.Errorf("once stopped: %+v", r.Causes)
	}
}

// The JSON is read by others (the map's tab, #258). When this fails, either the change adds a field, so
// add it here, or it breaks readers, so raise Version too.
func TestJSONShape(t *testing.T) {
	r := Make([]Event{bumped(0, "1", "T1", "The train's tests failed with it"), reviewed(1, "1"), built(1.5, "T1", "o/app#10"), ev(2, "abandoned", "", "T0", "no train: every car was bumped"), abandoned(2, "T1", "CI x")},
		"o/app", Period{From: at(0), To: at(100), Now: at(100), Before: at(-100), Trend: 1}, 0)
	r.Issues = &Issues{Open: []Issue{{"train", 7, "u"}}}
	var out bytes.Buffer
	if err := r.JSON(&out); err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(out.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	paths := map[string]bool{}
	shape("", v, paths)
	trains := func(p string) []string {
		return []string{
			p + ".trains.abandoned number", p + ".trains.abandoned_reasons[].from_text number",
			p + ".trains.abandoned_reasons[].reason string", p + ".trains.abandoned_reasons[].times number", p + ".trains.assembled number",
			p + ".trains.cars_held_up number", p + ".trains.no_train number", p + ".trains.no_train_reasons[].from_text number",
			p + ".trains.no_train_reasons[].reason string", p + ".trains.no_train_reasons[].times number",
			p + ".trains.revert_failed number", p + ".trains.reverted number", p + ".trains.shipped number",
			p + ".collisions.bumps number", p + ".collisions.in_review number", p + ".collisions.rate number",
		}
	}
	want := append(trains(""),
		".version number", ".from string", ".to string", ".repo string", ".biggest[] string", ".events number", ".skipped number", ".reasons_from_text number",
		".causes[].cause string", ".causes[].item_hours number", ".causes[].clock_hours number", ".causes[].times number", ".causes[].open number",
		".causes[].reasons[].reason string", ".causes[].reasons[].item_hours number", ".causes[].reasons[].times number", ".causes[].reasons[].from_text number",
		".causes[].items[].item string", ".causes[].items[].item_hours number", ".causes[].items[].times number", ".causes[].items[].reasons[] string", ".causes[].items[].open bool",
		".causes[].repos[].repo string", ".causes[].repos[].item_hours number", ".causes[].trains[].repo string", ".causes[].trains[].train string",
		".causes[].trains[].pr string", ".causes[].trains[].item_hours number", ".repos[] string",
		".periods[].from string", ".periods[].to string", ".periods[].partial bool", ".periods[].covered bool", ".periods[].events number",
		".periods[].collisions.bumps number", ".periods[].collisions.in_review number", ".periods[].collisions.rate number",
		".issues.error null", ".issues.open[].cause string", ".issues.open[].number number", ".issues.open[].url string",
		".previous.from string", ".previous.to string", ".previous.covered bool", ".previous.causes[].cause string",
		".previous.causes[].item_hours number", ".previous.causes[].clock_hours number", ".previous.causes[].times number",
		".previous.trains.abandoned number", ".previous.trains.assembled number", ".previous.trains.cars_held_up number", ".previous.trains.no_train number",
		".previous.trains.revert_failed number", ".previous.trains.reverted number", ".previous.trains.shipped number",
		".previous.collisions.bumps number", ".previous.collisions.in_review number", ".previous.collisions.rate null",
		".weeks[].week string", ".weeks[].partial bool", ".weeks[].collisions.bumps number", ".weeks[].collisions.in_review number", ".weeks[].collisions.rate number",
	)
	for _, c := range causes {
		want = append(want, ".weeks[].item_hours."+string(c)+" number", ".periods[].item_hours."+string(c)+" number")
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(paths)); !slices.Equal(got, want) {
		t.Errorf("the JSON's shape changed:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
	if r.Version != 1 {
		t.Errorf("version %d", r.Version)
	}
}

// shape notes the path and type of every value.
func shape(path string, v any, paths map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		for k, sub := range v {
			shape(path+"."+k, sub, paths)
		}
	case []any:
		for _, sub := range v {
			shape(path+"[]", sub, paths)
		}
	case string:
		paths[path+" string"] = true
	case float64:
		paths[path+" number"] = true
	case bool:
		paths[path+" bool"] = true
	default:
		paths[path+" null"] = true
	}
}

func TestTheReposAndTrainsOfACause(t *testing.T) {
	r := make100(
		reviewed(0, "1"), reviewed(0, "2"), inRepo("O/Web", ev(0, "parked", "o/web#1", "", "which?")),
		built(2, "T1", "o/app#10, o/app#20"), // both waited 2 hours, for no train
		stopAt(3, "T1", "ci"),
		bumped(4, "1", "T1", "a finding"), // 1 hour of CI aboard T1, then rework
		abandoned(5, "T1", "abandoned by the conductor"),
		ev(6, "stopped", "", "T1", "departures stopped: train T1 failed: x"),
		built(8, "T2", "o/app#20"),
		ev(9, "parked", "o/app#1", "", "which?"),
		ev(10, "claimed", "o/app#1", "", "x"), // T1's rework goes on
		reviewed(12, "1"),
		ev(13, "started", "", "", "departures may resume"),
		bumped(13, "1", "conflict-20261207", "it conflicts with the default branch"),
		reviewed(14, "1"),
		inRepo("o/web", ev(15, "claimed", "o/web#1", "", "x")),
		stopAt(20, "T2", "ci"),
	)
	type hours struct {
		name string
		n    float64
	}
	for c, want := range map[cause]struct{ repos, trains []hours }{
		forTrain:  {[]hours{{"o/app", 5}}, []hours{{"T1", 1}}}, // T1 left #20 behind at 5
		forStart:  {[]hours{{"o/app", 8}}, []hours{{"T1", 8}}},
		forReview: {[]hours{{"o/app", 9}}, []hours{{"T2", 7}, {"T1", 2}}},
		forCI:     {[]hours{{"o/app", 3}}, []hours{{"T1", 3}}},
		forRework: {[]hours{{"o/app", 8}}, []hours{{"T1", 7}}}, // and 1 for a train that never was
		forOwner:  {[]hours{{"o/web", 15}, {"o/app", 1}}, nil},
		forDeploy: {},
	} {
		got := find(t, r, c)
		var repos, trains []hours
		for _, one := range got.Repos {
			repos = append(repos, hours{one.Repo, one.ItemHours})
		}
		for _, one := range got.Trains {
			trains = append(trains, hours{one.Train, one.ItemHours})
			if one.Repo != "o/app" || one.PR != "o/app#900" {
				t.Errorf("%s: train %+v", c, one)
			}
		}
		if !slices.Equal(repos, want.repos) || !slices.Equal(trains, want.trains) {
			t.Errorf("%s: repos %v, trains %v; want %v", c, repos, trains, want)
		}
	}
	if want := []string{"o/app", "o/web"}; !slices.Equal(r.Repos, want) {
		t.Errorf("repos %q", r.Repos)
	}
	if one := Make([]Event{parked(1, "1"), inRepo("o/web", parked(1, "2"))}, "o/app", period(0, 2), 0); len(one.Repos) != 2 {
		t.Errorf("a report for one repo names %q", one.Repos)
	}
}

// Rework after a revert is the reverted train's.
func TestTheTrainOfARevert(t *testing.T) {
	c := find(t, make100(built(0, "T1", "o/app#10"), stopAt(1, "T1", "merge"), ev(2, "reverted", "o/app#901", "T1", "x"), reviewed(6, "1")), forRework)
	if want := []Train{{"o/app", "T1", "o/app#900", 4}}; !slices.Equal(c.Trains, want) {
		t.Errorf("trains %+v, want %+v", c.Trains, want)
	}
}

// A stop that held nothing up still names the train that caused it.
func TestAStopWithNobodyWaiting(t *testing.T) {
	c := find(t, make100(built(0, "T1", "o/app#10"), abandoned(1, "T1", "x"), claimed(1, "1"),
		ev(2, "stopped", "", "T1", "x"), ev(3, "started", "", "", "x")), forStart)
	if len(c.Trains) != 1 || c.Trains[0].ItemHours != 0 || len(c.Repos) != 0 || c.Times != 1 {
		t.Errorf("stopped: %+v", c)
	}
}

func TestTrend(t *testing.T) {
	// Days. The log began on Monday at 12:00; nothing happened on Tuesday, but an item waited all day.
	events := []Event{reviewed(12, "1"), bumped(50, "1", "conflict-1", "it conflicts with the default branch"), reviewed(51, "1")}
	p := Period{From: at(48), To: at(60), Now: at(60), Before: at(24), Trend: 4}
	r := Make(events, "", p, 0)
	if len(r.Periods) != 4 {
		t.Fatalf("%d periods", len(r.Periods))
	}
	for i, want := range []struct {
		from, to         float64
		partial, covered bool
		events           int
		train            float64
	}{{-24, 0, false, false, 0, 0}, {0, 24, false, false, 1, 12}, {24, 48, false, true, 0, 24}, {48, 60, true, true, 2, 2}} {
		got := r.Periods[i]
		if !got.From.Equal(at(want.from)) || !got.To.Equal(at(want.to)) || got.Partial != want.partial || got.Covered != want.covered ||
			got.Events != want.events || got.ItemHours["train"] != want.train || len(got.ItemHours) != len(causes) {
			t.Errorf("period %d: %+v, want %+v", i, got, want)
		}
	}
	last := r.Periods[3]
	if last.Events != r.Events || last.Collisions.Bumps != 1 || *last.Collisions.Rate != 1 || r.Periods[2].Collisions.Rate != nil {
		t.Errorf("collisions: %+v", r.Periods)
	}
	if !r.Waited() || Make(nil, "", p, 0).Waited() {
		t.Error("Waited")
	}
	if p.Trend = 0; Make(events, "", p, 0).Periods == nil {
		t.Error("no trend is null")
	}
}
