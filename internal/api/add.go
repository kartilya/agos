package api

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"getagos.app/agos/internal/adder"
	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/torrentfile"
)

const (
	maxAddBody      = 512 << 20 // bytes of one add request
	maxTorrentBytes = adder.MaxTorrentBytes
	maxTextField    = 1 << 20
)

const (
	notTorrent = adder.NotTorrent
	tooLarge   = adder.TooLarge
)

type addResult struct {
	Name    string `json:"name"`
	Hash    string `json:"hash"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
}

// addItem is one file, link or magnet of a request, in the order received.
type addItem struct {
	addResult
	data   []byte // a torrent file's bytes
	magnet string // a magnet link
}

// fromFile reads a torrent file's bytes into an item.
func fromFile(c client.Client, name string, data []byte, bigger bool) addItem {
	it := addItem{addResult: addResult{Name: name}}
	if bigger {
		it.Outcome, it.Reason = "failed", adder.TooLargeText(c)
		return it
	}
	hash, torrentName, reason := adder.ParseFile(data)
	if reason != "" {
		it.Outcome, it.Reason = "failed", adder.ReasonFor(c, reason)
		return it
	}
	it.Hash, it.Name, it.data = hash, torrentName, data
	return it
}

// fromLink turns one line of the links field into an item. A link is named by
// its host until the file it leads to has been read.
func (s *server) fromLink(ctx context.Context, line string) addItem {
	fail := func(name, reason string) addItem {
		return addItem{addResult: addResult{Name: name, Outcome: "failed", Reason: reason}}
	}
	if strings.HasPrefix(strings.ToLower(line), "magnet:") {
		hash, err := torrentfile.ParseMagnet(line)
		if err != nil {
			return fail("Magnet link", "Not a valid magnet link")
		}
		name := torrentfile.MagnetName(line)
		if name == "" {
			name = "Magnet link"
		}
		return addItem{addResult: addResult{Name: name, Hash: hash}, magnet: line}
	}
	host := "Link"
	if u, err := url.Parse(line); err == nil && u.Host != "" {
		host = u.Host
	}
	data, name, hash, err := s.adder.Fetch(ctx, line)
	if err != nil {
		if err.Error() == adder.NotALink {
			return fail("Link", adder.NotALink)
		}
		return fail(host, err.Error())
	}
	return addItem{addResult: addResult{Name: name, Hash: hash}, data: data}
}

// readText reads a small text field.
func readText(p *multipart.Part) (string, error) {
	b, err := io.ReadAll(io.LimitReader(p, maxTextField+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxTextField {
		return "", errors.New("field too long")
	}
	return string(b), nil
}

// add takes any number of torrent files, links and magnets and queues each
// one for rtorrent. It answers with a result per item, in the order received.
// "added" means accepted and queued: the load happens in the queue, so nothing
// here waits on rtorrent.
func (s *server) add(w http.ResponseWriter, r *http.Request, _ auth.User) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAddBody)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "That request couldn't be read.")
		return
	}
	var (
		items []addItem
		label string
		start = true
	)
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			s.addReadError(w, err)
			return
		}
		switch p.FormName() {
		case "files":
			data, err := io.ReadAll(io.LimitReader(p, maxTorrentBytes+1))
			if err == nil && len(data) > maxTorrentBytes {
				_, err = io.Copy(io.Discard, p) // the rest is never kept
				data = nil
				items = append(items, fromFile(s.deps.Client, p.FileName(), nil, true))
			} else if err == nil {
				items = append(items, fromFile(s.deps.Client, p.FileName(), data, false))
			}
			if err != nil {
				s.addReadError(w, err)
				return
			}
		case "links":
			text, err := readText(p)
			if err != nil {
				s.addReadError(w, err)
				return
			}
			for _, line := range strings.Split(text, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					items = append(items, s.fromLink(r.Context(), line))
				}
			}
		case "label":
			if label, err = readText(p); err != nil {
				s.addReadError(w, err)
				return
			}
			label = strings.TrimSpace(label)
		case "start":
			v, err := readText(p)
			if err != nil {
				s.addReadError(w, err)
				return
			}
			switch strings.TrimSpace(v) {
			case "true", "":
				start = true
			case "false":
				start = false
			default:
				writeError(w, http.StatusBadRequest, "Start must be true or false.")
				return
			}
		}
	}
	if len(items) == 0 {
		writeError(w, http.StatusBadRequest, "Add at least one torrent file or link.")
		return
	}
	if err := s.checkLabel(label); err != nil {
		writeError(w, http.StatusBadRequest, s.labelRefusal("That label can't contain commas, semicolons, quotes, backslashes, braces or $."))
		return
	}

	s.queueAdds(items, start, label)
	results := make([]addResult, len(items))
	for i := range items {
		results[i] = items[i].addResult
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *server) addReadError(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, "That request is too large: 512 MB at most.")
		return
	}
	writeError(w, http.StatusBadRequest, "That request couldn't be read.")
}

// queueAdds sets each item's outcome and enqueues the ones to add.
func (s *server) queueAdds(items []addItem, start bool, label string) {
	for i := range items {
		it := &items[i]
		if it.Outcome == "failed" {
			continue
		}
		var r adder.Result
		if it.magnet != "" {
			r = s.adder.EnqueueMagnet(it.magnet, it.Name, it.Hash, start, label, label)
		} else {
			r = s.adder.Enqueue(it.data, it.Name, it.Hash, start, label, label)
		}
		it.Outcome, it.data = r.Outcome, nil
	}
}
