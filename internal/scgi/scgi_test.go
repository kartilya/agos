package scgi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"getagos.app/agos/internal/xmlrpc"
)

const okBody = `<?xml version="1.0"?><methodResponse><params><param><value><i8>42</i8></value></param></params></methodResponse>`

// serve accepts connections, sends each request to reqs, and replies with reply.
func serve(t *testing.T, network, addr string, reply func(req []byte) []byte, reqs chan<- []byte) {
	t.Helper()
	l, err := net.Listen(network, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				req := readRequest(c)
				if reqs != nil {
					reqs <- req
				}
				if r := reply(req); r != nil {
					c.Write(r)
				}
			}()
		}
	}()
}

func readRequest(c net.Conn) []byte {
	var buf []byte
	tmp := make([]byte, 4096)
	for {
		n, err := c.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if i := bytes.IndexByte(buf, ':'); i > 0 {
			hl, _ := strconv.Atoi(string(buf[:i]))
			// headers + comma, then CONTENT_LENGTH bytes of body
			hdr := buf[i+1:]
			if len(hdr) > hl {
				fields := bytes.Split(hdr[:hl], []byte{0})
				cl, _ := strconv.Atoi(string(fields[1]))
				if len(hdr) >= hl+1+cl {
					return buf
				}
			}
		}
		if err != nil {
			return buf
		}
	}
}

func okReply([]byte) []byte {
	return []byte("Status: 200 OK\r\nContent-Type: text/xml\r\nContent-Length: " + strconv.Itoa(len(okBody)) + "\r\n\r\n" + okBody)
}

func TestRequestFraming(t *testing.T) {
	reqs := make(chan []byte, 1)
	addr := sockPath(t)
	serve(t, "unix", addr, okReply, reqs)
	tr := Transport{Network: "unix", Address: addr}
	got, err := tr.Call(context.Background(), "system.pid", "x")
	if err != nil {
		t.Fatal(err)
	}
	if got != int64(42) {
		t.Fatalf("got %#v", got)
	}
	req := <-reqs
	colon := bytes.IndexByte(req, ':')
	hl, _ := strconv.Atoi(string(req[:colon]))
	hdr := req[colon+1 : colon+1+hl]
	if req[colon+1+hl] != ',' {
		t.Fatalf("netstring not terminated with comma")
	}
	body := req[colon+2+hl:]
	prefix := "CONTENT_LENGTH\x00" + strconv.Itoa(len(body)) + "\x00SCGI\x001\x00"
	if !bytes.HasPrefix(hdr, []byte(prefix)) {
		t.Fatalf("header prefix = %q, want %q", hdr, prefix)
	}
	if !bytes.Contains(body, []byte("<methodName>system.pid</methodName>")) {
		t.Fatalf("body = %s", body)
	}
}

func TestOverTCP(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	serve(t, "tcp", addr, okReply, nil)
	tr := Transport{Network: "tcp", Address: addr}
	got, err := tr.Call(context.Background(), "m")
	if err != nil || got != int64(42) {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestBareXMLReply(t *testing.T) {
	addr := sockPath(t)
	serve(t, "unix", addr, func([]byte) []byte { return []byte(okBody) }, nil)
	got, err := (&Transport{Network: "unix", Address: addr}).Call(context.Background(), "m")
	if err != nil || got != int64(42) {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestLargeResponse(t *testing.T) {
	big := bytes.Repeat([]byte("x"), 5<<20)
	body := `<?xml version="1.0"?><methodResponse><params><param><value><string>` + string(big) + `</string></value></param></params></methodResponse>`
	addr := sockPath(t)
	serve(t, "unix", addr, func([]byte) []byte { return []byte("Status: 200 OK\r\n\r\n" + body) }, nil)
	got, err := (&Transport{Network: "unix", Address: addr}).Call(context.Background(), "m")
	if err != nil || len(got.(string)) != len(big) {
		t.Fatalf("err=%v", err)
	}
}

func TestFaultIsReturned(t *testing.T) {
	fault := `<methodResponse><fault><value><struct><member><name>faultCode</name><value><i4>-1</i4></value></member><member><name>faultString</name><value><string>boom</string></value></member></struct></value></fault></methodResponse>`
	addr := sockPath(t)
	serve(t, "unix", addr, func([]byte) []byte { return []byte("Status: 200 OK\r\n\r\n" + fault) }, nil)
	_, err := (&Transport{Network: "unix", Address: addr}).Call(context.Background(), "m")
	var f *xmlrpc.Fault
	if !errors.As(err, &f) || f.Message != "boom" {
		t.Fatalf("err = %v", err)
	}
}

func TestTimeout(t *testing.T) {
	addr := sockPath(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	serve(t, "unix", addr, func([]byte) []byte { <-hold; return nil }, nil)
	tr := Transport{Network: "unix", Address: addr, Timeout: 300 * time.Millisecond}
	start := time.Now()
	_, err := tr.Call(context.Background(), "m")
	el := time.Since(start)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
	if el > 500*time.Millisecond {
		t.Fatalf("took %v", el)
	}
}

func TestContextDeadlineEarlierThanTimeout(t *testing.T) {
	addr := sockPath(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	serve(t, "unix", addr, func([]byte) []byte { <-hold; return nil }, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := (&Transport{Network: "unix", Address: addr, Timeout: 5 * time.Second}).Call(ctx, "m")
	if !errors.Is(err, ErrTimeout) || time.Since(start) > 400*time.Millisecond {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}

func TestCancelIsNotTimeout(t *testing.T) {
	addr := sockPath(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	serve(t, "unix", addr, func([]byte) []byte { <-hold; return nil }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	_, err := (&Transport{Network: "unix", Address: addr}).Call(ctx, "m")
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}

// rtorrent that is not there (restarting, socket gone) gives no answer, like
// one that is frozen: the caller waits and asks again.
func TestDialFailureIsNoAnswer(t *testing.T) {
	_, err := (&Transport{Network: "unix", Address: sockPath(t)}).Call(context.Background(), "m")
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}

func TestHangingUpWithoutAReplyIsNoAnswer(t *testing.T) {
	addr := sockPath(t)
	serve(t, "unix", addr, func([]byte) []byte { return nil }, nil)
	_, err := (&Transport{Network: "unix", Address: addr, Timeout: 2 * time.Second}).Call(context.Background(), "m")
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}

func TestAReplyCutShortIsNoAnswer(t *testing.T) {
	addr := sockPath(t)
	serve(t, "unix", addr, func([]byte) []byte { return []byte(okBody[:60]) }, nil)
	_, err := (&Transport{Network: "unix", Address: addr, Timeout: 2 * time.Second}).Call(context.Background(), "m")
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}

// A fault is an answer, and a garbled one is an answer too: neither is retried.
func TestAGarbledReplyIsNotNoAnswer(t *testing.T) {
	addr := sockPath(t)
	serve(t, "unix", addr, func([]byte) []byte { return []byte("<html>no</html>") }, nil)
	_, err := (&Transport{Network: "unix", Address: addr, Timeout: 2 * time.Second}).Call(context.Background(), "m")
	if err == nil || errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}

// sockPath returns a short path: unix socket names are limited to about 104
// bytes on macOS, and t.TempDir() can exceed that.
func sockPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "sc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}

func TestOnlyWaitableFailuresAreNoAnswer(t *testing.T) {
	op := func(e error) error {
		return &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", e)}
	}
	for name, e := range map[string]error{
		"refused": syscall.ECONNREFUSED, "no such file": syscall.ENOENT, "reset": syscall.ECONNRESET, "broken pipe": syscall.EPIPE,
	} {
		if !errors.Is(wrap(context.Background(), op(e)), ErrTimeout) {
			t.Errorf("%s should be no answer", name)
		}
	}
	for name, e := range map[string]error{"EOF": io.EOF, "unexpected EOF": io.ErrUnexpectedEOF, "deadline": os.ErrDeadlineExceeded} {
		if !errors.Is(wrap(context.Background(), e), ErrTimeout) {
			t.Errorf("%s should be no answer", name)
		}
	}
	for name, e := range map[string]error{
		"permission": syscall.EACCES, "invalid argument": syscall.EINVAL,
		"dns": &net.DNSError{Err: "no such host", Name: "x", IsNotFound: true},
	} {
		if errors.Is(wrap(context.Background(), op(e)), ErrTimeout) {
			t.Errorf("%s must be reported as itself, not retried", name)
		}
	}
}

func TestNoPermissionOnTheSocketIsAnError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores socket permissions")
	}
	addr := sockPath(t)
	serve(t, "unix", addr, func([]byte) []byte { return []byte(okBody) }, nil)
	if err := os.Chmod(addr, 0); err != nil {
		t.Fatal(err)
	}
	_, err := (&Transport{Network: "unix", Address: addr, Timeout: 2 * time.Second}).Call(context.Background(), "m")
	if err == nil || errors.Is(err, ErrTimeout) || !errors.Is(err, syscall.EACCES) {
		t.Fatalf("err = %v", err)
	}
}

func TestAPathTooLongIsAnError(t *testing.T) {
	addr := "/tmp/" + strings.Repeat("x", 200)
	_, err := (&Transport{Network: "unix", Address: addr, Timeout: 2 * time.Second}).Call(context.Background(), "m")
	if err == nil || errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}

func TestAConnectionResetMidCallIsNoAnswer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
		c.(*net.TCPConn).SetLinger(0) // close sends a reset
		c.Close()
	}()
	_, err = (&Transport{Network: "tcp", Address: l.Addr().String(), Timeout: 2 * time.Second}).Call(context.Background(), "m")
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
}
