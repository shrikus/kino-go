// kino-audio: the sound decoders the browser lacks (AC-3, E-AC-3, DTS, TrueHD/MLP, MP2) for KinoGo's in-browser
// transcoding (client/src/mse/transcode.ts). FFmpeg's libavcodec (LGPL 2.1+, built without GPL parts: build.sh)
// behind five calls: open, decode a frame, its channels as float planes, close. Built to WebAssembly by build.sh;
// served from the KinoGo server as /wasm/kino-audio.mjs + .wasm and loaded only when a track needs it.

#include <stdlib.h>
#include <string.h>
#include <emscripten/emscripten.h>
#include <libavcodec/avcodec.h>
#include <libavutil/channel_layout.h>
#include <libavutil/mem.h>

#define MAX_CH 16

typedef struct {
  AVCodecContext *c;
  AVPacket *pkt;
  AVFrame *frame;
  float *planes[MAX_CH];
  int cap;      // samples a plane holds
  int channels; // of the last decoded frame
  int rate;
  unsigned mask; // the native channel mask's low 32 bits (0: not known)
} KD;

EMSCRIPTEN_KEEPALIVE void kd_close(KD *k) {
  if (!k) return;
  avcodec_free_context(&k->c);
  av_packet_free(&k->pkt);
  av_frame_free(&k->frame);
  for (int i = 0; i < MAX_CH; i++) free(k->planes[i]);
  free(k);
}

// codec: 1 AC-3, 2 E-AC-3, 3 DTS, 4 TrueHD, 5 MLP, 6 MP2 (transcode.ts WASM)
EMSCRIPTEN_KEEPALIVE KD *kd_open(int codec, const uint8_t *extra, int extra_len, int rate, int channels) {
  static const enum AVCodecID ids[] = {AV_CODEC_ID_NONE, AV_CODEC_ID_AC3, AV_CODEC_ID_EAC3, AV_CODEC_ID_DTS,
                                       AV_CODEC_ID_TRUEHD, AV_CODEC_ID_MLP, AV_CODEC_ID_MP2};
  if (codec < 1 || codec > 6) return NULL;
  const AVCodec *dec = avcodec_find_decoder(ids[codec]);
  if (!dec) return NULL;
  KD *k = calloc(1, sizeof(KD));
  if (!k) return NULL;
  k->c = avcodec_alloc_context3(dec);
  k->pkt = av_packet_alloc();
  k->frame = av_frame_alloc();
  if (!k->c || !k->pkt || !k->frame) { kd_close(k); return NULL; }
  k->c->sample_rate = rate;
  if (channels > 0) av_channel_layout_default(&k->c->ch_layout, channels);
  k->c->request_sample_fmt = AV_SAMPLE_FMT_FLTP;
  if (extra && extra_len > 0) {
    k->c->extradata = av_mallocz(extra_len + AV_INPUT_BUFFER_PADDING_SIZE);
    if (!k->c->extradata) { kd_close(k); return NULL; }
    memcpy(k->c->extradata, extra, extra_len);
    k->c->extradata_size = extra_len;
  }
  if (avcodec_open2(k->c, dec, NULL) < 0) { kd_close(k); return NULL; }
  return k;
}

static int grow(KD *k, int need) {
  if (need <= k->cap) return 0;
  int cap = k->cap ? k->cap : 4096;
  while (cap < need) cap *= 2;
  for (int i = 0; i < MAX_CH; i++) {
    float *p = realloc(k->planes[i], sizeof(float) * cap);
    if (!p) return -1;
    k->planes[i] = p;
  }
  k->cap = cap;
  return 0;
}

// sample: sample i of channel ch of the frame as a float, whatever its format
static float sample(const AVFrame *f, int ch, int i, int channels) {
  enum AVSampleFormat fmt = f->format;
  int planar = av_sample_fmt_is_planar(fmt);
  const uint8_t *d = f->extended_data[planar ? ch : 0];
  int at = planar ? i : i * channels + ch;
  switch (av_get_packed_sample_fmt(fmt)) {
  case AV_SAMPLE_FMT_FLT: return ((const float *)d)[at];
  case AV_SAMPLE_FMT_DBL: return (float)((const double *)d)[at];
  case AV_SAMPLE_FMT_S16: return ((const int16_t *)d)[at] / 32768.0f;
  case AV_SAMPLE_FMT_S32: return ((const int32_t *)d)[at] / 2147483648.0f;
  case AV_SAMPLE_FMT_U8: return (((const uint8_t *)d)[at] - 128) / 128.0f;
  default: return 0;
  }
}

// kd_decode: one frame of the file in; the samples a channel it gave (0: none yet, <0: an error)
EMSCRIPTEN_KEEPALIVE int kd_decode(KD *k, const uint8_t *data, int len) {
  if (!k || len <= 0) return -1;
  if (av_new_packet(k->pkt, len) < 0) return -1;
  memcpy(k->pkt->data, data, len);
  int ret = avcodec_send_packet(k->c, k->pkt);
  av_packet_unref(k->pkt);
  if (ret < 0) return ret;
  int n = 0;
  for (;;) {
    ret = avcodec_receive_frame(k->c, k->frame);
    if (ret < 0) break;
    int ch = k->frame->ch_layout.nb_channels;
    if (ch > MAX_CH) ch = MAX_CH;
    if (grow(k, n + k->frame->nb_samples) < 0) { av_frame_unref(k->frame); return -1; }
    for (int c = 0; c < ch; c++)
      for (int i = 0; i < k->frame->nb_samples; i++) k->planes[c][n + i] = sample(k->frame, c, i, k->frame->ch_layout.nb_channels);
    n += k->frame->nb_samples;
    k->channels = ch;
    k->rate = k->frame->sample_rate;
    k->mask = k->frame->ch_layout.order == AV_CHANNEL_ORDER_NATIVE ? (unsigned)(k->frame->ch_layout.u.mask & 0xffffffffu) : 0;
    av_frame_unref(k->frame);
  }
  return n;
}

EMSCRIPTEN_KEEPALIVE int kd_channels(KD *k) { return k ? k->channels : 0; }
EMSCRIPTEN_KEEPALIVE int kd_rate(KD *k) { return k ? k->rate : 0; }
EMSCRIPTEN_KEEPALIVE unsigned kd_mask(KD *k) { return k ? k->mask : 0; }
EMSCRIPTEN_KEEPALIVE float *kd_plane(KD *k, int ch) { return k && ch >= 0 && ch < MAX_CH ? k->planes[ch] : NULL; }
