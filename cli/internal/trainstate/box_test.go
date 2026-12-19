package trainstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	trains = "registry"
	app    = trains + "/o/app"
	open   = `"trains":{"per_day":10},"windows":{"timezone":"UTC","open":[{"days":["wed"],"from":"09:00","to":"11:00"}]}`
)

// box is an empty folder that we are in, where it is 2027-01-06 10:00 UTC, a Wednesday.
type box struct{ t *testing.T }

func newBox(t *testing.T) *box {
	t.Helper()
	t.Chdir(t.TempDir())
	return &box{t}
}

func (b *box) env() run.Env {
	return run.Env{Clock: clock.Clock{Now: func() time.Time { return time.Date(2027, 1, 6, 10, 0, 0, 0, time.UTC) }}}
}

func (b *box) write(name, text string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o777); err != nil {
		b.t.Fatal(err)
	}
}

// gone checks that there is no such file.
func (b *box) gone(name string) {
	b.t.Helper()
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		b.t.Errorf("%s is there: %v", name, err)
	}
}

func (b *box) state(id, text string) { b.write(app+"/runs/"+id+"/state.json", text) }

// status returns one field of a repo's status.
func (b *box) status(env run.Env, key string) string {
	b.t.Helper()
	o, err := Status(b.t.Context(), env, trains, "o/app")
	if err != nil || !o.Has(key) {
		b.t.Fatalf("no %s: %v", key, err)
	}
	return jsontext.Compact(o.Get(key))
}

func TestEnabledRepos(t *testing.T) {
	b := newBox(t)
	if got := Enabled(trains); got != nil {
		t.Errorf("without a folder: %q", got)
	}
	for _, repo := range []string{"o/web", "o/app", "o-x/app", ".o/app", "o/.app"} {
		b.write(trains+"/"+repo+"/enabled", "main\n")
	}
	b.write(trains+"/o/off/stop", "")
	b.write(trains+"/a-file", "")
	if got := strings.Join(Enabled(trains), " "); got != "o-x/app o/app o/web" {
		t.Errorf("got %s", got)
	}
}

func TestDamagedState(t *testing.T) {
	b := newBox(t)
	b.state("20270101-1", "nope")
	if _, err := Status(t.Context(), b.env(), trains, "o/app"); err == nil || !strings.Contains(err.Error(), "can't read the train state of o/app") {
		t.Errorf("got %v", err)
	}
}

func TestBudgetOfTheDay(t *testing.T) {
	b := newBox(t)
	b.write(app+"/settings.json", "{"+open+"}")
	for text, want := range map[string]string{
		"3 2027-01-06\n": "3", "3 2027-01-05\n": "10", "x 2027-01-06\n": "10", "3\n": "10", "": "10", "12 2027-01-06\n": "10",
	} {
		b.write(app+"/budget", text)
		if got := b.status(b.env(), "budget"); got != want {
			t.Errorf("with %q the budget is %s, want %s", text, got, want)
		}
	}
}
