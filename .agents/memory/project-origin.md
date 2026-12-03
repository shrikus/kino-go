---
name: project-origin
description: Why KinoGo exists — instead of a patched Lampa + Lampac + Jackett + plugins stack, an own modular Go server with UI-injecting modules, a "Watch" button, smart sorting and own sync
metadata:
  type: project
---

KinoGo started after a stack of Lampa + Lampac + Jackett + home-made plugins turned out fragile and hard to live with.
The maintainer's requirements:
- What matters is essentially one button — "Watch" — followed by smarter sorting: 4K and Dolby first.
- The system must be modular, and modules must be able to hook into the UI → a module host on the server and extension
  points in the client.
- Own accounts and sync for registered users (bookmarks, history, timecodes), no third-party cloud.
- Online balancers (VoKino and others) later — the architecture must allow it: a common `Source` model.

**Why:** the plan follows from these requirements; results are judged by what is seen on the TV.

**How to apply:** keep the core small and everything else a module; deliver working stages; check results in the real
client (browser, TV mode) before calling something done. Related: [[product-vision]].
