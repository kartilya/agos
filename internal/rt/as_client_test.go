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

func TestTimeoutIsUnavailable(t *testing.T) {
	srv := fake.New(t)
	network, addr := srv.Addr()
	c := New(&scgi.Transport{Network: network, Address: addr, Timeout: time.Second})
	srv.Stall(30 * time.Second)
	_, err := c.List(context.Background())
	if !errors.Is(err, client.ErrUnavailable) || !errors.Is(err, scgi.ErrTimeout) {
		t.Fatalf("err = %v, want both ErrUnavailable and ErrTimeout", err)
	}
}

func TestNoSuchTorrentIsNotFound(t *testing.T) {
	c, _ := newClient(t)
	err := c.Start(context.Background(), "NOPE")
	if !errors.Is(err, client.ErrNotFound) || !IsNoSuchTorrent(err) {
		t.Fatalf("err = %v, want ErrNotFound and IsNoSuchTorrent", err)
	}
}

func TestCapabilitiesAreAllOn(t *testing.T) {
	c := New(&scgi.Transport{})
	v := reflect.ValueOf(c.Capabilities())
	for i := 0; i < v.NumField(); i++ {
		if !v.Field(i).Bool() {
			t.Errorf("%s is off", v.Type().Field(i).Name)
		}
	}
	if c.Kind() != client.KindRtorrent || c.Name() != "rtorrent" {
		t.Errorf("kind %q name %q", c.Kind(), c.Name())
	}
}
