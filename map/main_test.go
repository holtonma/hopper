package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary stands in for hopper when STANDIN_PID names a file: it writes its process
// id there and hangs. When STANDIN_SNAPSHOT is set, it prints that instead. Otherwise it runs the tests.
// It must never run them for a hopper command: they would start it again, and again.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "events" {
		if _, err := fmt.Println(0); err != nil {
			os.Exit(99)
		}
		os.Exit(0)
	}
	if text := os.Getenv("STANDIN_SNAPSHOT"); text != "" && len(os.Args) > 1 && os.Args[1] == "map" {
		if _, err := fmt.Println(text); err != nil {
			os.Exit(99)
		}
		os.Exit(0)
	}
	file := os.Getenv("STANDIN_PID")
	if file == "" || len(os.Args) < 2 || os.Args[1] != "map" {
		os.Exit(m.Run())
	}
	if err := os.WriteFile(file+".tmp", fmt.Append(nil, os.Getpid()), 0o600); err != nil {
		os.Exit(99)
	}
	if err := os.Rename(file+".tmp", file); err != nil {
		os.Exit(99)
	}
	time.Sleep(time.Minute)
}

func TestVersion(t *testing.T) {
	var out strings.Builder
	if err := run(t.Context(), []string{"--version"}, &out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "hopper-map "+versionNumber+"\n"; got != want {
		t.Errorf("--version wrote %q, want %q", got, want)
	}
}

func TestBadStarts(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	}()
	_, taken, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, args, want string }{
		{"no hopper", "", "needs --hopper"},
		{"a relative hopper", "--hopper bin/hopper --events /e", "needs --hopper"},
		{"no events log", "--hopper /h", "--events with a file"},
		{"an extra word", "--hopper /h --events /e x", "nothing after the options"},
		{"an unknown option", "--wan", "start the map with hopper map"},
		{"--lan without a token file", "--hopper /h --events /e --lan", "need --token-file"},
		{"--link without a token file", "--link", "need --token-file"},
		{"--lan without a token", "--hopper /h --events /e --lan --token-file /nope/token", "run hopper map --new-token"},
		{"--link without a token", "--link --token-file /nope/token", "run hopper map --new-token"},
		{"a port in use", "--hopper /h --events /e --port " + taken, "port " + taken + " is in use"},
		{"a bad port", "--hopper /h --events /e --port 99999", "couldn't listen"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := run(t.Context(), strings.Fields(tt.args), io.Discard)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

// Stopping the map in the middle of a refresh that no request waits for any more still kills
// the hopper command before the map ends.
func TestStopKillsARefreshNobodyWaitsFor(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("STANDIN_PID", pidFile)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	reader, writer := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		ended <- run(ctx, []string{"--hopper", self, "--events", filepath.Join(t.TempDir(), "events.jsonl"), "--port", "0"}, writer)
	}()
	said, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	address := regexp.MustCompile(`http://127\.0\.0\.1:\d+/`).FindString(said)
	if address == "" {
		t.Fatalf("no address in %q", said)
	}

	request, leave := context.WithCancel(t.Context())
	defer leave()
	asked := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(request, http.MethodGet, address+"snapshot.json", nil)
		if err != nil {
			asked <- err
			return
		}
		res, err := http.DefaultClient.Do(req)
		if err == nil {
			err = errors.Join(errors.New("the request was answered"), res.Body.Close())
		}
		asked <- err
	}()
	var pid int
	for range 200 {
		if data, err := os.ReadFile(pidFile); err == nil {
			if _, err := fmt.Sscan(string(data), &pid); err != nil {
				t.Fatal(err)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("hopper wasn't started")
	}
	leave()
	if err := <-asked; !errors.Is(err, context.Canceled) {
		t.Errorf("the request ended with %v", err)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Errorf("the refresh stopped with its request: %v", err)
	}
	stop()
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the map didn't stop")
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("hopper is still running (%v)", err)
	}
}

// The page names the zone on this machine after it.
func TestTheSnapshotNamesThisMachine(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Hostname()
	if err != nil {
		t.Skip("this machine has no name: ", err)
	}
	t.Setenv("STANDIN_SNAPSHOT", `{"v": 2, "repos": []}`)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	reader, writer := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		ended <- run(ctx, []string{"--hopper", self, "--events", filepath.Join(t.TempDir(), "events.jsonl"), "--port", "0"}, writer)
	}()
	said, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		regexp.MustCompile(`http://127\.0\.0\.1:\d+/`).FindString(said)+"snapshot.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Machine *string }
	if err := errors.Join(json.NewDecoder(res.Body).Decode(&got), res.Body.Close()); err != nil {
		t.Fatal(err)
	}
	if got.Machine == nil || *got.Machine != want {
		t.Errorf("machine = %v, want %q", got.Machine, want)
	}
	stop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

// A line added to the log reaches an open stream, and that stream doesn't hold up stopping.
func TestAnEventReachesThePage(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "events.jsonl")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	reader, writer := io.Pipe()
	ended := make(chan error, 1)
	go func() { ended <- run(ctx, []string{"--hopper", self, "--events", log, "--port", "0"}, writer) }()
	said, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		regexp.MustCompile(`http://127\.0\.0\.1:\d+/`).FindString(said)+"events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req) // returns once the headers are here, before any event
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte(`{"kind": "stop"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const want = "id: 1\nevent: event\ndata: {\"kind\":\"stop\"}\n\n"
	got := make([]byte, len(want))
	if _, err := io.ReadFull(res.Body, got); err != nil || string(got) != want {
		t.Errorf("the stream sent %q (%v), want %q", got, err, want)
	}
	began := time.Now()
	stop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
	if took := time.Since(began); took > stopLimit-time.Second {
		t.Errorf("stopping took %s with a stream open", took)
	}
	if err := res.Body.Close(); err != nil {
		t.Error(err)
	}
}

// Ctrl-C, a plain kill and a closed terminal window all stop the map cleanly.
func TestSignalsStopTheMap(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "hopper-map")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), binary, "--hopper", binary, "--events", binary+".jsonl", "--port", "0")
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Errorf("the map ended with %v", err)
			}
		})
	}
}

// nohup hopper map outlives its terminal: a SIGHUP that was ignored at the start stays ignored.
func TestNohupKeepsTheMap(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "hopper-map")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `trap "" HUP; exec "$0" "$@"`,
		binary, "--hopper", binary, "--events", binary+".jsonl", "--port", "0")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	said, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	// A map that took the signal would be shutting down; give that time to show.
	time.Sleep(300 * time.Millisecond)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		regexp.MustCompile(`http://127\.0\.0\.1:\d+/`).FindString(said), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := http.DefaultClient.Do(req); err != nil {
		t.Errorf("the map stopped on SIGHUP: %v", err)
	} else if err := res.Body.Close(); err != nil {
		t.Error(err)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("the map ended with %v", err)
	}
}
