package api

import (
	"context"
	"errors"
	"net/http"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
)

// retrySignIn asks a client that refused the user name and password to sign in
// once more. Only a person's click gets here: qBittorrent bans an address after
// a few wrong sign-ins, so nothing retries on a timer.
func (s *server) retrySignIn(w http.ResponseWriter, r *http.Request, _ auth.User) {
	rs, ok := s.deps.Client.(client.SignInRetrier)
	if !ok {
		s.notAvailable(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
	defer cancel()
	err := rs.RetrySignIn(ctx)
	switch {
	case err == nil:
		s.deps.Store.Resume()
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, client.ErrSignInRefused):
		writeError(w, http.StatusConflict, s.clientName()+" refused the name or password.")
	case errors.Is(err, client.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded):
		// The sign-in itself was not refused, so the client is no longer in
		// that state; let the poller go on and meet whatever is wrong as an
		// ordinary outage.
		s.deps.Store.Resume()
		writeError(w, http.StatusServiceUnavailable, s.notAnswering())
	case r.Context().Err() != nil:
		// The browser went away; there is nobody to answer.
	default:
		s.log().Warn(s.clientName()+" could not be asked to sign in again", "err", err)
		writeError(w, http.StatusBadGateway, s.clientName()+" couldn't do that.")
	}
}
