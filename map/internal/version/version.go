// Package version finds the commit each repo's live site says it runs.
package version

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	keep         = 60 * time.Second
	limit        = 5 * time.Second
	maxBody      = 64 << 10
	maxRedirects = 3
)

// Fetcher reads version URLs and remembers each answer for a minute, also when there was none.
type Fetcher struct {
	now    func() time.Time
	limit  time.Duration
	client *http.Client

	mu    sync.Mutex
	known map[string]answer
}

type answer struct {
	commit string
	at     time.Time
}

// New returns a Fetcher that takes the time from now.
func New(now func() time.Time) *Fetcher {
	return &Fetcher{
		now:   now,
		limit: limit,
		known: map[string]answer{},
		client: &http.Client{CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errors.New("too many redirects")
			}
			return nil
		}},
	}
}

// Commits returns the live commit by URL. A URL that doesn't answer well within 5 seconds,
// or whose answer names no commit, is left out.
func (f *Fetcher) Commits(ctx context.Context, urls []string) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, f.limit)
	defer cancel()
	ask := map[string]bool{}
	f.mu.Lock()
	for _, u := range urls {
		age := f.now().Sub(f.known[u].at)
		if age < 0 || age >= keep {
			ask[u] = true
		}
	}
	f.mu.Unlock()

	var wg sync.WaitGroup
	for u := range ask {
		wg.Go(func() {
			commit := f.fetch(ctx, u)
			f.mu.Lock()
			defer f.mu.Unlock()
			f.known[u] = answer{commit: commit, at: f.now()}
		})
	}
	wg.Wait()

	commits := map[string]string{}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range urls {
		if c := f.known[u].commit; c != "" {
			commits[u] = c
		}
	}
	return commits
}

// fetch returns the commit at address, or "" for any problem: the map then shows it as
// unknown, and the body, which could be anything, goes no further.
func (f *Fetcher) fetch(ctx context.Context, address string) string {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return ""
	}
	res, err := f.client.Do(req)
	if err != nil {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if closeErr := res.Body.Close(); err != nil || closeErr != nil {
		return ""
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return ""
	}
	return findCommit(string(body), len(body) == maxBody)
}

var (
	words = regexp.MustCompile(`[0-9A-Za-z]+`)
	hex   = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// findCommit returns the commit a version page names, or "". hopper's own check asks git
// about every hex word; the map can't, so it is stricter: a whole 40-character word, else a
// shorter one with both letters and digits (so not a date, a build number or a word) and no
// "-" beside it (so not a part of a UUID). cut says the text may end in the middle of a word.
func findCommit(text string, cut bool) string {
	short := ""
	for _, at := range words.FindAllStringIndex(text, -1) {
		start, end := at[0], at[1]
		word := text[start:end]
		if !hex.MatchString(word) || (cut && end == len(text)) {
			continue
		}
		if len(word) == 40 {
			return word
		}
		dashed := (start > 0 && text[start-1] == '-') || (end < len(text) && text[end] == '-')
		if short == "" && !dashed && strings.ContainsAny(word, "abcdef") && strings.ContainsAny(word, "0123456789") {
			short = word
		}
	}
	return short
}
