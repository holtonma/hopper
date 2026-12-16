package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/holtonma/hopper/map/internal/door"
	"github.com/holtonma/hopper/map/internal/follow"
	"github.com/holtonma/hopper/map/internal/hopper"
	"github.com/holtonma/hopper/map/internal/page"
)

const (
	token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	other = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
)

func setToken(t *testing.T, file, value string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// private returns a door and its token file.
func private(t *testing.T) (*door.Door, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "token")
	setToken(t, file, token)
	d, err := door.Open(file, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return d, file
}

// visit is ask, from another device that may have a cookie.
func visit(t *testing.T, h http.Handler, method, target string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return ask(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cookie != nil {
			r.AddCookie(cookie)
		}
		h.ServeHTTP(w, r)
	}), method, "den.local:7811", target)
}

func refused(t *testing.T, what string, res *httptest.ResponseRecorder) {
	t.Helper()
	if res.Code != 401 || !strings.Contains(res.Body.String(), "hopper map --link --port 7811") || res.Header().Get("Set-Cookie") != "" {
		t.Errorf("%s: %d, cookie %q, %s", what, res.Code, res.Header().Get("Set-Cookie"), res.Body)
	}
	if res.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("%s: Content-Type %q", what, res.Header().Get("Content-Type"))
	}
}

var everywhere = []struct {
	method, target string
	status         int // with the cookie
}{
	{"GET", "/", 200}, {"HEAD", "/", 200}, {"GET", "/map.css", 200}, {"GET", "/layout.js", 200}, {"GET", "/live.js", 200},
	{"GET", "/map.js", 200}, {"GET", "/manifest.webmanifest", 200}, {"GET", "/icon.svg", 200},
	{"GET", "/icon-180.png", 200}, {"GET", "/icon-192.png", 200}, {"GET", "/icon-512.png", 200}, {"GET", "/snapshot.json", 200}, {"GET", "/events.json", 200}, {"GET", "/events.json?since=x", 400},
	{"GET", "/dom.js", 200}, {"GET", "/reports", 200}, {"GET", "/report.js", 200}, {"GET", "/reports.js", 200},
	{"GET", "/report.json?from=2026-12-07&to=2026-12-07", 200}, {"GET", "/report.json", 400},
	{"HEAD", "/events", 200}, {"GET", "/events?since=x", 400},
	{"GET", "/nope", 404}, {"GET", "/index.html", 404}, {"POST", "/snapshot.json", 405}, {"PUT", "/", 405}, {"OPTIONS", "/", 405},
}

func TestLANNeedsTheCookieEverywhere(t *testing.T) {
	d, _ := private(t)
	live := follow.New(filepath.Join(t.TempDir(), "none"), func() {})
	go live.Run(t.Context())
	h := NewLAN(7811, d, page.Files, fakeSnapshots{data: `{"v":1}`}, fakeReports{}, fakeLog{lines: 2}, live)
	body := visit(t, h, "GET", "/", nil).Body.String()
	for _, tt := range everywhere {
		what := tt.method + " " + tt.target
		res := visit(t, h, tt.method, tt.target, nil)
		refused(t, what, res)
		if res.Body.String() != body {
			t.Errorf("%s: its 401 differs from that of /", what)
		}
		refused(t, what+" with the token as its cookie", visit(t, h, tt.method, tt.target, &http.Cookie{Name: "hopper_map_7811", Value: token}))
		refused(t, what+" with another token's cookie", visit(t, h, tt.method, tt.target, d.NewCookie(other, 7811)))
		if res := visit(t, h, tt.method, tt.target, d.NewCookie(token, 7811)); res.Code != tt.status {
			t.Errorf("%s with the cookie: %d, want %d", what, res.Code, tt.status)
		}
	}
}

func TestTheLinkIsSwappedForACookie(t *testing.T) {
	d, _ := private(t)
	h := NewLAN(7811, d, page.Files, fakeSnapshots{data: `{"v":1}`}, fakeReports{}, fakeLog{}, nil)
	res := visit(t, h, "GET", "/?t="+token, nil)
	if res.Code != 303 || res.Header().Get("Location") != "/" || strings.Contains(res.Body.String(), token) {
		t.Errorf("the link: %d to %q, %q", res.Code, res.Header().Get("Location"), res.Body)
	}
	set := res.Header().Get("Set-Cookie")
	for _, want := range []string{"hopper_map_7811=", "Path=/", "Max-Age=7776000", "HttpOnly", "SameSite=Strict"} {
		if !strings.Contains(set, want) {
			t.Errorf("Set-Cookie %q lacks %s", set, want)
		}
	}
	if strings.Contains(set, token) {
		t.Error("the cookie holds the token")
	}
	cookies := res.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("%d cookies", len(cookies))
	}
	if res := visit(t, h, "GET", "/snapshot.json", cookies[0]); res.Code != 200 || res.Body.String() != `{"v":1}` {
		t.Errorf("with the cookie: %d %s", res.Code, res.Body)
	}

	for _, target := range []string{
		"/?t=", "/?t=" + other, "/?t=%3Cscript%3Ehello", "/?t=" + token + "&t=" + token, "/?t=" + token + "A", "/?t=" + strings.Repeat("A", 5000),
		// What Go can't decode, it drops from the query, so these have no t, or one good one.
		"/?t=%ZZ", "/?t=%", "/?t=" + token + "%ZZ", "/?t=" + token + "&t=%ZZ", "/?t=%ZZ&t=" + token, "/?%ZZ=1&t=" + token,
		"/?t=" + token + ";", "/?t=" + token + "&t=" + token + ";",
	} {
		for _, cookie := range []*http.Cookie{nil, d.NewCookie(token, 7811)} {
			res := visit(t, h, "GET", target, cookie)
			refused(t, target, res)
			if strings.Contains(res.Body.String(), "script") || strings.Contains(res.Body.String(), "AAAA") {
				t.Errorf("%.50s: the page repeats it", target)
			}
		}
	}
	// The link works only on /, so the token stays out of every other address.
	for _, target := range []string{"/snapshot.json", "/events", "/map.js", "/nope", "//"} {
		refused(t, target, visit(t, h, "GET", "http://den.local"+target+"?t="+token, nil))
	}
	refused(t, "POST", visit(t, h, "POST", "/?t="+token, nil))
}

func TestANewTokenShutsEveryoneOut(t *testing.T) {
	d, file := private(t)
	h := NewLAN(7811, d, page.Files, fakeSnapshots{data: `{"v":1}`}, fakeReports{}, fakeLog{}, nil)
	setToken(t, file, other)
	refused(t, "the old link", visit(t, h, "GET", "/?t="+token, nil))
	refused(t, "the old cookie", visit(t, h, "GET", "/snapshot.json", d.NewCookie(token, 7811)))
	if res := visit(t, h, "GET", "/?t="+other, nil); res.Code != 303 {
		t.Errorf("the new link: %d", res.Code)
	}
}

// doorAt returns a door to the token file whose clock is off by some time.
func doorAt(t *testing.T, file string, off time.Duration) *door.Door {
	t.Helper()
	d, err := door.Open(file, func() time.Time { return time.Now().Add(off) })
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const days90 = 90 * 24 * time.Hour

func TestTheCookieEndsAfter90DaysEverywhere(t *testing.T) {
	d, file := private(t)
	live := follow.New(filepath.Join(t.TempDir(), "none"), func() {})
	go live.Run(t.Context())
	h := NewLAN(7811, d, page.Files, fakeSnapshots{data: `{"v":1}`}, fakeReports{}, fakeLog{lines: 2}, live)
	expired := doorAt(t, file, -days90).NewCookie(token, 7811)
	for _, tt := range everywhere {
		refused(t, tt.method+" "+tt.target, visit(t, h, tt.method, tt.target, expired))
	}
	// The link still works, and lets the device in for another 90 days.
	cookies := visit(t, h, "GET", "/?t="+token, expired).Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("%d cookies", len(cookies))
	}
	if res := visit(t, h, "GET", "/snapshot.json", cookies[0]); res.Code != 200 {
		t.Errorf("after the link was opened again: %d", res.Code)
	}
}

// A browser keeps one set of cookies for all ports of a host.
func TestTwoMapsOnOneHost(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	open := func(h http.Handler, port int, query string) *httptest.ResponseRecorder {
		address := &url.URL{Scheme: "http", Host: fmt.Sprintf("den.local:%d", port), Path: "/", RawQuery: query}
		r := httptest.NewRequestWithContext(t.Context(), "GET", address.String(), nil)
		for _, c := range jar.Cookies(address) {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		jar.SetCookies(address, w.Result().Cookies())
		return w
	}
	first, _ := private(t)
	second, file := private(t)
	setToken(t, file, other)
	maps := map[int]http.Handler{
		7811: NewLAN(7811, first, page.Files, nil, fakeReports{}, nil, nil),
		7812: NewLAN(7812, second, page.Files, nil, fakeReports{}, nil, nil),
	}
	for port, token := range map[int]string{7811: token, 7812: other} {
		if res := open(maps[port], port, "t="+token); res.Code != 303 {
			t.Errorf("the link of port %d: %d", port, res.Code)
		}
	}
	for port, h := range maps {
		if res := open(h, port, ""); res.Code != 200 {
			t.Errorf("port %d, after both links were opened: %d", port, res.Code)
		}
	}
}

// replacing is a hopper during whose work the token is replaced.
type replacing struct {
	fakeLog
	replace func()
}

func (f replacing) Get(context.Context) ([]byte, error) {
	f.replace()
	return []byte(`{"private":1}`), nil
}

// replacingReports is the same for a report.
type replacingReports struct{ replacing }

func (f replacingReports) Get(ctx context.Context, _ hopper.ReportQuery) ([]byte, error) {
	return f.replacing.Get(ctx)
}

func (f replacing) EventsEnd(ctx context.Context) (int64, error) {
	f.replace()
	return f.fakeLog.EventsEnd(ctx)
}

func TestANewTokenStopsAnAnswerUnderWay(t *testing.T) {
	for _, target := range []string{"/snapshot.json", "/events.json", "/report.json?from=2026-12-07&to=2026-12-07"} {
		d, file := private(t)
		slow := replacing{fakeLog{lines: 2}, func() { setToken(t, file, other) }}
		h := NewLAN(7811, d, page.Files, slow, replacingReports{slow}, slow, nil)
		refused(t, target, visit(t, h, "GET", target, d.NewCookie(token, 7811)))
	}
}

// starting is a follower during whose start the token is replaced.
type starting struct {
	Follower
	replace func()
	err     error
}

func (f starting) Start(context.Context, int64) (follow.Position, error) {
	f.replace()
	return follow.Position{}, f.err
}

func TestANewTokenStopsAStreamThatIsStarting(t *testing.T) {
	for _, err := range []error{nil, errors.New("open private/events.jsonl: permission denied")} {
		for _, method := range []string{"GET", "HEAD"} {
			d, file := private(t)
			live := starting{replace: func() { setToken(t, file, other) }, err: err}
			h := NewLAN(7811, d, page.Files, nil, fakeReports{}, nil, live)
			refused(t, fmt.Sprintf("%s with the error %v", method, err), visit(t, h, method, "/events", d.NewCookie(token, 7811)))
		}
	}
}

// oneEvent is a log with one event, whose bytes the test keeps.
type oneEvent struct{ data json.RawMessage }

func (l oneEvent) EventsEnd(context.Context) (int64, error) { return 1, nil }

func (l oneEvent) EventsSince(context.Context, int64) (hopper.Events, error) {
	return hopper.Events{End: 1, Events: []json.RawMessage{l.data}}, nil
}

// The token can also be replaced while a long answer is encoded, so the check comes after that: an
// event that changes during the check is sent as it was before.
func TestEventsAreEncodedBeforeTheLastCheck(t *testing.T) {
	log := oneEvent{json.RawMessage(`{"n":1}`)}
	g := guard{still: func(*http.Request) bool {
		copy(log.data, `{"n":2}`)
		return true
	}}
	res := visit(t, headers(routes(page.Files, nil, nil, log, nil, g)), "GET", "/events.json", nil)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `{"n":1}`) {
		t.Errorf("%d %s", res.Code, res.Body)
	}
}

func TestANewTokenEndsAStream(t *testing.T) {
	d, file := private(t)
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(path, []byte(lines(1, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		live := follow.New(path, func() {})
		go live.Run(t.Context())
		req := httptest.NewRequestWithContext(t.Context(), "GET", "/events?since=0", nil)
		req.AddCookie(d.NewCookie(token, 7811))
		w := &wire{header: http.Header{}}
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			NewLAN(7811, d, page.Files, nil, fakeReports{}, nil, live).ServeHTTP(w, req)
		}()
		if got := w.got(); got != sent(1, 1) {
			t.Fatalf("the stream sent %q", got)
		}
		setToken(t, file, other)
		if err := os.WriteFile(path, []byte(lines(1, 2)), 0o600); err != nil {
			t.Fatal(err)
		}
		<-ended // at the new line, or at the latest at the next heartbeat
		if got := w.got(); got != "" {
			t.Errorf("after the new token the stream sent %q", got)
		}
	})
}

func TestAnExpiredCookieEndsAStream(t *testing.T) {
	_, file := private(t)
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(path, []byte(lines(1, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		d := doorAt(t, file, 0)
		live := follow.New(path, func() {})
		go live.Run(t.Context())
		req := httptest.NewRequestWithContext(t.Context(), "GET", "/events?since=0", nil)
		req.AddCookie(doorAt(t, file, 5*time.Second-days90).NewCookie(token, 7811)) // it has 5 seconds left
		w := &wire{header: http.Header{}}
		ended := make(chan struct{})
		began := time.Now()
		go func() {
			defer close(ended)
			NewLAN(7811, d, page.Files, nil, fakeReports{}, nil, live).ServeHTTP(w, req)
		}()
		if got := w.got(); got != sent(1, 1) {
			t.Fatalf("the stream sent %q", got)
		}
		select {
		case <-ended: // at the next heartbeat
		case <-time.After(time.Minute):
			t.Fatal("the stream is still open a minute later")
		}
		if got := w.got(); got != "" || time.Since(began) > heartbeat {
			t.Errorf("after %v the stream ended, and sent %q", time.Since(began), got)
		}
	})
}
