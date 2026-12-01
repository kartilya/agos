package api

import (
	"net/http"

	"getagos.app/agos/internal/auth"
)

// ratesBody is the total speeds of the last half hour, oldest first. Each
// sample is [Unix time, bytes a second down, bytes a second up]: three numbers
// and no names, because the page asks again every few seconds while the graph
// is open.
type ratesBody struct {
	Samples [][3]int64 `json:"samples"`
}

func (s *server) rates(w http.ResponseWriter, _ *http.Request, _ auth.User) {
	got := s.deps.Store.Rates()
	body := ratesBody{Samples: make([][3]int64, len(got))}
	for i, r := range got {
		body.Samples[i] = [3]int64{r.At, r.Down, r.Up}
	}
	writeJSON(w, http.StatusOK, body)
}
