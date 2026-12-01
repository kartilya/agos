package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/state"
)

// eventWriteTimeout bounds one write to a client, so a browser that stopped
// reading cannot hold a handler for ever.
const eventWriteTimeout = 10 * time.Second

// snapshotMessage is the first message of a stream: the state plus the
// actions still waiting.
type snapshotMessage struct {
	state.Snapshot
	Pending []queue.Update `json:"pending"`
}

func (s *server) events(w http.ResponseWriter, r *http.Request, _ auth.User) {
	// Subscribe before taking the snapshot: a change that lands in between is
	// then in the channel, and stream drops it if the snapshot already has it.
	evs, cancelEvents := s.deps.Store.Subscribe()
	defer cancelEvents()
	ups, cancelUpdates := s.deps.Queue.Subscribe()
	defer cancelUpdates()
	snap := s.deps.Store.Snapshot()
	pending := s.deps.Queue.Pending()
	s.stream(w, r, snap, pending, evs, ups)
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(name), "gzip") && strings.TrimSpace(params) != "q=0" {
			return true
		}
	}
	return false
}

// stream sends the snapshot, then every later patch and action update, until
// the client goes or a subscription is closed. A channel closed by its owner
// means this reader fell behind: ending the response makes the browser
// reconnect and start again from a fresh snapshot.
func (s *server) stream(w http.ResponseWriter, r *http.Request, snap state.Snapshot, pending []queue.Update,
	evs <-chan state.Event, ups <-chan queue.Update) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // tell nginx not to buffer the stream
	h.Add("Vary", "Accept-Encoding")
	// The first message holds every torrent (about 2.5 MB for 6,000), and
	// compresses to a fraction of that. Each message is flushed through the
	// compressor as it is written, so a patch is never held back.
	var out io.Writer = w
	var gz *gzip.Writer
	if acceptsGzip(r) {
		h.Set("Content-Encoding", "gzip")
		gz = gzip.NewWriter(w)
		out = gz
		defer gz.Close()
	}
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	defer rc.SetWriteDeadline(time.Time{})
	write := func(format string, args ...any) bool {
		rc.SetWriteDeadline(time.Now().Add(eventWriteTimeout)) // unsupported in tests: ignored
		if _, err := fmt.Fprintf(out, format, args...); err != nil {
			return false
		}
		if gz != nil && gz.Flush() != nil {
			return false
		}
		return rc.Flush() == nil
	}
	send := func(event string, v any) bool {
		data, err := json.Marshal(v)
		if err != nil {
			s.log().Error("encoding an event", "event", event, "err", err)
			return false
		}
		return write("event: %s\ndata: %s\n\n", event, data)
	}

	if snap.Torrents == nil {
		snap.Torrents = []client.Torrent{}
	}
	if pending == nil {
		pending = []queue.Update{}
	}
	if !send("snapshot", snapshotMessage{Snapshot: snap, Pending: pending}) {
		return
	}

	// "attention" goes out once after the snapshot and then only when the
	// list differs from the one last sent.
	var lastAttention []byte
	var recheck <-chan time.Time
	sendAttention := func() bool {
		if s.attn == nil {
			return true
		}
		data, err := json.Marshal(s.attn())
		if err != nil {
			s.log().Error("encoding attention", "err", err)
			return false
		}
		if lastAttention != nil && bytes.Equal(data, lastAttention) {
			return true
		}
		lastAttention = data
		return write("event: attention\ndata: %s\n\n", data)
	}
	if s.attn != nil && s.attnEvery > 0 {
		tick := time.NewTicker(s.attnEvery)
		defer tick.Stop()
		recheck = tick.C
	}
	if !sendAttention() {
		return
	}

	alive := time.NewTicker(s.deps.KeepAlive)
	defer alive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-evs:
			if !ok {
				return
			}
			if ev.Rev <= snap.Rev {
				continue // the snapshot already includes it
			}
			if ev.Upsert == nil {
				ev.Upsert = []client.Torrent{}
			}
			if ev.Remove == nil {
				ev.Remove = []string{}
			}
			if !send("patch", ev) || !sendAttention() {
				return
			}
		case u, ok := <-ups:
			if !ok {
				return
			}
			if !send("action", u) || !sendAttention() {
				return
			}
		case <-recheck:
			if !sendAttention() {
				return
			}
		case <-alive.C:
			// A stream outlives the request that opened it, so the session is
			// checked again here: signing out, a password change or expiry ends
			// the stream within one keep-alive.
			if _, ok := s.user(r); !ok {
				return
			}
			if !write(": keep-alive\n\n") {
				return
			}
		}
	}
}
