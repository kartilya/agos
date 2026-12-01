package attention

import (
	"context"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/release"
)

// PackFiles says which episodes a season pack's files hold. Episodes never
// waits on rtorrent: it returns what is known, and when nothing is yet it
// asks for the file list to be read in the background. A pack whose list is
// not known yet covers nothing.
type PackFiles interface {
	Episodes(hash string) (eps map[[2]int]bool, known bool)
}

const (
	// maxPacks bounds how many file lists the cache holds.
	maxPacks = 2000
	// packRetry is how long a failed read waits before it is tried again.
	packRetry = time.Minute
	// packReadTimeout bounds one file-list read.
	packReadTimeout = 10 * time.Second
)

// videoExt are the file extensions that hold an episode; a subtitle or an
// .nfo named for one does not.
var videoExt = map[string]bool{".mkv": true, ".mp4": true, ".avi": true, ".m4v": true, ".ts": true,
	".m2ts": true, ".wmv": true, ".mov": true, ".webm": true, ".mpg": true, ".mpeg": true}

// PackCache is a PackFiles that reads file lists with list, one at a time,
// on Run's goroutine. A list never changes for a hash, so a read is kept
// until the cache is full.
type PackCache struct {
	list func(ctx context.Context, hash string) ([]string, error)
	now  func() time.Time
	ask  chan string

	mu      sync.Mutex
	known   map[string]map[[2]int]bool
	pending map[string]bool
	failed  map[string]time.Time
}

// NewPackCache returns a cache that reads a torrent's file paths with list.
func NewPackCache(list func(ctx context.Context, hash string) ([]string, error), now func() time.Time) *PackCache {
	if now == nil {
		now = time.Now
	}
	return &PackCache{list: list, now: now, ask: make(chan string, 256),
		known: map[string]map[[2]int]bool{}, pending: map[string]bool{}, failed: map[string]time.Time{}}
}

// Episodes implements PackFiles.
func (p *PackCache) Episodes(hash string) (map[[2]int]bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if eps, ok := p.known[hash]; ok {
		return eps, true
	}
	if p.pending[hash] {
		return nil, false
	}
	if at, ok := p.failed[hash]; ok && p.now().Sub(at) < packRetry {
		return nil, false
	}
	select {
	case p.ask <- hash:
		p.pending[hash] = true
	default: // busy: asked again at the next look
	}
	return nil, false
}

// Run reads the file lists asked for until ctx ends.
func (p *PackCache) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case hash := <-p.ask:
			rctx, cancel := context.WithTimeout(ctx, packReadTimeout)
			paths, err := p.list(rctx, hash)
			cancel()
			if err != nil {
				p.failRead(hash)
				continue
			}
			p.store(hash, episodesIn(paths))
		}
	}
}

func (p *PackCache) store(hash string, eps map[[2]int]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.pending, hash)
	delete(p.failed, hash)
	if len(p.known) >= maxPacks {
		for h := range p.known { // drop one; a dropped list is read again if needed
			delete(p.known, h)
			break
		}
	}
	p.known[hash] = eps
}

// failRead records a failed read. Failures past their pause are forgotten (a
// forgotten one is simply read again when asked), and at most maxPacks are kept.
func (p *PackCache) failRead(hash string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.pending, hash)
	now := p.now()
	for h, at := range p.failed {
		if now.Sub(at) >= packRetry {
			delete(p.failed, h)
		}
	}
	if len(p.failed) >= maxPacks {
		for h := range p.failed {
			delete(p.failed, h)
			break
		}
	}
	p.failed[hash] = now
}

func (p *PackCache) failures() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.failed)
}

func (p *PackCache) size() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.known)
}

// extraWord names a file or folder that is not an episode: a featurette,
// sample, trailer, the extras or behind-the-scenes footage.
var extraWord = regexp.MustCompile(`(?i)(?:^|[/._\s-])(?:featurettes?|samples?|trailers?|extras?|bonus|behind[._\s-]the[._\s-]scenes)(?:[/._\s-]|$)`)

// reEpisodeMark finds an episode marker in a file name; only the words after
// it can say the file is an extra, since the words before are the show's name.
var reEpisodeMark = regexp.MustCompile(`(?i)s\d{1,4}[._\s-]?e\d{1,4}`)

// isExtra says whether a pack's file is an extra rather than an episode: a
// folder named for extras, or extras words after the file's episode marker.
// The show's own folders are never judged, since the show may be named like
// an extra ("Extras", "Trailer Park Boys"): a folder with a season or episode
// marker is a release's, and one that starts with the show's name is the
// show's.
func isExtra(fp string) bool {
	dir, base := path.Split(fp)
	show := release.Parse(base).Key
	for _, folder := range strings.Split(strings.Trim(dir, "/"), "/") {
		if folder == "" || reSeasonMark.MatchString(folder) {
			continue
		}
		if words := release.NormalizeTitle(folder); show != "" && (words == show || strings.HasPrefix(words, show+" ")) {
			continue
		}
		if extraWord.MatchString(folder) {
			return true
		}
	}
	if loc := reEpisodeMark.FindStringIndex(base); loc != nil {
		return extraWord.MatchString(base[loc[1]:])
	}
	return extraWord.MatchString(base)
}

// reSeasonMark is a season or episode marker in a folder's name.
var reSeasonMark = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s\d{1,4}(?:[._\s-]?e\d{1,4})?(?:[^a-z0-9]|$)|season[._\s]?\d`)

// episodesIn reads the (season, episode) pairs a pack's video files hold,
// leaving out samples, featurettes and other extras.
func episodesIn(paths []string) map[[2]int]bool {
	eps := map[[2]int]bool{}
	for _, fp := range paths {
		if !videoExt[path.Ext(strings.ToLower(fp))] || isExtra(fp) {
			continue
		}
		r := release.Parse(path.Base(fp))
		if r.Key == "" || r.Pack || r.AirDate != "" || r.Season < 0 || r.Episode < 0 {
			continue
		}
		last := r.EpisodeEnd
		if last < r.Episode {
			last = r.Episode
		}
		for e := r.Episode; e <= last; e++ {
			eps[[2]int{r.Season, e}] = true
		}
	}
	return eps
}

// RTPaths lists a torrent's file paths through the client, for NewPackCache.
func RTPaths(c client.Client) func(ctx context.Context, hash string) ([]string, error) {
	return func(ctx context.Context, hash string) ([]string, error) {
		fs, err := c.Files(ctx, hash)
		if err != nil {
			return nil, err
		}
		out := make([]string, len(fs))
		for i, f := range fs {
			out[i] = f.Path
		}
		return out, nil
	}
}
