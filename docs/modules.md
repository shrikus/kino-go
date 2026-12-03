# Modules

KinoGo's core (`core/`) is almost empty: config, log, storage (SQLite), cache, HTTP, background jobs, login.
Everything else is a module in `modules/`: the master database (`replica`, over `supa`, the PostgREST client), the
catalog database (`kinodb`), TMDB's lists through kino-db and the pictures fetched by the server itself (`tmdb`), trackers (`trackers`), release
scoring (`rank`), "Watch" (`watch`), TorrServer (`torrserver`), live TV (`iptv`), `radio`, `reactions`, the web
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

## The master database

A KinoGo is a lazy replica of the master database (`modules/replica`): kino-db (a separate, private repository) fills a
self-hosted Supabase with KinoDB's titles, the trackers' releases and the releases' tracks, and this server takes
what a viewer opens and keeps it (kinodb.db, the index, the `torrserver_*` tables). Nothing is stored as JSON on
either side: a title comes as `kdb_title`'s answer and is laid out in KinoDB's tables (`cards.go`).

- **An account, no anonymous reads.** The server signs in to Supabase (GoTrue, `supa.Login`: login and password from
  `kino-db key add`, plus the anon key) and goes with the account's token, renewed before it runs out. The same
  token opens kino-db's `/tmdb/` (`tmdb.SetMaster`, an `Authorization` header) and `/m/ratings/` (the replica's
  proxy, with `X-Kino-Viewer` for the viewer).
- **Handed back:** the tracks read here (`submit_probe`), what a title opened here lacks (`kdb_want`).
- **Changes:** `kdb_changes` every 5 minutes; a held title changed on the master is taken again when next opened.

## Background work

A KinoGo walks no site's catalog: kino-db does, softly, for everybody. What is left here is a job each
(`h.Jobs().Every`):

- **The master's changes** (replica `changes`, every 5 minutes) and its calendar (every 6 hours).
- **The tracks walk** (torrserver `probewalk.go`, off until an admin turns it on): the public trackers' releases nobody
  read yet on the master (`rel_unprobed`), most seeded first, read through the owner's own TorrServer; what it reads
  goes to the master too (`submit_probe`). An admin sets its window, releases an hour and traffic a day.
- **Refreshed when opened.** A title a viewer opens is taken again from the master database in the background when
  it was not lately (`kinodb.remoteFresh`): its card is one, in the master's own format (`kinodb.Card`, the table
  `card`), kept fresh by kino-db.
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
