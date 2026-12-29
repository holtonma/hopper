package train

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/proc"
)

// pathClock is the time of depart's shell part: `date +%s` for now and `sleep N` for a pause, both from PATH. Depart
// is shell after its merge until #346, and the part of it here must count waits as that part does, also when
// a test puts its own date and sleep first on PATH (fake_clock in test/integration/train_depart.bats, #187).
// It is only for what the shell timed with now and sleep: the waits, their pauses and the epochs written for
// them. Locks, the gate's window and the times written as text use the real clock, as they did before.
// It goes with the rest of depart's shell (#346).
func pathClock() clock.Clock {
	return clock.Clock{Now: pathNow, Sleep: pathSleep}
}

// pathNow is `date +%s`, or the real time when that doesn't answer with a number.
func pathNow() time.Time {
	out, err := proc.Run(context.Background(), proc.Cmd{Name: "date", Args: []string{"+%s"}, Timeout: 10 * time.Second})
	if err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
			return time.Unix(n, 0)
		}
	}
	return time.Now()
}

// pathSleep is `sleep N`, N in whole seconds as the shell gave them. A cancelled ctx ends it.
func pathSleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	seconds := int64(d / time.Second)
	if _, err := proc.Run(ctx, proc.Cmd{Name: "sleep", Args: []string{strconv.FormatInt(seconds, 10)}, Timeout: d + time.Minute}); err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if errors.Is(err, proc.ErrTimeout) {
			return err
		}
	}
	return nil // as in the shell, a sleep that fails is a pause that is over
}
