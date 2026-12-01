package api

import "testing"

func TestRatesListsTheTotalSpeedsOfEachPoll(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	x := torrent("AAAA", "one")
	x.DownRate, x.UpRate = 2048, 512
	e.add(x)
	var out struct{ Samples [][3]int64 }
	r := e.do("GET", "/api/rates", nil)
	r.json(t, &out)
	at := e.clock.Now().Unix()
	if r.status != 200 || len(out.Samples) != 1 || out.Samples[0] != [3]int64{at, 2048, 512} {
		t.Fatalf("%d %s", r.status, r.body)
	}
	if r := e.do("GET", "/api/rates", nil, anon()); r.status != 401 {
		t.Errorf("signed out: %d", r.status)
	}
}

func TestRatesIsAnEmptyListBeforeAnyPoll(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	if r := e.do("GET", "/api/rates", nil); r.status != 200 || string(r.body) != "{\"samples\":[]}\n" {
		t.Fatalf("%d %q", r.status, r.body)
	}
}
