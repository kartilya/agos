package api

import (
	"context"
	"errors"
	"net/http"

	"getagos.app/agos/internal/auth"
	"getagos.app/agos/internal/client"
	"getagos.app/agos/internal/limits"
	"getagos.app/agos/internal/scgi"
)

// maxLimitKB is the most a limit can be: just under the 1 GiB a second where
// rtorrent refuses the value.
const maxLimitKB = 1_000_000

// limitsBody is what the speed limits are now and what Agos last set them to,
// in KiB a second. 0 is no limit; kept is null until they are set here.
// rtorrent forgets its limits when it restarts; the keeper sets them again
// within a minute, and until then the page can tell from kept.
type limitsBody struct {
	Down int64      `json:"down"`
	Up   int64      `json:"up"`
	Kept *keptLimit `json:"kept"`
}

type keptLimit struct {
	Down int64 `json:"down"`
	Up   int64 `json:"up"`
}

func (s *server) limitsNow(ctx context.Context) (limitsBody, error) {
	down, up, err := s.deps.Client.SpeedLimits(ctx)
	if err != nil {
		return limitsBody{}, err
	}
	// rtorrent counts in bytes. A limit that is not a whole KiB rounds up, so
	// a small one never reads as "no limit".
	body := limitsBody{Down: (down + 1023) / 1024, Up: (up + 1023) / 1024}
	if kd, ku, ok := limits.Kept(s.deps.DB); ok {
		body.Kept = &keptLimit{Down: kd, Up: ku}
	}
	return body, nil
}

func (s *server) limitsFailed(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, scgi.ErrTimeout) || errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusServiceUnavailable, "rtorrent hasn't answered. Try again in a moment.")
	case r.Context().Err() != nil:
	default:
		s.log().Warn("speed limits", "err", err)
		writeError(w, http.StatusBadGateway, "rtorrent couldn't do that.")
	}
}

func (s *server) getLimits(w http.ResponseWriter, r *http.Request, _ auth.User) {
	ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
	defer cancel()
	body, err := s.limitsNow(ctx)
	if err != nil {
		s.limitsFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

type limitsRequest struct {
	Down *int64 `json:"down"`
	Up   *int64 `json:"up"`
}

// putLimits sets both speed limits and answers with what rtorrent then has.
func (s *server) putLimits(w http.ResponseWriter, r *http.Request, _ auth.User) {
	var req limitsRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Down == nil || req.Up == nil || *req.Down < 0 || *req.Up < 0 || *req.Down > maxLimitKB || *req.Up > maxLimitKB {
		writeError(w, http.StatusBadRequest, "A speed limit is a whole number of KiB a second, from 0 to 1,000,000. 0 means no limit.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.deps.DetailTimeout)
	defer cancel()
	if err := s.deps.Client.SetSpeedLimits(ctx, *req.Down, *req.Up); err != nil {
		s.limitsFailed(w, r, err)
		return
	}
	// Which rtorrent has them, so the keeper knows a restart when it sees one.
	// Unknown (0) only means the keeper sets them once more.
	var pid int64
	if r, ok := s.deps.Client.(client.Restartable); ok {
		pid, _ = r.PID(ctx)
	}
	if err := limits.Remember(s.deps.DB, *req.Down, *req.Up, pid); err != nil {
		// The limits are set; only setting them again after a restart is lost.
		s.log().Error("remembering the speed limits", "err", err)
	}
	body, err := s.limitsNow(ctx)
	if err != nil {
		s.limitsFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}
