package rt

import (
	"errors"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/xmlrpc"
)

// A request rtorrent refuses with fault -509 is the same, but a fault about
// something else is passed on.
func TestSizeRefusalKeepsOtherFaults(t *testing.T) {
	over := &xmlrpc.Fault{Code: -509, Message: "Content size exceeds maximum XML-RPC limit"}
	if got := sizeRefusal(over); got == nil || got.Error() != TooLarge {
		t.Errorf("-509 gave %v", got)
	}
	other := &xmlrpc.Fault{Code: -500, Message: "Could not find info-hash."}
	if got := sizeRefusal(other); got != other {
		t.Errorf("another fault gave %v", got)
	}
	if sizeRefusal(nil) != nil {
		t.Error("nil gave an error")
	}
}

func TestTooLargeIsTextForThePerson(t *testing.T) {
	var u client.UserText
	err := sizeRefusal(&xmlrpc.Fault{Code: -509, Message: "x"})
	if !errors.As(err, &u) || u.UserText() != TooLarge {
		t.Errorf("err = %v", err)
	}
}

func TestAddFileRaisesTheLimitForABigFile(t *testing.T) {
	c, srv := newClient(t)
	data := make([]byte, 600<<10)
	data[0] = 'd'
	if err := c.AddFile(bg, data, "H", client.AddOptions{Start: true}); err != nil {
		t.Fatal(err)
	}
	if got := srv.XMLLimit(); got < RequestSize(int64(len(data))) {
		t.Errorf("limit = %d", got)
	}
	if n := len(srv.Loads()); n != 1 {
		t.Errorf("%d loads", n)
	}
}

func TestAddFileForAFileRtorrentWillNotTakeIsTooLarge(t *testing.T) {
	c, _ := newClient(t, fake.WithXMLLimitCap(1<<20))
	err := c.AddFile(bg, make([]byte, 2<<20), "H", client.AddOptions{})
	var u client.UserText
	if !errors.As(err, &u) || u.UserText() != TooLarge || err.Error() != TooLarge {
		t.Errorf("err = %v", err)
	}
}

func TestAddFileThenConfirm(t *testing.T) {
	c, srv := newClient(t)
	c.now = func() time.Time { return time.Unix(1_700_000_000, 0) }
	hash := "ABCDEF0123456789ABCDEF0123456789ABCDEF01"
	if present, err := c.Present(bg, hash); err != nil || present {
		t.Fatalf("Present before = %v, %v", present, err)
	}
	if err := c.AddFile(bg, []byte("d4:infod4:name1:xee"), hash, client.AddOptions{Start: true, Label: "Shows"}); err != nil {
		t.Fatal(err)
	}
	srv.Add(fake.T{Hash: hash, Name: "x"}) // rtorrent registered it
	there, err := c.ConfirmAdded(bg, hash, "Shows")
	if err != nil || !there {
		t.Fatalf("ConfirmAdded = %v, %v", there, err)
	}
	got, _ := srv.Torrent(hash)
	if got.Custom["agos"] != "1" || got.Custom["1"] != "Shows" || got.Custom["addtime"] != "1700000000" {
		t.Errorf("custom = %v", got.Custom)
	}
	if present, _ := c.Present(bg, hash); !present {
		t.Error("not present after the add")
	}
}
