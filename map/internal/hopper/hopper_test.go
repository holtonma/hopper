package hopper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary stands in for hopper: STANDIN says how it behaves.
func TestMain(m *testing.M) {
	if how := os.Getenv("STANDIN"); how != "" {
		os.Exit(standIn(how))
	}
	os.Exit(m.Run())
}

func standIn(how string) int {
	if log := os.Getenv("STANDIN_LOG"); log != "" {
		f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return 99
		}
		if _, err := fmt.Fprintf(f, "%q\n", os.Args[1:]); err != nil {
			return 99
		}
		if err := f.Close(); err != nil {
			return 99
		}
	}
	switch how {
	case "answer":
		switch strings.Join(os.Args[1:], " ") {
		case "events --end":
			fmt.Println(7)
		default:
			fmt.Println(`{"end": 7, "events": [{"kind": "shipped"}]}`)
		}
	case "nothing":
		fmt.Println(`{"end": 7, "events": []}`)
		return 3
	case "garbage":
		fmt.Println("hello")
	case "fail":
		fmt.Fprintln(os.Stderr, "a note")
		fmt.Fprintln(os.Stderr, "hopper: can't read project 1 of o.")
		return 1
	case "silent":
		return 1
	case "flood":
		chunk := strings.Repeat("x", 1<<20)
		for range 10 {
			if _, err := fmt.Print(chunk); err != nil {
				return 1
			}
		}
	case "hang", "hang in map": // with a child that holds stdout, as hopper's gh does
		if how == "hang in map" && os.Args[1] != "map" {
			return 1 // the snapshot goes on without it
		}
		child := exec.Command("sleep", "60")
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			return 99
		}
		pids := fmt.Sprintf("%d %d", os.Getpid(), child.Process.Pid)
		file := os.Getenv("STANDIN_PIDS")
		if err := os.WriteFile(file+".tmp", []byte(pids), 0o600); err != nil {
			return 99
		}
		if err := os.Rename(file+".tmp", file); err != nil {
			return 99
		}
		if err := child.Wait(); err != nil {
			return 1
		}
	}
	return 0
}

func client(t *testing.T, how string) *Client {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("STANDIN", how)
	return New(path)
}

// Every exported way to run hopper, and the exact arguments it uses.
func TestOnlyTheAllowedCommands(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("STANDIN_LOG", log)
	c := client(t, "answer")
	if _, err := c.Snapshot(t.Context()); err != nil {
		t.Error(err)
	}
	if ev, err := c.EventsSince(t.Context(), 5); err != nil || ev.End != 7 || len(ev.Events) != 1 {
		t.Errorf("EventsSince = %+v, %v", ev, err)
	}
	if end, err := c.EventsEnd(t.Context()); err != nil || end != 7 {
		t.Errorf("EventsEnd = %d, %v", end, err)
	}
	if _, err := c.EventsSince(t.Context(), -1); err == nil {
		t.Error("a negative line was accepted")
	}
	monday := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	for _, q := range []ReportQuery{
		{From: monday, To: monday.AddDate(0, 0, 6)},
		{From: monday, To: monday, Repo: "o_corp/app.js", Issues: true},
	} {
		if out, err := c.Report(t.Context(), q); err != nil || len(out) == 0 {
			t.Errorf("Report = %q, %v", out, err)
		}
	}
	for _, bad := range []string{"--json", "-o/app", "o", "o/app/x", "o/a b", "o/app\n", "/app"} {
		if _, err := c.Report(t.Context(), ReportQuery{From: monday, To: monday, Repo: bad}); err == nil {
			t.Errorf("the repo %q was accepted", bad)
		}
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`["events" "--end"]`, // builds hopper's Go program when it must be
		`["map" "--json" "--board-max-age" "55"]`,
		`["events" "--json" "--since" "5"]`,
		`["events" "--end"]`,
		`["report" "slow" "--from" "2026-12-07" "--to" "2026-12-13" "--periods" "8" "--json"]`,
		`["report" "slow" "o_corp/app.js" "--from" "2026-12-07" "--to" "2026-12-07" "--periods" "8" "--json" "--issues"]`,
	}
	if lines := strings.Split(strings.TrimSpace(string(got)), "\n"); !slices.Equal(lines, want) {
		t.Errorf("hopper was run as %q, want %q", lines, want)
	}
}

func TestNothingNewIsOnlyForEventsAndReports(t *testing.T) {
	c := client(t, "nothing")
	if ev, err := c.EventsSince(t.Context(), 7); err != nil || ev.End != 7 || len(ev.Events) != 0 {
		t.Errorf("EventsSince = %+v, %v", ev, err)
	}
	if out, err := c.Report(t.Context(), ReportQuery{}); err != nil || len(out) == 0 {
		t.Errorf("Report = %q, %v", out, err)
	}
	if _, err := c.Snapshot(t.Context()); err == nil {
		t.Error("exit 3 was accepted for the snapshot")
	}
	if _, err := c.EventsEnd(t.Context()); err == nil {
		t.Error("exit 3 was accepted for events --end")
	}
}

func TestFailures(t *testing.T) {
	tests := []struct{ how, want string }{
		{"fail", "hopper: can't read project 1 of o."},
		{"silent", "without saying why"},
		{"flood", "more than 8 MB"},
	}
	for _, tt := range tests {
		t.Run(tt.how, func(t *testing.T) {
			_, err := client(t, tt.how).Snapshot(t.Context())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
	if _, err := client(t, "fail").Report(t.Context(), ReportQuery{}); err == nil || !strings.Contains(err.Error(), "can't read project") {
		t.Errorf("Report's error = %v", err)
	}
	t.Run("not JSON", func(t *testing.T) {
		c := client(t, "garbage")
		if _, err := c.EventsSince(t.Context(), 0); err == nil {
			t.Error("EventsSince accepted garbage")
		}
		if _, err := c.EventsEnd(t.Context()); err == nil {
			t.Error("EventsEnd accepted garbage")
		}
		if _, err := c.Report(t.Context(), ReportQuery{}); err == nil {
			t.Error("Report accepted garbage")
		}
	})
	t.Run("missing", func(t *testing.T) {
		_, err := New(filepath.Join(t.TempDir(), "none")).Snapshot(t.Context())
		if err == nil || !strings.Contains(err.Error(), "couldn't run hopper map") {
			t.Errorf("error = %v", err)
		}
	})
}

// hopper events builds its program first after an update; a short limit would kill each try (#92).
func TestEventsHaveTimeToBuild(t *testing.T) {
	c := New("/hopper")
	for _, what := range []command{c.eventsEndCommand(), c.eventsSinceCommand(1), c.reportCommand(ReportQuery{})} {
		if what.timeout < 2*time.Minute {
			t.Errorf("%q may take %s, too short for a build with a download", what.args, what.timeout)
		}
	}
}

// A timeout, or the server stopping, kills hopper and what hopper started.
func TestTheWholeGroupIsKilled(t *testing.T) {
	tests := []struct {
		name, how, want string
		timeout         time.Duration
		cancel          bool
	}{
		{"timeout", "hang in map", "hopper map didn't finish within", 2 * time.Second, false},
		{"cancelled", "hang in map", "hopper map was stopped", time.Minute, true},
		{"cancelled during the build", "hang", "hopper events was stopped", time.Minute, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pids := filepath.Join(t.TempDir(), "pids")
			t.Setenv("STANDIN_PIDS", pids)
			c := client(t, tt.how)
			c.snapshotTimeout = tt.timeout
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			failed := make(chan error, 1)
			go func() {
				_, err := c.Snapshot(ctx)
				failed <- err
			}()
			started := waitFor(t, func() bool { _, err := os.Stat(pids); return err == nil })
			if !started {
				t.Fatal("the stand-in didn't start")
			}
			if tt.cancel {
				cancel()
			}
			select {
			case err := <-failed:
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("error = %v, want %q", err, tt.want)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("Snapshot didn't return")
			}
			data, err := os.ReadFile(pids)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range strings.Fields(string(data)) {
				pid, err := strconv.Atoi(field)
				if err != nil {
					t.Fatal(err)
				}
				if !waitFor(t, func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }) {
					t.Errorf("process %d is still there", pid)
				}
			}
		})
	}
}

func waitFor(t *testing.T, done func() bool) bool {
	t.Helper()
	for range 200 {
		if done() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}
