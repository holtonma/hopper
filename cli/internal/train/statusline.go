package train

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// statusline is hopper train statusline: one line for Claude Code's status line, whose JSON is on stdin,
// about the repo of the session's folder when it is enabled. It asks only this machine. When something
// is wrong it prints nothing, as there is no room in the line to say what.
func statusline(ctx context.Context, env run.Env) int {
	dir := "."
	// Without a folder in it, whatever is on stdin, the current one counts.
	if in, err := io.ReadAll(env.Stdin); err == nil {
		if said := jsontext.ParseObject(in); said != nil {
			folder := jsontext.Child(said, "workspace").Get("current_dir")
			if !jsontext.Given(folder) {
				folder = said.Get("cwd")
			}
			if name, ok := folder.(string); ok && name != "" {
				dir = name
			}
		}
	}
	repo, err := checkout.OriginOf(ctx, dir)
	if err != nil || repo == "" {
		return run.OK
	}
	state, err := env.StateDir()
	if err != nil {
		return run.OK
	}
	trains := state + "/trains"
	if !trainstate.IsFile(trains + "/" + repo + "/enabled") {
		return run.OK
	}
	status, err := trainstate.Status(ctx, env, trains, repo)
	if err != nil {
		return run.OK
	}
	return say(env, shortLine(env, trains+"/"+repo, status))
}

// shortLine is the status line of a repo.
func shortLine(env run.Env, dir string, status *jsontext.Object) string {
	now, zone := env.Clock.Now(), time.UTC
	if s, err := trainstate.CachedSettings(dir); err == nil {
		zone = s.Zone()
	}
	text := func(o *jsontext.Object, key string) string { return jsontext.Text(o.Get(key)) }
	line := "trains " + text(status, "repo") + ": "
	switch {
	case status.Get("stopped") != nil:
		line += "STOPPED"
	case jsontext.Given(status.Get("ready")):
		line += text(status, "ready") + " ready"
	default:
		line += "? ready"
	}
	if status.Get("open_train") != nil {
		open := jsontext.Child(status, "open_train")
		line += " · train " + text(open, "id") + " " + text(open, "phase")
	} else if next := trainstate.ReadObject(dir + "/next.json"); next != nil {
		until, _ := next.Get("until").(json.Number)
		if at, err := strconv.ParseInt(until.String(), 10, 64); err == nil && at > now.Unix() {
			line += " · next " + time.Unix(at, 0).In(zone).Format("15:04")
		}
	}
	if status.Get("last_train") != nil {
		last := jsontext.Child(status, "last_train")
		sign := "✗"
		switch last.Get("status") {
		case "shipped":
			sign = "✓"
		case "abandoned":
			sign = "–"
		}
		line += " · last " + sign
		when, _ := last.Get("when").(string)
		if at, err := time.Parse("2006-01-02T15:04:05Z", when); err == nil {
			line += " " + at.In(zone).Format("15:04")
		}
	}
	if status.Get("today") != nil {
		line += " · " + text(status, "today") + "/" + text(status, "budget") + " today"
	}
	if n := events.InReview(env, text(status, "repo"), now.Add(-24*time.Hour).Truncate(time.Second)); n > 0 {
		line += fmt.Sprintf(" · lanes %.1f/h", float64(n)/24)
	}
	return line
}
