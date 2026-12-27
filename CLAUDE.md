# CLAUDE.md

## What this is

**KinoGo** — a server and a client for watching torrents: a catalog, release search across trackers, a
**"Смотреть" (Watch)** button with a smart release choice (4K, Dolby Vision, Atmos first) and playback through
TorrServer. One Go binary and a web client for a TV remote and for a browser. People watch on Android TV boxes
(Zidoo, Shield and others) through a WebView wrapper, on Samsung TVs through a Tizen app (the client in a frame, the
TV's own player), and in a browser.

**The main principle — modularity:** the core is almost empty, everything else is a module, and modules can hook into
the UI.

**Vision:** not a Jackett replacement and not a Lampa plugin, but one integrated product (catalog + sources) with
statuses and settings right on the device; our own client instead of Lampa; own platform apps (WebView); maybe our
own player. TorrServer is not part of it: it stays the viewer's own program, and the client works with it directly
(the exceptions: the audio remux, and the tracks walk an admin turns on — the server reads releases' tracks through
the owner's own TorrServer).

A KinoGo server reads the master — a kinoapi instance (KinoM API, https://api.kinom.net: kinoapi with our
trackers' walk, releases and tracks) — through its API with the server's own key (`kino_live_…`, made in kinoapi's
«Управление ключами»): the catalog (cards, search, people, seasons, skip markers, calendar), TMDB's lists through
its TMDB passthrough, the ratings and Kinopoisk's extras, the trackers' releases and the releases' tracks. It holds
no keys of the sites and keeps no copy of the catalog: answers are cached only. Viewer data is keyed by TMDB id, or
"kp-<id>" for a title Kinopoisk alone knows.

Docs: [README.md](README.md), installation — [docs/install.md](docs/install.md), configuration —
[docs/config.md](docs/config.md), modules — [docs/modules.md](docs/modules.md), sending changes —
[CONTRIBUTING.md](CONTRIBUTING.md).

## Layout

- `core/` — config, log, SQLite (module storage and KV), cache (memory + disk: fresh, stale, fallback), HTTP (module
  routes under `/m/<id>/`), background jobs, users (roles, guests, children's profiles, per-user data `/api/me`,
  `core.ViewerOf(ctx)` in every request).
- `modules/` — `kinoapi` (the master: its address and key, the releases' and tracks' calls, the ratings and
  Kinopoisk's extras under `/m/ratings/`; `kinoapi/api` is the HTTP client the others use), `kinodb` (the catalog
  from the master's API: cards, search, people, seasons, skip markers, calendar — a card is drawn from it), `tmdb`
  (TMDB's lists and search through the master, the pictures), `trackers` (tracker drivers, the index, /dl links),
  `rank` (title parsing and release scoring), `watch` ("Watch"), `torrserver` (each user's TorrServer address, file
  picking, track parsing, releases' tracks kept, audio remux, the tracks walk — the client itself talks to
  TorrServer), `rent` (TorrServers the owner lends to users for a term), `iptv` (live TV playlists, shared ones streamed through the server), `radio`, `reactions`, `web`
  (serves the client). A KinoGo walks no site's catalog ([docs/modules.md](docs/modules.md)).
- `gate/`, `cmd/ts-gate`, `install/ts-node` — the door of a rented TorrServer, on a machine of its own
  ([docs/rent.md](docs/rent.md)).
- `client/` — Preact + TypeScript + Vite: screens, remote navigation (`nav.ts`), player, settings.
- `android/` — the Android TV app: a WebView with the client and the `AndroidJS` bridge to the box's player.
- `tizen/` — the Samsung TV app: the client in a frame, AVPlay playing with its own player UI (`client/src/shell.ts`
  is the client's side of their messages).
- `appletv/` — the Apple TV app (SwiftUI: tvOS has no web view), given out unsigned; Infuse plays the video
  (`Infuse.swift`), the viewer's data follows the web client's rules (`Library.swift` ↔ `client/src/store.ts`).
- `install/` — Docker, Proxmox, Debian; `.github/` — CI and releases.

## Working rules

- **Talk to the user in Russian.** What viewers and admins read — **Russian**: the UI, README, release notes and
  all the docs (`docs/`, `tizen/README.md`, CONTRIBUTING, `docs/modules.md` too: the maintainer reads no English).
  **English**: code comments, commit messages, `CLAUDE.md`, agent memory.
- **No** AI `Co-Authored-By` trailer and no mention of AI in commits. The `.githooks/commit-msg` hook cuts them
  (`git config core.hooksPath .githooks`).
- Clarifications — in plain text, no popup questions.
- New features go into modules; keep the core small. Checks: `gofmt`, `go vet ./...`, `go test ./...`; the client —
  `cd client && npm ci && npm run build`. Node — through nvm.
- **Trackers only through KinoGo's `Session`** (a browser User-Agent, limited concurrency, the cache). No curl and no
  Go default client towards third-party sites: IP bans.
- **No secrets and no addresses of your own network** in code, tests and docs: logins, keys, addresses go into the
  config or Settings.
- **Per user:** a module that keeps state or shows content keeps it per `core.ViewerOf(ctx)` and respects guests and
  children's profiles ([docs/users.md](docs/users.md)).
- Done means checked in the real client (browser, TV mode) against a real master database, not only by tests.

The agent's working memory — [.agents/memory/MEMORY.md](.agents/memory/MEMORY.md), read it at the start of a session.
