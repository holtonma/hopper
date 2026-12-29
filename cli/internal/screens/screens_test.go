package screens

import (
	"flag"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "write the golden files again")

var now = time.Date(2026, 12, 29, 14, 5, 30, 0, time.UTC)

// board returns a board with the made-up data of testdata/.
func board(t *testing.T) *App {
	t.Helper()
	a := NewApp(now, "in a terminal")
	read := func(name string) []byte {
		text, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	snap, err := ParseSnapshot(read("map.json"))
	if err != nil {
		t.Fatal(err)
	}
	items, err := ParseItems(read("list.json"))
	if err != nil {
		t.Fatal(err)
	}
	pulls, err := ParsePulls(read("pulls.json"))
	if err != nil {
		t.Fatal(err)
	}
	a.SetSnapshot(snap, now.Add(-30*time.Second))
	a.SetItems(items, now.Add(-time.Minute))
	a.SetPulls("example/shop", pulls, now.Add(-20*time.Second))
	return a
}

func text(f Frame) string { return strings.Join(f.Lines, "\n") + "\n" }

// golden compares a frame with testdata/NAME.txt, and checks that it fits the pane.
func golden(t *testing.T, name string, f Frame, w, h int) {
	t.Helper()
	if len(f.Lines) != h || len(f.Styles) != h {
		t.Errorf("%s: %d lines and %d styles, want %d", name, len(f.Lines), len(f.Styles), h)
	}
	for i, l := range f.Lines {
		if Width(l) > w {
			t.Errorf("%s: line %d is %d cells wide, more than %d: %q", name, i+1, Width(l), w, l)
		}
	}
	file := "testdata/" + name + ".txt"
	if *update {
		if err := os.WriteFile(file, []byte(text(f)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := text(f); got != string(want) {
		t.Errorf("%s: got\n%s\nwant\n%s", name, got, want)
	}
}

func TestScreens(t *testing.T) {
	for _, size := range []struct{ w, h int }{{80, 24}, {40, 10}, {20, 4}} {
		a := board(t)
		suffix := "-" + strconv.Itoa(size.w) + "x" + strconv.Itoa(size.h)
		golden(t, "home"+suffix, a.Draw(size.w, size.h), size.w, size.h)
		a.Key(Key{Name: KeyDown})
		if r := a.Key(Key{Name: KeyEnter}); r != (Request{Ask: AskOpenRepo, Repo: "example/shop"}) {
			t.Fatalf("Enter on the second repo = %v", r)
		}
		golden(t, "repo"+suffix, a.Draw(size.w, size.h), size.w, size.h)
	}
}
