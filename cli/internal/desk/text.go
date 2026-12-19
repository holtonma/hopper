package desk

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

var control = regexp.MustCompile(`\p{Cc}`)

// plain returns v with a space for each control character in its texts: a title can't send any to the terminal.
func plain(v any) any {
	switch v := v.(type) {
	case string:
		return control.ReplaceAllString(v, " ")
	case []any:
		all := []any{}
		for _, one := range v {
			all = append(all, plain(one))
		}
		return all
	case *jsontext.Object:
		var o jsontext.Object
		for _, key := range v.Keys() {
			o.Set(key, plain(v.Get(key)))
		}
		return &o
	}
	return v
}

// show is a field as a text, or otherwise when it has none.
func show(o *jsontext.Object, key, otherwise string) string {
	return jsontext.Text(or(o.Get(key), otherwise))
}

// when is a field between two texts, or "" when it has none.
func when(o *jsontext.Object, before, key, after string) string {
	if v := o.Get(key); jsontext.Given(v) {
		return before + jsontext.Text(v) + after
	}
	return ""
}

// page is the brief as text.
type page struct{ strings.Builder }

func (p *page) line(parts ...string) { p.WriteString(strings.Join(parts, "") + "\n") }

// section prints a list under its head, or that there is none.
func (p *page) section(head string, list []*jsontext.Object, line func(*jsontext.Object) string) {
	p.line("  ", head)
	if len(list) == 0 {
		p.line("    none")
	}
	for _, one := range list {
		p.line("    ", line(one))
	}
}

// items prints a list under its head, and nothing when there is none.
func (p *page) items(head string, list []*jsontext.Object, line func(*jsontext.Object) string) {
	if len(list) > 0 {
		p.section(head, list, line)
	}
}

func briefText(brief *jsontext.Object) string {
	brief = plain(brief).(*jsontext.Object)
	var p page
	machines := objects(brief.Get("machines"))
	for _, m := range machines {
		p.machine(m)
	}
	for _, why := range []any{jsontext.Child(brief, "board").Get("error"), brief.Get("next_error")} {
		if jsontext.Given(why) {
			p.line("The board: ", jsontext.Text(why), "\n")
		}
	}
	for _, repo := range objects(brief.Get("repos")) {
		p.repo(repo)
	}
	from := jsontext.Child(machines[0], "cursor").Get("from")
	if jsontext.Given(machines[0].Get("error")) || from == nil {
		p.line("Where to go on in the events log isn't known.")
	} else {
		p.line("Go on from event ", jsontext.Text(from), ". This brief is from ", show(brief, "generated_at", ""), ".")
	}
	return p.String()
}

func (p *page) repo(repo *jsontext.Object) {
	needs, waiting := objects(repo.Get("needs_you")), objects(repo.Get("waiting"))
	p.line(fmt.Sprintf("%s: %d need you, %d waiting, %s in review", show(repo, "repo", ""), len(needs), len(waiting), jsontext.Text(repo.Get("in_review"))))
	item := func(i *jsontext.Object, last string) string {
		return show(i, "ref", "") + "  " + show(i, "title", "") + "  " + last
	}
	p.items("Needs you", needs, func(i *jsontext.Object) string { return item(i, show(i, "url", "")) })
	p.items("Next", objects(repo.Get("next")), func(i *jsontext.Object) string { return item(i, "("+show(i, "why", "")+")") })
	p.items("Waiting", waiting, func(i *jsontext.Object) string {
		var blockers []string
		list, _ := i.Get("for").([]any)
		for _, ref := range list {
			blockers = append(blockers, jsontext.Text(ref))
		}
		return item(i, "(for "+strings.Join(blockers, ", ")+")")
	})
	p.line()
}

func (p *page) machine(m *jsontext.Object) {
	local := m.Get("local") == true
	here := ""
	if local {
		here = " (this machine)"
	}
	p.line(show(m, "name", ""), here, when(m, ": ", "error", ""))
	if m.Get("error") == nil {
		p.section("Trains", objects(m.Get("trains")), trainLine)
		p.section("Lanes", objects(m.Get("lanes")), laneLine)
		p.section("Conductors", objects(m.Get("conductors")), conductorLine)
		if why := m.Get("notes_error"); jsontext.Given(why) {
			p.line("  Notes\n    ", jsontext.Text(why))
		} else {
			p.items("Notes", objects(m.Get("notes")), func(n *jsontext.Object) string {
				return show(n, "n", "") + ". " + show(n, "text", "") + " (" + show(n, "at", "") + ")"
			})
		}
		cursor := jsontext.Child(m, "cursor")
		if why := cursor.Get("error"); jsontext.Given(why) {
			p.line("  Events: ", jsontext.Text(why))
		} else if !local {
			p.line("  Events: at ", jsontext.Text(cursor.Get("from")), " of ", jsontext.Text(cursor.Get("end")))
		}
	}
	p.line()
}

func trainLine(t *jsontext.Object) string {
	line := show(t, "repo", "") + ": "
	if why := t.Get("error"); jsontext.Given(why) {
		return line + jsontext.Text(why)
	}
	if stopped, ok := t.Get("stopped").(*jsontext.Object); ok {
		line += "STOPPED (" + show(stopped, "reason", "no reason given") + ")"
	} else {
		line += "running"
	}
	if window, ok := t.Get("window").(*jsontext.Object); ok {
		if window.Get("open") == true {
			line += ", window open"
		} else {
			line += ", window closed"
		}
	}
	if ready := t.Get("ready"); ready != nil {
		line += ", " + jsontext.Text(ready) + " ready"
	}
	if open, ok := t.Get("open_train").(*jsontext.Object); ok {
		line += ", train " + show(open, "id", "") + " at " + show(open, "phase", "?")
		if open.Get("hold") == true {
			line += ": don't merge by hand now"
		}
	} else {
		line += ", no open train"
	}
	if today := t.Get("today"); today != nil {
		line += ", " + jsontext.Text(today) + "/" + jsontext.Text(t.Get("budget")) + " today"
	}
	var recent []string
	for _, one := range objects(t.Get("recent")) {
		recent = append(recent, show(one, "id", "")+" "+result(one)+when(one, " ", "when", ""))
	}
	if len(recent) > 0 {
		line += "\n      last: " + strings.Join(recent, ", ")
	}
	return line
}

// result is how a train ended. The desk pushes a failed revert from this alone: what it means, and whether to
// push at all.
func result(t *jsontext.Object) string {
	mergeOnly := t.Get("merge_only") == true
	said := show(t, "status", "?")
	switch {
	case mergeOnly && said == "shipped":
		return "merged"
	case said == "revert-failed":
		if mergeOnly {
			said += " (merge-only)"
		}
		if t.Get("notify") != true {
			said += " (pushes off)"
		}
	}
	return said
}

func laneLine(l *jsontext.Object) string {
	return jsontext.Text(or(l.Get("lane"), l.Get("block"), "a lane")) + when(l, " (", "repo", ")") + ": " +
		show(l, "ref", "no item") + reviewText(l) + paneText(l)
}

func conductorLine(c *jsontext.Object) string {
	line, pane := show(c, "repo", "")+": ", paneText(c)
	if c.Get("registered") != true {
		line, pane = line+"no conductor registered, ", ""
	}
	if c.Get("train") == nil {
		line += "no open train"
	} else {
		line += "train " + show(c, "train", "") + " at " + show(c, "phase", "?")
	}
	return line + reviewText(c) + pane
}

func paneText(o *jsontext.Object) string {
	if !o.Has("pane") {
		return ""
	}
	pane, ok := o.Get("pane").(*jsontext.Object)
	if !ok {
		return ", no pane known"
	}
	text := ", pane " + show(pane, "state", "") + when(pane, " (usage limit until ", "paused_until", ")")
	if jsontext.Given(pane.Get("refresh")) {
		text += " (refresh waiting)"
	}
	return text
}

func reviewText(o *jsontext.Object) string {
	review, ok := o.Get("review").(*jsontext.Object)
	if !ok {
		return when(o, ", no review among the newest ", "review_limit", "")
	}
	kind := "review round"
	if review.Get("kind") == "audit" {
		kind = "audit"
	}
	return ", " + kind + " " + show(review, "n", "?") + " " + jsontext.Text(or(review.Get("verdict"), review.Get("outcome"), "?")) +
		when(review, " (", "reviewer", ")")
}
