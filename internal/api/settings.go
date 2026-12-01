package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"getagos.app/agos/internal/auth"
)

// keyRTAddress is the one settings key that is read-only.
const keyRTAddress = "rtorrent"

// keyClientAddress is where the client is, for any client, and
// keyAutoManagement is qBittorrent's automatic torrent management default.
const (
	keyClientAddress  = "clientAddress"
	keyAutoManagement = "autoManagement"
)

func (s *server) settingsBody(ctx context.Context) map[string]any {
	body := map[string]any{
		keyExcludeLabel:   s.excludeLabel(),
		keyMinFreePercent: s.minFreePercent(),
		keyHoldLabel:      s.holdLabel(),
	}
	// Both are read-only: a PUT of either is refused as an unknown setting.
	if addr := publicAddress(s.deps.ClientAddress); addr != "" {
		body[keyClientAddress] = addr
		if s.isRtorrent() {
			body[keyRTAddress] = addr
		}
	}
	// Left out when the client has no such setting or it can't be read.
	if on, ok := s.autoManagement(ctx); ok {
		body[keyAutoManagement] = on
	}
	return body
}

func (s *server) getSettings(w http.ResponseWriter, r *http.Request, _ auth.User) {
	ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
	defer cancel()
	writeJSON(w, http.StatusOK, s.settingsBody(ctx))
}

// putSettings changes the settings named in the body and leaves the rest. A
// body with an unknown key or a bad value changes nothing.
func (s *server) putSettings(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req map[string]json.RawMessage
	if !readJSON(w, r, &req) {
		return
	}
	save := map[string]string{}
	for key, raw := range req {
		switch key {
		case keyMinFreePercent:
			var n float64
			if err := json.Unmarshal(raw, &n); err != nil || string(raw) == "null" || n < 0 || n > 50 {
				writeError(w, http.StatusBadRequest, "The disk warning must be a number from 0 to 50. 0 turns it off.")
				return
			}
			save[key] = strconv.FormatFloat(n, 'g', -1, 64)
		case keyExcludeLabel:
			var label string
			if err := json.Unmarshal(raw, &label); err != nil {
				writeError(w, http.StatusBadRequest, "The label to leave out must be text. Empty means none.")
				return
			}
			if err := s.checkLabel(label); err != nil {
				writeError(w, http.StatusBadRequest, s.labelRefusal("That label can't be used: it has a character rtorrent doesn't allow in labels."))
				return
			}
			save[key] = label
		case keyHoldLabel:
			var label string
			if err := json.Unmarshal(raw, &label); err != nil || s.checkLabel(label) != nil {
				writeError(w, http.StatusBadRequest, "That isn't a usable label.")
				return
			}
			save[key] = label
		default:
			writeError(w, http.StatusBadRequest, fmt.Sprintf("There is no setting called %s.", quote(key)))
			return
		}
	}
	for key, v := range save {
		if err := s.deps.DB.Set(key, v); err != nil {
			s.log().Error("saving a setting", "key", key, "err", err)
			writeError(w, http.StatusInternalServerError, "Agos couldn't save the settings.")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
	defer cancel()
	writeJSON(w, http.StatusOK, s.settingsBody(ctx))
}

type passwordRequest struct {
	Current string `json:"current"`
	New     string `json:"new"`
}

// password changes the signed-in user's password. It shares sign-in's limiter,
// since it is another way to guess the password, and a wrong current password
// counts as a failed attempt. On success every other session of the user ends.
func (s *server) password(w http.ResponseWriter, r *http.Request, u auth.User) {
	key := auth.ClientAddr(r)
	if wait := s.limiter.Begin(key); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "Too many attempts. Try again in a minute.")
		return
	}
	var req passwordRequest
	if !readJSON(w, r, &req) {
		s.limiter.Release(key)
		return
	}
	c, err := r.Cookie(s.cookie)
	if err != nil {
		s.limiter.Release(key)
		writeError(w, http.StatusUnauthorized, "Sign in to continue.")
		return
	}
	err = s.deps.Auth.ChangePassword(u.ID, req.Current, req.New, c.Value)
	var input *auth.InputError
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.limiter.Fail(key)
		writeError(w, http.StatusForbidden, "That isn't your current password.")
	case errors.As(err, &input):
		s.limiter.Release(key)
		writeError(w, http.StatusBadRequest, input.Error())
	case err != nil:
		s.limiter.Release(key)
		s.log().Error("changing a password", "err", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
	default:
		s.limiter.Release(key)
		w.WriteHeader(http.StatusNoContent)
	}
}
