package qbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"getagos.app/agos/internal/client"
)

// row is the part of a torrents/info entry Agos reads.
type row struct {
	Hash         string  `json:"hash"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	Category     string  `json:"category"`
	Tags         string  `json:"tags"`
	SavePath     string  `json:"save_path"`
	Size         int64   `json:"size"`
	Progress     float64 `json:"progress"`
	Completed    int64   `json:"completed"`
	Uploaded     int64   `json:"uploaded"`
	Upspeed      int64   `json:"upspeed"`
	Dlspeed      int64   `json:"dlspeed"`
	Ratio        float64 `json:"ratio"`
	AddedOn      int64   `json:"added_on"`
	CompletionOn int64   `json:"completion_on"`
	NumLeechs    int     `json:"num_leechs"`
	NumSeeds     int     `json:"num_seeds"`
	Tracker      string  `json:"tracker"`
}

// List is every torrent, in full.
func (c *Client) List(ctx context.Context) ([]client.Torrent, error) {
	if err := c.ensureVersion(ctx); err != nil {
		return nil, err
	}
	rows, err := c.info(ctx, nil)
	if err != nil {
		return nil, err
	}
	// The call may have signed in again; that is a new session.
	if err := c.ensureVersion(ctx); err != nil {
		return nil, err
	}
	out := make([]client.Torrent, len(rows))
	for i := range rows {
		out[i] = c.torrentOf(&rows[i])
	}
	return out, nil
}

// TrackerHosts maps each given hash to the host of its tracker. A torrent
// with no tracker, or one that is gone, is left out. Only hosts leave this
// package: a tracker's address can hold a passkey.
func (c *Client) TrackerHosts(ctx context.Context, hashes []string) (map[string]string, error) {
	out := make(map[string]string, len(hashes))
	if len(hashes) == 0 {
		return out, nil
	}
	rows, err := c.info(ctx, hashes)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		h := trackerHost(rows[i].Tracker)
		if h == "" {
			// qBittorrent 4.6.7 leaves "tracker" empty until a tracker has
			// answered, where 5.3.1 names the first one at once. Ask for the
			// torrent's own list. This costs one request per such torrent, so
			// callers ask only for hashes whose host they do not know.
			var ferr error
			if h, ferr = c.firstTrackerHost(ctx, rows[i].Hash); ferr != nil {
				// A dead connection or a done context ends the call. Any
				// other failure skips this torrent: its hash is absent from
				// the result, so it is asked again later. Nothing here logs
				// a tracker address.
				if ctx.Err() != nil || errors.Is(ferr, client.ErrUnavailable) || errors.Is(ferr, client.ErrSignInRefused) {
					return nil, ferr
				}
				continue
			}
		}
		if h != "" {
			out[strings.ToUpper(rows[i].Hash)] = h
		}
	}
	return out, nil
}

// firstTrackerHost is the host of the first real tracker a torrent has, "" if
// there is none or the torrent is gone.
func (c *Client) firstTrackerHost(ctx context.Context, hash string) (string, error) {
	trackers, err := c.Trackers(ctx, hash)
	if errors.Is(err, client.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, t := range trackers {
		if h := trackerHost(t.URL); h != "" {
			return h, nil
		}
	}
	return "", nil
}

// info calls torrents/info. A list of hashes goes in a POST body, since six
// thousand of them would not fit in an address.
func (c *Client) info(ctx context.Context, hashes []string) ([]row, error) {
	var body []byte
	var err error
	if len(hashes) == 0 {
		body, err = c.get(ctx, "torrents/info", nil)
	} else {
		low := make([]string, len(hashes))
		for i, h := range hashes {
			low[i] = strings.ToLower(h)
		}
		body, err = c.post(ctx, "torrents/info", url.Values{"hashes": {strings.Join(low, "|")}})
	}
	if err != nil {
		return nil, err
	}
	var rows []row
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("qbittorrent: the torrent list was not readable; is this a qBittorrent Web UI?")
	}
	return rows, nil
}

func (c *Client) torrentOf(r *row) client.Torrent {
	st := r.State
	status := statusOf(st, r.Progress)
	if !knownState(st) {
		c.noteUnknown(st)
	}
	t := client.Torrent{
		Hash:     strings.ToUpper(r.Hash),
		Name:     r.Name,
		Label:    r.Category,
		Dir:      r.SavePath,
		Size:     r.Size,
		Done:     r.Completed,
		UpTotal:  r.Uploaded,
		UpRate:   r.Upspeed,
		DownRate: r.Dlspeed,
		Added:    r.AddedOn,
		Peers:    r.NumLeechs + r.NumSeeds,
		Seeds:    r.NumSeeds,
		Complete: r.Progress >= 1,
		Active:   status == client.StatusDownloading || status == client.StatusSeeding,
		Hashing:  status == client.StatusChecking,
		Status:   status,
		Tracker:  trackerHost(r.Tracker),
	}
	if r.Ratio > 0 { // -1 is "infinite"
		t.Ratio = r.Ratio
	}
	if r.CompletionOn > 0 {
		t.Finished = r.CompletionOn
	}
	return t
}

var states = map[string]client.Status{
	"downloading": client.StatusDownloading, "stalledDL": client.StatusDownloading,
	"metaDL": client.StatusDownloading, "forcedMetaDL": client.StatusDownloading,
	"forcedDL": client.StatusDownloading, "queuedDL": client.StatusDownloading,
	"allocating": client.StatusDownloading,

	"uploading": client.StatusSeeding, "stalledUP": client.StatusSeeding,
	"forcedUP": client.StatusSeeding, "queuedUP": client.StatusSeeding,

	"pausedDL": client.StatusStopped, "pausedUP": client.StatusStopped,
	"stoppedDL": client.StatusStopped, "stoppedUP": client.StatusStopped,

	"checkingDL": client.StatusChecking, "checkingUP": client.StatusChecking,
	"checkingResumeData": client.StatusChecking,

	"error": client.StatusError, "missingFiles": client.StatusError,

	"moving": client.StatusMoving,
}

func knownState(state string) bool { _, ok := states[state]; return ok }

// statusOf maps qBittorrent's state to Agos's. A state it has not heard of is
// downloading while the torrent is unfinished, and seeding after.
func statusOf(state string, progress float64) client.Status {
	if s, ok := states[state]; ok {
		return s
	}
	if progress < 1 {
		return client.StatusDownloading
	}
	return client.StatusSeeding
}

var unknownSeen sync.Map

// noteUnknown logs a state name the first time it is seen.
func (c *Client) noteUnknown(state string) {
	if _, dup := unknownSeen.LoadOrStore(state, true); !dup {
		c.log.Warn("qbittorrent reported a state Agos does not know", "state", state)
	}
}

// trackerHost is the host name in a tracker's address, lower case and
// without a port; "" if there is none.
func trackerHost(addr string) string {
	u, err := url.Parse(strings.TrimSpace(addr))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
