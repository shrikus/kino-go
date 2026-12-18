# KinoGo in one image: the server (Go, static, the web client built in), FlareSolverr next to it (the trackers behind
# Cloudflare: Python, Chromium) and ffmpeg for browsers that cannot play AC3/DTS.
#   docker build -t kino-go .        (or use install/docker-compose.yml)
# Config /etc/kino/kino.json (install/kino.docker.json by default), data in the /data volume.
#
# The base is Debian 13 with FlareSolverr's own Python (3.11), FlareSolverr set up here as its own image does: its
# image, the base before, is Debian 12 — ffmpeg 5.1, without the Dolby Vision filter of the browser's remux.

# FFmpeg's sound decoders the browser lacks (AC-3, E-AC-3, DTS, TrueHD) as WebAssembly for the in-browser
# transcoding (client/wasm/build.sh: FFmpeg's source at a fixed tag, LGPL parts only), in Emscripten's own image; the
# result is the same on every CPU, so it is built on the builder's
FROM --platform=$BUILDPLATFORM emscripten/emsdk:7.0.5 AS wasm
WORKDIR /src/client/wasm
COPY client/wasm/ ./
RUN WORK=/tmp/wasm-work ./build.sh && rm -rf /tmp/wasm-work

FROM node:26-alpine AS client
WORKDIR /src/client
COPY client/package.json client/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY client/ ./
COPY --from=wasm /src/client/public/wasm ./public/wasm
RUN npm run build

FROM golang:1.25-alpine AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY core ./core
COPY modules ./modules
COPY client/embed.go ./client/
COPY --from=client /src/client/dist ./client/dist
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X kino-go/core.Version=${VERSION}" -o /kino ./cmd/kino

FROM python:3.11-slim-trixie
ARG FS_VERSION=v3.5.2
WORKDIR /app
# Out of what Chromium pulls: Mesa's GPU drivers with the LLVM they need (~195 MB; Chromium under Xvfb draws with its own
# SwiftShader) and GNOME's icons — FlareSolverr's image leaves them out too, as dummy packages; here they go out with
# --force-depends (Mesa's libraries want its own exact version: a dummy would need one every Debian update), so apt in
# the image sees them missing — the image is never updated inside.
# Chromium with its driver and a virtual screen (FlareSolverr's), ffmpeg (the remux), dumb-init (reaps Chromium's
# processes); one user for both, uid 1000 as the earlier images' (a /data volume made by them stays writable); FlareSolverr
# from its release's source, its driver beside it as it wants (the file itself: Debian 13's is a link into
# /usr/lib, and FlareSolverr patches it in place), its Python packages
RUN apt-get update -qq \
 && apt-get install -y -qq --no-install-recommends chromium chromium-common chromium-driver xvfb xauth dumb-init procps \
      curl ffmpeg ca-certificates tzdata >/dev/null \
 && dpkg --purge --force-depends mesa-libgallium adwaita-icon-theme $(dpkg-query -W -f='${Package} ' 'libllvm*' 'libz3-*') >/dev/null \
 && rm -rf /var/lib/apt/lists/* /usr/lib/*-linux-gnu/libmfxhw* /usr/lib/*-linux-gnu/mfx \
 && useradd -u 1000 --home-dir /app --shell /bin/sh flaresolverr \
 && curl -fsSL "https://github.com/FlareSolverr/FlareSolverr/archive/refs/tags/$FS_VERSION.tar.gz" | tar -xz -C /tmp \
 && cp -r /tmp/FlareSolverr-*/src/. /app/ && cp /tmp/FlareSolverr-*/package.json / \
 && pip install -q --no-cache-dir --root-user-action=ignore -r /tmp/FlareSolverr-*/requirements.txt \
 && rm -rf /tmp/FlareSolverr-* \
 && cp "$(readlink -f /usr/bin/chromedriver)" /app/chromedriver && rm /usr/bin/chromedriver \
 && mkdir -p "/app/.config/chromium/Crash Reports/pending" /config /data \
 && chown -R flaresolverr:flaresolverr /app /config /data
COPY --from=server /kino /usr/local/bin/kino
COPY install/kino.docker.json /etc/kino/kino.json
COPY --chmod=755 install/docker-start.sh /usr/local/bin/kino-start
# starts as root only to give /data (a bind mount Docker made) to uid 1000, then runs both as it (docker-start.sh)
USER root
VOLUME /data
EXPOSE 9118
# healthy within seconds of a start (checked every 5 s while starting), then a check a minute
HEALTHCHECK --interval=1m --timeout=5s --start-period=2m --start-interval=5s CMD curl -fsS http://127.0.0.1:9118/api/health >/dev/null || exit 1
ENTRYPOINT ["/usr/bin/dumb-init", "--", "/usr/local/bin/kino-start"]
