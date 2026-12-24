# KinoGo project memory

Index of the agent's working memory. One line per entry.

- [Language conventions](language-conventions.md) — chat, UI, user docs and release notes in Russian; all docs in Russian too; code, commits and memory in English
- [Commit no co-author](commit-no-coauthor.md) — never add an AI co-author trailer to commits
- [No popup questions](no-popup-questions.md) — clarify in plain text, no popup dialogs
- [Project origin](project-origin.md) — why KinoGo exists: an own modular Go server instead of a patched Lampa/Jackett stack
- [Product vision](product-vision.md) — an integrated product with settings on the device and its own client, not a Jackett replacement; TorrServer stays the viewer's (the server: remux and the tracks walk only)
- [No curl to trackers](no-curl-to-trackers.md) — trackers only through KinoGo's Session (browser UA, rate limits): IP bans
- [Node via nvm](node-via-nvm.md) — Node.js only through nvm
- [Todo](todo.md) — the maintainer's backlog of features put off; check it, add to it when told "в todo"
- [Tizen background](tizen-background.md) — the home background on a Samsung TV: screen-sized canvas, per-frame 0.7 s fade, as Lampa
- [Releases](releases.md) — a release: empty «KinoGo 0.5.N: …» commit, tag v0.5.N, title «KinoGo 0.5.N» (never the bare tag), Russian notes by hand, the binary to dev, a chat text
- [Android players](android-players.md) — how external players on Android take a video (VLC's permission screen, per-player resume, subtitles, results) — as Lampa's app
- [Testing without devices](testing-without-devices.md) — headless Chrome in TV mode, the Tizen app with a fake AVPlay, the Android emulator, the dev server's limits; test what Init does as it does it
