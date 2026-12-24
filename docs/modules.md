# Modules

KinoGo's core (`core/`) is almost empty: config, log, storage (SQLite), cache, HTTP, background jobs, login.
Everything else is a module in `modules/`: the master (`kinoapi`, over `kinoapi/api`, its HTTP client), the
catalog (`kinodb`, from the master's API), TMDB's lists through the master and the pictures fetched by the server itself (`tmdb`), trackers (`trackers`), release
scoring (`rank`), "Watch" (`watch`), TorrServer (`torrserver`), TorrServers lent to users (`rent`), live TV (`iptv`), `radio`, `reactions`, the web
client (`web`). A module is compiled into the binary and registers itself.

## A module

```go
package mymodule

import (
	"context"
	"net/http"

	"kino-go/core"
)

func init() { core.Register("mymodule", func() core.Module { return &Module{} }) }

type Config struct {
	Greeting string `json:"greeting"`
}

type Module struct{ cfg Config }

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "mymodule", Name: "My module", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil { // the config's modules.mymodule section
		return err
	}
	h.HTTP().HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) { // -> /m/mymodule/hello
		core.WriteJSON(w, 200, map[string]string{"hello": m.cfg.Greeting})
	})
	return nil
}
```

The module is on once it is built in, its section optional: `"modules": {"mymodule": {"greeting": "hi"}}`;
`"enabled": false` in it switches it off. An error in `Init`
switches off only this module; the server keeps running.

What `core.Host` gives:

| | |
|---|---|
| `Config(&v)` | the module's config section |
| `Log()` | a log tagged with the module |
| `HTTP()` | routes under `/m/<id>/…` (`HandleRoot…` — from the root, for compatible APIs) |
| `Store()` | the module's share of SQLite: tables `<id>_*`, key-value (`KV`, `SetKV`), a folder for files |
| `Cache(name)` | a cache with a freshness policy (fresh / stale with a background refresh / fallback / negative) |
| `Sources()` | the source registry: a module adds its own (`Search`) — "Watch" asks all of them |
| `Jobs()` | background jobs on a schedule |

Routes under `/m/…` are behind the login (a session or the home network) — a module does not check access itself.
Every request carries its user: `core.ViewerOf(ctx)` gives the name, whether they are an admin, a guest or a
children's profile (and its age limit) — a module keeps per-user state with it and limits what it shows. Background
work has no user and acts as the owner (`core.Owner()`). `core.OnUserRemoved` / `core.OnUserRenamed` let a module
drop or move what it keeps for a user.

What the server has for everybody (a tracker's patience, ffmpeg, streams, memory) one viewer must not take whole:
`modules/limit` counts per user, per address for a guest (`limit.Who(r)`) — `limit.Rate` how often, `limit.Slots` how
much at once. Admins are mostly let past the rates.

## Migrations

A module's database changes go in numbered steps (`core.Migrate`, core/migrate.go): each applied once, in order, in
its own transaction (`NoTx: true` for one that needs a PRAGMA outside one), noted in the database's `migrations`
table (`GET /api/migrations`, admins). A step that fails is rolled back and the ones after it wait.

```go
var migrations = []core.Migration{
	{Version: 1, Name: "the items table", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS mymodule_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`)
		return err
	}},
	{Version: 2, Name: "an item's note", Up: func(ctx context.Context, q core.Execer) error {
		return core.AddColumn(ctx, q, "mymodule_items", "note", "TEXT NOT NULL DEFAULT ''")
	}},
}

// in Init: core.Migrate(ctx, h.Store().DB, "kino.db", "mymodule", migrations, h.Log())
```

A released step is never renumbered or edited: a change is a new step. Write each so that it changes nothing when
its change is there already (`IF NOT EXISTS`, `core.AddColumn`) — a database an older KinoGo changed before its
steps were noted only notes them.

## The master

The master is KinoM API, https://api.kinom.net (`kinoapi` in the code and the config; for people who run a server:
[database.md](database.md)). A KinoGo reads it through its API (`modules/kinoapi`, `kinoapi/api`) and keeps no copy of the catalog: the
answers are cached (the cache's `kinoapi` namespace, `api.Card` and `api.Short` policies), the trackers' releases a
search finds go into the local index, the tracks read go into the `torrserver_*` tables.

- **A key, no anonymous reads.** The server goes with its own API key (`kino_live_…`, made on the master's site;
  `X-API-Key`). An ordinary key with a subscription only reads: a 403 to `submit_*` is no error, what would be handed
  over is dropped. Its requests are limited by the second: `kinoapi/api/pace.go` learns the limit and
  keeps to it, and the GETs of one moment go as one, `/api/v1/kinogo/batch` (`kinoapi/api/batch.go`). Settings → Администрирование → Мастер-база, or the config's `kinoapi` section.
- **The catalog** (`kinodb`): `/titles/by/{tmdb|kinopoisk}/…` with its credits, seasons and episodes, skip markers,
  `/titles/search`, `/people`, `/releases/calendar`, `/tv/{id}/schedule` — laid into the client's shapes
  (`kinodb.Card`, `TitlePage`). A title is the client's by TMDB id, or "kp-<id>" when Kinopoisk alone knows it.
- **TMDB's lists** (`tmdb`): through the master's passthrough `/api/v1/kinogo/tmdb/<path>` (its TMDB key, not ours;
  `tmdb.SetMaster(api.TMDB)`).
- **The ratings and Kinopoisk's extras** (`/m/ratings/…`, `kinoapi/ratings.go`): ratings, facts, Kinopoisk people
  and collections from the master's titles; Kinopoisk's Russian-voiced trailers streamed through this server.
- **Releases and tracks:** the master's KinoGo calls `/api/v1/kinogo/rpc/<fn>` — `rel_search_many`, `rel_counts`,
  `rel_unprobed`, `probes_get`, `probes_counts`; handed back, by a server the master allows to: the tracks read here (`submit_probe`) and the live
  seeders (`submit_seeds`).

## Background work

A KinoGo walks no site's catalog: the master does, softly, for everybody. What is left here is a job each
(`h.Jobs().Every`):

- **The tracks walk** (torrserver `probewalk.go`, off until an admin turns it on): the public trackers' releases nobody
  read yet on the master (`rel_unprobed`), most seeded first, read through the owner's own TorrServer; what it reads
  goes to the master too (`submit_probe`). An admin sets its window, releases an hour and traffic a day.
- **Skip markers warmed:** a series' seasons the viewer is near are asked of the master ahead (`/m/kinodb/markers/warm`).
- Housekeeping: the counts for Status, compacting the databases, the index's non-video purge, IPTV's refresh.

## A source for "Watch"

An online balancer or one more tracker is a `source.Source` (`core/source`): `ID`, `Name`, `Kind`, `Tags`,
`Search(ctx, Query) ([]Item, error)`. The module adds it in `Init`: `h.Sources().Add(src)`. Releases tagged `adult`
stay out of the general search.

## Your own module without touching the shared code

1. Put the module into `modules/<name>/` (for example, a clone of your repository).
2. Wire it in with a file `cmd/kino/local_<name>.go` — git ignores it:

   ```go
   package main

   import _ "kino-go/modules/<name>"
   ```

3. `go build ./cmd/kino`.

## The client

The web client (`client/`) is Preact + TypeScript. Screens are in `client/src/screens/`, server calls in
`client/src/api.ts`, remote navigation in `client/src/nav.ts` (elements with `data-f` take the focus with the arrows;
`data-line` rows remember their position). A new menu entry goes into `client/src/main.tsx` (`menu`) and `router.ts`
(`Route`). The UI text is Russian.
