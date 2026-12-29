// Package launchd has programs that macOS's launchd starts on a schedule or keeps running: their plist,
// loading and unloading them, for hopper wake, worktree prune and map.
package launchd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Agent is a program that launchd starts.
type Agent struct {
	Label    string
	Path     string // the PATH it gets
	Log      string
	Args     []string // the program and its arguments
	Schedule string   // the plist's XML that says when it runs
	// Env are more variables it gets, after PATH: launchd passes on none of the shell's.
	Env []Var
	// Wait says to wait until a stopped agent has gone: launchd doesn't load one whose old process is
	// still stopping.
	Wait bool
}

// Var is a variable of an agent's environment.
type Var struct{ Name, Value string }

// sentence is an error that the user reads as it is.
type sentence string

func (s sentence) Error() string { return string(s) }

// ErrNone says that the agent isn't installed.
var ErrNone = errors.New("the agent isn't installed")

// OnMac asks uname, not Go, so that the tests can be on either system.
func OnMac(ctx context.Context) bool {
	out, err := proc.Run(ctx, proc.Cmd{Name: "uname", Args: []string{"-s"}, Timeout: time.Minute})
	return err == nil && strings.TrimSpace(string(out)) == "Darwin"
}

// SearchPath is the PATH for an agent: the folders of its programs, then /usr/bin:/bin. The PATH that
// launchd, systemd or cron gives a job may have none of them. All are absolute: a relative entry in the
// shell's PATH means another folder there.
func SearchPath(programs ...string) string {
	var dirs []string
	for _, program := range append(programs, "/usr/bin/.", "/bin/.") {
		if dir := filepath.Dir(program); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return strings.Join(dirs, ":")
}

var forXML = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Plist is the agent's file.
func (a Agent) Plist() string {
	var args, env strings.Builder
	for _, arg := range a.Args {
		args.WriteString("<string>" + forXML.Replace(arg) + "</string>")
	}
	for _, v := range a.Env {
		env.WriteString("<key>" + v.Name + "</key><string>" + forXML.Replace(v.Value) + "</string>")
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + a.Label + `</string>
  <key>ProgramArguments</key>
  <array>` + args.String() + `</array>
  ` + a.Schedule + `
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>` + forXML.Replace(a.Path) + `</string>` + env.String() + `</dict>
  <key>StandardOutPath</key><string>` + forXML.Replace(a.Log) + `</string>
  <key>StandardErrorPath</key><string>` + forXML.Replace(a.Log) + `</string>
</dict>
</plist>
`
}

func (a Agent) file(env run.Env) string {
	return filepath.Join(env.Getenv("HOME"), "Library", "LaunchAgents", a.Label+".plist")
}

func domain() string { return "gui/" + strconv.Itoa(os.Geteuid()) }

// launchctl runs launchctl and returns what it prints.
func launchctl(ctx context.Context, stderr io.Writer, args ...string) (string, error) {
	out, err := proc.Run(ctx, proc.Cmd{Name: "launchctl", Args: args, Stderr: stderr, Timeout: time.Minute})
	return string(out), err
}

// stop unloads the agent. That fails for one that isn't loaded, which is as good.
func (a Agent) stop(ctx context.Context, env run.Env) error {
	job := domain() + "/" + a.Label
	_, _ = launchctl(ctx, nil, "bootout", job)
	if !a.Wait {
		return nil
	}
	for range 300 {
		if _, err := launchctl(ctx, nil, "print", job); err != nil {
			return ctx.Err()
		}
		if err := env.Clock.Sleep(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
	return sentence(fmt.Sprintf("the agent %s is still stopping after 30 seconds; run this command again in a minute.", a.Label))
}

// Write writes the agent's file, and the folder of its log, without loading it: launchd loads it at the next
// login. It returns the file; an error is the sentence for the user.
func (a Agent) Write(env run.Env) (string, error) {
	file := a.file(env)
	for _, dir := range []string{filepath.Dir(file), filepath.Dir(a.Log)} {
		if err := os.MkdirAll(dir, 0o777); err != nil {
			return "", errors.New("can't create " + dir)
		}
	}
	if err := files.Publish(file, a.Plist()); err != nil {
		return "", errors.New("can't write " + file)
	}
	return file, nil
}

// Install writes the agent's file, loads it and returns the file. What launchctl prints goes to out. An error
// is the sentence for the user.
func (a Agent) Install(ctx context.Context, env run.Env, out io.Writer) (string, error) {
	file, err := a.Write(env)
	if err != nil {
		return "", err
	}
	if err := a.stop(ctx, env); err != nil {
		return "", err
	}
	said, err := launchctl(ctx, env.Stderr, "bootstrap", domain(), file)
	if _, failed := io.WriteString(out, said); failed != nil {
		return "", fmt.Errorf("can't print what launchctl says: %w", failed)
	}
	if err != nil {
		return "", sentence(fmt.Sprintf("launchctl couldn't load %s; see its message above.", file))
	}
	return file, nil
}

// Uninstall unloads the agent, removes its file and returns that. An error is ErrNone, or the sentence for
// the user.
func (a Agent) Uninstall(ctx context.Context, env run.Env) (string, error) {
	file := a.file(env)
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return "", ErrNone
	}
	if err := a.stop(ctx, env); err != nil {
		return "", err
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", errors.New("can't remove " + file)
	}
	return file, nil
}

// Pid returns the agent's process now, or "" when it has none or isn't loaded.
func (a Agent) Pid(ctx context.Context) string {
	out, err := launchctl(ctx, nil, "print", domain()+"/"+a.Label)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		if pid, ok := strings.CutPrefix(line, "\tpid = "); ok && digits(pid) {
			return pid
		}
	}
	return ""
}

func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// File is where the agent's plist is.
func (a Agent) File(env run.Env) string { return a.file(env) }
