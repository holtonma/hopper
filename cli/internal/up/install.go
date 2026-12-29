package up

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/launchd"
	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// hopper up install runs hopper up --wait once after each boot or login: a launchd agent on macOS, and on
// Linux a systemd user service that it prints for the user to install, as hopper health install does. It
// says what must be true for that to work, and checks each, but never fixes one.

const (
	agentLabel = "com.github.holtonma.hopper.up"
	unitName   = "hopper-up.service"
	checkLimit = 30 * time.Second
)

// passed is what hopper up gets from the shell that installs it: another config, state folder or gh login
// otherwise. Never a token.
var passed = []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "TZ", "GH_CONFIG_DIR"}

// For the tests: whether this is macOS, and this user's id.
var (
	onMac = launchd.OnMac
	uid   = os.Getuid
)

// searched are the programs whose folders the job's PATH has, after the shell's own folders.
var searched = []string{"go", "rex", "rex-pair", "gh", "git", "jq", "claude"}

func agent(env run.Env) (launchd.Agent, error) {
	state, err := env.StateDir()
	if err != nil {
		return launchd.Agent{}, err
	}
	home := env.Getenv("HOPPER_HOME") // set by lib/hopper/go.sh
	if home == "" {
		return launchd.Agent{}, errors.New("can't tell where hopper is installed; run this as hopper up install")
	}
	for _, name := range []string{"rex", "rex-pair"} {
		if !proc.Find(name) {
			return launchd.Agent{}, errors.New(name + " isn't on PATH; hopper up needs it to bring sessions back")
		}
	}
	if !gh.Installed() {
		return launchd.Agent{}, errors.New("gh isn't on PATH; hopper up needs it to check GitHub (https://cli.github.com)")
	}
	hopper := home + "/bin/hopper"
	a := launchd.Agent{Label: agentLabel, Log: state + "/up.log", Args: []string{hopper, "up", "--wait"},
		Path: searchPath(env, hopper), Schedule: "<key>RunAtLoad</key><true/>"}
	for _, name := range passed {
		if value := env.Getenv(name); value != "" {
			a.Env = append(a.Env, launchd.Var{Name: name, Value: value})
		}
	}
	return a, nil
}

// searchPath keeps the shell's order, so that rex-pair and Claude find what they find when hopper up runs by
// hand: hopper's folder, the shell's absolute folders, the folders of the programs found through a relative
// one, and /usr/bin and /bin last.
func searchPath(env run.Env, hopper string) string {
	var dirs []string
	add := func(dir string) {
		if dir = filepath.Clean(dir); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	add(filepath.Dir(hopper))
	for _, dir := range strings.Split(env.Getenv("PATH"), ":") {
		if filepath.IsAbs(dir) {
			add(dir)
		}
	}
	for _, name := range searched {
		if path, err := proc.Path(name); err == nil {
			add(filepath.Dir(path))
		}
	}
	add("/usr/bin")
	add("/bin")
	return strings.Join(dirs, ":")
}

func say(env run.Env, text string) int {
	if _, err := env.Stdout.Write([]byte(text)); err != nil {
		return env.Fail(run.Error, "can't print what was done.")
	}
	return run.OK
}

func install(ctx context.Context, args []string, env run.Env) int {
	dry := false
	for _, arg := range args {
		if arg != "--dry-run" {
			return env.Fail(run.Usage, "usage: hopper up install [--dry-run]")
		}
		dry = true
	}
	a, err := agent(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	mac := onMac(ctx)
	if _, err := env.Stderr.Write([]byte(checks(ctx, env, mac))); err != nil {
		return env.Fail(run.Error, "can't print the checks.")
	}
	switch {
	case !mac:
		return say(env, unit(a))
	case dry:
		return say(env, a.Plist())
	}
	file, err := a.Write(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	return say(env, "installed "+file+": hopper up runs once after each login, not now (log: "+a.Log+")\n")
}

func uninstall(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "usage: hopper up uninstall")
	}
	if !onMac(ctx) {
		return env.Fail(run.Nothing, "hopper didn't install the systemd service, so remove it yourself: "+
			"systemctl --user disable "+unitName+", then delete "+unitName+" in ~/.config/systemd/user.")
	}
	file, err := launchd.Agent{Label: agentLabel}.Uninstall(ctx, env)
	if errors.Is(err, launchd.ErrNone) {
		return env.Fail(run.Nothing, "the up agent isn't installed.")
	}
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return say(env, "removed "+file+"\n")
}

// checks are what must be true for hopper up to work by itself, each on a line: ok, not yet (with the
// fix), or can't tell.
func checks(ctx context.Context, env run.Env, mac bool) string {
	var b strings.Builder
	line := func(kind, text string) { b.WriteString("hopper up install: " + kind + ": " + text + "\n") }
	if mac {
		line("note", "on a Mac it runs after you log in; for a Mac that restarts by itself, turn on automatic login")
	} else {
		line(lingering(ctx))
	}
	client := gh.New(env)
	if _, err := client.User(ctx); errors.Is(err, gh.ErrUnreachable) {
		line("not yet", "GitHub can't be reached from here now; check the network")
	} else if err != nil {
		line("not yet", "GitHub refuses gh's login now; sign in with gh auth login first")
	}
	store, err := client.LoginStore(ctx)
	line(where(store, err, mac))
	switch state, err := panes.HookState(ctx, checkLimit); {
	case err != nil:
		line("can't tell", "couldn't ask Rex whether its hook for Claude Code is installed ("+err.Error()+"); rex skill status tells")
	case state == "current":
		line("ok", "Rex's hook for Claude Code is installed, so Rex resumes Claude in its panes after a restart")
	default:
		line("not yet", "Rex's hook for Claude Code is "+state+", so Rex can't resume Claude after a restart; run rex skill setup --agent claude")
	}
	line("also", "Rex's server must start by itself too (on Linux: rex server install); hopper up waits for it up to 15 minutes")
	return b.String()
}

// lingering asks systemd whether this user's services start at boot, without a login.
func lingering(ctx context.Context) (string, string) {
	out, err := proc.Run(ctx, proc.Cmd{Name: "loginctl", Args: []string{"show-user", strconv.Itoa(uid()), "--property=Linger", "--value"},
		Timeout: checkLimit})
	switch answer := strings.TrimSpace(string(out)); {
	case err == nil && answer == "yes":
		return "ok", "lingering is on, so systemd starts the service at boot, without a login"
	case err == nil && answer == "no":
		return "not yet", "lingering is off, so the service would run only once you log in; turn it on with loginctl enable-linger"
	}
	return "can't tell", "can't tell whether lingering is on; check with loginctl show-user"
}

// where says whether the place gh keeps its login works at boot, with nobody there to sign in.
func where(store string, err error, mac bool) (string, string) {
	fix := "gh auth login"
	if !mac {
		fix += " --insecure-storage"
	}
	switch {
	case err != nil:
		return "can't tell", "can't tell where gh keeps its login; gh auth status tells"
	case store == "keyring" && mac:
		return "ok", "gh keeps its login in the keychain, which opens when you log in, before hopper up runs"
	case store == "keyring":
		return "not yet", "gh keeps its login in the system keyring, which stays locked after a boot until you sign in, " +
			"and hopper up waits until then; " + fix + " keeps it in gh's own file instead"
	case filepath.IsAbs(store):
		return "ok", "gh keeps its login in its own file " + store + ", which a boot doesn't lock"
	case strings.Trim(store, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") == "":
		return "not yet", "your shell hands gh its login in " + store + ", which the service won't have; log in with " + fix
	}
	return "can't tell", "can't tell where gh keeps its login (gh auth status says " + store + ")"
}

var forUnit = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%")

// unit is the systemd service that runs hopper up once at boot. The journal keeps what it prints.
func unit(a launchd.Agent) string {
	var b strings.Builder
	b.WriteString(`# Save the file below in ~/.config/systemd/user/, then run:
#   systemctl --user daemon-reload
#   systemctl --user enable ` + unitName + `
# Not --now: it runs at the next boot. Run hopper up by hand to bring sessions back now.
# Its log: journalctl --user -u hopper-up

# ` + unitName + `
[Unit]
Description=hopper up: bring conductors and lanes back after a boot
After=rex.socket rex.service

[Service]
Type=simple
ExecStart="` + forUnit.Replace(a.Args[0]) + `" ` + strings.Join(a.Args[1:], " ") + `
Environment="PATH=` + forUnit.Replace(a.Path) + `"
`)
	for _, v := range a.Env {
		b.WriteString(`Environment="` + v.Name + "=" + forUnit.Replace(v.Value) + "\"\n")
	}
	b.WriteString(`SuccessExitStatus=3

[Install]
WantedBy=default.target
`)
	return b.String()
}
