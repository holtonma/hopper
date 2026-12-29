// Package term draws hopper board's frames in an ordinary terminal and reads its keys. It puts the terminal
// back as it was when the board ends, however it ends: Restore runs once, and the board calls it on a
// normal end, a panic and a signal.
package term

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/holtonma/hopper/cli/internal/screens"
)

// What the board writes to the terminal.
const (
	altScreen  = "\x1b[?1049h"
	mainScreen = "\x1b[?1049l"
	hideCursor = "\x1b[?25l"
	showCursor = "\x1b[?25h"
	resetStyle = "\x1b[0m"
	clearAll   = "\x1b[2J"
	clearLine  = "\x1b[2K" // the whole line
)

// IsTerminal says whether f is a terminal: only when the terminal's own ioctl answers.
func IsTerminal(f *os.File) bool {
	var s settings
	return getAttr(f.Fd(), &s) == nil
}

// Terminal is a terminal that the board draws in.
type Terminal struct {
	in    uintptr
	out   io.Writer
	outFd uintptr
	saved settings
	color bool
	once  sync.Once
	mu    sync.Mutex
	last  []string // what each line of the screen shows now, with its style
}

// Open makes in a raw terminal and switches out to the alternate screen, until Restore. color says whether
// styles may be drawn.
func Open(in, out *os.File, color bool) (*Terminal, error) {
	t := &Terminal{in: in.Fd(), out: out, outFd: out.Fd(), color: color}
	if err := getAttr(t.in, &t.saved); err != nil {
		return nil, fmt.Errorf("can't read the terminal's settings: %w", err)
	}
	raw := makeRaw(t.saved)
	if err := setAttr(t.in, &raw); err != nil {
		return nil, fmt.Errorf("can't change the terminal's settings: %w", err)
	}
	if _, err := io.WriteString(t.out, altScreen+hideCursor+clearAll); err != nil {
		t.Restore()
		return nil, fmt.Errorf("can't draw in the terminal: %w", err)
	}
	return t, nil
}

// Restore puts the terminal back as it was before Open: the cursor, the styles, the main screen and its
// settings. It does that once, however often it is called.
func (t *Terminal) Restore() {
	t.once.Do(func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		// There is nowhere left to say that this failed, and the settings must go back all the same.
		_, _ = io.WriteString(t.out, resetStyle+showCursor+mainScreen)
		_ = setAttr(t.in, &t.saved)
	})
}

// Size is the terminal's width and height.
func (t *Terminal) Size() (int, int, error) {
	w, h, err := winSize(t.outFd)
	if err != nil || w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("can't tell how big the terminal is: %v", err)
	}
	return w, h, nil
}

// Draw shows a frame, writing only the lines that changed since the last one.
func (t *Terminal) Draw(f screens.Frame) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b strings.Builder
	if len(f.Lines) != len(t.last) {
		b.WriteString(clearAll)
		t.last = make([]string, len(f.Lines))
		for i := range t.last {
			t.last[i] = "\x00" // no line looks like this, so every line is drawn
		}
	}
	for i, text := range f.Lines {
		style := screens.Plain
		if i < len(f.Styles) {
			style = f.Styles[i]
		}
		shown := t.styled(text, style)
		if shown == t.last[i] {
			continue
		}
		t.last[i] = shown
		// The line is cleared before it is written, never after: a line as wide as the terminal leaves the cursor
		// on its last cell, and an erase from there would wipe that cell.
		fmt.Fprintf(&b, "\x1b[%d;1H%s%s", i+1, clearLine, shown)
	}
	if b.Len() == 0 {
		return nil
	}
	_, err := io.WriteString(t.out, b.String())
	return err
}

// Forget makes the next Draw draw every line, as after something else wrote to the screen.
func (t *Terminal) Forget() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last = nil
}

// styled is a line with the escape sequences of its style, when styles may be drawn.
func (t *Terminal) styled(text string, style screens.Style) string {
	if !t.color {
		return text
	}
	switch style {
	case screens.Heading:
		return "\x1b[1m" + text + resetStyle
	case screens.Selected:
		return "\x1b[7m" + text + resetStyle
	case screens.Alert:
		return "\x1b[1;31m" + text + resetStyle
	case screens.Dim:
		return "\x1b[2m" + text + resetStyle
	}
	return text
}

// Color says whether styles may be drawn: not with NO_COLOR set, and not on a dumb or unknown terminal.
func Color(getenv func(string) string) bool {
	if getenv("NO_COLOR") != "" {
		return false
	}
	term := getenv("TERM")
	return term != "" && term != "dumb"
}
