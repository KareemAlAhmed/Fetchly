package download

import (
	"sync"

	"mediadetect/detect"
)

// oneFile shows a download of several parts (a video and its separate audio)
// to the host as the single file the user asked for: one Start, byte counts
// and sizes added up, one Finish. The parts may run at the same time (each
// through its own slot) or one after another (Start moves to the next slot,
// as yt-dlp reports them).
type oneFile struct {
	host  Progress
	role  string
	parts []detect.Variant

	mu      sync.Mutex
	started bool
	seq     int // the slot of the part reported one after another now; -1 = none yet
	slots   []slotState
	lastEst bool
}

type slotState struct {
	done, total int64
	estimated   bool
}

func newOneFile(host Progress, role string, parts []detect.Variant) *oneFile {
	return &oneFile{host: host, role: role, parts: parts, seq: -1, slots: make([]slotState, len(parts))}
}

// slot is part i's own Progress (and TotalEstimator), for parts run side by side.
func (c *oneFile) slot(i int) *partProgress { return &partProgress{c: c, i: i} }

// reset forgets the parts' progress (the download starts over another way)
// without telling the host a new file began.
func (c *oneFile) reset() {
	c.mu.Lock()
	c.seq = -1
	for i := range c.slots {
		c.slots[i] = slotState{}
	}
	c.mu.Unlock()
}

// finish tells the host the file is done (or stopped); called once, at the end.
func (c *oneFile) finish() {
	c.mu.Lock()
	started := c.started
	c.mu.Unlock()
	if started {
		c.host.Finish()
	}
}

// Progress, for parts reported one after another.
func (c *oneFile) Start(string) {
	c.mu.Lock()
	if c.seq < len(c.slots)-1 {
		c.seq++
	}
	i := c.seq
	c.mu.Unlock()
	c.startSlot(i)
}

func (c *oneFile) Update(done, total int64) {
	c.mu.Lock()
	i := max(c.seq, 0)
	c.mu.Unlock()
	c.updateSlot(i, done, total)
}

func (c *oneFile) Finish() {} // the host's Finish comes from finish(), once

func (c *oneFile) TotalEstimated(b bool) {
	c.mu.Lock()
	i := max(c.seq, 0)
	c.mu.Unlock()
	c.estimateSlot(i, b)
}

func (c *oneFile) startSlot(i int) {
	c.mu.Lock()
	c.slots[i] = slotState{}
	if !c.started {
		c.started = true
		c.host.Start(c.role) // under the lock: no part's Update can come before it
	}
	c.mu.Unlock()
	c.report()
}

func (c *oneFile) updateSlot(i int, done, total int64) {
	c.mu.Lock()
	c.slots[i].done, c.slots[i].total = max(done, 0), total
	c.mu.Unlock()
	c.report()
}

func (c *oneFile) estimateSlot(i int, b bool) {
	c.mu.Lock()
	c.slots[i].estimated = b
	c.mu.Unlock()
	c.report()
}

// report sends the host the sum of the parts. A part whose size is not known
// yet counts its size from the scan, or else what it has so far (the total is
// then an estimate). With nothing known at all the total is 0 (unknown).
// It runs under c.mu, so the host sees the sums in order and never a count
// that goes back (which would look like a restart).
func (c *oneFile) report() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.started {
		return
	}
	var done, total int64
	est, anyKnown := false, false
	for i, s := range c.slots {
		done += s.done
		switch {
		case s.total > 0:
			total += s.total
			anyKnown = true
			est = est || s.estimated
		case c.parts[i].Size > 0:
			total += max(c.parts[i].Size, s.done)
			anyKnown = true
		default:
			total += s.done
			est = true
		}
	}
	if !anyKnown {
		total, est = 0, false
	}
	// The host learns whether the total is an estimate before seeing it.
	if te, ok := c.host.(TotalEstimator); ok && est != c.lastEst {
		te.TotalEstimated(est)
	}
	c.lastEst = est
	c.host.Update(done, total)
}

// partProgress is one part's Progress when the parts run at the same time.
type partProgress struct {
	c *oneFile
	i int
}

func (p *partProgress) Start(string)             { p.c.startSlot(p.i) }
func (p *partProgress) Update(done, total int64) { p.c.updateSlot(p.i, done, total) }
func (p *partProgress) Finish()                  {}
func (p *partProgress) TotalEstimated(b bool)    { p.c.estimateSlot(p.i, b) }
