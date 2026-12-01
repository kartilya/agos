package rt

import (
	"reflect"
	"testing"

	"getagos.app/agos/internal/rt/fake"
)

// One call names every torrent's tracker by host: the first one switched on,
// the first of all when none is, and nothing for a torrent with no tracker or
// one rtorrent does not have. No address, port or passkey comes through.
func TestTrackerHosts(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "A", TrackerList: []fake.Tracker{
		{URL: "https://Off.example:443/abc123/announce", Enabled: false},
		{URL: "https://on.example/secretkey/announce", Enabled: true},
	}})
	srv.Add(fake.T{Hash: "B", TrackerList: []fake.Tracker{{URL: "udp://alloff.example:6969", Enabled: false}}})
	srv.Add(fake.T{Hash: "C"})
	srv.Add(fake.T{Hash: "D", TrackerList: []fake.Tracker{{URL: "dht://", Enabled: true}, {URL: "http://real.example/announce?passkey=x", Enabled: true}}})

	got, err := c.TrackerHosts(bg, []string{"A", "GONE", "B", "C", "D"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "on.example", "B": "alloff.example", "D": "real.example"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hosts = %v, want %v", got, want)
	}

	if got, err := c.TrackerHosts(bg, nil); err != nil || len(got) != 0 {
		t.Fatalf("no hashes: %v, %v", got, err)
	}
}
