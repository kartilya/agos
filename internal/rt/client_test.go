package rt

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
)

func newClient(t *testing.T, opts ...fake.Option) (*Client, *fake.Server) {
	t.Helper()
	srv := fake.New(t, opts...)
	network, addr := srv.Addr()
	return New(&scgi.Transport{Network: network, Address: addr, Timeout: 5 * time.Second}), srv
}

func TestListMapsEveryField(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{
		Hash: "ABC123", Name: "Show.S01", Directory: "/data/Media/TV/Show.S01",
		BasePath: "/data/Media/TV/Show.S01/Show.S01E01.mkv",
		Message:  "Tracker: [Failure reason \"Unregistered\"]",
		Custom:   map[string]string{"1": "TV", "addtime": "1700000000\n", "agos": "1"},
		Size:     5000, Done: 2500, UpTotal: 900, UpRate: 11, DownRate: 22,
		Ratio: 1880, Finished: 1700001000, Peers: 7, Seeds: 4,
		Multi: true, Open: true, // a closed download reports no base path
	})
	srv.Add(fake.T{Hash: "DEF456", Name: "Film.mkv", Directory: "/data/Media/Movies", Complete: true})

	got, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d torrents", len(got))
	}
	want := client.Torrent{
		Hash: "ABC123", Name: "Show.S01", Label: "TV",
		Dir: "/data/Media/TV/Show.S01", BasePath: "/data/Media/TV/Show.S01/Show.S01E01.mkv",
		Message: "Tracker: [Failure reason \"Unregistered\"]",
		Size:    5000, Done: 2500, UpTotal: 900, UpRate: 11, DownRate: 22,
		Ratio: 1.88, Added: 1700000000, Finished: 1700001000, Peers: 7, Seeds: 4,
		Multi: true, AppAdded: true, Status: client.StatusError,
	}
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("got  %+v\nwant %+v", got[0], want)
	}
	if got[1].AppAdded || got[1].Added != 0 || got[1].Status != client.StatusStopped || !got[1].Complete {
		t.Errorf("second torrent: %+v", got[1])
	}
}

// Each flag is set alone, so a swapped boolean column cannot pass.
func TestListMapsEachFlagColumn(t *testing.T) {
	c, srv := newClient(t)
	srv.Add(fake.T{Hash: "M", Multi: true})
	srv.Add(fake.T{Hash: "C", Complete: true})
	srv.Add(fake.T{Hash: "A", Active: true})
	srv.Add(fake.T{Hash: "H", Hashing: true})
	got, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range got {
		flags := client.Torrent{Multi: tt.Multi, Complete: tt.Complete, Active: tt.Active, Hashing: tt.Hashing}
		var want client.Torrent
		switch tt.Hash {
		case "M":
			want.Multi = true
		case "C":
			want.Complete = true
		case "A":
			want.Active = true
		case "H":
			want.Hashing = true
		}
		if flags != want {
			t.Errorf("%s: flags = %+v, want %+v", tt.Hash, flags, want)
		}
	}
}

func TestListUsesMulticall2AfterOneProbe(t *testing.T) {
	c, srv := newClient(t)
	for i := 0; i < 2; i++ {
		if _, err := c.List(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"system.listMethods", "d.multicall2", "d.multicall2"}
	if got := srv.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestListFallsBackWhenMulticall2Missing(t *testing.T) {
	c, srv := newClient(t, fake.WithoutMulticall2())
	srv.Add(fake.T{Hash: "H", Name: "n", Active: true, Complete: true})
	for i := 0; i < 2; i++ {
		got, err := c.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Status != client.StatusSeeding {
			t.Fatalf("got %+v", got)
		}
	}
	want := []string{"system.listMethods", "d.multicall.filtered", "d.multicall.filtered"}
	if got := srv.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
}

func TestListTimesOutWhenRtorrentHangs(t *testing.T) {
	srv := fake.New(t)
	network, addr := srv.Addr()
	c := New(&scgi.Transport{Network: network, Address: addr, Timeout: time.Second})
	srv.Stall(30 * time.Second)
	start := time.Now()
	_, err := c.List(context.Background())
	if !errors.Is(err, scgi.ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

func TestListFaultIsAnError(t *testing.T) {
	c, srv := newClient(t)
	srv.Remove("nothing") // no-op, must not panic
	c.listMethod = "d.nonsense"
	c.resolved = true
	if _, err := c.List(context.Background()); err == nil {
		t.Fatal("expected a fault")
	}
}
