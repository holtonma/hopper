package gh

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/run"
)

const tlsTimeout = `Post "https://api.github.com/graphql": net/http: TLS handshake timeout`

func TestAReadIsTriedAgain(t *testing.T) {
	f := newFake(t, "[ $N = 2 ] || { echo half; echo '"+tlsTimeout+"' >&2; exit 1; }; echo trunk")
	branch, err := f.DefaultBranch(t.Context(), "o/app")
	if err != nil || branch != "trunk" || f.stderr.Len() > 0 {
		t.Errorf("got %q, %v, %q", branch, err, &f.stderr)
	}
	if calls := f.calls(); len(calls) != 2 || !slices.Equal(calls[0], calls[1]) {
		t.Errorf("calls were %q", calls)
	}
}

func TestAReadGivesUp(t *testing.T) {
	f := newFake(t, "echo \"gh: HTTP 502, try $N\" >&2; exit 1")
	if _, err := f.DefaultBranch(t.Context(), "o/app"); !errors.Is(err, ErrUnreachable) || f.stderr.String() != "gh: HTTP 502, try 3\n" {
		t.Errorf("got %v, %q", err, &f.stderr)
	}
	if want := []time.Duration{2 * time.Second, 4 * time.Second}; len(f.calls()) != 3 || !slices.Equal(f.slept, want) {
		t.Errorf("asked %d times, slept %v", len(f.calls()), f.slept)
	}
}

func TestARefusalIsNoLostConnection(t *testing.T) {
	f := newFake(t, "echo 'gh: Not Found (HTTP 404)' >&2; exit 1")
	if _, err := f.DefaultBranch(t.Context(), "o/app"); err == nil || errors.Is(err, ErrUnreachable) || len(f.calls()) != 1 {
		t.Errorf("got %v after %d calls", err, len(f.calls()))
	}
}

func TestAWriteIsSentOnce(t *testing.T) {
	f := newFake(t, "echo '"+tlsTimeout+"' >&2; exit 1")
	if _, err := f.GraphQL(t.Context(), "mutation HopperX { x }"); err == nil || f.stderr.String() != tlsTimeout+"\n" {
		t.Errorf("got %v, %q", err, &f.stderr)
	}
	if len(f.calls()) != 1 {
		t.Errorf("asked %d times", len(f.calls()))
	}
}

func TestAReadStopsWithItsContext(t *testing.T) {
	f := newFake(t, "echo '"+tlsTimeout+"' >&2; exit 1")
	ctx, cancel := context.WithCancel(t.Context())
	f.env.Clock.Sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	if _, err := f.DefaultBranch(ctx, "o/app"); err == nil || errors.Is(err, ErrMissing) || len(f.calls()) != 1 {
		t.Errorf("got %v after %d calls", err, len(f.calls()))
	}
}

func TestUnreachable(t *testing.T) {
	for said, want := range map[string]bool{
		tlsTimeout:       true,
		"gh: HTTP 502":   true,
		"unexpected EOF": true,
		"dial tcp: lookup api.github.com: no such host":                                            true,
		"read: connection reset by peer":                                                           true,
		"error connecting to api.github.com":                                                       true,
		"gh: Something went wrong while executing your query. This may be the result of a timeout": true,
		"gh: Not Found (HTTP 404)":                                                                 false,
		"gh: timeout (http 403)":                                                                   false,
		"gh: Timeout (Http 401)":                                                                   false,
		"gh: Bad credentials (HTTP 401), timeout":                                                  false,
		"gh: Could not resolve to a Repository with the name 'o/timeout'.":                         false,
		"geoffrey":      false,
		"not logged in": false,
		"":              false,
	} {
		if unreachable(said) != want {
			t.Errorf("%q: want %v", said, want)
		}
	}
}

func TestThePause(t *testing.T) {
	for text, want := range map[string]time.Duration{
		"": 2 * time.Second, "0": 0, "5": 5 * time.Second, "08": 2 * time.Second,
		"x": 2 * time.Second, "-1": 2 * time.Second, "9999": 9999 * time.Second, "10000": 2 * time.Second, "99999999999": 2 * time.Second,
	} {
		if got := New(run.Env{Getenv: func(string) string { return text }}).pause(); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}
