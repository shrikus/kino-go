---
name: releases
description: How a KinoGo release is made — the release commit, the tag, the title «KinoGo 0.5.N», the Russian notes
metadata:
  type: project
---

A release, every time the same way:

1. Checks green: `gofmt -l .` empty, `go vet ./...`, `go test ./...`, `cd client && npm run build`.
2. The release commit: an empty commit `git commit --allow-empty -m "KinoGo 0.5.N: <what's new, English>"`.
3. A lightweight tag `v0.5.N` on it, pushed with the branch (`git push && git push origin v0.5.N`). The `release`
   workflow builds the server binaries, the APK, the Tizen `.wgt` and the Docker image.
4. **The release's title is «KinoGo 0.5.N»** (the version without the «v», as the release commit's subject) — never the
   bare tag «v0.5.N». The workflow sets it itself (`.github/workflows/release.yml`, step `title`); a release made or
   edited by hand keeps the same: `gh release edit v0.5.N --title "KinoGo 0.5.N"`. All past releases were renamed so
   on 2026-12-02 (some had the bare tag, some «KinoGo …»).
5. The notes, in Russian, written by hand once the release exists (the workflow leaves only GitHub's «Full
   Changelog»): `gh release edit v0.5.N --notes-file …`, in the previous release's shape (`gh release view`) — a
   one-line summary, `##` sections by area (Карточка фильма, Персоны, Телевизор, Samsung (Tizen), Android, Состояние…),
   «Обновление» (Docker, the Debian/Proxmox installer, the Android app updates itself, Samsung: the new `.wgt`),
   «Файлы» with the image tag `ghcr.io/shrikus/kino-go:v0.5.N`, «Все изменения» (the compare link).

6. After the notes, the release binary goes to the maintainer's dev server (the agent's own memory says how), and a
   short Russian text for a chat is offered.
7. GitHub's releases list (the web page and the REST list) once lagged behind a published release for over ten
   minutes (v0.5.38, 2026-12-02) while the release, its page and `gh release list` (GraphQL) were fine: check the
   release by its tag's URL before suspecting the workflow.

**Why:** the maintainer asked for one look of the releases list (2026-12-02) and for every release to have notes.
**How to apply:** follow the steps; check the title after publishing with `gh release list`.
