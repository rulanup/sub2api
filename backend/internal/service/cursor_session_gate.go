package service

import (
	"context"
	"io"
	"sync"
	"time"
)

// Per-conversation serialization for the Cursor endpoint.
//
// Cursor replays the whole history every turn, and Anthropic caches on an exact
// prefix. Two turns of one conversation arriving at the same time would both
// write the same cache prefix and interleave their streams, so one of them is
// wasted work and the conversation's history can be reordered. Anthropic has no
// server-side notion of a session here, so the gateway enforces "one turn at a
// time per conversation" itself.

// cursorSessionWait bounds how long a second turn waits for the first one. A
// turn that never finishes must not park every later turn indefinitely. It is a
// variable so tests can shorten it.
var cursorSessionWait = 2 * time.Minute

// sessionGate is a keyed mutex with reference-counted entries, so an idle
// conversation leaves nothing behind.
type sessionGate struct {
	mu      sync.Mutex
	entries map[string]*gateEntry
}

type gateEntry struct {
	sem  chan struct{}
	refs int
}

// process-wide because a Cursor conversation is identified by content, not by a
// connection; multi-instance deployments need a shared store instead.
var cursorSessionGate = &sessionGate{entries: make(map[string]*gateEntry)}

// acquire blocks until key is free and returns the release function. A
// cancelled context or an expired wait returns an error and leaves no entry
// behind.
func (g *sessionGate) acquire(ctx context.Context, key string) (func(), error) {
	if key == "" {
		return func() {}, nil
	}

	g.mu.Lock()
	entry := g.entries[key]
	if entry == nil {
		entry = &gateEntry{sem: make(chan struct{}, 1)}
		g.entries[key] = entry
	}
	entry.refs++
	g.mu.Unlock()

	waitCtx, cancel := context.WithTimeout(ctx, cursorSessionWait)
	defer cancel()

	select {
	case entry.sem <- struct{}{}:
		return func() {
			<-entry.sem
			g.drop(key, entry)
		}, nil
	case <-waitCtx.Done():
		g.drop(key, entry)
		return nil, waitCtx.Err()
	}
}

func (g *sessionGate) drop(key string, entry *gateEntry) {
	g.mu.Lock()
	entry.refs--
	if entry.refs <= 0 {
		delete(g.entries, key)
	}
	g.mu.Unlock()
}

// active reports how many entries the gate currently tracks. Test-only.
func (g *sessionGate) active() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.entries)
}

// gatedBody releases the conversation lock when the stream is closed. Ownership
// of the body passes to the caller, so the release has to travel with it.
type gatedBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *gatedBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}
