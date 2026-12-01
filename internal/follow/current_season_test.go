package follow

import "testing"

// What a show that starts "this season" does with each title, by title.
func seasonDecisions(t *testing.T, s Show, titles ...string) map[string]string {
	t.Helper()
	items := packItems(titles...)
	out := map[string]string{}
	for _, d := range Decide(s, items, nil, map[string]Best{}, 2060) {
		out[items[d.ItemID-1].Title] = d.Do + "|" + d.Reason
	}
	return out
}

func thisSeason() Show {
	return packShow(func(s *Show) { s.From = "season" })
}

const before = "skip|Before your starting point"

// One listing that jumps seasons ahead used to become "this season" and
// stop every real episode with "Before your starting point".
func TestALoneFarAheadListingDoesNotCloseTheSeason(t *testing.T) {
	real := "Harbour.Lights.S02E05.1080p.WEB-DL-GRP"
	got := seasonDecisions(t, thisSeason(), real, "Harbour.Lights.S99E01.1080p.WEB-DL-FAKE")
	if got[real] == before {
		t.Errorf("the real episode was closed by a lone S99 listing: %q", got[real])
	}
}

// A listing in a quality the show does not take says nothing about the season.
func TestASwitchedOffQualityDoesNotSetTheSeason(t *testing.T) {
	s := thisSeason()
	s.Quality = []string{"1080p"}
	real := "Harbour.Lights.S02E05.1080p.WEB-DL-GRP"
	got := seasonDecisions(t, s, real,
		"Harbour.Lights.S03E01.480p.WEB-DL-GRP", "Harbour.Lights.S03E02.480p.WEB-DL-GRP")
	if got[real] == before {
		t.Errorf("the real episode was closed by listings the show does not take: %q", got[real])
	}
}

// The ordinary cases are as they were.
func TestThisSeasonIsStillTheHighest(t *testing.T) {
	old, cur := "Harbour.Lights.S02E05.1080p.WEB-DL-GRP", "Harbour.Lights.S03E01.1080p.WEB-DL-GRP"
	// The next season starts with one copy: the season before it closes.
	if got := seasonDecisions(t, thisSeason(), old, cur); got[old] != before || got[cur] == before {
		t.Errorf("next season, one copy: %v", got)
	}
	// A real season after a gap, listed more than once, closes an old one.
	far1, far2 := "Harbour.Lights.S06E01.1080p.WEB-DL-GRP", "Harbour.Lights.S06E01.720p.WEB-DL-GRP"
	if got := seasonDecisions(t, thisSeason(), old, far1, far2); got[old] != before || got[far1] == before {
		t.Errorf("a season after a gap with two copies: %v", got)
	}
	// Lone listings in a row: each keeps the one below open, down to a real one.
	if got := seasonDecisions(t, thisSeason(), old, "Harbour.Lights.S50E01.1080p.WEB-DL-A", "Harbour.Lights.S99E01.1080p.WEB-DL-B"); got[old] == before {
		t.Errorf("two lone far-ahead listings: %v", got)
	}
	if got := seasonDecisions(t, thisSeason(), cur); got[cur] == before {
		t.Errorf("the only season: %v", got)
	}
}
