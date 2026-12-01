package faults

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/rt/fake"
)

// A move of a torrent's files is several calls to rtorrent: stop, close, move
// the files, point the torrent at them, start. These scenarios cut each of
// those steps short (rtorrent restarts keeping its session, restarts having
// lost it, or Agos itself is killed) and check, from outside, what is left:
// the data is in exactly one place, and the torrent is either pointing at it
// and running, or Agos says so in "Waiting for you".

type cut struct {
	name  string
	after bool // the call is run first, and the reply lost
	match func(string, []any) bool
}

func hasArg(sub string) func(string, []any) bool {
	return func(m string, args []any) bool {
		if !strings.HasPrefix(m, "execute.") {
			return false
		}
		for _, a := range args {
			if s, ok := a.(string); ok && s == sub {
				return true
			}
		}
		return false
	}
}

func and(a, b func(string, []any) bool) func(string, []any) bool {
	return func(m string, args []any) bool { return a(m, args) && b(m, args) }
}

var sameDeviceCuts = []cut{
	{"before-stop", false, fake.Method("d.stop")},
	{"after-stop", true, fake.Method("d.stop")},
	{"after-close", true, fake.Method("d.close")},
	{"before-move-files", false, hasArg("mv")},
	{"after-move-files", true, hasArg("mv")},
	{"before-directory-set", false, fake.Method("d.directory.set")},
	{"after-directory-set", true, fake.Method("d.directory.set")},
	{"before-start", false, fake.Method("d.start")},
}

var crossDeviceCuts = []cut{
	{"after-stop", true, fake.Method("d.stop")},
	{"before-copy", false, fake.Method("execute.throw.bg")},
	{"after-copy-started", true, fake.Method("execute.throw.bg")},
	{"after-move-into-place", true, hasArg("mv")},
	{"after-directory-set", true, fake.Method("d.directory.set")},
	{"before-start", false, fake.Method("d.start")},
}

type how struct {
	name string
	do   func(r *rig)
}

func hows() []how {
	return []how{
		{"rtorrent-restarts-keeping-state", func(r *rig) { r.rt.Restart(true) }},
		{"rtorrent-restarts-losing-state", func(r *rig) { r.rt.Restart(false) }},
		{"agos-killed-and-restarted", func(r *rig) {
			r.killAgos()
			go func() {
				time.Sleep(500 * time.Millisecond)
				r.startAgos()
			}()
		}},
	}
}

func TestAMoveCutShortEndsWithTheDataInOnePlace(t *testing.T) {
	for _, dest := range []struct {
		name, dir string
		cuts      []cut
	}{{"same-device", library, sameDeviceCuts}, {"cross-device", library2, crossDeviceCuts}} {
		for _, c := range dest.cuts {
			for _, h := range hows() {
				dest, c, h := dest, c, h
				t.Run(fmt.Sprintf("%s/%s/%s", dest.name, c.name, h.name), func(t *testing.T) {
					t.Parallel()
					runCutMove(t, dest.dir, c, h)
				})
			}
		}
	}
}

func runCutMove(t *testing.T, dest string, c cut, h how) {
	r := newRig(t)
	hash, name := hashN(7), "Some.Show.S01.mkv"
	r.seed(hash, name, true)
	src := downloads + "/" + name
	final := dest + "/" + name

	r.rt.OnCall(c.after, c.match, func() { h.do(r) })
	r.act("moveTo", []string{hash}, map[string]any{"dir": dest})

	// What a move may end as, and nothing else:
	//  1. the data in exactly one place, nothing else left in either folder,
	//     the torrent pointing at it and running; or
	//  2. a "Waiting for you" notice whose words name every place that holds
	//     the data, and every other leftover in either folder.
	entries := func(dir, want string, present bool) (extra []string) {
		for _, e := range r.rt.FS.List(dir) {
			if !(present && e == want) {
				extra = append(extra, dir+"/"+e)
			}
		}
		return extra
	}
	settled := func() (ok bool, why string) {
		inSrc, inFinal := r.rt.FS.Exists(src), r.rt.FS.Exists(final)
		if !inSrc && !inFinal {
			return false, "the data is nowhere"
		}
		extras := append(entries(dest, name, inFinal), entries(downloads, name, inSrc)...)
		tor, found := r.rt.Torrent(hash)
		var notice string
		for _, a := range r.obs.snapshot().attention {
			if a.Kind == "move_failed" && a.Hash == hash {
				notice = a.Reason
			}
		}
		if inSrc != inFinal && len(extras) == 0 {
			want := src
			if inFinal {
				want = final
			}
			if found && tor.BasePath == want && tor.Active {
				return true, "data in one place, torrent pointing at it and running"
			}
		}
		if notice == "" {
			return false, fmt.Sprintf("no notice; torrent found=%v base=%q active=%v; data src=%v final=%v; extras=%v", found, tor.BasePath, tor.Active, inSrc, inFinal, extras)
		}
		if !found && !strings.Contains(notice, "no longer in rtorrent") {
			return false, fmt.Sprintf("the torrent is gone from rtorrent but the notice does not say so: %q", notice)
		}
		var must []string
		if inSrc {
			must = append(must, src)
		}
		if inFinal {
			must = append(must, final)
		}
		must = append(must, extras...)
		for _, m := range must {
			if !strings.Contains(notice, m) {
				return false, fmt.Sprintf("the notice %q does not name %s", notice, m)
			}
		}
		return true, "Waiting for you: " + notice
	}

	deadline := time.Now().Add(45 * time.Second)
	var ok bool
	var why string
	for time.Now().Before(deadline) {
		if ok, why = settled(); ok {
			// Stay settled for a moment: a retry still to come must not undo it.
			time.Sleep(1500 * time.Millisecond)
			if ok, why = settled(); ok {
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	r.rt.FS.WaitCopies()
	if !ok {
		t.Fatalf("not settled after 45s: %s\n%s", why, r.obs.dump())
	}
	t.Logf("%s", why)
}
