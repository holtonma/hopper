package term

import (
	"context"
	"io"
	"time"
	"unicode/utf8"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/screens"
)

// escWait is how long an ESC waits for the rest of a key's sequence before it counts as Esc itself.
const escWait = 30 * time.Millisecond

// Keys reads key presses from r until it ends or ctx does. A reader that blocks keeps its goroutine until it
// returns, which is the end of the program for a terminal.
func Keys(ctx context.Context, r io.Reader, clk clock.Clock) <-chan screens.Key {
	chunks := make(chan []byte)
	go func() {
		defer close(chunks)
		buf := make([]byte, 256)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				select {
				case chunks <- append([]byte(nil), buf[:n]...):
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	keys := make(chan screens.Key)
	go func() {
		defer close(keys)
		var pending []byte
		send := func(force bool) bool {
			for len(pending) > 0 {
				k, n, ok := decode(pending, force)
				if n == 0 {
					return true
				}
				pending = pending[n:]
				if !ok {
					continue
				}
				select {
				case keys <- k:
				case <-ctx.Done():
					return false
				}
			}
			return true
		}
		for {
			var waited <-chan struct{}
			wait, stopWait := context.WithCancel(ctx) // a wait ends with the round it is for
			if len(pending) > 0 {
				waited = after(wait, clk, escWait)
			}
			select {
			case chunk, open := <-chunks:
				stopWait()
				if !open {
					send(true)
					return
				}
				pending = append(pending, chunk...)
				if !send(false) {
					return
				}
			case <-waited:
				stopWait()
				if !send(true) {
					return
				}
			case <-ctx.Done():
				stopWait()
				return
			}
		}
	}()
	return keys
}

// after is closed once d has passed on the clock.
func after(ctx context.Context, clk clock.Clock, d time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		if clk.Sleep(ctx, d) == nil {
			close(done)
		}
	}()
	return done
}

// decode reads the first key of b. n is how many bytes it took: 0 when the key isn't complete yet, which
// force rules out. ok is false for bytes that are no key the board knows: they are skipped.
func decode(b []byte, force bool) (k screens.Key, n int, ok bool) {
	switch c := b[0]; {
	case c == 0x1b:
		return escape(b, force)
	case c == 0x03:
		return screens.Key{Name: screens.KeyCtrlC}, 1, true
	case c == '\r' || c == '\n':
		return screens.Key{Name: screens.KeyEnter}, 1, true
	case c == 0x7f || c == 0x08:
		return screens.Key{Name: screens.KeyBackspace}, 1, true
	case c < 0x20:
		return k, 1, false
	}
	if !force && !utf8.FullRune(b) {
		return k, 0, false
	}
	r, size := utf8.DecodeRune(b)
	if r == utf8.RuneError {
		return k, size, false
	}
	return screens.Key{Name: screens.KeyRune, Rune: r}, size, true
}

// escape reads a key that starts with ESC: an arrow and the like as CSI or SS3, or Esc itself.
func escape(b []byte, force bool) (screens.Key, int, bool) {
	esc := screens.Key{Name: screens.KeyEsc}
	if len(b) == 1 {
		if force {
			return esc, 1, true
		}
		return esc, 0, false
	}
	switch b[1] {
	case 'O': // SS3: ESC O A
		if len(b) < 3 {
			if force {
				return esc, 1, true
			}
			return esc, 0, false
		}
		k, known := final(b[2], "")
		return k, 3, known
	case '[': // CSI: ESC [ parameters final
		for i := 2; i < len(b); i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				k, known := final(b[i], string(b[2:i]))
				return k, i + 1, known
			}
		}
		if force {
			return esc, 1, true
		}
		return esc, 0, false
	}
	return esc, 1, true // Alt with a key: Esc, then the key
}

// final is the key of a sequence's last byte and its parameters.
func final(c byte, params string) (screens.Key, bool) {
	names := map[string]screens.KeyName{
		"A": screens.KeyUp, "B": screens.KeyDown, "H": screens.KeyHome, "F": screens.KeyEnd,
		"5~": screens.KeyPageUp, "6~": screens.KeyPageDown, "1~": screens.KeyHome, "7~": screens.KeyHome,
		"4~": screens.KeyEnd, "8~": screens.KeyEnd,
	}
	name, ok := names[params+string(c)]
	if !ok && (c == 'A' || c == 'B' || c == 'H' || c == 'F') {
		name, ok = names[string(c)] // with a modifier, as ESC [1;5A
	}
	return screens.Key{Name: name}, ok
}
