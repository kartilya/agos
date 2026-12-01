package attention

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

type fakeProber struct {
	mu      sync.Mutex
	devices map[string]string // path -> device
	usage   map[string][2]int64
	failing map[string]bool
	calls   int
	block   chan struct{}
}

func (f *fakeProber) Device(ctx context.Context, p string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.block != nil {
		f.mu.Unlock()
		select {
		case <-f.block:
		case <-ctx.Done():
			f.mu.Lock()
			return "", ctx.Err()
		}
		f.mu.Lock()
	}
	if f.failing[p] {
		return "", errors.New("no answer")
	}
	d, ok := f.devices[p]
	if !ok {
		return "", errors.New("no such path")
	}
	return d, nil
}

func (f *fakeProber) DiskUsage(_ context.Context, p string) (int64, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.usage[p]
	return u[0], u[1], nil
}

func newChecker(f *fakeProber, paths []string, min float64, clock *time.Time) *Checker {
	return NewChecker(f, func(context.Context) []string { return paths }, func() float64 { return min },
		func() time.Time { return *clock }, 50*time.Millisecond)
}

func TestCheckerDedupesByDeviceAndKeepsPathOrder(t *testing.T) {
	clk := time.Unix(now, 0)
	f := &fakeProber{
		devices: map[string]string{"/data/dl": "7", "/media": "7", "/media/Movies": "9", "/media/TV": "9"},
		usage:   map[string][2]int64{"/data/dl": {1000, 500}, "/media": {1000, 500}, "/media/Movies": {2000, 100}, "/media/TV": {2000, 100}},
	}
	c := newChecker(f, []string{"/data/dl", "/media", "/media/Movies", "/media/TV", "/data/dl"}, 10, &clk)
	c.Check(context.Background())
	got := c.Disks()
	if len(got) != 2 || got[0].Path != "/data/dl" || got[1].Path != "/media/Movies" {
		t.Fatalf("disks = %+v", got)
	}
	if got[0].Total != 1000 || got[0].Free != 500 || got[0].CheckedAt != now {
		t.Errorf("first = %+v", got[0])
	}
}

func TestCheckerListsEveryFolderOnADisk(t *testing.T) {
	clk := time.Unix(now, 0)
	f := &fakeProber{
		devices: map[string]string{"/data/dl": "7", "/data/mv": "7", "/data/mv/TV": "7", "/other": "9"},
		usage:   map[string][2]int64{"/data/dl": {1000, 500}, "/data/mv": {1000, 500}, "/data/mv/TV": {1000, 500}, "/other": {10, 5}},
	}
	c := newChecker(f, []string{"/data/dl", "/data/mv", "/other", "/data/mv/TV"}, 10, &clk)
	c.Check(context.Background())
	got := c.Disks()
	if len(got) != 2 || got[0].Path != "/data/dl" || got[1].Path != "/other" {
		t.Fatalf("disks = %+v", got)
	}
	if want := []string{"/data/dl", "/data/mv", "/data/mv/TV"}; !reflect.DeepEqual(got[0].Paths, want) {
		t.Errorf("paths = %v, want %v", got[0].Paths, want)
	}
	if !reflect.DeepEqual(got[1].Paths, []string{"/other"}) {
		t.Errorf("paths = %v", got[1].Paths)
	}
}

func TestCheckerLowSinceHoldsWhileLowAndClearsWhenBetter(t *testing.T) {
	clk := time.Unix(now, 0)
	f := &fakeProber{devices: map[string]string{"/d": "1"}, usage: map[string][2]int64{"/d": {1000, 500}}}
	c := newChecker(f, []string{"/d"}, 10, &clk)
	c.Check(context.Background())
	if c.Disks()[0].LowSince != 0 {
		t.Fatal("not low yet")
	}
	f.usage["/d"] = [2]int64{1000, 50}
	clk = clk.Add(60 * time.Second)
	c.Check(context.Background())
	first := c.Disks()[0].LowSince
	if first != now+60 {
		t.Fatalf("LowSince = %d, want %d", first, now+60)
	}
	clk = clk.Add(60 * time.Second)
	f.usage["/d"] = [2]int64{1000, 40}
	c.Check(context.Background())
	if got := c.Disks()[0].LowSince; got != first {
		t.Errorf("LowSince moved to %d while still low", got)
	}
	f.usage["/d"] = [2]int64{1000, 400}
	c.Check(context.Background())
	if got := c.Disks()[0].LowSince; got != 0 {
		t.Errorf("LowSince = %d after recovery", got)
	}
}

func TestCheckerKeepsTheLastReadingWhenACallFailsAndNeverInventsOne(t *testing.T) {
	clk := time.Unix(now, 0)
	f := &fakeProber{devices: map[string]string{"/d": "1"}, usage: map[string][2]int64{"/d": {1000, 500}}}
	c := newChecker(f, []string{"/d", "/gone"}, 10, &clk)
	c.Check(context.Background())
	got := c.Disks()
	if len(got) != 2 || got[0].CheckedAt != now || got[1].Path != "/gone" || got[1].CheckedAt != 0 {
		t.Fatalf("disks = %+v", got)
	}
	f.failing = map[string]bool{"/d": true}
	clk = clk.Add(time.Minute)
	c.Check(context.Background())
	got = c.Disks()
	if got[0].CheckedAt != now || got[0].Free != 500 {
		t.Errorf("a failed call must keep the old reading: %+v", got[0])
	}
}

func TestCheckerCallsAreBoundedByTheirOwnTimeout(t *testing.T) {
	clk := time.Unix(now, 0)
	f := &fakeProber{devices: map[string]string{"/d": "1"}, block: make(chan struct{})}
	c := newChecker(f, []string{"/d"}, 10, &clk)
	done := make(chan struct{})
	go func() { c.Check(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Check waited on a hung rtorrent")
	}
	if got := c.Disks(); len(got) != 1 || got[0].CheckedAt != 0 {
		t.Errorf("disks = %+v", got)
	}
}

func TestCheckerRunChecksAtOnceAndStopsWithItsContext(t *testing.T) {
	clk := time.Unix(now, 0)
	f := &fakeProber{devices: map[string]string{"/d": "1"}, usage: map[string][2]int64{"/d": {10, 5}}}
	c := newChecker(f, []string{"/d"}, 10, &clk)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx, time.Hour); close(done) }()
	deadline := time.Now().Add(time.Second)
	for len(c.Disks()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(c.Disks()) != 1 {
		t.Fatal("Run did not check at once")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop")
	}
}
