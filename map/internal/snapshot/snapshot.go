// Package snapshot keeps the last answer of hopper map --json, with the live commits filled
// in, so that any number of open pages cost one refresh every few seconds.
package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	keep   = 5 * time.Second
	format = 1 // the version of hopper map --json this server knows
)

// Cache serves the newest snapshot.
type Cache struct {
	ctx     context.Context
	now     func() time.Time
	read    func(context.Context) ([]byte, error)
	commits func(context.Context, []string) map[string]string

	mu       sync.Mutex
	running  chan struct{} // closed when the refresh under way ends; nil when there is none
	tried    time.Time     // when the last refresh ended
	err      error         // how it ended
	good     map[string]json.RawMessage
	goodTime time.Time
}

// New returns an empty Cache. read gets hopper map --json and commits the live commits by
// version URL. Refreshes run until ctx ends, whoever asked for them.
func New(ctx context.Context, now func() time.Time, read func(context.Context) ([]byte, error),
	commits func(context.Context, []string) map[string]string) *Cache {
	return &Cache{ctx: ctx, now: now, read: read, commits: commits}
}

// Get returns the snapshot as JSON, refreshed first when the last refresh ended 5 seconds ago
// or more. It waits for a refresh only as long as ctx lets it. After a failed refresh it
// returns the last good snapshot, marked stale; an error means there has been none.
func (c *Cache) Get(ctx context.Context) ([]byte, error) {
	c.mu.Lock()
	age := c.now().Sub(c.tried)
	if c.running == nil && (c.tried.IsZero() || age < 0 || age >= keep) {
		c.running = make(chan struct{})
		go c.refresh(c.running)
	}
	running := c.running
	c.mu.Unlock()
	if running != nil {
		select {
		case <-running:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.answer()
}

// Wait returns when no refresh is under way, or when ctx ends.
func (c *Cache) Wait(ctx context.Context) error {
	c.mu.Lock()
	running := c.running
	c.mu.Unlock()
	if running == nil {
		return nil
	}
	select {
	case <-running:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Cache) refresh(done chan struct{}) {
	snap, err := c.load()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tried, c.err = c.now(), err
	if err == nil {
		c.good, c.goodTime = snap, c.tried
	}
	c.running = nil
	close(done)
}

func (c *Cache) answer() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.good == nil {
		return nil, c.err
	}
	var problem *string
	if c.err != nil {
		s := c.err.Error()
		problem = &s
	}
	out := make(map[string]any, len(c.good)+3)
	for k, v := range c.good {
		out[k] = v
	}
	out["age_seconds"] = max(0, int64(c.now().Sub(c.goodTime).Seconds()))
	out["stale"] = c.err != nil
	out["error"] = problem
	return json.Marshal(out)
}

// load reads a snapshot and fills in each repo's live commit. Every other field stays as
// hopper wrote it, known here or not.
func (c *Cache) load() (map[string]json.RawMessage, error) {
	data, err := c.read(c.ctx)
	if err != nil {
		return nil, err
	}
	const bad = "hopper map --json printed something the map can't read; run it to see"
	var snap map[string]json.RawMessage
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, fmt.Errorf("%s: %w", bad, err)
	}
	var v int
	if err := json.Unmarshal(snap["v"], &v); err != nil {
		return nil, fmt.Errorf("%s: %w", bad, err)
	}
	if v != format {
		return nil, fmt.Errorf("hopper map --json has format %d, and this server knows only %d; stop it and run hopper map again", v, format)
	}
	var repos []map[string]json.RawMessage
	if err := json.Unmarshal(snap["repos"], &repos); err != nil {
		return nil, fmt.Errorf("%s: %w", bad, err)
	}

	destinations := make([]map[string]json.RawMessage, len(repos))
	addresses := make([]string, len(repos))
	var ask []string
	for i, repo := range repos {
		if len(repo["destination"]) == 0 {
			continue
		}
		if err := json.Unmarshal(repo["destination"], &destinations[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", bad, err)
		}
		if raw := destinations[i]["version_url"]; len(raw) > 0 {
			if err := json.Unmarshal(raw, &addresses[i]); err != nil {
				return nil, fmt.Errorf("%s: %w", bad, err)
			}
		}
		if addresses[i] != "" {
			ask = append(ask, addresses[i])
		}
	}
	found := c.commits(c.ctx, ask)
	if c.ctx.Err() != nil {
		return nil, errors.New("the map is stopping")
	}
	for i, repo := range repos {
		commit, ok := found[addresses[i]]
		if !ok {
			continue
		}
		if destinations[i]["commit"], err = json.Marshal(commit); err != nil {
			return nil, err
		}
		if repo["destination"], err = json.Marshal(destinations[i]); err != nil {
			return nil, err
		}
	}
	if snap["repos"], err = json.Marshal(repos); err != nil {
		return nil, err
	}
	return snap, nil
}
