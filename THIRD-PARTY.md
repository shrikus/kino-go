# Third-party material

KinoGo's own code is under the [MIT License](LICENSE). It includes or builds on:

| What | Where | License |
|---|---|---|
| Manrope font (The Manrope Project Authors) | `client/public/fonts/` | SIL Open Font License 1.1 — [OFL.txt](client/public/fonts/OFL.txt) |
| Material Icons path data (Google) | `client/src/ui/icons.tsx` | [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0) |
| Go modules: goquery, x/net, x/text, modernc.org/sqlite and their dependencies | `go.mod` | BSD-3-Clause and compatible |
| npm packages: Preact, Vite, TypeScript | `client/package.json` | MIT, Apache-2.0 |
| DiceBear (users' pictures) | `client/src/ui/avatar-draw.ts` | [MIT](https://github.com/dicebear/dicebear/blob/9.x/LICENSE) |
| Avataaars (Pablo Stanley), through DiceBear | the same | [free for personal and commercial use](https://avataaars.com/) |
| uqr (QR codes for logging in from a phone) | `client/src/ui/qr.tsx` | [MIT](https://github.com/unjs/uqr/blob/main/LICENSE) |
| hls.js (live TV in browsers) | `client/src/screens/tv.tsx` (loaded on demand) | [Apache 2.0](https://github.com/video-dev/hls.js/blob/master/LICENSE) |

Data: film and series information and images come from [TMDB](https://www.themoviedb.org/) through its API — KinoGo
uses the TMDB API but is not endorsed or certified by TMDB.
