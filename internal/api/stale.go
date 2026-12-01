package api

import (
	"getagos.app/agos/internal/queue"
	"getagos.app/agos/internal/state"
)

// MarkRemovedStale is the queue's OnDone hook: a torrent a finished removal
// took out stays in the list until the next poll, so it is marked stale and
// no rule card offers it again. Other actions leave the torrent as it was.
func MarkRemovedStale(store *state.Store) func(queue.Update) {
	return func(u queue.Update) {
		if u.Kind == "remove" || u.Kind == "removeData" {
			store.Touch(u.Hash)
		}
	}
}
