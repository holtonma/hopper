package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/holtonma/hopper/map/internal/follow"
	"github.com/holtonma/hopper/map/internal/page"
)

// wire is a connection that remembers what was sent on it. It only counts what was flushed.
type wire struct {
	mu            sync.Mutex
	header        http.Header
	status        int
	written, sent string
	deadline      time.Time
	broken        bool
}

func (w *wire) Header() http.Header { return w.header }
func (w *wire) WriteHeader(status int) {
	w.status = status
}
func (w *wire) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.broken {
		return 0, errors.New("the reader is gone")
	}
	if left := time.Until(w.deadline); left != writeLimit {
		return 0, fmt.Errorf("%s left to write, want %s", left, writeLimit)
	}
	w.written += string(p)
	return len(p), nil
}
func (w *wire) FlushError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sent = w.written
	return nil
}
func (w *wire) SetWriteDeadline(at time.Time) error {
	w.deadline = at
	return nil
}

// got returns what was sent since the last call.
func (w *wire) got() string {
	synctest.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.sent
	w.written, w.sent = "", ""
	return s
}

// streaming opens /events on a log with this content, in fake time.
func streaming(t *testing.T, content, query, last string, test func(t *testing.T, w *wire, path string, leave func() bool)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "events.jsonl")
	write := func(content string) {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(content)
	synctest.Test(t, func(t *testing.T) {
		log := follow.New(path, func() {})
		go log.Run(t.Context())
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, "GET", "/events"+query, nil)
		req.Host = here
		if last != "" {
			req.Header.Set("Last-Event-ID", last)
		}
		w := &wire{header: http.Header{}}
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			New(7811, page.Files, nil, fakeReports{}, nil, log).ServeHTTP(w, req)
		}()
		test(t, w, path, func() bool {
			cancel()
			synctest.Wait()
			select {
			case <-ended:
				return true
			default:
				return false
			}
		})
	})
}

func lines(from, to int) string {
	var b strings.Builder
	for n := from; n <= to; n++ {
		fmt.Fprintf(&b, `{"n":%d}`+"\n", n)
	}
	return b.String()
}

func sent(from, to int) string {
	var b strings.Builder
	for n := from; n <= to; n++ {
		fmt.Fprintf(&b, "id: %d\nevent: event\ndata: {\"n\":%d}\n\n", n, n)
	}
	return b.String()
}

const (
	beat  = "event: heartbeat\ndata: {}\n\n"
	reset = "id: 0\nevent: reset\ndata: {}\n\n"
)

func TestWhereAStreamStarts(t *testing.T) {
	tests := []struct{ name, query, last, want string }{
		{"at the end", "", "", ""},
		{"after a line", "?since=3", "", sent(4, 5)},
		{"after the last one the browser has", "", "3", sent(4, 5)},
		{"the browser's line counts, not the address's", "?since=1", "4", sent(5, 5)},
		{"at the start", "?since=0", "", sent(1, 5)},
		{"past the end", "", "6", reset + sent(1, 5)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			streaming(t, lines(1, 5), tt.query, tt.last, func(t *testing.T, w *wire, _ string, leave func() bool) {
				time.Sleep(2 * time.Second) // a line past the end waits for two more reads
				if got := w.got(); got != tt.want {
					t.Errorf("sent %q, want %q", got, tt.want)
				}
				if got := w.header.Get("Content-Type"); got != "text/event-stream" || w.status != 200 {
					t.Errorf("status %d, Content-Type %q", w.status, got)
				}
				if !leave() {
					t.Error("the stream goes on after its request ended")
				}
			})
		})
	}
}

func TestTheStreamGoesOn(t *testing.T) {
	streaming(t, lines(1, 2), "", "", func(t *testing.T, w *wire, path string, _ func() bool) {
		check := func(what, want string) {
			t.Helper()
			if got := w.got(); got != want {
				t.Errorf("%s: sent %q, want %q", what, got, want)
			}
		}
		write := func(content string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
		check("nothing new", "")
		write(lines(1, 4))
		check("two lines", sent(3, 4))
		write(lines(1, 4) + "{\"a\":1}\rid: 7\revent: reset\n")
		check("a forged line", "")
		write(lines(1, 1))
		check("a log cut short", reset+sent(1, 1))
		time.Sleep(heartbeat - 4*time.Second)
		check("just before 15 s", "")
		time.Sleep(time.Second)
		check("15 s", beat)
		time.Sleep(heartbeat)
		check("30 s", beat)
	})
}

func TestAReaderThatIsGoneEndsTheStream(t *testing.T) {
	streaming(t, "", "", "", func(t *testing.T, w *wire, _ string, leave func() bool) {
		w.got()
		w.mu.Lock()
		w.broken = true
		w.mu.Unlock()
		time.Sleep(heartbeat)
		synctest.Wait()
		w.mu.Lock()
		w.broken = false
		w.mu.Unlock()
		time.Sleep(heartbeat)
		if got := w.got(); got != "" {
			t.Errorf("sent %q to a reader that was gone", got)
		}
		if !leave() {
			t.Error("the stream didn't end")
		}
	})
}

func TestNoStream(t *testing.T) {
	folder := t.TempDir() // opens, but can't be read as a file
	log := follow.New(filepath.Join(folder, "none"), func() {})
	broken := follow.New(folder, func() {})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go log.Run(ctx)
	go broken.Run(ctx)
	tests := []struct {
		name, method, host, query, last string
		log                             Follower
		status                          int
		body                            string
	}{
		{"a word", "GET", here, "?since=x", "", log, 400, "line number"},
		{"a bad header", "GET", here, "", "-1", log, 400, "line number"},
		{"another host", "GET", "evil.example.com:7811", "", "", log, 403, "open the map at"},
		{"POST", "POST", here, "", "", log, 405, ""},
		{"HEAD", "HEAD", here, "", "", log, 200, ""},
		{"a log that can't be read", "GET", here, "", "", broken, 503, "can't read the events log"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), tt.method, "/events"+tt.query, nil)
			req.Host = tt.host
			if tt.last != "" {
				req.Header.Set("Last-Event-ID", tt.last)
			}
			res := httptest.NewRecorder()
			New(7811, page.Files, nil, fakeReports{}, nil, tt.log).ServeHTTP(res, req)
			if res.Code != tt.status || !strings.Contains(res.Body.String(), tt.body) {
				t.Errorf("%d %s, want %d %q", res.Code, res.Body, tt.status, tt.body)
			}
		})
	}
}
