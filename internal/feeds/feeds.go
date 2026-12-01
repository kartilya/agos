// Package feeds fetches RSS and Atom feeds and keeps every item seen on them.
// A feed address and an item's torrent link both carry the user's passkey, so
// nothing here puts either in an error or a log line.
package feeds

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/release"
)

const (
	fetchTimeout = 20 * time.Second
	maxRedirects = 5
	maxFeedBytes = 8 << 20
	tick         = 15 * time.Second
	itemKeep     = 90 * 24 * time.Hour
)

// The texts stored in feed.error and shown to the user.
const (
	errNoAnswer = "The feed didn't answer."
	errNotFeed  = "That address isn't a feed. It may be a login page."
	errTooBig   = "The feed is too large."
)

// Item is one entry of a feed.
type Item struct {
	GUID, Title, Link string
	Published         int64
}

// NewClient is the HTTP client for feeds: 20 s timeout, at most 5 redirects,
// http and https only.
func NewClient() *http.Client {
	return &http.Client{
		Timeout: fetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects {
				return errors.New("too many redirects")
			}
			return checkScheme(req.URL)
		},
	}
}

func checkScheme(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("not an http link")
	}
	return nil
}

// Mask is a feed address with the path and query hidden: "https://host/…".
// It is "" for anything that is not an http or https address.
func Mask(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || checkScheme(u) != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/…"
}

type rssItem struct {
	Title     string `xml:"title"`
	Link      string `xml:"link"`
	GUID      string `xml:"guid"`
	PubDate   string `xml:"pubDate"`
	Enclosure struct {
		URL string `xml:"url,attr"`
	} `xml:"enclosure"`
}

type atomEntry struct {
	Title     string `xml:"title"`
	ID        string `xml:"id"`
	Updated   string `xml:"updated"`
	Published string `xml:"published"`
	Links     []struct {
		Href string `xml:"href,attr"`
		Rel  string `xml:"rel,attr"`
	} `xml:"link"`
}

var dateLayouts = []string{
	time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822,
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST",
	time.RFC3339, time.RFC3339Nano,
}

func parseDate(s string) int64 {
	s = strings.TrimSpace(s)
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			// Go's zero time (a generator's missing date) and dates before
			// 1970 are no date; nothing negative is ever stored as a date.
			if u := t.Unix(); u > 0 {
				return u
			}
			return 0
		}
	}
	return 0
}

// ParseXML reads an RSS 2.0 or Atom body. The enclosure address wins over the
// link; an item with no guid uses its link. Anything else (a login page, a
// JSON body) is an error.
func ParseXML(body []byte) ([]Item, error) {
	dec := xml.NewDecoder(bytes.NewReader(sanitize(body)))
	dec.Strict = false
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var root xml.StartElement
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, errors.New(errNotFeed)
		}
		if s, ok := tok.(xml.StartElement); ok {
			root = s
			break
		}
	}
	var out []Item
	switch strings.ToLower(root.Name.Local) {
	case "rss":
		var doc struct {
			Items []rssItem `xml:"channel>item"`
		}
		if err := dec.DecodeElement(&doc, &root); err != nil {
			return nil, errors.New(errNotFeed)
		}
		for _, it := range doc.Items {
			link := strings.TrimSpace(it.Enclosure.URL)
			if link == "" {
				link = strings.TrimSpace(it.Link)
			}
			out = append(out, Item{GUID: strings.TrimSpace(it.GUID), Title: strings.TrimSpace(it.Title),
				Link: link, Published: parseDate(it.PubDate)})
		}
	case "feed":
		var doc struct {
			Entries []atomEntry `xml:"entry"`
		}
		if err := dec.DecodeElement(&doc, &root); err != nil {
			return nil, errors.New(errNotFeed)
		}
		for _, e := range doc.Entries {
			var enclosure, alt, first string
			for _, l := range e.Links {
				if first == "" {
					first = l.Href
				}
				switch l.Rel {
				case "enclosure":
					if enclosure == "" {
						enclosure = l.Href
					}
				case "", "alternate":
					if alt == "" {
						alt = l.Href
					}
				}
			}
			link := firstNonEmpty(enclosure, alt, first)
			pub := parseDate(e.Published)
			if pub == 0 {
				pub = parseDate(e.Updated)
			}
			out = append(out, Item{GUID: strings.TrimSpace(e.ID), Title: strings.TrimSpace(e.Title),
				Link: strings.TrimSpace(link), Published: pub})
		}
	default:
		return nil, errors.New(errNotFeed)
	}
	for i := range out {
		if out[i].GUID == "" {
			out[i].GUID = out[i].Link
		}
	}
	return out, nil
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func legalXMLChar(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

// sanitize makes a body acceptable to encoding/xml: invalid UTF-8 becomes
// U+FFFD, and illegal control characters, raw or as numeric references, are
// dropped. A clean body is returned as is.
func sanitize(body []byte) []byte {
	if utf8.Valid(body) && !bytes.Contains(body, []byte("&#")) {
		clean := true
		for _, r := range string(body) {
			if !legalXMLChar(r) {
				clean = false
				break
			}
		}
		if clean {
			return body
		}
	}
	body = bytes.ToValidUTF8(body, []byte("�"))
	body = bytes.Map(func(r rune) rune {
		if legalXMLChar(r) {
			return r
		}
		return -1
	}, body)
	return dropBadRefs(body)
}

// dropBadRefs removes numeric character references to characters XML forbids.
func dropBadRefs(b []byte) []byte {
	var out bytes.Buffer
	for len(b) > 0 {
		i := bytes.Index(b, []byte("&#"))
		if i < 0 {
			out.Write(b)
			break
		}
		out.Write(b[:i])
		b = b[i:]
		// A reference is at most 10 bytes before its ';'. Looking no further
		// keeps a body full of "&#" from being scanned to its end each time.
		end := bytes.IndexByte(b[:min(len(b), 11)], ';')
		if end < 0 {
			out.Write(b[:2])
			b = b[2:]
			continue
		}
		ref := string(b[2:end])
		base := 10
		if strings.HasPrefix(ref, "x") || strings.HasPrefix(ref, "X") {
			ref, base = ref[1:], 16
		}
		n, err := strconv.ParseUint(ref, base, 32)
		if err != nil || legalXMLChar(rune(n)) {
			out.Write(b[:end+1])
		}
		b = b[end+1:]
	}
	return out.Bytes()
}

// Poller checks feeds and stores what they list. Kick is called after a poll
// that added items; Log may be nil.
type Poller struct {
	DB     *db.DB
	Client *http.Client
	Now    func() time.Time
	Kick   func()
	Log    *slog.Logger
}

func (p *Poller) log() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// Check fetches one feed, stores its new items, remembers each series' best
// copy and records the outcome on the feed. The error text is one of the fixed
// sentences and never holds the feed's address.
func (p *Poller) Check(ctx context.Context, f db.Feed) (added int, err error) {
	now := p.Now().Unix()
	fail := func(text string) (int, error) {
		if e := p.DB.NoteFeedChecked(f.ID, now, text); e != nil {
			p.log().Error("feed: recording a check failed", "feed", f.ID, "err", e)
		}
		return 0, errors.New(text)
	}
	req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if rerr != nil {
		return fail(errNoAnswer)
	}
	req.Header.Set("User-Agent", "Agos")
	res, cerr := p.Client.Do(req)
	if cerr != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return fail(errNoAnswer)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fail(fmt.Sprintf("The feed answered with an error (%d).", res.StatusCode))
	}
	body, rerr := io.ReadAll(io.LimitReader(res.Body, maxFeedBytes+1))
	switch {
	case rerr != nil:
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return fail(errNoAnswer)
	case len(body) > maxFeedBytes:
		return fail(errTooBig)
	}
	items, perr := ParseXML(body)
	if perr != nil {
		return fail(errNotFeed)
	}
	// The first poll that works lists the feed's backlog. An undated item of
	// it is stored as db.Backlog, so it never counts as new; the feed row is
	// read again, since the caller's copy may predate an earlier poll.
	first := f.OK == 0
	if cur, found, gerr := p.DB.GetFeed(f.ID); gerr == nil && found {
		first = cur.OK == 0
	}
	for _, it := range items {
		if it.GUID == "" || it.Title == "" || len(it.Title) > release.MaxNameBytes {
			continue
		}
		r := release.Parse(it.Title)
		fi := db.FeedItem{FeedID: f.ID, GUID: it.GUID, Title: it.Title, Link: it.Link,
			Published: it.Published, Seen: now, Key: r.Key, Episode: r.Unit()}
		if first && fi.Published <= 0 {
			fi.Published = db.Backlog
		}
		// One item at a time, so each new one is known to be new.
		n, aerr := p.DB.AddFeedItems([]db.FeedItem{fi})
		if aerr != nil {
			p.log().Error("feed: storing an item failed", "feed", f.ID, "err", aerr)
			return 0, errors.New("could not store the feed's items")
		}
		if n == 0 {
			continue
		}
		added++
		// Only episodes teach a series its usual copy: a film shares its key
		// with no other film, and a release that is not a video has no quality.
		if r.Kind() == "episode" && r.Resolution != "" {
			if berr := p.DB.NoteSeriesBest(r.Key, fi.Episode, r.Title, r.Resolution, r.HDR, now); berr != nil {
				p.log().Error("feed: remembering the best copy failed", "feed", f.ID, "err", berr)
			}
		}
	}
	if e := p.DB.NoteFeedChecked(f.ID, now, ""); e != nil {
		p.log().Error("feed: recording a check failed", "feed", f.ID, "err", e)
	}
	return added, nil
}

// Run checks every enabled feed whose interval has passed, every 15 seconds,
// until ctx ends. It calls Kick after a poll that added items and prunes items
// older than 90 days once a day.
func (p *Poller) Run(ctx context.Context) {
	var pruned time.Time
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		p.pass(ctx, &pruned)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (p *Poller) pass(ctx context.Context, pruned *time.Time) {
	now := p.Now()
	feeds, err := p.DB.ListFeeds()
	if err != nil {
		p.log().Error("feeds: listing failed", "err", err)
		return
	}
	kick := false
	for _, f := range feeds {
		if ctx.Err() != nil {
			return
		}
		every := f.Every
		if every < 60 {
			every = 60
		}
		if !f.Enabled || f.Checked+int64(every) > now.Unix() {
			continue
		}
		n, err := p.Check(ctx, f)
		if err != nil {
			p.log().Warn("feed check failed", "feed", f.ID, "name", f.Name, "reason", err.Error())
			continue
		}
		if n > 0 {
			kick = true
		}
	}
	if kick && p.Kick != nil {
		p.Kick()
	}
	if now.Sub(*pruned) >= 24*time.Hour {
		if _, err := p.DB.PruneFeedItems(now.Add(-itemKeep).Unix()); err != nil {
			p.log().Error("feeds: pruning failed", "err", err)
		} else {
			*pruned = now
		}
	}
}
