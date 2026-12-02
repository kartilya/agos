package fake

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func send(t *testing.T, c *http.Client, method, u string, form url.Values) (*http.Response, string) {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Referer", u)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, ""
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestWrongLoginIs200WithFails(t *testing.T) {
	s := New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	resp, body := send(t, http.DefaultClient, "POST", s.URL()+"/api/v2/auth/login",
		url.Values{"username": {"admin"}, "password": {"wrong"}})
	if resp.StatusCode != 200 || body != "Fails." {
		t.Fatalf("got %d %q", resp.StatusCode, body)
	}
	if s.Logins() != 1 {
		t.Fatalf("logins = %d", s.Logins())
	}
}

func TestCallsNeedASessionOnceLoginIsSet(t *testing.T) {
	s := New("2.11.2")
	defer s.Close()
	s.SetLogin("admin", "right")
	resp, _ := send(t, http.DefaultClient, "GET", s.URL()+"/api/v2/app/webapiVersion", nil)
	if resp.StatusCode != 403 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

func TestAddKeepsHashesLowerCase(t *testing.T) {
	s := New("2.11.2")
	defer s.Close()
	s.Add(Torrent{Hash: "ABCDEF", Name: "x"})
	got, ok := s.Torrent("abcdef")
	if !ok || got.Hash != "abcdef" {
		t.Fatalf("got %+v %v", got, ok)
	}
	if _, ok := s.Torrent("ABCDEF"); !ok {
		t.Fatal("upper-case lookup failed")
	}
}

func TestDropNextClosesTheConnectionOnlyNTimes(t *testing.T) {
	s := New("2.11.2")
	defer s.Close()
	s.DropNext("app/webapiVersion", 1)
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	if resp, _ := send(t, c, "GET", s.URL()+"/api/v2/app/webapiVersion", nil); resp != nil {
		t.Fatal("first call should have been dropped")
	}
	resp, body := send(t, c, "GET", s.URL()+"/api/v2/app/webapiVersion", nil)
	if resp == nil || body != "2.11.2" {
		t.Fatalf("second call: %v %q", resp, body)
	}
}

func TestAddedFileIsKnownByItsInfoHash(t *testing.T) {
	s := New("2.11.2")
	defer s.Close()
	info := "d6:lengthi5e4:name3:abc12:piece lengthi16384e6:pieces20:01234567890123456789e"
	file := "d8:announce14:http://t.x/a/b4:info" + info + "e"
	sum := sha1.Sum([]byte(info))
	want := hex.EncodeToString(sum[:])

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, _ := mw.CreateFormFile("torrents", "x.torrent")
	part.Write([]byte(file))
	mw.Close()
	req, _ := http.NewRequest("POST", s.URL()+"/api/v2/torrents/add", &buf)
	req.Header.Set("Referer", s.URL())
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	got, ok := s.Torrent(want)
	if !ok || got.Name != "abc" {
		t.Fatalf("torrent under its info-hash: %+v %v", got, ok)
	}
	if all := s.Torrents(); len(all) != 1 || all[0].Hash != want {
		t.Fatalf("Torrents() = %+v", all)
	}
}

func TestStrictVerbsAnswers404ToTheVerbsAVersionLacks(t *testing.T) {
	for _, tc := range []struct {
		version, good, bad string
	}{
		{"2.11.2", "torrents/stop", "torrents/pause"},
		{"2.8.3", "torrents/pause", "torrents/stop"},
	} {
		s := New(tc.version)
		s.StrictVerbs(true)
		for _, api := range []string{tc.good, tc.bad} {
			resp, _ := send(t, http.DefaultClient, "POST", s.URL()+"/api/v2/"+api, url.Values{"hashes": {"abc"}})
			want := 200
			if api == tc.bad {
				want = 404
			}
			if resp.StatusCode != want {
				t.Errorf("%s on %s: %d, want %d", api, tc.version, resp.StatusCode, want)
			}
		}
		s.StrictVerbs(false)
		if resp, _ := send(t, http.DefaultClient, "POST", s.URL()+"/api/v2/"+tc.bad, url.Values{"hashes": {"abc"}}); resp.StatusCode != 200 {
			t.Errorf("%s on %s with strict off: %d, want 200", tc.bad, tc.version, resp.StatusCode)
		}
		s.Close()
	}
}
