// Package trainstate is what hopper keeps on disk about a repo's trains: the saved trains, which repos are
// enabled or stopped, and a repo's status from all that. It never asks GitHub.
package trainstate

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// What hopper keeps about a repo's trains, the last check and the last decision among it. A train's state is
// written by assemble and depart, in shell until #100.

// ReadObject returns the JSON object in a file, or nil when there is none.
func ReadObject(path string) *jsontext.Object {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return jsontext.ParseObject(text)
}

// Saved is a train's state as it is on disk: nil when that can't be read as an object.
type Saved struct {
	ID    string // its folder's name
	State *jsontext.Object
}

func (t Saved) Open() bool { return t.State != nil && t.State.Get("status") == "open" }

// Read returns the trains in a repo's folder, oldest first. One without a state file is left out.
func Read(dir string) []Saved {
	var all []Saved
	for _, id := range IDs(dir) {
		text, err := os.ReadFile(dir + "/runs/" + id + "/state.json")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		t := Saved{ID: id}
		if err == nil {
			t.State = jsontext.ParseObject(text)
		}
		all = append(all, t)
	}
	return all
}

// Enabled returns the enabled repos, in lower case as their folders are.
func Enabled(trains string) []string {
	var found []string
	for _, owner := range Shown(trains) {
		for _, name := range Shown(trains + "/" + owner) {
			if repo := owner + "/" + name; IsFile(trains + "/" + repo + "/enabled") {
				found = append(found, repo)
			}
		}
	}
	// As the shell sorts the paths of the files: o-x/app comes before o/app.
	slices.SortFunc(found, func(a, b string) int { return strings.Compare(a+"/", b+"/") })
	return found
}

// Shown returns the names in a folder that a shell's * gives.
func Shown(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // nothing was ever enabled, or this is a file
	}
	var names []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// Stopped returns {scope, reason, since} when departures are stopped, for all repos or this one, or nil.
func Stopped(trains, dir string) any {
	for _, stop := range []struct{ scope, path string }{{"all", trains + "/stop-all"}, {"repo", dir + "/stop"}} {
		if !IsFile(stop.path) {
			continue
		}
		var o jsontext.Object
		o.Set("scope", stop.scope)
		o.Set("reason", "stopped")
		o.Set("since", nil)
		// One that can't be read still stops departures.
		if text, err := os.ReadFile(stop.path); err == nil && len(text) > 0 {
			lines := strings.Split(strings.TrimSuffix(string(jsontext.Clean(text)), "\n"), "\n")
			o.Set("reason", lines[0])
			if len(lines) > 1 {
				o.Set("since", lines[1])
			}
		}
		return &o
	}
	return nil
}

// IDs returns the IDs of a repo's trains, oldest first: by date, then by number.
func IDs(dir string) []string {
	entries, err := os.ReadDir(dir + "/runs")
	if err != nil {
		return nil // no trains yet
	}
	var ids []string
	for _, entry := range entries {
		if entry.IsDir() {
			ids = append(ids, entry.Name())
		}
	}
	slices.SortFunc(ids, func(a, b string) int {
		dayA, restA, _ := strings.Cut(a, "-")
		dayB, restB, _ := strings.Cut(b, "-")
		return cmp.Or(cmp.Compare(dayA, dayB), cmp.Compare(leading(restA), leading(restB)), cmp.Compare(a, b))
	})
	return ids
}

// leading returns the whole number that a text starts with, or 0.
func leading(text string) int {
	if end := strings.IndexFunc(text, func(r rune) bool { return r < '0' || r > '9' }); end >= 0 {
		text = text[:end]
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}
	return n
}

func IsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
