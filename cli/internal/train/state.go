package train

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// What hopper keeps about a repo's trains, the last check and the last decision among it. A train's state is
// written by assemble and depart, in shell until #100.

// readObject returns the JSON object in a file, or nil when there is none.
func readObject(path string) *jsontext.Object {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseObject(text)
}

func parseObject(text []byte) *jsontext.Object {
	v, err := jsontext.NewDecoder(text).Next()
	if err != nil {
		return nil
	}
	o, _ := v.(*jsontext.Object)
	return o
}

// child returns the object at a key, or an empty one.
func child(o *jsontext.Object, key string) *jsontext.Object {
	if c, ok := o.Get(key).(*jsontext.Object); ok {
		return c
	}
	return &jsontext.Object{}
}

// given says whether jq takes a value as true: null and false count as missing.
func given(v any) bool { return v != nil && v != false }

// savedTrain is a train's state as it is on disk: nil when that can't be read as an object.
type savedTrain struct {
	id    string // its folder's name
	state *jsontext.Object
}

func (t savedTrain) open() bool { return t.state != nil && t.state.Get("status") == "open" }

// readTrains returns the trains in a repo's folder, oldest first. One without a state file is left out.
func readTrains(dir string) []savedTrain {
	var all []savedTrain
	for _, id := range trainIDs(dir) {
		text, err := os.ReadFile(dir + "/runs/" + id + "/state.json")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		t := savedTrain{id: id}
		if err == nil {
			t.state = parseObject(text)
		}
		all = append(all, t)
	}
	return all
}

// enabledRepos returns the enabled repos, in lower case as their folders are.
func enabledRepos(trains string) []string {
	var found []string
	for _, owner := range shown(trains) {
		for _, name := range shown(trains + "/" + owner) {
			if repo := owner + "/" + name; isFile(trains + "/" + repo + "/enabled") {
				found = append(found, repo)
			}
		}
	}
	// As the shell sorts the paths of the files: o-x/app comes before o/app.
	slices.SortFunc(found, func(a, b string) int { return strings.Compare(a+"/", b+"/") })
	return found
}

// shown returns the names in a folder that a shell's * gives.
func shown(dir string) []string {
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

// stopped returns {scope, reason, since} when departures are stopped, for all repos or this one, or nil.
func stopped(trains, dir string) any {
	for _, stop := range []struct{ scope, path string }{{"all", trains + "/stop-all"}, {"repo", dir + "/stop"}} {
		if !isFile(stop.path) {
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
