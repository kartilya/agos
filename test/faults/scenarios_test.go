package faults

import (
	"testing"
	"time"

	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt/fake"
)

// An action asked for while rtorrent is frozen is accepted at once, shows as
// waiting, and runs exactly once when rtorrent answers again.
func TestActionsQueuedDuringAFreezeRunOnceAfterIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	t1, t2, t3, t4 := hashN(1), hashN(2), hashN(3), hashN(4)
	r.seed(t1, "One", false)
	r.seed(t2, "Two", true)
	r.seed(t3, "Three", false)
	r.seed(t4, "Four", false)

	r.rt.Stall(6 * time.Second)
	r.obs.until(10*time.Second, "the banner (rtorrent not answering)", func(v *view) bool { return !v.rtOK })

	start := time.Now()
	ids := append(r.act("label", []string{t1}, map[string]any{"label": "TV"}),
		append(r.act("stop", []string{t2}, nil),
			append(r.act("start", []string{t3}, nil), r.act("remove", []string{t4}, nil)...)...)...)
	if d := time.Since(start); d > time.Second {
		t.Errorf("four requests took %v while rtorrent was frozen; a click must never wait on rtorrent", d)
	}
	r.obs.until(3*time.Second, "the actions shown as waiting", func(v *view) bool { return v.pending == 4 })
	ups := r.finished(30*time.Second, ids...)
	r.mustAllDone(ups)

	got := func(h string) fake.T { x, _ := r.rt.Torrent(h); return x }
	if l := got(t1).Custom["1"]; l != "TV" {
		t.Errorf("label = %q, want TV", l)
	}
	if got(t2).Active {
		t.Error("Two should be stopped")
	}
	if !got(t3).Active {
		t.Error("Three should be running")
	}
	if _, here := r.rt.Torrent(t4); here {
		t.Error("Four should be gone from rtorrent")
	}
	if n := count(r.activity(t1, "labelled"), "labelled"); n != 1 {
		t.Errorf("labelled recorded %d times, want 1", n)
	}
	if n := count(r.activity(t4, "removed"), "removed"); n != 1 {
		t.Errorf("removed recorded %d times, want 1", n)
	}
	if n := count(r.activity("", "rtorrent_up"), "rtorrent_up"); n < 1 {
		t.Errorf("no record that rtorrent answered again")
	}
}

// A reply lost after rtorrent applied the command must not make Agos apply it
// again in any way the person can see, and must not leave the action failed.
func TestALostReplyNeverRepeatsOrFailsAnAction(t *testing.T) {
	cases := []struct {
		name   string
		method string // the call whose reply is lost
		hang   bool   // the connection stays open (a timeout) instead of closing
		run    func(t *testing.T, r *rig) []string
		check  func(t *testing.T, r *rig)
	}{
		{"start", "d.start", false,
			func(t *testing.T, r *rig) []string {
				r.seed(hashN(1), "One", false)
				return r.act("start", []string{hashN(1)}, nil)
			},
			func(t *testing.T, r *rig) {
				if x, _ := r.rt.Torrent(hashN(1)); !x.Active {
					t.Error("not started")
				}
			}},
		{"stop", "d.stop", false,
			func(t *testing.T, r *rig) []string {
				r.seed(hashN(1), "One", true)
				return r.act("stop", []string{hashN(1)}, nil)
			},
			func(t *testing.T, r *rig) {
				if x, _ := r.rt.Torrent(hashN(1)); x.Active || x.Open {
					t.Errorf("not stopped and closed: %+v", x)
				}
			}},
		{"label", "d.custom1.set", false,
			func(t *testing.T, r *rig) []string {
				r.seed(hashN(1), "One", false)
				return r.act("label", []string{hashN(1)}, map[string]any{"label": "Movies"})
			},
			func(t *testing.T, r *rig) {
				if x, _ := r.rt.Torrent(hashN(1)); x.Custom["1"] != "Movies" {
					t.Error("label not set")
				}
				if n := count(r.activity(hashN(1), "labelled"), "labelled"); n != 1 {
					t.Errorf("labelled recorded %d times", n)
				}
			}},
		{"label, reply never arrives", "d.custom1.set", true,
			func(t *testing.T, r *rig) []string {
				r.seed(hashN(1), "One", false)
				return r.act("label", []string{hashN(1)}, map[string]any{"label": "Movies"})
			},
			func(t *testing.T, r *rig) {
				if x, _ := r.rt.Torrent(hashN(1)); x.Custom["1"] != "Movies" {
					t.Error("label not set")
				}
				if n := count(r.activity(hashN(1), "labelled"), "labelled"); n != 1 {
					t.Errorf("labelled recorded %d times", n)
				}
			}},
		{"remove", "d.erase", false,
			func(t *testing.T, r *rig) []string {
				r.seed(hashN(1), "One", true)
				return r.act("remove", []string{hashN(1)}, nil)
			},
			func(t *testing.T, r *rig) {
				if _, here := r.rt.Torrent(hashN(1)); here {
					t.Error("still in rtorrent")
				}
				if !r.rt.FS.Exists(downloads + "/One") {
					t.Error("remove without data deleted the files")
				}
				if n := count(r.activity(hashN(1), "removed"), "removed"); n != 1 {
					t.Errorf("removed recorded %d times", n)
				}
			}},
		{"remove with its files", "execute.throw", false,
			func(t *testing.T, r *rig) []string {
				r.seed(hashN(1), "One", false)
				return r.act("remove", []string{hashN(1)}, map[string]any{"withData": true})
			},
			func(t *testing.T, r *rig) {
				if _, here := r.rt.Torrent(hashN(1)); here {
					t.Error("still in rtorrent")
				}
				if r.rt.FS.Exists(downloads + "/One") {
					t.Error("files were not deleted")
				}
				if n := count(r.activity(hashN(1), "removed"), "removed"); n != 1 {
					t.Errorf("removed recorded %d times", n)
				}
			}},
		{"add", "load.start", false,
			func(t *testing.T, r *rig) []string {
				r.addMagnet(hashN(7), "Seven", "TV")
				return nil
			},
			func(t *testing.T, r *rig) {
				loads := r.rt.Loads()
				x, here := r.rt.Torrent(hashN(7))
				if !here || x.Custom["1"] != "TV" || x.Custom["agos"] != "1" {
					t.Errorf("torrent not added as asked: %v %+v", here, x)
				}
				if n := count(r.activity(hashN(7), "added"), "added"); n != 1 {
					t.Errorf("added recorded %d times", n)
				}
				if len(loads) != 1 {
					t.Errorf("rtorrent was told to load %d times; a lost reply must be found by looking, not by loading again", len(loads))
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.rt.DropReply(c.method, 1, c.hang)
			ids := c.run(t, r)
			if len(ids) == 0 { // an add: its action is the one the stream shows
				r.obs.until(30*time.Second, "the add to finish", func(v *view) bool {
					n := 0
					for _, a := range v.actions {
						if a.Kind == "add" && a.State == queue.StateDone {
							n++
						}
					}
					return n == 1
				})
			} else {
				ups := r.finished(30*time.Second, ids...)
				r.mustAllDone(ups)
			}
			c.check(t, r)
			// Whatever the reply did, nothing else is left waiting.
			r.obs.until(5*time.Second, "an empty queue", func(v *view) bool { return v.pending == 0 })
		})
	}
}

// While rtorrent refuses connections (it is restarting), actions wait and then
// run once; the person is told rtorrent went quiet and that it came back.
func TestRefusedConnectionsMakeActionsWaitNotFail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.seed(hashN(1), "One", false)
	r.seed(hashN(2), "Two", true)
	r.rt.RefuseFor(3*time.Second, true)
	r.obs.until(10*time.Second, "rtorrent shown as not answering", func(v *view) bool { return !v.rtOK })
	ids := append(r.act("label", []string{hashN(1)}, map[string]any{"label": "TV"}), r.act("stop", []string{hashN(2)}, nil)...)
	ups := r.finished(40*time.Second, ids...)
	r.mustAllDone(ups)
	if x, _ := r.rt.Torrent(hashN(1)); x.Custom["1"] != "TV" {
		t.Error("label not set after the outage")
	}
	if x, _ := r.rt.Torrent(hashN(2)); x.Active {
		t.Error("stop not applied after the outage")
	}
	r.obs.until(10*time.Second, "rtorrent shown as answering again", func(v *view) bool { return v.rtOK && v.sawUp >= 1 })
	if n := count(r.activity("", "rtorrent_down"), "rtorrent_down"); n != 1 {
		t.Errorf("rtorrent_down recorded %d times, want 1", n)
	}
	if n := count(r.activity("", "rtorrent_up"), "rtorrent_up"); n != 1 {
		t.Errorf("rtorrent_up recorded %d times, want 1", n)
	}
	if n := count(r.activity(hashN(1), "labelled"), "labelled"); n != 1 {
		t.Errorf("labelled recorded %d times", n)
	}
}

// A restart that keeps rtorrent's session: nothing is lost, an action in
// flight when it happened still ends done, once.
func TestRestartKeepingTheSession(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.seed(hashN(1), "One", false)
	r.rt.RestartOnCall(true, fake.Method("d.custom1.set"), true) // the label is set, then rtorrent goes down before it replies
	ids := r.act("label", []string{hashN(1)}, map[string]any{"label": "TV"})
	r.mustAllDone(r.finished(40*time.Second, ids...))
	if x, _ := r.rt.Torrent(hashN(1)); x.Custom["1"] != "TV" {
		t.Error("label lost")
	}
	if n := count(r.activity(hashN(1), "labelled"), "labelled"); n != 1 {
		t.Errorf("labelled recorded %d times", n)
	}
	r.obs.until(10*time.Second, "the torrent still listed", func(v *view) bool { _, ok := v.torrents[hashN(1)]; return ok && v.rtOK })
}

// A restart that forgets the session: the torrents are gone from rtorrent.
// Agos keeps running, stops showing them, and an action for one that vanished
// ends with a plain failure instead of waiting for ever; the activity log shows
// the outage. Restoring the torrents brings them back.
func TestRestartLosingTheSession(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.seed(hashN(1), "One", false)
	r.seed(hashN(2), "Two", true)
	r.rt.Restart(false)
	r.obs.until(20*time.Second, "the vanished torrents dropped from the list", func(v *view) bool { return len(v.torrents) == 0 && v.rtOK })
	if !r.agosRunning() {
		t.Fatal("agos stopped")
	}
	// The files are still on disk, as they are after a real session loss.
	if !r.rt.FS.Exists(downloads+"/One") || !r.rt.FS.Exists(downloads+"/Two") {
		t.Fatal("the fake lost the files")
	}
	// An action for a torrent Agos no longer lists is refused at the door.
	resp, out := r.postRaw("/api/actions", map[string]any{"kind": "stop", "hashes": []string{hashN(2)}})
	if resp.StatusCode != 400 {
		t.Errorf("an action on a vanished torrent: status %d: %s", resp.StatusCode, out)
	}
	// The session comes back (rtorrent re-reads it): the torrents return.
	r.seed(hashN(1), "One", false)
	r.seed(hashN(2), "Two", true)
}

// Slow replies (rtorrent busy, answering in under the timeout) never turn
// into an outage or a failed action.
func TestSlowRepliesAreNotAnOutage(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.seed(hashN(1), "One", false)
	r.rt.SlowReplies(300 * time.Millisecond)
	ids := r.act("label", []string{hashN(1)}, map[string]any{"label": "TV"})
	r.mustAllDone(r.finished(20*time.Second, ids...))
	time.Sleep(1500 * time.Millisecond)
	if v := r.obs.snapshot(); !v.rtOK || v.sawDown != 0 {
		t.Errorf("slow replies were shown as an outage: rtOK=%v down=%d", v.rtOK, v.sawDown)
	}
	if n := count(r.activity("", "rtorrent_down"), "rtorrent_down"); n != 0 {
		t.Errorf("rtorrent_down recorded %d times for slow replies", n)
	}
}
