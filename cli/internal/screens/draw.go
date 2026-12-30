package screens

import (
	"fmt"
	"strconv"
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
	if a.address != "" {
		for _, text := range a.addressLines(w) {
			if len(f.Lines) < h {
				add(text, Plain)
			}
		}
		return a.pad(f, w, h)
	}
	title, keys := "hopper board", homeKeys
	switch a.screen {
	case needsScreen:
		title, keys = "Needs you", needsKeys
	case repoScreen:
		title, keys = a.repo, repoKeys
	case itemScreen:
		title, keys = a.item.Repo+"#"+strconv.Itoa(a.item.Number), itemKeys
	case issuesScreen:
		title, keys = a.repo+": open issues", issuesKeys
		if a.typing {
			keys = typingKeys
		}
	case labelScreen:
		title, keys = a.repo+": label filter", labelKeys
	}
	age := a.age()
	if a.screen == issuesScreen || a.screen == labelScreen {
		age = a.issuesAge()
	}
	fixed := ""
	if a.screen == issuesScreen && !a.help {
		fixed = a.issuesLine()
	}
	if a.help {
		title, age = "hopper board: keys", a.age()
	}
	add(header(title, age, w), Heading)
	// The alert, unless it would leave no line for the body.
	if alert := a.alert(); alert != "" && h-1-1-b2i(fixed != "")-1 >= 1 {
		add(alert, Alert)
	}
	if fixed != "" {
		add(fixed, Heading)
	}
	body := h - len(f.Lines) - 1
	a.page = max(1, body)
	a.settle() // the size decides what Home shows: the cursor stays on its line
	p := &a.places[a.screen]
	cursor := p.cursor
	var rows []row
	switch {
	case a.help:
		rows, cursor = a.helpRows(), -1
	case a.screen == needsScreen:
		rows = a.needsRows()
	case a.screen == repoScreen:
		rows = a.repoRows(w)
	case a.screen == itemScreen:
		rows, cursor = a.itemRows(w), -1
	case a.screen == issuesScreen:
		rows = a.issuesRows(w)
	case a.screen == labelScreen:
		rows = a.labelRows(w)
	default:
		rows = a.homeBody(w, body)
	}
	offset := &p.offset
	if a.help { // always from its top, and the screen under it keeps its place
		offset = new(int)
	}
	for _, r := range window(rows, cursor, body, offset) {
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

// addressLines are an address to copy when there is no browser: all of it, in pieces of the pane's width,
// then what to do, in the whole pane.
func (a *App) addressLines(w int) []string {
	lines := append(Pieces(a.address, w), "")
	return append(lines, Wrap("No browser here: copy this address. Any key goes back.", w)...)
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
	homeKeys   = "↑↓ move  Enter open  o browser  r refresh  ? help  q quit"
	needsKeys  = "↑↓ move  Enter open  o browser  Esc back  ? help  q quit"
	repoKeys   = "↑↓ move  Enter open  a issues  o browser  Esc back  r refresh  ? help  q quit"
	itemKeys   = "↑↓ scroll  o browser  Esc back  r refresh  ? help  q quit"
	issuesKeys = "↑↓ move  Enter open  / search  l label  o browser  Esc back  r refresh  ? help"
	typingKeys = "type to search  Enter open  Esc clear  ↑↓ move"
	labelKeys  = "↑↓ move  Enter pick  Esc back  ? help"
)

// footers are every screen's keys, for the test that they fit 80 columns.
var footers = []string{homeKeys, needsKeys, repoKeys, itemKeys, issuesKeys, typingKeys, labelKeys}

// header is the title on the left and the data's age on the right, when both fit.
func header(title, age string, w int) string {
	if Width(title)+2+Width(age) > w {
		return title
	}
	return Fit(title, w-Width(age)) + age
}

// window returns the rows that fit in body lines, with the cursor's row among them, and a line that says how
// many are left out above and below. offset is how far the screen is scrolled; it is kept in range.
func window(rows []row, cursor, body int, offset *int) []row {
	if body <= 0 {
		return nil
	}
	at := -1
	for i, r := range rows {
		if r.pick >= 0 && r.pick == cursor {
			at = i
		}
	}
	if len(rows) <= body {
		*offset = 0
		return rows
	}
	off := max(0, min(*offset, len(rows)-body+1))
	if body < 3 { // no room to say what is left out
		if at >= 0 {
			off = min(off, at)
			off = max(off, at-body+1)
		}
		off = min(off, len(rows)-body)
		*offset = off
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
	*offset = off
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
	age := "board read " + a.clock(a.snap.BoardReadAt) + ", " + ago(a.snap.BoardReadAt, a.Now)
	if a.reading && a.Now.Sub(a.snap.BoardReadAt) >= time.Minute {
		age += ", reading…"
	}
	return age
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
	if a.screen == itemScreen {
		if text := failed("the item", a.detailOf(a.item).source); text != "" {
			return text
		}
	}
	if a.screen == issuesScreen || a.screen == labelScreen {
		if text := failed("the issues", a.issuesOf(a.repo).source); text != "" {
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
