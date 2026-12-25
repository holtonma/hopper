package trainstate

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/proc"
)

// Working returns who has the train lock of a repo now, {doing, pid}, or nil. A live mark that doesn't
// say who it is counts too. depart takes the lock in shell (train_lock in lib/hopper/cmd_depart.sh), whose
// train_holder is the same as this.
//
// The lock is held for hours, so after a crash another program can have the holder's pid. Such a mark is
// cleared here, as lock_take only sees that its pid lives: but only when two whole answers of one kind
// differ. Whatever can't be read or compared is held.
func Working(ctx context.Context, dir string) any {
	folder := dir + "/train.lock"
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var holder *jsontext.Object
	var unnamed any
	for _, entry := range entries {
		pid, ok := strings.CutPrefix(entry.Name(), "pid.")
		mark := folder + "/" + entry.Name()
		if !ok || !WholePid.MatchString(pid) || !IsFile(mark) || !lock.Alive(pid) {
			continue
		}
		note := ReadObject(mark)
		was, now := "", ""
		if note != nil {
			was, _ = note.Get("proc").(string)
		}
		if was != "" {
			now = procID(ctx, runtime.GOOS, pid)
		}
		if now != "" && was == now {
			// Hopper itself, rather than the command it runs: that one is named only when it is alone.
			if holder == nil || !jsontext.Given(note.Get("command")) {
				holder = note
			}
			continue
		}
		if now != "" && kind(was) == kind(now) && cleared(mark, folder) {
			continue
		}
		if unnamed == nil {
			var o jsontext.Object
			o.Set("doing", nil)
			o.Set("pid", json.Number(pid))
			unnamed = &o
		}
	}
	if holder == nil {
		return unnamed
	}
	var o jsontext.Object
	o.Set("doing", holder.Get("doing"))
	o.Set("pid", holder.Get("pid"))
	return &o
}

// WholePid is what a process ID looks like.
var WholePid = regexp.MustCompile(`^[1-9][0-9]*$`)

// kind is the first word of a process's identity: only two of one kind can be compared.
func kind(id string) string {
	word, _, _ := strings.Cut(id, " ")
	return word
}

// cleared removes the mark of a process that is gone, and the lock's folder when nothing else is in it.
func cleared(mark, folder string) bool {
	if err := os.Remove(mark); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	// It fails while another has a mark there, or when it is gone; both are fine.
	_ = syscall.Rmdir(folder)
	return true
}

// procID says which process has this pid now: another one that gets the pid later gives another answer.
// It must give what proc_id in lib/hopper/cmd_depart.sh does, or nothing when it can't tell.
func procID(ctx context.Context, system, pid string) string {
	if system != "linux" {
		started := ProcessStarted(ctx, pid)
		if started == "" {
			return ""
		}
		return "ps " + started
	}
	// Not ps, whose start time can shift when the clock is corrected.
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	stat, err := os.ReadFile("/proc/" + pid + "/stat")
	if err != nil {
		return ""
	}
	return linuxID(string(boot), string(stat))
}

// ProcessStarted says when a process started, as process_started in lib/hopper/cmd_depart.sh does, or nothing when
// there is none.
func ProcessStarted(ctx context.Context, pid string) string {
	out, err := proc.Run(ctx, proc.Cmd{
		Name: "ps", Args: []string{"-o", "lstart=", "-p", pid}, Env: []string{"LC_ALL=C", "TZ=UTC"}, Timeout: 10 * time.Second,
	})
	if err != nil {
		return ""
	}
	return strings.TrimRight(spaces.ReplaceAllString(string(out), " "), "\n")
}

var spaces = regexp.MustCompile(` +`)

// Running says whether the process of a busy record still runs: the same one, not another that has its pid now. Its
// pid is a whole number, and it started when the record says. Assemble clears records that fail this, and the map
// shows only those that pass.
func Running(ctx context.Context, record *jsontext.Object) bool {
	pid, ok := record.Get("pid").(json.Number)
	started, _ := record.Get("started").(string)
	return ok && WholePid.MatchString(pid.String()) && lock.Alive(pid.String()) && started != "" &&
		started == ProcessStarted(ctx, pid.String())
}

// linuxID puts a process's identity together from the machine's boot ID and /proc/PID/stat.
func linuxID(boot, stat string) string {
	// After the program's name, which can hold spaces and brackets.
	end := strings.LastIndex(stat, ") ")
	if end < 0 {
		return ""
	}
	fields := strings.Split(stat[end+2:], " ")
	boot = strings.TrimRight(boot, "\n")
	if len(fields) < 20 || boot == "" {
		return ""
	}
	ticks := fields[19]
	if _, err := strconv.ParseUint(ticks, 10, 64); err != nil {
		return ""
	}
	return "linux " + boot + " " + ticks
}

// ProcID says which process has this pid now, as proc_id in lib/hopper/cmd_depart.sh does, or "" when it can't tell.
func ProcID(ctx context.Context, pid string) string { return ProcIDOn(ctx, runtime.GOOS, pid) }

// ProcIDOn is ProcID as on system, a GOOS: "darwin" asks ps.
func ProcIDOn(ctx context.Context, system, pid string) string { return procID(ctx, system, pid) }

// Holder returns the note of the live process that has the train lock in folder, other than self (a pid), or nil:
// nobody has it, or it can't be told who. It is train_holder in lib/hopper/cmd_depart.sh: a mark whose note's process
// is another one now, of the same kind, is cleared; whatever can't be read or compared is held. Hopper itself is
// named rather than the command it runs, which is only when it is alone.
func Holder(ctx context.Context, folder, self string) *jsontext.Object {
	return holder(ctx, folder, self, runtime.GOOS)
}

func holder(ctx context.Context, folder, self, system string) *jsontext.Object {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var found *jsontext.Object
	for _, entry := range entries {
		pid, ok := strings.CutPrefix(entry.Name(), "pid.")
		mark := folder + "/" + entry.Name()
		if !ok || pid == self || !IsFile(mark) || !lock.Alive(pid) {
			continue
		}
		note := ReadObject(mark)
		if note == nil {
			continue
		}
		was, _ := note.Get("proc").(string)
		if was == "" {
			continue
		}
		now := procID(ctx, system, pid)
		switch {
		case now == "":
		case was == now:
			if found == nil || !jsontext.Given(note.Get("command")) {
				found = note
			}
		case kind(was) == kind(now):
			cleared(mark, folder)
		}
	}
	return found
}
