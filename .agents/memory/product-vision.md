---
name: product-vision
description: KinoGo is NOT just a Jackett replacement — an integrated product (catalog + sources) with statuses and settings on the device; TorrServer stays external, the client talks to it (the server only for the remux and the tracks walk), its own client instead of Lampa, own platform apps, maybe its own player
metadata:
  type: project
---

The maintainer's view: KinoGo is not merely a Jackett replacement — everything is meant to be integrated (catalog,
sources), with statuses and settings available right on the device. There will be
own apps per platform (WebView-based), perhaps an own player as well. The client is our own, not a Lampa build; Lampa
plugins are at most a bridge. 3D is its own section (projectors); badges show quality at a glance (4K, DV, Atmos,
dubbing).

**Why:** the product is judged as a whole on the TV; Jackett parity is only a step.

**How to apply:** keep server APIs client-neutral (our client is the only one: the bundled Lampa and the Jackett-compatible API were removed in December 2026);
give every module a status and settings a client screen can render (no SSH for cookies, captchas, health); keep the
API stable for our own apps. TorrServer is not integrated: it stays the viewer's own program and the client works
with it directly (`client/src/torr.ts`). The server reaches only the user's own TorrServer, and only for what a
viewer cannot do from the device: the audio remux, and the tracks walk an admin turns on (2026-12-02, the maintainer
agreed: the owner's TorrServer, public trackers only — a private tracker's passkey is never used in the background).
Related: [[project-origin]].
