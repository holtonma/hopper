// Package snapshot keeps the last answer of hopper map --json, with the live commits filled
// in, so that any number of open pages share each refresh.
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
	gap    = 2 * time.Second // between refreshes, when events ask for them
	format = 2               // the version of hopper map --json this server knows
)

// Cache serves the newest snapshot.
type Cache struct {
	ctx     context.Context
	now     func() time.Time
	read    func(context.Context) ([]byte, error)
	commits func(context.Context, []string) map[string]string
	machine string

	mu       sync.Mutex
	running  chan struct{} // closed when the refresh under way ends; nil when there is none
	tried    time.Time     // when the last refresh ended
	err      error         // how it ended
	changes  int64         // how often Changed was called
	seen     int64         // what changes was when the last refresh started
	good     map[string]json.RawMessage
	goodTime time.Time
}

// New returns an empty Cache. read gets hopper map --json and commits the live commits by
// version URL; machine is this machine's name, or empty. Refreshes run until ctx ends, whoever
// asked for them.
func New(ctx context.Context, now func() time.Time, read func(context.Context) ([]byte, error),
	commits func(context.Context, []string) map[string]string, machine string) *Cache {
	return &Cache{ctx: ctx, now: now, read: read, commits: commits, machine: machine}
}

// Changed says that hopper did something. The next Get returns a snapshot read after this.
func (c *Cache) Changed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.changes++
}

// Get returns the snapshot as JSON, refreshed first when the last refresh ended 5 seconds ago
// or more, or started before the last Changed. It waits for a refresh only as long as ctx lets
// it. After a failed refresh it returns the last good snapshot, marked stale; an error means
// there has been none.
func (c *Cache) Get(ctx context.Context) ([]byte, error) {
	c.mu.Lock()
	want := c.changes // a change after this call is for the next one, so this ends
	c.mu.Unlock()
	for {
		running, pause := c.next(want)
		if running == nil && pause == 0 {
			return c.answer()
		}
		if err := wait(ctx, running, pause); err != nil {
			return nil, err
		}
	}
}

// next says what a Get must wait for before it can answer with a snapshot that has seen want
// changes: the end of a refresh, which it starts when one is due, or a pause, or nothing.
func (c *Cache) next(want int64) (<-chan struct{}, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running != nil {
		return c.running, 0
	}
	age := c.now().Sub(c.tried)
	if !c.tried.IsZero() && age >= 0 && age < keep {
		if c.seen >= want {
			return nil, 0
		}
		if age < gap {
			return nil, gap - age
		}
	}
	c.running = make(chan struct{})
	c.seen = c.changes
	go c.refresh(c.running)
	return c.running, 0
}

// wait returns when done is closed or, without one, after the pause.
func wait(ctx context.Context, done <-chan struct{}, pause time.Duration) error {
	var over <-chan time.Time
	if done == nil {
		timer := time.NewTimer(pause)
		defer timer.Stop()
		over = timer.C
	}
	select {
	case <-done:
		return nil
	case <-over:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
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
	out := make(map[string]any, len(c.good)+4)
	for k, v := range c.good {
		out[k] = v
	}
	out["age_seconds"] = max(0, int64(c.now().Sub(c.goodTime).Seconds()))
	out["stale"] = c.err != nil
	out["error"] = problem
	out["machine"] = c.machine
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
