package train

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// pathClock asks date and sleep on PATH, as the shell did, so that the bats tests' fake_clock (#187) holds.
func TestPathClock(t *testing.T) {
	b := newBox(t)
	b.write("bin/date", "#!/bin/sh\necho 1799229600\n")
	b.write("bin/sleep", "#!/bin/sh\necho \"$*\" >>slept\n")
	c := pathClock()
	if got := c.Now(); !got.Equal(time.Unix(1799229600, 0)) {
		t.Errorf("now is %v", got)
	}
	if err := c.Sleep(t.Context(), 3500*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile("slept"); err != nil || string(text) != "3\n" {
		t.Errorf("slept %q, %v", text, err)
	}
	// A date that doesn't answer with a number is the real time; a sleep that fails is a pause that is over.
	b.write("bin/date", "#!/bin/sh\necho Wed\n")
	b.write("bin/sleep", "#!/bin/sh\nexit 1\n")
	if got := c.Now(); time.Since(got) > time.Minute {
		t.Errorf("now is %v", got)
	}
	if err := c.Sleep(t.Context(), time.Second); err != nil {
		t.Errorf("a failed sleep: %v", err)
	}
	why := errors.New("why")
	stopped, cancel := context.WithCancelCause(t.Context())
	cancel(why)
	if err := c.Sleep(stopped, time.Second); !errors.Is(err, why) {
		t.Errorf("stopped: %v", err)
	}
	// Cut off while it sleeps.
	b.write("bin/sleep", "#!/bin/sh\nexec /bin/sleep 30\n")
	soon, stop := context.WithCancelCause(t.Context())
	time.AfterFunc(100*time.Millisecond, func() { stop(why) })
	if err := c.Sleep(soon, time.Second); !errors.Is(err, why) {
		t.Errorf("cut off: %v", err)
	}
}
