package wake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	unit         = "hopper-wake" // the systemd service and timer
	timerUnit    = unit + ".timer"
	serviceUnit  = unit + ".service"
	systemdLimit = 90 * time.Second
)

// systemctl asks this user's systemd. The answer is without the line ends at its end, and counts also
// when systemctl fails.
func systemctl(ctx context.Context, stderr io.Writer, args ...string) (string, error) {
	out, err := proc.Run(ctx, proc.Cmd{
		Name: "systemctl", Args: append([]string{"--user"}, args...), Stderr: stderr, Timeout: systemdLimit,
	})
	return strings.TrimRight(string(out), "\n"), err
}

// order has systemd do something, with what it says going to the user.
func order(ctx context.Context, env run.Env, args ...string) error {
	out, err := systemctl(ctx, env.Stderr, args...)
	if out != "" {
		say(env, out)
	}
	return err
}

// hasSystemd says whether this user's systemd answers. Not is-system-running: one failed unit of any
// kind makes that fail.
func hasSystemd(ctx context.Context) bool {
	_, err := systemctl(ctx, nil, "show-environment")
	return err == nil
}

func timerState(ctx context.Context) string {
	state, _ := systemctl(ctx, nil, "is-active", timerUnit) // it fails for every state but active
	return state
}

// unitDirs are the folders the units can be in: the shell's, the usual one, and where systemd has them
// from. The shell that installed them may have had another XDG_CONFIG_HOME.
func unitDirs(ctx context.Context, env run.Env) []string {
	usual := env.Getenv("HOME") + "/.config"
	shells := env.Getenv("XDG_CONFIG_HOME")
	if shells == "" {
		shells = usual
	}
	dirs := []string{shells + "/systemd/user", usual + "/systemd/user"}
	for _, name := range []string{timerUnit, serviceUnit} {
		file, err := systemctl(ctx, nil, "show", "-p", "FragmentPath", "--value", name)
		if dir, ok := strings.CutSuffix(file, "/"+name); ok && err == nil {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// unitDir is the folder to install in: the first that systemd reads. It doesn't see what the shell
// exports, so XDG_CONFIG_HOME counts only when systemd lists that folder too.
func unitDir(ctx context.Context, env run.Env) string {
	paths, err := systemctl(ctx, nil, "show", "-p", "UnitPath", "--value")
	if err != nil {
		paths = ""
	}
	for _, dir := range unitDirs(ctx, env) {
		if strings.Contains(" "+paths+" ", " "+dir+" ") {
			return dir
		}
	}
	return env.Getenv("HOME") + "/.config/systemd/user"
}

// quoted is for a double-quoted value in a unit file.
var quoted = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`)

// service is the oneshot that the timer starts. The variables that say where hopper's files are, and TZ,
// are passed on when set. The time limit is for a rex that hangs: no other run starts meanwhile.
func (a agent) service(env run.Env) string {
	var b strings.Builder
	b.WriteString(`[Unit]
Description=hopper wake run: resume sessions stopped at a usage limit

[Service]
Type=oneshot
TimeoutStartSec=4min
Environment="PATH=` + quoted.Replace(a.path) + `"
`)
	for _, name := range []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "TZ"} {
		if value := env.Getenv(name); value != "" {
			b.WriteString(`Environment="` + name + `=` + quoted.Replace(value) + "\"\n")
		}
	}
	log := strings.ReplaceAll(a.log, "%", "%%") // not a quoted value
	b.WriteString(`ExecStart="` + quoted.Replace(a.hopper) + `" wake run
StandardOutput=append:` + log + `
StandardError=append:` + log + `
`)
	return b.String()
}

const timer = `[Unit]
Description=hopper wake run every 5 minutes

[Timer]
OnActiveSec=0
OnCalendar=*:0/5

[Install]
WantedBy=timers.target
`

func (a agent) showUnits(ctx context.Context, env run.Env) int {
	dir := unitDir(ctx, env)
	return print(env, "# "+dir+"/"+serviceUnit+"\n"+a.service(env)+"\n# "+dir+"/"+timerUnit+"\n"+timer)
}

func (a agent) installSystemd(ctx context.Context, env run.Env) int {
	dir := unitDir(ctx, env)
	for _, d := range []string{dir, filepath.Dir(a.log)} {
		if err := os.MkdirAll(d, 0o777); err != nil {
			return env.Fail(run.Error, fmt.Sprintf("can't create %s or %s", dir, filepath.Dir(a.log)))
		}
	}
	for _, f := range []struct{ name, text string }{{serviceUnit, a.service(env)}, {timerUnit, timer}} {
		if err := files.Publish(dir+"/"+f.name, f.text); err != nil {
			return env.Fail(run.Error, fmt.Sprintf("can't write %s/%s", dir, f.name))
		}
	}
	if err := order(ctx, env, "daemon-reload"); err != nil {
		return env.Fail(run.Error, "systemd couldn't reload its units; see its message above.")
	}
	if err := order(ctx, env, "enable", timerUnit); err != nil {
		return env.Fail(run.Error, "systemd couldn't enable "+timerUnit+"; see its message above.")
	}
	// Not enable --now: that leaves a timer from an earlier install as it was.
	if err := order(ctx, env, "restart", timerUnit); err != nil {
		return env.Fail(run.Error, "systemd couldn't start "+timerUnit+"; see its message above.")
	}
	return say(env, strings.Join(append([]string{
		fmt.Sprintf("installed %s/%s: hopper wake run every 5 minutes (log: %s)", dir, timerUnit, a.log),
	}, timerNotes(ctx)...), "\n"))
}

var cronLine = regexp.MustCompile(`(?m)^[^\n]*hopper wake run`)
var cronComment = regexp.MustCompile(`^\s*#`)

// timerNotes say what can keep the timer from working as expected: lingering, and an old cron line.
func timerNotes(ctx context.Context) []string {
	var notes []string
	// No answer from any of these is an answer too.
	user, _ := proc.Run(ctx, proc.Cmd{Name: "id", Args: []string{"-un"}, Timeout: time.Minute})
	linger, _ := proc.Run(ctx, proc.Cmd{
		Name: "loginctl", Args: []string{"show-user", strings.TrimSpace(string(user)), "-p", "Linger", "--value"}, Timeout: time.Minute,
	})
	switch strings.TrimRight(string(linger), "\n") {
	case "yes":
	case "no":
		notes = append(notes, "Lingering is off, so the timer stops when you log out. To keep it running: loginctl enable-linger")
	default:
		notes = append(notes, "Couldn't tell whether lingering is on; if it's off, the timer stops when you log out. To turn it on: loginctl enable-linger")
	}
	crontab, _ := proc.Run(ctx, proc.Cmd{Name: "crontab", Args: []string{"-l"}, Timeout: time.Minute})
	if slices.ContainsFunc(cronLine.FindAllString(string(crontab), -1), func(line string) bool { return !cronComment.MatchString(line) }) {
		notes = append(notes, "Your crontab runs hopper wake run too; remove that line with crontab -e")
	}
	return notes
}

func uninstallSystemd(ctx context.Context, env run.Env) int {
	up := hasSystemd(ctx)
	dirs := unitDirs(ctx, env)
	found := ""
	for _, dir := range dirs {
		if isFile(dir+"/"+timerUnit) || isFile(dir+"/"+serviceUnit) {
			found = dir
		}
	}
	if found == "" && !up {
		return env.Fail(run.Nothing, fmt.Sprintf("the wake agent isn't in %s/.config/systemd/user, and systemd can't be asked; "+
			"if you installed it with another XDG_CONFIG_HOME, set that and try again.", env.Getenv("HOME")))
	}
	if found == "" && timerState(ctx) != "active" { // it can still run without its files
		return env.Fail(run.Nothing, "the wake agent isn't installed.")
	}
	if up {
		// Both fail for a timer that isn't there, as after a partial install, so what counts is whether it
		// still runs. A pass that is going may finish.
		_, _ = systemctl(ctx, nil, "stop", timerUnit)
		_, _ = systemctl(ctx, nil, "disable", timerUnit)
		switch timerState(ctx) {
		case "inactive", "failed", "unknown":
		default:
			return env.Fail(run.Error, fmt.Sprintf("systemd couldn't stop %[1]s, so its files were kept; run systemctl --user stop %[1]s, then try again.", timerUnit))
		}
	}
	for _, dir := range dirs {
		for _, name := range []string{timerUnit, serviceUnit, "timers.target.wants/" + timerUnit} {
			if err := os.Remove(dir + "/" + name); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				return env.Fail(run.Error, fmt.Sprintf("can't remove %s's files in %s", unit, dir))
			}
		}
	}
	if !up {
		if code := say(env, "couldn't reach systemd, so a timer that is already running stops at the next logout or reboot"); code != run.OK {
			return code
		}
	} else if err := order(ctx, env, "daemon-reload"); err != nil {
		return env.Fail(run.Error, "systemd couldn't reload its units; see its message above.")
	}
	if found == "" {
		return say(env, "stopped "+timerUnit+"; its files were already gone")
	}
	return say(env, "removed "+found+"/"+timerUnit)
}
