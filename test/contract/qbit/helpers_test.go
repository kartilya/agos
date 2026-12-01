//go:build contract

package contractqbit

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
)

// deploy writes a payload's files into the downloads folder, where qBittorrent
// looks for a torrent's data.
func (b *box) deploy(t testing.TB, p payload) {
	t.Helper()
	for _, f := range p.files {
		path := filepath.Join(b.dir, p.name)
		if p.multi {
			path = filepath.Join(path, filepath.FromSlash(f.rel))
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, f.data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func (b *box) dataExists(p payload) bool {
	_, err := os.Stat(filepath.Join(b.dir, p.name))
	return err == nil
}

// cleanup removes a torrent and its data when the test ends.
func (b *box) cleanup(t testing.TB, hash string, p payload) {
	t.Cleanup(func() {
		b.c.Remove(context.Background(), hash, true)
		os.RemoveAll(filepath.Join(b.dir, p.name))
	})
}

type added struct {
	hash string
	p    payload
}

// addFile builds the torrent for p and adds it. withData puts the data in the
// downloads folder first. It waits until ConfirmAdded sees the torrent under
// the hash computed from the file, which is what Agos does after an add.
func (b *box) addFile(t testing.TB, p payload, withData bool, o client.AddOptions) added {
	t.Helper()
	file, hash := p.torrent(deadTracker, "", false)
	return b.addBuilt(t, p, file, hash, withData, o)
}

func (b *box) addBuilt(t testing.TB, p payload, file []byte, hash string, withData bool, o client.AddOptions) added {
	t.Helper()
	if withData {
		b.deploy(t, p)
	}
	b.cleanup(t, hash, p)
	ctx := t.Context()
	if err := b.c.AddFile(ctx, file, hash, o); err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	b.confirm(t, hash, o.Label)
	return added{hash, p}
}

// confirm waits for ConfirmAdded to say yes for the hash.
func (b *box) confirm(t testing.TB, hash, label string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		ok, err := b.c.ConfirmAdded(t.Context(), hash, label)
		if err != nil {
			t.Fatalf("ConfirmAdded: %v", err)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("ConfirmAdded did not see %s in 30 s: the hash Agos computed is not the hash qBittorrent lists", hash)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// find returns the torrent with the hash from List.
func (b *box) find(t testing.TB, hash string) (client.Torrent, bool) {
	t.Helper()
	list, err := b.c.List(t.Context())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, x := range list {
		if x.Hash == hash {
			return x, true
		}
	}
	return client.Torrent{}, false
}

// waitFor polls List until the torrent satisfies ok.
func (b *box) waitFor(t testing.TB, hash, what string, ok func(client.Torrent) bool) client.Torrent {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var last client.Torrent
	for {
		if x, found := b.find(t, hash); found {
			last = x
			if ok(x) {
				return x
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("torrent %s never became %s; last seen: status=%s complete=%v active=%v done=%d/%d", hash, what, last.Status, last.Complete, last.Active, last.Done, last.Size)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
