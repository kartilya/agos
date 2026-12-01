// Package scgi sends XML-RPC calls to rtorrent over SCGI.
package scgi

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"syscall"
	"time"

	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/xmlrpc"
)

// ErrTimeout means rtorrent gave no answer: the deadline passed, the
// connection was refused or dropped (rtorrent restarting, the socket gone), or
// it hung up without a complete reply. In every case the call may or may not
// have been run, and asking again later is the right response; a caller that
// retries must therefore make sure that running a call twice does no harm.
//
// It also matches client.ErrUnavailable, the neutral error callers retry on,
// so every place that returns or wraps it (here, in rt, or in a caller that
// reports it) is retried exactly as before.
var ErrTimeout error = &timeoutError{}

type timeoutError struct{}

func (*timeoutError) Error() string { return "scgi: timed out" }

func (*timeoutError) Is(target error) bool { return target == client.ErrUnavailable }

const defaultTimeout = 10 * time.Second

// Transport makes one connection per call. Network is "unix" or "tcp".
// Timeout of zero means 10 s; the context's deadline wins if it is earlier.
type Transport struct {
	Network string
	Address string
	Timeout time.Duration
}

// Call encodes the call, sends it, and decodes the response. An XML-RPC fault
// is returned as the error (*xmlrpc.Fault).
func (t *Transport) Call(ctx context.Context, method string, args ...any) (any, error) {
	payload, err := xmlrpc.EncodeCall(method, args...)
	if err != nil {
		return nil, err
	}
	timeout := t.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var d net.Dialer
	conn, err := d.DialContext(ctx, t.Network, t.Address)
	if err != nil {
		return nil, wrap(ctx, err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	// Unblock reads and writes as soon as the context ends.
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	if _, err := conn.Write(buildRequest(payload)); err != nil {
		return nil, wrap(ctx, err)
	}
	raw, err := io.ReadAll(conn)
	if err != nil {
		return nil, wrap(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, wrap(ctx, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("%w: rtorrent closed the connection without replying", ErrTimeout)
	}
	res, err := xmlrpc.DecodeResponse(stripHeaders(raw))
	var syn *xml.SyntaxError
	if errors.Is(err, io.ErrUnexpectedEOF) || (errors.As(err, &syn) && syn.Msg == "unexpected EOF") {
		return nil, fmt.Errorf("%w: the reply was cut short: %v", ErrTimeout, err)
	}
	return res, err
}

// wrap maps a failure to ErrTimeout when the deadline passed, or when the
// connection could not be made or broke (see ErrTimeout), and keeps the
// context error when the caller cancelled.
func wrap(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		if errors.Is(cerr, context.DeadlineExceeded) {
			return fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		return fmt.Errorf("scgi: %w", cerr)
	}
	if noAnswer(err) {
		return fmt.Errorf("%w: %v", ErrTimeout, err)
	}
	return fmt.Errorf("scgi: %w", err)
}

// noAnswer is true for the failures a restarting, busy or briefly gone rtorrent
// causes: the deadline, a refused connection, a socket that is not there yet,
// a connection reset or closed. Everything else (no permission on the socket,
// a path too long, an address that does not resolve) will not mend by waiting,
// so it is reported as itself and never retried.
func noAnswer(err error) bool {
	return errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

func buildRequest(body []byte) []byte {
	var h bytes.Buffer
	for _, kv := range [][2]string{
		{"CONTENT_LENGTH", strconv.Itoa(len(body))},
		{"SCGI", "1"},
		{"REQUEST_METHOD", "POST"},
		{"REQUEST_URI", "/RPC2"},
	} {
		h.WriteString(kv[0])
		h.WriteByte(0)
		h.WriteString(kv[1])
		h.WriteByte(0)
	}
	var out bytes.Buffer
	out.WriteString(strconv.Itoa(h.Len()))
	out.WriteByte(':')
	out.Write(h.Bytes())
	out.WriteByte(',')
	out.Write(body)
	return out.Bytes()
}

// stripHeaders drops HTTP-style headers that precede the XML, if present.
func stripHeaders(raw []byte) []byte {
	if t := bytes.TrimLeft(raw, " \t\r\n"); len(t) > 0 && t[0] == '<' {
		return t
	}
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 {
		return raw[i+4:]
	}
	if i := bytes.Index(raw, []byte("\n\n")); i >= 0 {
		return raw[i+2:]
	}
	return raw
}
