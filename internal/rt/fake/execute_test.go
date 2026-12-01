package fake_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"getagos.app/agos/internal/rt/fake"
	"getagos.app/agos/internal/scgi"
	"getagos.app/agos/internal/xmlrpc"
)

// The fake answers only the exact shapes the helpers send, so a helper that
// drifts into a shell string fails its own test.
func TestExecuteRefusesAnythingElse(t *testing.T) {
	srv := fake.New(t)
	network, addr := srv.Addr()
	tr := &scgi.Transport{Network: network, Address: addr, Timeout: 5 * time.Second}
	srv.FS.WriteFile("/data/a", 1)
	for _, args := range [][]any{
		{"", "sh", "-c", "rm -rf /data/a"},
		{"", "rm", "-rf", "/data/a"},      // no --
		{"", "rm", "-r", "--", "/data/a"}, // other flags
		{"", "rm", "-rf", "--", "/data/a", "/data/b"},
		{"rm", "-rf", "--", "/data/a"}, // no empty target
		{"", "mv", "--", "/data/a", "/data/b"},
	} {
		_, err := tr.Call(context.Background(), "execute.throw", args...)
		var f *xmlrpc.Fault
		if !errors.As(err, &f) {
			t.Errorf("%q: err = %v, want a fault", args, err)
		}
	}
	if !srv.FS.Exists("/data/a") {
		t.Error("a refused command still ran")
	}
}
