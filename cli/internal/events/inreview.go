package events

import (
	"bytes"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// InReview counts the items of a repo that lanes handed over since a time, for the speed in the status
// line. It is only to be shown: cli/rules_test.go lets nothing but the status line use it. A log that
// can't be read counts as empty, as the line has no room to say so.
func InReview(env run.Env, repo string, since time.Time) int {
	path, err := logFile(env)
	if err != nil {
		return 0
	}
	text, _, err := read(path)
	if err != nil {
		return 0
	}
	n := 0
	only := filter{repo: jsontext.Lower(repo), kinds: []string{"in-review"}}
	for line := range bytes.Lines(text) {
		found, _, err := only.decode(line)
		if err != nil {
			continue // a damaged line
		}
		for _, event := range found {
			said, _ := event.Get("time").(string)
			if at, err := time.Parse("2006-01-02T15:04:05Z", said); err == nil && !at.Before(since) {
				n++
			}
		}
	}
	return n
}
