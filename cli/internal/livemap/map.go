// Package livemap is hopper map: the live map, its server built from the checkout's map/ folder and kept
// running by launchd if the user wants, and hopper map --json, what it draws: one snapshot of every repo's
// hopper and trains, from one board read, the local train state and the lane records. It changes nothing
// but, with --board-max-age, its own copy of the board. The format is in docs/map.md. hopper map --lan
// serves the map to other devices too, to whoever has the private link (--link, --new-token).
package livemap

import (
	"context"
	"errors"
	"regexp"
	"strconv"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// defaultPort is where the map is when no --port says.
const defaultPort = "7811"

var (
	portNumber = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)
	seconds    = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})$`)
)

// Run is hopper map.
func Run(ctx context.Context, args []string, env run.Env) int {
	if missing := run.Basics(proc.Find); missing != "" {
		return env.Fail(run.Error, missing)
	}
	if len(args) > 0 {
		switch args[0] {
		case "install":
			return exit(env, install(ctx, args[1:], env))
		case "uninstall":
			return exit(env, uninstall(ctx, args[1:], env))
		}
	}
	return exit(env, live(ctx, args, env))
}

// exit tells the user what went wrong, and returns the exit code.
func exit(env run.Env, err error) int {
	var f failure
	switch {
	case err == nil:
		return run.OK
	case errors.As(err, &f):
		return env.Fail(f.code, f.message)
	}
	return env.Fail(run.Error, err.Error())
}

func usage(message string) error { return failure{run.Usage, message} }

// port checks the value of --port, which args start with.
func port(args []string) (string, error) {
	if len(args) < 2 {
		return "", usage("--port needs a number.")
	}
	n, err := strconv.Atoi(args[1])
	if !portNumber.MatchString(args[1]) || err != nil || n > 65535 {
		return "", usage("--port takes a number from 1 to 65535: " + args[1])
	}
	return args[1], nil
}

func live(ctx context.Context, args []string, env run.Env) error {
	var repo, age, at, mode string
	json, browser := false, true
	for len(args) > 0 {
		switch a := args[0]; a {
		case "--json":
			json = true
			args = args[1:]
		case "--repo":
			if len(args) < 2 {
				return usage("--repo needs a value.")
			}
			if !refs.ValidRepo(args[1]) {
				return usage("--repo takes owner/repo: " + args[1])
			}
			repo = args[1]
			args = args[2:]
		case "--board-max-age":
			if len(args) < 2 {
				return usage("--board-max-age needs a number of seconds.")
			}
			if !seconds.MatchString(args[1]) {
				return usage("--board-max-age takes seconds, like 60: " + args[1])
			}
			age = args[1]
			args = args[2:]
		case "--port":
			p, err := port(args)
			if err != nil {
				return err
			}
			at = p
			args = args[2:]
		case "--no-open":
			browser = false
			args = args[1:]
		case "--lan", "--link", "--new-token":
			if mode != "" && mode != a {
				return usage(mode + " and " + a + " don't go together.")
			}
			mode = a
			args = args[1:]
		default:
			return usage("unknown option for map: " + a + " (see hopper map --help)")
		}
	}
	if !json {
		if repo != "" || age != "" {
			return usage("--repo and --board-max-age go with --json.")
		}
		if mode == "--link" && !browser {
			return usage("--no-open doesn't go with --link.")
		}
		if mode == "--new-token" && (at != "" || !browser) {
			return usage("--new-token takes no other option.")
		}
		if at == "" {
			at = defaultPort
		}
		switch mode {
		case "--new-token":
			if err := newToken(env); err != nil {
				return err
			}
			say(env, "The map has a new private link; the old one and every device that used it are shut out.")
			say(env, "To print the new link: hopper map --link (with the map's --port, if it has one).")
			return nil
		case "--link":
			return link(ctx, env, at)
		case "--lan":
			return serve(ctx, env, at, false, true)
		}
		return serve(ctx, env, at, browser, false)
	}
	if at != "" || mode != "" || !browser {
		return usage("--port, --no-open, --lan, --link and --new-token don't go with --json.")
	}
	maxAge, _ := strconv.ParseInt(age, 10, 64) // at most six digits, checked above; "" is 0, and unused
	return snapshot(ctx, env, repo, maxAge, age != "")
}
