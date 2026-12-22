package storage

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RCooLeR/Pressprout/internal/builtinmodules"
)

const (
	// moduleSnapshotAge bounds how long a process serves a module state read
	// earlier, so a change made by another instance or the CLI arrives within it.
	moduleSnapshotAge = time.Second
	// moduleRefreshTimeout bounds a refresh shared by several requests, which
	// outlives the request that started it.
	moduleRefreshTimeout = 5 * time.Second
)

type moduleSnapshot struct {
	set  builtinmodules.Set
	read time.Time
}

// moduleCache holds the built-in module state a process serves. Reads and local
// changes finish in any order, so each takes a number when its view of the
// database is fixed and only a newer view replaces the snapshot. The zero value
// is ready to use.
type moduleCache struct {
	snapshot atomic.Pointer[moduleSnapshot]

	mu sync.Mutex
	// reads numbers database reads as they start; every read up to obsolete
	// may predate the snapshot and is not published.
	reads, obsolete uint64
	// writes numbers local changes while they hold the module graph lock, which
	// is their commit order; written is the newest one published.
	writes, written uint64
	refreshing      *moduleRefresh
}

// moduleRefresh is one database read shared by the requests that wait for it.
type moduleRefresh struct {
	done chan struct{}
	set  builtinmodules.Set
	err  error
}

type moduleLoad func(context.Context) (builtinmodules.Set, error)

// read loads the state now and publishes it unless a newer view arrived while
// it ran. It returns the newer of the two.
func (c *moduleCache) read(ctx context.Context, load moduleLoad) (builtinmodules.Set, error) {
	c.mu.Lock()
	c.reads++
	number := c.reads
	c.mu.Unlock()
	started := time.Now()
	set, err := load(ctx)
	if err != nil {
		return builtinmodules.Set{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if number <= c.obsolete {
		return c.snapshot.Load().set, nil
	}
	c.obsolete = number
	c.snapshot.Store(&moduleSnapshot{set: set, read: started})
	return set, nil
}

// current returns the snapshot while it is fresh and otherwise waits for one
// shared read. A failed or abandoned read keeps the last state, or treats every
// module as off before the first successful read.
func (c *moduleCache) current(ctx context.Context, load moduleLoad) builtinmodules.Set {
	if snapshot := c.snapshot.Load(); snapshot != nil && time.Since(snapshot.read) < moduleSnapshotAge {
		return snapshot.set
	}
	refresh := c.refresh(ctx, load)
	select {
	case <-refresh.done:
		if refresh.err == nil {
			return refresh.set
		}
	case <-ctx.Done():
	}
	if snapshot := c.snapshot.Load(); snapshot != nil {
		return snapshot.set
	}
	return builtinmodules.Set{}
}

// refresh joins the read in progress or starts one.
func (c *moduleCache) refresh(ctx context.Context, load moduleLoad) *moduleRefresh {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refreshing != nil {
		return c.refreshing
	}
	refresh := &moduleRefresh{done: make(chan struct{})}
	c.refreshing = refresh
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), moduleRefreshTimeout)
		defer cancel()
		refresh.set, refresh.err = c.read(ctx, load)
		c.mu.Lock()
		c.refreshing = nil
		c.mu.Unlock()
		close(refresh.done)
	}()
	return refresh
}

// orderWrite numbers a local change. Call it while holding the module graph lock.
func (c *moduleCache) orderWrite() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes++
	return c.writes
}

// wrote publishes the state a committed local change left, as of the moment it
// was read under the lock. Reads already running may have missed the change.
func (c *moduleCache) wrote(number uint64, set builtinmodules.Set, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if number <= c.written {
		return
	}
	c.written, c.obsolete = number, c.reads
	c.snapshot.Store(&moduleSnapshot{set: set, read: at})
}
