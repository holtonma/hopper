package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
		"slow --periods 53":                      "--periods takes a number from 1 to 52: 53",
		"slow --periods x":                       "--periods takes a number from 1 to 52: x",
		"slow o/app --issues":                    "--issues needs one owner/repo, and --json.",
		"slow --issues --json":                   "--issues needs one owner/repo, and --json.",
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
	if r.Skipped != 2 || r.Events != 5 || r.Collisions.Bumps != 1 || r.Causes[0].ItemHours != 2 || r.Causes[1].ItemHours != 2 {
		t.Errorf("report: %+v", r)
	}
	if code := b.report("slow"); code != run.OK || !strings.Contains(b.stdout.String(), "all repos") ||
		!strings.Contains(b.stdout.String(), "- 2 lines of the log were left out") || b.stderr.Len() > 0 {
		t.Errorf("text: %d\n%s%s", code, &b.stdout, &b.stderr)
	}
}

// A report that leaves out a part of the log must say so (#287).
func TestReportCountsDamagedLines(t *testing.T) {
	const (
		first  = `{"time":"2027-01-14T00:00:00Z","kind":"stopped","repo":null,"text":"departures stopped for all repos: lunch"}`
		last   = `{"time":"2027-01-14T03:00:00Z","kind":"started","repo":null,"text":"departures may resume for all repos"}`
		cutOff = `{"time":"2027-01-14T03:00:00Z","kind":"star`
	)
	for name, c := range map[string]struct {
		log             string
		skipped, events int
	}{
		"nothing damaged":                   {first + "\n" + last + "\n", 0, 2},
		"cut off in the middle":             {first + "\n" + cutOff + "\n" + last + "\n", 1, 2},
		"cut off, the next one on its line": {first + "\n" + cutOff + last + "\n" + last + "\n", 1, 2},
		"cut off at the end":                {first + "\n" + cutOff, 1, 1},
		"only the line end is missing":      {first + "\n" + last, 0, 2},
		"no object":                         {first + "\n7\n" + last + "\n", 1, 2},
		"no object, beside damage":          {first + "\n7\nnot json\n" + last + "\n", 2, 2},
		"damage after an event":             {first + "{\n" + last + "\n", 1, 2},
		"a blank line":                      {first + "\n\n" + last + "\n", 0, 2},
		"a blank line, beside damage":       {first + "\n\nnot json\n" + last + "\n", 1, 2},
	} {
		b := newBox(t, first)
		if err := os.WriteFile(b.path("events.jsonl"), []byte(c.log), 0o600); err != nil {
			t.Fatal(err)
		}
		if r := b.reportJSON("slow"); r.Skipped != c.skipped || r.Events != c.events {
			t.Errorf("%s: skipped %d with %d events, want %d with %d", name, r.Skipped, r.Events, c.skipped, c.events)
		}
	}
}

func TestReportOfOnlyDamage(t *testing.T) {
	b := newBox(t, `{"time":"2027-01-14T03:00:00Z","kind":"star`)
	if code := b.report("slow"); code != run.Nothing || b.stdout.Len() > 0 || !strings.Contains(b.stderr.String(), "1 lines of the log were left out") {
		t.Errorf("%d, %q, %q", code, &b.stdout, &b.stderr)
	}
}

func TestReportOfNothing(t *testing.T) {
	b := newBox(t)
	if code := b.report("slow"); code != run.Nothing || b.stdout.Len() > 0 || !strings.Contains(b.stderr.String(), "no events") || strings.Contains(b.stderr.String(), "left out") {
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

// withGh is a box whose gh runs a script.
func (b *box) withGh(script string) run.Env {
	b.t.Helper()
	program := filepath.Join(b.t.TempDir(), "gh")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"+script+"\n"), 0o777); err != nil {
		b.t.Fatal(err)
	}
	env := b.env()
	getenv := env.Getenv
	env.Getenv = func(name string) string {
		if name == "HOPPER_GH" {
			return program
		}
		return getenv(name)
	}
	return env
}

// The examples are also what the map's page must write: see test/unit/reports_page.bats.
func TestMarkers(t *testing.T) {
	text, err := os.ReadFile("../../../test/fixtures/report-markers.txt")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for line := range strings.Lines(string(text)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		part := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		want := strings.TrimPrefix(part[0], "-")
		for _, body := range []string{part[3], "## Why\r\n\r\n" + part[3] + " \r\nmore\r\n", "a\n" + part[3]} {
			if got := madeFor(body); got != want {
				t.Errorf("madeFor(%q) = %q, want %q", body, got, want)
			}
		}
		seen++
	}
	if seen < 5 {
		t.Errorf("only %d examples", seen)
	}
}

func TestReportIssues(t *testing.T) {
	// #1 waited for a train all of the 13th, when nothing happened.
	b := newBox(t, `{"time":"2027-01-12T00:00:00Z","kind":"in-review","repo":"o/app","ref":"o/app#1","text":"x"}`,
		`{"time":"2027-01-14T00:00:00Z","kind":"claimed","repo":"o/app","ref":"o/app#1"}`,
		`{"time":"2027-01-14T00:00:00Z","kind":"claimed","repo":"no repo","ref":"o/app#1"}`)
	node := func(number int, repo, author, cause string) string {
		body := `Why.\r\nMade from hopper report slow, cause ` + cause + `, week of 2027-01-04.\r\n`
		return fmt.Sprintf(`{"number":%d,"url":"u%d","body":"%s","authorAssociation":"%s","repository":{"nameWithOwner":"%s"}}`, number, number, body, author, repo)
	}
	found := "cat <<'END'\n" + `{"data":{"search":{"nodes":[` + strings.Join([]string{
		node(5, "O/App", "OWNER", "train"), node(6, "o/app", "NONE", "ci"), node(7, "o/app", "CONTRIBUTOR", "ci"),
		node(8, "o/web", "OWNER", "ci"), node(9, "o/app", "MEMBER", "lunch"), node(10, "o/app", "COLLABORATOR", "owner"),
	}, ",") + "]}}}\nEND"
	ask := func(script string, args ...string) (slow.Report, int) {
		t.Helper()
		env := b.withGh(script)
		b.stdout.Reset()
		code := RunReport(t.Context(), append([]string{"slow", "o/app", "--json"}, args...), env)
		var r slow.Report
		if err := json.Unmarshal([]byte(b.stdout.String()), &r); err != nil {
			t.Fatal(err)
		}
		return r, code
	}

	quietDay := []string{"--issues", "--from", "2027-01-13", "--to", "2027-01-13"}
	r, code := ask(found, quietDay...)
	want := []slow.Issue{{Cause: "train", Number: 5, URL: "u5"}, {Cause: "owner", Number: 10, URL: "u10"}}
	if code != run.Nothing || r.Events != 0 || r.Issues == nil || r.Issues.Error != nil || !slices.Equal(r.Issues.Open, want) {
		t.Errorf("%d, %+v", code, r.Issues)
	}
	if !slices.Equal(r.Repos, []string{"o/app"}) {
		t.Errorf("repos %q", r.Repos)
	}
	r, code = ask("echo 'gh: not logged in' >&2; exit 4", "--issues")
	if code != run.OK || r.Issues.Error == nil || *r.Issues.Error != "gh: not logged in" || r.Issues.Open == nil {
		t.Errorf("a failure: %d, %+v", code, r.Issues)
	}
	const never = "echo 'gh was asked' >&2; exit 1"
	if r, _ = ask(never, "--periods", "3"); r.Issues != nil || len(r.Periods) != 3 {
		t.Errorf("not asked for: %+v", r)
	}
	if r, _ = ask(never, "--issues", "--from", "2027-01-02", "--to", "2027-01-02"); r.Issues == nil || r.Issues.Error != nil || r.Issues.Open == nil {
		t.Errorf("nothing waited: %+v", r.Issues)
	}
}
