// Package mapserver is the live map's server, built from the checkout's map/ folder into this user's state
// folder: where it is, whether it must be built again, and building it. hopper map runs it, and hopper
// doctor says whether it can.
package mapserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// buildLimit is how long a build may take: the first one can download Go's own toolchain.
const buildLimit = 30 * time.Minute

// Dir is the map's own folder: the built server, its copy of the board and the token of its private link.
func Dir(env run.Env) (string, error) {
	state, err := env.StateDir()
	return state + "/map", err
}

// Binary is the built server in the map's folder.
func Binary(dir string) string { return dir + "/hopper-map" }

// Outdated says whether the server must be built: there is none, it is of another checkout, or something
// in the checkout's map/ is newer (a folder is, after a file in it was deleted).
func Outdated(home, dir string) bool {
	bin := Binary(dir)
	info, err := os.Stat(bin)
	if err != nil || info.Mode()&0o111 == 0 || info.IsDir() {
		return true
	}
	src, err := os.ReadFile(bin + ".src")
	if err != nil || strings.TrimRight(string(src), "\n") != home {
		return true
	}
	built := info.ModTime()
	newer := errors.New("newer")
	err = filepath.WalkDir(home+"/map", func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil // as find, which says so on stderr, and goes on
		}
		if i, err := entry.Info(); err == nil && i.ModTime().After(built) {
			return newer
		}
		return nil
	})
	return err == newer
}

// Failure is a reason the server couldn't be built, for the user as it is.
type Failure string

func (f Failure) Error() string { return string(f) }

// Build builds the server when it must be. What go says goes to out and stderr. An error is a Failure.
func Build(ctx context.Context, env run.Env, home, dir string) error {
	if !Outdated(home, dir) {
		return nil
	}
	if !proc.Find("go") {
		return Failure("the map needs Go: install it (brew install go, or https://go.dev/dl) and run hopper map again.")
	}
	bin := Binary(dir)
	fresh := fmt.Sprintf("%s.new.%d", bin, os.Getpid())
	start := fresh + ".start"
	if os.MkdirAll(dir, 0o700) != nil || os.WriteFile(start, nil, 0o600) != nil {
		return Failure("can't write in " + dir + ".")
	}
	begun, err := os.Stat(start)
	if err != nil {
		return Failure("can't write in " + dir + ".")
	}
	env.Note("building the map. The first time, Go may also download the version it needs.")
	out, err := proc.Run(ctx, proc.Cmd{Name: "go", Args: []string{"build", "-C", home + "/map", "-trimpath", "-buildvcs=false", "-o", fresh, "."},
		Stderr: env.Stderr, Timeout: buildLimit})
	_, _ = env.Stdout.Write(out) // what go printed, where the shell let it go
	if err != nil {
		_ = os.Remove(fresh)
		_ = os.Remove(start)
		return Failure("couldn't build the map (see above); fix that and run hopper map again.")
	}
	// Dated from the build's start, so an edit made during it counts as newer. The checkout's name is
	// gone while the server changes: cut off in between, the next run builds again.
	at := begun.ModTime()
	if os.Chtimes(fresh, at, at) != nil || remove(start) != nil || remove(bin+".src") != nil ||
		os.Rename(fresh, bin) != nil || os.WriteFile(bin+".src", []byte(home+"\n"), 0o666) != nil {
		return Failure("couldn't put the map's server in " + bin + ".")
	}
	return nil
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
