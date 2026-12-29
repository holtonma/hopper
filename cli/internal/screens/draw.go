package screens

import (
	"fmt"
	"strings"
	"time"
)

// Style is how a line is meant to look. Without color every style looks the same, and the cursor's line
// still starts with ">".
type Style int

// The styles.
const (
	Plain Style = iota
	Heading
	Selected
	Alert
	Dim
)

// Frame is a screen: one line of text for each line of the pane, each at most as wide as the pane.
type Frame struct {
	Lines  []string
	Styles []Style
}

// The smallest pane the board draws in.
const (
	MinWidth  = 20
	MinHeight = 4
)

// row is a line of a screen's body; pick is its place among the lines the cursor can be on, or -1.
type row struct {
	text  string
	style Style
	pick  int
}

func line(text string, style Style) row { return row{text, style, -1} }

// Draw draws the open screen in a pane of w columns and h lines.
func (a *App) Draw(w, h int) Frame {
	var f Frame
	add := func(text string, style Style) {
		f.Lines = append(f.Lines, strings.TrimRight(Cut(text, w), " "))
		f.Styles = append(f.Styles, style)
	}
	if w < MinWidth || h < MinHeight {
		for _, text := range []string{"Make the pane bigger:", fmt.Sprintf("the board needs %d columns", MinWidth), fmt.Sprintf("and %d lines.", MinHeight)} {
			if len(f.Lines) < h {
				add(text, Plain)
			}
		}
		return a.pad(f, w, h)
	}
	title, rows, cursor, keys := "hopper board", []row(nil), a.homeCursor, homeKeys
	if a.screen == repoScreen {
		title, cursor, keys = a.repo, a.repoCursor, repoKeys
	}
	if a.help {
		title, cursor = "hopper board: keys", -1
	}
	add(header(title, a.age(), w), Heading)
	if alert := a.alert(); alert != "" {
		add(alert, Alert)
	}
	body := h - len(f.Lines) - 1
	a.page = body
	switch {
	case a.help:
		rows = a.helpRows()
	case a.screen == repoScreen:
		rows = a.repoRows(w)
	default:
		rows = a.homeBody(w, body)
	}
	shown := a.window
	if a.help { // always from its top, and the screen under it keeps its place
		shown = (&App{}).window
	}
	for _, r := range shown(rows, cursor, body) {
		text := r.text
		if r.pick >= 0 {
			mark := "  "
			if r.pick == cursor {
				mark = "> "
			}
			text = mark + text
		}
		style := r.style
		if r.pick >= 0 && r.pick == cursor {
			style = Selected
		}
		add(text, style)
	}
	for len(f.Lines) < h-1 {
		add("", Plain)
	}
	add(keys, Dim)
	return f
}

// pad fills the frame with empty lines to h.
func (a *App) pad(f Frame, w, h int) Frame {
	for len(f.Lines) < h {
		f.Lines = append(f.Lines, "")
		f.Styles = append(f.Styles, Plain)
	}
	return f
}

const (
	homeKeys = "↑↓ move  Enter open  r refresh  ? help  q quit"
	repoKeys = "↑↓ move  Esc back  r refresh  ? help  q quit"
)

// header is the title on the left and the data's age on the right, when both fit.
func header(title, age string, w int) string {
	if Width(title)+2+Width(age) > w {
		return title
	}
	return Fit(title, w-Width(age)) + age
}

// window returns the rows that fit in body lines, with the cursor's row among them, and a line that says how
// many are left out above and below.
func (a *App) window(rows []row, cursor, body int) []row {
	at := -1
	for i, r := range rows {
		if r.pick >= 0 && r.pick == cursor {
			at = i
		}
	}
	if len(rows) <= body {
		a.offset = 0
		return rows
	}
	off := max(0, min(a.offset, len(rows)-body+1))
	if body < 3 { // no room to say what is left out
		if at >= 0 {
			off = min(off, at)
			off = max(off, at-body+1)
		}
		off = min(off, len(rows)-body)
		a.offset = off
		return rows[off : off+body]
	}
	var room int
	var above, below bool
	for {
		above = off > 0
		room = body - b2i(above)
		below = off+room < len(rows)
		if below {
			room--
		}
		if at >= 0 && at < off {
			off--
			continue
		}
		if at >= 0 && at >= off+room {
			off++
			continue
		}
		break
	}
	a.offset = off
	var out []row
	if above {
		out = append(out, line(fmt.Sprintf("… %d more above", off), Dim))
	}
	out = append(out, rows[off:min(len(rows), off+room)]...)
	if below {
		out = append(out, line(fmt.Sprintf("… %d more below", len(rows)-off-room), Dim))
	}
	return out
}

// plural is "1 car" or "2 cars".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// age says when the board was read from GitHub.
func (a *App) age() string {
	if a.snap == nil || a.snap.BoardReadAt.IsZero() {
		return ""
	}
	return "board read " + a.clock(a.snap.BoardReadAt) + ", " + ago(a.snap.BoardReadAt, a.Now)
}

// clock is a time of day in the board's time zone.
func (a *App) clock(t time.Time) string {
	return t.In(a.Now.Location()).Format("15:04")
}

// ago is how long ago a time was, in words.
func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%d days ago", int(d/(24*time.Hour)))
}

// alert is the line that says what couldn't be loaded, or "".
func (a *App) alert() string {
	failed := func(what string, s source) string {
		if s.err == "" {
			return ""
		}
		before := "nothing yet"
		if !s.at.IsZero() {
			before = "what was read at " + a.clock(s.at)
		}
		return fmt.Sprintf("Couldn't read %s at %s: %s. Showing %s.", what, a.clock(s.errAt), s.err, before)
	}
	if text := failed("the map", a.snapSrc); text != "" {
		return text
	}
	if text := failed("the items", a.itemsSrc); text != "" {
		return text
	}
	if a.screen == repoScreen {
		if text := failed("the pull requests", a.pullsOf(a.repo).source); text != "" {
			return text
		}
	}
	if a.snap != nil && a.snap.BoardError != "" {
		read := "an older board"
		if !a.snap.BoardReadAt.IsZero() {
			read = "the board read at " + a.clock(a.snap.BoardReadAt)
		}
		return fmt.Sprintf("GitHub couldn't be read: %s. Showing %s.", a.snap.BoardError, read)
	}
	return ""
}
