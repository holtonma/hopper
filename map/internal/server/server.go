// Package server answers the map's pages and data, on this machine or, with NewLAN, on the local
// network. Everything it serves is read-only, and may hold the titles of private issues: see
// onlyHere and onlyInvited.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/holtonma/hopper/map/internal/door"
	"github.com/holtonma/hopper/map/internal/hopper"
	"github.com/holtonma/hopper/map/internal/install"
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

// Reports gives slowdown reports as JSON.
type Reports interface {
	Get(context.Context, hopper.ReportQuery) ([]byte, error)
}

// New returns the map's handler, for a server on the given port of this machine.
func New(port int, files fs.FS, snapshots Snapshots, reports Reports, log Log, live Follower) http.Handler {
	anyone := guard{still: func(*http.Request) bool { return true }}
	return headers(onlyHere(port, routes(files, snapshots, reports, log, live, anyone)))
}

// NewLAN returns the map's handler for a server on the given port that other devices reach. It
// answers only those that came in by the private link.
func NewLAN(port int, d *door.Door, files fs.FS, snapshots Snapshots, reports Reports, log Log, live Follower) http.Handler {
	invited := guard{
		still:  func(r *http.Request) bool { return d.Cookie(r, port) },
		refuse: unauthorized(port),
	}
	return headers(onlyInvited(port, d, invited, routes(files, snapshots, reports, log, live, invited)))
}

// guard says whether a request may still be answered, and answers one that may not. A route that
// takes its time asks again before it sends anything, since the token can be replaced meanwhile, or
// the cookie expire.
type guard struct {
	still  func(*http.Request) bool
	refuse http.HandlerFunc
}

func routes(files fs.FS, snapshots Snapshots, reports Reports, log Log, live Follower, g guard) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", file(files, "index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /reports", file(files, "reports.html", "text/html; charset=utf-8"))
	for _, name := range []string{"dom.js", "report.js", "reports.js"} {
		mux.HandleFunc("GET /"+name, file(files, name, "text/javascript; charset=utf-8"))
	}
	mux.HandleFunc("GET /report.json", func(w http.ResponseWriter, r *http.Request) {
		query, problem := reportQuery(r.URL.RawQuery)
		if problem != "" {
			fail(w, http.StatusBadRequest, problem)
			return
		}
		data, err := reports.Get(r.Context(), query)
		if !g.still(r) {
			g.refuse(w, r)
			return
		}
		if err != nil {
			fail(w, http.StatusBadGateway, err.Error())
			return
		}
		write(w, http.StatusOK, data)
	})
	mux.HandleFunc("GET /map.css", file(files, "map.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /layout.js", file(files, "layout.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /live.js", file(files, "live.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /map.js", file(files, "map.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /manifest.webmanifest", made(install.Manifest, "application/manifest+json"))
	for _, icon := range install.Icons() {
		mux.HandleFunc("GET "+icon.Path, made(icon.Data, icon.Type))
	}
	mux.HandleFunc("GET /snapshot.json", func(w http.ResponseWriter, r *http.Request) {
		data, err := snapshots.Get(r.Context())
		if !g.still(r) {
			g.refuse(w, r)
			return
		}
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
		data, broken := json.Marshal(got) // before the check, since a long answer takes its time
		if !g.still(r) {
			g.refuse(w, r)
			return
		}
		if err != nil {
			fail(w, http.StatusBadGateway, err.Error())
			return
		}
		if broken != nil {
			fail(w, http.StatusInternalServerError, broken.Error())
			return
		}
		write(w, http.StatusOK, data)
	})
	mux.HandleFunc("GET /events", stream(live, g))
	return mux
}

// headers go on every answer. They keep the page from loading or sending anything elsewhere, and
// other sites from framing it.
func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// onlyHere guards every route on this machine. The Host check stops a web page whose own name was
// pointed at 127.0.0.1 from reading the map through the browser (DNS rebinding).
func onlyHere(port int, next http.Handler) http.Handler {
	hosts := []string{
		fmt.Sprintf("127.0.0.1:%d", port), fmt.Sprintf("localhost:%d", port), fmt.Sprintf("[::1]:%d", port),
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slices.Contains(hosts, r.Host) {
			fail(w, http.StatusForbidden, fmt.Sprintf("open the map at http://%s/", hosts[0]))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// onlyInvited guards every route on the local network, unknown ones too. The private link, /?t=...,
// swaps its token for a cookie and leaves the address bar; everything else needs the cookie. A
// web page whose name was pointed at this machine has no cookie, so there is no Host check.
func onlyInvited(port int, d *door.Door, g guard, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" && r.Method == http.MethodGet {
			// URL.Query would drop what it can't decode, and with it a bad token.
			query, err := url.ParseQuery(r.URL.RawQuery)
			given, has := query["t"]
			if err != nil || has && (len(given) != 1 || !d.Link(given[0])) {
				g.refuse(w, r)
				return
			}
			if has {
				http.SetCookie(w, d.NewCookie(given[0], port))
				w.Header().Set("Location", "/")
				w.WriteHeader(http.StatusSeeOther)
				return
			}
		}
		if !g.still(r) {
			g.refuse(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// unauthorized answers with one fixed page, which repeats nothing of the request. Its link is for
// someone who followed the private link from another website: browsers hold the new cookie back
// then, until a click on a page of the map itself.
func unauthorized(port int) http.HandlerFunc {
	page := fmt.Appendf(nil, `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>hopper map</title>
<h1>This map is private</h1>
<p>Open it with its private link. On the computer that runs the map, this prints it: <code>hopper map --link --port %d</code></p>
<p>Did you just open that link? <a href="/">Go to the map</a>.</p>
</html>
`, port)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		send(w, http.StatusUnauthorized, page)
	}
}

func file(files fs.FS, name, contentType string) http.HandlerFunc {
	return made(func() ([]byte, error) { return fs.ReadFile(files, name) }, contentType)
}

func made(get func() ([]byte, error), contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		data, err := get()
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

// reportQuery reads the query of /report.json, or says what is wrong with it. It takes one day, or one
// week from a Monday: what the page asks for, and no more.
func reportQuery(raw string) (q hopper.ReportQuery, problem string) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, "the address can't be read; open /reports"
	}
	for name, given := range values {
		if !slices.Contains([]string{"from", "to", "repo", "issues"}, name) || len(given) != 1 {
			return q, "a report takes from, to, repo and issues, each once; open /reports"
		}
	}
	var badFrom, badTo error
	q.From, badFrom = time.Parse(time.DateOnly, values.Get("from"))
	q.To, badTo = time.Parse(time.DateOnly, values.Get("to"))
	if badFrom != nil || badTo != nil {
		return q, "from and to take dates, like 2026-12-07"
	}
	week := q.From.Weekday() == time.Monday && q.From.AddDate(0, 0, 6).Equal(q.To)
	if !week && !q.From.Equal(q.To) {
		return q, "a report covers one day, or one week from a Monday to its Sunday"
	}
	if q.Repo = values.Get("repo"); values.Has("repo") && !hopper.ValidRepo(q.Repo) {
		return q, "repo takes owner/name"
	}
	if q.Issues = values.Has("issues"); q.Issues && (values.Get("issues") != "1" || q.Repo == "") {
		return q, "issues takes 1, and needs a repo"
	}
	return q, ""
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
