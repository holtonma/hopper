package machine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fakeProc makes a /proc of files, by path under it.
func fakeProc(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// stat is a /proc/PID/stat line: comm, parent, start, and the four CPU times.
func stat(pid, comm string, parent, start string, times ...string) string {
	fields := []string{pid, "(" + comm + ")", "S", parent}
	for len(fields) < 13 {
		fields = append(fields, "0")
	}
	fields = append(fields, times...) // fields 14 to 17
	for len(fields) < 21 {
		fields = append(fields, "0")
	}
	fields = append(fields, start) // field 22
	fields = append(fields, "0", "0")
	return strings.Join(fields, " ") + "\n"
}

func TestLoadAndPressure(t *testing.T) {
	r := Reader{Proc: fakeProc(t, map[string]string{
		"loadavg":         "12.50 8.00 4.00 3/900 12345\n",
		"pressure/io":     "some avg10=50.00 avg60=41.25 avg300=10.00 total=1\nfull avg10=1.00 avg60=2.00 avg300=0.00 total=1\n",
		"pressure/cpu":    "some avg10=0.00 avg60=3.50 avg300=0.00 total=1\n",
		"pressure/memory": "full avg10=0.00 avg60=9.00 avg300=0.00 total=1\n",
	})}
	if load, ok := r.Load(); !ok || load != 12.5 {
		t.Errorf("Load = %v, %v", load, ok)
	}
	if v, ok := r.Pressure("io"); !ok || v != 41.25 {
		t.Errorf("io = %v, %v", v, ok)
	}
	if v, ok := r.Pressure("cpu"); !ok || v != 3.5 {
		t.Errorf("cpu = %v, %v", v, ok)
	}
	if _, ok := r.Pressure("memory"); ok {
		t.Error("memory without a some line counts as measured")
	}
	missing := Reader{Proc: t.TempDir()}
	if _, ok := missing.Load(); ok {
		t.Error("a missing loadavg counts as measured")
	}
	if _, ok := missing.Pressure("io"); ok {
		t.Error("a missing pressure file counts as measured")
	}
	odd := Reader{Proc: fakeProc(t, map[string]string{"loadavg": "\n", "pressure/io": "some avg60=x\n",
		"pressure/cpu": "some avg60=NaN\n", "pressure/memory": "some avg60=+Inf\n"})}
	for _, resource := range []string{"cpu", "memory"} {
		if _, ok := odd.Pressure(resource); ok {
			t.Errorf("%s: NaN or Inf counts as measured", resource)
		}
	}
	if _, ok := odd.Load(); ok {
		t.Error("an empty loadavg counts as measured")
	}
	if _, ok := odd.Pressure("io"); ok {
		t.Error("avg60=x counts as measured")
	}
	if Real().Proc != "/proc" || Real().Threads != runtime.NumCPU() {
		t.Errorf("Real = %+v", Real())
	}
}

func TestDisks(t *testing.T) {
	spaces := map[string]Space{
		"/home": {Free: 10, Total: 100, Dev: 1},
		"/git":  {Free: 10, Total: 100, Dev: 1}, // the same filesystem
		"/tmp":  {Free: 1, Total: 4, Dev: 2},
		"/proc": {Total: 0, Dev: 3},
	}
	r := Reader{Statfs: func(path string) (Space, error) {
		if s, ok := spaces[path]; ok {
			return s, nil
		}
		return Space{}, errors.New("not there")
	}}
	got := r.Disks([]Watch{{Path: "/home"}, {Path: "/git"}, {Path: "/gone"}, {Path: "/tmp"}, {Path: "/proc"}, {Path: "/must", Must: true}})
	want := []Disk{{Path: "/home", Free: 10, Found: true}, {Path: "/tmp", Free: 25, Found: true}, {Path: "/must"}}
	if !slices.Equal(got, want) {
		t.Errorf("Disks = %+v, want %+v", got, want)
	}
}

func TestRealStatfs(t *testing.T) {
	dir := t.TempDir()
	s, err := statfs(dir)
	if err != nil || s.Total == 0 || s.Free > s.Total {
		t.Errorf("statfs = %+v, %v", s, err)
	}
	same, err := statfs(dir + "/.")
	if err != nil || same.Dev != s.Dev {
		t.Errorf("the same folder: %+v, %v", same, err)
	}
	if _, err := statfs(dir + "/none"); err == nil {
		t.Error("a missing path gave no error")
	}
}

func TestProcesses(t *testing.T) {
	dir := fakeProc(t, map[string]string{
		"uptime":       "1000.50 4000.00\n",
		"1/stat":       stat("1", "init", "0", "1", "5", "6", "7", "8"),
		"42/stat":      stat("42", "my (odd) name", "1", "9000", "100", "20", "3", "4"),
		"42/environ":   "PATH=/bin\x00REX_PAIR_LANE=2\x00X\x00",
		"42/cmdline":   "cargo\x00test\x00--all\x00",
		"42/io":        "rchar: 5\nread_bytes: 4096\nwrite_bytes: 1024\ncancelled_write_bytes: 0\n",
		"43/stat":      stat("43", "kworker", "2", "50"),
		"43/cmdline":   "",
		"43/environ":   "HOPPER_LANE=has space\x00",
		"44/stat":      "44 (broken\n",
		"45/stat":      "45 (short) S 1\n",
		"46/stat":      stat("46", "x", "1", "7", "a", "b", "c", "d"),
		"self/stat":    stat("1", "init", "0", "1"),
		"notes":        "",
		"47/io":        "read_bytes: x\n",
		"48/something": "",
	})
	if err := os.Symlink("/work/repo", dir+"/42/cwd"); err != nil {
		t.Fatal(err)
	}
	procs, uptime, ok := Reader{Proc: dir}.Processes()
	if !ok || uptime != 1000.5 {
		t.Fatalf("Processes: %v, %v", uptime, ok)
	}
	byPid := map[int]Proc{}
	for _, p := range procs {
		byPid[p.Pid] = p
	}
	if len(byPid) != 4 {
		t.Errorf("pids: %v", byPid)
	}
	p := byPid[42]
	want := Proc{Pid: 42, Parent: 1, Start: 9000, Comm: "my (odd) name", Own: 120, Reaped: 7, Lane: "lane-2",
		Args: []string{"cargo", "test", "--all"}, Command: "cargo test --all", Dir: "/work/repo", IO: 5120, HasIO: true}
	if !equal(p, want) {
		t.Errorf("42 = %+v, want %+v", p, want)
	}
	if p.Key() != "42:9000" {
		t.Errorf("Key = %s", p.Key())
	}
	k := byPid[43]
	if k.Command != "kworker" || k.Args != nil || k.Lane != "" || k.HasIO || k.Dir != "" {
		t.Errorf("43 = %+v", k)
	}
	if x := byPid[46]; x.Own != 0 || x.Reaped != 0 {
		t.Errorf("times that aren't numbers: %+v", x)
	}
	for _, files := range []map[string]string{{}, {"uptime": ""}, {"uptime": "x 1"}} {
		if _, _, ok := (Reader{Proc: fakeProc(t, files)}).Processes(); ok {
			t.Errorf("%v counts as measured", files)
		}
	}
}

func equal(a, b Proc) bool { return reflect.DeepEqual(a, b) }

func TestProcessesOfAProcThatCantBeListed(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can read any folder")
	}
	dir := fakeProc(t, map[string]string{"uptime": "1 1\n"})
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, _, ok := (Reader{Proc: dir}).Processes(); ok {
		t.Error("a /proc that can't be listed counts as measured")
	}
}

func TestThisMachine(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has /proc")
	}
	procs, _, ok := Real().Processes()
	if !ok {
		t.Fatal("this machine's processes aren't measured")
	}
	found := false
	for _, p := range procs {
		found = found || p.Pid == os.Getpid()
	}
	if !found {
		t.Error("this test's own process isn't among them")
	}
}
