package notes

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

type box struct {
	t *testing.T
	Store
	stdout, stderr strings.Builder
}

func newBox(t *testing.T) *box {
	t.Helper()
	return &box{t: t, Store: Store{Dir: t.TempDir() + "/desk", What: "desk note", Command: "hopper desk note", List: "a list has them"}}
}

func (b *box) env() run.Env {
	b.stdout.Reset()
	b.stderr.Reset()
	return run.Env{
		Stdout: &b.stdout, Stderr: &b.stderr,
		Clock: clock.Clock{Now: func() time.Time { return time.Date(2026, 12, 19, 11, 2, 3, 0, time.FixedZone("", 3600)) }, Sleep: clock.Real().Sleep},
	}
}

// want edits the notes and checks all that is said.
func (b *box) want(code int, said string, args ...string) {
	b.t.Helper()
	got := b.Edit(b.t.Context(), args, b.env())
	out := &b.stdout
	if code != run.OK {
		out, said = &b.stderr, "hopper: "+said
	}
	if got != code || out.String() != said+"\n" || b.stdout.Len() > 0 == (b.stderr.Len() > 0) {
		b.t.Errorf("%q = %d\n%s%s, want %d\n%s", args, got, &b.stdout, &b.stderr, code, said)
	}
}

func (b *box) write(text string) {
	b.t.Helper()
	if err := os.MkdirAll(b.Dir, 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(b.File(), []byte(text), 0o666); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) holds(want string) {
	b.t.Helper()
	if got, err := os.ReadFile(b.File()); err != nil || string(got) != want {
		b.t.Errorf("the file has %s (%v), want %s", got, err, want)
	}
}

func TestEdit(t *testing.T) {
	b := newBox(t)
	if found, err := b.Read(); err != nil || found != nil {
		t.Errorf("without a file: %v, %v", found, err)
	}
	b.want(run.OK, "note 1: two lines and [31m color", "  two\nlines\tand\x1b[31m color ")
	b.want(run.OK, "note 2: --done", "--", "--done")
	b.want(run.OK, "dropped note 2", "--done", "2")
	b.want(run.Nothing, "there is no open note 2; a list has them.", "--done", "2")
	b.want(run.OK, "note 3: c", "c") // a number is never used again
	const at = `"at":"2026-12-19T10:02:03Z"`
	b.holds(`{"next":4,"notes":[{"n":1,` + at + `,"text":"two lines and [31m color"},{"n":3,` + at + `,"text":"c"}]}` + "\n")
	found, err := b.Read()
	if err != nil || len(found) != 2 || jsontext.Text(found[1].Get("text")) != "c" {
		t.Errorf("read %v, %v", found, err)
	}
	if left, err := filepath.Glob(b.Dir + "/.lock*"); err != nil || left != nil {
		t.Errorf("the lock is left: %q, %v", left, err)
	}
}

func TestArguments(t *testing.T) {
	b := newBox(t)
	for _, tt := range []struct {
		said string
		args []string
	}{
		{`usage: hopper desk note "TEXT" | --done N`, nil},
		{"the note is empty.", []string{" \n "}},
		{"a note has at most 500 characters; make it shorter.", []string{strings.Repeat("é", 501)}},
		{"desk note takes one text; put it in quotes.", []string{"a", "b"}},
		{"desk note takes one text; put it in quotes.", []string{"--"}},
		{"desk note takes one text; put it in quotes.", []string{"a", "--", "b"}},
		{"unknown option for desk note: -x (put -- before a text that starts with -)", []string{"-x"}},
		{"--done needs the number of a note.", []string{"--done"}},
		{"--done takes the number of a note: 0", []string{"--done", "0"}},
		{"--done takes the number of a note: 1234567890", []string{"--done", "1234567890"}},
		{"--done goes without a text.", []string{"a", "--done", "1"}},
	} {
		b.want(run.Usage, tt.said, tt.args...)
	}
	if _, err := os.Stat(b.Dir); !os.IsNotExist(err) {
		t.Error("a bad argument must change nothing")
	}
	b.want(run.OK, "note 1: "+strings.Repeat("é", 500), strings.Repeat("é", 500))
}

func TestDamaged(t *testing.T) {
	b := newBox(t)
	const a = `"at":"x","text":"a"`
	for _, text := range []string{
		"", "nope", "[]", "{}", `{"next":0,"notes":[]}`, `{"next":1.5,"notes":[]}`, `{"next":1000000001,"notes":[]}`, `{"next":1}`, `{"next":2,"notes":[7]}`,
		`{"next":2,"notes":[{"n":"1",` + a + `}]}`, `{"next":2,"notes":[{"n":1,"at":1,"text":"a"}]}`, `{"next":2,"notes":[{"n":1,"at":"x"}]}`,
		`{"next":1,"notes":[{"n":1,` + a + `}]}`, `{"next":2,"notes":[{"n":1,` + a + `},{"n":1,` + a + `}]}`, `{"next":1,"notes":[]} {}`,
	} {
		b.write(text)
		for _, args := range [][]string{{"more"}, {"--done", "1"}} {
			b.want(run.Error, "the notes in "+b.File()+" are damaged; fix the file or move it away.", args...)
		}
		b.holds(text)
	}
	if err := os.Remove(b.File()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(b.File(), 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Read(); err == nil {
		t.Error("a folder isn't a file without notes")
	}
}

func TestLastNumber(t *testing.T) {
	b := newBox(t)
	b.write(`{"next":999999999,"notes":[]}`)
	b.want(run.OK, "note 999999999: last", "last")
	b.want(run.Error, "the notes in "+b.File()+" have used every number; move the file away to start again.", "more")
	b.want(run.OK, "dropped note 999999999", "--done", "999999999")
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestWhatCantBeWritten(t *testing.T) {
	b := newBox(t)
	env := b.env()
	env.Stdout = brokenWriter{}
	if code := b.Edit(t.Context(), []string{"a"}, env); code != run.Error || !strings.Contains(b.stderr.String(), "can't print the answer: closed.") {
		t.Errorf("got %d, %s", code, &b.stderr)
	}
	good := b.Dir
	b.Dir = b.File() + "/x"
	b.want(run.Error, "can't create "+b.Dir, "a")
	b.Dir = good
	if os.Getuid() == 0 {
		t.Skip("root can write everything")
	}
	if err := os.Chmod(good, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Chmod(good, 0o700); err != nil {
			t.Error(err)
		}
	}()
	env = b.env()
	env.Clock.Sleep = nil // a lock in a folder that isn't ours is not waited for
	if code := b.Edit(t.Context(), []string{"a"}, env); code != run.Error || !strings.Contains(b.stderr.String(), "couldn't lock the notes in "+good+"; try again.") {
		t.Errorf("got %d, %s", code, &b.stderr)
	}
}
