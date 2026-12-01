package rules

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Parsed is what typed text reads as: the conditions and the action.
type Parsed struct {
	Sentence Sentence `json:"sentence"`
	Action   string   `json:"action"`
}

// ParseError is what stopped the reading. Message is a full sentence for the owner.
type ParseError struct {
	Message string `json:"error"`
	Words   string `json:"words"` // the part that wasn't understood, as typed; "" when the problem is a clash
}

func (e *ParseError) Error() string { return e.Message }

const emptyTextMessage = `Type what you want to see, such as "TV finished more than 3 weeks ago".`

// Parse reads free text. labels are the labels that exist now (matched case-insensitively,
// returned in their stored spelling). The result always passes Validate.
//
// The text is cut into parts at , ; -> → + & and the words "and" and "then".
// Within a part every phrase the vocabulary knows is read; the part fails
// only when words are left that nothing understands.
func Parse(text string, labels []string) (Parsed, *ParseError) {
	if strings.TrimSpace(text) == "" {
		return Parsed{}, &ParseError{Message: emptyTextMessage}
	}
	r := newReader(text, labels)
	for _, part := range splitParts(tokenize(text)) {
		if err := r.readPart(part); err != nil {
			return Parsed{}, err
		}
	}
	p, err := r.result()
	if err != nil {
		return Parsed{}, err
	}
	return p, nil
}

// ---- tokens ----

type token struct {
	low        string // lower-cased word, or the quoted text for a quote
	start, end int    // byte span in the original text, quotes included
	quoted     bool
	sep        bool
}

var numUnit = regexp.MustCompile(`^([0-9]+)([a-z]+)$`)

func isSpecial(r rune) bool {
	switch r {
	case ',', ';', '+', '&', '→', '>', '<', '"', '“':
		return true
	}
	return false
}

// tokenize cuts text into words, quoted texts, operators and separators.
func tokenize(text string) []token {
	var toks []token
	i := 0
	for i < len(text) {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case unicode.IsSpace(r):
			i += size
		case r == '"' || r == '“':
			if q, ok := quoted(text, i, size); ok {
				toks = append(toks, q)
				i = q.end
				continue
			}
			toks = append(toks, token{low: string(r), start: i, end: i + size})
			i += size
		case r == ',' || r == ';' || r == '+' || r == '&' || r == '→':
			toks = append(toks, token{sep: true, start: i, end: i + size})
			i += size
		case r == '-' && strings.HasPrefix(text[i:], "->"):
			toks = append(toks, token{sep: true, start: i, end: i + 2})
			i += 2
		case r == '>' && strings.HasPrefix(text[i:], ">="):
			toks = append(toks, token{low: ">=", start: i, end: i + 2})
			i += 2
		case r == '>' || r == '<':
			toks = append(toks, token{low: string(r), start: i, end: i + 1})
			i++
		default:
			j := i
			for j < len(text) {
				r2, s2 := utf8.DecodeRuneInString(text[j:])
				if unicode.IsSpace(r2) || isSpecial(r2) || strings.HasPrefix(text[j:], "->") {
					break
				}
				j += s2
			}
			toks = append(toks, wordTokens(text, i, j)...)
			i = j
		}
	}
	return toks
}

// quoted reads a quoted text opened at i, if it is closed.
func quoted(text string, i, size int) (token, bool) {
	rest := text[i+size:]
	k := strings.IndexAny(rest, "\"”")
	if k < 0 {
		return token{}, false
	}
	_, closeSize := utf8.DecodeRuneInString(rest[k:])
	return token{low: rest[:k], start: i, end: i + size + k + closeSize, quoted: true}, true
}

// wordTokens is one word, a separator word, or a count glued to its unit (30d).
func wordTokens(text string, i, j int) []token {
	low := strings.ToLower(text[i:j])
	if low == "and" || low == "then" {
		return []token{{sep: true, start: i, end: j}}
	}
	if m := numUnit.FindStringSubmatch(low); m != nil {
		if _, ok := units[m[2]]; ok {
			mid := i + len(m[1])
			return []token{{low: m[1], start: i, end: mid}, {low: m[2], start: mid, end: j}}
		}
	}
	return []token{{low: low, start: i, end: j}}
}

func splitParts(toks []token) [][]token {
	var parts [][]token
	var cur []token
	for _, t := range toks {
		if t.sep {
			parts = append(parts, cur)
			cur = nil
			continue
		}
		cur = append(cur, t)
	}
	return append(parts, cur)
}

// ---- vocabulary ----

var filler = setOf("torrents", "torrent", "shows", "show", "that", "are", "is", "the",
	"them", "they", "their", "it", "if", "ago", "data", "which", "with", "all", "my")

var states = map[string]string{
	"finished": StateFinished, "completed": StateFinished, "complete": StateFinished, "done": StateFinished,
	"seeding": StateSeeding,
	"stopped": StateStopped, "paused": StateStopped,
	"arriving": StateArriving, "downloading": StateArriving,
	"problem": StateProblem, "problems": StateProblem, "error": StateProblem, "errors": StateProblem, "broken": StateProblem,
}

var finishedClock = setOf("finished", "completed", "done")

var units = map[string]string{
	"day": "days", "days": "days", "d": "days",
	"week": "weeks", "weeks": "weeks", "w": "weeks", "wk": "weeks", "wks": "weeks",
	"month": "months", "months": "months", "mo": "months",
}

type phrase struct {
	words []string
	value string
}

func phrases(m map[string]string) []phrase {
	var ps []phrase
	for k, v := range m {
		ps = append(ps, phrase{strings.Fields(k), v})
	}
	return ps
}

var ageOps = phrases(map[string]string{
	"more than": "more", "over": "more", "older than": "more", ">": "more", "at least": "more",
	"less than": "less", "under": "less", "newer than": "less", "within": "less", "in the last": "less", "<": "less",
})

var ratioOps = phrases(map[string]string{
	"at least": "atLeast", "over": "atLeast", "above": "atLeast", ">": "atLeast", ">=": "atLeast",
	"under": "under", "below": "under", "<": "under",
})

var ratioNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$|^\.[0-9]+$`)

func setOf(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// word is the lower-cased word at i, or "" past the end or on a quote.
func word(toks []token, i int) string {
	if i < 0 || i >= len(toks) || toks[i].quoted {
		return ""
	}
	return toks[i].low
}

func hasWords(toks []token, i int, words ...string) bool {
	for k, w := range words {
		if word(toks, i+k) != w {
			return false
		}
	}
	return true
}

// longestPhrase is the longest phrase starting at i: its value and length.
func longestPhrase(toks []token, i int, ps []phrase) (string, int) {
	best, n := "", 0
	for _, p := range ps {
		if len(p.words) > n && hasWords(toks, i, p.words...) {
			best, n = p.value, len(p.words)
		}
	}
	return best, n
}

// ---- actions ----

type atom int

const (
	atomStop atom = iota + 1
	atomRemove
	atomRemoveData
	atomKeepFiles
)

// combine folds one more action word into what was read so far.
// "remove" + "delete data" is removeData; "remove" + "keep files" is remove.
func combine(cur, a atom) (atom, bool) {
	if cur == 0 || cur == a {
		return a, true
	}
	switch {
	case cur == atomRemove && (a == atomRemoveData || a == atomKeepFiles):
		return a, true
	case a == atomRemove && (cur == atomRemoveData || cur == atomKeepFiles):
		return cur, true
	}
	return cur, false
}

// keepFiles matches "keep files", "keep the files", "keep data" at i.
func keepFiles(toks []token, i int) int {
	if word(toks, i) != "keep" {
		return 0
	}
	for j := i + 1; j < len(toks); j++ {
		switch w := word(toks, j); {
		case w == "files" || w == "data":
			return j + 1 - i
		case !filler[w] || w == "":
			return 0
		}
	}
	return 0
}

// ---- matching ----

type kind int

const (
	kindAction kind = iota + 1
	kindRatio
	kindName
	kindNameAfter // "in the name", which names the words before it
	kindAge
	kindState
	kindLabel
	kindNoSuchLabel
	kindBadName // an unquoted name holding words the vocabulary knows
)

type match struct {
	kind  kind
	n     int // tokens used
	atoms []atom
	ratio Ratio
	name  string
	age   Age // Clock "" when no clock word was given
	state string
	label string
}

type reader struct {
	text   string
	labels []labelWords

	label    *string
	state    string
	age      *Age
	ratio    *Ratio
	name     *string
	action   atom
	clockFin bool // an age read with a finished clock word
}

type labelWords struct {
	stored string
	words  []string
}

func newReader(text string, labels []string) *reader {
	r := &reader{text: text}
	for _, l := range labels {
		toks := tokenize(l)
		if len(toks) == 0 {
			continue
		}
		lw := labelWords{stored: l}
		for _, t := range toks {
			if t.sep || t.quoted {
				lw.words = nil
				break
			}
			lw.words = append(lw.words, t.low)
		}
		if lw.words != nil {
			r.labels = append(r.labels, lw)
		}
	}
	return r
}

// matchAt tries, in order, action, ratio, name, age, state and label at i.
// In probe mode an open-ended phrase ("named X", "labelled X") matches on its
// first word alone, so it can mark where another phrase's words stop.
func (r *reader) matchAt(toks []token, i int, probe bool) (match, bool) {
	for _, try := range []func([]token, int, bool) (match, bool){
		r.matchAction, r.matchRatio, r.matchName, r.matchAge, r.matchState, r.matchLabel,
	} {
		if m, ok := try(toks, i, probe); ok {
			return m, true
		}
	}
	return match{}, false
}

func (r *reader) matchAction(toks []token, i int, _ bool) (match, bool) {
	switch w := word(toks, i); w {
	case "stop", "pause":
		return match{kind: kindAction, n: 1, atoms: []atom{atomStop}}, true
	case "keep":
		if n := keepFiles(toks, i); n > 0 {
			return match{kind: kindAction, n: n, atoms: []atom{atomKeepFiles}}, true
		}
	case "remove", "delete":
		m := match{kind: kindAction, atoms: []atom{atomRemove}}
		j := i + 1
	loop:
		for j < len(toks) {
			switch w := word(toks, j); {
			case w == "remove" || w == "delete":
				j++
			case w == "files" || w == "data":
				m.atoms = append(m.atoms, atomRemoveData)
				j++
			case w == "keep":
				n := keepFiles(toks, j)
				if n == 0 {
					break loop
				}
				m.atoms = append(m.atoms, atomKeepFiles)
				j += n
			case w != "" && filler[w]:
				j++
			default:
				break loop
			}
		}
		m.n = j - i
		return m, true
	}
	return match{}, false
}

func (r *reader) matchRatio(toks []token, i int, _ bool) (match, bool) {
	if word(toks, i) != "ratio" {
		return match{}, false
	}
	op, n := longestPhrase(toks, i+1, ratioOps)
	if n == 0 {
		return match{}, false
	}
	num := word(toks, i+1+n)
	if count, used, ok := spelledNumber(toks, i+1+n); ok {
		if float64(count) > maxRatio {
			return match{}, false
		}
		return match{kind: kindRatio, n: n + 1 + used, ratio: Ratio{Op: op, Value: float64(count)}}, true
	}
	if !ratioNumber.MatchString(num) {
		return match{}, false
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || v < 0 || v > maxRatio {
		return match{}, false
	}
	return match{kind: kindRatio, n: n + 2, ratio: Ratio{Op: op, Value: v}}, true
}

func (r *reader) matchName(toks []token, i int, probe bool) (match, bool) {
	if i < len(toks) && toks[i].quoted {
		return r.nameValue(toks, i, 0, probe)
	}
	switch {
	case hasWords(toks, i, "name", "contains"):
		return r.nameValue(toks, i+2, 2, probe)
	case hasWords(toks, i, "named"), hasWords(toks, i, "containing"):
		return r.nameValue(toks, i+1, 1, probe)
	case hasWords(toks, i, "in", "the", "name"):
		return match{kind: kindNameAfter, n: 3}, true
	}
	return match{}, false
}

// nameValue reads the name at j, after lead words of a name phrase: a quoted
// text, or the words up to the next phrase the vocabulary knows.
func (r *reader) nameValue(toks []token, j, lead int, probe bool) (match, bool) {
	if j < len(toks) && toks[j].quoted {
		if strings.TrimSpace(toks[j].low) == "" {
			return match{}, false
		}
		n := lead + 1
		if hasWords(toks, j+1, "in", "the", "name") {
			n += 3
		}
		return match{kind: kindName, n: n, name: toks[j].low}, true
	}
	if lead == 0 {
		return match{}, false
	}
	if probe {
		return match{kind: kindName, n: lead}, true
	}
	// An unquoted name is the rest of its part, as typed. If a word of it is
	// one the vocabulary knows, it can't be told from the rest: ask for quotes.
	if j >= len(toks) {
		return match{}, false
	}
	text := r.span(toks, j, len(toks))
	for k := j; k < len(toks); k++ {
		if toks[k].quoted || filler[word(toks, k)] {
			return match{kind: kindBadName, n: lead + len(toks) - j, name: text}, true
		}
		if _, ok := r.matchAt(toks, k, true); ok {
			return match{kind: kindBadName, n: lead + len(toks) - j, name: text}, true
		}
	}
	return match{kind: kindName, n: lead + len(toks) - j, name: text}, true
}

func (r *reader) matchAge(toks []token, i int, _ bool) (match, bool) {
	clock, j := "", i
	switch w := word(toks, i); {
	case w == "added":
		clock, j = "added", i+1
	case finishedClock[w]:
		clock, j = "finished", i+1
	}
	op, n := longestPhrase(toks, j, ageOps)
	if n == 0 {
		return match{}, false
	}
	j += n
	count, used := 0, 1
	switch w := word(toks, j); {
	case w == "a" || w == "an":
		count = 1
	case w != "" && strings.Trim(w, "0123456789") == "":
		if len(w) > 4 {
			return match{}, false
		}
		count, _ = strconv.Atoi(w)
	default:
		var ok bool
		if count, used, ok = spelledNumber(toks, j); !ok {
			return match{}, false
		}
	}
	if count < 1 || count > maxAgeN {
		return match{}, false
	}
	unit, ok := units[word(toks, j+used)]
	if !ok {
		return match{}, false
	}
	return match{kind: kindAge, n: j + used + 1 - i, age: Age{Clock: clock, Op: op, N: count, Unit: unit}}, true
}

var smallNumbers = map[string]int{
	"zero": 0, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9,
	"ten": 10, "eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16,
	"seventeen": 17, "eighteen": 18, "nineteen": 19,
}

var tens = map[string]int{
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
}

// spelledNumber reads a whole number written as words at i, from "zero" to
// "ninety-nine" ("twenty-one" and "twenty one" both count), and says how many
// tokens it took.
func spelledNumber(toks []token, i int) (value, used int, ok bool) {
	w := word(toks, i)
	if v, found := smallNumbers[w]; found {
		return v, 1, true
	}
	if t, u, cut := strings.Cut(w, "-"); cut {
		tv, tok := tens[t]
		uv, uok := smallNumbers[u]
		if tok && uok && uv >= 1 && uv <= 9 {
			return tv + uv, 1, true
		}
		return 0, 0, false
	}
	tv, found := tens[w]
	if !found {
		return 0, 0, false
	}
	if uv, uok := smallNumbers[word(toks, i+1)]; uok && uv >= 1 && uv <= 9 {
		return tv + uv, 2, true
	}
	return tv, 1, true
}

func (r *reader) matchState(toks []token, i int, _ bool) (match, bool) {
	if s, ok := states[word(toks, i)]; ok {
		return match{kind: kindState, n: 1, state: s}, true
	}
	return match{}, false
}

func (r *reader) matchLabel(toks []token, i int, probe bool) (match, bool) {
	switch w := word(toks, i); {
	case w == "unlabelled" || w == "unlabeled":
		return match{kind: kindLabel, n: 1, label: ""}, true
	case hasWords(toks, i, "no", "label"):
		return match{kind: kindLabel, n: 2, label: ""}, true
	case w == "labelled" || w == "labeled" || w == "label":
		if probe {
			return match{kind: kindLabel, n: 1}, true
		}
		if l, n := r.longestLabel(toks, i+1); n > 0 {
			return match{kind: kindLabel, n: n + 1, label: l}, true
		}
		end := r.openEnd(toks, i+1)
		if end == i+1 {
			return match{}, false
		}
		return match{kind: kindNoSuchLabel, n: end - i, label: r.span(toks, i+1, end)}, true
	}
	if l, n := r.longestLabel(toks, i); n > 0 {
		return match{kind: kindLabel, n: n, label: l}, true
	}
	return match{}, false
}

// longestLabel is the existing label with the most words that starts at i.
func (r *reader) longestLabel(toks []token, i int) (string, int) {
	best, n := "", 0
	for _, l := range r.labels {
		if len(l.words) > n && hasWords(toks, i, l.words...) {
			best, n = l.stored, len(l.words)
		}
	}
	return best, n
}

// openEnd is where an open-ended value starting at j stops: before the next
// phrase the vocabulary knows, with filler trimmed from its end.
func (r *reader) openEnd(toks []token, j int) int {
	end := j
	for end < len(toks) {
		if _, ok := r.matchAt(toks, end, true); ok {
			break
		}
		end++
	}
	for end > j && filler[word(toks, end-1)] {
		end--
	}
	return end
}

// span is the original text of toks[a:b], as typed.
func (r *reader) span(toks []token, a, b int) string {
	return r.text[toks[a].start:toks[b-1].end]
}

// ---- reading a part ----

func (r *reader) readPart(toks []token) *ParseError {
	// A whole part that is an existing label is that label, even when it is
	// spelled like an action or a state.
	var rest []token
	for _, t := range toks {
		if t.quoted || !filler[t.low] {
			rest = append(rest, t)
		}
	}
	if len(rest) > 0 {
		if l, n := r.longestLabel(rest, 0); n == len(rest) {
			return r.apply(match{kind: kindLabel, label: l})
		}
	}
	used := make([]bool, len(toks))
	nameEnd := -1 // index just past the last name read in this part
	for i := 0; i < len(toks); {
		m, ok := r.matchAt(toks, i, false)
		if !ok {
			i++
			continue
		}
		if m.kind == kindNameAfter {
			a := i
			for a > 0 && !used[a-1] {
				a--
			}
			for a < i && filler[word(toks, a)] {
				a++
			}
			switch {
			case a < i:
				m = match{kind: kindName, n: m.n, name: r.span(toks, a, i)}
				for k := a; k < i; k++ {
					used[k] = true
				}
			case nameEnd == i:
				m = match{n: m.n} // the name before it was quoted or named
			default:
				i++
				continue
			}
		}
		if err := r.apply(m); err != nil {
			return err
		}
		for k := i; k < i+m.n; k++ {
			used[k] = true
		}
		i += m.n
		if m.kind == kindName {
			nameEnd = i
		}
	}
	if words := r.leftover(toks, used); words != "" {
		return &ParseError{Message: `Can't work out "` + words + `".`, Words: words}
	}
	return nil
}

// leftover is the words nothing understood, as typed. Each run of unread
// words is shown with filler trimmed from its ends.
func (r *reader) leftover(toks []token, used []bool) string {
	var runs []string
	for i := 0; i < len(toks); {
		if used[i] {
			i++
			continue
		}
		j := i
		for j < len(toks) && !used[j] {
			j++
		}
		a, b := i, j
		for a < b && filler[word(toks, a)] && !toks[a].quoted {
			a++
		}
		for b > a && filler[word(toks, b-1)] && !toks[b-1].quoted {
			b--
		}
		if a < b {
			runs = append(runs, r.span(toks, a, b))
		}
		i = j
	}
	return strings.Join(runs, " ")
}

func clash(what string) *ParseError {
	return &ParseError{Message: "That names two " + what + ". Use one."}
}

func (r *reader) apply(m match) *ParseError {
	switch m.kind {
	case kindAction:
		for _, a := range m.atoms {
			next, ok := combine(r.action, a)
			if !ok {
				return clash("actions")
			}
			r.action = next
		}
	case kindRatio:
		if r.ratio != nil && *r.ratio != m.ratio {
			return clash("ratios")
		}
		r.ratio = &m.ratio
	case kindName:
		if r.name != nil && *r.name != m.name {
			return clash("names")
		}
		r.name = &m.name
	case kindAge:
		if r.age != nil && *r.age != m.age {
			return clash("ages")
		}
		r.age = &m.age
		if m.age.Clock == "finished" {
			r.clockFin = true
		}
	case kindState:
		if r.state != "" && r.state != m.state {
			return clash("states")
		}
		r.state = m.state
	case kindLabel:
		if r.label != nil && *r.label != m.label {
			return clash("labels")
		}
		r.label = &m.label
	case kindNoSuchLabel:
		return &ParseError{Message: `There's no label "` + m.label + `".`}
	case kindBadName:
		return &ParseError{Message: `Can't work out "` + m.name + `".`, Words: m.name}
	}
	return nil
}

// result settles the defaults once every part is read: a finished clock word
// with no other state means finished torrents, and an age with no clock word
// counts from finishing for finished torrents, otherwise from adding.
func (r *reader) result() (Parsed, *ParseError) {
	s := Sentence{Label: r.label, State: r.state, Age: r.age, Ratio: r.ratio}
	if s.State == "" {
		s.State = StateAny
		if r.clockFin {
			s.State = StateFinished
		}
	}
	if s.Age != nil && s.Age.Clock == "" {
		if s.State == StateFinished {
			s.Age.Clock = "finished"
		} else {
			s.Age.Clock = "added"
		}
	}
	if r.name != nil {
		s.Name = *r.name
	}
	action := ActionNone
	switch r.action {
	case atomStop:
		action = ActionStop
	case atomRemove, atomKeepFiles:
		action = ActionRemove
	case atomRemoveData:
		action = ActionRemoveData
	}
	if err := s.Validate(); err != nil {
		return Parsed{}, &ParseError{Message: err.Error()}
	}
	return Parsed{Sentence: s, Action: action}, nil
}
