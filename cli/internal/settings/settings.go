// Package settings is a repo's train settings, .hopper/conductor.json, and the rules for them.
//
// These are the only copy of the rules: `hopper train validate`, and the gate that decides whether
// a train may depart, both come here.
package settings

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// Settings are valid settings.
type Settings struct {
	doc  *jsontext.Object
	zone *time.Location
}

// Parse reads settings. With problems, each a sentence for the user, there are no settings.
func Parse(text string) (*Settings, []string) {
	deep, oddLine := scan(text)
	if deep {
		return nil, []string{fmt.Sprintf("the settings are nested too deep; use at most %d levels", maxDepth)}
	}
	v, ok := one(text)
	if !ok {
		if oddLine > 0 {
			return nil, []string{oddNumber(oddLine)} // perhaps all that is wrong, as with 03
		}
		return nil, []string{"the settings are not valid JSON"}
	}
	var problems []string
	doc, ok := v.(*jsontext.Object)
	if ok {
		problems = check(doc)
	} else {
		problems = []string{"the settings must be a JSON object"}
		doc = &jsontext.Object{}
	}
	var zone *time.Location
	if name, ok := timezone(doc); ok {
		var err error
		if zone, err = clock.Zone(name); errors.Is(err, clock.ErrLeapSeconds) {
			problems = append(problems, "windows.timezone must be a time zone without leap seconds, such as UTC: "+name)
		} else if err != nil {
			problems = append(problems, "windows.timezone is not a time zone this machine knows: "+name)
		}
	}
	if oddLine > 0 {
		problems = append(problems, oddNumber(oddLine))
	}
	if len(problems) > 0 {
		return nil, problems
	}
	return &Settings{doc: doc, zone: zone}, nil
}

var (
	// ErrNoZone says that a text has no settings with a time zone in them.
	ErrNoZone = errors.New("there are no settings with a time zone")
	// ErrUnknownZone says that this machine doesn't know the time zone in the settings.
	ErrUnknownZone = errors.New("the settings have a time zone this machine doesn't know")
)

// Cached reads the settings that the last train check kept, for showing a repo's status only. They were
// valid then, so the other rules aren't asked again: a newer hopper in another checkout may have written
// a key that this one doesn't know. An error is ErrNoZone or ErrUnknownZone.
func Cached(text string) (*Settings, error) {
	v, _ := one(text)
	doc, ok := v.(*jsontext.Object)
	if !ok {
		return nil, ErrNoZone
	}
	name, ok := timezone(doc)
	if !ok {
		return nil, ErrNoZone
	}
	zone, err := clock.Zone(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownZone, name)
	}
	return &Settings{doc: doc, zone: zone}, nil
}

// Zone returns the time zone of the deploy window, in which the days of the budget are counted too.
func (s *Settings) Zone() *time.Location { return s.zone }

// PerDay returns how many trains may merge in a day. ok is false when cached settings don't say.
func (s *Settings) PerDay() (n int, ok bool) {
	n, err := strconv.Atoi(jsontext.Text(object(s.doc.Get("trains")).Get("per_day")))
	return n, err == nil
}

// one reads a text that is one JSON value. null and false count as none.
func one(text string) (any, bool) {
	if halfPair(text) {
		return nil, false
	}
	// jq passes over a byte order mark, which some editors put first.
	values := jsontext.NewDecoder([]byte(strings.TrimPrefix(text, "\xef\xbb\xbf")))
	v, err := values.Next()
	if err != nil || v == nil || v == false {
		return nil, false
	}
	_, err = values.Next()
	return v, errors.Is(err, io.EOF)
}

// halfPair says whether a JSON text has an escape such as \ud83d without its second half. Go reads it
// as U+FFFD, but jq refuses it, and the shell's gate still reads the settings with jq.
func halfPair(text string) bool {
	for {
		at := strings.IndexByte(text, '\\')
		if at < 0 || len(text) < at+2 {
			return false
		}
		r := escaped(text[at:])
		text = text[at+2:]
		if r >= 0xD800 && r < 0xDC00 {
			if low := escaped(text[4:]); low < 0xDC00 || low > 0xDFFF {
				return true
			}
		}
	}
}

// escaped returns the number in the \uXXXX that a text starts with, or 0.
func escaped(text string) uint64 {
	if len(text) < 6 || text[:2] != `\u` {
		return 0
	}
	n, err := strconv.ParseUint(text[2:6], 16, 16)
	if err != nil {
		return 0
	}
	return n
}

// timezone returns windows.timezone, when there is a text in it. A line end after it doesn't count.
func timezone(doc *jsontext.Object) (string, bool) {
	windows, _ := doc.Get("windows").(*jsontext.Object)
	if windows == nil {
		return "", false
	}
	name, _ := windows.Get("timezone").(string)
	return strings.TrimRight(name, "\n"), name != ""
}

// Resolved returns the settings with one order of reviewers in lanes, whichever way it was
// written: reviewers has all of them. reviewer (the first) and fallback (the others) say the same
// to a rex-pair that doesn't know reviewers yet. The rest is as it was written; don't change it.
func (s *Settings) Resolved() *jsontext.Object {
	order := []any{}
	for _, name := range s.Lanes().Reviewers {
		order = append(order, name)
	}
	lanes := shallow(object(s.doc.Get("lanes")))
	lanes.Set("reviewers", order)
	lanes.Set("reviewer", order[0]) // the rules want at least one
	lanes.Set("fallback", order[1:])
	doc := shallow(s.doc)
	doc.Set("lanes", lanes)
	return doc
}

// shallow returns a copy of an object, with the same values.
func shallow(o *jsontext.Object) *jsontext.Object {
	c := &jsontext.Object{}
	for _, key := range o.Keys() {
		c.Set(key, o.Get(key))
	}
	return c
}

// Lanes is what the settings say about a repo's lanes.
type Lanes struct {
	Count     string   // a whole number, as it was written
	Reviewers []string // the order to try them in, for lanes and trains; at least one
}

// Lanes returns the settings for lanes.
func (s *Settings) Lanes() Lanes {
	lanes := object(s.doc.Get("lanes"))
	return Lanes{Count: jsontext.Text(lanes.Get("count")), Reviewers: reviewers(lanes)}
}

// Block returns the command texts that the guard reserves for train depart, one on each line, without
// a line end after the last: the deploy and rollback commands up to their {sha}, then guard.block. The
// guard reads them by the line, in bash, which has no NULs.
func (s *Settings) Block() string {
	deploy := object(s.doc.Get("deploy"))
	texts := []string{fixedWords(deploy.Get("command")), fixedWords(deploy.Get("rollback"))}
	for _, text := range list(object(s.doc.Get("guard")).Get("block")) {
		texts = append(texts, jsontext.Text(text))
	}
	texts = slices.DeleteFunc(texts, func(text string) bool { return text == "" })
	return strings.TrimRight(strings.ReplaceAll(strings.Join(texts, "\n"), "\x00", ""), "\n")
}

// fixedWords are the words of a command before the first one with a placeholder, without the flags at
// their end, so that -f sha={sha} leaves no -f behind.
func fixedWords(command any) string {
	var words []string
	for _, v := range list(command) {
		word := jsontext.Text(v)
		if strings.Contains(word, "{") {
			break
		}
		words = append(words, word)
	}
	for len(words) > 0 && strings.HasPrefix(words[len(words)-1], "-") {
		words = words[:len(words)-1]
	}
	return strings.Join(words, " ")
}

// Window says whether trains may depart.
type Window struct {
	Open   bool
	Reason string // why it is closed
}

func (w Window) String() string {
	if w.Open {
		return "open"
	}
	return "closed: " + w.Reason
}

// Window returns the deploy window at a time.
func (s *Settings) Window(at time.Time) Window {
	local := at.In(s.zone)
	stamp, clock := local.Format("2006-01-02T15:04"), local.Format("15:04")
	day := strings.ToLower(local.Format("Mon"))
	windows := object(s.doc.Get("windows"))
	zone, _ := timezone(s.doc)
	for _, v := range list(windows.Get("blackouts")) {
		b := object(v)
		until := jsontext.Text(b.Get("to"))
		if jsontext.Text(b.Get("from")) > stamp || stamp >= until {
			continue
		}
		why := ""
		if text := b.Get("why"); text != nil && text != false {
			why = " (" + jsontext.Text(text) + ")"
		}
		return Window{Reason: fmt.Sprintf("blackout%s until %s %s", why, until, zone)}
	}
	for _, v := range list(windows.Get("open")) {
		o := object(v)
		if slices.Contains(list(o.Get("days")), any(day)) &&
			jsontext.Text(o.Get("from")) <= clock && clock < jsontext.Text(o.Get("to")) {
			return Window{Open: true}
		}
	}
	return Window{Reason: fmt.Sprintf("outside the deploy windows (%s %s %s)", day, clock, zone)}
}

// object and list return a value that the rules say is one, or an empty one when it was left out.
func object(v any) *jsontext.Object {
	if o, ok := v.(*jsontext.Object); ok {
		return o
	}
	return &jsontext.Object{}
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}
