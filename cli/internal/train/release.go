package train

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// releaseFolderProblem says that a checkout's release folder isn't the one that the repo's newest
// train was built in, as long as that folder exists; or nothing. dir is the repo's folder in the
// registry. It is release_folder_problem in lib/hopper/cmd_depart.sh, which depart uses until #100.
func releaseFolderProblem(dir, repo, checkout, configFile string) string {
	last, old := "", ""
	for _, id := range trainIDs(dir) {
		if folder := worktree(dir + "/runs/" + id + "/state.json"); folder != "" {
			last, old = id, folder
		}
	}
	was, err := os.Stat(old)
	if err != nil || !was.IsDir() {
		return ""
	}
	if old, err = filepath.EvalSymlinks(old); err != nil {
		return ""
	}
	// The same folder, even through a link.
	if would, err := os.Stat(checkout + "-train"); err == nil && os.SameFile(was, would) {
		return ""
	}
	return fmt.Sprintf("%s's last train, %s, was built in %s, but this would build in %s. Set checkout.%s=%s in %s, or rename the old folder to change it for good.",
		repo, last, old, checkout+"-train", repo, strings.TrimSuffix(old, "-train"), configFile)
}

// trainIDs returns the IDs of a repo's trains, oldest first: by date, then by number.
func trainIDs(dir string) []string {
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

// worktree returns the folder that a train was built in, from its state file, or nothing when that
// can't be read.
func worktree(file string) string {
	text, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	v, err := jsontext.NewDecoder(text).Next()
	if err != nil {
		return ""
	}
	state, ok := v.(*jsontext.Object)
	if !ok {
		return ""
	}
	folder, _ := state.Get("worktree").(string)
	return folder
}
