package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/follow"
)

// What a route needs from the client.
func capImport(c client.Capabilities) bool        { return c.RutorrentImport }
func capTorrentFile(c client.Capabilities) bool   { return c.TorrentFile }
func capTrackerToggle(c client.Capabilities) bool { return c.TrackerToggle }

// clientName is what the client is called in a sentence shown to the person.
func (s *server) clientName() string { return s.deps.Client.Name() }

func (s *server) isRtorrent() bool { return s.deps.Client.Kind() == client.KindRtorrent }

// notAnswering is the sentence for a client that did not answer in time.
func (s *server) notAnswering() string {
	return s.clientName() + " hasn't answered. Try again in a moment."
}

// notAvailable is the reply for a feature the client does not have.
func (s *server) notAvailable(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "Not available with "+s.clientName()+".")
}

type userHandler = func(http.ResponseWriter, *http.Request, auth.User)

// needs runs h only if the client has the capability; otherwise the route
// answers 404 and says so.
func (s *server) needs(has func(client.Capabilities) bool, h userHandler) userHandler {
	return func(w http.ResponseWriter, r *http.Request, u auth.User) {
		if !has(s.deps.Client.Capabilities()) {
			s.notAvailable(w)
			return
		}
		h(w, r, u)
	}
}

// moverOn is true when the client has the mover and Agos started one.
func (s *server) moverOn() bool {
	return s.deps.Mover != nil && s.deps.Client.Capabilities().Mover
}

// ifMover runs h only when there is a mover.
func (s *server) ifMover(h userHandler) userHandler {
	return func(w http.ResponseWriter, r *http.Request, u auth.User) {
		if !s.moverOn() {
			s.notAvailable(w)
			return
		}
		h(w, r, u)
	}
}

// moving reports whether the mover is moving the torrent's files. With no
// mover nothing is.
func (s *server) moving(hash string) bool {
	return s.deps.Mover != nil && s.deps.Mover.Moving(hash)
}

// checkLabel applies the client's own rule for a label (a qBittorrent
// category). An empty label means none and is always fine.
func (s *server) checkLabel(label string) error {
	if label == "" {
		return nil
	}
	return s.deps.Client.CheckLabel(label)
}

// labelRefusal is the sentence for a label the client refuses. rtorrentText is
// the one rtorrent has always given; another client has no rule to quote.
func (s *server) labelRefusal(rtorrentText string) string {
	if s.isRtorrent() {
		return rtorrentText
	}
	return "That label can't be used."
}

// validateShow checks a followed show, judging its label by the client's rule.
// The refusal for a label is rtorrent's sentence for rtorrent.
func (s *server) validateShow(sp follow.Show) error {
	err := sp.ValidateWith(s.checkLabel)
	if errors.Is(err, follow.ErrLabel) {
		return errors.New(s.labelRefusal(err.Error()))
	}
	return err
}

// publicAddress drops what must not be shown from an address: user info, a
// query and a fragment.
func publicAddress(addr string) string {
	if !strings.Contains(addr, "://") {
		return addr
	}
	u, err := url.Parse(addr)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// autoManagement reads whether the client files new torrents by category on
// its own. ok is false when the client has no such setting or it can't be read.
func (s *server) autoManagement(ctx context.Context) (on, ok bool) {
	a, has := s.deps.Client.(client.AutoManager)
	if !has {
		return false, false
	}
	on, err := a.AutoManagementDefault(ctx)
	return on, err == nil
}
