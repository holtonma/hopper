package events

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/slow"
)

const (
	reportUsage = "usage: hopper report slow [OWNER/REPO] [--days N | --from DATE] [--to DATE] [--periods N] [--json [--issues]]"
	oneDay      = 24 * time.Hour
	mostDays    = 366
	mostPeriods = 52
)

type reportOptions struct {
	repo     string
	days     int       // 0 when --from says where to start
	from, to time.Time // zero when not given; to is the day after the last one
	periods  int
	json     bool
	issues   bool
}

func parseReport(args []string) (o reportOptions, problem string) {
	if len(args) == 0 || args[0] != "slow" {
		return o, reportUsage
	}
	for args = args[1:]; len(args) > 0; args = args[1:] {
		switch arg := args[0]; {
		case arg == "--json":
			o.json = true
		case arg == "--issues":
			o.issues = true
		case arg == "--days", arg == "--from", arg == "--to", arg == "--periods":
			if len(args) < 2 {
				return o, arg + " needs a value."
			}
			args = args[1:]
			if problem := o.set(arg, args[0]); problem != "" {
				return o, problem
			}
		case strings.HasPrefix(arg, "-"):
			return o, "unknown option for report slow: " + arg + " (see hopper --help)"
		case o.repo != "":
			return o, "report slow takes one owner/repo."
		case !refs.ValidRepo(arg):
			return o, "report slow takes owner/repo: " + arg
		default:
			o.repo = arg
		}
	}
	if o.days > 0 && !o.from.IsZero() {
		return o, "use either --days or --from."
	}
	if o.issues && (!o.json || o.repo == "") {
		return o, "--issues needs one owner/repo, and --json."
	}
	if o.days == 0 && o.from.IsZero() {
		o.days = 28
	}
	return o, ""
}

// set takes one option with its value, or returns what is wrong with it.
func (o *reportOptions) set(name, value string) (problem string) {
	if name == "--days" || name == "--periods" {
		into, most := &o.days, mostDays
		if name == "--periods" {
			into, most = &o.periods, mostPeriods
		}
		n, err := strconv.Atoi(value)
		if err != nil || !digits.MatchString(value) || n < 1 || n > most {
			return fmt.Sprintf("%s takes a number from 1 to %d: %s", name, most, value)
		}
		*into = n
		return ""
	}
	day, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return name + " takes a date such as 2026-12-07: " + value
	}
	if name == "--from" {
		o.from = day
	} else {
		o.to = day.Add(oneDay)
	}
	return ""
}

// period returns the time that the options name. One that isn't over is compared with as much of the
// one before it.
func (o reportOptions) period(now time.Time) (p slow.Period, problem string) {
	p.Now = now.UTC().Truncate(time.Second) // as the events' times are
	end := o.to
	if end.IsZero() {
		end = p.Now
	}
	p.From = o.from
	if o.days > 0 {
		p.From = end.Add(-time.Duration(o.days) * oneDay)
	}
	switch {
	case !p.From.Before(end):
		return p, "--from must be a day before today, and not after --to."
	case !p.From.Before(p.Now):
		return p, "that period hasn't begun yet; use an earlier --from or --to."
	case end.Sub(p.From) > mostDays*oneDay:
		return p, "a report covers at most 366 days; use a later --from."
	}
	p.To = end
	if end.After(p.Now) {
		p.To = p.Now
	}
	p.Before = p.From.Add(-end.Sub(p.From))
	p.Trend = o.periods
	return p, ""
}

// RunReport is hopper report slow. It is for a person to read: nothing may decide from it.
func RunReport(ctx context.Context, args []string, env run.Env) int {
	o, problem := parseReport(args)
	if problem != "" {
		return env.Fail(run.Usage, problem)
	}
	period, problem := o.period(env.Clock.Now())
	if problem != "" {
		return env.Fail(run.Usage, problem)
	}
	path, err := logFile(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	// Also a last line without its line end: a write that failed leaves one, and it must count as damaged.
	text, _, err := read(path)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	// Every repo's: a stop for all repos names none, and slow.Make knows which to take.
	found, unusable := filter{}.events(text)
	all, skipped := forReport(found)
	report := slow.Make(all, o.repo, period, unusable+skipped)
	report.Repos = slices.DeleteFunc(report.Repos, func(repo string) bool { return !refs.ValidRepo(repo) })
	if o.issues {
		report.Issues = &slow.Issues{Open: []slow.Issue{}}
		if report.Events > 0 || report.Waited() { // else there is nothing to make an issue of
			report.Issues = madeBefore(ctx, gh.New(env), o.repo)
		}
	}
	if o.json {
		err = report.JSON(env.Stdout)
	} else if report.Events > 0 {
		err = report.Text(env.Stdout)
	}
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if report.Events == 0 {
		problem := "no events from " + report.From.Format(time.DateOnly) + " on in that period; try another with --from, or more --days."
		if report.Skipped > 0 {
			problem += " " + report.LeftOut()
		}
		return env.Fail(run.Nothing, problem)
	}
	return run.OK
}

// marker is the line by which an issue that was made from a report is known again. The map's page writes
// it (issueMarker in map/internal/page/report.js), and test/fixtures/report-markers.txt has examples for both.
var marker = regexp.MustCompile(`^Made from hopper report slow, cause ([a-z]+), (?:week of|day) [0-9]{4}-[0-9]{2}-[0-9]{2}\.$`)

// madeFor returns the cause that an issue's text says it was made for, or "".
func madeFor(body string) string {
	for line := range strings.Lines(body) {
		// GitHub's web form ends lines with \r\n.
		if found := marker.FindStringSubmatch(strings.TrimRight(line, " \t\r\n")); found != nil && slow.IsCause(found[1]) {
			return found[1]
		}
	}
	return ""
}

// madeBefore finds the repo's open issues that were made from a report. Anyone can write the marker in a
// public repo, so only those of people who belong to it count.
func madeBefore(ctx context.Context, github *gh.Client, repo string) *slow.Issues {
	issues := &slow.Issues{Open: []slow.Issue{}}
	found, err := github.ReportIssues(ctx, repo)
	if err != nil {
		why := err.Error()
		issues.Error = &why
		return issues
	}
	for _, one := range found {
		about := madeFor(one.Body)
		ours := slices.Contains([]string{"OWNER", "MEMBER", "COLLABORATOR"}, one.Author)
		if about != "" && ours && strings.EqualFold(one.Repo, repo) {
			issues.Open = append(issues.Open, slow.Issue{Cause: about, Number: one.Number, URL: one.URL})
		}
	}
	return issues
}

// realConflict reads a bump's conflict field: nil without one, and false when only main had moved.
func realConflict(v any) *bool {
	conflict, ok := v.(*jsontext.Object)
	if !ok {
		return nil
	}
	happened := conflict.Get("real") != false
	return &happened
}

// forReport returns the events with a readable time, and how many had none.
func forReport(found []*jsontext.Object) (events []slow.Event, skipped int) {
	for _, event := range found {
		part := func(key string) string {
			text, _ := event.Get(key).(string) // another type is as good as missing
			return text
		}
		at, err := time.Parse(time.RFC3339, part("time"))
		if err != nil {
			skipped++
			continue
		}
		events = append(events, slow.Event{
			Time: at, Kind: part("kind"), Repo: part("repo"), Ref: part("ref"),
			Train: part("train"), Text: part("text"), Reason: part("reason"),
			Conflict: realConflict(event.Get("conflict")),
		})
	}
	return events, skipped
}
