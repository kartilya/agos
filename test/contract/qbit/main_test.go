//go:build contract

// Package contractqbit runs Agos's qBittorrent client against a real
// qBittorrent in a Docker container of this test's own. It talks to nothing
// else: the Web UI port is published on 127.0.0.1 only, the torrents name a
// tracker that never resolves, and DHT, peer exchange and local peer discovery
// are off.
//
// Run it with `make contract-qbit`, which sets AGOS_QBITTORRENT_IMAGE to each
// pinned image in turn. The downloads folder is a bind mount, so the tests
// put a torrent's data where qBittorrent looks for it.
package contractqbit

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/qbit"
)

const (
	webPort  = "8080/tcp"
	testUser = "agos"
	// A throwaway login for a container that lives for one test run. Only its
	// PBKDF2 hash goes into the container's config file.
	testPass = "contract-throwaway"
)

// box is the running container.
type box struct {
	name  string
	image string
	dir   string // the downloads folder on this machine
	conf  string // the profile folder on this machine
	addr  string // 127.0.0.1:<port>
	pid   int
	seq   int
	c     *qbit.Client
}

var theBox *box

func TestMain(m *testing.M) {
	image := os.Getenv("AGOS_QBITTORRENT_IMAGE")
	if image == "" {
		fmt.Fprintln(os.Stderr, "set AGOS_QBITTORRENT_IMAGE (make contract-qbit does)")
		os.Exit(2)
	}
	b, err := startBox(image, "main")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	theBox = b
	// The container must not outlive an interrupted run.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() { <-sig; b.stop(); os.Exit(130) }()
	// The brief's first check: a fresh qBittorrent lists nothing. It runs
	// first, so no earlier test's leftovers can fail it.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	list, err := b.c.List(ctx)
	cancel()
	if err != nil || len(list) != 0 {
		fmt.Fprintf(os.Stderr, "a fresh qBittorrent should list no torrents: got %d, err %v\n", len(list), err)
		b.stop()
		os.Exit(1)
	}
	code := m.Run()
	b.stop()
	os.Exit(code)
}

func dockerOut(args ...string) (string, error) {
	cmd := exec.Command("docker", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// pbkdf2Entry is qBittorrent's stored form of a Web UI password: 16 bytes of
// salt and PBKDF2-HMAC-SHA512, 100000 rounds, 64 bytes, both in base64.
func pbkdf2Entry(pass string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha512.New, pass, salt, 100000, 64)
	if err != nil {
		return "", err
	}
	enc := base64.StdEncoding
	return enc.EncodeToString(salt) + ":" + enc.EncodeToString(key), nil
}

func startBox(image, tag string) (*box, error) {
	if _, err := dockerOut("image", "inspect", image); err != nil {
		return nil, fmt.Errorf("image %s is missing: docker pull it (make contract-qbit does)", image)
	}
	entry, err := pbkdf2Entry(testPass)
	if err != nil {
		return nil, err
	}
	b := &box{image: image, pid: os.Getpid()}
	b.name = fmt.Sprintf("agos-contract-qbit-%s-%d", tag, b.pid)
	root, err := os.MkdirTemp("", "agos-qbit-")
	if err != nil {
		return nil, err
	}
	b.dir = filepath.Join(root, "downloads")
	b.conf = filepath.Join(root, "config")
	cfgDir := filepath.Join(b.conf, "qBittorrent", "config")
	for _, d := range []string{b.dir, cfgDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			os.RemoveAll(root)
			return nil, err
		}
	}
	// The Web UI login goes in the config file, so no password is on a command
	// line. The keys sit in [Preferences] before qBittorrent 5.0 and in
	// [WebUI] from it; each version reads its own section and ignores the
	// other. Host header validation is off because Docker publishes the Web UI
	// on a port other than 8080, and qBittorrent refuses a Host header whose
	// port is not its own. Everything else (DHT and the rest) is set through
	// the API once the Web UI is up.
	login := "HostHeaderValidation=false\n"
	conf := "[BitTorrent]\nSession\\DefaultSavePath=/downloads\nSession\\Port=6881\nSession\\TempPathEnabled=false\n" +
		"[LegalNotice]\nAccepted=true\n" +
		"[Meta]\nMigrationVersion=9999\n" +
		"[Preferences]\nWebUI\\Username=" + testUser + "\nWebUI\\Password_PBKDF2=\"@ByteArray(" + entry + ")\"\nWebUI\\HostHeaderValidation=false\n" +
		"[WebUI]\nPort=8080\nUsername=" + testUser + "\nPassword_PBKDF2=\"@ByteArray(" + entry + ")\"\n" + login
	if err := os.WriteFile(filepath.Join(cfgDir, "qBittorrent.conf"), []byte(conf), 0o644); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	// qBittorrent runs as the user running the test, so both sides can write
	// the downloads folder.
	if _, err := dockerOut("run", "-d", "--rm", "--name", b.name,
		"--label", "agos-contract=1",
		"-e", "QBT_LEGAL_NOTICE=confirm",
		"-e", fmt.Sprintf("PUID=%d", os.Getuid()), "-e", fmt.Sprintf("PGID=%d", os.Getgid()),
		"-v", b.dir+":/downloads", "-v", b.conf+":/config",
		"-p", "127.0.0.1::"+webPort, image); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	port, err := dockerOut("port", b.name, webPort)
	if err != nil {
		b.stop()
		return nil, err
	}
	b.addr = strings.TrimSpace(strings.Split(port, "\n")[0])
	if !strings.HasPrefix(b.addr, "127.0.0.1:") {
		b.stop()
		return nil, fmt.Errorf("the Web UI port is published on %q, not on 127.0.0.1", b.addr)
	}
	b.c, err = qbit.New(qbit.Config{BaseURL: "http://" + b.addr, User: testUser, Password: testPass, Timeout: 20 * time.Second})
	if err != nil {
		b.stop()
		return nil, err
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := b.c.Connect(ctx)
		cancel()
		if err == nil {
			break
		}
		if errors.Is(err, client.ErrSignInRefused) {
			logs, _ := dockerOut("logs", b.name)
			b.stop()
			return nil, fmt.Errorf("qBittorrent refused the test login: %v\n%s", err, logs)
		}
		if time.Now().After(deadline) {
			logs, _ := dockerOut("logs", b.name)
			b.stop()
			return nil, fmt.Errorf("qBittorrent did not answer in 90 s: %v\n%s", err, logs)
		}
		time.Sleep(300 * time.Millisecond)
	}
	if err := b.setPrefs(`{"dht":false,"pex":false,"lsd":false,"upnp":false,"max_active_downloads":-1,"max_active_uploads":-1,"max_active_torrents":-1,"queueing_enabled":false}`); err != nil {
		b.stop()
		return nil, err
	}
	return b, nil
}

// raw is a request the client has no method for, signed in with its own
// session. It returns the status and body.
func (b *box) raw(method, path string, form url.Values) (int, string, error) {
	hc := &http.Client{Timeout: 20 * time.Second}
	base := "http://" + b.addr
	login, err := hc.PostForm(base+"/api/v2/auth/login", url.Values{"username": {testUser}, "password": {testPass}})
	if err != nil {
		return 0, "", err
	}
	io.Copy(io.Discard, login.Body)
	login.Body.Close()
	var sid *http.Cookie
	for _, c := range login.Cookies() {
		sid = c
	}
	if sid == nil {
		return 0, "", fmt.Errorf("no session cookie")
	}
	var body io.Reader
	target := base + "/api/v2/" + path
	if method == http.MethodGet && len(form) > 0 {
		target += "?" + form.Encode()
	} else if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Referer", base)
	req.AddCookie(sid)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data), nil
}

func (b *box) setPrefs(js string) error {
	status, body, err := b.raw(http.MethodPost, "app/setPreferences", url.Values{"json": {js}})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("setPreferences answered %d: %s", status, body)
	}
	return nil
}

func (b *box) stop() {
	dockerOut("rm", "-f", b.name)
	// qBittorrent's files in the folders may belong to another user inside the
	// container's id mapping; they are the test user's own here.
	if b.dir != "" {
		os.RemoveAll(filepath.Dir(b.dir))
	}
}

// unique returns a number no earlier call returned.
func (b *box) unique() int { b.seq++; return b.seq }
