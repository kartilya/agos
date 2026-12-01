//go:build contract

package contractqbit

import (
	"bytes"
	"crypto/sha1"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/qbit"
)

func TestFilesAndPriorities(t *testing.T) {
	b := theBox
	p := b.newPayload(true, 600<<10)
	a := b.addFile(t, p, true, client.AddOptions{Start: false})
	files, err := b.c.Files(t.Context(), a.hash)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("%d files", len(files))
	}
	for i, want := range p.files {
		// qBittorrent names a multi-file torrent's files under its folder.
		if files[i].Path != p.name+"/"+want.rel || files[i].Size != int64(len(want.data)) {
			t.Fatalf("file %d = %+v", i, files[i])
		}
		if files[i].Priority != client.PriorityNormal {
			t.Fatalf("file %d priority %d", i, files[i].Priority)
		}
	}
	if err := b.c.SetFilePriorities(t.Context(), a.hash, []int{1}, client.PrioritySkip); err != nil {
		t.Fatal(err)
	}
	files, _ = b.c.Files(t.Context(), a.hash)
	if files[0].Priority != client.PriorityNormal || files[1].Priority != client.PrioritySkip {
		t.Fatalf("after skipping file 1: %d, %d", files[0].Priority, files[1].Priority)
	}
	if err := b.c.SetFilePriorities(t.Context(), a.hash, []int{0}, client.PriorityHigh); err != nil {
		t.Fatal(err)
	}
	files, _ = b.c.Files(t.Context(), a.hash)
	if files[0].Priority != client.PriorityHigh {
		t.Fatalf("high priority read back as %d", files[0].Priority)
	}
	if err := b.c.SetAllFilePriorities(t.Context(), a.hash, client.PriorityNormal); err != nil {
		t.Fatal(err)
	}
	files, _ = b.c.Files(t.Context(), a.hash)
	if files[0].Priority != client.PriorityNormal || files[1].Priority != client.PriorityNormal {
		t.Fatalf("after normal for all: %d, %d", files[0].Priority, files[1].Priority)
	}
}

func TestFilesProgressOfPresentData(t *testing.T) {
	b := theBox
	p := b.newPayload(false, 500<<10)
	a := b.addFile(t, p, true, client.AddOptions{Start: true})
	b.waitFor(t, a.hash, "complete", func(x client.Torrent) bool { return x.Complete })
	files, err := b.c.Files(t.Context(), a.hash)
	if err != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, err)
	}
	if files[0].Done != files[0].Size || files[0].Path != p.name {
		t.Fatalf("file = %+v", files[0])
	}
}

func TestTrackersHaveNoDHTRows(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	// What qBittorrent itself lists, to see that there is something to filter.
	status, body, err := b.raw(http.MethodGet, "torrents/trackers", url.Values{"hash": {strings.ToLower(a.hash)}})
	if err != nil || status != 200 {
		t.Fatalf("raw trackers: %d %v", status, err)
	}
	t.Logf("qBittorrent's tracker rows: %s", body)
	if !strings.Contains(body, "** [DHT] **") {
		t.Fatalf("no DHT pseudo-row in qBittorrent's reply, so nothing was filtered: %s", body)
	}
	if !strings.Contains(body, "tracker.invalid") {
		t.Fatalf("the torrent's tracker is not in %s", body)
	}
	tr, err := b.c.Trackers(t.Context(), a.hash)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr) != 1 || tr[0].URL != deadTracker {
		t.Fatalf("Trackers = %+v", tr)
	}
	if tr[0].LastAnnounce != 0 {
		t.Fatalf("LastAnnounce = %d; qBittorrent does not report it", tr[0].LastAnnounce)
	}
	if !tr[0].Enabled {
		t.Fatal("the torrent's own tracker is shown as disabled")
	}
	// A second tracker, added by hand.
	if err := b.c.AddTracker(t.Context(), a.hash, "http://second.invalid/announce"); err != nil {
		t.Fatal(err)
	}
	tr, _ = b.c.Trackers(t.Context(), a.hash)
	if len(tr) != 2 || tr[1].URL != "http://second.invalid/announce" {
		t.Fatalf("after AddTracker: %+v", tr)
	}
	for _, x := range tr {
		if strings.HasPrefix(x.URL, "**") {
			t.Fatalf("a pseudo-tracker row got through: %q", x.URL)
		}
	}
}

func TestInfoReadsCommentAndPrivate(t *testing.T) {
	b := theBox
	for _, private := range []bool{false, true} {
		t.Run(fmt.Sprintf("private=%v", private), func(t *testing.T) {
			p := b.newPayload(false, 300<<10)
			file, hash := p.torrent(deadTracker, "made for the contract test", private)
			b.addBuilt(t, p, file, hash, true, client.AddOptions{Start: false})
			in, err := b.c.Info(t.Context(), hash)
			if err != nil {
				t.Fatal(err)
			}
			if in.Comment != "made for the contract test" {
				t.Fatalf("Comment %q", in.Comment)
			}
			_, minor, _ := b.c.APIVersion()
			t.Logf("Web API 2.%d: Private=%v for a torrent with private=%v", minor, in.Private, private)
			if in.Private != private {
				t.Fatalf("Private = %v, want %v", in.Private, private)
			}
		})
	}
}

func TestPeersOfIdleTorrent(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	peers, err := b.c.Peers(t.Context(), a.hash)
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) != 0 {
		t.Fatalf("%d peers for a torrent no one else has", len(peers))
	}
}

func TestTorrentFileHashMatches(t *testing.T) {
	b := theBox
	for _, multi := range []bool{false, true} {
		p := b.newPayload(multi, 400<<10)
		a := b.addFile(t, p, true, client.AddOptions{Start: true})
		data, err := b.c.TorrentFile(t.Context(), a.hash)
		if err != nil {
			t.Fatalf("multi=%v: %v", multi, err)
		}
		got, err := infoHash(data)
		if err != nil || got != a.hash {
			t.Fatalf("multi=%v: info-hash of the exported file is %s (%v), want %s", multi, got, err, a.hash)
		}
	}
}

// infoHash is the SHA-1 of the bencoded info dictionary as it sits in the
// file, so no re-encoding can change it.
func infoHash(file []byte) (string, error) {
	i := bytes.Index(file, []byte("4:info"))
	if i < 0 {
		return "", errors.New("no info dictionary")
	}
	start := i + len("4:info")
	end, err := skipBencode(file, start)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%X", sha1.Sum(file[start:end])), nil
}

func skipBencode(b []byte, i int) (int, error) {
	if i >= len(b) {
		return 0, errors.New("short")
	}
	switch c := b[i]; {
	case c == 'i':
		j := bytes.IndexByte(b[i:], 'e')
		if j < 0 {
			return 0, errors.New("bad int")
		}
		return i + j + 1, nil
	case c == 'l' || c == 'd':
		i++
		for i < len(b) && b[i] != 'e' {
			var err error
			if i, err = skipBencode(b, i); err != nil {
				return 0, err
			}
		}
		return i + 1, nil
	case c >= '0' && c <= '9':
		n := 0
		for i < len(b) && b[i] != ':' {
			n = n*10 + int(b[i]-'0')
			i++
		}
		return i + 1 + n, nil
	}
	return 0, errors.New("bad bencode")
}

// TestWrongPasswordIsRefusedOnce puts a counting proxy in front of qBittorrent
// and makes exactly one sign-in attempt: qBittorrent bans an address after five
// failures, and the other tests need this one.
func TestWrongPasswordIsRefusedOnce(t *testing.T) {
	b := theBox
	target, _ := url.Parse("http://" + b.addr)
	var logins, calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/api/v2/auth/login" {
			logins.Add(1)
		}
		httputil.NewSingleHostReverseProxy(target).ServeHTTP(w, r)
	}))
	defer proxy.Close()
	c, err := qbit.New(qbit.Config{BaseURL: proxy.URL, User: testUser, Password: "not-the-password"})
	if err != nil {
		t.Fatal(err)
	}
	err = c.Connect(t.Context())
	if !errors.Is(err, client.ErrSignInRefused) {
		t.Fatalf("Connect with a wrong password: %v", err)
	}
	if strings.Contains(err.Error(), "not-the-password") {
		t.Fatal("the error holds the password")
	}
	// Once refused, nothing more is sent: not a login, not any other call.
	for range 3 {
		if _, err := c.List(t.Context()); !errors.Is(err, client.ErrSignInRefused) {
			t.Fatalf("List after a refusal: %v", err)
		}
		if err := c.Connect(t.Context()); !errors.Is(err, client.ErrSignInRefused) {
			t.Fatalf("Connect after a refusal: %v", err)
		}
	}
	if n := logins.Load(); n != 1 {
		t.Fatalf("%d sign-in attempts, want 1", n)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d requests reached qBittorrent, want 1", n)
	}
	// The address is not banned: the suite's own client still works.
	if _, err := b.c.List(t.Context()); err != nil {
		t.Fatalf("List after one failed login: %v", err)
	}
}

// ipOf is the container's address on Docker's default network.
func (b *box) ipOf(t testing.TB) string {
	t.Helper()
	out, err := dockerOut("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", b.name)
	if err != nil || strings.TrimSpace(out) == "" {
		t.Fatalf("no address for %s: %v", b.name, err)
	}
	return strings.TrimSpace(out)
}

// TestPeersFlagsOfARealConnection runs a second qBittorrent that seeds a
// torrent, points the first at it, and reads the peer on both sides: the one
// that connected out is not Incoming, the one that was connected to is.
func TestPeersFlagsOfARealConnection(t *testing.T) {
	b := theBox
	seeder, err := startBox(b.image, "seed")
	if err != nil {
		t.Fatal(err)
	}
	defer seeder.stop()
	// The seeder is slow, so the connection lasts long enough to be seen.
	if err := seeder.c.SetSpeedLimits(t.Context(), 0, 50); err != nil {
		t.Fatal(err)
	}
	p := b.newPayload(false, 2<<20)
	file, hash := p.torrent(deadTracker, "", false)
	seeder.addBuilt(t, p, file, hash, true, client.AddOptions{Start: true})
	seeder.waitFor(t, hash, "seeding", func(x client.Torrent) bool { return x.Status == client.StatusSeeding })
	b.addBuilt(t, p, file, hash, false, client.AddOptions{Start: true})

	status, body, err := b.raw(http.MethodPost, "torrents/addPeers", url.Values{"hashes": {strings.ToLower(hash)}, "peers": {seeder.ipOf(t) + ":6881"}})
	if err != nil || status != 200 {
		t.Fatalf("addPeers: %d %s %v", status, body, err)
	}
	var out, in []client.Peer
	deadline := time.Now().Add(60 * time.Second)
	// The flags fill in as the handshake finishes: wait for encryption.
	for len(out) == 0 || len(in) == 0 || !out[0].Encrypted || !in[0].Encrypted {
		out, _ = b.c.Peers(t.Context(), hash)
		in, _ = seeder.c.Peers(t.Context(), hash)
		if time.Now().After(deadline) {
			t.Fatalf("no encrypted peer seen in 60 s: %d on the downloader, %d on the seeder", len(out), len(in))
		}
		time.Sleep(300 * time.Millisecond)
	}
	for name, ps := range map[string][]client.Peer{"downloader": out, "seeder": in} {
		_, raw, _ := map[string]*box{"downloader": b, "seeder": seeder}[name].raw(http.MethodGet, "sync/torrentPeers", url.Values{"hash": {strings.ToLower(hash)}, "rid": {"0"}})
		t.Logf("%s sees %+v; qBittorrent's own rows: %s", name, ps, raw)
	}
	if out[0].Incoming {
		t.Error("the downloader connected out, but its peer is Incoming")
	}
	if !in[0].Incoming {
		t.Error("the seeder was connected to, but its peer is not Incoming")
	}
	// Let the transfer go: an unlimited seeder finishes it at once.
	if err := seeder.c.SetSpeedLimits(t.Context(), 0, 0); err != nil {
		t.Fatal(err)
	}
	b.waitFor(t, hash, "complete", func(x client.Torrent) bool { return x.Complete })
}

// TestRawCodes pins the HTTP codes the client relies on, and the spelling of
// the fields it reads.
func TestRawCodes(t *testing.T) {
	b := theBox
	a := b.addFile(t, b.newPayload(false, 300<<10), true, client.AddOptions{Start: true})
	low := strings.ToLower(a.hash)
	cat := fmt.Sprintf("codes-%d", b.unique())
	check := func(what, method, path string, form url.Values, want int) string {
		t.Helper()
		status, body, err := b.raw(method, path, form)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		t.Logf("%s: %d %q", what, status, body)
		if status != want {
			t.Errorf("%s: status %d, want %d", what, status, want)
		}
		return body
	}
	check("createCategory new", http.MethodPost, "torrents/createCategory", url.Values{"category": {cat}, "savePath": {""}}, 200)
	check("createCategory existing", http.MethodPost, "torrents/createCategory", url.Values{"category": {cat}, "savePath": {""}}, 409)
	check("createCategory bad name", http.MethodPost, "torrents/createCategory", url.Values{"category": {"a//b"}, "savePath": {""}}, 409)
	check("setCategory missing category", http.MethodPost, "torrents/setCategory", url.Values{"hashes": {low}, "category": {"never-made"}}, 409)
	check("torrentPeers unknown hash", http.MethodGet, "sync/torrentPeers", url.Values{"hash": {strings.Repeat("d", 40)}, "rid": {"0"}}, 404)
	check("export unknown hash", http.MethodGet, "torrents/export", url.Values{"hash": {strings.Repeat("d", 40)}}, 404)
	check("export a torrent with files", http.MethodGet, "torrents/export", url.Values{"hash": {low}}, 200)
	check("info by POST", http.MethodPost, "torrents/info", url.Values{"hashes": {low + "|" + strings.Repeat("e", 40)}}, 200)

	_, list, _ := b.raw(http.MethodGet, "torrents/info", nil)
	for _, key := range []string{`"num_leechs"`, `"num_seeds"`, `"save_path"`, `"completion_on"`, `"added_on"`, `"category"`, `"progress"`} {
		if !strings.Contains(list, key) {
			t.Errorf("torrents/info has no %s: %s", key, list)
		}
	}
	if strings.Contains(list, `"num_leeches"`) {
		t.Error("torrents/info spells it num_leeches")
	}
	_, props, _ := b.raw(http.MethodGet, "torrents/properties", url.Values{"hash": {low}})
	for _, key := range []string{`"is_private"`, `"comment"`, `"creation_date"`, `"total_downloaded"`} {
		if !strings.Contains(props, key) {
			t.Errorf("torrents/properties has no %s: %s", key, props)
		}
	}
}
