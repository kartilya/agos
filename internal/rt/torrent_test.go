package rt

import (
	"testing"

	"getagos.app/agos/internal/client"
)

func TestDeriveStatus(t *testing.T) {
	cases := []struct {
		name string
		t    client.Torrent
		want client.Status
	}{
		{"hashing wins over everything", client.Torrent{Hashing: true, Message: "boom", Active: true}, client.StatusChecking},
		{"message is an error", client.Torrent{Message: "Tracker: [Failure reason \"Unregistered\"]", Active: true, Complete: true}, client.StatusError},
		{"timeout is transient", client.Torrent{Message: "Tracker: [Timeout was reached]", Active: true, Complete: true}, client.StatusSeeding},
		{"could not resolve is transient", client.Torrent{Message: "Tracker: [Could not resolve host name]", Active: true}, client.StatusDownloading},
		{"connection refused is transient", client.Torrent{Message: "Tracker: [Couldn't connect to server]", Active: true, Complete: true}, client.StatusSeeding},
		{"timed out is transient", client.Torrent{Message: "Tracker: [Timed out]", Active: true, Complete: true}, client.StatusSeeding},
		{"an error page for an answer is transient", client.Torrent{Message: "Tracker: [Could not parse bencoded data: example.org | 502: Bad gateway]", Active: true, Complete: true}, client.StatusSeeding},
		{"a send that broke is transient", client.Torrent{Message: "Tracker: [Failed sending data to the peer]", Active: true, Complete: true}, client.StatusSeeding},
		{"wording never seen before is transient", client.Torrent{Message: "Tracker: [SSL connect error]", Active: true, Complete: true}, client.StatusSeeding},
		{"a message that is not the tracker's is an error", client.Torrent{Message: "File chunk write error: No space left on device", Active: true}, client.StatusError},
		{"0.16 names the address family", client.Torrent{Message: "Tracker: [v4 : Couldn't connect to server]", Active: true, Complete: true}, client.StatusSeeding},
		{"a tracker's refusal is an error", client.Torrent{Message: "Tracker: [Failure reason \"Unregistered\"]", Active: true}, client.StatusError},
		{"0.16 both families unreachable is transient", client.Torrent{Message: "Tracker: [v6 : Timeout was reached  |  v4 : Timeout was reached]", Active: true, Complete: true}, client.StatusSeeding},
		{"0.16 a refusal on one family is an error", client.Torrent{Message: "Tracker: [v6 : Timeout was reached  |  v4 : Failure reason \"Unregistered torrent\"]", Active: true}, client.StatusError},
		{"active incomplete downloads", client.Torrent{Active: true}, client.StatusDownloading},
		{"active complete seeds", client.Torrent{Active: true, Complete: true}, client.StatusSeeding},
		{"inactive incomplete is stopped", client.Torrent{}, client.StatusStopped},
		{"inactive complete is stopped", client.Torrent{Complete: true}, client.StatusStopped},
	}
	for _, c := range cases {
		if got := DeriveStatus(c.t); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
