package door

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	other = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
)

func tokenFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, mode); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestOpen(t *testing.T) {
	tests := []struct {
		name, content string
		mode          os.FileMode
		want          string
	}{
		{"a token", token + "\n", 0o600, ""},
		{"without a line break", token, 0o400, ""},
		{"others can read it", token, 0o644, "other users"},
		{"the group can read it", token, 0o640, "other users"},
		{"empty", "", 0o600, "damaged"},
		{"short", token[:42], 0o600, "damaged"},
		{"long", token + "A", 0o600, "damaged"},
		{"very long", strings.Repeat("A", 1000), 0o600, "damaged"},
		{"not base64url", "+" + token[1:], 0o600, "damaged"},
		{"bits left over", token[:42] + "B", 0o600, "damaged"},
		{"a line break inside", token[:20] + "\n" + token[20:], 0o600, "damaged"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Open(tokenFile(t, tt.content, tt.mode))
			if tt.want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasSuffix(err.Error(), "run hopper map --new-token") {
				t.Fatalf("error = %v, want %q and what to run", err, tt.want)
			}
			if tt.content != "" && strings.Contains(err.Error(), tt.content) {
				t.Errorf("the error holds the token: %v", err)
			}
		})
	}
	missing := filepath.Join(t.TempDir(), "token")
	for file, want := range map[string]string{missing: "can't read", t.TempDir(): "isn't a regular file", pipe(t): "isn't a regular file"} {
		var err error
		soon(t, func() { _, err = Open(file) })
		if err == nil || !strings.Contains(err.Error(), want) || !strings.HasSuffix(err.Error(), "run hopper map --new-token") {
			t.Errorf("%s: error = %v, want %q and what to run", file, err, want)
		}
	}
}

// pipe makes a named pipe that nobody writes to: opening it to read waits, unless told not to.
func pipe(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "token")
	if err := syscall.Mkfifo(file, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// soon fails the test when do hangs. The time is long, as the machine may be busy.
func soon(t *testing.T, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		do()
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("it still waits after 30 seconds")
	}
}

func TestAPipeInTheTokensPlaceLetsNobodyIn(t *testing.T) {
	file := tokenFile(t, token, 0o600)
	d, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(pipe(t), file); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.AddCookie(NewCookie(token))
	soon(t, func() {
		if d.Link(token) || d.Cookie(r) {
			t.Error("somebody gets in by a pipe")
		}
	})
}

func TestLinkAndCookie(t *testing.T) {
	file := tokenFile(t, token+"\n", 0o600)
	d, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	request := func(values ...string) *http.Request {
		r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
		for _, v := range values {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: v})
		}
		return r
	}
	good := NewCookie(token).Value
	if !d.Link(token) || !d.Cookie(request(good)) || !d.Cookie(request("stray", good)) || !d.Cookie(request(good, "stray")) {
		t.Error("a good link or cookie is refused")
	}
	for _, bad := range []string{"", other, token[:42], token + "A", good, strings.Repeat("A", 5000)} {
		if d.Link(bad) {
			t.Errorf("the link %.50q is taken", bad)
		}
	}
	for _, bad := range [][]string{{}, {""}, {token}, {NewCookie(other).Value}, {good + "A"}, {strings.Repeat("A", 5000)}} {
		if d.Cookie(request(bad...)) {
			t.Errorf("the cookie %.50q is taken", bad)
		}
	}

	// A new token counts at once, and a file that can't be trusted lets nobody in.
	if err := os.WriteFile(file, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	if d.Link(token) || d.Cookie(request(good)) || !d.Link(other) || !d.Cookie(request(NewCookie(other).Value)) {
		t.Error("the new token doesn't count, or the old one still does")
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	if d.Link(other) || d.Cookie(request(NewCookie(other).Value)) {
		t.Error("a token that others can read is taken")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if d.Link("") || d.Link(other) || d.Cookie(request(NewCookie(other).Value)) {
		t.Error("somebody gets in without a token file")
	}
}

func TestLinks(t *testing.T) {
	file := tokenFile(t, token, 0o600)
	d, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	named, err := d.Links(t.Context(), "den.local", 7811)
	if err != nil || len(named) == 0 || named[0] != "http://den.local:7811/?t="+token {
		t.Errorf("links = %q, %v", named, err)
	}
	// This machine may be on no network; there is a link even so.
	unnamed, err := d.Links(t.Context(), "", 7811)
	if err != nil || len(unnamed) != 1 || !strings.HasSuffix(unnamed[0], ":7811/?t="+token) {
		t.Errorf("links without a name = %q, %v", unnamed, err)
	}
	// A cancelled context finds no address, as on a machine without a network.
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	alone, err := d.Links(cancelled, "", 7811)
	if err != nil || len(alone) != 1 || alone[0] != "http://localhost:7811/?t="+token {
		t.Errorf("links without a name or a network = %q, %v", alone, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if links, err := d.Links(t.Context(), "den.local", 7811); err == nil || links != nil {
		t.Errorf("links without a token file = %q, %v", links, err)
	}
}

// It asks for the route to this machine itself, which needs no network.
func TestLocalAddress(t *testing.T) {
	if got := localAddress(t.Context(), "127.0.0.1:9"); got != "127.0.0.1" {
		t.Errorf("address = %q, want 127.0.0.1", got)
	}
}
