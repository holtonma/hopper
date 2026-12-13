// Package clock is the time, for code that tests run without waiting.
package clock

import (
	"context"
	"time"
)

// Clock tells the time and waits.
type Clock struct {
	// Now has no monotonic part, which stands still while a Mac sleeps.
	Now func() time.Time
	// Sleep waits, or returns ctx's error as soon as ctx ends.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Real returns the machine's clock.
func Real() Clock {
	return Clock{Now: func() time.Time { return time.Now().Round(0) }, Sleep: sleep}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
