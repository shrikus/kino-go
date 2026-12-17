#!/bin/sh
# Builds client/public/wasm/kino-audio.mjs + kino-audio.wasm: FFmpeg's sound decoders the browser lacks (AC-3,
# E-AC-3, DTS, TrueHD/MLP, MP2) for the in-browser transcoding (src/mse/transcode.ts). LGPL 2.1+: FFmpeg is
# configured without --enable-gpl and --enable-nonfree, only libavcodec and libavutil, only these decoders.
#
# Needs Emscripten (emcc on PATH: emsdk's `source emsdk_env.sh`) and make. Downloads FFmpeg's source at the tag below
# from its official repository into a work folder (default: ./work, left out of git).
#   cd client/wasm && ./build.sh
# Without these two files the server runs as before: such sound is then not transcoded in the browser (the server's
# remux, or the window with the link).
set -eu
FFMPEG_TAG=${FFMPEG_TAG:-n7.1.1}
HERE=$(cd "$(dirname "$0")" && pwd)
WORK=${WORK:-$HERE/work}
OUT=$HERE/../public/wasm
command -v emcc >/dev/null || { echo "emcc not found: install emsdk and source emsdk_env.sh" >&2; exit 1; }
mkdir -p "$WORK" "$OUT"
if [ ! -d "$WORK/ffmpeg" ]; then
  git clone --depth 1 --branch "$FFMPEG_TAG" https://git.ffmpeg.org/ffmpeg.git "$WORK/ffmpeg"
fi
cd "$WORK/ffmpeg"
emconfigure ./configure --prefix="$WORK/prefix" \
  --target-os=none --arch=x86_32 --enable-cross-compile \
  --cc=emcc --cxx=em++ --ar=emar --ranlib=emranlib --nm=emnm \
  --disable-asm --disable-x86asm --disable-inline-asm --disable-runtime-cpudetect --disable-autodetect \
  --disable-pthreads --disable-w32threads --disable-os2threads --disable-network --disable-debug \
  --disable-programs --disable-doc --disable-everything \
  --disable-avdevice --disable-avformat --disable-swscale --disable-swresample --disable-avfilter \
  --enable-decoder=ac3,eac3,dca,truehd,mlp,mp2 \
  --extra-cflags="-O3" --extra-ldflags="-O3"
emmake make -j"$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)"
emmake make install
cd "$HERE"
emcc -O3 kino-audio.c -I"$WORK/prefix/include" "$WORK/prefix/lib/libavcodec.a" "$WORK/prefix/lib/libavutil.a" \
  -o "$OUT/kino-audio.mjs" \
  -sMODULARIZE=1 -sEXPORT_ES6=1 -sENVIRONMENT=worker -sALLOW_MEMORY_GROWTH=1 -sFILESYSTEM=0 \
  -sEXPORTED_FUNCTIONS=_kd_open,_kd_decode,_kd_channels,_kd_rate,_kd_mask,_kd_plane,_kd_close,_malloc,_free \
  -sEXPORTED_RUNTIME_METHODS=HEAPU8,HEAPF32
echo "built: $OUT/kino-audio.mjs, $OUT/kino-audio.wasm (FFmpeg $FFMPEG_TAG, LGPL 2.1+)"
ls -l "$OUT"
