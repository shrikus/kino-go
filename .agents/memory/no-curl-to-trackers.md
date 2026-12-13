---
name: no-curl-to-trackers
description: Never hit trackers/torrent sites with curl or a non-browser User-Agent (incl. Go's default) — IP bans; go through KinoGo's Session
metadata:
  type: feedback
---

Trackers ban IPs for bot-looking traffic (e.g. Bitru: a day's ban, 5 requests/s per IP). A ban hits everything that
shares the server's public IP.

**Why:** the maintainer forbade curl towards these sites outright — and Go's built-in User-Agent just as much — because
of the ban risk.

**How to apply:** probe and test trackers only through KinoGo itself (its `Session` sends a browser UA on every
request and redirect, limits concurrency, caches) or, when a one-off script is unavoidable, with an explicit browser
User-Agent and a couple of requests at most. In Go code every request to a third-party site goes through `Session`,
never `http.Get` / `http.DefaultClient`. Respect per-site limits in drivers (`Info.Parallel`; catalog walks are the master's (kinoapi)).
curl is fine for KinoGo's own API and TorrServer.
