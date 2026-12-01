package attention

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// fakePacks is a PackFiles whose answers the test sets; asked records the
// packs looked up.
type fakePacks struct {
	mu    sync.Mutex
	eps   map[string]map[[2]int]bool
	asked []string
}

func (f *fakePacks) Episodes(hash string) (map[[2]int]bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, hash)
	e, ok := f.eps[hash]
	return e, ok
}

func withPacks(p PackFiles) Settings {
	s := base()
	s.Packs = p
	return s
}

// A season pack covers an episode only once its file list shows a file of
// that season and episode.
func TestAPackCoversOnlyWhenItsFilesHoldTheEpisode(t *testing.T) {
	snap := snapOf(
		errored("E", lost),
		tor("P", "Harbour.Lights.S02.1080p.WEB-DL-GRP", nil),
	)
	for _, c := range []struct {
		name  string
		packs PackFiles
		want  string
	}{
		{"no file lists at all", nil, CoverNone},
		{"not read yet", &fakePacks{}, CoverNone},
		{"holds it", &fakePacks{eps: map[string]map[[2]int]bool{"P": {{2, 4}: true, {2, 5}: true}}}, CoverPack},
		{"holds only other episodes", &fakePacks{eps: map[string]map[[2]int]bool{"P": {{2, 1}: true, {2, 2}: true}}}, CoverNone},
		{"holds it in another season", &fakePacks{eps: map[string]map[[2]int]bool{"P": {{3, 5}: true}}}, CoverNone},
	} {
		got, ok := coverOf(t, Items(snap, nil, nil, withPacks(c.packs), nil, now), "E")
		if !ok || got.Kind != c.want {
			t.Errorf("%s: cover = %+v, want %s", c.name, got, c.want)
		}
	}
}

// Only a pack that could cover an error is looked up: same show, same season.
func TestOnlyCandidatePacksAreLookedUp(t *testing.T) {
	f := &fakePacks{}
	snap := snapOf(
		errored("E", lost),
		tor("P", "Harbour.Lights.S02.1080p.WEB-DL-GRP", nil),
		tor("Q", "Harbour.Lights.S03.1080p.WEB-DL-GRP", nil),
		tor("R", "Quiet.Lanterns.S02.1080p.WEB-DL-GRP", nil),
	)
	Items(snap, nil, nil, withPacks(f), nil, now)
	if len(f.asked) != 1 || f.asked[0] != "P" {
		t.Errorf("asked %v, want only P", f.asked)
	}
}

// Season 0 and episode 0 are verified the same way.
func TestSeasonZeroPacksAreVerifiedToo(t *testing.T) {
	snap := snapOf(
		errored("E", "Harbour.Lights.S00E00.1080p.WEB-DL-GRP.mkv"),
		tor("P", "Harbour.Lights.S00.1080p.WEB-DL-GRP", nil),
	)
	got, _ := coverOf(t, Items(snap, nil, nil, withPacks(&fakePacks{}), nil, now), "E")
	if got.Kind != CoverNone {
		t.Errorf("unverified S00 pack covers: %+v", got)
	}
	f := &fakePacks{eps: map[string]map[[2]int]bool{"P": {{0, 0}: true}}}
	got, _ = coverOf(t, Items(snap, nil, nil, withPacks(f), nil, now), "E")
	if got.Kind != CoverPack {
		t.Errorf("verified S00 pack: %+v", got)
	}
}

// The cache reads a pack's file list in the background, never while asked,
// and counts only video files that are not samples.
func TestPackCacheReadsFileListsInTheBackground(t *testing.T) {
	calls := make(chan string, 10)
	release := make(chan struct{})
	list := func(_ context.Context, hash string) ([]string, error) {
		calls <- hash
		<-release
		return []string{
			"Harbour.Lights.S02.1080p.WEB-DL-GRP/Harbour.Lights.S02E01.1080p.WEB-DL-GRP.mkv",
			"Harbour.Lights.S02.1080p.WEB-DL-GRP/Harbour.Lights.S02E02E03.1080p.WEB-DL-GRP.mkv",
			"Harbour.Lights.S02.1080p.WEB-DL-GRP/Subs/Harbour.Lights.S02E04.en.srt",
			"Harbour.Lights.S02.1080p.WEB-DL-GRP/Sample/Harbour.Lights.S02E05.sample.mkv",
			"Harbour.Lights.S02.1080p.WEB-DL-GRP/harbour.lights.s02e06.1080p-sample.mkv",
		}, nil
	}
	p := NewPackCache(list, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.Run(ctx)

	if _, ok := p.Episodes("P"); ok {
		t.Fatal("known before it was read")
	}
	select {
	case h := <-calls:
		if h != "P" {
			t.Fatalf("read %s", h)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("never read")
	}
	// Asked again while the read runs: no second read, and no wait.
	if _, ok := p.Episodes("P"); ok {
		t.Fatal("known mid-read")
	}
	close(release)
	var eps map[[2]int]bool
	deadline := time.Now().Add(2 * time.Second)
	for {
		var ok bool
		if eps, ok = p.Episodes("P"); ok || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	want := map[[2]int]bool{{2, 1}: true, {2, 2}: true, {2, 3}: true}
	if len(eps) != len(want) {
		t.Fatalf("episodes %v, want %v", eps, want)
	}
	for k := range want {
		if !eps[k] {
			t.Errorf("missing %v in %v", k, eps)
		}
	}
	select {
	case h := <-calls:
		t.Errorf("read %s twice", h)
	default:
	}
}

// A failed read is tried again only after a pause, and stays unknown.
func TestPackCacheBacksOffAfterAFailure(t *testing.T) {
	var mu sync.Mutex
	n := 0
	list := func(context.Context, string) ([]string, error) {
		mu.Lock()
		n++
		mu.Unlock()
		return nil, errors.New("rtorrent is busy")
	}
	clock := time.Unix(1_700_000_000, 0)
	var cmu sync.Mutex
	nowFn := func() time.Time { cmu.Lock(); defer cmu.Unlock(); return clock }
	p := NewPackCache(list, nowFn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.Run(ctx)
	reads := func() int { mu.Lock(); defer mu.Unlock(); return n }
	waitFor := func(want int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for reads() < want && time.Now().Before(deadline) {
			p.Episodes("P")
			time.Sleep(5 * time.Millisecond)
		}
		if reads() != want {
			t.Fatalf("%d reads, want %d", reads(), want)
		}
	}
	waitFor(1)
	for i := 0; i < 20; i++ {
		if _, ok := p.Episodes("P"); ok {
			t.Fatal("a failed read counts as known")
		}
		time.Sleep(time.Millisecond)
	}
	if reads() != 1 {
		t.Fatalf("retried at once: %d reads", reads())
	}
	cmu.Lock()
	clock = clock.Add(packRetry + time.Second)
	cmu.Unlock()
	waitFor(2)
}

// The cache holds at most maxPacks file lists.
func TestPackCacheIsBounded(t *testing.T) {
	p := NewPackCache(nil, time.Now)
	for i := 0; i < maxPacks+50; i++ {
		p.store(string(rune('a'+i%26))+time.Duration(i).String(), map[[2]int]bool{})
	}
	if n := p.size(); n > maxPacks {
		t.Errorf("%d lists held, cap %d", n, maxPacks)
	}
}

// Failed reads are remembered only while they back off, and never more than
// maxPacks of them.
func TestPackCacheForgetsOldFailures(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	p := NewPackCache(nil, func() time.Time { return clock })
	for i := 0; i < maxPacks+50; i++ {
		p.failRead(fmt.Sprintf("F%d", i))
	}
	if n := p.failures(); n > maxPacks {
		t.Errorf("%d failures held, cap %d", n, maxPacks)
	}
	clock = clock.Add(packRetry + time.Second)
	p.failRead("G")
	if n := p.failures(); n != 1 {
		t.Errorf("%d failures held after the old ones expired, want 1", n)
	}
}

// Only a pack's episode video files count: not the extras beside them.
func TestEpisodesInLeavesOutExtras(t *testing.T) {
	got := episodesIn([]string{
		"Harbour.Lights.S02E01.1080p.WEB-DL-GRP.mkv",
		"Harbour.Lights.S02E02.1080p.WEB-DL-GRP.srt",
		"Harbour.Lights.S02E03.Featurette.1080p.WEB-DL-GRP.mkv",
		"Harbour.Lights.S02E04.Behind.the.Scenes.1080p-GRP.mkv",
		"Harbour.Lights.S02E05.Trailer.1080p-GRP.mp4",
		"Harbour.Lights.S02E06.1080p-GRP.sample.mkv",
		"Sample/Harbour.Lights.S02E07.1080p-GRP.mkv",
		"Extras/Harbour.Lights.S02E08.1080p-GRP.mkv",
		"Featurettes/Harbour.Lights.S02E09.1080p-GRP.mkv",
		"Behind the Scenes/Harbour.Lights.S02E10.1080p-GRP.mkv",
		"Harbour.Lights.S02E11.1080p-GRP.mkv",
	})
	want := map[[2]int]bool{{2, 1}: true, {2, 11}: true}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("episodes = %v, want %v", got, want)
	}
	// A show whose name is an extras word keeps its episodes.
	got = episodesIn([]string{"Extras.S01E01.1080p.WEB-DL-GRP.mkv", "Trailer.Park.S01E02.720p-GRP.mkv"})
	if !got[[2]int{1, 1}] || !got[[2]int{1, 2}] {
		t.Errorf("a show named like an extra lost its episodes: %v", got)
	}
}

// A show named like an extra keeps its episodes, whatever folder the pack
// puts them in; the extras folders below it still don't count.
func TestEpisodesInJudgesFoldersBelowTheShowsOwn(t *testing.T) {
	for _, ps := range [][]string{
		{"Extras.S01.1080p.BluRay-GRP/Extras.S01E01.1080p.BluRay-GRP.mkv"},
		{"Trailer.Park.Boys.S01.1080p-GRP/Trailer.Park.Boys.S01E01.1080p-GRP.mkv"},
		{"Bonus.Family.S01/Bonus.Family.S01E01.mkv"},
		{"Samples.Of.Life.S01/Samples.Of.Life.S01E01.mkv"},
		{"Bonus Family Complete/Season 1/Bonus.Family.S01E01.mkv"},
	} {
		if got := episodesIn(ps); !got[[2]int{1, 1}] {
			t.Errorf("%s: episodes %v, want S01E01", ps[0], got)
		}
	}
	got := episodesIn([]string{"Harbour.Lights.S02/Harbour.Lights.S02E01.mkv",
		"Harbour.Lights.S02/Featurettes/Harbour.Lights.S02E02.mkv", "Harbour.Lights.S02/Harbour.Lights.S02E03.sample.mkv"})
	if want := map[[2]int]bool{{2, 1}: true}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("episodes = %v, want %v", got, want)
	}
}
