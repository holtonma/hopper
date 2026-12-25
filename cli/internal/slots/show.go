package slots

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// JSON is the slots and the line as hopper slot status --json prints them.
func (s Status) JSON() *jsontext.Object {
	var o jsontext.Object
	o.Set("limit", s.Limit)
	o.Set("in_use", s.InUse())
	list := []any{}
	for _, slot := range s.Slots {
		var one jsontext.Object
		one.Set("slot", slot.N)
		one.Set("free", slot.Free)
		if slot.Holder != nil {
			record(&one, *slot.Holder, s.Now)
		}
		list = append(list, &one)
	}
	o.Set("slots", list)
	waiting := []any{}
	for i, w := range s.Waiting {
		var one jsontext.Object
		one.Set("place", i+1)
		record(&one, w, s.Now)
		waiting = append(waiting, &one)
	}
	o.Set("waiting", waiting)
	return &o
}

func record(o *jsontext.Object, r Record, now int64) {
	o.Set("pid", r.Pid)
	o.Set("who", r.Who)
	o.Set("train", r.Train)
	o.Set("command", r.Command)
	o.Set("dir", r.Dir)
	o.Set("since", r.Since)
	o.Set("seconds", max(0, now-r.Since))
}

// Text is the slots and the line as hopper slot status prints them.
func (s Status) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Build slots: %d of %d in use, %d waiting.\n", s.InUse(), s.Limit, len(s.Waiting))
	for _, slot := range s.Slots {
		switch {
		case slot.Free:
			fmt.Fprintf(&b, "  slot %d  free\n", slot.N)
		case slot.Holder == nil:
			fmt.Fprintf(&b, "  slot %d  held\n", slot.N)
		default:
			fmt.Fprintf(&b, "  slot %d  %s\n", slot.N, line(*slot.Holder, s.Now))
		}
	}
	if len(s.Waiting) > 0 {
		b.WriteString("Waiting:\n")
		for i, w := range s.Waiting {
			fmt.Fprintf(&b, "  %d. %s\n", i+1, line(w, s.Now))
		}
	}
	return b.String()
}

// line is a holder or a waiter on one line: who, for how long, what, where.
func line(r Record, now int64) string {
	who := r.Who
	if who == "" {
		who = "pid " + strconv.Itoa(r.Pid)
	}
	return fmt.Sprintf("%s  %s  %s  (%s)", who, Took(max(0, now-r.Since)), r.Command, r.Dir)
}

// Took is a number of seconds, as 45s, 12m or 2h05m. A clock that stepped back makes no time negative: 0s.
func Took(seconds int64) string {
	seconds = max(0, seconds)
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%dh%02dm", seconds/3600, seconds%3600/60)
}
