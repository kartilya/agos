// Package rt is the typed client for rtorrent.
package rt

import (
	"strings"

	"getagos.app/agos/internal/client"
)

// DeriveStatus works out the status from rtorrent's flags; first match wins.
func DeriveStatus(t client.Torrent) client.Status {
	switch {
	case t.Hashing:
		return client.StatusChecking
	case t.Message != "" && !transientMessage(t.Message):
		return client.StatusError
	case t.Active && !t.Complete:
		return client.StatusDownloading
	case t.Active && t.Complete:
		return client.StatusSeeding
	}
	return client.StatusStopped
}

// transientMessages are the starts of tracker messages that say the tracker
// could not be reached, which is not a fault of the torrent. The first two are
// libcurl's own wording for a timeout and a failed lookup; the others were
// seen from rtorrent 0.15.5 and 0.16.28 against a tracker that refused the
// connection ("Tracker: [Couldn't connect to server]"; 0.16 adds "v4 : ").
// The last two were seen from 0.15.5 on 2026-12-07 while a tracker was down
// behind its proxy: "Timed out" for an announce that got no answer, and
// "Could not parse bencoded data" for the proxy's error page ("... | 502:
// Bad gateway"). They stood on 5,860 torrents at once, each offered for
// removal.
var transientMessages = []string{"Timeout", "Timed out", "Could not resolve", "Couldn't resolve", "Couldn't connect", "Could not parse bencoded data"}

// transientMessage reports whether msg only says a tracker was unreachable.
func transientMessage(msg string) bool {
	rest, ok := strings.CutPrefix(msg, "Tracker: [")
	if !ok {
		return false
	}
	rest = strings.TrimPrefix(strings.TrimPrefix(rest, "v4 : "), "v6 : ")
	for _, p := range transientMessages {
		if strings.HasPrefix(rest, p) {
			return true
		}
	}
	return false
}
