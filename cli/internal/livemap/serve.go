package livemap

import (
	"context"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/launchd"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/mapserver"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// What the opener tries: 100 times, a tenth of a second apart.
const (
	tries = 100
	pause = 100 * time.Millisecond
)

// These are proc.Exec and proc.Start; the tests see what would run.
var (
	become = proc.Exec
	start  = proc.Start
)

// open says whether something on this machine answers on port.
func open(port string) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 2*time.Second)
	if err != nil {
		return false
	}
	_ = c.Close() // only a look
	return true
}

func say(env run.Env, line string) {
	_, _ = fmt.Fprintln(env.Stdout, line) // there is nowhere to say that this failed
}

// home is the checkout that hopper runs from.
func home(env run.Env) string { return env.Getenv("HOPPER_HOME") }

// serve becomes the map's server on port. With lan, for other devices too, which need the private link.
func serve(ctx context.Context, env run.Env, port string, browser, lan bool) error {
	rotateLog(env) // first: a start that fails is tried again and again by launchd
	cfg, err := config.Load(env)
	if err != nil {
		return fail(err.Error())
	}
	if _, err := cfg.Project(); err != nil {
		return fail(err.Error())
	}
	url := "http://127.0.0.1:" + port + "/"
	if open(port) {
		if agentHolds(ctx, env, port) {
			if a, err := agent(env); err == nil { // agentHolds found it, so it has none
				if text, err := os.ReadFile(a.File(env)); err == nil && strings.Contains(string(text), "<string>--lan</string>") {
					url = "the link that hopper map --link --port " + port + " prints"
				}
			}
			return fail("the map that hopper map install set up is already running on port " + port + ": open " + url +
				". To change its options, run hopper map install again; to stop it, hopper map uninstall.")
		}
		if lan {
			return fail("port " + port + " is in use. If that is the map, stop it first; if not, pick another with hopper map --lan --port N.")
		}
		return fail("port " + port + " is in use. If that is the map, open " + url + "; if not, pick another with hopper map --port N.")
	}
	dir, err := build(ctx, env)
	if err != nil {
		return err
	}
	log, err := events.DisplayPath(env)
	if err != nil {
		return fail(err.Error())
	}
	args := []string{"--hopper", home(env) + "/bin/hopper", "--events", log, "--port", port}
	if lan {
		if _, err := os.Lstat(tokenFile(dir)); err != nil {
			if err := newToken(env); err != nil {
				return err
			}
		}
		args = append(args, "--lan", "--token-file", tokenFile(dir), "--name", host(ctx))
		// Output that goes to a file or another program would keep the link.
		if terminal(env.Stdout) {
			args = append(args, "--show-link")
		}
	}
	if browser {
		opener := "xdg-open"
		if launchd.OnMac(ctx) {
			opener = "open"
		}
		if proc.Find(opener) {
			// Once the server answers; our pid is the server's after the exec below.
			if self, err := os.Executable(); err == nil {
				// Without it there is no browser, as when the opener is missing.
				_ = start(proc.Cmd{Name: "hopper-cli", Path: self, Args: []string{"map-open", fmt.Sprint(os.Getpid()), port, url, opener}})
			}
		}
	}
	return become(proc.Cmd{Name: "hopper-map", Path: mapserver.Binary(dir), Args: args})
}

// link becomes the server's command that prints the links.
func link(ctx context.Context, env run.Env, port string) error {
	dir, err := mapserver.Dir(env)
	if err != nil {
		return fail(err.Error())
	}
	if _, err := os.Lstat(tokenFile(dir)); err != nil {
		return fail("there is no private link yet; start the map with hopper map --lan first.")
	}
	if _, err := build(ctx, env); err != nil {
		return err
	}
	return become(proc.Cmd{Name: "hopper-map", Path: mapserver.Binary(dir),
		Args: []string{"--link", "--token-file", tokenFile(dir), "--name", host(ctx), "--port", port}})
}

// build builds the server when it must be, and returns the map's folder.
func build(ctx context.Context, env run.Env) (string, error) {
	dir, err := mapserver.Dir(env)
	if err != nil {
		return "", fail(err.Error())
	}
	if err := mapserver.Build(ctx, env, home(env), dir); err != nil {
		return "", fail(err.Error())
	}
	return dir, nil
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// host is this machine's name on the local network, or "" when it can't be used in a link.
func host(ctx context.Context) string {
	name := ""
	if launchd.OnMac(ctx) {
		out, err := proc.Run(ctx, proc.Cmd{Name: "scutil", Args: []string{"--get", "LocalHostName"}, Timeout: time.Minute})
		if err == nil {
			name = strings.TrimRight(string(out), "\n")
		}
	}
	if name == "" {
		out, err := proc.Run(ctx, proc.Cmd{Name: "uname", Args: []string{"-n"}, Timeout: time.Minute})
		if err == nil {
			name = strings.TrimRight(string(out), "\n")
		}
	}
	name, _, _ = strings.Cut(name, ".")
	if !hostName.MatchString(name) {
		return ""
	}
	return name + ".local"
}

// RunOpen is the opener of hopper map, which the map starts before it becomes the server: map-open PID PORT
// URL OPENER. Once something answers on PORT it becomes OPENER (open or xdg-open) with URL; it gives up when
// PID, the server, has gone, or after ten seconds.
func RunOpen(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 4 || args[3] != "open" && args[3] != "xdg-open" {
		return env.Fail(run.Usage, "map-open takes PID PORT URL open|xdg-open; it is for hopper map only.")
	}
	pid, port, url, opener := args[0], args[1], args[2], args[3]
	for range tries {
		if !lock.Alive(pid) {
			return run.OK
		}
		if open(port) {
			var err error
			if opener == "open" {
				err = become(proc.Cmd{Name: "open", Args: []string{url}})
			} else {
				err = become(proc.Cmd{Name: "xdg-open", Args: []string{url}})
			}
			return exit(env, err)
		}
		if env.Clock.Sleep(ctx, pause) != nil {
			return run.OK
		}
	}
	return run.OK
}
