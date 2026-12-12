package version

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const sha = "0123456789abcdef0123456789abcdef01234567"

func TestFindCommit(t *testing.T) {
	uuid := "1b4e28ba-2fa1-11d2-883f-0016d3cca427"
	tests := []struct {
		name, text string
		cut        bool
		want       string
	}{
		{"plain", sha + "\n", false, sha},
		{"json", `{"commit": "` + sha + `"}`, false, sha},
		{"short", "v1.2 (abc1234)", false, "abc1234"},
		{"whole before short", "abc1234 " + sha, false, sha},
		{"a date first", `{"built": "20261212", "commit": "abc1234"}`, false, "abc1234"},
		{"an epoch first", `{"at": 1796000000, "commit": "` + sha + `"}`, false, sha},
		{"a UUID first", uuid + " abc1234", false, "abc1234"},
		{"only a UUID", uuid, false, ""},
		{"a word", "defaced feedface", false, ""},
		{"inside a word", "xabc1234 abc1234z", false, ""},
		{"all digits", "1234567", false, ""},
		{"whole after a dash", "main-" + sha, false, sha},
		{"short after a dash", "main-abc1234", false, ""},
		{"too long", sha + "0", false, ""},
		{"capitals", "ABC1234", false, ""},
		{"none", "ok", false, ""},
		{"cut off", "x " + sha[:20], true, ""},
		{"cut later", sha + " abc", true, sha},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := findCommit(tt.text, tt.cut); got != tt.want {
				t.Errorf("findCommit = %q, want %q", got, tt.want)
			}
		})
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newClock() *clock { return &clock{time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)} }

func TestCommits(t *testing.T) {
	stop := make(chan struct{})
	mux := http.NewServeMux()
	say := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			if _, err := w.Write([]byte(body)); err != nil {
				t.Log(err) // the client stops reading at 64 KB
			}
		}
	}
	mux.HandleFunc("/good", say(200, sha))
	mux.HandleFunc("/broken", say(500, sha))
	mux.HandleFunc("/none", say(200, "ok"))
	mux.HandleFunc("/far", say(200, strings.Repeat("x ", maxBody)+sha))
	mux.HandleFunc("/slow", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	})
	mux.Handle("/moved", http.RedirectHandler("/good", http.StatusFound))
	mux.Handle("/loop", http.RedirectHandler("/loop", http.StatusFound))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	defer close(stop)

	f := New(newClock().now)
	f.limit = time.Second
	urls := []string{"file:///etc/hosts", "https:///version", "::", "http://127.0.0.1:1/"}
	for _, path := range []string{"/good", "/broken", "/none", "/far", "/slow", "/moved", "/loop", "/missing"} {
		urls = append(urls, srv.URL+path)
	}
	want := map[string]string{srv.URL + "/good": sha, srv.URL + "/moved": sha}
	if got := f.Commits(t.Context(), urls); !maps.Equal(got, want) {
		t.Errorf("Commits = %v, want %v", got, want)
	}
}

func TestAnswersAreKeptForAMinute(t *testing.T) {
	var asked atomic.Int32
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(status)
		if _, err := w.Write([]byte(sha)); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c := newClock()
	f := New(c.now)
	check := func(wantCommit string, wantAsked int32) {
		t.Helper()
		got := f.Commits(t.Context(), []string{srv.URL, srv.URL})
		if got[srv.URL] != wantCommit || asked.Load() != wantAsked {
			t.Errorf("commit %q after %d requests, want %q after %d", got[srv.URL], asked.Load(), wantCommit, wantAsked)
		}
	}
	check(sha, 1)
	c.t = c.t.Add(59 * time.Second)
	check(sha, 1)
	status = http.StatusInternalServerError
	c.t = c.t.Add(time.Second)
	check("", 2) // a failure is an answer too
	status = http.StatusOK
	c.t = c.t.Add(59 * time.Second)
	check("", 2)
	c.t = c.t.Add(time.Second)
	check(sha, 3)
	c.t = c.t.Add(-time.Hour) // the clock was set back
	check(sha, 4)
}
