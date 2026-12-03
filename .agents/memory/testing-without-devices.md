---
name: testing-without-devices
description: How to check TV-only behaviour without the TV — headless Chrome over CDP in TV mode, the Tizen app with a fake AVPlay, the Android emulator with real player apps, the dev server from here (GETs only, no direct DB writes); the traps met (an Init-only index)
metadata:
  type: project
---

«Done» means checked in the real client (CLAUDE.md). Without a TV at hand (2026-12-02):

- **Headless Chrome, TV mode**: start Chrome `--headless=new --remote-debugging-port=…`, drive it over CDP from a small
  Node script (`Runtime.evaluate`, `Input.dispatchKeyEvent` for the remote's arrows/Enter/Escape and keyCode 10009 for
  Tizen's Back, `Page.captureScreenshot`), open the client with `?mode=tv`. Measure positions with
  `getBoundingClientRect`, responsiveness by how fast `Runtime.evaluate` answers. A run logs in as a device: keep one
  profile directory, and unlink only the run's own device from inside it (`/api/devices`, `current`).
- **The local client against the dev server** (`KINO_SERVER=… npx vite`, the router driven by `import('/src/router.ts')`
  in `Runtime.evaluate`): fine for measuring layout, but every headless run there was noted as a new «Chrome · Mac»
  device, and its own unlink through the vite proxy answered 403 — leave the cleanup to the maintainer (never unlink
  by name or IP), or measure against a local server instead.
- **A local server for anything that writes**: `bin/kino serve` with a fresh `data_dir`, `POST /api/auth/setup`, users
  via `POST /api/users`, sessions via cookie jars — never change real users' settings to test.
- **Tizen app**: serve `build/tizen/src` (after `tizen/build.sh`) over HTTP, inject a fake `webapis.avplay` with
  `Page.addScriptToEvaluateOnNewDocument` (open/prepareAsync/play/seekTo/getDuration/getTotalTrackInfo and a timer
  calling `oncurrentplaytime`), point `localStorage.kinogo_server` at a server, and post the client's messages from the
  frame's isolated world (`Page.createIsolatedWorld`). The real TV runs an old Chromium: a fake cannot show its speed.
- **Android emulator** (an AVD from the SDK, `-no-window -no-audio`): install the debug APK (needs JDK 17 for Gradle)
  and real players (VLC from get.videolan.org); write `shared_prefs/kinogo.xml` with `run-as`; reach the WebView over
  `adb forward localabstract:webview_devtools_remote_<pid>`. Traps: a test video must be `-movflags +faststart` (Python's
  http.server has no Range, VLC then gives up at once — looks like «VLC closes»); VLC's first run asks for file access
  (`appops set org.videolan.vlc MANAGE_EXTERNAL_STORAGE allow`); Android's «Viewing full screen» hint eats the first Back.

- **The dev server from here** (2026-12-02): the home network passes GETs as the owner, but a POST needs a session —
  a setting (a walk switched on, an admin's choice) is asked of the maintainer in the UI; writing it into the server's
  database directly was refused by the agent's permissions, and rightly.
- **What a module does at its start is tested as it does it**: an index created in `Init` once killed the trackers
  module on the dev server (SQLite refuses `rowid` among an index's columns) while every test passed — the tests had
  never made that index. A test now makes it the same way (`TestProbeCandidates`). After a deploy, read the log for
  `module failed`.

**Why:** most of the day's bugs were TV-only; each of these setups caught or disproved one.
**How to apply:** pick the closest setup, say plainly what it cannot show (the real device's speed, its engine), and
ask the maintainer to check on the device when that matters. Related: [[android-players]], [[tizen-background]].
