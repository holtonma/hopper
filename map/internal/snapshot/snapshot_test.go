package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const address = "https://app.example.com/version"

const printed = `{"v": 2, "generated_at": "2026-12-12T12:00:00Z", "later": {"n": 12345678901234567890},
  "repos": [
    {"repo": "o/app", "lanes": [{"lane": 1}], "destination": {"host": "app.example.com", "version_url": "` + address + `", "commit": null, "extra": true}},
    {"repo": "o/two", "destination": {"host": null, "version_url": "https://down.example.com/v", "commit": null}},
    {"repo": "o/off", "destination": null}]}`

func noCommits(context.Context, []string) map[string]string { return nil }

func fixed(text string) func(context.Context) ([]byte, error) {
	return func(context.Context) ([]byte, error) { return []byte(text), nil }
}

func decode(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%v in %s", err, data)
	}
	return v
}

func TestCommitsAreFilledInAndTheRestIsKept(t *testing.T) {
	var asked []string
	c := New(t.Context(), time.Now, fixed(printed), func(_ context.Context, urls []string) map[string]string {
		asked = urls
		return map[string]string{address: "abc1234"}
	}, "box")
	got, err := c.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{address, "https://down.example.com/v"}; !slices.Equal(asked, want) {
		t.Errorf("asked for %q, want %q", asked, want)
	}
	want := decode(t, []byte(strings.Replace(printed, `"commit": null, "extra"`, `"commit": "abc1234", "extra"`, 1)))
	want["age_seconds"], want["stale"], want["error"], want["machine"] = 0.0, false, nil, "box"
	if have := decode(t, got); !reflect.DeepEqual(have, want) {
		t.Errorf("snapshot = %v\nwant %v", have, want)
	}
	if !strings.Contains(string(got), "12345678901234567890") {
		t.Error("a number from hopper was changed")
	}
}

func TestRefreshAfterFiveSecondsAndStaleOnFailure(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	reads := 0
	var fail error
	c := New(t.Context(), func() time.Time { return now }, func(context.Context) ([]byte, error) {
		reads++
		return []byte(printed), fail
	}, noCommits, "box")
	check := func(after time.Duration, wantReads int, wantAge float64, wantError any) {
		t.Helper()
		now = now.Add(after)
		data, err := c.Get(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		got := decode(t, data)
		if reads != wantReads || got["age_seconds"] != wantAge || got["error"] != wantError || got["stale"] != (wantError != nil) {
			t.Errorf("after %d reads: age %v, stale %v, error %v; want %d reads, age %v, error %v",
				reads, got["age_seconds"], got["stale"], got["error"], wantReads, wantAge, wantError)
		}
		if got["machine"] != "box" { // in a stale one too
			t.Errorf("after %d reads: machine %v", reads, got["machine"])
		}
	}
	check(0, 1, 0, nil)
	check(4*time.Second, 1, 4, nil)
	check(time.Second, 2, 0, nil)
	fail = errors.New("hopper: no network")
	check(5*time.Second, 3, 5, "hopper: no network")
	check(4*time.Second, 3, 9, "hopper: no network") // a failure is kept for 5 s too
	fail = nil
	check(time.Second, 4, 0, nil)
	check(-time.Hour, 5, 0, nil) // the clock was set back
}

func TestNoSnapshotYet(t *testing.T) {
	tests := []struct{ name, text, want string }{
		{"not JSON", "hello", "can't read"},
		{"no version", `{"repos": []}`, "can't read"},
		{"another version", `{"v": 1, "repos": []}`, "format 1"},
		{"no repos", `{"v": 2}`, "can't read"},
		{"a bad destination", `{"v": 2, "repos": [{"destination": 3}]}`, "can't read"},
		{"a bad address", `{"v": 2, "repos": [{"destination": {"version_url": 3}}]}`, "can't read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(t.Context(), time.Now, fixed(tt.text), noCommits, "box").Get(t.Context())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestOneRefreshAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reads atomic.Int32
		c := New(t.Context(), time.Now, func(context.Context) ([]byte, error) {
			reads.Add(1)
			time.Sleep(3 * time.Second)
			return []byte(printed), nil
		}, noCommits, "box")
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				if _, err := c.Get(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if n := reads.Load(); n != 1 {
			t.Errorf("%d refreshes, want 1", n)
		}
	})
}

func TestAClosedTabDoesNotStopTheRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reads atomic.Int32
		c := New(t.Context(), time.Now, func(ctx context.Context) ([]byte, error) {
			reads.Add(1)
			select {
			case <-time.After(3 * time.Second):
				return []byte(printed), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}, noCommits, "box")
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := c.Get(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the closed tab got %v", err)
		}
		if _, err := c.Get(t.Context()); err != nil || reads.Load() != 1 {
			t.Errorf("the other tab got %v after %d refreshes", err, reads.Load())
		}
	})
}

func TestWaitIsForTheRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		ended := false
		c := New(ctx, time.Now, func(ctx context.Context) ([]byte, error) {
			<-ctx.Done()
			time.Sleep(time.Second) // killing it takes a moment
			ended = true
			return nil, ctx.Err()
		}, noCommits, "box")
		if err := c.Wait(t.Context()); err != nil {
			t.Errorf("Wait with no refresh: %v", err)
		}
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := c.Get(gone); err == nil {
			t.Error("Get returned before the refresh")
		}
		if err := c.Wait(gone); !errors.Is(err, context.Canceled) {
			t.Errorf("Wait didn't give up: %v", err)
		}
		stop()
		if err := c.Wait(t.Context()); err != nil || !ended {
			t.Errorf("Wait = %v, refresh ended: %v", err, ended)
		}
	})
}

// A snapshot that was being read when hopper did something may not show it, so it isn't the answer
// to anybody who asks after that.
func TestAfterAChangeGetWaitsForANewerSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads := 0
		c := New(t.Context(), time.Now, func(context.Context) ([]byte, error) {
			reads++
			n := reads
			time.Sleep(10 * time.Second)
			return fmt.Appendf(nil, `{"v": 2, "n": %d, "repos": []}`, n), nil
		}, noCommits, "box")
		began := time.Now()
		get := func(name string, wantN float64, wantAfter time.Duration) func() {
			done := make(chan struct{})
			go func() {
				defer close(done)
				data, err := c.Get(t.Context())
				if err != nil {
					t.Error(err)
					return
				}
				if n, after := decode(t, data)["n"], time.Since(began); n != wantN || after != wantAfter {
					t.Errorf("%s got snapshot %v after %s, want %v after %s", name, n, after, wantN, wantAfter)
				}
			}()
			synctest.Wait()
			return func() { <-done }
		}
		before := get("the one who asked before the change", 1, 10*time.Second)
		time.Sleep(time.Second)
		for range 5 { // a burst costs one refresh
			c.Changed()
		}
		// The first refresh ends at 10 s, the next starts 2 s later and takes 10 s.
		after := get("the one who asked after it", 2, 22*time.Second)
		another := get("another one", 2, 22*time.Second)
		before()
		after()
		another()
		get("one who asks within 5 seconds", 2, 22*time.Second)()
		if reads != 2 {
			t.Errorf("%d refreshes, want 2", reads)
		}
	})
}

func TestAFailedRefreshAfterAChangeIsNotRepeated(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads := 0
		c := New(t.Context(), time.Now, func(context.Context) ([]byte, error) {
			reads++
			return nil, errors.New("hopper: no network")
		}, noCommits, "box")
		c.Changed()
		for range 3 {
			if _, err := c.Get(t.Context()); err == nil || err.Error() != "hopper: no network" {
				t.Errorf("error = %v", err)
			}
		}
		if reads != 1 {
			t.Errorf("%d refreshes, want 1", reads)
		}
	})
}

func TestThePauseBeforeARefreshEndsWithItsRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := New(t.Context(), time.Now, fixed(printed), noCommits, "box")
		if _, err := c.Get(t.Context()); err != nil {
			t.Fatal(err)
		}
		c.Changed()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := c.Get(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v", err)
		}
	})
}
