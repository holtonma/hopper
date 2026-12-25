package health

import (
	"fmt"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/slots"
)

// status is hopper health: the machine now, the problems that are open, and the build slots. It writes nothing.
func status(env run.Env, asJSON bool) int {
	c, l, now, err := setup(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	dir, err := folder(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	st := load(env, dir)
	s, ps := measure(env, c, l, now)
	var top []Who
	if ps.OK {
		jobs, outside := group(ps.List, l.Agents)
		if r, ok := since(st.Procs, now, ps.Uptime); ok {
			top = r.top(jobs, outside, false)
		}
	}
	slotStatus, slotErr := slots.Read(env)
	v := view{host: host(), now: now, s: s, st: st, l: l, top: top, slots: slotStatus, slotErr: slotErr}
	var out string
	if asJSON {
		out = jsontext.Indent(v.json()) + "\n"
	} else {
		out = v.text()
	}
	if _, err := env.Stdout.Write([]byte(out)); err != nil {
		return env.Fail(run.Error, "can't print the machine's health.")
	}
	return run.OK
}

type view struct {
	host    string
	now     int64
	s       Sample
	st      State
	l       Limits
	top     []Who
	slots   slots.Status
	slotErr error
}

// lastCheck says when the last check ran, when that isn't within the last few minutes.
func (v view) lastCheck() string {
	checked := v.st.Checked()
	switch {
	case checked == 0:
		return "The health check has never run here, so nothing tells the desk about problems; hopper health install runs it every minute."
	case v.now-checked > staleCheck:
		return "The health check last ran " + slots.Took(v.now-checked) + " ago; hopper health install runs it every minute."
	}
	return ""
}

func optional(v *float64) any {
	if v == nil {
		return nil
	}
	return num(*v)
}

func (v view) json() *jsontext.Object {
	var o jsontext.Object
	o.Set("machine", v.host)
	o.Set("time", v.now)
	if checked := v.st.Checked(); checked > 0 {
		o.Set("checked", checked)
	} else {
		o.Set("checked", nil)
	}
	o.Set("threads", v.s.Threads)
	o.Set("load", optional(v.s.Load))
	o.Set("load_limit", num(v.l.Load*float64(v.s.Threads)))
	var pressure jsontext.Object
	pressure.Set("io", optional(v.s.IO))
	pressure.Set("cpu", optional(v.s.CPU))
	pressure.Set("memory", optional(v.s.Memory))
	o.Set("pressure", &pressure)
	disks := []any{}
	for _, d := range v.s.Disks {
		var one jsontext.Object
		one.Set("path", d.Path)
		one.Set("found", d.Found)
		if d.Found {
			one.Set("free", num(d.Free))
		}
		disks = append(disks, &one)
	}
	o.Set("disks", disks)
	problems := []any{}
	for _, p := range v.st.Open {
		one := change{kind: "health", p: p}.more(v.host)
		one.Delete("machine")
		one.Set("since", p.Since)
		problems = append(problems, one)
	}
	o.Set("problems", problems)
	top := []any{}
	for _, w := range v.top {
		var one jsontext.Object
		one.Set("lane", w.Lane)
		one.Set("pid", w.Pid)
		one.Set("command", w.Command)
		one.Set("dir", w.Dir)
		one.Set("share", num(w.Share))
		top = append(top, &one)
	}
	o.Set("top", top)
	var limits jsontext.Object
	limits.Set("load", num(v.l.Load))
	limits.Set("load_minutes", v.l.LoadMinutes)
	limits.Set("io", num(v.l.IO))
	limits.Set("io_minutes", v.l.IOMinutes)
	limits.Set("disk_warn", num(v.l.DiskWarn))
	limits.Set("disk_urgent", num(v.l.DiskUrgent))
	limits.Set("long_minutes", v.l.LongMinutes)
	o.Set("limits", &limits)
	if v.slotErr != nil {
		o.Set("slots", nil)
	} else {
		o.Set("slots", v.slots.JSON())
	}
	return &o
}

func measured(v *float64, unit string) string {
	if v == nil {
		return "not measured here"
	}
	return one(*v) + unit
}

func (v view) text() string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("Health of %s:", v.host)
	line("  Load: %s on %d threads (a problem over %s for %s)", measured(v.s.Load, ""), v.s.Threads,
		one(v.l.Load*float64(v.s.Threads)), minutes(v.l.LoadMinutes))
	line("  Waiting on the disk: %s (a problem over %s%% for %s); on CPU: %s; on memory: %s",
		measured(v.s.IO, "%"), one(v.l.IO), minutes(v.l.IOMinutes), measured(v.s.CPU, "%"), measured(v.s.Memory, "%"))
	var disks []string
	for _, d := range v.s.Disks {
		if d.Found {
			disks = append(disks, one(d.Free)+"% "+d.Path)
		} else {
			disks = append(disks, d.Path+" not found")
		}
	}
	line("  Free space: %s (warn under %s%%, urgent under %s%%)", strings.Join(disks, ", "), one(v.l.DiskWarn), one(v.l.DiskUrgent))
	if len(v.top) > 0 {
		line("  Most CPU since the last check: %s", labels(v.top))
	}
	if len(v.st.Open) == 0 {
		line("No problems are open.")
	} else {
		line("Problems:")
		for _, p := range v.st.Open {
			line("  %s, for %s: %s", p.Measure, slots.Took(v.now-p.Since), startedText(p, v.host))
		}
	}
	if last := v.lastCheck(); last != "" {
		line("%s", last)
	}
	if v.slotErr != nil {
		line("Build slots: %s.", v.slotErr.Error())
	} else {
		b.WriteString(v.slots.Text())
	}
	return b.String()
}
