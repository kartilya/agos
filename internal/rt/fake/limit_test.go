package fake_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/xmlrpc"
)

func TestFakeEnforcesTheRequestSizeLimit(t *testing.T) {
	f := fake.New(t)
	network, address := f.Addr()
	c := rt.New(&scgi.Transport{Network: network, Address: address, Timeout: 2 * time.Second})
	ctx := context.Background()
	big := make([]byte, 600*1024)
	if f.XMLLimit() != fake.DefaultXMLLimit {
		t.Fatalf("default limit %d", f.XMLLimit())
	}
	err := c.LoadRaw(ctx, big, false, "")
	var fault *xmlrpc.Fault
	if !errors.As(err, &fault) || fault.Code != -509 {
		t.Fatalf("an oversize request gave %v, want fault -509 as rtorrent answers", err)
	}
	if len(f.Loads()) != 0 {
		t.Error("an oversize request was loaded")
	}
	if err := c.SetXMLRPCLimit(ctx, 2<<20); err != nil {
		t.Fatal(err)
	}
	if err := c.LoadRaw(ctx, big, false, ""); err != nil {
		t.Fatal(err)
	}
	f.ResetXMLLimit()
	if f.XMLLimit() != fake.DefaultXMLLimit {
		t.Errorf("after reset: %d", f.XMLLimit())
	}
	if err := c.LoadRaw(ctx, big, false, ""); err == nil {
		t.Error("loaded over the reset limit")
	}
}

func TestFakeCapsTheSizeLimitLikeRtorrent016(t *testing.T) {
	f := fake.New(t, fake.WithXMLLimitCap(64<<20))
	network, address := f.Addr()
	c := rt.New(&scgi.Transport{Network: network, Address: address, Timeout: 2 * time.Second})
	ctx := context.Background()
	if err := c.SetXMLRPCLimit(ctx, 64<<20); err != nil {
		t.Fatal(err)
	}
	if err := c.SetXMLRPCLimit(ctx, 65<<20); err == nil {
		t.Error("a limit over the cap was accepted")
	}
	if got, _ := c.XMLRPCLimit(ctx); got != 64<<20 {
		t.Errorf("the refused limit changed it to %d", got)
	}
}
