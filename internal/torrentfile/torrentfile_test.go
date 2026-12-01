package torrentfile

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"strings"
	"testing"
)

// build makes a torrent file whose info dictionary is exactly info.
func build(info string) []byte {
	return []byte("d8:announce14:http://t.x/a/b4:info" + info + "e")
}

func hashOf(s string) string {
	sum := sha1.Sum([]byte(s))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func TestInfoHashIsTheHashOfTheRawInfoBytes(t *testing.T) {
	info := "d6:lengthi5e4:name7:Fixture12:piece lengthi16384e6:pieces20:" + strings.Repeat("a", 20) + "e"
	hash, name, err := InfoHash(build(info))
	if err != nil {
		t.Fatal(err)
	}
	if hash != hashOf(info) {
		t.Errorf("hash = %s, want %s", hash, hashOf(info))
	}
	if name != "Fixture" {
		t.Errorf("name = %q", name)
	}
}

func TestInfoHashKeepsTheBytesOfAnUnorderedInfoDictionary(t *testing.T) {
	// The hash is of the bytes as they are, even when the keys aren't sorted.
	info := "d4:name1:x6:lengthi1ee"
	hash, _, err := InfoHash(build(info))
	if err != nil || hash != hashOf(info) {
		t.Errorf("hash = %s, %v; want %s", hash, err, hashOf(info))
	}
}

func TestInfoHashRefusesWhatIsNotATorrent(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":        nil,
		"html":         []byte("<html><body>Log in</body></html>"),
		"zip":          []byte("PK\x03\x04junk"),
		"no info":      []byte("d8:announce3:abce"),
		"info a list":  []byte("d4:infol3:abcee"),
		"truncated":    []byte("d4:infod4:name1:x"),
		"trailing":     append(build("d4:name1:xe"), "junk"...),
		"not a dict":   []byte("li1ee"),
		"info no name": []byte("d4:infod6:lengthi1eee"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := InfoHash(data); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestInfoHashSurvivesDeepNesting(t *testing.T) {
	data := []byte("d1:a" + strings.Repeat("l", 100000) + "e")
	if _, _, err := InfoHash(data); err == nil {
		t.Error("want an error")
	}
}

func TestParseMagnet(t *testing.T) {
	raw := sha1.Sum([]byte("x"))
	hexHash := strings.ToUpper(hex.EncodeToString(raw[:]))
	b32 := base32.StdEncoding.EncodeToString(raw[:])
	for uri, want := range map[string]string{
		"magnet:?xt=urn:btih:" + hexHash:                                    hexHash,
		"magnet:?xt=urn:btih:" + strings.ToLower(hexHash) + "&dn=Some+Name": hexHash,
		"magnet:?dn=a&xt=urn:btih:" + b32 + "&tr=http%3A%2F%2Ft":            hexHash,
	} {
		got, err := ParseMagnet(uri)
		if err != nil || got != want {
			t.Errorf("ParseMagnet(%q) = %q, %v; want %q", uri, got, err, want)
		}
	}
	for _, uri := range []string{"", "http://x/y", "magnet:?dn=x", "magnet:?xt=urn:btih:xyz", "magnet:?xt=urn:sha1:" + hexHash} {
		if h, err := ParseMagnet(uri); err == nil {
			t.Errorf("ParseMagnet(%q) = %q, want an error", uri, h)
		}
	}
}

func TestMagnetName(t *testing.T) {
	if got := MagnetName("magnet:?xt=urn:btih:AA&dn=Some+Name%21"); got != "Some Name!" {
		t.Errorf("got %q", got)
	}
	if got := MagnetName("magnet:?xt=urn:btih:AA"); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestHasTracker(t *testing.T) {
	info := "4:infod6:lengthi5e4:name1:a12:piece lengthi16384e6:pieces20:" + strings.Repeat("a", 20) + "ee"
	cases := []struct {
		name, file string
		want       bool
	}{
		{"announce", "d8:announce14:http://t.x/a/b" + info, true},
		{"announce-list", "d13:announce-listll14:http://t.x/a/bee" + info, true},
		{"empty announce", "d8:announce0:" + info, false},
		{"empty announce-list", "d13:announce-listle" + info, false},
		{"neither", "d" + info, false},
		{"not a torrent", "hello", false},
		{"empty", "", false},
	}
	for _, c := range cases {
		if got := HasTracker([]byte(c.file)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMagnetHasTracker(t *testing.T) {
	h := "xt=urn:btih:" + strings.Repeat("a", 40)
	cases := []struct {
		uri  string
		want bool
	}{
		{"magnet:?" + h + "&tr=http%3A%2F%2Ft.x%2Fannounce", true},
		{"magnet:?tr=udp%3A%2F%2Ft.x%3A80&" + h, true},
		{"magnet:?" + h + "&dn=Name", false},
		{"magnet:?" + h + "&tr=", false},
		{"magnet:?" + h + "&tr.1=http%3A%2F%2Ft.x%2Fa", true},
		{"not a magnet", false},
	}
	for _, c := range cases {
		if got := MagnetHasTracker(c.uri); got != c.want {
			t.Errorf("%s: %v, want %v", c.uri, got, c.want)
		}
	}
}
