package api

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
)

// torrentFile sends the .torrent file rtorrent keeps for a torrent; see
// rt.Client.TorrentFile for when it can be read.
func (s *server) torrentFile(w http.ResponseWriter, r *http.Request, _ auth.User) {
	hash := r.PathValue("hash")
	t, ok := s.deps.Store.Get(hash)
	if !ok {
		writeError(w, http.StatusNotFound, "No torrent has that hash.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
	defer cancel()
	data, err := s.deps.Client.TorrentFile(ctx, hash)
	if err != nil {
		if errors.Is(err, client.ErrNoTorrentFile) {
			if s.isRtorrent() {
				writeError(w, http.StatusNotFound, "Agos can't read this torrent's .torrent file from rtorrent's session folder.")
			} else {
				writeError(w, http.StatusNotFound, "Agos couldn't get the .torrent file from "+s.clientName()+".")
			}
		} else if r.Context().Err() == nil {
			writeError(w, http.StatusServiceUnavailable, s.clientName()+" hasn't answered")
		}
		return
	}
	name := strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7f || strings.ContainsRune(`/\:*?"<>|`, c) {
			return '_'
		}
		return c
	}, t.Name)
	if name == "" {
		name = hash
	}
	w.Header().Set("Content-Type", "application/x-bittorrent")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".torrent"}))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data)
}
