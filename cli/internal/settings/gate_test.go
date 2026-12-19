package settings

import (
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestForTheGate(t *testing.T) {
	s := parsed(t)
	if !slices.Equal(s.Required(), []string{"test", "lint"}) || s.MergeOnly() || s.RerunsCI() || len(s.MergeRules()) != 0 ||
		s.CarsPerTrain() != 5 || s.Every() != 3*time.Hour {
		t.Errorf("%q, %v, %v, %v, %d, %s", s.Required(), s.MergeOnly(), s.RerunsCI(), s.MergeRules(), s.CarsPerTrain(), s.Every())
	}
	if got := s.OptionalWhenSkipped(); len(got) != 0 {
		t.Errorf("may be skipped without the setting: %q", got)
	}
	if got := parsed(t, "ci.optional_when_skipped", `["lint"]`).OptionalWhenSkipped(); !slices.Equal(got, []string{"lint"}) {
		t.Errorf("may be skipped: %q", got)
	}
	want := Exclusions{
		Paths: []string{"app/auth/*", "app/payments/*"}, Labels: []string{"needs-owner"}, Markers: []string{"CONFIRM_PRODUCTION"},
		DependabotMajor: true, Migrations: []string{"db/migrate/*"}, Forbid: []string{"drop ", "remove_column", "rename_column", "change_column"},
	}
	if got := s.Exclusions(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	s = parsed(t, "trains.merge_rules", `{"db/schema.rb": "rails-schema"}`, "trains.every_hours", "1",
		"exclusions", `{"paths": ["a\n\nb*"], "dependabot_major": false}`, "deploy", `{"none": true}`)
	if got := s.MergeRules(); len(got) != 1 || got["db/schema.rb"] != "rails-schema" || s.Every() != time.Hour || !s.MergeOnly() {
		t.Errorf("%v, %s", got, s.Every())
	}
	if got := s.Exclusions(); !reflect.DeepEqual(got, Exclusions{Paths: []string{"a", "b*"}}) {
		t.Errorf("got %+v", got)
	}
}

func TestNextOpening(t *testing.T) {
	const layout = "Mon 2006-01-02 15:04 MST"
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	const none = `[]`
	nights := func(from, to string) string {
		return `[{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "` + from + `", "to": "` + to + `"}]`
	}
	for _, tt := range []struct{ name, blackouts, open, at, want string }{
		{"open now", none, "", "Wed 2026-12-09 10:00 EST", "Wed 2026-12-09 10:00 EST"},
		{"tomorrow", none, "", "Wed 2026-12-09 21:00 EST", "Thu 2026-12-10 08:00 EST"},
		{"after a weekend", none, "", "Fri 2026-12-11 21:00 EST", "Mon 2026-12-14 08:00 EST"},
		{"a blackout's end", `[{"from": "2026-12-09T00:00", "to": "2026-12-11T12:30"}]`, "", "Wed 2026-12-09 10:00 EST", "Fri 2026-12-11 12:30 EST"},
		{"a blackout's end at night", `[{"from": "2026-12-09T00:00", "to": "2026-12-10T23:30"}]`, "", "Wed 2026-12-09 10:00 EST", "Fri 2026-12-11 08:00 EST"},
		{"not in sight", `[{"from": "2026-12-01T00:00", "to": "2027-01-30T00:00"}]`, "", "Wed 2026-12-09 10:00 EST", ""},
		// Clocks go from 02:00 EST to 03:00 EDT on 2027-03-14, and back from 02:00 EDT to 01:00 EST on 2027-11-07.
		{"in the hour that is skipped", none, nights("02:30", "05:00"), "Sun 2027-03-14 00:00 EST", "Sun 2027-03-14 03:00 EDT"},
		{"in the hour that comes twice", none, nights("01:30", "01:45"), "Sun 2027-11-07 00:00 EDT", "Sun 2027-11-07 01:30 EDT"},
	} {
		at, err := time.ParseInLocation(layout, tt.at, newYork)
		if err != nil {
			t.Fatal(err)
		}
		edits := []string{"windows.blackouts", tt.blackouts}
		if tt.open != "" {
			edits = append(edits, "windows.open", tt.open)
		}
		got := ""
		if opening, ok := parsed(t, edits...).NextOpening(at); ok {
			got = opening.In(newYork).Format(layout)
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestNextMidnight(t *testing.T) {
	for _, tt := range []struct{ zone, at, want string }{
		{"America/New_York", "2027-01-06T23:59:59-05:00", "2027-01-07T00:00:00-05:00"},
		{"America/New_York", "2027-11-07T00:30:00-04:00", "2027-11-08T00:00:00-05:00"}, // a day of 25 hours
		{"America/New_York", "2027-03-14T23:30:00-04:00", "2027-03-15T00:00:00-04:00"},
		{"America/Santiago", "2026-09-05T12:00:00-04:00", "2026-09-06T01:00:00-03:00"}, // a midnight that is skipped
	} {
		at, err := time.Parse(time.RFC3339, tt.at)
		if err != nil {
			t.Fatal(err)
		}
		s := parsed(t, "windows.timezone", `"`+tt.zone+`"`)
		if got := s.NextMidnight(at).In(s.Zone()).Format(time.RFC3339); got != tt.want {
			t.Errorf("after %s in %s: got %s, want %s", tt.at, tt.zone, got, tt.want)
		}
	}
	if _, ok := wallTime("2027-13-01T00:00", time.UTC); ok {
		t.Error("there is no month 13")
	}
}
