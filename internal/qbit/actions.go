package qbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"getagos.app/agos/internal/client"
)

// stopStartAPI is the first Web API with torrents/stop and torrents/start;
// before it the calls are pause and resume.
var stopStartAPI = [3]int{2, 11, 0}

// userError is an error whose text is fit for the person to read. It can also
// match one neutral error.
type userError struct {
	text string
	is   error
}

func (e *userError) Error() string    { return e.text }
func (e *userError) UserText() string { return e.text }
func (e *userError) Unwrap() error    { return e.is }

// hashForm is the form every per-torrent action sends: the hash, lower case.
func hashForm(hash string) url.Values {
	return url.Values{"hashes": {strings.ToLower(hash)}}
}

func (c *Client) versionKnown() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.version != [3]int{}
}

// hasStopStart says whether qBittorrent speaks stop and start (Web API 2.11).
// It first learns the version if this session has not read it yet.
func (c *Client) hasStopStart(ctx context.Context) bool {
	_ = c.ensureVersion(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	return !older(c.version, stopStartAPI)
}

// Start starts a torrent.
func (c *Client) Start(ctx context.Context, hash string) error {
	api := "torrents/resume"
	if c.hasStopStart(ctx) {
		api = "torrents/start"
	}
	_, err := c.post(ctx, api, hashForm(hash))
	return err
}

// Stop stops a torrent.
func (c *Client) Stop(ctx context.Context, hash string) error {
	api := "torrents/pause"
	if c.hasStopStart(ctx) {
		api = "torrents/stop"
	}
	_, err := c.post(ctx, api, hashForm(hash))
	return err
}

// Recheck makes qBittorrent hash-check a torrent's data.
func (c *Client) Recheck(ctx context.Context, hash string) error {
	_, err := c.post(ctx, "torrents/recheck", hashForm(hash))
	return err
}

// Announce asks a torrent's trackers again now.
func (c *Client) Announce(ctx context.Context, hash string) error {
	_, err := c.post(ctx, "torrents/reannounce", hashForm(hash))
	return err
}

// SetLabel sets a torrent's category, making the category first if it does not
// exist. An empty label clears it.
func (c *Client) SetLabel(ctx context.Context, hash, label string) error {
	if label != "" {
		if err := c.ensureCategory(ctx, label); err != nil {
			return err
		}
	}
	f := hashForm(hash)
	f.Set("category", label)
	if _, err := c.post(ctx, "torrents/setCategory", f); err != nil {
		if httpStatus(err) == http.StatusConflict {
			return badCategory()
		}
		return err
	}
	return nil
}

func badCategory() error {
	return &userError{
		text: "qBittorrent can't use this as a category name.",
		is:   client.ErrBadLabel,
	}
}

// ensureCategory makes the category with no save path of its own. qBittorrent
// answers 409 when it exists already, which is what is wanted; it answers the
// same for a name it refuses, and then the call that uses the name fails.
func (c *Client) ensureCategory(ctx context.Context, label string) error {
	if err := c.CheckLabel(label); err != nil {
		return badCategory()
	}
	_, err := c.post(ctx, "torrents/createCategory", url.Values{"category": {label}, "savePath": {""}})
	if err != nil && httpStatus(err) != http.StatusConflict {
		return err
	}
	return nil
}

// Remove deletes a torrent from qBittorrent, and its files with it if withData
// is set. qBittorrent deletes only the torrent's own files. It answers 200 for
// a hash it does not know, so the torrent is looked up first.
func (c *Client) Remove(ctx context.Context, hash string, withData bool) error {
	rows, err := c.info(ctx, []string{hash})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return fmt.Errorf("%w: qBittorrent has no such torrent", client.ErrNotFound)
	}
	f := hashForm(hash)
	f.Set("deleteFiles", strconv.FormatBool(withData))
	_, err = c.post(ctx, "torrents/delete", f)
	return err
}

// SpeedLimits are qBittorrent's global limits in KB a second; 0 is no limit.
// A limit under 1 KB reads as 1, so it is never mistaken for none.
func (c *Client) SpeedLimits(ctx context.Context) (downKB, upKB int64, err error) {
	read := func(api string) (int64, error) {
		body, err := c.get(ctx, api, nil)
		if err != nil {
			return 0, err
		}
		n, err := strconv.ParseInt(strings.TrimSpace(string(body)), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("qbittorrent: %s was not a number", api)
		}
		if n <= 0 {
			return 0, nil
		}
		return (n + 1023) / 1024, nil
	}
	if downKB, err = read("transfer/downloadLimit"); err != nil {
		return 0, 0, err
	}
	if upKB, err = read("transfer/uploadLimit"); err != nil {
		return 0, 0, err
	}
	return downKB, upKB, nil
}

// SetSpeedLimits sets both global limits, in KB a second; 0 is no limit.
func (c *Client) SetSpeedLimits(ctx context.Context, downKB, upKB int64) error {
	if downKB < 0 || upKB < 0 {
		return errors.New("qbittorrent: a speed limit can't be negative")
	}
	if _, err := c.post(ctx, "transfer/setDownloadLimit", url.Values{"limit": {strconv.FormatInt(downKB*1024, 10)}}); err != nil {
		return err
	}
	_, err := c.post(ctx, "transfer/setUploadLimit", url.Values{"limit": {strconv.FormatInt(upKB*1024, 10)}})
	return err
}

var _ client.AutoManager = (*Client)(nil)

// AutoManagementDefault reports whether qBittorrent files new torrents by
// category on its own (its "automatic torrent management" default).
func (c *Client) AutoManagementDefault(ctx context.Context) (bool, error) {
	body, err := c.get(ctx, "app/preferences", nil)
	if err != nil {
		return false, err
	}
	var p struct {
		AutoTMM bool `json:"auto_tmm_enabled"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return false, errors.New("qbittorrent: the preferences were not readable")
	}
	return p.AutoTMM, nil
}
