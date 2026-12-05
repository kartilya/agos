// Package fake is an rtorrent stand-in for tests. It listens on a unix
// socket, speaks real SCGI with XML-RPC bodies, and answers only the methods
// Agos calls; anything else is fault -506, as in rtorrent.
package fake

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"getagos.app/agos/internal/xmlrpc"
)

// T is a torrent in rtorrent's own terms.
type T struct {
	Hash, Name string
	// Custom holds d.custom fields by key. d.custom1 is Custom["1"] (the
	// label); ruTorrent's add time is Custom["addtime"]; Agos marks its own
	// adds with Custom["agos"] = "1".
	Custom              map[string]string
	Directory, BasePath string
	Message             string
	Size, Done, UpTotal int64
	UpRate, DownRate    int64
	Ratio               int64 // per mille, as d.ratio reports it
	Finished            int64 // d.timestamp.finished
	// What d.is_private, d.creation_date, d.down.total and d.loaded_file
	// report. d.custom2 is Custom["2"].
	Private         bool
	Created         int64
	DownTotal       int64
	LoadedFile      string
	Peers           int
	Seeds           int // connected peers that have everything; never more than Peers
	Multi, Complete bool
	Active, Hashing bool
	// Open is whether rtorrent holds the torrent's files open. d.start opens
	// it and d.close closes it; d.stop alone leaves it open, and
	// d.directory.set stops and closes an open download. A torrent added
	// active is open.
	Open bool
	// Wanted is rtorrent's d.state: 1 once the download was started and until
	// d.stop. d.directory.set closes an active download but leaves it 1, and a
	// bare d.start on a download that is wanted-started does nothing (seen on
	// 0.15.5 and 0.16.28). A torrent added Active is wanted-started.
	Wanted bool
	// base is what d.base_path reports: set when the torrent is opened, kept
	// while it is closed (so it goes stale after d.directory.set), and empty
	// for a torrent never opened.
	base string

	// What f.multicall, p.multicall and t.multicall report.
	FileList []File
	// Announces counts d.tracker_announce calls.
	Announces int
	// PriorityUpdates counts d.update_priorities calls.
	PriorityUpdates int
	PeerList        []Peer
	TrackerList     []Tracker
}

// File is one file of a torrent. Done is in bytes; the fake reports it as
// completed chunks of one byte, so the client's arithmetic stays exact.
type File struct {
	Path       string
	Size, Done int64
	Priority   int
}

// Peer is one connected peer. Progress is a percentage.
type Peer struct {
	Address, Client  string
	DownRate, UpRate int64
	Progress         int
	Encrypted        bool
	Incoming         bool
}

// Tracker is one tracker of a torrent.
type Tracker struct {
	URL               string
	Enabled           bool
	Seeders, Leechers int
	LastAnnounce      int64
	// Event is t.latest_event. BusyPolls is how many more times t.is_busy
	// answers 1: it counts down each time it is asked.
	Event     int64
	BusyPolls int
}

// Call is one XML-RPC call as the server received it.
type Call struct {
	Method string
	Args   []any
}

// Load is one load.* call: what a torrent add sent.
type Load struct {
	Raw    bool   // load.raw / load.raw_start, else load.normal / load.start
	Start  bool   // the _start / start variant
	Data   []byte // torrent file bytes (Raw only)
	URI    string // (non-Raw only)
	Extras []string
}

// DefaultXMLLimit is the request size limit a new Server starts with: 512 KB,
// the limit of an older rtorrent and the one Agos assumes until it reads the
// real one. A current rtorrent starts with more (16 MiB on 0.15.5, 64 MiB on
// 0.16.28, seen by the contract test); the fake keeps the small one so tests
// can load a file over the limit.
const DefaultXMLLimit = 512 * 1024

// ResetXMLLimit puts the request size limit back to the default, as if
// rtorrent had restarted.
func (s *Server) ResetXMLLimit() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.xmlLimit = DefaultXMLLimit
}

// SetXMLLimit sets the request size limit, as a larger rtorrent default (or
// another client) would have.
func (s *Server) SetXMLLimit(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.xmlLimit = n
}

// XMLLimit is the request size limit now.
func (s *Server) XMLLimit() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.xmlLimit
}

// Option changes how New builds the server.
type Option func(*Server)

// WithSetup runs fn on the server before it accepts any connection, so the
// first call already sees what fn made.
func WithSetup(fn func(*Server)) Option {
	return func(s *Server) { fn(s) }
}

// WithoutMulticall2 makes the server behave like rtorrent 0.16.16+, where
// d.multicall2 is gone: it is not listed and calling it is a fault.
func WithoutMulticall2() Option {
	return func(s *Server) { s.noMulticall2 = true }
}

// WithXMLLimitCap makes the server refuse a size limit above n, as rtorrent
// 0.16.28 does ("XMLRPC size limit cannot exceed the SCGI content size limit":
// its cap was 64 MiB). 0.15.5 has no cap.
func WithXMLLimitCap(n int64) Option {
	return func(s *Server) { s.xmlCap = n }
}

// WithDropTrackerlessLoads makes the server silently drop a torrent file that
// names no tracker: load.raw answers OK and the torrent never appears, as
// rtorrent 0.15.5 does.
func WithDropTrackerlessLoads() Option {
	return func(s *Server) { s.dropTrackerless = true }
}

// WithDroppedLoads makes every load answer OK and add nothing.
func WithDroppedLoads() Option {
	return func(s *Server) { s.dropAll = true }
}

// WithIgnoredLoadExtras makes a load add the torrent but run none of its extra
// commands (no label, no agos mark), as a failing first extra does in rtorrent.
func WithIgnoredLoadExtras() Option {
	return func(s *Server) { s.ignoreExtras = true }
}

// Server is a fake rtorrent. All methods are safe for concurrent use.
type Server struct {
	// FS is the tree the execute.* commands act on.
	FS *FS

	ln           net.Listener
	network      string // what Start was given, for Restart
	address      string
	dir          string
	noMulticall2 bool
	done         chan struct{}
	wg           sync.WaitGroup
	acceptDone   chan struct{} // closed when the current accept loop has ended
	chaos        chaos

	mu       sync.Mutex
	torrents []T
	calls    []Call
	loads    []Load
	failures map[string]string
	xmlLimit int64
	// downLimit and upLimit are the global speed limits in bytes a second; 0 is none.
	downLimit, upLimit int64
	// pid is what system.pid answers; a restart changes it.
	pid                                    int64
	defaultDir                             string
	sessionPath                            string
	stallUntil                             time.Time
	dropBefore                             map[string]int
	conns                                  map[net.Conn]struct{}
	closed                                 bool
	dropTrackerless, dropAll, ignoreExtras bool
	xmlCap                                 int64 // the largest size limit rtorrent accepts; 0 means no cap
}

// New starts a server on a unix socket in a short temp dir (macOS limits
// socket paths to about 104 bytes) and stops it when the test ends.
func New(t testing.TB, opts ...Option) *Server {
	t.Helper()
	dir, err := os.MkdirTemp("", "agos")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Start("unix", filepath.Join(dir, "rt.sock"), opts...)
	if err != nil {
		os.RemoveAll(dir)
		t.Fatal(err)
	}
	s.dir = dir
	t.Cleanup(s.Close)
	return s
}

// Start serves on a unix socket path or a tcp host:port until Close. A
// leftover socket file at path is replaced.
func Start(network, address string, opts ...Option) (*Server, error) {
	if network == "unix" {
		os.Remove(address)
	}
	ln, err := net.Listen(network, address)
	if err != nil {
		return nil, err
	}
	s := &Server{xmlLimit: DefaultXMLLimit, FS: NewFS(), done: make(chan struct{}), conns: map[net.Conn]struct{}{},
		network: network, address: address}
	for _, o := range opts {
		o(s)
	}
	s.mu.Lock()
	s.serveOn(ln)
	s.mu.Unlock()
	return s, nil
}

// serveOn starts the accept loop on ln. Callers hold s.mu.
func (s *Server) serveOn(ln net.Listener) {
	s.ln = ln
	s.acceptDone = make(chan struct{})
	s.wg.Add(1)
	go s.accept(ln, s.acceptDone)
}

// Addr is where to dial, for scgi.Transport.
func (s *Server) Addr() (network, address string) {
	return s.network, s.address
}

// Add inserts a torrent, replacing one with the same hash.
func (s *Server) Add(t T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.Custom = cloneMap(t.Custom)
	t.Open = t.Open || t.Active
	t.Wanted = t.Wanted || t.Active
	if t.Open {
		t.base = t.BasePath
	}
	if i := s.index(t.Hash); i >= 0 {
		s.torrents[i] = t
		return
	}
	s.torrents = append(s.torrents, t)
}

// Remove deletes a torrent; an unknown hash is ignored.
func (s *Server) Remove(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(hash); i >= 0 {
		s.torrents = append(s.torrents[:i], s.torrents[i+1:]...)
	}
}

// Set changes a torrent in place; an unknown hash is ignored.
func (s *Server) Set(hash string, fn func(*T)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(hash); i >= 0 {
		t := s.torrents[i]
		t.Custom = cloneMap(t.Custom)
		fn(&t)
		s.torrents[i] = t
	}
}

// Stall makes calls that arrive during the next d hang until it elapses or
// the server closes.
func (s *Server) Stall(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stallUntil = time.Now().Add(d)
}

// DropBefore makes the next n calls of method time out before rtorrent has
// done anything: each is logged, never executed and never answered, so the
// client gives up waiting. (Stall hangs a call too, but runs it afterwards.)
func (s *Server) DropBefore(method string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dropBefore == nil {
		s.dropBefore = map[string]int{}
	}
	s.dropBefore[method] = n
}

// Calls returns the method names received so far, in order.
func (s *Server) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.calls))
	for i, c := range s.calls {
		out[i] = c.Method
	}
	return out
}

// CallLog returns every call received so far, with its arguments as decoded.
func (s *Server) CallLog() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

// Loads returns the load.* calls received so far.
func (s *Server) Loads() []Load {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Load(nil), s.loads...)
}

// Fail makes every later call of method answer with a fault carrying msg.
// The call is still logged.
func (s *Server) Fail(method, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failures == nil {
		s.failures = map[string]string{}
	}
	s.failures[method] = msg
}

// Unfail stops the faults Fail set for method.
func (s *Server) Unfail(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failures, method)
}

// SetSessionPath sets what session.path reports.
func (s *Server) SetSessionPath(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionPath = dir
}

// SetDefaultDir sets what directory.default reports.
func (s *Server) SetDefaultDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.defaultDir = dir
}

// Torrent returns a copy of the torrent with the hash.
func (s *Server) Torrent(hash string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(hash)
	if i < 0 {
		return T{}, false
	}
	t := s.torrents[i]
	t.Custom = cloneMap(t.Custom)
	return t, true
}

func (s *Server) index(hash string) int {
	for i := range s.torrents {
		if s.torrents[i].Hash == hash {
			return i
		}
	}
	return -1
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Close stops the server and ends every connection.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.done)
	for c := range s.conns {
		c.Close()
	}
	ln := s.ln
	s.mu.Unlock()
	if ln != nil {
		ln.Close()
	}
	s.wg.Wait()
	if s.dir != "" {
		os.RemoveAll(s.dir)
	}
}

func (s *Server) accept(ln net.Listener, ended chan struct{}) {
	defer s.wg.Done()
	defer close(ended)
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			c.Close()
			return
		}
		s.conns[c] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go s.serve(c)
	}
}

func (s *Server) serve(c net.Conn) {
	defer s.wg.Done()
	defer func() {
		c.Close()
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := readSCGI(bufio.NewReader(c))
	if err != nil {
		return
	}
	method, args, err := xmlrpc.DecodeCall(body)
	var resp []byte
	if int64(len(body)) > s.XMLLimit() {
		// A request over network.xmlrpc.size_limit is answered with this fault
		// on 0.15.5 and 0.16.28 (seen by the contract test); the call is not run.
		resp = xmlrpc.EncodeFault(-509, "Content size exceeds maximum XML-RPC limit")
	} else if err != nil {
		resp = xmlrpc.EncodeFault(-503, "Unparseable call")
	} else {
		s.mu.Lock()
		s.calls = append(s.calls, Call{Method: method, Args: args})
		wait := time.Until(s.stallUntil)
		drop := s.dropBefore[method] > 0
		if drop {
			s.dropBefore[method]--
		}
		before := s.hooksFor(false, method, args)
		s.mu.Unlock()
		if drop {
			select {
			case <-time.After(10 * time.Second):
			case <-s.done:
			}
			return
		}
		if wait > 0 {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-s.done:
				return
			}
		}
		for _, fn := range before {
			fn()
		}
		if len(before) > 0 && !s.connLive(c) {
			return
		}
		resp = s.dispatch(method, args)
		s.mu.Lock()
		after := s.hooksFor(true, method, args)
		dr, lost := s.chaos.dropReply[method]
		lost = lost && dr.n > 0
		if lost {
			dr.n--
			s.chaos.dropReply[method] = dr
		}
		slow := s.chaos.slow
		s.mu.Unlock()
		for _, fn := range after {
			fn()
		}
		if len(after) > 0 && !s.connLive(c) {
			return
		}
		if lost {
			if dr.hang {
				select {
				case <-time.After(30 * time.Second):
				case <-s.done:
				}
			}
			return
		}
		if slow > 0 {
			select {
			case <-time.After(slow):
			case <-s.done:
				return
			}
		}
	}
	fmt.Fprintf(c, "Status: 200 OK\r\nContent-Type: text/xml\r\nContent-Length: %d\r\n\r\n", len(resp))
	c.Write(resp)
}

// readSCGI reads one request: a netstring of NUL-separated headers, then
// CONTENT_LENGTH bytes of body.
func readSCGI(r *bufio.Reader) ([]byte, error) {
	lenStr, err := r.ReadString(':')
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(strings.TrimSuffix(lenStr, ":"))
	if err != nil || n < 0 || n > 1<<20 {
		return nil, fmt.Errorf("bad header length %q", lenStr)
	}
	hdr := make([]byte, n+1) // headers and the trailing comma
	if _, err := io.ReadFull(r, hdr); err != nil {
		return nil, err
	}
	fields := strings.Split(string(hdr[:n]), "\x00")
	length := -1
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i] == "CONTENT_LENGTH" {
			length, _ = strconv.Atoi(fields[i+1])
		}
	}
	if length < 0 || length > 16<<20 {
		return nil, fmt.Errorf("missing or bad CONTENT_LENGTH")
	}
	body := make([]byte, length)
	_, err = io.ReadFull(r, body)
	return body, err
}

func (s *Server) dispatch(method string, args []any) []byte {
	var (
		res any
		err error
	)
	s.mu.Lock()
	msg, failed := s.failures[method]
	s.mu.Unlock()
	if failed {
		return xmlrpc.EncodeFault(-501, msg)
	}
	switch {
	case method == "system.listMethods":
		res = s.methodNames()
	case method == "d.multicall2" && !s.noMulticall2:
		res, err = s.multicall(args, false)
	case method == "d.multicall.filtered":
		res, err = s.multicall(args, true)
	case method == "system.multicall":
		res, err = s.systemMulticall(args)
	default:
		var ok bool
		res, ok, err = s.action(method, args)
		if !ok {
			return xmlrpc.EncodeFault(-506, "Method not defined")
		}
	}
	if err != nil {
		return xmlrpc.EncodeFault(-501, err.Error())
	}
	out, err := xmlrpc.EncodeResponse(res)
	if err != nil {
		return xmlrpc.EncodeFault(-500, err.Error())
	}
	return out
}

func (s *Server) methodNames() []any {
	names := []any{"system.listMethods", "d.multicall.filtered"}
	if !s.noMulticall2 {
		names = append(names, "d.multicall2")
	}
	return names
}

// multicall answers d.multicall2 (target, view, fields...) and
// d.multicall.filtered (target, view, filter, fields...). The filter is
// accepted but only the empty one is meaningful here.
func (s *Server) multicall(args []any, filtered bool) (any, error) {
	skip := 2
	if filtered {
		skip = 3
	}
	if len(args) < skip {
		return nil, fmt.Errorf("too few arguments")
	}
	if view, _ := args[1].(string); view != "main" {
		return nil, fmt.Errorf("unsupported view %v", args[1])
	}
	fields := make([]string, 0, len(args)-skip)
	for _, a := range args[skip:] {
		f, ok := a.(string)
		if !ok {
			return nil, fmt.Errorf("field is %T, want string", a)
		}
		fields = append(fields, f)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]any, 0, len(s.torrents))
	for _, t := range s.torrents {
		row := make([]any, len(fields))
		for i, f := range fields {
			v, err := field(t, f)
			if err != nil {
				return nil, err
			}
			row[i] = v
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// field evaluates one "d.x=" command against a torrent.
func field(t T, f string) (any, error) {
	if key, ok := strings.CutPrefix(f, "d.custom="); ok {
		return t.Custom[key], nil
	}
	switch f {
	case "d.hash=":
		return t.Hash, nil
	case "d.name=":
		return t.Name, nil
	case "d.custom1=":
		return t.Custom["1"], nil
	case "d.directory=":
		return t.Directory, nil
	case "d.base_path=":
		// Real rtorrent reads this from the file list: empty until the
		// download is first opened, then stale while it is closed.
		return t.base, nil
	case "d.message=":
		return t.Message, nil
	case "d.size_bytes=":
		return t.Size, nil
	case "d.completed_bytes=":
		return t.Done, nil
	case "d.up.total=":
		return t.UpTotal, nil
	case "d.up.rate=":
		return t.UpRate, nil
	case "d.down.rate=":
		return t.DownRate, nil
	case "d.ratio=":
		return t.Ratio, nil
	case "d.timestamp.finished=":
		return t.Finished, nil
	case "d.peers_connected=":
		return int64(t.Peers), nil
	case "d.peers_complete=":
		return int64(t.Seeds), nil
	case "d.is_multi_file=":
		return b2i(t.Multi), nil
	case "d.complete=":
		return b2i(t.Complete), nil
	case "d.is_active=":
		return b2i(t.Active), nil
	case "d.hashing=":
		return b2i(t.Hashing), nil
	}
	return nil, fmt.Errorf("Command %q does not exist", f)
}

// Limits returns the global speed limits, in bytes a second.
func (s *Server) Limits() (down, up int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downLimit, s.upLimit
}

// ForgetLimits drops the speed limits, as rtorrent does when it restarts.
func (s *Server) ForgetLimits() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.downLimit, s.upLimit = 0, 0
}

// systemMulticall answers system.multicall: one array of {methodName, params}
// structs. Each call's result comes back in an array of its own, and a call
// that fails as a fault struct in its place.
func (s *Server) systemMulticall(args []any) (any, error) {
	if len(args) != 1 {
		return nil, errors.New("want one array of calls")
	}
	calls, ok := args[0].([]any)
	if !ok {
		return nil, errors.New("want one array of calls")
	}
	out := make([]any, 0, len(calls))
	for _, c := range calls {
		m, _ := c.(map[string]any)
		name, _ := m["methodName"].(string)
		params, _ := m["params"].([]any)
		res, known, err := s.action(name, params)
		switch {
		case !known:
			out = append(out, map[string]any{"faultCode": int64(-506), "faultString": "Method not defined"})
		case err != nil:
			out = append(out, map[string]any{"faultCode": int64(-501), "faultString": err.Error()})
		default:
			out = append(out, []any{res})
		}
	}
	return out, nil
}
