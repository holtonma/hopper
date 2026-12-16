package slow

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

var titles = map[cause]string{
	forTrain:  "waiting for a train",
	forStart:  "departures stopped",
	forReview: "train assembled, before CI",
	forCI:     "train CI, until the merge",
	forDeploy: "merge, deploy and verify",
	forRework: "rework after a bump or revert",
	forOwner:  "waiting for the owner",
	forLimit:  "usage limits",
}

// JSON writes the report as one JSON document.
func (r Report) JSON(out io.Writer) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("couldn't print the report: %w", err)
	}
	return nil
}

// Text writes the report for a person.
func (r Report) Text(out io.Writer) error {
	var b strings.Builder
	where := "all repos"
	if r.Repo != nil {
		where = *r.Repo
	}
	fmt.Fprintf(&b, "What slowed things down: %s, %s to %s (UTC)\n", where, r.From.Format("2006-01-02 15:04"), r.To.Format("2006-01-02 15:04"))
	r.writeBiggest(&b)
	r.writeCauses(&b)
	r.writeWeeks(&b)
	r.writeTrains(&b)
	r.writeNotes(&b)
	if _, err := io.WriteString(out, b.String()); err != nil {
		return fmt.Errorf("couldn't print the report: %w", err)
	}
	return nil
}

func (r Report) writeBiggest(b *strings.Builder) {
	b.WriteString("\nThe biggest, in item-hours (five items that wait one hour are five)\n")
	if len(r.Biggest) == 0 {
		b.WriteString("  nothing waited\n")
	}
	for i, name := range r.Biggest {
		for _, c := range r.Causes {
			if c.Cause != name {
				continue
			}
			fmt.Fprintf(b, "  %d. %s: %.1f\n", i+1, titles[cause(name)], c.ItemHours)
			for _, why := range c.Reasons {
				fmt.Fprintf(b, "       %-20s %7.1f  (%s)\n", why.Reason, why.ItemHours, times(why.Times))
			}
			var items []string
			for _, it := range c.Items[:min(len(c.Items), 5)] {
				if it.ItemHours > 0 {
					items = append(items, fmt.Sprintf("%s %.1f", it.Item, it.ItemHours))
				}
			}
			if len(items) > 0 {
				fmt.Fprintf(b, "     most: %s\n", strings.Join(items, ", "))
			}
		}
	}
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}

func (r Report) writeCauses(b *strings.Builder) {
	fmt.Fprintf(b, "\n%-30s %10s %10s %11s %6s %6s %11s\n", "All causes", "item-hours", "before", "clock hours", "times", "items", "still open")
	for i, c := range r.Causes {
		fmt.Fprintf(b, "%-30s %10.1f %10.1f %11.1f %6d %6d %11d\n", titles[cause(c.Cause)],
			c.ItemHours, r.Previous.Causes[i].ItemHours, c.ClockHours, c.Times, len(c.Items), c.Open)
	}
	fmt.Fprintf(b, "Before is %s to %s", r.Previous.From.Format("2006-01-02 15:04"), r.Previous.To.Format("2006-01-02 15:04"))
	if !r.Previous.Covered {
		b.WriteString(", but the log began later, so it shows too little")
	}
	b.WriteString(".\n")
}

func (r Report) writeWeeks(b *strings.Builder) {
	fmt.Fprintf(b, "\n%-12s", "Item-hours")
	for _, c := range causes {
		fmt.Fprintf(b, " %8s", c)
	}
	fmt.Fprintf(b, " %10s\n", "conflicts")
	partial := false
	for _, w := range r.Weeks {
		mark := ""
		if w.Partial {
			mark, partial = "*", true
		}
		fmt.Fprintf(b, "%-12s", w.Week+mark)
		for _, c := range causes {
			fmt.Fprintf(b, " %8.1f", w.ItemHours[string(c)])
		}
		fmt.Fprintf(b, " %10s\n", w.Collisions.short())
	}
	if partial {
		b.WriteString("* only part of this week is in the report\n")
	}
}

func (c Collisions) short() string {
	return fmt.Sprintf("%d/%d", c.Bumps, c.InReview)
}

func (r Report) writeTrains(b *strings.Builder) {
	t := r.Trains
	fmt.Fprintf(b, "\nTrains: %d assembled, %d shipped, %d reverted, %d revert failed, %d abandoned%s\n",
		t.Assembled, t.Shipped, t.Reverted, t.RevertFailed, t.Abandoned, list(t.AbandonedWhy))
	fmt.Fprintf(b, "  cars held up by an abandoned train that wasn't their fault: %d\n", t.CarsHeldUp)
	fmt.Fprintf(b, "  assemblies that made no train: %d%s\n", t.NoTrain, list(t.NoTrainReason))
	fmt.Fprintf(b, "Conflicts with the default branch: %d cars sent back, for %d times an item went In review", r.Collisions.Bumps, r.Collisions.InReview)
	if r.Collisions.Rate != nil {
		fmt.Fprintf(b, " (%.2f each)", *r.Collisions.Rate)
	}
	b.WriteByte('\n')
}

func list(all []Count) string {
	if len(all) == 0 {
		return ""
	}
	var parts []string
	for _, why := range all {
		parts = append(parts, fmt.Sprintf("%s %d", why.Reason, why.Times))
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func (r Report) writeNotes(b *strings.Builder) {
	b.WriteString(`
Notes
- Still open: the log shows no end, for example after a merge by hand. Their hours aren't counted.
- Before CI and train CI include waits for a closed deploy window or a spent budget, which have no event.
- Usage limits are those hopper saw: a paused session counts as one item, beside what its item waits for.
  Limits that rex-pair waits out itself aren't in the log.
`)
	if r.ReasonsFromText > 0 {
		fmt.Fprintf(b, "- %d reasons were worked out from the events' text, so they are approximate.\n", r.ReasonsFromText)
	}
	if r.Skipped > 0 {
		fmt.Fprintf(b, "- %s The hours may be off.\n", r.LeftOut())
	}
}

// LeftOut is the sentence on the lines that Skipped counts.
func (r Report) LeftOut() string {
	return fmt.Sprintf("%d lines of the log were left out: they are damaged, or their time can't be read or is in the future.", r.Skipped)
}
