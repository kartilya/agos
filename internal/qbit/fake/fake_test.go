package fake

import (
	"io"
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
