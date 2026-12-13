package clock

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestNowIsWallClockTime(t *testing.T) {
	now := Real().Now()
	if now != now.Round(0) {
		t.Error("Now has a monotonic part, which stands still while a Mac sleeps")
	}
	if off := time.Since(now); off < -time.Minute || off > time.Minute {
		t.Errorf("Now is %s off", off)
	}
}

func TestSleep(t *testing.T) {
	if err := Real().Sleep(t.Context(), time.Millisecond); err != nil {
		t.Errorf("Sleep = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Real().Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("Sleep with a context that ended = %v", err)
	}
}
