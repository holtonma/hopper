// Package server answers the map's pages and data on localhost. Everything it serves is
// read-only, and may hold the titles of private issues: see secure.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strconv"

	"github.com/holtonma/hopper/map/internal/hopper"
)

// newest is how many events a page gets when it opens.
const newest = 50

// Snapshots gives the current snapshot as JSON.
type Snapshots interface {
	Get(context.Context) ([]byte, error)
}

// Log reads the events log.
type Log interface {
	EventsSince(ctx context.Context, line int64) (hopper.Events, error)
	EventsEnd(ctx context.Context) (int64, error)
}

// New returns the map's handler, for a server on the given port of this machine.
func New(port int, files fs.FS, snapshots Snapshots, log Log, live Follower) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", file(files, "index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /map.css", file(files, "map.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /layout.js", file(files, "layout.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /live.js", file(files, "live.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /map.js", file(files, "map.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /snapshot.json", func(w http.ResponseWriter, r *http.Request) {
		data, err := snapshots.Get(r.Context())
		if err != nil {
			fail(w, http.StatusBadGateway, err.Error())
			return
		}
		write(w, http.StatusOK, data)
	})
	mux.HandleFunc("GET /events.json", func(w http.ResponseWriter, r *http.Request) {
		since, ok := sinceLine(r)
		if !ok {
			fail(w, http.StatusBadRequest, "since takes a line number, like /events.json?since=12")
			return
		}
		got, err := events(r.Context(), log, since)
		if err != nil {
			fail(w, http.StatusBadGateway, err.Error())
			return
		}
		data, err := json.Marshal(got)
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		write(w, http.StatusOK, data)
	})
	mux.HandleFunc("GET /events", stream(live))
	return secure(port, mux)
}

// secure guards every route. The Host check stops a web page whose own name was pointed at
// 127.0.0.1 from reading the map through the browser (DNS rebinding). The headers keep the
// page from loading or sending anything elsewhere, and other sites from framing it.
func secure(port int, next http.Handler) http.Handler {
	hosts := []string{
		fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("localhost:%d", port), fmt.Sprintf("[::1]:%d", port),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if !slices.Contains(hosts, r.Host) {
			fail(w, http.StatusForbidden, fmt.Sprintf("open the map at http://%s/", hosts[0]))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func file(files fs.FS, name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			fail(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", contentType)
		send(w, http.StatusOK, data)
	}
}

// sinceLine returns the since of a request: -1 when it has none, and false for a bad one.
func sinceLine(r *http.Request) (int64, bool) {
	values, given := r.URL.Query()["since"]
	if !given {
		return -1, true
	}
	if len(values) != 1 {
		return 0, false
	}
	line, err := strconv.ParseUint(values[0], 10, 63)
	return int64(line), err == nil
}

// answer is what /events.json sends. Reset says the log was cut short since the reader's
// line, so what it has is of an older log.
type answer struct {
	hopper.Events
	Reset bool `json:"reset"`
}

// events returns the events after a line, or the newest ones when the line is -1 or past the
// log's end.
func events(ctx context.Context, log Log, since int64) (answer, error) {
	var p answer
	var err error
	if since >= 0 {
		p.Events, err = log.EventsSince(ctx, since)
		if err != nil || p.End >= since {
			return whole(p), err
		}
		p.Reset = true
	}
	end, err := log.EventsEnd(ctx)
	if err != nil {
		return p, err
	}
	p.Events, err = log.EventsSince(ctx, max(0, end-newest))
	return whole(p), err
}

// whole makes no events an empty list, not null.
func whole(p answer) answer {
	if p.Events.Events == nil {
		p.Events.Events = []json.RawMessage{}
	}
	return p
}

func fail(w http.ResponseWriter, status int, why string) {
	data, err := json.Marshal(map[string]string{"error": why})
	if err != nil {
		status, data = http.StatusInternalServerError, []byte(`{"error": "the error couldn't be shown"}`)
	}
	write(w, status, data)
}

func write(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", "application/json")
	send(w, status, data)
}

func send(w http.ResponseWriter, status int, data []byte) {
	w.WriteHeader(status)
	if _, err := w.Write(data); err != nil {
		return // the reader is gone, and there is nobody else to tell
	}
}
