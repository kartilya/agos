// Package rules holds the saved-filter sentence: a fixed vocabulary of
// conditions that is validated and matched against torrents. No typed text is
// ever acted on; only a Sentence is stored.
package rules

import (
	"errors"
	"strings"
	"unicode/utf8"

	"getagos.app/agos/internal/client"
)

// States a torrent can be in.
const (
	StateAny      = "any"
	StateFinished = "finished"
	StateSeeding  = "seeding"
	StateStopped  = "stopped"
	StateArriving = "arriving"
	StateProblem  = "problem"
)

// Actions a rule can take. ActionNone is a saved filter that only shows.
const (
	ActionNone       = ""
	ActionRemoveData = "removeData"
	ActionRemove     = "remove"
	ActionStop       = "stop"
)

const (
	maxAgeN    = 3650
	maxRatio   = 1000
	maxNameLen = 100
	day        = int64(86400)
)

// Age is a condition on how long ago a torrent finished or was added.
type Age struct {
	Clock string `json:"clock"` // "finished" | "added"
	Op    string `json:"op"`    // "more" | "less"
	N     int    `json:"n"`     // 1..3650
	Unit  string `json:"unit"`  // "days" | "weeks" | "months"
}

// Ratio is a condition on a torrent's share ratio.
type Ratio struct {
	Op    string  `json:"op"`    // "atLeast" | "under"
	Value float64 `json:"value"` // 0..1000
}

// Sentence is every condition a rule or saved filter can hold. All set
// conditions must hold.
type Sentence struct {
	Label *string `json:"label"` // nil: any label. "": no label.
	State string  `json:"state"`
	Age   *Age    `json:"age"`
	Ratio *Ratio  `json:"ratio"`
	Name  string  `json:"name"` // contains, case-insensitive; "" = no condition; at most 100 chars
}

// HasCondition reports whether the sentence narrows the list at all. One with
// no label, any state, no age, ratio or name matches every torrent.
func (s Sentence) HasCondition() bool {
	return s.Label != nil || s.State != StateAny || s.Age != nil || s.Ratio != nil || s.Name != ""
}

// Validate returns a plain-sentence error for the first thing wrong.
func (s Sentence) Validate() error {
	switch s.State {
	case StateAny, StateFinished, StateSeeding, StateStopped, StateArriving, StateProblem:
	default:
		return errors.New("Pick a state for the torrents.")
	}
	if a := s.Age; a != nil {
		if a.Clock != "finished" && a.Clock != "added" {
			return errors.New("Say whether the age counts from when a torrent finished or was added.")
		}
		if a.Op != "more" && a.Op != "less" {
			return errors.New("Say whether the age is more or less than the time given.")
		}
		if a.N < 1 || a.N > maxAgeN {
			return errors.New("The age must be a whole number from 1 to 3650.")
		}
		if _, ok := unitSeconds(a.Unit); !ok {
			return errors.New("The age must be in days, weeks or months.")
		}
	}
	if r := s.Ratio; r != nil {
		if r.Op != "atLeast" && r.Op != "under" {
			return errors.New("Say whether the ratio is at least or under the value given.")
		}
		if r.Value < 0 || r.Value > maxRatio {
			return errors.New("The ratio must be from 0 to 1000.")
		}
	}
	if utf8.RuneCountInString(s.Name) > maxNameLen {
		return errors.New("The name text can be at most 100 characters.")
	}
	return nil
}

// ValidAction reports whether a is one of the actions a rule may take.
func ValidAction(a string) bool {
	switch a {
	case ActionNone, ActionRemoveData, ActionRemove, ActionStop:
		return true
	}
	return false
}

// unitSeconds is the length of one unit. A month is 30 days, a week 7.
func unitSeconds(unit string) (int64, bool) {
	switch unit {
	case "days":
		return day, true
	case "weeks":
		return 7 * day, true
	case "months":
		return 30 * day, true
	}
	return 0, false
}

// Match reports whether torrent t satisfies every condition of s at time now
// (Unix seconds).
func Match(s Sentence, t client.Torrent, now int64) bool {
	if s.Label != nil && !strings.EqualFold(*s.Label, t.Label) {
		return false
	}
	if !stateMatches(s.State, t) {
		return false
	}
	if s.Age != nil && !ageMatches(*s.Age, t, now) {
		return false
	}
	if r := s.Ratio; r != nil {
		switch r.Op {
		case "atLeast":
			if !(t.Ratio >= r.Value) {
				return false
			}
		case "under":
			if !(t.Ratio < r.Value) {
				return false
			}
		default:
			return false
		}
	}
	if s.Name != "" && !strings.Contains(strings.ToLower(t.Name), strings.ToLower(s.Name)) {
		return false
	}
	return true
}

func stateMatches(state string, t client.Torrent) bool {
	switch state {
	case StateAny:
		return true
	case StateFinished:
		return t.Complete && !t.Hashing
	case StateSeeding:
		return t.Status == client.StatusSeeding
	case StateStopped:
		return t.Status == client.StatusStopped
	case StateArriving:
		return t.Status == client.StatusDownloading || t.Status == client.StatusChecking
	case StateProblem:
		return t.Status == client.StatusError
	}
	return false
}

func ageMatches(a Age, t client.Torrent, now int64) bool {
	var ts int64
	switch a.Clock {
	case "finished":
		ts = t.Finished
	case "added":
		ts = t.Added
	default:
		return false
	}
	if ts == 0 {
		return false
	}
	unit, ok := unitSeconds(a.Unit)
	if !ok {
		return false
	}
	limit := int64(a.N) * unit
	switch a.Op {
	case "more":
		return now-ts > limit
	case "less":
		return now-ts < limit
	}
	return false
}
