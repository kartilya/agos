package attention

import (
	"context"
	"sync"
	"time"
)

// Prober is what the checker asks rtorrent; *rt.Client satisfies it.
type Prober interface {
	Device(ctx context.Context, p string) (string, error)
	DiskUsage(ctx context.Context, p string) (total, free int64, err error)
}

// Checker reads the free space of the disks Agos cares about in the
// background, so nothing that serves a request ever waits on rtorrent. Every
// call it makes has its own timeout. Readers get the last result.
type Checker struct {
	p       Prober
	paths   func(ctx context.Context) []string
	minFree func() float64
	now     func() time.Time
	timeout time.Duration

	mu    sync.Mutex
	disks []Disk
}

// NewChecker returns a checker. paths names the folders to look at (the
// download folder, the mover's base and each override); minFree is the
// current limit, which dates LowSince. Each call to rtorrent gets timeout.
func NewChecker(p Prober, paths func(ctx context.Context) []string, minFree func() float64, now func() time.Time, timeout time.Duration) *Checker {
	return &Checker{p: p, paths: paths, minFree: minFree, now: now, timeout: timeout}
}

// Disks returns the last readings, one per disk. A folder that has not been
// read yet is listed with CheckedAt 0.
func (c *Checker) Disks() []Disk {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Disk{}, c.disks...)
}

// Run checks at once and then every interval, until ctx ends.
func (c *Checker) Run(ctx context.Context, every time.Duration) {
	c.Check(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.Check(ctx)
		}
	}
}

// Check reads every disk once. A folder whose read fails keeps its last
// reading, which then ages into "unknown".
func (c *Checker) Check(ctx context.Context) {
	c.mu.Lock()
	prev := map[string]Disk{}
	for _, d := range c.disks {
		prev[d.Path] = d
	}
	c.mu.Unlock()

	pctx, cancel := context.WithTimeout(ctx, c.timeout)
	paths := c.paths(pctx)
	cancel()

	seen := map[string]bool{}
	devices := map[string]int{} // device -> index in out
	var out []Disk
	min := c.minFree()
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if ctx.Err() != nil {
			return
		}
		d, dev, ok := c.read(ctx, p)
		if !ok {
			old := prev[p]
			old.Path = p
			old.Paths = []string{p}
			out = append(out, old)
			continue
		}
		if i, ok := devices[dev]; ok {
			// Another folder on the same disk is already listed; it keeps the
			// reading and remembers this folder too.
			out[i].Paths = append(out[i].Paths, p)
			continue
		}
		devices[dev] = len(out)
		d.Paths = []string{p}
		d.CheckedAt = c.now().Unix()
		if min > 0 && float64(d.Free)*100 < min*float64(d.Total) {
			d.LowSince = prev[p].LowSince
			if d.LowSince == 0 {
				d.LowSince = d.CheckedAt
			}
		}
		out = append(out, d)
	}
	c.mu.Lock()
	c.disks = out
	c.mu.Unlock()
}

func (c *Checker) read(ctx context.Context, p string) (d Disk, device string, ok bool) {
	cctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	dev, err := c.p.Device(cctx, p)
	if err != nil {
		return Disk{}, "", false
	}
	total, free, err := c.p.DiskUsage(cctx, p)
	if err != nil {
		return Disk{}, "", false
	}
	return Disk{Path: p, Total: total, Free: free}, dev, true
}
