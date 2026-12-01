// Package torrentfile reads just enough of a .torrent file or a magnet link to
// tell which torrent it is: its info hash and its name.
package torrentfile

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

const maxDepth = 64

var errBad = errors.New("torrentfile: not a torrent file")

// InfoHash returns the upper-case hex SHA-1 of the file's raw info
// dictionary, and the torrent's name from it. It hashes the bytes as they
// are in the file, never a re-encoding of them.
func InfoHash(data []byte) (hash, name string, err error) {
	if len(data) == 0 || data[0] != 'd' {
		return "", "", errBad
	}
	pos := 1
	var info []byte
	for {
		if pos >= len(data) {
			return "", "", errBad
		}
		if data[pos] == 'e' {
			pos++
			break
		}
		key, next, err := readString(data, pos)
		if err != nil {
			return "", "", err
		}
		end, err := skip(data, next, 0)
		if err != nil {
			return "", "", err
		}
		if string(key) == "info" {
			info = data[next:end]
		}
		pos = end
	}
	if pos != len(data) || info == nil || info[0] != 'd' {
		return "", "", errBad
	}
	name, ok := stringField(info, "name")
	if !ok || name == "" {
		return "", "", errBad
	}
	sum := sha1.Sum(info)
	return strings.ToUpper(hex.EncodeToString(sum[:])), name, nil
}

// HasTracker reports whether a torrent file names a tracker: a non-empty
// "announce" or an "announce-list" with at least one entry. rtorrent 0.15.5
// silently drops a torrent that names none. It is false for data that is not
// a torrent file.
func HasTracker(data []byte) bool {
	if len(data) == 0 || data[0] != 'd' {
		return false
	}
	pos := 1
	for pos < len(data) && data[pos] != 'e' {
		key, next, err := readString(data, pos)
		if err != nil {
			return false
		}
		end, err := skip(data, next, 0)
		if err != nil {
			return false
		}
		switch string(key) {
		case "announce":
			if v, _, err := readString(data, next); err == nil && len(v) > 0 {
				return true
			}
		case "announce-list":
			// "ll" then at least one string: an empty list is "le", a list of
			// empty lists "llee".
			if end-next > 4 && data[next] == 'l' && data[next+1] == 'l' && data[next+2] >= '0' && data[next+2] <= '9' {
				return true
			}
		}
		pos = end
	}
	return false
}

// stringField returns the string value of key in the bencoded dictionary d,
// which skip has already checked.
func stringField(d []byte, key string) (string, bool) {
	pos := 1
	for d[pos] != 'e' {
		k, next, _ := readString(d, pos)
		end, _ := skip(d, next, 0)
		if string(k) == key {
			if d[next] < '0' || d[next] > '9' {
				return "", false
			}
			v, _, err := readString(d, next)
			return string(v), err == nil
		}
		pos = end
	}
	return "", false
}

// readString reads "<length>:<bytes>" at pos.
func readString(d []byte, pos int) (s []byte, next int, err error) {
	i := pos
	for i < len(d) && d[i] >= '0' && d[i] <= '9' {
		i++
	}
	if i == pos || i >= len(d) || d[i] != ':' || i-pos > 9 {
		return nil, 0, errBad
	}
	n, _ := strconv.Atoi(string(d[pos:i]))
	start := i + 1
	if n > len(d)-start {
		return nil, 0, errBad
	}
	return d[start : start+n], start + n, nil
}

// skip returns the position just after the bencoded value at pos.
func skip(d []byte, pos, depth int) (int, error) {
	if depth > maxDepth || pos >= len(d) {
		return 0, errBad
	}
	switch c := d[pos]; {
	case c >= '0' && c <= '9':
		_, next, err := readString(d, pos)
		return next, err
	case c == 'i':
		i := pos + 1
		if i < len(d) && d[i] == '-' {
			i++
		}
		start := i
		for i < len(d) && d[i] >= '0' && d[i] <= '9' {
			i++
		}
		if i == start || i >= len(d) || d[i] != 'e' {
			return 0, errBad
		}
		return i + 1, nil
	case c == 'l':
		pos++
		for {
			if pos >= len(d) {
				return 0, errBad
			}
			if d[pos] == 'e' {
				return pos + 1, nil
			}
			next, err := skip(d, pos, depth+1)
			if err != nil {
				return 0, err
			}
			pos = next
		}
	case c == 'd':
		pos++
		for {
			if pos >= len(d) {
				return 0, errBad
			}
			if d[pos] == 'e' {
				return pos + 1, nil
			}
			_, next, err := readString(d, pos)
			if err != nil {
				return 0, err
			}
			if pos, err = skip(d, next, depth+1); err != nil {
				return 0, err
			}
		}
	}
	return 0, errBad
}

// ParseMagnet returns the upper-case hex info hash of a magnet link. The hash
// may be 40 hex digits or 32 base32 characters.
func ParseMagnet(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "magnet" {
		return "", errors.New("torrentfile: not a magnet link")
	}
	for _, xt := range u.Query()["xt"] {
		btih, ok := strings.CutPrefix(strings.ToLower(xt), "urn:btih:")
		if !ok {
			continue
		}
		switch len(btih) {
		case 40:
			if raw, err := hex.DecodeString(btih); err == nil {
				return strings.ToUpper(hex.EncodeToString(raw)), nil
			}
		case 32:
			if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(btih)); err == nil {
				return strings.ToUpper(hex.EncodeToString(raw)), nil
			}
		}
	}
	return "", errors.New("torrentfile: the magnet link has no info hash")
}

// MagnetName is the link's display name (dn), or "" if it has none.
func MagnetName(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	return u.Query().Get("dn")
}

// MagnetHasTracker reports whether the link names a tracker (a tr or tr.N
// parameter with a value).
func MagnetHasTracker(uri string) bool {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "magnet" {
		return false
	}
	for k, vs := range u.Query() {
		if k != "tr" && !strings.HasPrefix(k, "tr.") {
			continue
		}
		for _, v := range vs {
			if v != "" {
				return true
			}
		}
	}
	return false
}
