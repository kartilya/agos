// Package limits remembers the speed limits set in Agos and sets them again
// when rtorrent restarts, since rtorrent forgets them.
package limits

import (
	"context"
	"log/slog"
	"strconv"
	"time"
)

// The settings rows: the limits last set here, in KiB a second, and the
// process id rtorrent had when they were last set.
const (
	keyDown = "limit.down"
	keyUp   = "limit.up"
	keyPID  = "limit.pid"
)

// Store is the settings table.
type Store interface {
	Get(key string) (value string, ok bool, err error)
	Set(key, value string) error
}

// RT is the part of the rtorrent client the keeper uses.
type RT interface {
	PID(ctx context.Context) (int64, error)
	SpeedLimits(ctx context.Context) (down, up int64, err error)
	SetSpeedLimits(ctx context.Context, downKB, upKB int64) error
}

func number(s Store, key string) (int64, bool) {
	v, ok, err := s.Get(key)
	if err != nil || !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil
}

// Kept is what the limits were last set to here; ok is false until they are.
func Kept(s Store) (downKB, upKB int64, ok bool) {
	d, okD := number(s, keyDown)
	u, okU := number(s, keyUp)
	return d, u, okD && okU
}

// Remember records limits that were just set, and the rtorrent that has them.
// pid 0 means it isn't known, so the next check sets them again to be sure.
func Remember(s Store, downKB, upKB, pid int64) error {
	for _, kv := range [][2]string{
		{keyDown, strconv.FormatInt(downKB, 10)},
		{keyUp, strconv.FormatInt(upKB, 10)},
		{keyPID, strconv.FormatInt(pid, 10)},
	} {
		if err := s.Set(kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}

// Keeper sets the remembered limits again after rtorrent restarts.
type Keeper struct {
	RT    RT
	Store Store
	Log   *slog.Logger
}

// Check sets the remembered limits if rtorrent is not the process that last
// had them. While rtorrent keeps running, a limit changed somewhere else is
// left as it is. It reports whether it set them.
func (k *Keeper) Check(ctx context.Context) (bool, error) {
	down, up, ok := Kept(k.Store)
	if !ok {
		return false, nil
	}
	pid, err := k.RT.PID(ctx)
	if err != nil {
		return false, err
	}
	if last, ok := number(k.Store, keyPID); ok && last == pid {
		return false, nil
	}
	if err := k.RT.SetSpeedLimits(ctx, down, up); err != nil {
		return false, err
	}
	if err := k.Store.Set(keyPID, strconv.FormatInt(pid, 10)); err != nil {
		return true, err
	}
	k.Log.Info("rtorrent restarted; speed limits set again", "down_kib", down, "up_kib", up)
	return true, nil
}

// Run checks every interval until ctx ends. A failed check is tried again at
// the next one; only a change from working to failing is logged.
func (k *Keeper) Run(ctx context.Context, every, timeout time.Duration) {
	failing := false
	for {
		c, cancel := context.WithTimeout(ctx, timeout)
		_, err := k.Check(c)
		cancel()
		if err != nil && !failing && ctx.Err() == nil {
			k.Log.Warn("cannot check the speed limits; will try again", "err", err)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}
