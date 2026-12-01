package adder

import (
	"testing"

	"getagos.app/agos/internal/qbit"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/scgi"
)

func TestTooLargeAndDropNotesNameTheClient(t *testing.T) {
	q, err := qbit.New(qbit.Config{BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	r := rt.New(&scgi.Transport{Network: "tcp", Address: "127.0.0.1:1"})

	if got := TooLargeText(q); got != "Too large for qBittorrent" {
		t.Errorf("qBittorrent: %q", got)
	}
	if got := TooLargeText(r); got != "Too large for rtorrent" {
		t.Errorf("rtorrent: %q", got)
	}
	if got := ReasonFor(q, TooLarge); got != "Too large for qBittorrent" {
		t.Errorf("a size reason for qBittorrent: %q", got)
	}
	if got := ReasonFor(q, NotTorrent); got != NotTorrent {
		t.Errorf("another reason must stay: %q", got)
	}
	if got := ReasonFor(r, TooLarge); got != TooLarge {
		t.Errorf("rtorrent keeps its text: %q", got)
	}

	if got := notKept(r, true); got != "rtorrent didn't keep this torrent. It has no tracker, and this version of rtorrent drops such torrents." {
		t.Errorf("rtorrent: %q", got)
	}
	if got := notKept(r, false); got != "rtorrent didn't keep this torrent." {
		t.Errorf("rtorrent with a tracker: %q", got)
	}
	// Dropping a torrent with no tracker is rtorrent's behaviour, not qBittorrent's.
	if got := notKept(q, true); got != "qBittorrent didn't keep this torrent." {
		t.Errorf("qBittorrent: %q", got)
	}
}
