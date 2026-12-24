# Contributing

- Branch off `main`, open a pull request into `main`. CI runs `gofmt`, `go vet`, `go test` and the client build.
- **New features go into modules** where possible (see [docs/modules.md](docs/modules.md)): the core stays small.
- **Language:** code comments, commit messages, this file and `docs/modules.md` are in English. What viewers and
  admins read is in Russian: the UI, README, release notes and the user docs in `docs/` and `tizen/`.
- **Commits:** the subject says what changed, the body why and how it was checked. No AI co-author trailers.
- **Tests:** tracker page parsing is tested on saved pages, release title parsing in `modules/rank`. A new tracker
  driver comes with a test. Saved tracker pages are not part of the public repository (they are the sites' own,
  with their users' names); tests that need them skip when they are missing. Take them through the tracker's own
  session, as an admin: `GET /m/trackers/<id>/page?path=<path>&q=<query>` (or a `POST` there
  with `{"post": "<form>", "from": "<page>"}` for what a page's script posts), gzip them into `modules/trackers/testdata/<name>.html.gz`.
- **No secrets:** no logins, keys or addresses of your own network in code, tests or docs — they belong in the config
  or in Settings. Enable the commit hook with `git config core.hooksPath .githooks`.
- **Trackers:** requests go through KinoGo's `Session` (a browser User-Agent, limited concurrency). A KinoGo
  walks no tracker's catalog: the master (api.kinom.net) does. Never hit trackers with curl or Go's default client.
