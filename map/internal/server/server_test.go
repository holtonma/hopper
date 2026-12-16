package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/holtonma/hopper/map/internal/hopper"
	"github.com/holtonma/hopper/map/internal/page"
)

type fakeSnapshots struct {
	data string
	err  error
}

func (f fakeSnapshots) Get(context.Context) ([]byte, error) { return []byte(f.data), f.err }

// fakeReports answers with the query it was asked.
type fakeReports struct{ err error }

func (f fakeReports) Get(_ context.Context, q hopper.ReportQuery) ([]byte, error) {
	return fmt.Appendf(nil, `{"asked":"%s %s %s %t"}`, q.From.Format("0102"), q.To.Format("0102"), q.Repo, q.Issues), f.err
}

// fakeLog is an events log of so many lines; event N is {"n": N}.
type fakeLog struct {
	lines int64
	err   error
}

func (f fakeLog) EventsEnd(context.Context) (int64, error) { return f.lines, f.err }

func (f fakeLog) EventsSince(_ context.Context, line int64) (hopper.Events, error) {
	ev := hopper.Events{End: f.lines}
	for n := line + 1; n <= f.lines; n++ {
		ev.Events = append(ev.Events, json.RawMessage(fmt.Sprintf(`{"n":%d}`, n)))
	}
	return ev, f.err
}

func ask(t *testing.T, h http.Handler, method, host, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	req.Host = host
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	for name, want := range map[string]string{
		"Content-Security-Policy":      "frame-ancestors 'none'",
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "no-store",
	} {
		if got := res.Header().Get(name); !strings.Contains(got, want) {
			t.Errorf("%s %s: %s is %q, want %q", method, target, name, got, want)
		}
	}
	return res
}

const here = "127.0.0.1:7811"

// Every file that the page and the manifest name is served.
func TestNamedFilesAreServed(t *testing.T) {
	h := New(7811, page.Files, fakeSnapshots{}, fakeReports{}, fakeLog{}, nil)
	var named []string
	for _, match := range regexp.MustCompile(`(?:href|src)="(/[^"]*)"`).FindAllStringSubmatch(ask(t, h, "GET", here, "/").Body.String(), -1) {
		named = append(named, match[1])
	}
	var manifest struct{ Icons []struct{ Src, Type string } }
	if err := json.Unmarshal(ask(t, h, "GET", here, "/manifest.webmanifest").Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
	if len(named) != 10 || len(manifest.Icons) != 3 {
		t.Errorf("the page names %q and the manifest %v, want 10 files and 3 icons", named, manifest.Icons)
	}
	for _, icon := range manifest.Icons {
		named = append(named, icon.Src)
		if got := ask(t, h, "GET", here, icon.Src).Header().Get("Content-Type"); got != icon.Type {
			t.Errorf("%s is %q, want %q", icon.Src, got, icon.Type)
		}
	}
	for _, path := range named {
		if res := ask(t, h, "GET", here, path); res.Code != 200 {
			t.Errorf("%s answers %d", path, res.Code)
		}
	}
}

func TestRoutes(t *testing.T) {
	h := New(7811, page.Files, fakeSnapshots{data: `{"v":1}`}, fakeReports{}, fakeLog{lines: 2}, nil)
	tests := []struct {
		method, target string
		status         int
		contentType    string
		body           string
	}{
		{"GET", "/", 200, "text/html; charset=utf-8", "<title>hopper map</title>"},
		{"HEAD", "/", 200, "text/html; charset=utf-8", ""},
		{"GET", "/map.css", 200, "text/css; charset=utf-8", "font-variant-numeric"},
		{"GET", "/map.js", 200, "text/javascript; charset=utf-8", "textContent"},
		{"GET", "/live.js", 200, "text/javascript; charset=utf-8", "followLog"},
		{"GET", "/layout.js", 200, "text/javascript; charset=utf-8", "pointAt"},
		{"GET", "/dom.js", 200, "text/javascript; charset=utf-8", "textContent"},
		{"GET", "/reports", 200, "text/html; charset=utf-8", "<title>hopper reports</title>"},
		{"GET", "/report.js", 200, "text/javascript; charset=utf-8", "issueMarker"},
		{"GET", "/reports.js", 200, "text/javascript; charset=utf-8", "drawTrend"},
		{"GET", "/report.json?from=2026-12-07&to=2026-12-13", 200, "application/json", `{"asked":"1207 1213  false"}`},
		{"GET", "/reports.html", 404, "", ""},
		{"GET", "/reports/", 404, "", ""},
		{"POST", "/report.json", 405, "", ""},
		{"GET", "/manifest.webmanifest", 200, "application/manifest+json", `"start_url":"/"`},
		{"GET", "/icon.svg", 200, "image/svg+xml", "<svg"},
		{"GET", "/icon-180.png", 200, "image/png", "PNG"},
		{"GET", "/icon-192.png", 200, "image/png", "PNG"},
		{"GET", "/icon-512.png", 200, "image/png", "PNG"},
		{"GET", "/icon-64.png", 404, "", ""},
		{"GET", "/snapshot.json", 200, "application/json", `{"v":1}`},
		{"HEAD", "/snapshot.json", 200, "application/json", ""},
		{"GET", "/events.json", 200, "application/json", `{"end":2,"events":[{"n":1},{"n":2}],"reset":false}`},
		{"GET", "/nope", 404, "", ""},
		{"GET", "/index.html", 404, "", ""},
		{"POST", "/snapshot.json", 405, "", ""},
		{"DELETE", "/events.json", 405, "", ""},
		{"PUT", "/", 405, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.target, func(t *testing.T) {
			res := ask(t, h, tt.method, here, tt.target)
			if res.Code != tt.status {
				t.Errorf("status %d, want %d", res.Code, tt.status)
			}
			if got := res.Header().Get("Content-Type"); tt.contentType != "" && got != tt.contentType {
				t.Errorf("Content-Type %q, want %q", got, tt.contentType)
			}
			if !strings.Contains(res.Body.String(), tt.body) {
				t.Errorf("body %q, want %q", res.Body, tt.body)
			}
		})
	}
}

func TestOnlyThisMachinesNames(t *testing.T) {
	h := New(7811, page.Files, fakeSnapshots{data: `{"v":1}`}, fakeReports{}, fakeLog{}, nil)
	for host, want := range map[string]int{
		"127.0.0.1:7811": 200, "localhost:7811": 200, "[::1]:7811": 200,
		"127.0.0.1": 403, "localhost:80": 403, "evil.example.com:7811": 403, "": 403,
		"localhost:7811.evil.example.com": 403,
	} {
		res := ask(t, h, "GET", host, "/snapshot.json")
		if res.Code != want {
			t.Errorf("Host %q got %d, want %d", host, res.Code, want)
		}
		if want == 403 && strings.Contains(res.Body.String(), `"v"`) {
			t.Errorf("Host %q got the snapshot", host)
		}
	}
}

func TestEvents(t *testing.T) {
	tests := []struct {
		name, query string
		lines       int64
		status      int
		first, end  int64 // 0: no events
		reset       bool
	}{
		{"the newest", "", 120, 200, 71, 120, false},
		{"an empty log", "", 0, 200, 0, 0, false},
		{"since", "?since=118", 120, 200, 119, 120, false},
		{"since the start", "?since=0", 120, 200, 1, 120, false},
		{"nothing new", "?since=120", 120, 200, 0, 120, false},
		{"a log cut short", "?since=500", 120, 200, 71, 120, true},
		{"a word", "?since=x", 120, 400, 0, 0, false},
		{"negative", "?since=-1", 120, 400, 0, 0, false},
		{"a sign", "?since=%2B1", 120, 400, 0, 0, false},
		{"empty", "?since=", 120, 400, 0, 0, false},
		{"an option", "?since=--as", 120, 400, 0, 0, false},
		{"too big", "?since=9223372036854775808", 120, 400, 0, 0, false},
		{"twice", "?since=1&since=2", 120, 400, 0, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := ask(t, New(7811, page.Files, nil, fakeReports{}, fakeLog{lines: tt.lines}, nil), "GET", here, "/events.json"+tt.query)
			if res.Code != tt.status {
				t.Fatalf("status %d, want %d", res.Code, tt.status)
			}
			if tt.status != 200 {
				return
			}
			var got struct {
				End    int64
				Events []struct{ N int64 }
				Reset  bool
			}
			if err := json.Unmarshal(res.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			first := int64(0)
			if len(got.Events) > 0 {
				first = got.Events[0].N
			}
			if first != tt.first || got.End != tt.end || got.Reset != tt.reset || got.Events == nil {
				t.Errorf("got %s", res.Body)
			}
		})
	}
}

func TestFailuresAreSentences(t *testing.T) {
	err := errors.New("hopper: can't read project 1 of o.")
	h := New(7811, page.Files, fakeSnapshots{err: err}, fakeReports{err: err}, fakeLog{err: err}, nil)
	for _, target := range []string{"/snapshot.json", "/events.json", "/events.json?since=3", "/report.json?from=2026-12-07&to=2026-12-07"} {
		res := ask(t, h, "GET", here, target)
		if want := `{"error":"hopper: can't read project 1 of o."}`; res.Code != 502 || res.Body.String() != want {
			t.Errorf("%s: %d %s, want 502 %s", target, res.Code, res.Body, want)
		}
	}
}

func TestReportQueries(t *testing.T) {
	h := New(7811, page.Files, nil, fakeReports{}, nil, nil)
	for query, want := range map[string]string{
		"from=2026-12-07&to=2026-12-13&repo=o/app&issues=1": "1207 1213 o/app true",
		"from=2026-12-09&to=2026-12-09&repo=o%2Fapp":        "1209 1209 o/app false",
		"":                                                    "from and to take dates",
		"from=2026-12-07":                                     "from and to take dates",
		"from=2026-02-31&to=2026-03-03":                       "from and to take dates",
		"from=--json&to=2026-12-07":                           "from and to take dates",
		"from=2026-12-07&to=2026-12-08":                       "one day, or one week from a Monday",
		"from=2026-12-08&to=2026-12-14":                       "one day, or one week from a Monday",
		"from=2026-12-07&to=2026-12-06":                       "one day, or one week from a Monday",
		"from=2026-12-07&to=2026-12-07&repo=":                 "repo takes owner/name",
		"from=2026-12-07&to=2026-12-07&repo=--as":             "repo takes owner/name",
		"from=2026-12-07&to=2026-12-07&repo=o/a&repo=o/b":     "each once",
		"from=2026-12-07&to=2026-12-07&days=3":                "each once",
		"from=2026-12-07&to=2026-12-07&issues=1":              "needs a repo",
		"from=2026-12-07&to=2026-12-07&repo=o/app&issues=yes": "issues takes 1",
		"from=2026-12-07&to=%zz":                              "can't be read",
	} {
		res := ask(t, h, "GET", here, "/report.json?"+query)
		status := 400
		if strings.HasPrefix(want, "12") {
			status = 200
		}
		if res.Code != status || !strings.Contains(res.Body.String(), want) {
			t.Errorf("%s: %d %s, want %d %s", query, res.Code, res.Body, status, want)
		}
	}
}
