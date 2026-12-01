//go:build contract

// Package contract runs Agos's rtorrent client and mover against a real
// rtorrent in a Docker container of this test's own. It talks to nothing else:
// the SCGI port is published on 127.0.0.1 only, the torrents have no tracker
// (or one on 127.0.0.1:1) and DHT, peer exchange and UDP trackers are off.
//
// Run it with `make contract`, which builds the image for each version and
// sets AGOS_RTORRENT_VERSION. All test data lives inside the container.
package contract

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/rt"
	"getagos.app/agos/internal/scgi"
)

// The one place that decides how the test reaches rtorrent. rtorrent listens
// on TCP port 5000 inside the container, and Docker publishes it on a random
// port of 127.0.0.1. (A unix socket in a bind mount does not cross the VM
// boundary on macOS.)
const scgiPort = "5000/tcp"

// box is the running container.
type box struct {
	name    string
	version string
	volume  string
	addr    string // 127.0.0.1:<port>
	tr      *scgi.Transport
	c       *rt.Client
	seq     int
}

var theBox *box

func dockerOut(args ...string) (string, error) {
	cmd := exec.Command("docker", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func startBox(version string) (*box, error) {
	image := "agos-rtorrent:" + version
	if _, err := dockerOut("image", "inspect", image); err != nil {
		return nil, fmt.Errorf("image %s is missing: run `make contract` (or docker build --build-arg RTORRENT_VERSION=%s -t %s test/contract)", image, version, image)
	}
	name := fmt.Sprintf("agos-contract-%s-%d", strings.ReplaceAll(version, ".", "_"), os.Getpid())
	// The container is not given extra privileges, and nothing is mounted from
	// inside it (a runner's AppArmor profile forbids that). The layout is made
	// at start:
	//   /data and /bind-b are the same named volume mounted twice: one disk,
	//   two mount targets, which is the bind-mount case the mover must not
	//   rename across. /scratch2 is a tmpfs: a second disk.
	vol := name + "-vol"
	if _, err := dockerOut("volume", "create", "--label", "agos-contract=1", vol); err != nil {
		return nil, err
	}
	if _, err := dockerOut("run", "-d", "--rm", "--name", name,
		"--label", "agos-contract=1", "--tmpfs", "/scratch2:rw,mode=1777",
		"-v", vol+":/data", "-v", vol+":/bind-b",
		"-p", "127.0.0.1::"+scgiPort, image); err != nil {
		dockerOut("volume", "rm", vol)
		return nil, err
	}
	b := &box{name: name, version: version, volume: vol}
	port, err := dockerOut("port", name, scgiPort)
	if err != nil {
		b.stop()
		return nil, err
	}
	b.addr = strings.TrimSpace(strings.Split(port, "\n")[0])
	if !strings.HasPrefix(b.addr, "127.0.0.1:") {
		b.stop()
		return nil, fmt.Errorf("the SCGI port is published on %q, not on 127.0.0.1", b.addr)
	}
	b.tr = &scgi.Transport{Network: "tcp", Address: b.addr, Timeout: 20 * time.Second}
	b.c = rt.New(b.tr)
	deadline := time.Now().Add(60 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, err := b.tr.Call(ctx, "system.client_version")
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			logs, _ := dockerOut("logs", name)
			b.stop()
			return nil, fmt.Errorf("rtorrent did not answer in 60 s: %v\n%s", err, logs)
		}
		time.Sleep(250 * time.Millisecond)
	}
	return b, nil
}

func (b *box) stop() {
	dockerOut("rm", "-f", b.name)
	if b.volume != "" {
		dockerOut("volume", "rm", "-f", b.volume)
	}
}

// exec runs a command in the container as user rt, or as root.
func (b *box) exec(stdin []byte, root bool, argv ...string) (string, error) {
	args := []string{"exec", "-i"}
	if root {
		args = append(args, "-u", "root")
	}
	args = append(args, b.name)
	args = append(args, argv...)
	cmd := exec.Command("docker", args...)
	var out, errb bytes.Buffer
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// sh runs a shell script in the container; arguments are $1, $2, ...
func (b *box) sh(t testing.TB, script string, args ...string) string {
	t.Helper()
	out, err := b.exec(nil, false, append([]string{"sh", "-c", script, "sh"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (b *box) rootSh(t testing.TB, script string, args ...string) string {
	t.Helper()
	out, err := b.exec(nil, true, append([]string{"sh", "-c", script, "sh"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// put writes data to a path in the container, making parent folders.
func (b *box) put(t testing.TB, path string, data []byte) {
	t.Helper()
	if _, err := b.exec(data, false, "sh", "-c", `mkdir -p -- "$(dirname -- "$1")" && cat > "$1"`, "sh", path); err != nil {
		t.Fatal(err)
	}
}

// unique returns a number no earlier call returned.
func (b *box) unique() int { b.seq++; return b.seq }

// deploy writes a payload's files under dir (default /data/dl) in the container.
func (b *box) deploy(t testing.TB, p payload, dir string) {
	t.Helper()
	for _, f := range p.files {
		if p.multi {
			b.put(t, dir+"/"+p.name+"/"+f.rel, f.data)
		} else {
			b.put(t, dir+"/"+p.name, f.data)
		}
	}
}

// call is the raw transport, for commands the client has no method for.
func (b *box) call(t testing.TB, method string, args ...any) any {
	t.Helper()
	res, err := b.tr.Call(context.Background(), method, args...)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return res
}

func (b *box) callErr(method string, args ...any) (any, error) {
	return b.tr.Call(context.Background(), method, args...)
}

func (b *box) integer(t testing.TB, method string, args ...any) int64 {
	t.Helper()
	n, ok := b.call(t, method, args...).(int64)
	if !ok {
		t.Fatalf("%s did not return an integer", method)
	}
	return n
}

func (b *box) str(t testing.TB, method string, args ...any) string {
	t.Helper()
	s, ok := b.call(t, method, args...).(string)
	if !ok {
		t.Fatalf("%s did not return a string", method)
	}
	return s
}

// find returns the torrent with the hash from List.
func (b *box) find(t testing.TB, hash string) (client.Torrent, bool) {
	t.Helper()
	list, err := b.c.List(context.Background())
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
	deadline := time.Now().Add(90 * time.Second)
	var last client.Torrent
	for time.Now().Before(deadline) {
		if x, found := b.find(t, hash); found {
			last = x
			if ok(x) {
				return x
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s; last seen %+v", what, last)
	return last
}
