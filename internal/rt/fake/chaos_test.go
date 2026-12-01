package fake_test

import (
	"context"
	"testing"
	"time"

	"getagos.app/agos/internal/rt/fake"
)

func TestDropReplyAppliesTheCallAndAnswersNothing(t *testing.T) {
	srv := fake.New(t)
	srv.Add(fake.T{Hash: "H1", Name: "a", Custom: map[string]string{}})
	c := client(t, srv, 2*time.Second)
	srv.DropReply("d.custom1.set", 1, false)
	if err := c.SetLabel(context.Background(), "H1", "TV"); err == nil {
		t.Fatal("the reply should have been lost")
	}
	if got, _ := srv.Torrent("H1"); got.Custom["1"] != "TV" {
		t.Errorf("the call was not applied: %+v", got.Custom)
	}
	if err := c.SetLabel(context.Background(), "H1", "TV"); err != nil {
		t.Errorf("only one reply was to be lost: %v", err)
	}
}

func TestRestartKeepsOrLosesTorrentsAndFiles(t *testing.T) {
	for _, keep := range []bool{true, false} {
		srv := fake.New(t)
		srv.Add(fake.T{Hash: "H1", Name: "a", Custom: map[string]string{}})
		srv.FS.WriteFile("/d/a", 5)
		srv.Restart(keep)
		_, ok := srv.Torrent("H1")
		if ok != keep {
			t.Errorf("keep=%v: torrent present=%v", keep, ok)
		}
		if !srv.FS.Exists("/d/a") {
			t.Errorf("keep=%v: the files must stay", keep)
		}
		if _, err := client(t, srv, 2*time.Second).DefaultDir(context.Background()); err != nil {
			t.Errorf("keep=%v: not answering after the restart: %v", keep, err)
		}
	}
}

func TestRefuseForRefusesThenAnswers(t *testing.T) {
	srv := fake.New(t)
	c := client(t, srv, 2*time.Second)
	srv.RefuseFor(300*time.Millisecond, true)
	if _, err := c.DefaultDir(context.Background()); err == nil {
		t.Fatal("a call during the outage should fail")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := c.DefaultDir(context.Background()); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("never answered again")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRestartOnCallBeforeAndAfter(t *testing.T) {
	for _, after := range []bool{false, true} {
		srv := fake.New(t)
		srv.Add(fake.T{Hash: "H1", Name: "a", Custom: map[string]string{}, Active: true})
		srv.RestartOnCall(after, fake.Method("d.stop"), true)
		c := client(t, srv, 2*time.Second)
		if err := c.Stop(context.Background(), "H1"); err == nil {
			t.Fatalf("after=%v: the call that met the restart should fail", after)
		}
		got, _ := srv.Torrent("H1")
		if got.Active == after { // stopped only when the restart came after the call
			t.Errorf("after=%v: active=%v", after, got.Active)
		}
	}
}

func TestSlowRepliesDelay(t *testing.T) {
	srv := fake.New(t)
	srv.SlowReplies(200 * time.Millisecond)
	c := client(t, srv, 2*time.Second)
	start := time.Now()
	if _, err := c.DefaultDir(context.Background()); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 200*time.Millisecond {
		t.Errorf("answered in %v", time.Since(start))
	}
}
