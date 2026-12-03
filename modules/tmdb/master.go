package tmdb

// TMDB through kino-db: a KinoGo holds no TMDB key — the catalog's API goes through kino-db's
// /tmdb/ proxy at the master database's address (modules/replica sets it), with this server's token there, and
// kino-db puts its own key in (masterKey stands for it in the addresses). The pictures need no key: this server
// fetches them itself (pictures.go).

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
)

const (
	apiBase = "https://api.themoviedb.org/3/"
	imgBase = "https://image.tmdb.org/t/p/"
	// masterKey: the TMDB key in the addresses — kino-db's own goes in its place
	masterKey = "master"
)

type masterWay struct {
	url   string
	token func(ctx context.Context) (string, error) // this server's token for kino-db
}

var master atomic.Pointer[masterWay]

// SetMaster: TMDB through kino-db at url, with token (url "" — none: the catalog is off)
func SetMaster(url string, token func(ctx context.Context) (string, error)) {
	if url == "" {
		master.Store(nil)
		return
	}
	master.Store(&masterWay{strings.TrimRight(url, "/"), token})
}

func theMaster() *masterWay { return master.Load() }

// errNoMaster: no master database set (Settings → Мастер-база)
var errNoMaster = errors.New("каталог: мастер-база не настроена — Настройки → Мастер-база")
