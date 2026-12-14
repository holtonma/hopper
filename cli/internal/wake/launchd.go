package wake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

const label = "com.github.holtonma.hopper.wake"

var forXML = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// plist is the launchd agent.
func (a agent) plist() string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + label + `</string>
  <key>ProgramArguments</key>
  <array><string>` + forXML.Replace(a.hopper) + `</string><string>wake</string><string>run</string></array>
  <key>StartInterval</key><integer>300</integer>
  <key>RunAtLoad</key><true/>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>` + forXML.Replace(a.path) + `</string></dict>
  <key>StandardOutPath</key><string>` + forXML.Replace(a.log) + `</string>
  <key>StandardErrorPath</key><string>` + forXML.Replace(a.log) + `</string>
</dict>
</plist>
`
}

func plistFile(env run.Env) string {
	return filepath.Join(env.Getenv("HOME"), "Library", "LaunchAgents", label+".plist")
}

// launchctl runs launchctl. What it says goes to stderr, or to nobody when that is nil.
func launchctl(ctx context.Context, env run.Env, stderr io.Writer, args ...string) error {
	out, err := proc.Run(ctx, proc.Cmd{Name: "launchctl", Args: args, Stderr: stderr, Timeout: time.Minute})
	if stderr != nil && len(out) > 0 {
		print(env, string(out))
	}
	return err
}

// unload stops the agent. It fails for one that isn't loaded, which is as good.
func unload(ctx context.Context, env run.Env) {
	_ = launchctl(ctx, env, nil, "bootout", domain()+"/"+label)
}

func domain() string { return "gui/" + strconv.Itoa(os.Geteuid()) }

func (a agent) installLaunchd(ctx context.Context, env run.Env) int {
	file := plistFile(env)
	for _, dir := range []string{filepath.Dir(file), filepath.Dir(a.log)} {
		if err := os.MkdirAll(dir, 0o777); err != nil {
			return env.Fail(run.Error, "can't create "+filepath.Dir(file))
		}
	}
	if err := files.Publish(file, a.plist()); err != nil {
		return env.Fail(run.Error, "can't write "+file)
	}
	unload(ctx, env)
	if err := launchctl(ctx, env, env.Stderr, "bootstrap", domain(), file); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("launchctl couldn't load %s; see its message above.", file))
	}
	return say(env, fmt.Sprintf("installed %s: hopper wake run every 5 minutes (log: %s)", file, a.log))
}

func uninstallLaunchd(ctx context.Context, env run.Env) int {
	file := plistFile(env)
	if !isFile(file) {
		return env.Fail(run.Nothing, "the wake agent isn't installed.")
	}
	unload(ctx, env)
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return env.Fail(run.Error, "can't remove "+file)
	}
	return say(env, "removed "+file)
}
