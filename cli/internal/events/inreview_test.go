package events

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/run"
)

func TestInReview(t *testing.T) {
	dir := t.TempDir()
	env := run.Env{Getenv: func(name string) string { return map[string]string{"XDG_STATE_HOME": dir}[name] }}
	since := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	want := func(n int) {
		t.Helper()
		if got := InReview(env, "O/App", since); got != n {
			t.Errorf("counted %d, want %d", got, n)
		}
	}
	want(0) // no log
	if err := os.MkdirAll(dir+"/hopper", 0o700); err != nil {
		t.Fatal(err)
	}
	log := dir + "/hopper/events.jsonl"
	text := strings.Join([]string{
		`{"time":"2026-12-10T10:00:00Z","kind":"in-review","repo":"o/app"}`,
		`{"time":"2026-12-10T11:00:00Z","kind":"in-review","repo":"O/APP"}`,
		`{"time":"2026-12-10T09:59:59Z","kind":"in-review","repo":"o/app"}`,
		`{"time":"2026-12-10T11:00:00Z","kind":"done","repo":"o/app"}`,
		`{"time":"2026-12-10T11:00:00Z","kind":"in-review","repo":"o/web"}`,
		`{"time":"2026-12-10T11:00:00Z","kind":"in-review","repo":5}`,
		`{"time":"soon","kind":"in-review","repo":"o/app"}`,
		`{"time":7,"kind":"in-review","repo":"o/app"}`,
		`damaged {`,
		`{"time":"2026-12-10T12:00:00Z","kind":"in-review","repo":"o/app"}`,
	}, "\n")
	if err := os.WriteFile(log, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	want(3)
	if os.Getuid() != 0 {
		if err := os.Chmod(log, 0); err != nil {
			t.Fatal(err)
		}
		want(0)
	}
	dir, env.Getenv = "", func(string) string { return "" }
	want(0)
}
