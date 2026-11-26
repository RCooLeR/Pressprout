package diagnostics

import "time"

const maxBlockRenderGroups = 16

// BlockRender aggregates calls to one compiled block declaration.
type BlockRender struct {
	Module        string `json:"module"`
	Block         string `json:"block"`
	Version       int    `json:"version"`
	Calls         int    `json:"calls"`
	Failures      int    `json:"failures"`
	DurationUS    int64  `json:"duration_us"`
	MaxDurationUS int64  `json:"max_duration_us"`
}

type blockRenderGroup struct {
	BlockRender
	duration    time.Duration
	maxDuration time.Duration
}

// BlockRenderTiming tracks the interval from renderer invocation through its
// result or cancellation as observed by the bounded caller.
type BlockRenderTiming struct {
	capture  *Capture
	started  time.Time
	finished bool
	group    int
}

func (c *Capture) BlockRenderTiming() *BlockRenderTiming {
	return &BlockRenderTiming{capture: c, group: -1}
}

// Start reserves a group in invocation order. A canceled caller can finish
// before the hook starts, in which case the renderer has no work left to do.
func (t *BlockRenderTiming) Start(module, block string, version int) bool {
	c := t.capture
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.finished {
		return false
	}
	if c.finished {
		return true
	}
	c.trace.BlockRenderCalls++
	t.started = time.Now()
	for i := range c.blockGroups {
		group := &c.blockGroups[i]
		if group.Module == module && group.Block == block && group.Version == version {
			group.Calls++
			t.group = i
			return true
		}
	}
	if len(c.blockGroups) == maxBlockRenderGroups {
		c.trace.UngroupedBlockRenderCalls++
		return true
	}
	t.group = len(c.blockGroups)
	c.blockGroups = append(c.blockGroups, blockRenderGroup{BlockRender: BlockRender{
		Module: module, Block: block, Version: version, Calls: 1,
	}})
	return true
}

func (t *BlockRenderTiming) Finish(failed bool) {
	c := t.capture
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.finished {
		return
	}
	t.finished = true
	if c.finished || t.group < 0 {
		return
	}
	elapsed := time.Since(t.started)
	group := &c.blockGroups[t.group]
	group.duration += elapsed
	group.maxDuration = max(group.maxDuration, elapsed)
	if failed {
		group.Failures++
	}
}
