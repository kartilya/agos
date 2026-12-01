package api

import (
	"errors"
	"net/http"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/mover"
)

type moverPreview struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

type moverBody struct {
	Enabled   bool              `json:"enabled"`
	Base      string            `json:"base"`
	Overrides map[string]string `json:"overrides"`
	// Ready is false until Agos knows rtorrent's download folder; the preview
	// is empty until then.
	Ready   bool         `json:"ready"`
	Preview moverPreview `json:"preview"`
	// Revision names these settings; a save sends it back (see putMover).
	Revision int64 `json:"revision"`
}

func (s *server) moverBody() moverBody {
	m := s.deps.Mover
	rev := m.Revision() // read first: a save landing meanwhile makes it stale, never the other way round
	cur := m.Settings()
	n, b, ready := m.PreviewWith(cur)
	return moverBody{Enabled: cur.Enabled, Base: cur.Base, Overrides: cur.Overrides, Ready: ready, Preview: moverPreview{n, b}, Revision: rev}
}

// staleMessage answers a save built from settings that have changed since.
const staleMessage = "The mover's settings were changed since this page loaded them. Check them and save again."

func (s *server) writeStale(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]any{"error": staleMessage, "stale": true, "current": s.moverBody()})
}

// getMover reports the mover's settings and what switching it on would move.
func (s *server) getMover(w http.ResponseWriter, _ *http.Request, _ auth.User) {
	writeJSON(w, http.StatusOK, s.moverBody())
}

type putMoverRequest struct {
	// Enabled is optional: absent means leave the switch as it is, so a folder
	// save can never turn the mover on or off by carrying a stale value.
	Enabled   *bool             `json:"enabled"`
	Base      string            `json:"base"`
	Overrides map[string]string `json:"overrides"`
	// ConfirmCount is the number of torrents the user saw in the preview.
	// Switching on needs it to equal the count now.
	ConfirmCount *int `json:"confirmCount"`
	// Revision is the one the GET (or the last save) answered with: the
	// settings the request was built from.
	Revision *int64 `json:"revision"`
}

// putMover saves the mover's settings. A save built from settings that have
// changed since is refused with 409, stale and the current settings, and
// changes nothing. Switching on is refused with 409 and the current count
// unless confirmCount matches, so the user has seen what will move.
func (s *server) putMover(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req putMoverRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Revision == nil {
		writeError(w, http.StatusBadRequest, "Reload the page and save again.")
		return
	}
	m := s.deps.Mover
	ns, err := mover.Normalize(req.Base, req.Overrides)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if *req.Revision != m.Revision() {
		s.writeStale(w)
		return
	}
	cur := m.Settings()
	turningOn := req.Enabled != nil && *req.Enabled && !cur.Enabled
	if turningOn {
		n, nb, ready := m.PreviewWith(ns)
		if !ready {
			writeError(w, http.StatusServiceUnavailable, startingMessage)
			return
		}
		if req.ConfirmCount == nil || *req.ConfirmCount != n {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "The number of torrents that would move has changed. Check the list and confirm again.",
				"count": n,
				"bytes": nb, // for the folders in this request, so the dialog can show what it would send
			})
			return
		}
	}
	// Checked again inside Update, as one step with the change: a save can
	// land between the check above and this one.
	err = m.Update(*req.Revision, func() error {
		if err := m.Configure(ns.Base, ns.Overrides); err != nil {
			return err
		}
		switch {
		case turningOn:
			return m.Enable()
		case req.Enabled != nil && !*req.Enabled && cur.Enabled:
			return m.Disable()
		}
		return nil
	})
	if errors.Is(err, mover.ErrStale) {
		s.writeStale(w)
		return
	}
	if err != nil {
		s.log().Error("saving the mover settings", "err", err)
		writeError(w, http.StatusInternalServerError, "Agos couldn't save the settings.")
		return
	}
	writeJSON(w, http.StatusOK, s.moverBody())
}
