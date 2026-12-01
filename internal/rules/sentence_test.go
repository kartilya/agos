package rules

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"getagos.app/agos/internal/client"
)

func TestMatchCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/match_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string         `json:"name"`
		Sentence Sentence       `json:"sentence"`
		Torrent  client.Torrent `json:"torrent"`
		Now      int64          `json:"now"`
		Want     bool           `json:"want"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			if got := Match(c.Sentence, c.Torrent, c.Now); got != c.Want {
				t.Errorf("Match = %v, want %v", got, c.Want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	ok := func(s Sentence) Sentence { return s }
	if err := ok(Sentence{State: StateAny}).Validate(); err != nil {
		t.Fatalf("valid sentence rejected: %v", err)
	}
	goodAge := Age{Clock: "added", Op: "more", N: 1, Unit: "days"}
	withAge := func(f func(a *Age)) Sentence {
		a := goodAge
		f(&a)
		return Sentence{State: StateAny, Age: &a}
	}
	withRatio := func(r Ratio) Sentence { return Sentence{State: StateAny, Ratio: &r} }
	bad := map[string]Sentence{
		"empty state":   {State: ""},
		"unknown state": {State: "paused"},
		"clock":         withAge(func(a *Age) { a.Clock = "seen" }),
		"age op":        withAge(func(a *Age) { a.Op = "about" }),
		"n zero":        withAge(func(a *Age) { a.N = 0 }),
		"n too big":     withAge(func(a *Age) { a.N = 3651 }),
		"unit":          withAge(func(a *Age) { a.Unit = "years" }),
		"ratio op":      withRatio(Ratio{Op: "is", Value: 1}),
		"ratio neg":     withRatio(Ratio{Op: "atLeast", Value: -1}),
		"ratio big":     withRatio(Ratio{Op: "atLeast", Value: 1001}),
		"long name":     {State: StateAny, Name: strings.Repeat("a", 101)},
	}
	for n, s := range bad {
		err := s.Validate()
		if err == nil {
			t.Errorf("%s: want an error", n)
			continue
		}
		if !strings.HasSuffix(err.Error(), ".") {
			t.Errorf("%s: error %q should end with a period", n, err)
		}
	}
}

func TestValidAction(t *testing.T) {
	for _, a := range []string{"", "removeData", "remove", "stop"} {
		if !ValidAction(a) {
			t.Errorf("%q should be valid", a)
		}
	}
	for _, a := range []string{"delete", "move"} {
		if ValidAction(a) {
			t.Errorf("%q should be invalid", a)
		}
	}
}

func TestHasCondition(t *testing.T) {
	empty := ""
	for _, c := range []struct {
		s    Sentence
		want bool
	}{
		{Sentence{State: StateAny}, false},
		{Sentence{State: StateFinished}, true},
		{Sentence{State: StateAny, Label: strp("TV")}, true},
		{Sentence{State: StateAny, Label: &empty}, true},
		{Sentence{State: StateAny, Age: &Age{Clock: "added", Op: "more", N: 1, Unit: "days"}}, true},
		{Sentence{State: StateAny, Ratio: &Ratio{Op: "atLeast", Value: 1}}, true},
		{Sentence{State: StateAny, Name: "Foo"}, true},
	} {
		if got := c.s.HasCondition(); got != c.want {
			t.Errorf("%+v: got %v", c.s, got)
		}
	}
}
