package adder

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/state"
	"getagos.app/agos/internal/xmlrpc"
)

func makeTorrent(name string, padding int) ([]byte, string) {
	info := fmt.Sprintf("d6:lengthi5e4:name%d:%s12:piece lengthi16384e6:pieces%d:%se",
		len(name), name, padding, strings.Repeat("p", padding))
	sum := sha1.Sum([]byte(info))
	return []byte("d8:announce14:http://t.x/a/b4:info" + info + "e"), strings.ToUpper(hex.EncodeToString(sum[:]))
}

type rig struct {
	fake *fake.Server
	db   *db.DB
	a    *Adder
}

func newRig(t *testing.T) *rig {
	t.Helper()
	f := fake.New(t)
	f.SetDefaultDir("/data/dl")
	network, address := f.Addr()
	client := rt.New(&scgi.Transport{Network: network, Address: address, Timeout: 300 * time.Millisecond})
	client.ProtectDefault("/data/dl")
	d, err := db.Open(filepath.Join(t.TempDir(), "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := state.New(client, d, time.Now)
	q := queue.New(queue.RealClock{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; d.Close() })
	return &rig{fake: f, db: d, a: New(Config{RT: client, Queue: q, DB: d, Store: store})}
}

func TestFetchReadsTheFileAndItsHash(t *testing.T) {
	data, hash := makeTorrent("Show.S01E01", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "Agos" {
			t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
		}
		w.Write(data)
	}))
	defer srv.Close()
	r := newRig(t)
	got, name, h, err := r.a.Fetch(context.Background(), srv.URL+"/dl/SECRETKEY/x.torrent")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) || name != "Show.S01E01" || h != hash {
		t.Errorf("got %d bytes, name %q, hash %q", len(got), name, h)
	}
}

func TestFetchErrorsNeverHoldTheLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "html") {
			w.Write([]byte("<html>login</html>"))
			return
		}
		http.Error(w, "boom", 500)
	}))
	defer srv.Close()
	r := newRig(t)
	for _, link := range []string{
		srv.URL + "/dl/SECRETKEY/x.torrent",
		srv.URL + "/dl/SECRETKEY/x.html",
		"ftp://example.invalid/SECRETKEY",
		"http://127.0.0.1:1/SECRETKEY",
	} {
		_, _, _, err := r.a.Fetch(context.Background(), link)
		if err == nil {
			t.Fatalf("%s: no error", link)
		}
		if strings.Contains(err.Error(), "SECRETKEY") || strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("error holds the link: %q", err)
		}
	}
}

func TestAddLoadsOnceWithLabelMarkAndActivity(t *testing.T) {
	r := newRig(t)
	data, hash := makeTorrent("Severance.S02E01", 40)
	res := r.a.Add(context.Background(), data, "Severance.S02E01", hash, true, "shows", "Followed show: Severance")
	if res.Outcome != Added || res.Hash != hash {
		t.Fatalf("%+v", res)
	}
	loads := r.fake.Loads()
	if len(loads) != 1 || !loads[0].Start {
		t.Fatalf("loads = %+v", loads)
	}
	got, ok := r.fake.Torrent(hash)
	if !ok || got.Custom["agos"] != "1" {
		t.Fatalf("torrent = %+v ok=%v", got, ok)
	}
	if got.Custom["1"] != "shows" {
		t.Errorf("label = %q", got.Custom["1"])
	}
	acts, _ := r.db.ListActivity(0, 10, []string{"added"})
	if len(acts) != 1 || acts[0].Detail != "Followed show: Severance" || acts[0].Hash != hash || acts[0].Name != "Severance.S02E01" {
		t.Fatalf("activity = %+v", acts)
	}
	if was, _ := r.db.WasAdded(hash); !was {
		t.Error("not marked added")
	}
}

func TestAddOfATorrentRtorrentHoldsLoadsNothing(t *testing.T) {
	r := newRig(t)
	data, hash := makeTorrent("Held", 40)
	r.fake.Add(fake.T{Hash: hash, Name: "Held", Active: true})
	res := r.a.Add(context.Background(), data, "Held", hash, true, "", "x")
	if res.Outcome != AlreadyHere {
		t.Fatalf("%+v", res)
	}
	if n := len(r.fake.Loads()); n != 0 {
		t.Errorf("%d loads", n)
	}
	if acts, _ := r.db.ListActivity(0, 10, nil); len(acts) != 0 {
		t.Errorf("activity written: %+v", acts)
	}
}

func TestTwoAddsOfOneHashLoadOnce(t *testing.T) {
	r := newRig(t)
	data, hash := makeTorrent("Twice", 40)
	first := r.a.Add(context.Background(), data, "Twice", hash, true, "", "x")
	second := r.a.Add(context.Background(), data, "Twice", hash, true, "", "x")
	if first.Outcome != Added || second.Outcome != AlreadyHere {
		t.Fatalf("%+v then %+v", first, second)
	}
	if n := len(r.fake.Loads()); n != 1 {
		t.Errorf("%d loads", n)
	}
}

func TestAFailedAddReportsTheReasonAndCanBeRetried(t *testing.T) {
	r := newRig(t)
	r.fake.Fail("load.raw_start", "no")
	data, hash := makeTorrent("Fails", 40)
	res := r.a.Add(context.Background(), data, "Fails", hash, true, "", "x")
	if res.Outcome != Failed || res.Reason == "" {
		t.Fatalf("%+v", res)
	}
	r.fake.Unfail("load.raw_start")
	if res = r.a.Add(context.Background(), data, "Fails", hash, true, "", "x"); res.Outcome != Added {
		t.Fatalf("retry: %+v", res)
	}
}

func TestAddMagnetLoadsOnce(t *testing.T) {
	r := newRig(t)
	hash := strings.ToUpper(strings.Repeat("ab", 20))
	magnet := "magnet:?xt=urn:btih:" + hash + "&dn=Mag&tr=http%3A%2F%2Ft.x%2Fa"
	res := r.a.AddMagnet(context.Background(), magnet, "Mag", hash, true, "", "x")
	if res.Outcome != Added {
		t.Fatalf("%+v", res)
	}
	if loads := r.fake.Loads(); len(loads) != 1 || loads[0].Raw {
		t.Errorf("loads = %+v", loads)
	}
}

func TestRequestSize(t *testing.T) {
	if got := RequestSize(3); got < 4 {
		t.Errorf("RequestSize(3) = %d", got)
	}
	n := int64(450 * 1024)
	if got := RequestSize(n); got < n*4/3 {
		t.Errorf("RequestSize(%d) = %d, less than the base64 body", n, got)
	}
	// A file is too large when its limit would pass 128 MB.
	if tooLargeToLoad(90 << 20) {
		t.Error("90 MB refused")
	}
	if !tooLargeToLoad(100 << 20) {
		t.Error("100 MB accepted: its encoded request is over 128 MB")
	}
	if neededLimit(10<<20) != RequestSize(10<<20)+limitMargin {
		t.Error("neededLimit is not the request plus the margin")
	}
}

func TestARememberedAddExpiresAfterTenMinutes(t *testing.T) {
	var r recentAdds
	t0 := time.Unix(1_700_000_000, 0)
	if !r.claim("abc", t0) {
		t.Fatal("first claim refused")
	}
	if r.claim("ABC", t0.Add(9*time.Minute)) {
		t.Error("claimed again after 9 minutes")
	}
	if !r.claim("abc", t0.Add(10*time.Minute)) {
		t.Error("still remembered after 10 minutes")
	}
	r.forget("abc")
	if !r.claim("abc", t0.Add(10*time.Minute)) {
		t.Error("remembered after forget")
	}
}

// A request rtorrent refuses with fault -509 is the same, but a fault about
// something else is passed on.
func TestRefusalKeepsOtherFaults(t *testing.T) {
	over := &xmlrpc.Fault{Code: -509, Message: "Content size exceeds maximum XML-RPC limit"}
	if got := refusal(over); got == nil || got.Error() != TooLarge {
		t.Errorf("-509 gave %v", got)
	}
	other := &xmlrpc.Fault{Code: -500, Message: "Could not find info-hash."}
	if got := refusal(other); got != other {
		t.Errorf("another fault gave %v", got)
	}
	if refusal(nil) != nil {
		t.Error("nil gave an error")
	}
}
