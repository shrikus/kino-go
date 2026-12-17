package tmdb

// TMDB through the master: a KinoGo holds no TMDB key — the catalog's API goes through the master's TMDB passage
// (modules/kinoapi sets it), which puts its own key in (masterKey stands for it in the addresses). The pictures need no
// key: this server fetches them itself (pictures.go).

import (
	"context"
	"errors"
	"sync/atomic"
)

const (
	apiBase = "https://api.themoviedb.org/3/"
	imgBase = "https://image.tmdb.org/t/p/"
	// masterKey: the TMDB key in the addresses — the master's own goes in its place
	masterKey = "master"
)

// way: TMDB's API asked through the master (modules/kinoapi: its key, not ours)
type way func(ctx context.Context, upstream string) ([]byte, error)

var master atomic.Pointer[way]

// SetMaster: how TMDB's API is asked (nil — no master: the catalog is off)
func SetMaster(f func(ctx context.Context, upstream string) ([]byte, error)) {
	if f == nil {
		master.Store(nil)
		return
	}
	w := way(f)
	master.Store(&w)
}

func theMaster() *way { return master.Load() }

// errNoMaster: no master set (Settings → Администрирование → Мастер-база)
var errNoMaster = errors.New("каталог: мастер-база не настроена — Настройки → Администрирование → Мастер-база")
