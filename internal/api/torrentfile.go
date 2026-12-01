package api

import (
	"context"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"getagos.app/agos/internal/auth"
)

// maxTorrentFile is far above any real .torrent file.
const maxTorrentFile = 64 << 20

// torrentFile sends the .torrent file rtorrent keeps for a torrent. Agos
// reads it from disk, so it works only where Agos can see rtorrent's session
// folder. The file is served only when it is named after the hash: rtorrent
// says where the file is, and nothing else it could name is sent.
func (s *server) torrentFile(w http.ResponseWriter, r *http.Request, _ auth.User) {
	hash := r.PathValue("hash")
	t, ok := s.deps.Store.Get(hash)
	if !ok {
		writeError(w, http.StatusNotFound, "No torrent has that hash.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
	defer cancel()
	path, err := s.deps.RT.TorrentFile(ctx, hash)
	if err != nil {
		if r.Context().Err() == nil {
			writeError(w, http.StatusServiceUnavailable, "rtorrent hasn't answered")
		}
		return
	}
	const missing = "Agos can't read this torrent's .torrent file from rtorrent's session folder."
	if !strings.EqualFold(filepath.Base(path), hash+".torrent") {
		writeError(w, http.StatusNotFound, missing)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, missing)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxTorrentFile {
		writeError(w, http.StatusNotFound, missing)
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
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	w.Header().Set("Cache-Control", "no-store")
	io.Copy(w, io.LimitReader(f, st.Size()))
}
