package train

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// TestFindingsAreJQs reads each review in testdata/findings as review_findings in lib/hopper/cmd_followups.sh did:
// its answers there were written by that jq program before it was deleted (#345), with HOME /h/u and the state in
// NAME.state.json, or default.state.json. It has the inputs of test/unit/followups.bats, which tested the jq.
func TestFindingsAreJQs(t *testing.T) {
	reviews, err := filepath.Glob("testdata/findings/*.md")
	if err != nil || len(reviews) < 20 {
		t.Fatalf("reviews: %v %v", reviews, err)
	}
	for _, review := range reviews {
		name := strings.TrimSuffix(review, ".md")
		t.Run(filepath.Base(name), func(t *testing.T) {
			stateFile := name + ".state.json"
			if _, err := os.Stat(stateFile); err != nil {
				stateFile = "testdata/findings/default.state.json"
			}
			state := readObject(t, stateFile)
			text, err := os.ReadFile(review)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			got := jsontext.Indent(reviewFindings("diff-1", text, state, "/h/u"))
			if got != strings.TrimRight(string(want), "\n") {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func readObject(t *testing.T, file string) *jsontext.Object {
	t.Helper()
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := jsontext.ParseObject(text)
	if o == nil {
		t.Fatalf("%s isn't an object", file)
	}
	return o
}

// TestFindingsOfAReview is keep_findings on testdata/keep/review, whose answer there keep_findings in
// lib/hopper/cmd_followups.sh wrote before it was deleted (#345): the last round and the last audit by number
// (diff-10 after diff-1), an audit's finding winning over the round's that says the same, sorted by severity.
func TestFindingsOfAReview(t *testing.T) {
	state := readObject(t, "testdata/findings/default.state.json")
	var notes []string
	got := jsontext.Indent(findingsOf("testdata/keep/review", state, "/h/u", func(s string) { notes = append(notes, s) }))
	want, err := os.ReadFile("testdata/keep/findings.json")
	if err != nil {
		t.Fatal(err)
	}
	if got != strings.TrimRight(string(want), "\n") || notes != nil {
		t.Errorf("got\n%s\nwant\n%s\nnotes %q", got, want, notes)
	}
	// No records, a review that can't be read, and a state without a repo, are each a note and no finding.
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/diff-2.status.json", nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir+"/diff-2.review.md", 0o777); err != nil {
		t.Fatal(err)
	}
	notes = nil
	if got := findingsOf(dir, state, "/h/u", func(s string) { notes = append(notes, s) }); len(got) != 0 {
		t.Errorf("findings: %v", got)
	}
	wantNotes := []string{"couldn't read the findings in .review.md; look there for any to follow up.",
		"couldn't read the findings in " + dir + "/diff-2.review.md; look there for any to follow up."}
	if strings.Join(notes, "\n") != strings.Join(wantNotes, "\n") {
		t.Errorf("notes %q", notes)
	}
	notes = nil
	findingsOf("testdata/keep/review", &jsontext.Object{}, "/h/u", func(s string) { notes = append(notes, s) })
	if len(notes) != 2 {
		t.Errorf("notes without a repo: %q", notes)
	}
}

// A review file that is a pipe isn't opened, as [ -f ] said: it would wait for a writer (codex's diff audit 2 of #345).
func TestFindingsOfAPipe(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"round-1.status.json", "diff-1.status.json"} {
		if err := os.WriteFile(dir+"/"+name, []byte("{}"), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(dir+"/round-1.review.md", 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/diff-1.review.md", []byte("1. **High** — `a.txt:1`: wrong.\n\nVERDICT: HOLD\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	var notes []string
	got := findingsOf(dir, readObject(t, "testdata/findings/default.state.json"), "/h/u", func(s string) { notes = append(notes, s) })
	if len(got) != 1 || len(notes) != 1 || !strings.Contains(notes[0], "round-1.review.md") {
		t.Errorf("findings %v, notes %q", got, notes)
	}
}

// A long review without spaces takes time in step with its length, not its square (codex's diff audit 1 of review
// hopper-hopper-345-2: 10,000 letters took seconds). Before, a megabyte would have taken hours; the limit is wide so a
// busy machine passes.
func TestFindingsOfALongWord(t *testing.T) {
	for _, run := range []string{"a", "a.", "a-", "a/", "1:"} {
		long := strings.Repeat(run, 1<<20/len(run))
		done := make(chan struct{})
		go func() {
			defer close(done)
			refsIn(long+" o/app#7", "o/app")
			placesIn(long + " lib/a.sh:3")
		}()
		select {
		case <-done:
		case <-time.After(60 * time.Second):
			t.Fatalf("a megabyte of %q took over a minute", run)
		}
	}
	if got := refsIn(strings.Repeat("a.", 5000)+" o/app#7 #8 github.com/o/app/pull/9", "x/y"); !slices.Equal(got, []string{"o/app#7", "x/y#8", "o/app#9"}) {
		t.Errorf("refs %q", got)
	}
	var many []string
	for i := 1; i <= 12; i++ {
		many = append(many, "a.go:"+strconv.Itoa(i))
	}
	if got := placesIn(strings.Join(many, " ")); len(got) != 10 || got[9] != "a.go:10" {
		t.Errorf("places %v", got)
	}
}

// refAt only skips spots where refCore can't match: on random text from the bytes that matter, refsIn finds what
// trying the regexp at every spot finds.
func TestRefsInSkipsOnlyWhatCantMatch(t *testing.T) {
	plain := func(full, repo string) []string {
		var refs []string
		for p := 0; p < len(full); {
			m := refCore.FindStringSubmatchIndex(full[p:])
			if m == nil || p > 0 && wordByte(full[p-1]) || p+m[1] < len(full) && wordByte(full[p+m[1]]) {
				p++
				continue
			}
			owner := repo
			if m[2] >= 0 {
				owner = full[p+m[2] : p+m[3]]
			} else if m[4] >= 0 {
				owner = full[p+m[4] : p+m[5]]
			}
			refs = append(refs, jsontext.Lower(owner)+"#"+full[p+m[6]:p+m[7]])
			p += m[1]
		}
		return refs
	}
	parts := []string{"a", "B", "_", ".", "-", "/", "#", "1", "7", " ", ":", "github.com/", "/pull/", "/issues/", "é"}
	r := rand.New(rand.NewPCG(345, 2))
	for i := 0; i < 20000; i++ {
		var text strings.Builder
		for n := r.IntN(30); n > 0; n-- {
			text.WriteString(parts[r.IntN(len(parts))])
		}
		if got, want := refsIn(text.String(), "o/app"), plain(text.String(), "o/app"); !slices.Equal(got, want) {
			t.Fatalf("%q: %q, want %q", text.String(), got, want)
		}
	}
}
