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
- **Played to the end**: MX says `end_by=playback_completion`; ViMu and most answer `RESULT_FIRST_USER` (MX: an error);
  mpv and DDD give no position and no length; VLC a position without a length.
- The chooser lists apps by `MATCH_ALL` (a player without the DEFAULT category too) minus photo apps, file managers
  and browsers (`NOT_PLAYERS`).

**Why:** «VLC does not start» and «the box's player starts from zero» were reported by users; Lampa's app handles both.
**How to apply:** when a player misbehaves, look at what Lampa's app sends that player first; try it on the emulator
([[testing-without-devices]]) before guessing.
