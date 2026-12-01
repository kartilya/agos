package api

import (
	"context"
	"errors"
	"net/http"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/scgi"
)

type detailFunc func(r *http.Request, hash string) (any, error)

// detail serves a torrent's files, peers or trackers. These three are the
// only handlers that call rtorrent directly, so each has its own timeout.
func (s *server) detail(pick func(client.Client) detailFunc) func(http.ResponseWriter, *http.Request, auth.User) {
	fetch := pick(s.deps.Client)
	return func(w http.ResponseWriter, r *http.Request, _ auth.User) {
		hash := r.PathValue("hash")
		if _, ok := s.deps.Store.Get(hash); !ok {
			writeError(w, http.StatusNotFound, "No torrent has that hash.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
		defer cancel()
		out, err := fetch(r.WithContext(ctx), hash)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, out)
		case errors.Is(err, scgi.ErrTimeout) || errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusServiceUnavailable, "rtorrent hasn't answered")
		case r.Context().Err() != nil:
			// The browser went away; there is nobody to answer.
		default:
			s.log().Warn("rtorrent could not give a torrent's detail", "hash", hash, "err", err)
			writeError(w, http.StatusBadGateway, "rtorrent couldn't give that list.")
		}
	}
}
