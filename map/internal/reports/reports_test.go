package reports

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/holtonma/hopper/map/internal/hopper"
)

// box is a Cache whose reads take a second, in synctest's time.
type box struct {
	*Cache
	mu   sync.Mutex
	runs []string
	now  int // reads under way
	err  error
}

func newBox(ctx context.Context) *box {
	b := &box{}
	b.Cache = New(ctx, time.Now, func(ctx context.Context, q hopper.ReportQuery) ([]byte, error) {
		b.mu.Lock()
		b.runs = append(b.runs, q.Repo)
		b.now++
		if b.now > 1 {
			b.err = errors.New("two at a time")
		}
		err := b.err
		b.mu.Unlock()
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			err = ctx.Err()
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.now--
		return []byte("report of " + q.Repo), err
	})
	return b
}

func (b *box) want(t *testing.T, repo string, ran ...string) {
	t.Helper()
	data, err := b.Get(t.Context(), hopper.ReportQuery{Repo: repo})
	if err != nil || string(data) != "report of "+repo {
		t.Errorf("Get(%s) = %q, %v", repo, data, err)
	}
	if !slices.Equal(b.runs, ran) {
		t.Errorf("after %s, hopper ran for %q, want %q", repo, b.runs, ran)
	}
}

func TestAnswersAreSharedForAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBox(t.Context())
		var all sync.WaitGroup
		for i := range 10 {
			all.Go(func() {
				repo := fmt.Sprint("o/", i%2)
				if data, err := b.Get(t.Context(), hopper.ReportQuery{Repo: repo}); err != nil || string(data) != "report of "+repo {
					t.Errorf("%s: %q, %v", repo, data, err)
				}
			})
		}
		all.Wait()
		if len(b.runs) != 2 {
			t.Errorf("hopper ran for %q, want once for each", b.runs)
		}
		b.runs = nil
		time.Sleep(58 * time.Second)
		b.want(t, "o/1")
		time.Sleep(2 * time.Second)
		b.want(t, "o/1", "o/1")
	})
}

func TestErrorsArentKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBox(t.Context())
		b.err = errors.New("no")
		if _, err := b.Get(t.Context(), hopper.ReportQuery{}); err == nil || err.Error() != "no" {
			t.Errorf("error %v", err)
		}
		b.err = nil
		b.want(t, "", "", "")
	})
}

func TestReadersWhoLeave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBox(t.Context())
		leaving, leave := context.WithCancel(t.Context())
		var gone sync.WaitGroup
		for _, repo := range []string{"o/a", "o/b", "o/c"} {
			gone.Go(func() {
				if _, err := b.Get(leaving, hopper.ReportQuery{Repo: repo}); !errors.Is(err, context.Canceled) {
					t.Errorf("%s: %v", repo, err)
				}
			})
			synctest.Wait()
		}
		leave()
		gone.Wait()
		if err := b.Wait(t.Context()); err != nil {
			t.Error(err)
		}
		// The first went on, and is there for the next reader. The others never began.
		b.want(t, "o/a", "o/a")
		if _, err := b.Get(leaving, hopper.ReportQuery{Repo: "o/a"}); err == nil {
			t.Error("a reader who had left got an answer")
		}
	})
}

func TestOnlySoManyAreKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		b := newBox(ctx)
		instant := New(ctx, time.Now, func(context.Context, hopper.ReportQuery) ([]byte, error) { return nil, nil })
		for i := range most + 5 {
			time.Sleep(time.Millisecond)
			if _, err := instant.Get(ctx, hopper.ReportQuery{Repo: fmt.Sprint(i)}); err != nil {
				t.Fatal(err)
			}
		}
		if len(instant.kept) != most || instant.kept[hopper.ReportQuery{Repo: "4"}] != nil || instant.kept[hopper.ReportQuery{Repo: "5"}] == nil {
			t.Errorf("%d kept", len(instant.kept))
		}
		b.want(t, "a", "a")
		time.Sleep(keep)
		b.want(t, "b", "a", "b")
		if len(b.kept) != 1 {
			t.Errorf("%d kept, want only the fresh one", len(b.kept))
		}
	})
}

func TestStopping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		b := newBox(ctx)
		if err := b.Wait(t.Context()); err != nil {
			t.Error(err)
		}
		failed := make(chan error, 1)
		go func() {
			_, err := b.Get(t.Context(), hopper.ReportQuery{})
			failed <- err
		}()
		synctest.Wait()
		short, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		if err := b.Wait(short); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Wait = %v", err)
		}
		stop()
		if err := b.Wait(t.Context()); err != nil {
			t.Error(err)
		}
		if err := <-failed; !errors.Is(err, context.Canceled) {
			t.Errorf("error %v", err)
		}
		if _, err := b.Get(t.Context(), hopper.ReportQuery{}); err == nil || len(b.runs) != 1 {
			t.Errorf("after the stop: %v, %q", err, b.runs)
		}
	})
}
