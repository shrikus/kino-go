---
name: android-players
description: How external player apps on Android take a video from KinoGo's app (Bridge.kt) — VLC's permission screen, per-player resume, subtitles, playlists, results; Lampa's app is the reference
metadata:
  type: project
---

The app hands a stream to the box's player (`android/.../Bridge.kt`, `openPlayer`). What was learned (2026-12-02,
compared with Lampa's Android app, github.com/lampa-app/LAMPA `MainActivity.kt`, and tried on an emulator):

- **VLC**: its link handler (`StartActivity`) first sends the viewer to its «all files access» setting until VLC has
  it — on a TV box that screen may not exist and VLC just closes («VLC does not start»). Start
  `org.videolan.vlc.gui.video.VideoPlayerActivity` itself (VLC's documented way); it plays at once and answers with
  `extra_position`/`extra_duration`. Lampa uses the handler on Android 13+; ours falls back to it only on an exception.
- **Resume** goes per player, with the right extra type: MX/Just Player/mpv/most `position` Int ms; VLC `position`
  Long ms + `from_start`; ViMu `startfrom` + `forceresume`; UPlayer `resume` Long.
- **Subtitle files** of the torrent: MX and Just Player `subs` (Parcelable[] of Uri) + `subs.name`; mpv `subs`. MX takes
  the season as `video_list` (+ `.name`, `video_list_is_explicit`) and answers with the video it stopped on
  (`data`), which the client maps back by `index=`.
- **Episodes to other players** (2026-12-07, as TorrServe's app `Players.kt` hands them): DDD Player
  (`top.rootu.dddplayer`, github.com/usmanec/dddplayer `docs/INTENT_API.md`) reads MX's `video_list` keys, starts at
  the item equal to the intent's data (`start_index` the fallback), takes per-episode subtitles as
  `video_list.subtitles` (Bundles of `uris`/`names`) and answers `data`, `position`, `duration`, `end_by`
  `completion`|`user`. ViMu: type `application/vnd.gtvbox.filelist` + `asusfilelist`/`asusnamelist`/`startindex`.
  UPlayer: `videoList`/`titleList`/`playlistPosition`/`playlistTitle`. Just Player (`com.brouken.player`) takes no list
  at all. DDD was tried on the emulator (list, prev/next work); ViMu is paid — its APK server answers 403 outside its
  installer, so it is checked on the maintainer's box.
- **Played to the end**: MX says `end_by=playback_completion`; ViMu and most answer `RESULT_FIRST_USER` (MX: an error);
  mpv and DDD give no position and no length; VLC a position without a length.
- **Skip markers** (2026-12-24, read from the players' docs and sources): only mpvNova (`app.mpvnova.player`, a fork of
  mpv-android) takes them — `skip_segments`, a String with JSON `[{type,start,end}]` in seconds (`intro`, `recap`,
  `outro` skip by themselves, `end-credits` gives a button); it answers `end_by=playback_completion`. The page asks for
  the markers only when `takesMarks()` says that player is the one. Stock DDD, ViMu, MX, Just Player, VLC, mpv take none.
  Infuse takes none either but finds them itself (IntroDB, TheIntroDB, 8.4+) by the file's name: `infuseName` gives a
  film `{tmdb-ID}`, an episode `Original S01E05`. Tried on the emulator with a stand-in under mpvNova's package name.
- The chooser lists apps by `MATCH_ALL` (a player without the DEFAULT category too) minus photo apps, file managers
  and browsers (`NOT_PLAYERS`).

- **ViMu, read from its APK (12.50, 2026-12-09)**: a list (`application/vnd.gtvbox.filelist`) is taken only by
  `net.gtvbox.videoplayer.PlaylistManagerActivity` — the video's resolved activity (`PlayerActivity`) plays the one
  file. Title `forcename`, subtitles `forcedsrt` (a URL), per list item `asussrtlist`. Result: `position`/`duration`
  (Int ms), `url` and data of the file it stopped on (through the list too); codes 0 stop, 1 played out, 2 the list's
  last played out (or «next» on it), 3 «previous». Its result comes from `onKeyDown` (Back, Stop): on an Android 13+
  emulator `input keyevent 4` goes by the back callback and the result is empty — use keyevent 86; the emulator's video
  decoder fails in ViMu, an audio file (m4a) tests the result path.
- **A result with no page to take it**: a box short of memory kills KinoGo (or its WebView renderer) while a heavy video
  plays elsewhere — SefWR's «Эльф» on 2026-12-08 left no mark at all. The app keeps the hand-off (`away_at`) and the
  result (`player_result`) in its preferences; the page takes it via `takePlayerResult()` at its start or on
  `kgPlayerLate()`, and `client/src/boxlate.ts` applies it to what it handed away (`kg_box_away`).

**Why:** «VLC does not start» and «the box's player starts from zero» were reported by users; Lampa's app handles both.
**How to apply:** when a player misbehaves, look at what Lampa's app sends that player first; try it on the emulator
([[testing-without-devices]]) before guessing.
