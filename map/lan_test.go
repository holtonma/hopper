package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/holtonma/hopper/map/internal/door"
)

// newToken runs the real hopper map --new-token with its state in a folder, and returns the
// token file. Its gh and jq do nothing: the command needs neither.
func newToken(t *testing.T, state string) string {
	t.Helper()
	tools := t.TempDir()
	for _, name := range []string{"gh", "jq"} {
		if err := os.WriteFile(filepath.Join(tools, name), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// hopper map runs in hopper's Go program (#347). It is built first, with Go's own caches: in the empty HOME
	// below, Go would download its modules there, read-only, and the folder couldn't be removed.
	checkout, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(t.Context(), "/bin/bash", "-c", `. "$HOPPER_HOME/lib/hopper/go.sh" && cli_ready`)
	build.Env = append(os.Environ(), "HOPPER_HOME="+checkout)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	cmd := exec.CommandContext(t.Context(), "/bin/bash", "../bin/hopper", "map", "--new-token")
	cmd.Env = append(os.Environ(), "HOME="+state, "XDG_STATE_HOME="+state, "XDG_CONFIG_HOME="+state, "PATH="+tools+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return filepath.Join(state, "hopper", "map", "token")
}

func readToken(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

// The whole way of a private link: hopper makes the token, the map takes the link and then the
// cookie, and a second hopper map --new-token ends both while the map runs. Nothing the map
// prints or logs holds a token.
func TestNewTokenEndsTheOldLink(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	state := t.TempDir()
	file := newToken(t, state)
	first := readToken(t, file)

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	reader, writer := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		err := run(ctx, []string{"--hopper", "/nope", "--events", filepath.Join(state, "events.jsonl"), "--port", "0",
			"--lan", "--token-file", file, "--name", "den.local"}, writer)
		if closed := writer.Close(); err == nil {
			err = closed
		}
		ended <- err
	}()
	out := bufio.NewReader(reader)
	said, err := out.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`on your network, port (\d+),`).FindStringSubmatch(said)
	if found == nil {
		t.Fatalf("no port in %q", said)
	}
	address := "http://127.0.0.1:" + found[1] + "/"
	rest := make(chan string, 1)
	go func() {
		data, err := io.ReadAll(out)
		rest <- fmt.Sprint(string(data), err)
	}()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	get := func(client *http.Client, query string, want int) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Body.Close(); err != nil {
			t.Error(err)
		}
		if res.StatusCode != want || strings.Contains(res.Request.URL.String(), "t=") != (want == 401 && query != "") {
			t.Errorf("status %d at %s, want %d", res.StatusCode, res.Request.URL.Path, want)
		}
	}
	device, stranger := &http.Client{Jar: jar}, &http.Client{}
	get(stranger, "", 401)
	get(device, "?t="+first, 200) // through the redirect, with the cookie
	get(device, "", 200)

	// Go answers OPTIONS * itself unless told not to.
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", "127.0.0.1:"+found[1])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "OPTIONS * HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if answer, err := io.ReadAll(conn); err != nil || !strings.HasPrefix(string(answer), "HTTP/1.1 401 ") {
		t.Errorf("OPTIONS * got %q (%v), want a 401", answer, err)
	}
	if err := conn.Close(); err != nil {
		t.Error(err)
	}

	newToken(t, state)
	second := readToken(t, file)
	if first == second {
		t.Fatal("--new-token kept the token")
	}
	get(device, "", 401)
	get(stranger, "?t="+first, 401)
	get(device, "?t="+second, 200)

	stop()
	if err := <-ended; err != nil {
		t.Error(err)
	}
	printed := said + <-rest
	if !strings.Contains(printed, "hopper map --link --port "+found[1]) {
		t.Errorf("the map printed %q, without how to get the link", printed)
	}
	for _, token := range []string{first, second} {
		if strings.Contains(printed+logged.String(), token) {
			t.Error("the map printed or logged a token")
		}
	}
}

func TestLinksArePrintedWhenAsked(t *testing.T) {
	file := newToken(t, t.TempDir())
	want := "http://den.local:7899/?t=" + readToken(t, file) + "\n"
	var out strings.Builder
	if err := run(t.Context(), []string{"--link", "--token-file", file, "--name", "den.local", "--port", "7899"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), want) {
		t.Error("--link doesn't print the link")
	}

	// The map itself, until it has printed the link.
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	reader, writer := io.Pipe()
	ended := make(chan error, 1)
	go func() {
		err := run(ctx, []string{"--hopper", "/nope", "--events", filepath.Join(t.TempDir(), "events.jsonl"), "--port", "0",
			"--lan", "--show-link", "--token-file", file, "--name", "den.local"}, writer)
		ended <- errors.Join(err, writer.Close())
	}()
	lines, shown := bufio.NewScanner(reader), false
	for !shown && lines.Scan() {
		shown = strings.HasSuffix(lines.Text(), "/?t="+readToken(t, file))
	}
	if !shown {
		t.Errorf("--lan --show-link doesn't print the link (%v)", lines.Err())
	}
	stop()
	go func() {
		for lines.Scan() { // what is left, so that the map isn't held up
			continue
		}
	}()
	if err := <-ended; err != nil {
		t.Error(err)
	}

	d, err := door.Open(file, wallClock)
	if err != nil {
		t.Fatal(err)
	}
	for _, show := range []bool{true, false} {
		out.Reset()
		if err := sayLAN(t.Context(), &out, d, "den.local", 7899, show); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), want) != show {
			t.Errorf("with --show-link %t, the link is printed: %t", show, !show)
		}
	}
}

// Opening a named pipe waits for somebody to write to it, unless told not to.
func TestAPipeForATokenFileStopsTheStart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	if err := syscall.Mkfifo(file, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"--link", "--lan"} {
		ended := make(chan error, 1)
		go func() {
			ended <- run(t.Context(), []string{"--hopper", "/nope", "--events", filepath.Join(t.TempDir(), "events.jsonl"),
				"--port", "0", mode, "--token-file", file}, io.Discard)
		}()
		select {
		case err := <-ended:
			if err == nil || !strings.Contains(err.Error(), "isn't a regular file; run hopper map --new-token") {
				t.Errorf("%s: error = %v, want what is wrong and what to run", mode, err)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s still waits after 30 seconds", mode)
		}
	}
}
