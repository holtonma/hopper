//go:build linux || darwin

package term

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/screens"
)

// fakeTTY stands in for the terminal's ioctls: it keeps the settings that were set, and their history.
type fakeTTY struct {
	now    settings
	set    []settings
	getErr error
	setErr error
}

func useFake(t *testing.T, f *fakeTTY) {
	t.Helper()
	get, set, size := getAttr, setAttr, winSize
	t.Cleanup(func() { getAttr, setAttr, winSize = get, set, size })
	getAttr = func(_ uintptr, s *settings) error {
		if f.getErr != nil {
			return f.getErr
		}
		*s = f.now
		return nil
	}
	setAttr = func(_ uintptr, s *settings) error {
		if f.setErr != nil {
			return f.setErr
		}
		f.now = *s
		f.set = append(f.set, *s)
		return nil
	}
	winSize = func(uintptr) (int, int, error) { return 80, 24, nil }
}

// screenFile is a file that stands for the screen, and what was written to it.
func screenFile(t *testing.T) (*os.File, func() string) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "screen"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f, func() string {
		text, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
}

func TestOpenAndRestore(t *testing.T) {
	fake := &fakeTTY{}
	fake.now.Lflag = 0xffff
	fake.now.Iflag = 0xffff
	saved := fake.now
	useFake(t, fake)
	out, written := screenFile(t)
	tty, err := Open(os.Stdin, out, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.set) != 1 || !raw(fake.set[0]) {
		t.Fatalf("Open set %+v, want raw settings", fake.set)
	}
	if !IsTerminal(out) {
		t.Error("IsTerminal is false")
	}
	if w, h, err := tty.Size(); w != 80 || h != 24 || err != nil {
		t.Errorf("Size = %d, %d, %v", w, h, err)
	}
	tty.Restore()
	tty.Restore()
	if len(fake.set) != 2 || fake.now != saved {
		t.Errorf("Restore set %d times, settings %+v, want them as they were", len(fake.set)-1, fake.now)
	}
	if got := written(); got != altScreen+hideCursor+clearAll+resetStyle+showCursor+mainScreen {
		t.Errorf("wrote %q", got)
	}
}

// A panic in the board, or a signal that ends its context, still runs the deferred Restore.
func TestRestoreAfterAPanicAndASignal(t *testing.T) {
	for _, end := range []string{"panic", "signal"} {
		fake := &fakeTTY{}
		fake.now.Lflag = 0x1234
		useFake(t, fake)
		out, _ := screenFile(t)
		func() {
			defer func() { _ = recover() }()
			tty, err := Open(os.Stdin, out, false)
			if err != nil {
				t.Fatal(err)
			}
			defer tty.Restore()
			ctx, cancel := context.WithCancel(t.Context())
			if end == "panic" {
				panic("the board broke")
			}
			cancel() // as signal.NotifyContext does
			<-ctx.Done()
		}()
		if fake.now.Lflag != 0x1234 {
			t.Errorf("after a %s the settings are %+v", end, fake.now)
		}
	}
}

const vmin, vtime = syscall.VMIN, syscall.VTIME

func raw(s settings) bool {
	return s.Lflag&0xffff != 0xffff && s.Cc[vmin] == 1 && s.Cc[vtime] == 0
}

func TestOpenFails(t *testing.T) {
	out, _ := screenFile(t)
	useFake(t, &fakeTTY{getErr: errors.New("not a tty")})
	if _, err := Open(os.Stdin, out, false); err == nil || IsTerminal(out) {
		t.Error("Open without a terminal works")
	}
	useFake(t, &fakeTTY{setErr: errors.New("no")})
	if _, err := Open(os.Stdin, out, false); err == nil {
		t.Error("Open that can't set the settings works")
	}
	fake := &fakeTTY{}
	useFake(t, fake)
	closed, _ := screenFile(t)
	_ = closed.Close()
	if _, err := Open(os.Stdin, closed, false); err == nil || len(fake.set) != 2 {
		t.Errorf("Open that can't write: %v, settings set %d times, want back as they were", err, len(fake.set))
	}
	winSize = func(uintptr) (int, int, error) { return 0, 0, nil }
	if _, _, err := (&Terminal{}).Size(); err == nil {
		t.Error("a size of 0 is no error")
	}
}

func TestDraw(t *testing.T) {
	out, written := screenFile(t)
	tty := &Terminal{out: out, color: true}
	frame := screens.Frame{Lines: []string{"title", "> one", "keys"}, Styles: []screens.Style{screens.Heading, screens.Selected, screens.Dim}}
	if err := tty.Draw(frame); err != nil {
		t.Fatal(err)
	}
	first := written()
	want := clearAll + "\x1b[1;1H" + clearLine + "\x1b[1mtitle\x1b[0m\x1b[2;1H" + clearLine + "\x1b[7m> one\x1b[0m\x1b[3;1H" + clearLine + "\x1b[2mkeys\x1b[0m"
	if first != want {
		t.Errorf("first frame %q, want %q", first, want)
	}
	frame.Lines[1] = "> two"
	frame.Styles[1] = screens.Alert
	if err := tty.Draw(frame); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimPrefix(written(), first); got != "\x1b[2;1H"+clearLine+"\x1b[1;31m> two\x1b[0m" {
		t.Errorf("second frame %q: only the line that changed", got)
	}
	if err := tty.Draw(frame); err != nil || len(written()) != len(first)+len("\x1b[2;1H"+clearLine+"\x1b[1;31m> two\x1b[0m") {
		t.Error("the same frame again wrote something")
	}
	tty.Forget()
	plain := &Terminal{out: out}
	before := len(written())
	if err := plain.Draw(screens.Frame{Lines: []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	if got := written()[before:]; got != clearAll+"\x1b[1;1H"+clearLine+"a\x1b[2;1H"+clearLine+"b" {
		t.Errorf("without color %q", got)
	}
	_ = out.Close()
	if err := plain.Draw(screens.Frame{Lines: []string{"c"}}); err == nil {
		t.Error("drawing on a closed screen is no error")
	}
}

func TestColor(t *testing.T) {
	for env, want := range map[string]bool{"TERM=xterm": true, "TERM=dumb": false, "": false, "TERM=xterm NO_COLOR=1": false} {
		got := Color(func(name string) string {
			for pair := range strings.FieldsSeq(env) {
				if k, v, _ := strings.Cut(pair, "="); k == name {
					return v
				}
			}
			return ""
		})
		if got != want {
			t.Errorf("Color with %q = %v", env, got)
		}
	}
}

func TestDecode(t *testing.T) {
	key := func(n screens.KeyName) screens.Key { return screens.Key{Name: n} }
	for _, tt := range []struct {
		in    string
		force bool
		want  screens.Key
		n     int
		ok    bool
	}{
		{"\x1b[A", false, key(screens.KeyUp), 3, true},
		{"\x1b[B", false, key(screens.KeyDown), 3, true},
		{"\x1bOA", false, key(screens.KeyUp), 3, true},
		{"\x1bOH", false, key(screens.KeyHome), 3, true},
		{"\x1b[5~", false, key(screens.KeyPageUp), 4, true},
		{"\x1b[6~", false, key(screens.KeyPageDown), 4, true},
		{"\x1b[1~", false, key(screens.KeyHome), 4, true},
		{"\x1b[4~", false, key(screens.KeyEnd), 4, true},
		{"\x1b[F", false, key(screens.KeyEnd), 3, true},
		{"\x1b[1;5A", false, key(screens.KeyUp), 6, true},
		{"\x1b[2~", false, key(0), 4, false},
		{"\x1b[", false, key(screens.KeyEsc), 0, false},
		{"\x1b[", true, key(screens.KeyEsc), 1, true},
		{"\x1bO", false, key(screens.KeyEsc), 0, false},
		{"\x1bO", true, key(screens.KeyEsc), 1, true},
		{"\x1b", false, key(screens.KeyEsc), 0, false},
		{"\x1b", true, key(screens.KeyEsc), 1, true},
		{"\x1bq", false, key(screens.KeyEsc), 1, true},
		{"\x03", false, key(screens.KeyCtrlC), 1, true},
		{"\r", false, key(screens.KeyEnter), 1, true},
		{"\n", false, key(screens.KeyEnter), 1, true},
		{"\x7f", false, key(screens.KeyBackspace), 1, true},
		{"\x08", false, key(screens.KeyBackspace), 1, true},
		{"\x01", false, key(0), 1, false},
		{"q", false, screens.Key{Rune: 'q'}, 1, true},
		{"é", false, screens.Key{Rune: 'é'}, 2, true},
		{"\xc3", false, key(0), 0, false},
		{"\xc3", true, key(0), 1, false},
	} {
		k, n, ok := decode([]byte(tt.in), tt.force)
		if n != tt.n || ok != tt.ok || (ok && k != tt.want) {
			t.Errorf("decode(%q, %v) = %v, %d, %v; want %v, %d, %v", tt.in, tt.force, k, n, ok, tt.want, tt.n, tt.ok)
		}
	}
}

// waits is a clock whose waits end only when the test ends one. Each wait is handed to the test, with its
// context, so the test ends the one Keys is waiting on now. A shared channel that any wait could take was a
// race (#377): a wait from a round that had ended, scheduled late, could take the test's one signal, and the
// wait that mattered never ended.
type waits chan wait

type wait struct {
	ctx context.Context
	end chan struct{}
}

func newWaits() waits { return make(waits, 64) }

func (w waits) clock() clock.Clock {
	return clock.Clock{Now: time.Now, Sleep: func(ctx context.Context, _ time.Duration) error {
		one := wait{ctx, make(chan struct{})}
		select {
		case w <- one:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-one.end:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
}

// next is the next wait that is still running, after the ones whose rounds have ended.
func (w waits) next(t *testing.T) wait {
	t.Helper()
	for {
		select {
		case one := <-w:
			if one.ctx.Err() == nil {
				return one
			}
		case <-time.After(time.Minute):
			t.Fatal("Keys never waited")
		}
	}
}

func TestKeys(t *testing.T) {
	r, w := io.Pipe()
	clk := newWaits()
	keys := Keys(t.Context(), r, clk.clock())
	next := func() screens.Key {
		t.Helper()
		select {
		case k := <-keys:
			return k
		case <-time.After(time.Minute): // only reached when a key is lost: nothing here waits on time
			t.Fatal("no key")
		}
		return screens.Key{}
	}
	write := func(s string) {
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	write("j\x1b[")
	if k := next(); k.Rune != 'j' {
		t.Errorf("got %v", k)
	}
	stale := clk.next(t) // the wait for the rest of ESC [
	write("B")           // an arrow split over two reads
	if k := next(); k.Name != screens.KeyDown {
		t.Errorf("got %v, want Down", k)
	}
	if stale.ctx.Err() == nil {
		t.Error("the wait for ESC [ still runs after its round ended")
	}
	close(stale.end) // a wait of an ended round that ends late changes nothing
	write("\x1b")    // Esc alone: only the wait ends it
	close(clk.next(t).end)
	if k := next(); k.Name != screens.KeyEsc {
		t.Errorf("got %v, want Esc", k)
	}
	write("\x01q")
	if k := next(); k.Rune != 'q' {
		t.Errorf("got %v: a control key it doesn't know is skipped", k)
	}
	write("\x1b")
	_ = w.Close() // the end of input lets what is left through
	if k := next(); k.Name != screens.KeyEsc {
		t.Errorf("got %v at the end", k)
	}
	if _, open := <-keys; open {
		t.Error("keys stay open after the input ended")
	}
}

// A wait from an ended round that ends late, even right as the next round's bytes come, never makes a key of
// its own nor loses one: Keys listens only to the wait of the round it is in.
func TestKeysIgnoreAnEndedWait(t *testing.T) {
	r, w := io.Pipe()
	clk := newWaits()
	keys := Keys(t.Context(), r, clk.clock())
	var got []screens.Key
	done := make(chan struct{})
	go func() {
		defer close(done)
		for k := range keys {
			got = append(got, k)
		}
	}()
	for range 50 {
		if _, err := w.Write([]byte("\x1b[")); err != nil {
			t.Fatal(err)
		}
		one := clk.next(t)
		go close(one.end) // races the next write on purpose
		if _, err := w.Write([]byte("A")); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Close()
	<-done
	// Each round is Up, or, when the wait ended first, Esc then '[' and 'A' as typed: no byte is lost.
	text := ""
	for _, k := range got {
		switch {
		case k.Name == screens.KeyUp:
			text += "^"
		case k.Name == screens.KeyEsc:
			text += "E"
		case k.Name == screens.KeyRune:
			text += string(k.Rune)
		}
	}
	if strings.Count(text, "^")+strings.Count(text, "E[A") != 50 || strings.Trim(strings.ReplaceAll(text, "E[A", ""), "^") != "" {
		t.Errorf("got %q", text)
	}
}

func TestKeysStopWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	r, w := io.Pipe()
	keys := Keys(ctx, r, newWaits().clock())
	go func() { _, _ = w.Write([]byte("abc")) }()
	<-keys
	cancel()
	for range keys { // closed once the context ends
	}
	_ = w.Close()
}

func TestAfter(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := after(ctx, clock.Real(), time.Millisecond)
	<-done
	cancel()
	never := after(ctx, clock.Real(), time.Hour)
	select {
	case <-never:
		t.Error("a wait whose context ended closed")
	case <-time.After(20 * time.Millisecond):
	}
}

// vt is the little of a terminal that drawing depends on: cursor moves, erasing, and the last column. A
// character written in the last column leaves the cursor on it, with the wrap still to come; an erase from the
// cursor then wipes that cell, as xterm and Rex do.
type vt struct {
	w, h, row, col int
	cells          [][]rune
}

func newVT(w, h int) *vt {
	v := &vt{w: w, h: h}
	for range h {
		v.cells = append(v.cells, []rune(strings.Repeat(" ", w)))
	}
	return v
}

func (v *vt) write(t *testing.T, s string) {
	t.Helper()
	for len(s) > 0 {
		if strings.HasPrefix(s, "\x1b[") {
			end := strings.IndexFunc(s[2:], func(r rune) bool { return r >= 0x40 && r <= 0x7e })
			params, final := s[2:2+end], s[2+end]
			s = s[3+end:]
			switch final {
			case 'H':
				var r, c int
				if _, err := fmt.Sscanf(params, "%d;%d", &r, &c); err != nil {
					t.Fatalf("CUP %q", params)
				}
				v.row, v.col = r-1, c-1
			case 'K':
				from := min(v.col, v.w-1)
				if params == "2" {
					from = 0
				}
				for i := from; i < v.w; i++ {
					v.cells[v.row][i] = ' '
				}
			case 'J':
				for r := range v.cells {
					v.cells[r] = []rune(strings.Repeat(" ", v.w))
				}
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		if v.col >= v.w { // the wrap that was still to come
			v.row, v.col = min(v.row+1, v.h-1), 0
		}
		v.cells[v.row][v.col] = r
		v.col++
	}
}

func (v *vt) lines() []string {
	var out []string
	for _, row := range v.cells {
		out = append(out, strings.TrimRight(string(row), " "))
	}
	return out
}

// A line as wide as the terminal keeps its last cell: it was cut before (#376).
func TestDrawFullWidthLines(t *testing.T) {
	for _, color := range []bool{false, true} {
		out, written := screenFile(t)
		tty := &Terminal{out: out, color: color}
		lines := []string{
			"hopper board" + strings.Repeat(" ", 42) + "board read 16:12, just now",
			strings.Repeat(" ", 38) + "train        lanes ready doing review  you",
			"short",
		}
		frame := screens.Frame{Lines: lines, Styles: []screens.Style{screens.Heading, screens.Dim, screens.Plain}}
		if err := tty.Draw(frame); err != nil {
			t.Fatal(err)
		}
		frame.Lines = []string{lines[0], lines[1], "changed, and as wide as the terminal" + strings.Repeat(".", 44)}
		if err := tty.Draw(frame); err != nil {
			t.Fatal(err)
		}
		v := newVT(80, 3)
		v.write(t, written())
		if got := v.lines(); !slices.Equal(got, frame.Lines) {
			t.Errorf("color %v: the screen shows\n%s\nwant\n%s", color, strings.Join(got, "\n"), strings.Join(frame.Lines, "\n"))
		}
	}
}
