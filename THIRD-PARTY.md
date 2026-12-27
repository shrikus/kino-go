# Third-party material

KinoGo's own code is under the [MIT License](LICENSE). It includes or builds on:

| What | Where | License |
|---|---|---|
| Manrope font (The Manrope Project Authors) | `client/public/fonts/`, `appletv/KinoGo/Fonts/` | SIL Open Font License 1.1 — [OFL.txt](client/public/fonts/OFL.txt) |
| Material Icons path data (Google) | `client/src/ui/icons.tsx`, `appletv/KinoGo/Look.swift` | [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0) |
| Go modules: goquery, x/net, x/text, modernc.org/sqlite and their dependencies | `go.mod` | BSD-3-Clause and compatible |
| npm packages: Preact, Vite, TypeScript | `client/package.json` | MIT, Apache-2.0 |
| DiceBear (users' pictures) | `client/src/ui/avatar-draw.ts`, built into `appletv/KinoGo/avatar.js` | [MIT](https://github.com/dicebear/dicebear/blob/9.x/LICENSE) |
| Avataaars (Pablo Stanley), through DiceBear | the same | [free for personal and commercial use](https://avataaars.com/) |
| uqr (QR codes for logging in from a phone) | `client/src/ui/qr.tsx` | [MIT](https://github.com/unjs/uqr/blob/main/LICENSE) |
| hls.js (live TV in browsers) | `client/src/screens/tv.tsx` (loaded on demand) | [Apache 2.0](https://github.com/video-dev/hls.js/blob/master/LICENSE) |
| FFmpeg's libavcodec and libavutil: the AC-3, E-AC-3, DTS, TrueHD/MLP and MP2 decoders, built to WebAssembly (in-browser sound transcoding) | `client/public/wasm/`, built by `client/wasm/build.sh` in Emscripten's image by the Dockerfile and the release workflow; served by the server, loaded on demand; not part of the repository | [LGPL 2.1 or later](https://git.ffmpeg.org/gitweb/ffmpeg.git/blob/HEAD:/COPYING.LGPLv2.1) — see below |

Data: film and series information and images come from [TMDB](https://www.themoviedb.org/) through its API — KinoGo
uses the TMDB API but is not endorsed or certified by TMDB.

**FFmpeg (WebAssembly decoders).** `client/wasm/build.sh` configures FFmpeg without `--enable-gpl` and
`--enable-nonfree`, so the build is LGPL 2.1+ only. It is a separate file (`kino-audio.mjs` + `kino-audio.wasm`) that
the client loads at run time through a small C interface (`client/wasm/kino-audio.c`, MIT like the rest), the way a
program loads a shared library. Anyone can rebuild it from FFmpeg's source and put their own build in its place. Whoever
ships a KinoGo server with these files ships FFmpeg's source with them, or an offer of it: the FFmpeg tag in
`build.sh` names the exact source, and `build.sh` itself is the build recipe. KinoGo's MIT license is compatible with
this; it does not change the license of FFmpeg's part.
