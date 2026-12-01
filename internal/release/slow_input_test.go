package release

import (
	"strings"
	"testing"
)

// Trailing tracker tags go in one pass, however many there are. (They were
// stripped one per pass, each reading the whole name; MaxNameBytes now bounds
// the name as well.)
func TestRepeatedTrackerTagsAreAllStripped(t *testing.T) {
	for _, tag := range []string{"[a]", "-xpost", ".[TGx]"} {
		name := "Harbour.Lights.S02.1080p.WEB.h264-GRP" + strings.Repeat(tag, 100)
		if r := Parse(name); !r.Pack || r.Season != 2 {
			t.Errorf("repeated %q: pack %v season %d", tag, r.Pack, r.Season)
		}
	}
	if r := Parse("Harbour.Lights.S02.1080p.WEB.h264-GRP-xpost.[TGx][eztv.re]"); !r.Pack {
		t.Error("mixed tracker tags after the group")
	}
}

// A name over the limit is no release, whoever hands it to Parse.
func TestANameOverTheLimitIsNoRelease(t *testing.T) {
	long := "Harbour.Lights.S02E05." + strings.Repeat("x", MaxNameBytes) + ".1080p.WEB-DL-GRP"
	if r := Parse(long); r.Key != "" || r.Season != -1 || r.Episode != -1 || r.Pack {
		t.Errorf("an over-long name parsed as %+v", r)
	}
	if r := Parse("Harbour.Lights.S02E05.1080p.WEB-DL-GRP"); r.Key == "" || r.Season != 2 {
		t.Errorf("an ordinary name: %+v", r)
	}
}
