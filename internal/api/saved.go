package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"getagos.app/agos/internal/attention"
	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/db"
	"getagos.app/agos/internal/mover"
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/rules"
	"getagos.app/agos/internal/shadow"
	"getagos.app/agos/internal/state"
)

const (
	keyHoldLabel   = "holdLabel"
	maxSavedNameLn = 60
	maxSaved       = 50
)

// holdLabel is the label whose torrents no rule may touch. "" means off.
func (s *server) holdLabel() string { return HoldLabel(s.deps.DB) }

// HoldLabel reads the hold label from the settings.
func HoldLabel(d *db.DB) string { return d.GetDefault(keyHoldLabel, "") }

type savedBody struct {
	ID       int64          `json:"id"`
	Name     string         `json:"name"`
	Sentence rules.Sentence `json:"sentence"`
	Action   string         `json:"action"`
	Enabled  bool           `json:"enabled"`
	Created  int64          `json:"created"`
	Text     string         `json:"text"`  // rules.Describe(sentence)
	Count    int            `json:"count"` // matches now
	Size     int64          `json:"size"`
	// Shadow is the rule's first-week record; nil for a filter.
	Shadow *shadow.Report `json:"shadow"`
}

type savedRequest struct {
	Name     string         `json:"name"`
	Sentence rules.Sentence `json:"sentence"`
	Action   string         `json:"action"`
	Enabled  *bool          `json:"enabled"` // nil = true
}

// evaluate is what a sentence matches in the list now. Only a rule (action
// set) honours the hold label; a filter only shows.
func (s *server) evaluate(sen rules.Sentence, action string) rules.Result {
	hold := ""
	if action != rules.ActionNone {
		hold = s.holdLabel()
	}
	return rules.Evaluate(sen, s.deps.Store.Snapshot().Torrents, s.deps.Clock().Unix(), hold)
}

// ruleSet is what a rule's card offers now: its matches in snap, less any
// torrent that already has an action pending or running, and the fingerprint
// of that set with the rule's action. Home's card, run and snooze all use it,
// so a click acts only on what the card showed, and a removal already queued
// is never offered, or queued, a second time.
//
// A torrent an action changed after snap's list was asked for (snap.Stale) is
// left out too until the next poll: the list may not show the change yet, and
// counting it would make the card and the run disagree for no real change.
// excluded is how many torrents were left out for either reason.
func (s *server) ruleSet(sen rules.Sentence, action string, snap state.Snapshot, now int64) (res rules.Result, fp string, excluded int) {
	busy := map[string]bool{}
	for _, u := range s.deps.Queue.Pending() {
		if u.Hash != "" {
			busy[u.Hash] = true
		}
	}
	for h := range snap.Stale {
		busy[h] = true
	}
	list := snap.Torrents
	if len(busy) > 0 {
		list = make([]client.Torrent, 0, len(snap.Torrents))
		for _, t := range snap.Torrents {
			if busy[t.Hash] {
				excluded++
			} else {
				list = append(list, t)
			}
		}
	}
	res = rules.Evaluate(sen, list, now, s.holdLabel())
	return res, rules.Fingerprint(action, res.Hashes), excluded
}

func (s *server) savedBody(row db.Saved) (savedBody, error) {
	var sen rules.Sentence
	if err := json.Unmarshal([]byte(row.Sentence), &sen); err != nil {
		return savedBody{}, err
	}
	res := s.evaluate(sen, row.Action)
	b := savedBody{
		ID: row.ID, Name: row.Name, Sentence: sen, Action: row.Action, Enabled: row.Enabled,
		Created: row.Created, Text: rules.Describe(sen), Count: res.Count, Size: res.Size,
	}
	if row.Action != rules.ActionNone {
		picks, err := s.deps.DB.RulePicks(row.ID)
		if err != nil {
			return savedBody{}, err
		}
		rep := shadow.Summarise(picks, row.Created, s.deps.Clock().Unix())
		b.Shadow = &rep
	}
	return b, nil
}

func (s *server) listSaved(w http.ResponseWriter, _ *http.Request, _ auth.User) {
	rows, err := s.deps.DB.ListSaved()
	if err != nil {
		s.log().Error("listing saved filters", "err", err)
		writeError(w, http.StatusInternalServerError, "Agos couldn't read the saved filters.")
		return
	}
	out := []savedBody{}
	for _, row := range rows {
		b, err := s.savedBody(row)
		if err != nil {
			s.log().Error("reading a saved filter", "id", row.ID, "err", err)
			continue
		}
		out = append(out, b)
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": out})
}

// checkSaved validates a request. id is 0 for a new item. It returns the
// trimmed name, or the status and message to answer with.
func (s *server) checkSaved(req savedRequest, id int64) (string, int, string) {
	name := strings.TrimSpace(req.Name)
	switch {
	case name == "":
		return "", http.StatusBadRequest, "Give it a name."
	case utf8.RuneCountInString(name) > maxSavedNameLn:
		return "", http.StatusBadRequest, "Keep the name under 60 characters."
	}
	if err := req.Sentence.Validate(); err != nil {
		return "", http.StatusBadRequest, err.Error()
	}
	if !rules.ValidAction(req.Action) {
		return "", http.StatusBadRequest, fmt.Sprintf("There is no action called %s.", quote(req.Action))
	}
	if hold, l := s.holdLabel(), req.Sentence.Label; req.Action != rules.ActionNone && hold != "" && l != nil && strings.EqualFold(hold, *l) {
		return "", http.StatusBadRequest, fmt.Sprintf("Torrents labelled %s are held. No rule can touch them.", quote(*l))
	}
	if req.Action != rules.ActionNone && !req.Sentence.HasCondition() {
		return "", http.StatusUnprocessableEntity, noCondition
	}
	rows, err := s.deps.DB.ListSaved()
	if err != nil {
		s.log().Error("listing saved filters", "err", err)
		return "", http.StatusInternalServerError, "Agos couldn't read the saved filters."
	}
	for _, row := range rows {
		if row.ID != id && strings.EqualFold(row.Name, name) {
			return "", http.StatusConflict, fmt.Sprintf("There is already one called %s.", quote(name))
		}
	}
	if id == 0 && len(rows) >= maxSaved {
		return "", http.StatusBadRequest, "50 saved filters is the limit. Delete one first."
	}
	return name, 0, ""
}

func (s *server) rowFor(req savedRequest, name string) (db.Saved, bool) {
	raw, err := json.Marshal(req.Sentence)
	if err != nil {
		return db.Saved{}, false
	}
	return db.Saved{Name: name, Sentence: string(raw), Action: req.Action, Enabled: req.Enabled == nil || *req.Enabled}, true
}

func (s *server) createSaved(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req savedRequest
	if !readJSON(w, r, &req) {
		return
	}
	name, status, msg := s.checkSaved(req, 0)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	row, ok := s.rowFor(req, name)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Agos couldn't save that.")
		return
	}
	row.Created = s.deps.Clock().Unix()
	id, err := s.deps.DB.CreateSaved(row)
	if err != nil {
		s.log().Error("saving a filter", "err", err)
		writeError(w, http.StatusInternalServerError, "Agos couldn't save that.")
		return
	}
	row.ID = id
	s.writeSaved(w, http.StatusCreated, row)
}

func (s *server) writeSaved(w http.ResponseWriter, status int, row db.Saved) {
	b, err := s.savedBody(row)
	if err != nil {
		s.log().Error("reading a saved filter", "id", row.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	writeJSON(w, status, b)
}

const (
	noSuchSaved = "That saved filter no longer exists."
	noCondition = "A rule needs at least one condition, or it would act on every torrent."
)

func savedID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func (s *server) updateSaved(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := savedID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchSaved)
		return
	}
	var req savedRequest
	if !readJSON(w, r, &req) {
		return
	}
	_, found, err := s.deps.DB.GetSaved(id)
	if err != nil {
		s.log().Error("reading a saved filter", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, noSuchSaved)
		return
	}
	name, status, msg := s.checkSaved(req, id)
	if status != 0 {
		writeError(w, status, msg)
		return
	}
	row, ok := s.rowFor(req, name)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Agos couldn't save that.")
		return
	}
	row.ID = id
	// The row the change rests on is read in the same step that writes it.
	updated := false
	err = s.deps.DB.InTx(func(tx db.ShadowTx) error {
		cur, found, err := tx.GetSaved(id)
		if err != nil || !found {
			return err
		}
		restart := row.Action != rules.ActionNone && (cur.Action == rules.ActionNone || !sameSentence(cur.Sentence, row.Sentence))
		row.Created = cur.Created
		// "Not now" holds through a rename or an off-and-on; a new sentence
		// or action is a new card.
		if cur.Action == row.Action && sameSentence(cur.Sentence, row.Sentence) {
			row.Snoozed = cur.Snoozed
		}
		if restart {
			row.Created = s.deps.Clock().Unix()
		}
		if updated, err = tx.UpdateSaved(row); err != nil || !updated {
			return err
		}
		if restart || row.Action == rules.ActionNone {
			if err := tx.DeleteRulePicks(id); err != nil {
				return err
			}
		}
		if restart {
			return tx.RestartSaved(id, row.Created)
		}
		return nil
	})
	if err != nil {
		s.log().Error("saving a filter", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "Agos couldn't save that.")
		return
	}
	if !updated {
		writeError(w, http.StatusNotFound, noSuchSaved)
		return
	}
	s.writeSaved(w, http.StatusOK, row)
}

func (s *server) deleteSaved(w http.ResponseWriter, r *http.Request, _ auth.User) {
	id, ok := savedID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchSaved)
		return
	}
	err := s.deps.DB.InTx(func(tx db.ShadowTx) error {
		if err := tx.DeleteSaved(id); err != nil {
			return err
		}
		return tx.DeleteRulePicks(id)
	})
	if err != nil {
		s.log().Error("deleting a saved filter", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "Agos couldn't delete that.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type parseRequest struct {
	Text string `json:"text"`
}

// parseSaved reads typed text with the fixed vocabulary. It stores nothing.
func (s *server) parseSaved(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req parseRequest
	if !readJSON(w, r, &req) {
		return
	}
	snap := s.deps.Store.Snapshot()
	seen := map[string]bool{}
	labels := []string{}
	for _, t := range snap.Torrents {
		if t.Label != "" && !seen[t.Label] {
			seen[t.Label] = true
			labels = append(labels, t.Label)
		}
	}
	p, perr := rules.Parse(req.Text, labels)
	if perr != nil {
		writeJSON(w, http.StatusUnprocessableEntity, perr)
		return
	}
	res := s.evaluate(p.Sentence, p.Action)
	writeJSON(w, http.StatusOK, map[string]any{
		"sentence": p.Sentence, "action": p.Action, "text": rules.Describe(p.Sentence),
		"count": res.Count, "size": res.Size,
	})
}

const (
	noSuchRule = "That rule no longer exists."
	ruleOff    = "That rule is switched off."
)

// ruleFor loads the rule a /api/rules/{id} request names. A filter (no
// action) is not a rule. It writes the error reply itself and reports false.
func (s *server) ruleFor(w http.ResponseWriter, r *http.Request) (db.Saved, rules.Sentence, bool) {
	id, ok := savedID(r)
	if !ok {
		writeError(w, http.StatusNotFound, noSuchRule)
		return db.Saved{}, rules.Sentence{}, false
	}
	row, found, err := s.deps.DB.GetSaved(id)
	if err != nil {
		s.log().Error("reading a saved filter", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return db.Saved{}, rules.Sentence{}, false
	}
	if !found || row.Action == rules.ActionNone {
		writeError(w, http.StatusNotFound, noSuchRule)
		return db.Saved{}, rules.Sentence{}, false
	}
	var sen rules.Sentence
	if err := json.Unmarshal([]byte(row.Sentence), &sen); err != nil {
		s.log().Error("reading a saved filter", "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return db.Saved{}, rules.Sentence{}, false
	}
	return row, sen, true
}

const (
	noFingerprint = "Look at the rule again before you act on it."
	listChanged   = "The list changed. Look again."
	rtSilent      = "rtorrent hasn't answered, so nothing was done."
)

// ruleRequest is the body of a run or snooze: the fingerprint of the set the
// card showed (attention.RuleInfo.Fingerprint).
type ruleRequest struct {
	Fingerprint string `json:"fingerprint"`
}

// readRuleRequest reads the body; an empty one has no fingerprint. It writes
// the error reply itself and reports false.
func readRuleRequest(w http.ResponseWriter, r *http.Request) (ruleRequest, bool) {
	var req ruleRequest
	if r.ContentLength == 0 {
		return req, true
	}
	return req, readJSON(w, r, &req)
}

// sameList checks that the card the person acted on showed the action and the
// set the rule offers now (server.ruleSet). On a mismatch it answers 409 with
// the rule's card as it stands now, nil when the rule matches nothing, so the
// page can redraw it without asking again. It writes the error reply itself
// and reports false.
func (s *server) sameList(w http.ResponseWriter, row db.Saved, sent string, card *attention.RuleInfo, excluded int) bool {
	now := ""
	if card != nil {
		now = card.Fingerprint
	}
	switch {
	case sent == "":
		writeError(w, http.StatusBadRequest, noFingerprint)
		return false
	case sent != now:
		count := 0
		if card != nil {
			count = card.Count
		}
		// Hashes and names stay out of the log: the fingerprints' heads are
		// enough to tell two lists apart.
		s.log().Info("a rule's list changed before the click", "rule", row.ID, "count", count,
			"excluded", excluded, "sent", head8(sent), "now", head8(now))
		writeJSON(w, http.StatusConflict, staleBody{Error: listChanged, Stale: true, Current: card})
		return false
	}
	return true
}

// staleBody is the 409 a run or snooze gets when the list changed.
type staleBody struct {
	Error   string              `json:"error"`
	Stale   bool                `json:"stale"`
	Current *attention.RuleInfo `json:"current"`
}

func head8(fp string) string {
	if len(fp) > 8 {
		return fp[:8]
	}
	return fp
}

// runRule evaluates a rule against the list now and, if that is the list the
// card showed, queues its action for each torrent. A torrent being moved, or
// whose removal the usual checks refuse, is skipped rather than failing the
// run.
func (s *server) runRule(w http.ResponseWriter, r *http.Request, _ auth.User) {
	req, ok := readRuleRequest(w, r)
	if !ok {
		return
	}
	row, sen, ok := s.ruleFor(w, r)
	if !ok {
		return
	}
	if !row.Enabled {
		writeError(w, http.StatusConflict, ruleOff)
		return
	}
	snap := s.deps.Store.Snapshot()
	if !snap.RtOK {
		// The list is the last one rtorrent gave; acting on it now would queue
		// actions that fail later.
		writeError(w, http.StatusServiceUnavailable, rtSilent)
		return
	}
	card, res, excluded := s.ruleCard(row, sen, snap, s.diskReadings(), s.deps.Clock().Unix())
	if !s.sameList(w, row, req.Fingerprint, card, excluded) {
		return
	}
	byHash := make(map[string]int, len(snap.Torrents))
	for i, t := range snap.Torrents {
		byHash[t.Hash] = i
	}
	by := ", by the rule " + quote(row.Name)
	var actions []queue.Action
	skipped := 0
	skip := func(hash string, err error) {
		s.log().Warn("a rule skipped a torrent", "rule", row.ID, "hash", hash, "err", err)
		skipped++
	}
	for _, h := range res.Hashes {
		t := snap.Torrents[byHash[h]]
		if s.deps.Mover.Moving(h) {
			skip(h, mover.ErrMoving)
			continue
		}
		var a queue.Action
		var err error
		switch row.Action {
		case rules.ActionRemoveData:
			a, err = s.removeActionAmong(t, true, snap.Torrents, by)
		case rules.ActionRemove:
			a, err = s.removeActionAmong(t, false, nil, by)
		case rules.ActionStop:
			a, err = s.action(actionRequest{Kind: "stop"}, t, nil)
			if err == nil {
				stop := a.Do
				a.Do = func(ctx context.Context) error {
					if err := stop(ctx); err != nil {
						return err
					}
					s.record("stopped", t, strings.TrimPrefix(by, ", "))
					return nil
				}
			}
		}
		if err != nil {
			skip(h, err)
			continue
		}
		actions = append(actions, a)
	}
	ids := make([]string, 0, len(actions))
	for _, a := range actions {
		ids = append(ids, s.deps.Queue.Enqueue(a))
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ids": ids, "count": len(ids), "skipped": skipped})
}

// snoozeRule hides a rule's card until what it matches changes from the set
// the card showed.
func (s *server) snoozeRule(w http.ResponseWriter, r *http.Request, _ auth.User) {
	req, ok := readRuleRequest(w, r)
	if !ok {
		return
	}
	row, sen, ok := s.ruleFor(w, r)
	if !ok {
		return
	}
	card, _, excluded := s.ruleCard(row, sen, s.deps.Store.Snapshot(), s.diskReadings(), s.deps.Clock().Unix())
	if !s.sameList(w, row, req.Fingerprint, card, excluded) {
		return
	}
	if err := s.deps.DB.SnoozeSaved(row.ID, req.Fingerprint); err != nil {
		s.log().Error("snoozing a rule", "id", row.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sameSentence compares two stored sentences by what they say, not by spacing.
func sameSentence(a, b string) bool {
	var x, y rules.Sentence
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return a == b
	}
	return reflect.DeepEqual(x, y)
}

// shadowReport answers the rule's report and the lists behind its numbers.
func (s *server) shadowReport(w http.ResponseWriter, r *http.Request, _ auth.User) {
	row, _, ok := s.ruleFor(w, r)
	if !ok {
		return
	}
	picks, err := s.deps.DB.RulePicks(row.ID)
	if err != nil {
		s.log().Error("reading a shadow record", "id", row.ID, "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	now := s.deps.Clock().Unix()
	here, missed := shadow.Lists(picks, now)
	writeJSON(w, http.StatusOK, map[string]any{
		"report": shadow.Summarise(picks, row.Created, now), "stillHere": here, "missed": missed,
	})
}
