package client

import (
	"errors"
	"fmt"
	"strings"
)

// Errors a caller outside a backend tells apart. A backend's own error matches
// one of these through errors.Is and keeps its own text.
var (
	ErrExists        = errors.New("client: destination already exists") // nothing was changed
	ErrCantTell      = errors.New("client: cannot tell")                // a question about a disk went unanswered
	ErrSessionSave   = errors.New("client: changed, but saving the session failed")
	ErrNoTorrentFile = errors.New("client: the .torrent file can't be read")
	ErrBadLabel      = errors.New("client: label cannot be used")
)

// StartingMessage is what a removal with data says until the client's default
// download folder is known.
const StartingMessage = "Agos hasn't finished starting; try again in a moment."

const (
	// TooLarge is the plain reason for a torrent file rtorrent can't be given.
	TooLarge = "Too large for rtorrent"

	// MaxTorrentBytes is the most of a file rtorrent's request limit is ever
	// raised for.
	MaxTorrentBytes = 128 << 20
	// LimitMargin is the room above a file's request when the limit is raised.
	LimitMargin = 1 << 20

	// envelopeAllowance covers the XML around a file in a load call: the method
	// name, the label and the extra commands.
	envelopeAllowance = 64 << 10
)

// RequestSize is how large the load call for an n-byte file is on the wire:
// XML-RPC sends the file as base64, 4/3 its size, inside an XML envelope.
func RequestSize(n int64) int64 { return 4*((n+2)/3) + envelopeAllowance }

// NeededLimit is the request size limit to set for an n-byte file: the
// request and a margin.
func NeededLimit(n int64) int64 { return RequestSize(n) + LimitMargin }

// BadLabelRune is the first character a label can't have, if any: rtorrent
// splits an unquoted value at a space and at a comma, and drops leading
// blanks. Inside quotes the list and statement separators and braces and $ are
// literal on 0.15.5 and 0.16.28, but this still refuses them, along with
// quotes, the escape character and any control character: Settings uses the
// same rule for the mover's labels, and a smaller set is easier to keep
// correct.
func BadLabelRune(label string) (rune, bool) {
	for _, r := range label {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`,;"\{}$`, r) {
			return r, true
		}
	}
	return 0, false
}

// CheckLabel reports whether a label can go into rtorrent's load command. The
// error matches ErrBadLabel.
func CheckLabel(label string) error {
	if r, bad := BadLabelRune(label); bad {
		return fmt.Errorf("%w: %q contains %q; add the torrent without it and use SetLabel",
			ErrBadLabel, label, r)
	}
	return nil
}
