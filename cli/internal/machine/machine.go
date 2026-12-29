// Package machine measures this machine for hopper health: its load, how long it waits on its disk, CPU and memory
// (Linux's pressure files), the free space of its filesystems, and its processes with the lane each was started
// by. It only reads: it runs no program and changes no file (readonly_test.go).
//
// Linux has all of it in /proc. Without /proc (macOS) only free space is measured; the rest is "not measured".
package machine

import (
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/run"
)

// TicksPerSecond is Linux's USER_HZ, the unit of a process's times in /proc.
const TicksPerSecond = 100

// Space is a filesystem's blocks, and the device it is on.
type Space struct {
	Free, Total uint64 // blocks that an ordinary user may use, and all
	Dev         uint64
}

// Reader reads one machine. Tests give it a /proc of their own and their own filesystems.
type Reader struct {
	Proc    string // "/proc"
	Threads int
	Statfs  func(path string) (Space, error)
}

// Real reads this machine.
func Real() Reader { return Reader{Proc: "/proc", Threads: runtime.NumCPU(), Statfs: statfs} }

func statfs(path string) (Space, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Space{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return Space{}, err
	}
	var dev uint64
	if sys, ok := info.Sys().(*syscall.Stat_t); ok {
		dev = uint64(sys.Dev) // int32 on darwin
	}
	// The counts are uint32 on 32-bit Linux.
	return Space{Free: uint64(st.Bavail), Total: uint64(st.Blocks), Dev: dev}, nil
}

// read is a file of /proc, or ok false when it isn't there or can't be read.
func (r Reader) read(name string) (string, bool) {
	text, err := os.ReadFile(filepath.Join(r.Proc, name))
	return string(text), err == nil
}

// Load is the load average of the last minute. ok is false when it isn't measured here.
func (r Reader) Load() (load float64, ok bool) {
	text, ok := r.read("loadavg")
	if !ok {
		return 0, false
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return 0, false
	}
	return number(fields[0])
}

// number is a reading that is a number, never NaN or infinite.
func number(text string) (float64, bool) {
	v, err := strconv.ParseFloat(text, 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Pressure is the share of the last minute (avg60, in percent) in which some task waited for the resource: io,
// cpu or memory. ok is false when it isn't measured here.
func (r Reader) Pressure(resource string) (percent float64, ok bool) {
	text, ok := r.read("pressure/" + resource)
	if !ok {
		return 0, false
	}
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "some" {
			continue
		}
		for _, f := range fields[1:] {
			if v, found := strings.CutPrefix(f, "avg60="); found {
				return number(v)
			}
		}
	}
	return 0, false
}

// Disk is the free space of one filesystem, by the first path that named it.
type Disk struct {
	Path  string  `json:"path"`
	Free  float64 `json:"free"`  // percent
	Found bool    `json:"found"` // false: a path that must be watched isn't there
}

// Watch is a path whose filesystem is watched. A path that isn't there is passed over, unless Must.
type Watch struct {
	Path string
	Must bool
}

// Disks measures the filesystems of the paths, each once.
func (r Reader) Disks(paths []Watch) []Disk {
	var disks []Disk
	var seen []uint64
	for _, w := range paths {
		space, err := r.Statfs(w.Path)
		if err != nil {
			if w.Must {
				disks = append(disks, Disk{Path: w.Path})
			}
			continue
		}
		if space.Total == 0 || slices.Contains(seen, space.Dev) {
			continue
		}
		seen = append(seen, space.Dev)
		disks = append(disks, Disk{Path: w.Path, Free: 100 * float64(space.Free) / float64(space.Total), Found: true})
	}
	return disks
}

// Proc is one process.
type Proc struct {
	Pid, Parent int
	Start       uint64 // ticks after the machine started
	Comm        string
	Own         uint64 // its own CPU ticks: utime+stime
	Reaped      uint64 // those of its children that ended: cutime+cstime
	Lane        string // the lane it was started by, or ""
	Args        []string
	Command     string // its command line, on one line
	Dir         string
	IO          uint64 // bytes read and written
	HasIO       bool
}

// Key tells a process apart from one that gets its pid later.
func (p Proc) Key() string { return strconv.Itoa(p.Pid) + ":" + strconv.FormatUint(p.Start, 10) }

// Processes reads every process, and how long the machine has run, in seconds. ok is false when processes aren't
// measured here. One that ends while it is read is left out. Another user's environment, folder and io can't be
// read, so those stay empty.
func (r Reader) Processes() (procs []Proc, uptime float64, ok bool) {
	text, ok := r.read("uptime")
	if !ok {
		return nil, 0, false
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil, 0, false
	}
	uptime, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return nil, 0, false
	}
	entries, err := os.ReadDir(r.Proc)
	if err != nil {
		return nil, 0, false
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		if p, ok := r.process(pid); ok {
			procs = append(procs, p)
		}
	}
	return procs, uptime, true
}

func (r Reader) process(pid int) (Proc, bool) {
	dir := strconv.Itoa(pid) + "/"
	stat, ok := r.read(dir + "stat")
	if !ok {
		return Proc{}, false
	}
	open, end := strings.IndexByte(stat, '('), strings.LastIndexByte(stat, ')')
	if open < 0 || end < open {
		return Proc{}, false
	}
	fields := strings.Fields(stat[end+1:]) // from the state on, which is field 3
	if len(fields) < 20 {
		return Proc{}, false
	}
	number := func(field int) uint64 {
		n, _ := strconv.ParseUint(fields[field-3], 10, 64) // a field that isn't a number counts 0
		return n
	}
	p := Proc{Pid: pid, Parent: int(number(4)), Start: number(22), Comm: stat[open+1 : end],
		Own: number(14) + number(15), Reaped: number(16) + number(17)}
	if text, ok := r.read(dir + "environ"); ok {
		vars := map[string]string{}
		for _, v := range strings.Split(text, "\x00") {
			if name, value, found := strings.Cut(v, "="); found {
				vars[name] = value
			}
		}
		p.Lane = lanes.Name("", func(name string) string { return vars[name] })
	}
	if text, ok := r.read(dir + "cmdline"); ok {
		p.Args = strings.Split(strings.TrimRight(text, "\x00"), "\x00")
		if len(p.Args) == 1 && p.Args[0] == "" {
			p.Args = nil
		}
		p.Command = run.OneLine(strings.Join(p.Args, " "))
	}
	if p.Command == "" {
		p.Command = p.Comm
	}
	if link, err := os.Readlink(filepath.Join(r.Proc, dir+"cwd")); err == nil {
		p.Dir = link
	}
	if text, ok := r.read(dir + "io"); ok {
		for _, line := range strings.Split(text, "\n") {
			name, value, found := strings.Cut(line, ":")
			if found && (name == "read_bytes" || name == "write_bytes") {
				if n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64); err == nil {
					p.IO += n
					p.HasIO = true
				}
			}
		}
	}
	return p, true
}
