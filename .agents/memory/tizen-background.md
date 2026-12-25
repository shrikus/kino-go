---
name: tizen-background
description: What makes the blurred home background smooth or broken on a Samsung (Tizen) TV — follow Lampa's way
metadata:
  type: project
---

The blurred background behind the rows (client main.tsx Ambient) went through four tries on a Samsung TV (Tizen,
an old Chromium, the client in the Tizen app's frame) on 2026-12-02:

- six stacked small canvases with CSS opacity fades (even with will-change, 3 s): frames came up at once;
- one 160 px canvas scaled up by CSS, the fade drawn into it every frame: a slideshow;
- what works: Lampa's way — a canvas the screen's own size, the change drawn into it per frame (old frame, the new one
  over it at a growing share) for 0.7 s after an 80 ms warm-up, the frame changed 1 s after the focus stops.

**Why:** a small canvas is drawn by the processor and scaling it to the screen is costly there; a screen-sized one is
the graphics card's. Lampa (lampa.mx, app.min.js: `fadeTo`, `background__fade`) runs smoothly on the same TVs.

**How to apply:** for anything animated on the TV, check how Lampa does it first; test on the Tizen TV itself, and
tell the user to restart the TV app after a deploy (it does not reload a new client by itself).

**No mask over what slides (2026-12-25):** the sliding screen's `mask-image` (the fade under the top bar) took nearly
all the graphics time of each frame of a vertical slide (Chrome on SwiftShader, tracing `viz`/`gpu`: 5.7 ms a frame with
it, 0.1–0.2 without), while the main thread was idle. Now a strip in the background's colour over the view's top
(`[data-slid]`), and the background's change waits while a page slides (`pressed`). When the TV jerks and the scripts
are light, measure the graphics, not the main thread.

**Nothing repaints while the page slides (2026-12-25):** going up from the episodes straight to «Смотреть» jerked on a
card whose plot fits (the focus skips it): the button's colour fade painted the head's tiles at every frame, and the
deep shade, made a layer only for its change, had the whole shades redrawn. On a TV: no transitions on buttons and
tabs, `will-change: opacity` on the shade. Count the raster tasks per remote step: 32 before, 3 after.
