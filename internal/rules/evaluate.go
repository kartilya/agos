package rules

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"getagos.app/agos/internal/client"
)

// Describe is the sentence in words, without a count.
func Describe(s Sentence) string {
	var b strings.Builder
	switch {
	case s.Label == nil:
		b.WriteString("Torrents")
	case *s.Label == "":
		b.WriteString("Torrents with no label")
	default:
		b.WriteString(*s.Label + " torrents")
	}

	foldedFinished := s.State == StateFinished && s.Age != nil && s.Age.Clock == "finished"
	stateWords := ""
	switch s.State {
	case StateSeeding:
		stateWords = "that are seeding"
	case StateStopped:
		stateWords = "that are stopped"
	case StateArriving:
		stateWords = "that are arriving"
	case StateProblem:
		stateWords = "that have a problem"
	case StateFinished:
		if !foldedFinished {
			stateWords = "that have finished"
		}
	}
	if stateWords != "" {
		b.WriteString(" " + stateWords)
	}

	if a := s.Age; a != nil {
		unit := a.Unit
		if a.N == 1 {
			unit = strings.TrimSuffix(unit, "s")
		}
		op := a.Op
		if a.Op == "more" || a.Op == "less" {
			op += " than"
		}
		span := fmt.Sprintf("%s %d %s ago", op, a.N, unit)
		switch {
		case foldedFinished:
			b.WriteString(" that finished " + span)
		case stateWords != "":
			b.WriteString(", " + a.Clock + " " + span)
		default:
			b.WriteString(" " + a.Clock + " " + span)
		}
	}

	if r := s.Ratio; r != nil {
		v := strconv.FormatFloat(r.Value, 'f', -1, 64)
		if r.Op == "atLeast" {
			b.WriteString(" with a ratio of at least " + v)
		} else {
			b.WriteString(" with a ratio under " + v)
		}
	}
	if s.Name != "" {
		b.WriteString(" with \"" + s.Name + "\" in the name")
	}
	return b.String()
}

// Result is what one sentence matches right now.
type Result struct {
	Hashes []string // sorted
	Count  int
	Size   int64 // sum of Torrent.Size
}

// Evaluate returns the torrents that match s at now. hold is the hold label
// ("" = none): a torrent whose label equals it, ignoring case, is never in a
// Result.
func Evaluate(s Sentence, torrents []client.Torrent, now int64, hold string) Result {
	res := Result{Hashes: []string{}}
	for _, t := range torrents {
		if hold != "" && strings.EqualFold(t.Label, hold) {
			continue
		}
		if !Match(s, t, now) {
			continue
		}
		res.Hashes = append(res.Hashes, t.Hash)
		res.Size += t.Size
	}
	sort.Strings(res.Hashes)
	res.Count = len(res.Hashes)
	return res
}

// SameKind reports whether t matches s with its age and ratio conditions left
// out (label, state and name only).
func SameKind(s Sentence, t client.Torrent) bool {
	s.Age, s.Ratio = nil, nil
	return Match(s, t, 0)
}

// Fingerprint identifies what a rule's card offers: its action and the set it
// acts on. It is hex SHA-256 of "action:<action>" and the sorted hashes, one
// per line; "" for no matches. A rule whose action changes after the card was
// drawn no longer has the card's fingerprint, so a click can't do what the card
// never said.
func Fingerprint(action string, hashes []string) string {
	if len(hashes) == 0 {
		return ""
	}
	sorted := append([]string(nil), hashes...)
	sort.Strings(sorted)
	sum := sha256.Sum256([]byte("action:" + action + "\n" + strings.Join(sorted, "\n")))
	return hex.EncodeToString(sum[:])
}
