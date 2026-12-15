package events

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/slow"
)

// The clock of a box stands at 2027-01-15T08:00:00Z, a Friday.

func (b *box) report(args ...string) (code int) {
	b.t.Helper()
	b.stdout.Reset()
	b.stderr.Reset()
	return RunReport(b.t.Context(), args, b.env())
}

func (b *box) reportJSON(args ...string) slow.Report {
	b.t.Helper()
	if code := b.report(append(args, "--json")...); code != run.OK {
		b.t.Fatalf("report %q = %d: %s", args, code, &b.stderr)
	}
	var r slow.Report
	if err := json.Unmarshal([]byte(b.stdout.String()), &r); err != nil {
		b.t.Fatal(err)
	}
	return r
}

func TestReportUsage(t *testing.T) {
	b := newBox(t)
	for args, want := range map[string]string{
		"":                                       "usage: hopper report slow",
		"fast":                                   "usage: hopper report slow",
		"slow --days":                            "--days needs a value.",
		"slow --days 0":                          "--days takes a number from 1 to 366: 0",
		"slow --days +5":                         "--days takes a number from 1 to 366: +5",
		"slow --days 367":                        "--days takes a number from 1 to 366: 367",
		"slow --from monday":                     "--from takes a date such as 2026-12-07: monday",
		"slow --to 2026-13-01":                   "--to takes a date such as 2026-12-07: 2026-13-01",
		"slow --weeks":                           "unknown option for report slow: --weeks",
		"slow app":                               "report slow takes owner/repo: app",
		"slow o/a o/b":                           "report slow takes one owner/repo.",
		"slow --days 7 --from 2027-01-01":        "use either --days or --from.",
		"slow --from 2027-01-10 --to 2027-01-09": "--from must be a day before today, and not after --to.",
		"slow --from 2027-01-16":                 "--from must be a day before today, and not after --to.",
		"slow --from 2027-01-18 --to 2027-01-24": "that period hasn't begun yet",
		"slow --from 2025-01-01 --to 2026-12-31 --json": "a report covers at most 366 days",
	} {
		if code := b.report(strings.Fields(args)...); code != run.Usage || !strings.Contains(b.stderr.String(), want) || b.stdout.Len() > 0 {
			t.Errorf("report %q = %d, %q; want %q", args, code, &b.stderr, want)
		}
	}
}

func TestReportPeriods(t *testing.T) {
	b := newBox(t, `{"time":"2027-01-01T00:00:00Z","kind":"claimed","repo":"o/app","ref":"o/app#1"}`,
		`{"time":"2027-01-11T05:00:00Z","kind":"claimed","repo":"o/app","ref":"o/app#1"}`)
	for args, want := range map[string][4]string{ // from, to, and those of the period before
		"slow":                                   {"2026-12-18T08", "2027-01-15T08", "2026-11-20T08", "2026-12-18T08"},
		"slow --days 7":                          {"2027-01-08T08", "2027-01-15T08", "2027-01-01T08", "2027-01-08T08"},
		"slow --from 2027-01-04 --to 2027-01-11": {"2027-01-04T00", "2027-01-12T00", "2026-12-27T00", "2027-01-04T00"},
		"slow --days 7 --to 2027-01-12":          {"2027-01-06T00", "2027-01-13T00", "2026-12-30T00", "2027-01-06T00"},
		"slow --from 2027-01-11":                 {"2027-01-11T00", "2027-01-15T08", "2027-01-06T16", "2027-01-11T00"},
		// This week isn't over, so it is compared with the week before up to the same time on Friday.
		"slow --from 2027-01-11 --to 2027-01-17": {"2027-01-11T00", "2027-01-15T08", "2027-01-04T00", "2027-01-08T08"},
	} {
		r := b.reportJSON(strings.Fields(args)...)
		const hour = "2006-01-02T15"
		got := [4]string{r.From.Format(hour), r.To.Format(hour), r.Previous.From.Format(hour), r.Previous.To.Format(hour)}
		if got != want {
			t.Errorf("report %q covers %v, want %v", args, got, want)
		}
	}
}

func TestReportReadsTheLog(t *testing.T) {
	b := newBox(t,
		`{"time":"2027-01-14T00:00:00Z","kind":"in-review","repo":"o/app","ref":"o/app#1","text":"o/app#1 is In review"}`,
		`not json`,
		`{"time":"2027-01-14T01:00:00Z","kind":"stopped","repo":null,"text":"departures stopped for all repos: lunch"}`,
		`{"time":"2027-01-14T03:00:00Z","kind":"started","repo":null,"text":"departures may resume for all repos"}`,
		`{"time":7,"kind":"parked","repo":"o/app","ref":"o/app#1"}`,
		`{"time":"2027-01-14T04:00:00Z","kind":"bumped","repo":"o/app","ref":"o/app#1","text":"x","reason":"review","conflict":{"real":false}}`,
		`{"time":"2027-01-14T05:00:00Z","kind":"bumped","repo":"o/app","ref":"o/app#1","text":"x","reason":"ci","conflict":{"real":true}}`,
		`{"time":"2027-01-14T05:00:00Z","kind":"bumped","repo":"o/web","ref":"o/web#1","text":"x","reason":"conflict"}`)
	r := b.reportJSON("slow", "O/App")
	if r.Skipped != 1 || r.Events != 5 || r.Collisions.Bumps != 1 || r.Causes[0].ItemHours != 2 || r.Causes[1].ItemHours != 2 {
		t.Errorf("report: %+v", r)
	}
	if code := b.report("slow"); code != run.OK || !strings.Contains(b.stdout.String(), "all repos") || b.stderr.Len() > 0 {
		t.Errorf("text: %d\n%s%s", code, &b.stdout, &b.stderr)
	}
}

func TestReportOfNothing(t *testing.T) {
	b := newBox(t)
	if code := b.report("slow"); code != run.Nothing || b.stdout.Len() > 0 || !strings.Contains(b.stderr.String(), "no events") {
		t.Errorf("no log: %d, %q, %q", code, &b.stdout, &b.stderr)
	}
	if code := b.report("slow", "--json"); code != run.Nothing || !json.Valid([]byte(b.stdout.String())) {
		t.Errorf("no log, as JSON: %d, %q", code, &b.stdout)
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("the disk is full") }

func TestReportErrors(t *testing.T) {
	b := newBox(t, `{"time":"2027-01-14T00:00:00Z","kind":"claimed","repo":"o/app","ref":"o/app#1"}`)
	if code := RunReport(t.Context(), []string{"slow"}, b.homeless()); code != run.Error {
		t.Errorf("no home: %d", code)
	}
	env := b.env()
	env.Stdout = fullDisk{}
	if code := RunReport(t.Context(), []string{"slow"}, env); code != run.Error || !strings.Contains(b.stderr.String(), "couldn't print the report") {
		t.Errorf("full disk: %d, %q", code, &b.stderr)
	}
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	if err := os.Chmod(b.path("events.jsonl"), 0); err != nil {
		t.Fatal(err)
	}
	if code := b.report("slow"); code != run.Error || !strings.Contains(b.stderr.String(), "can't read the events log") {
		t.Errorf("unreadable log: %d, %q", code, &b.stderr)
	}
}
