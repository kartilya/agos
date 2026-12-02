package qbit

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"

	"getagos.app/agos/internal/client"
)

var (
	_ client.Client        = (*Client)(nil)
	_ client.SignInRetrier = (*Client)(nil)
)

// agosTag marks what Agos added. It is for the person looking at qBittorrent;
// nothing in Agos reads it back.
const agosTag = "agos"

// Present reports whether qBittorrent holds the hash, changing nothing.
func (c *Client) Present(ctx context.Context, hash string) (bool, error) {
	rows, err := c.info(ctx, []string{hash})
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// AddFile uploads a torrent file. The hash is not needed: qBittorrent reads it
// from the file.
func (c *Client) AddFile(ctx context.Context, data []byte, _ string, o client.AddOptions) error {
	if len(data) == 0 {
		return errors.New("qbittorrent: empty torrent file")
	}
	return c.add(ctx, data, "", o)
}

// AddMagnet adds a magnet link.
func (c *Client) AddMagnet(ctx context.Context, uri, _ string, o client.AddOptions) error {
	if uri == "" {
		return errors.New("qbittorrent: empty uri")
	}
	return c.add(ctx, nil, uri, o)
}

// add sends torrents/add as a multipart form. It never puts the file, the
// magnet link or a tracker address in an error: they can hold a passkey.
func (c *Client) add(ctx context.Context, file []byte, magnet string, o client.AddOptions) error {
	if o.Label != "" {
		if err := c.ensureCategory(ctx, o.Label); err != nil {
			return err
		}
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	field := func(name, value string) {
		_ = w.WriteField(name, value)
	}
	if magnet != "" {
		field("urls", magnet)
	} else {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", `form-data; name="torrents"; filename="agos.torrent"`)
		h.Set("Content-Type", "application/x-bittorrent")
		part, err := w.CreatePart(h)
		if err != nil {
			return err
		}
		_, _ = part.Write(file)
	}
	if o.Label != "" {
		field("category", o.Label)
	}
	// Say so both ways, so qBittorrent's own "add paused" setting never decides.
	// Each version reads the field it knows. If the version is still unknown
	// after trying to read it, send both: each ignores the one it lacks.
	modern := c.hasStopStart(ctx)
	if !c.versionKnown() || !modern {
		field("paused", strconv.FormatBool(!o.Start))
	}
	if !c.versionKnown() || modern {
		field("stopped", strconv.FormatBool(!o.Start))
	}
	if err := w.Close(); err != nil {
		return err
	}
	body, err := c.callBody(ctx, http.MethodPost, "torrents/add", w.FormDataContentType(), buf.Bytes())
	if err != nil {
		if httpStatus(err) == http.StatusUnsupportedMediaType {
			return notAccepted()
		}
		return err
	}
	if strings.TrimSpace(string(body)) == "Fails." {
		return notAccepted()
	}
	return nil
}

func notAccepted() error {
	return &userError{text: "qBittorrent did not accept this torrent."}
}

// ConfirmAdded says whether qBittorrent holds the torrent, and makes sure it
// has the label. It also tags the torrent for the person's benefit; that is
// best effort and never fails the add.
func (c *Client) ConfirmAdded(ctx context.Context, hash, label string) (bool, error) {
	rows, err := c.info(ctx, []string{hash})
	if err != nil {
		return false, err
	}
	if len(rows) == 0 {
		return false, nil
	}
	r := rows[0]
	if label != "" && r.Category != label {
		if err := c.SetLabel(ctx, hash, label); err != nil {
			return true, err
		}
	}
	if !hasTag(r.Tags, agosTag) {
		f := hashForm(hash)
		f.Set("tags", agosTag)
		if _, err := c.post(ctx, "torrents/addTags", f); err != nil {
			c.log.Debug("qbittorrent: could not tag a torrent", "err", err)
		}
	}
	return true, nil
}

func hasTag(tags, want string) bool {
	for _, t := range strings.Split(tags, ",") {
		if strings.EqualFold(strings.TrimSpace(t), want) {
			return true
		}
	}
	return false
}
