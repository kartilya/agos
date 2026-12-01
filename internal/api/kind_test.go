package api

import (
	"encoding/json"
	"testing"

	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/follow"
	"getagos.app/agos/internal/release"
)

// A follow stored before kinds existed takes episodes, and says so: every spec
// the server returns names its kind.
func TestAStoredSpecWithoutAKindTakesEpisodes(t *testing.T) {
	e := newEnv(t)
	e.signIn()
	id, err := e.db.CreateShow(db.ShowRow{Name: "Severance", Enabled: true, Created: 1,
		Spec: `{"match":{"mode":"is","words":["severance"]},"copies":"best","wait":21600,"from":"everything","later":"ignore"}`})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Shows []struct {
			ID   int64
			Spec map[string]any
		}
	}
	e.do("GET", "/api/shows", nil).json(t, &got)
	if len(got.Shows) != 1 || got.Shows[0].ID != id || got.Shows[0].Spec["kind"] != "episodes" {
		t.Errorf("shows = %+v", got)
	}
}

// Re-import compares a stored spec with no kind and a converted one with kind
// "episodes" as the same follow.
func TestWithModeOnlyIgnoresAMissingKind(t *testing.T) {
	stored := `{"match":{"mode":"contains","words":["severance"]},"copies":"best","quality":[],"extras":{"hdr":true},"wait":21600,"from":"next","later":"ignore","label":"TV","since":5}`
	conv := follow.Show{Kind: follow.KindEpisodes, Match: follow.Match{Mode: "starts", Words: []string{"severance"}},
		Copies: "best", Extras: release.Extras{HDR: true}, Wait: 21600, From: "next", Later: "ignore", Label: "TV", Since: 9}
	to, ok := withModeOnly(stored, conv)
	if !ok {
		t.Fatal("a missing kind counted as a difference")
	}
	var sp follow.Show
	if err := json.Unmarshal([]byte(to), &sp); err != nil || sp.Match.Mode != "starts" || sp.Kind != "episodes" || sp.Since != 5 {
		t.Errorf("respec = %s", to)
	}
	conv.Kind = follow.KindAny
	if _, ok := withModeOnly(stored, conv); ok {
		t.Error("a different kind counted as the same follow")
	}
}
