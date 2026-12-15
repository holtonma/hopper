package wake

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	// limitReached is the part of defaultPattern that counts even with no reset time after it.
	limitReached = `(claude )?(usage |weekly |session |[0-9]+-hour )limit reached`
	// defaultPattern is how Claude Code's limit banner starts, without its reset time. The config's
	// wake_pattern replaces it.
	defaultPattern = `you( have|'ve|’ve) hit your ([a-z0-9-]+ ){0,3}limit|` + limitReached
	months         = `jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec`
	// resetWords are "resets 3pm", "resets at 3:30pm (America/New_York)", "resets 15:00" and "resets Nov
	// 20 at 11pm". The groups are month, day, hour, minute, am or pm, and time zone.
	resetWords = `resets?(?: at)? (?:(` + months + `)[a-z]* ([0-9]{1,2}),?(?: at)? )?([0-9]{1,2})(?::([0-9]{2}))? ?([ap]m)?` +
		`(?: \((utc|[a-z_]+(?:/[a-z_+-]+)+)\))?`
)

// banners tells a limit banner from other text.
type banners struct{ timed, alone *regexp.Regexp }

// newBanners makes them from the pattern that a banner starts with, a regular expression of Go's.
func newBanners(pattern string) (*banners, error) {
	// Alone first, or a)(b would pass below.
	if _, err := regexp.Compile(pattern); err != nil {
		return nil, err
	}
	alone := pattern
	if pattern == defaultPattern {
		alone = limitReached
	}
	// One that is good alone can still break these: \Q quotes all that follows.
	b := &banners{}
	var timedErr, aloneErr error
	b.timed, timedErr = regexp.Compile(`(?i)^(?:` + pattern + `)[^a-z0-9]*(?:your limit )?` + resetWords + `\.?$`)
	b.alone, aloneErr = regexp.Compile(`(?i)^(?:` + alone + `)[^a-z0-9]*(?:try again later)?\.?$`)
	if err := errors.Join(timedErr, aloneErr); err != nil {
		return nil, err
	}
	return b, nil
}

// match says whether a line, all of it, is a limit banner: the pattern and a reset time, or a "limit
// reached" (or the owner's own wake_pattern) alone. Limit words in a sentence or in quotes don't match, nor
// does an empty line, whatever the owner's pattern is.
func (b *banners) match(line string) bool {
	return b != nil && line != "" && (b.timed.MatchString(line) || b.alone.MatchString(line))
}

// configured returns the banners that the config asks for. With a pattern that can't be read there are
// none, and the user is told.
func configured(env run.Env) *banners {
	pattern := ""
	cfg, err := config.Load(env)
	if err != nil {
		env.Note(fmt.Sprintf("%v. Using hopper's own wake_pattern.", err))
	} else {
		pattern, _ = cfg.Get("wake_pattern")
	}
	if pattern == "" {
		pattern = defaultPattern
	}
	b, err := newBanners(pattern)
	if err != nil {
		env.Note(fmt.Sprintf("can't read wake_pattern in %s (%v), so no limit is noticed; fix it there.", cfg.File, err))
	}
	return b
}
