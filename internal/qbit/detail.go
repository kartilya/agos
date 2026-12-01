package qbit

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"getagos.app/agos/internal/client"
)

// qBittorrent's file priorities; Agos has three, and writes 0, 1 or 6.
const (
	qSkip   = 0
	qNormal = 1
	qHigh   = 6
)

func hashQuery(hash string) url.Values { return url.Values{"hash": {strings.ToLower(hash)}} }

func decode(body []byte, v any, what string) error {
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("qbittorrent: the %s were not readable; is this a qBittorrent Web UI?", what)
	}
	return nil
}

func agosPriority(q int) int {
	switch {
	case q <= qSkip:
		return client.PrioritySkip
	case q >= qHigh:
		return client.PriorityHigh
	}
	return client.PriorityNormal
}

func qbitPriority(p int) (int, error) {
	switch p {
	case client.PrioritySkip:
		return qSkip, nil
	case client.PriorityNormal:
		return qNormal, nil
	case client.PriorityHigh:
		return qHigh, nil
	}
	return 0, fmt.Errorf("qbittorrent: %d is not a file priority", p)
}

// Files lists a torrent's files, in qBittorrent's order (the index the
// priority calls use).
func (c *Client) Files(ctx context.Context, hash string) ([]client.File, error) {
	body, err := c.get(ctx, "torrents/files", hashQuery(hash))
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Index    int     `json:"index"`
		Name     string  `json:"name"`
		Size     int64   `json:"size"`
		Progress float64 `json:"progress"`
		Priority int     `json:"priority"`
	}
	if err := decode(body, &rows, "file list"); err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Index < rows[j].Index })
	out := make([]client.File, len(rows))
	for i, r := range rows {
		f := client.File{Path: r.Name, Size: r.Size, Priority: agosPriority(r.Priority)}
		switch {
		case r.Progress >= 1:
			f.Done = r.Size
		case r.Progress > 0:
			f.Done = int64(float64(r.Size) * r.Progress)
		}
		out[i] = f
	}
	return out, nil
}

// SetFilePriorities gives the files at these places in the list Files returns
// one priority.
func (c *Client) SetFilePriorities(ctx context.Context, hash string, indexes []int, priority int) error {
	q, err := qbitPriority(priority)
	if err != nil {
		return err
	}
	if len(indexes) == 0 {
		return nil
	}
	ids := make([]string, len(indexes))
	for i, n := range indexes {
		ids[i] = strconv.Itoa(n)
	}
	f := hashQuery(hash)
	f.Set("id", strings.Join(ids, "|"))
	f.Set("priority", strconv.Itoa(q))
	_, err = c.post(ctx, "torrents/filePrio", f)
	return err
}

// SetAllFilePriorities gives every file of a torrent one priority.
func (c *Client) SetAllFilePriorities(ctx context.Context, hash string, priority int) error {
	if _, err := qbitPriority(priority); err != nil {
		return err
	}
	files, err := c.Files(ctx, hash)
	if err != nil {
		return err
	}
	ids := make([]int, len(files))
	for i := range ids {
		ids[i] = i
	}
	return c.SetFilePriorities(ctx, hash, ids, priority)
}

// Peers lists a torrent's connected peers, by address.
func (c *Client) Peers(ctx context.Context, hash string) ([]client.Peer, error) {
	q := hashQuery(hash)
	q.Set("rid", "0")
	body, err := c.get(ctx, "sync/torrentPeers", q)
	if err != nil {
		return nil, err
	}
	var res struct {
		Peers map[string]struct {
			Client   string  `json:"client"`
			DlSpeed  int64   `json:"dl_speed"`
			UpSpeed  int64   `json:"up_speed"`
			Progress float64 `json:"progress"`
			Flags    string  `json:"flags"`
		} `json:"peers"`
	}
	if err := decode(body, &res, "peer list"); err != nil {
		return nil, err
	}
	out := make([]client.Peer, 0, len(res.Peers))
	for addr, p := range res.Peers {
		out = append(out, client.Peer{
			Address: addr, Client: p.Client, DownRate: p.DlSpeed, UpRate: p.UpSpeed,
			Progress:  int(math.Round(p.Progress * 100)),
			Encrypted: strings.ContainsAny(p.Flags, "Ee"),
			Incoming:  strings.Contains(p.Flags, "I"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out, nil
}

// Trackers lists a torrent's trackers, without the DHT, PeX and LSD rows
// qBittorrent puts first. Each carries its own message. The address can hold
// a passkey, so it goes only to the caller.
func (c *Client) Trackers(ctx context.Context, hash string) ([]client.Tracker, error) {
	body, err := c.get(ctx, "torrents/trackers", hashQuery(hash))
	if err != nil {
		return nil, err
	}
	var rows []struct {
		URL     string `json:"url"`
		Status  int    `json:"status"` // 0 is disabled
		Seeds   int    `json:"num_seeds"`
		Leeches int    `json:"num_leeches"`
		Message string `json:"msg"`
	}
	if err := decode(body, &rows, "tracker list"); err != nil {
		return nil, err
	}
	out := make([]client.Tracker, 0, len(rows))
	for _, r := range rows {
		if strings.HasPrefix(r.URL, "** [") {
			continue
		}
		t := client.Tracker{URL: r.URL, Enabled: r.Status != 0, Message: r.Message}
		if r.Seeds > 0 {
			t.Seeders = r.Seeds
		}
		if r.Leeches > 0 {
			t.Leechers = r.Leeches
		}
		out = append(out, t)
	}
	return out, nil
}

// Info reads a torrent's comment, private flag, creation date and download
// total. qBittorrent before 5.0 does not say whether a torrent is private.
func (c *Client) Info(ctx context.Context, hash string) (client.Info, error) {
	body, err := c.get(ctx, "torrents/properties", hashQuery(hash))
	if err != nil {
		return client.Info{}, err
	}
	var p struct {
		Comment         string `json:"comment"`
		IsPrivate       bool   `json:"is_private"`
		CreationDate    int64  `json:"creation_date"`
		TotalDownloaded int64  `json:"total_downloaded"`
	}
	if err := decode(body, &p, "torrent properties"); err != nil {
		return client.Info{}, err
	}
	in := client.Info{Comment: strings.TrimSpace(p.Comment), Private: p.IsPrivate, Downloaded: p.TotalDownloaded}
	if p.CreationDate > 0 {
		in.Created = p.CreationDate
	}
	return in, nil
}

// AddTracker adds a tracker to a torrent.
func (c *Client) AddTracker(ctx context.Context, hash, trackerURL string) error {
	f := hashQuery(hash)
	f.Set("urls", trackerURL)
	_, err := c.post(ctx, "torrents/addTrackers", f)
	return err
}

// TorrentFile is the .torrent file qBittorrent keeps, from Web API 2.8.11.
func (c *Client) TorrentFile(ctx context.Context, hash string) ([]byte, error) {
	if !c.Capabilities().TorrentFile {
		return nil, fmt.Errorf("%w: this qBittorrent can't hand over .torrent files", client.ErrNoTorrentFile)
	}
	body, err := c.get(ctx, "torrents/export", hashQuery(hash))
	if err != nil {
		if httpStatus(err) == 409 { // the torrent has no metadata yet
			return nil, fmt.Errorf("%w: qBittorrent has no .torrent file for this torrent yet", client.ErrNoTorrentFile)
		}
		return nil, err
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("%w: qBittorrent sent an empty file", client.ErrNoTorrentFile)
	}
	return body, nil
}
