// Package mover moves finished downloads into folders named after their
// labels. It is the one part of Agos that moves a user's data, so it is
// built around three promises: nothing is ever overwritten, the only thing it
// deletes is the original of a copy it has checked (cp exited 0, and the copy
// has the same number of files and the same total of bytes as the original;
// the contents are not compared), and every step can safely be run again from
// the top after a timeout.
package mover

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"getagos.app/agos/internal/client"
)

// stagingPrefix names the hidden folder a cross-disk copy is made in, next to
// its destination: <dest>/.agos-moving-<hash>.
const stagingPrefix = ".agos-moving-"

// Settings say whether and where finished downloads move.
type Settings struct {
	Enabled bool `json:"enabled"`
	// Base holds one folder per label: <Base>/<label>.
	Base string `json:"base"`
	// Overrides name another folder, by label, in place of <Base>/<label>.
	Overrides map[string]string `json:"overrides"`
}

// cleanAbs cleans an absolute path; ok is false for anything else, and for "/".
func cleanAbs(p string) (string, bool) {
	if !path.IsAbs(p) || strings.ContainsRune(p, 0) {
		return "", false
	}
	p = path.Clean(p)
	return p, p != "/"
}

// contains reports whether b is a, or lies inside a, comparing whole path
// components.
func contains(a, b string) bool {
	a, b = path.Clean(a), path.Clean(b)
	return a == b || strings.HasPrefix(b, strings.TrimSuffix(a, "/")+"/")
}

// Destination is the folder a torrent with this label moves to. ok is false,
// with a reason in plain words, when the label can't name a folder or the
// settings don't give one.
func Destination(label string, s Settings) (dir string, ok bool, reason string) {
	l := strings.TrimSpace(label)
	switch {
	case l == "":
		return "", false, "The torrent has no label."
	case l == "." || l == "..":
		return "", false, "The label " + quoteLabel(l) + " can't be used as a folder name."
	case strings.ContainsAny(l, "/\\\x00"):
		return "", false, "The label " + quoteLabel(l) + " has a slash in it, so it can't be used as a folder name."
	case strings.HasPrefix(l, stagingPrefix):
		return "", false, "The label " + quoteLabel(l) + " is reserved."
	}
	if o, has := s.Overrides[l]; has {
		d, ok := cleanAbs(o)
		if !ok {
			return "", false, "The folder chosen for the label " + quoteLabel(l) + " isn't a full path."
		}
		return d, true, ""
	}
	base, ok := cleanAbs(s.Base)
	if !ok {
		return "", false, "Choose the folder that finished downloads move into."
	}
	d := path.Join(base, l)
	if d == base || !contains(base, d) {
		return "", false, "The label " + quoteLabel(l) + " doesn't stay inside the folder for moved downloads."
	}
	return d, true, ""
}

func quoteLabel(l string) string {
	if len(l) > 40 {
		l = l[:40] + "..."
	}
	return "\"" + strings.Map(func(r rune) rune {
		if r < 0x20 {
			return -1
		}
		return r
	}, l) + "\""
}

// Eligible reports whether the mover should move this torrent by itself: it
// is switched on, the torrent is finished and not being checked, it sits in
// the download folder, and its label names a folder other than where it is.
func Eligible(t client.Torrent, downloadDir string, s Settings) bool {
	if !s.Enabled || !t.Complete || t.Hashing || downloadDir == "" {
		return false
	}
	parent := path.Clean(t.ParentDir())
	if parent != path.Clean(downloadDir) {
		return false
	}
	if p := t.DataPath(); p != "" && path.Base(p) != t.Name {
		return false // a renamed folder: Plan refuses it
	}
	dest, ok, _ := Destination(t.Label, s)
	return ok && dest != parent
}

// Normalize checks the base folder and the overrides and returns them cleaned.
// An empty base means none is chosen yet. Both must be full paths, and an
// override's label must be usable as a label (see Destination).
func Normalize(base string, overrides map[string]string) (Settings, error) {
	s := Settings{Overrides: map[string]string{}}
	if base != "" {
		b, ok := cleanAbs(base)
		if !ok {
			return s, errors.New("The folder for moved downloads must be a full path, such as /data/media.")
		}
		s.Base = b
	}
	for label, dir := range overrides {
		l := strings.TrimSpace(label)
		if _, ok, why := Destination(l, Settings{Base: "/x"}); !ok {
			return s, errors.New(why)
		}
		d, ok := cleanAbs(dir)
		if !ok {
			return s, fmt.Errorf("The folder for the label %s must be a full path.", quoteLabel(l))
		}
		s.Overrides[l] = d
	}
	return s, nil
}
