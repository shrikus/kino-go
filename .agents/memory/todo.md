---
name: todo
description: The maintainer's backlog — features asked for and put off; check before proposing work, add to it when told "в todo"
metadata:
  type: project
---

Features the maintainer asked for and put off ("добавь в todo"). Newest last; remove an entry once it is done.

- **Embedded subtitles in the browser (2026-12-01).** The setting exists (Settings → Плеер → Субтитры, «Только
  форсированные» among them, `pickSubs` in `client/src/screens/player.tsx`), but a browser shows only subtitle *files*
  of the torrent; embedded ones (most releases, forced ones included) are greyed out. Extracting one embedded track
  alone means reading the whole file through TorrServer — no. Plan: the remux (`modules/torrserver/remux.go`) already
  reads the stream in order from second t: give ffmpeg a second output — the chosen subtitle stream as WebVTT, written
  as it goes — and let the player pick the cues up while playing (and restart it with the remux on a seek). Then the
  setting turns forced/full embedded subtitles on by itself; a file playing directly switches to the remux for them,
  as an audio switch does. A box's player chooses its own embedded subtitles (the app hands it the URL, the title, the
  start, the torrent's subtitle *files* to MX/Just Player/mpv and MX the episodes — Bridge.kt).
