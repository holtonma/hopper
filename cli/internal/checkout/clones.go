package checkout

import (
	"context"
	"os"
	"path/filepath"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Repo returns the owner/repo of dir's origin, or "". Also when the user's insteadOf rewrites its URL: the
// config has it as it was written.
func Repo(ctx context.Context, dir string) (string, error) {
	url, _, err := Ask(ctx, dir, "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	if repo := Origin(url); repo != "" {
		return repo, nil
	}
	url, _, err = Answer(ctx, dir, "config", "--get", "remote.origin.url")
	return Origin(url), err
}

// CommonDir returns the git folder that all worktrees of dir's repo share, without links in it. ok is false
// when git can't say.
func CommonDir(ctx context.Context, dir string) (common string, ok bool, err error) {
	common, ok, err = Ask(ctx, dir, "rev-parse", "--git-common-dir")
	if err != nil || !ok || common == "" {
		return "", false, err
	}
	if common[0] != '/' {
		common = dir + "/" + common
	}
	if common, err = Physical(common); err != nil {
		return "", false, nil
	}
	return common, true, nil
}

// IsRelease says whether dir is a clone that hopper made for release trains.
func IsRelease(ctx context.Context, dir string) (bool, error) {
	release, _, err := Answer(ctx, dir, "config", "--local", "--get", "hopper.releaseFolder")
	return release == "true", err
}

// Clones returns a folder of each local clone of repo, or of every repo when it is "": the one we are in
// (only for one repo), those that the config names, and those under the roots. Never a release folder. One
// that git can't tell enough about is left out, and the user is told.
func Clones(ctx context.Context, env run.Env, cfg *config.Config, repo string) []string {
	var dirs, clones []string
	looked, seen := map[string]bool{}, map[string]bool{}
	if repo != "" {
		here, err := Physical(".")
		if err != nil {
			here = "."
		}
		if top, ok, err := Top(ctx, here); err != nil {
			note := err.Error() + "."
			if clone := around(here); clone != "" { // it can be listed below too, and would hang again
				looked[clone] = true
				note += " It is left out."
			}
			env.Note(note)
		} else if ok {
			dirs = append(dirs, top)
		}
	}
	dirs = append(dirs, cfg.Checkouts()...)
	for _, root := range cfg.Roots() {
		for _, entry := range folders(root) {
			dirs = append(dirs, root+"/"+entry)
		}
	}
	for _, dir := range dirs {
		if _, err := os.Stat(dir + "/.git"); err != nil {
			continue
		}
		// The config can name a folder that is under a root too. One look is enough: a git that hangs takes a
		// minute each time, and the note would be the same.
		real, err := Physical(dir)
		if err != nil {
			real = dir
		}
		if looked[real] {
			continue
		}
		looked[real] = true
		common, ok, err := CommonDir(ctx, dir)
		if err == nil && !ok {
			env.Note("git can't open " + dir + ", so it is left out; run git status there to see why.")
			continue
		}
		if err == nil && !seen[common] {
			seen[common] = true
			if ok, err = wanted(ctx, dir, repo); ok {
				clones = append(clones, dir)
			}
		}
		if err != nil {
			env.Note(err.Error() + ". It is left out.")
		}
	}
	return clones
}

// around returns the nearest folder with a .git, from dir upwards, without asking git; "" when there is none.
func around(dir string) string {
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(dir + "/.git"); err == nil {
			return dir
		}
		if dir == filepath.Dir(dir) {
			return ""
		}
	}
}

// wanted says whether the clone at dir is one of repo, or of any repo when that is "".
func wanted(ctx context.Context, dir, repo string) (bool, error) {
	if release, err := IsRelease(ctx, dir); release || err != nil {
		return false, err
	}
	found, err := Repo(ctx, dir)
	return found != "" && (repo == "" || jsontext.Lower(found) == jsontext.Lower(repo)), err
}
