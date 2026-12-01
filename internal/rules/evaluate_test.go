package rules

import (
	"reflect"
	"testing"

	"getagos.app/agos/internal/client"
)

func strp(s string) *string { return &s }

func TestDescribe(t *testing.T) {
	cases := []struct {
		name string
		s    Sentence
		want string
	}{
		{"finished folded into age", Sentence{Label: strp("TV"), State: StateFinished, Age: &Age{Clock: "finished", Op: "more", N: 3, Unit: "weeks"}}, "TV torrents that finished more than 3 weeks ago"},
		{"any", Sentence{State: StateAny}, "Torrents"},
		{"no label seeding ratio", Sentence{Label: strp(""), State: StateSeeding, Ratio: &Ratio{Op: "atLeast", Value: 2}}, "Torrents with no label that are seeding with a ratio of at least 2"},
		{"finished plus added", Sentence{Label: strp("Movies"), State: StateFinished, Age: &Age{Clock: "added", Op: "less", N: 1, Unit: "days"}}, "Movies torrents that have finished, added less than 1 day ago"},
		{"problem name", Sentence{State: StateProblem, Name: "rawr"}, `Torrents that have a problem with "rawr" in the name`},
		{"stopped under ratio", Sentence{State: StateStopped, Ratio: &Ratio{Op: "under", Value: 1.5}}, "Torrents that are stopped with a ratio under 1.5"},
		{"name with quote typed as is", Sentence{State: StateAny, Name: `a"b\c`}, `Torrents with "a"b\c" in the name`},
		{"arriving", Sentence{State: StateArriving}, "Torrents that are arriving"},
		{"added only", Sentence{State: StateAny, Age: &Age{Clock: "added", Op: "less", N: 2, Unit: "days"}}, "Torrents added less than 2 days ago"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Describe(c.s); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestEvaluate(t *testing.T) {
	list := []client.Torrent{
		{Hash: "b", Label: "TV", Size: 10},
		{Hash: "a", Label: "TV", Size: 5},
		{Hash: "c", Label: "Movies", Size: 100},
	}
	r := Evaluate(Sentence{Label: strp("TV"), State: StateAny}, list, 0, "")
	if r.Count != 2 || r.Size != 15 || !reflect.DeepEqual(r.Hashes, []string{"a", "b"}) {
		t.Errorf("got %+v", r)
	}
}

func TestEvaluateHold(t *testing.T) {
	list := []client.Torrent{{Hash: "a", Label: "Keep"}, {Hash: "b", Label: "TV"}}
	s := Sentence{State: StateAny}
	if r := Evaluate(s, list, 0, "keep"); r.Count != 1 || r.Hashes[0] != "b" {
		t.Errorf("hold: %+v", r)
	}
	if r := Evaluate(s, list, 0, ""); r.Count != 2 {
		t.Errorf("no hold: %+v", r)
	}
}

func TestSameKind(t *testing.T) {
	s := Sentence{Label: strp("TV"), State: StateFinished, Age: &Age{Clock: "finished", Op: "more", N: 3, Unit: "weeks"}}
	now := int64(1_000_000_000)
	tv := client.Torrent{Label: "TV", Complete: true, Finished: now - 86400}
	if Match(s, tv, now) || !SameKind(s, tv) {
		t.Error("TV finished yesterday should be same kind but not a match")
	}
	if SameKind(s, client.Torrent{Label: "Movies", Complete: true, Finished: now - 86400}) {
		t.Error("Movies torrent is not the same kind")
	}
}

func TestEvaluateHoldLabelOwnLabel(t *testing.T) {
	// A sentence whose own label is the hold label matches nothing: Evaluate
	// skips held torrents before it looks at the sentence.
	list := []client.Torrent{{Hash: "a", Label: "Keep"}, {Hash: "b", Label: "keep"}, {Hash: "c", Label: "TV"}}
	r := Evaluate(Sentence{Label: strp("Keep"), State: StateAny}, list, 0, "KEEP")
	if r.Count != 0 || len(r.Hashes) != 0 || r.Size != 0 {
		t.Errorf("got %+v", r)
	}
}

func TestFingerprint(t *testing.T) {
	hashes := []string{"cc", "aa", "bb"}
	stop, del := Fingerprint(ActionStop, hashes), Fingerprint(ActionRemoveData, hashes)
	if stop == "" || stop == del {
		t.Errorf("the action must change the fingerprint: stop %q, removeData %q", stop, del)
	}
	if stop != Fingerprint(ActionStop, []string{"bb", "cc", "aa"}) {
		t.Error("order must not matter")
	}
	if stop == Fingerprint(ActionStop, []string{"aa", "bb"}) {
		t.Error("a different set must differ")
	}
	if Fingerprint(ActionStop, nil) != "" {
		t.Error("no matches must be empty")
	}
	// Pinned: the hash of "action:stop" then the sorted hashes, one per line.
	const want = "c7140712ef8b6a18f77381c0aa932ec82e33ea46a2c6ef87f1cfc56e27da6dbb"
	if stop != want {
		t.Errorf("got %s", stop)
	}
}
