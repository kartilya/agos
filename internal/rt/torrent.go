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

// refusalStart is how a tracker's own answer about a torrent begins in
// rtorrent's message: the "failure reason" of its reply. Every other tracker
// message is the announce not getting through (libcurl's words, or a reply
// that is not a tracker's), which is not a fault of the torrent. Seen from
// rtorrent 0.15.5 and 0.16.28: "Timeout was reached", "Timed out", "Could not
// resolve host name", "Couldn't connect to server" (0.16 adds "v4 : "),
// "Failed sending data to the peer", and "Could not parse bencoded data" for
// a proxy's error page ("... | 502: Bad gateway"). On 2026-12-07 one tracker
// down behind its proxy left such messages on 5,860 torrents at once, each
// offered for removal; a list of known wordings missed three of them.
const refusalStart = "Failure reason"

// transientMessage reports whether msg only says a tracker was unreachable.
func transientMessage(msg string) bool {
	rest, ok := strings.CutPrefix(msg, "Tracker: [")
	if !ok {
		return false
	}
	// rtorrent 0.16 reports each address family: "v6 : … | v4 : …". One
	// refusal among them is the tracker's answer, whatever the other says.
	for part := range strings.SplitSeq(rest, "|") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(strings.TrimPrefix(part, "v4 : "), "v6 : ")
		if strings.HasPrefix(part, refusalStart) {
			return false
		}
	}
	return true
}
