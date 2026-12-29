package health

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/machine"
	"github.com/holtonma/hopper/cli/internal/slots"
)

const (
	keep  = 65 * 60 // seconds of samples kept: the longest N-minutes rule, and some
	slack = 10      // seconds a timer may be late by
)

// Sample is one measurement of the machine. A measure that isn't measured here is nil.
type Sample struct {
	At      int64          `json:"at"`
	Threads int            `json:"threads"`
	Load    *float64       `json:"load"`
	IO      *float64       `json:"io"`
	CPU     *float64       `json:"cpu"`
	Memory  *float64       `json:"memory"`
	Disks   []machine.Disk `json:"disks"`
}

// Problem is one that is open: since when, and what the events said about it.
type Problem struct {
	Key     string  `json:"key"`
	Measure string  `json:"measure"` // load, io, disk or long
	Level   string  `json:"level"`   // warn or urgent
	Since   int64   `json:"since"`
	Value   float64 `json:"value"`
	Limit   float64 `json:"limit"`
	Minutes int     `json:"minutes,omitempty"`
	Threads int     `json:"threads,omitempty"`
	Path    string  `json:"path,omitempty"`
	Lane    string  `json:"lane,omitempty"`
	Pid     int     `json:"pid,omitempty"`
	Command string  `json:"command,omitempty"`
	Dir     string  `json:"dir,omitempty"`
	Started int64   `json:"started,omitempty"` // when the job started
	Top     []Who   `json:"top,omitempty"`
}

// State is what the checks keep between them, in the state folder.
type State struct {
	Samples []Sample  `json:"samples"`
	Procs   *Snapshot `json:"procs"`
	Open    []Problem `json:"open"`
}

// Checked is when the last check ran, or 0.
func (st State) Checked() int64 {
	if len(st.Samples) == 0 {
		return 0
	}
	return st.Samples[len(st.Samples)-1].At
}

// change is an event to write: a problem started, got worse, or ended.
type change struct {
	kind string // health or health-cleared
	text string
	p    Problem
	now  float64 // the value when it ended
}

// Processes are the machine's processes at a check, when they are measured.
type Processes struct {
	List   []machine.Proc
	Uptime float64
	OK     bool
}

// decide adds the sample to the history and returns the state after it, with the events to write.
func decide(st State, s Sample, ps Processes, l Limits, host string) (State, []change) {
	var samples []Sample
	for _, old := range st.Samples {
		if old.At < s.At && old.At >= s.At-keep {
			samples = append(samples, old)
		}
	}
	next := State{Samples: append(samples, s)}
	var changes []change
	open := map[string]Problem{}
	for _, p := range st.Open {
		open[p.Key] = p
	}
	keepOpen := func(p Problem) { next.Open = append(next.Open, p) }
	ended := func(p Problem, text string, now float64) {
		changes = append(changes, change{kind: "health-cleared", text: text, p: p, now: now})
	}
	started := func(p Problem, text string) {
		keepOpen(p)
		changes = append(changes, change{kind: "health", text: text, p: p})
	}

	var r rates
	var jobs []job
	var outside []machine.Proc
	measured := false
	if ps.OK {
		jobs, outside = group(ps.List, l.Agents)
		r, measured = since(st.Procs, s.At, ps.Uptime)
		next.Procs = snapshot(s.At, ps.Uptime, ps.List, jobs)
	}
	top := func(io bool) []Who {
		if !measured {
			return nil
		}
		return r.top(jobs, outside, io)
	}

	// Load and waiting on the disk: over the limit for N minutes.
	loadLimit := func(x Sample) float64 { return l.Load * float64(x.Threads) }
	over := []struct {
		measure string
		value   func(Sample) *float64
		limit   func(Sample) float64
		minutes int
		io      bool
	}{
		{"load", func(x Sample) *float64 { return x.Load }, loadLimit, l.LoadMinutes, false},
		{"io", func(x Sample) *float64 { return x.IO }, func(Sample) float64 { return l.IO }, l.IOMinutes, true},
	}
	for _, o := range over {
		p, isOpen := open[o.measure]
		v := o.value(s)
		switch {
		case isOpen && v != nil && *v < o.limit(s):
			ended(p, clearedText(p, host, s.At, *v), *v)
		case isOpen:
			keepOpen(p)
		case sustained(next.Samples, o.value, o.limit, o.minutes):
			p := Problem{Key: o.measure, Measure: o.measure, Level: "warn", Since: s.At, Value: *v, Limit: o.limit(s),
				Minutes: o.minutes, Threads: s.Threads, Top: top(o.io)}
			started(p, startedText(p, host))
		}
	}

	// Free space: a problem at once, worse when urgent.
	watched := map[string]bool{}
	for _, d := range s.Disks {
		if !d.Found {
			continue
		}
		key := "disk:" + d.Path
		watched[key] = true
		level := ""
		switch {
		case d.Free < l.DiskUrgent:
			level = "urgent"
		case d.Free < l.DiskWarn:
			level = "warn"
		}
		p, isOpen := open[key]
		switch {
		case isOpen && level == "":
			ended(p, clearedText(p, host, s.At, d.Free), d.Free)
		case isOpen && level == "urgent" && p.Level != "urgent":
			p.Level, p.Value, p.Limit = level, d.Free, l.DiskUrgent
			started(p, startedText(p, host))
		case isOpen:
			keepOpen(p) // easing from urgent to warn says nothing, and it stays urgent until it ends
		case level != "":
			p := Problem{Key: key, Measure: "disk", Level: level, Since: s.At, Value: d.Free, Limit: l.DiskWarn, Path: d.Path}
			if level == "urgent" {
				p.Limit = l.DiskUrgent
			}
			started(p, startedText(p, host))
		}
	}

	// Long-running jobs, while they are busy. A problem ends with its job's first process, even one whose agent
	// ended before it and that is no job now.
	running := map[string]bool{}
	for _, p := range ps.List {
		running["long:"+p.Key()] = true
	}
	for _, p := range st.Open {
		switch {
		case p.Measure == "disk" && !watched[p.Key]:
			ended(p, fmt.Sprintf("%s no longer watches the disk of %s, so its problem there is closed.", host, p.Path), 0)
		case p.Measure == "long" && ps.OK && !running[p.Key]:
			ended(p, clearedText(p, host, s.At, 0), 0)
		case p.Measure == "long":
			keepOpen(p)
		}
	}
	if measured {
		for _, j := range jobs {
			key := "long:" + j.root.Key()
			age := ps.Uptime - float64(j.root.Start)/machine.TicksPerSecond
			if open[key].Key != "" || age < float64(l.LongMinutes*60) || !r.busy(j) {
				continue
			}
			// Named by what in it used the most CPU (busy, so there is one), with the lane of the job or of that.
			who := r.top([]job{j}, nil, false)[0]
			p := Problem{Key: key, Measure: "long", Level: "warn", Since: s.At, Value: math.Floor(age / 60),
				Limit: float64(l.LongMinutes), Lane: who.Lane, Pid: j.root.Pid, Command: who.Command, Dir: who.Dir,
				Started: s.At - int64(age)}
			started(p, startedText(p, host))
		}
	}
	return next, changes
}

// sustained says whether the newest samples have been at or over the limit for the minutes, with no check missed.
func sustained(samples []Sample, value func(Sample) *float64, limit func(Sample) float64, minutes int) bool {
	newest := samples[len(samples)-1].At
	for i := len(samples) - 1; i >= 0; i-- {
		v := value(samples[i])
		if v == nil || *v < limit(samples[i]) {
			return false
		}
		if i < len(samples)-1 && samples[i+1].At-samples[i].At > maxGap {
			return false
		}
		if newest-samples[i].At >= int64(minutes*60-slack) {
			return true
		}
	}
	return false
}

// one is a number with one decimal at most: 41.3, 48.
func one(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) }

func whole(v float64) string { return strconv.FormatFloat(math.Round(v), 'f', -1, 64) }

func short(text string, most int) string {
	if r := []rune(text); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return text
}

// label is a job or a process, by its lane when it has one.
func (w Who) label() string {
	where := ""
	if w.Dir != "" {
		where = " in " + path.Base(w.Dir)
	}
	return fmt.Sprintf("%s: %s%s (%s%%)", cmp.Or(w.Lane, "pid "+strconv.Itoa(w.Pid)), short(w.Command, 60), where, whole(w.Share))
}

func labels(top []Who) string {
	all := make([]string, len(top))
	for i, w := range top {
		all[i] = w.label()
	}
	return strings.Join(all, ", ")
}

func topText(what string, top []Who) string {
	if len(top) == 0 {
		return ""
	}
	return " " + what + ": " + labels(top) + "."
}

// jobName is a long-running job, by its lane when it has one.
func jobName(p Problem, host string) string {
	if p.Lane != "" {
		return p.Lane + "'s job on " + host
	}
	return "A job on " + host
}

func startedText(p Problem, host string) string {
	switch p.Measure {
	case "load":
		times := math.Round(p.Limit/float64(p.Threads)*1000) / 1000
		return fmt.Sprintf("Load on %s has been over %s (%s × %d threads) for %s: %s now.%s", host, one(p.Limit),
			number2(times), p.Threads, minutes(p.Minutes), one(p.Value), topText("Most CPU", p.Top))
	case "io":
		return fmt.Sprintf("%s has waited on its disk %s%% of the time for %s (limit %s%%).%s", host, whole(p.Value),
			minutes(p.Minutes), one(p.Limit), topText("Most disk use", p.Top))
	case "disk":
		return fmt.Sprintf("%s has %s%% free on the disk of %s (%s under %s%%).", host, one(p.Value), p.Path, p.Level, one(p.Limit))
	}
	return fmt.Sprintf("%s has run for %s and is still busy: %s%s (job pid %d).", jobName(p, host),
		slots.Took(int64(p.Value)*60), short(p.Command, 80), inDir(p.Dir), p.Pid)
}

func minutes(n int) string {
	if n == 1 {
		return "1 minute"
	}
	return strconv.Itoa(n) + " minutes"
}

func inDir(dir string) string {
	if dir == "" {
		return ""
	}
	return " in " + dir
}

func clearedText(p Problem, host string, now int64, value float64) string {
	after := slots.Took(now - p.Since)
	switch p.Measure {
	case "load":
		return fmt.Sprintf("Load on %s is back under %s: %s now, after %s.", host, one(p.Limit), one(value), after)
	case "io":
		return fmt.Sprintf("%s waits on its disk %s%% of the time now, under %s%%, after %s.", host, whole(value), one(p.Limit), after)
	case "disk":
		return fmt.Sprintf("%s has %s%% free again on the disk of %s, after %s.", host, one(value), p.Path, after)
	}
	return fmt.Sprintf("%s has ended, %s after it started: %s (job pid %d).", jobName(p, host), slots.Took(now-p.Started),
		short(p.Command, 80), p.Pid)
}

// num is a number for an event's JSON, with one decimal at most.
func num(v float64) json.Number { return json.Number(one(v)) }

// more is an event's own fields.
func (c change) more(host string) *jsontext.Object {
	p := c.p
	var o jsontext.Object
	o.Set("machine", host)
	o.Set("measure", p.Measure)
	o.Set("level", p.Level)
	value := p.Value
	if c.kind == "health-cleared" {
		value = c.now
	}
	o.Set("value", num(value))
	o.Set("limit", num(p.Limit))
	if p.Minutes > 0 {
		o.Set("minutes", p.Minutes)
	}
	if p.Measure == "load" || p.Measure == "io" {
		top := []any{}
		for _, w := range p.Top {
			var one jsontext.Object
			one.Set("lane", w.Lane)
			one.Set("pid", w.Pid)
			one.Set("command", w.Command)
			one.Set("dir", w.Dir)
			one.Set("share", num(w.Share))
			top = append(top, &one)
		}
		o.Set("top", top)
	}
	if p.Path != "" {
		o.Set("path", p.Path)
	}
	if p.Measure == "long" {
		o.Set("lane", p.Lane)
		o.Set("pid", p.Pid)
		o.Set("command", p.Command)
		o.Set("dir", p.Dir)
	}
	return &o
}
