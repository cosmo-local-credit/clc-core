package api

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

const (
	marketMapCacheTTL      = 15 * time.Second
	marketMapCacheMaxBytes = 64 << 20
	marketMapConcurrency   = 32
	marketMapQueue         = 128
)

var (
	errMarketMapCapacity = errors.New("market map capacity is temporarily full")
)

type (
	responsePageCacheEntry struct {
		key       string
		result    any
		loadedAt  time.Time
		sizeBytes int
	}

	responsePageCache struct {
		mu       sync.Mutex
		entries  map[string]*list.Element
		order    *list.List
		bytes    int
		now      func() time.Time
		ttl      time.Duration
		maxBytes int
	}

	marketMapExecutor struct {
		slots   chan struct{}
		pending atomic.Int64
	}
)

func newMarketMapCache(now func() time.Time) *responsePageCache {
	return newResponsePageCache(now, marketMapCacheTTL, marketMapCacheMaxBytes)
}

func newResponsePageCache(now func() time.Time, ttl time.Duration, maxBytes int) *responsePageCache {
	return &responsePageCache{
		entries:  make(map[string]*list.Element),
		order:    list.New(),
		now:      now,
		ttl:      ttl,
		maxBytes: maxBytes,
	}
}

func (c *responsePageCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	entry, ok := element.Value.(*responsePageCacheEntry)
	if !ok {
		c.removeInvalidElement(key, element)
		return nil, false
	}
	if c.now().Sub(entry.loadedAt) >= c.ttl {
		c.remove(element)
		return nil, false
	}
	c.order.MoveToFront(element)
	return entry.result, true
}

func (c *responsePageCache) set(key string, result any) {
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.entries[key]; ok {
		c.remove(existing)
	}
	entry := &responsePageCacheEntry{key: key, result: result, loadedAt: c.now(), sizeBytes: len(encoded)}
	element := c.order.PushFront(entry)
	c.entries[key] = element
	c.bytes += entry.sizeBytes
	for c.bytes > c.maxBytes && c.order.Len() > 0 {
		c.remove(c.order.Back())
	}
}

// clear drops every cached public map response after a committed catalog write
// removes a resource. The cache is deliberately small and short-lived, so a
// full clear is safer than trying to infer which filter combinations held it.
func (c *responsePageCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*list.Element)
	c.order.Init()
	c.bytes = 0
}

func (c *responsePageCache) remove(element *list.Element) {
	entry, ok := element.Value.(*responsePageCacheEntry)
	if !ok {
		c.order.Remove(element)
		return
	}
	delete(c.entries, entry.key)
	c.order.Remove(element)
	c.bytes -= entry.sizeBytes
}

func (c *responsePageCache) removeInvalidElement(key string, element *list.Element) {
	delete(c.entries, key)
	c.order.Remove(element)
}

func newMarketMapExecutor() *marketMapExecutor {
	return &marketMapExecutor{slots: make(chan struct{}, marketMapConcurrency)}
}

func (e *marketMapExecutor) run(
	ctx context.Context,
	load func(context.Context) (any, error),
) (any, error) {
	if e.pending.Add(1) > marketMapConcurrency+marketMapQueue {
		e.pending.Add(-1)
		return nil, errMarketMapCapacity
	}
	defer e.pending.Add(-1)
	select {
	case e.slots <- struct{}{}:
		defer func() { <-e.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return load(ctx)
}
