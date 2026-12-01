package api

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rules"
	"getagos.app/agos/internal/shadow"
	"getagos.app/agos/internal/state"
)

func mustJSON(t *testing.T, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("%q: %v", s, err)
	}
}

// The JSON field names are the interface's contract.
func TestJSONFieldNames(t *testing.T) {
	cases := []struct {
		v    any
		keys string
	}{
		{client.Torrent{}, "added appAdded basePath complete dir done downRate finished hash hashing label lastActive message multi name active peers ratio seeds size status tracker upRate upTotal"},
		{client.File{}, "done path priority size"},
		{client.Peer{}, "address client downRate encrypted incoming progress upRate"},
		{client.Tracker{}, "enabled lastAnnounce leechers message seeders url"},
		{state.Snapshot{}, "lastOKAt rev rtOK torrents totals"},
		{state.Event{}, "lastOKAt remove rev rtOK totals upsert"},
		{state.Totals{}, "count downRate downloading errors seeding stopped upRate"},
		{queue.Update{}, "at attempts error hash id kind label state"},
		{db.Activity{}, "at detail hash id kind name"},
		{db.Problem{}, "hash kind name reason since"},
		{savedBody{}, "action count created enabled id name sentence shadow size text"},
		{shadow.Report{}, "missed picked ready removed since stillHere"},
		{db.RulePick{}, "gone hash name picked size"},
		{rules.Sentence{}, "age label name ratio state"},
		{attention.Item{Rule: &attention.RuleInfo{}}, "actions hash kind name reason rule since"},
		{attention.RuleInfo{}, "action count diskFrom diskTo fingerprint id size"},
	}
	for _, c := range cases {
		raw, err := json.Marshal(c.v)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		json.Unmarshal(raw, &m)
		var got []string
		for k := range m {
			got = append(got, k)
		}
		sort.Strings(got)
		want := splitWords(c.keys)
		sort.Strings(want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%T keys:\n got  %v\n want %v", c.v, got, want)
		}
	}
}

func splitWords(s string) []string {
	var out []string
	cur := ""
	for _, r := range s + " " {
		if r == ' ' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		cur += string(r)
	}
	return out
}
