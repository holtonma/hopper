// Package reports keeps the last answers of hopper report slow for a minute, and runs one at a time, so
// that neither open pages nor another website that asks for the address can start a pile of them.
package reports

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/holtonma/hopper/map/internal/hopper"
)

const (
	keep = time.Minute
	most = 50 // answers kept
)

// Cache serves slowdown reports.
type Cache struct {
	ctx  context.Context
	now  func() time.Time
	read func(context.Context, hopper.ReportQuery) ([]byte, error)

	mu      sync.Mutex
	running *report // nil when there is none
	kept    map[hopper.ReportQuery]*report
}

// report is one run of hopper. Only query and done may be read before done is closed.
type report struct {
	query hopper.ReportQuery
	done  chan struct{}
	ended time.Time
	data  []byte
	err   error
}

// New returns an empty Cache. A report that began is read to its end, or until ctx ends, also when nobody
// waits for it any more: it may be building hopper, and the next try would have to start that again.
func New(ctx context.Context, now func() time.Time, read func(context.Context, hopper.ReportQuery) ([]byte, error)) *Cache {
	return &Cache{ctx: ctx, now: now, read: read, kept: map[hopper.ReportQuery]*report{}}
}

// Get returns a report as JSON, at most a minute old. It waits for its turn and for the answer only as
// long as ctx lets it. Errors aren't kept.
func (c *Cache) Get(ctx context.Context, query hopper.ReportQuery) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := c.next(query)
		select {
		case <-r.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if r.query == query {
			return r.data, r.err
		}
	}
}

// next returns the report to wait for: the one asked for, or the one whose turn it is now.
func (c *Cache) next(query hopper.ReportQuery) *report {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.kept[query]; r != nil && c.fresh(r) {
		return r
	}
	if c.running == nil {
		c.running = &report{query: query, done: make(chan struct{})}
		go c.run(c.running)
	}
	return c.running
}

func (c *Cache) fresh(r *report) bool {
	age := c.now().Sub(r.ended)
	return age >= 0 && age < keep
}

func (c *Cache) run(r *report) {
	if c.ctx.Err() != nil {
		r.err = errors.New("the map is stopping")
	} else {
		r.data, r.err = c.read(c.ctx, r.query)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r.ended = c.now()
	if r.err == nil {
		c.store(r)
	}
	c.running = nil
	close(r.done)
}

// store keeps a report, and drops those that are too old or too many.
func (c *Cache) store(r *report) {
	var oldest *report
	for query, other := range c.kept {
		if !c.fresh(other) {
			delete(c.kept, query)
		} else if oldest == nil || other.ended.Before(oldest.ended) {
			oldest = other
		}
	}
	if len(c.kept) >= most {
		delete(c.kept, oldest.query)
	}
	c.kept[r.query] = r
}

// Wait returns when no report is being read, or when ctx ends.
func (c *Cache) Wait(ctx context.Context) error {
	c.mu.Lock()
	running := c.running
	c.mu.Unlock()
	if running == nil {
		return nil
	}
	select {
	case <-running.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
