// KinoGo for Samsung TVs: the server's address once (kept on the TV), then the server's own web client full screen —
// in a frame of this page, with the remote. A page opened from the server has none of the TV's own API, this one has:
// the client asks it to play (client/src/shell.ts), and the TV's player (AVPlay) plays what a browser cannot —
// HEVC, 10 bit, HDR, Dolby Vision, DTS, TrueHD, every track of an MKV. While opening, any key within 2 s stops and lets
// the address be changed (a server moved, a typo).
(function () {
  var KEY = 'kinogo_server';
  // a build for one server (tizen/build.sh <url>) opens it without asking for the address; the public build asks
  var DEFAULT = '';
  // the first start: this address stands in the field, the button has the focus — OK opens it, another one is typed over it
  var FIRST = 'kinom.net';
  // mark: a step, told to the server as a tiny image request (seen in its log; a TV has no console)
  function mark(step) {
    try {
      var base = (server || localStorage.getItem(KEY) || DEFAULT || '').replace(/\/+$/, '');
      if (base) new Image().src = base + '/favicon.png?tizen=' + encodeURIComponent(step) + '&t=' + Date.now();
    } catch (e) { /* nothing to tell */ }
  }
  window.onerror = function (m, src, line) { mark('error:' + m + '@' + line); };
  var $ = function (id) { return document.getElementById(id); };
  var form = $('form'), addr = $('addr'), err = $('err'), going = $('going'), start = $('start'), frame = $('frame');
  var submit = form.querySelector('button');
  var server = ''; // the address the frame holds
  var shellSeen = false; // the client in the frame said hello

  // the remote's media and colour keys come to the pages too (the web client and the player handle what they know)
  try {
    if (window.tizen && tizen.tvinputdevice) {
      tizen.tvinputdevice.registerKeyBatch(['MediaPlayPause', 'MediaPlay', 'MediaPause', 'MediaStop', 'MediaFastForward',
        'MediaRewind', 'ColorF0Red', 'ColorF1Green', 'ColorF2Yellow', 'ColorF3Blue', 'ChannelUp', 'ChannelDown'])
    }
  } catch (e) { /* an old TV without some keys */ }

  // the server's own name and logo, as its client last told them (hello): the start page shows them from then on; kept
  // with the address, another server starts as KinoGo again
  var BRAND = 'kinogo_brand', NAME = 'KinoGo';
  function keepBrand(name, logo) {
    if (typeof name !== 'string' || !name) return; // an older server
    try {
      localStorage.setItem(BRAND, JSON.stringify({ url: localStorage.getItem(KEY) || DEFAULT, name: name.slice(0, 32), logo: typeof logo === 'string' && /^\/[^/]/.test(logo) ? logo : '' }));
    } catch (e) { /* no room */ }
  }
  function drawBrand() {
    var b = null, url = localStorage.getItem(KEY) || DEFAULT;
    try { b = JSON.parse(localStorage.getItem(BRAND) || 'null'); } catch (e) { /* a broken one */ }
    if (!b || !b.name || b.url !== url || b.name === NAME) return;
    $('brand-name').textContent = b.name;
    if (!b.logo) return;
    var pic = $('brand-logo');
    pic.onerror = function () { pic.onerror = null; pic.src = 'icon.png'; };
    pic.src = url.replace(/\/+$/, '') + b.logo;
  }

  function exitApp() {
    try { tizen.application.getCurrentApplication().exit(); } catch (x) { /* not on a TV */ }
  }

  // normalize: no scheme — a name goes to https, an address (an IP, a port) to http; a host must have a dot
  function normalize(s) {
    s = (s || '').trim().replace(/\/+$/, '');
    if (!s) return '';
    if (!/^https?:\/\//i.test(s)) s = (/^[0-9.]+(:\d+)?(\/.*)?$/.test(s) || /:\d+(\/.*)?$/.test(s) ? 'http://' : 'https://') + s;
    var host = s.replace(/^https?:\/\//i, '').split(/[/:]/)[0];
    if (host.indexOf('.') < 0 && host !== 'localhost') return '';
    return s;
  }

  // typed: what was typed and did not do, left in the field to be put right
  function ask(msg, typed) {
    frame.hidden = true;
    frame.removeAttribute('src');
    start.hidden = false;
    going.hidden = true;
    form.hidden = false;
    err.textContent = msg || '';
    var known = localStorage.getItem(KEY) || DEFAULT;
    addr.value = typed || known || FIRST;
    setTimeout(function () { (typed || known ? addr : submit).focus(); }, 50);
  }

  // open: the server's client in the frame; no hello from it in 25 s — the address page with a word
  function open(url) {
    mark('go');
    server = url.replace(/\/+$/, '');
    shellSeen = false;
    clientOrigin = ''; // the first hello after this tells whose the client is (the address may redirect elsewhere)
    frame.hidden = false;
    frame.src = server + '/';
    start.hidden = true;
    frame.onload = function () { try { frame.focus(); } catch (e) { /* nothing */ } };
    setTimeout(function () {
      if (!shellSeen && !playing) ask('KinoGo не ответил по адресу ' + server.replace(/^https?:\/\//, ''));
    }, 25000);
  }

  // answers: KinoGo is at url (its /api/health); cb(true | false | null — the TV let no request out: unknown)
  function answers(url, cb) {
    var x = new XMLHttpRequest();
    var done = false;
    var end = function (v) { if (!done) { done = true; cb(v); } };
    try {
      x.open('GET', url + '/api/health');
      x.timeout = 5000;
      x.onload = function () { end(x.status === 200 && x.responseText.indexOf('"version"') >= 0); };
      x.onerror = function () { end(x.status === 0 ? null : false); };
      x.ontimeout = function () { end(false); };
      x.send();
    } catch (err) { end(null); }
  }

  // probe: the first of the addresses where KinoGo answers; none — the first anyway when the TV allowed no check
  function probe(list, i, unknown) {
    if (i >= list.length) {
      if (unknown) return go(list[0]);
      return ask('KinoGo не отвечает: ' + list.join(' и '), (addr.value || '').trim());
    }
    answers(list[i], function (ok) {
      if (ok) return go(list[i]);
      probe(list, i + 1, unknown || ok === null);
    });
  }

  function go(url) {
    localStorage.setItem(KEY, url);
    open(url);
  }

  form.addEventListener('submit', function (e) {
    e.preventDefault();
    var typed = (addr.value || '').trim();
    var url = normalize(typed);
    if (!url) return ask('Это не похоже на адрес сервера', typed);
    // no scheme typed: the guessed one, then the other (a server at home may have no https, a site no http)
    var list = /^https?:\/\//i.test(typed) ? [url] : [url, url.indexOf('https:') === 0 ? 'http:' + url.slice(6) : 'https:' + url.slice(5)];
    form.hidden = true;
    going.hidden = false;
    $('going-text').textContent = 'Проверяю ' + url.replace(/^https?:\/\//, '');
    probe(list, 0, false);
  });

  // ---- the client in the frame ----

  var avplay = null;
  try { if (window.webapis && webapis.avplay) avplay = webapis.avplay; } catch (e) { /* no TV player */ }

  var originOf = function (u) { return u.replace(/^(https?:\/\/[^/]+).*$/, '$1'); };
  // the client's origin as its hello says it (the frame may have been redirected: http → https, another port or
  // case — the typed address's origin would drop every message, and the app would send the viewer back to it)
  var clientOrigin = '';
  function toClient(msg) {
    try { frame.contentWindow.postMessage(msg, clientOrigin || originOf(server)); } catch (e) { /* gone */ }
  }

  // ours: a page of the server the viewer chose (its host; the scheme and port may have changed on a redirect) —
  // only it may have this page make requests for it: a site the frame wandered to must not reach the home network
  var hostOf = function (u) { return u.replace(/^https?:\/\//i, '').replace(/[/:].*$/, '').toLowerCase(); };
  var ours = function (origin) { return !!server && hostOf(origin) === hostOf(server); };

  // proxyFetch: a request the client's https page may not make (an http TorrServer: the mixed-content rule), made
  // from this page, which no such rule binds; the whole answer goes back as an ArrayBuffer (fetched)
  var fetches = {};
  function proxyFetch(d) {
    var id = d.id, x = new XMLHttpRequest();
    var done = function (msg) {
      if (!fetches[id]) return;
      delete fetches[id];
      msg.kg = 'fetched';
      msg.id = id;
      toClient(msg);
    };
    fetches[id] = x;
    try {
      x.open(d.method === 'POST' ? 'POST' : 'GET', d.url, true);
      x.responseType = 'arraybuffer';
      var h = d.headers && typeof d.headers === 'object' ? d.headers : {};
      for (var k in h) if (Object.prototype.hasOwnProperty.call(h, k) && typeof h[k] === 'string') x.setRequestHeader(k, h[k]);
      x.onload = function () { done({ status: x.status, body: x.response }); };
      x.onerror = function () { done({ error: 'network' }); };
      x.ontimeout = function () { done({ error: 'timeout' }); };
      x.send(typeof d.body === 'string' ? d.body : null);
    } catch (err) { done({ error: String((err && err.message) || err) }); }
  }

  window.addEventListener('message', function (e) {
    if (!server || e.source !== frame.contentWindow) return; // our frame only (whatever it was redirected to)
    // the client's origin: the server's own, or the first one that said hello after open (the typed address
    // redirected there) — a site the frame wandered to later says hello in vain: it gets no player and no exit
    if (e.data && e.data.kg === 'hello' && (!clientOrigin || ours(e.origin))) clientOrigin = e.origin;
    if (e.origin !== clientOrigin) return;
    var d = e.data || {};
    if (d.kg === 'hello') {
      shellSeen = true;
      keepBrand(d.name, d.logo);
      toClient({ kg: 'shell', avplay: !!avplay, fetch: ours(e.origin) });
      mark('hello:avplay=' + !!avplay);
    } else if (d.kg === 'play' && avplay && typeof d.url === 'string') {
      play(d.url, String(d.title || ''), +d.position || 0, typeof d.alt === 'string' ? d.alt : '',
        { sub: String(d.sub || ''), poster: typeof d.poster === 'string' ? d.poster : '' }, d.tracks && typeof d.tracks === 'object' ? d.tracks : {});
    } else if (d.kg === 'marks' && playing) {
      marks = d.marks && typeof d.marks === 'object' ? d.marks : {};
      hasNext = !!d.next;
      drawSkip();
      drawCtl();
    } else if (d.kg === 'tracks' && playing) {
      named = { AUDIO: Array.isArray(d.audio) ? d.audio : [], TEXT: Array.isArray(d.subs) ? d.subs : [] };
      drawCtl();
    } else if (d.kg === 'exit') {
      exitApp();
    } else if (d.kg === 'fetch' && ours(e.origin) && typeof d.url === 'string' && /^https?:\/\//i.test(d.url)) {
      proxyFetch(d);
    } else if (d.kg === 'fetch-abort' && fetches[d.id]) {
      var x = fetches[d.id];
      delete fetches[d.id];
      try { x.abort(); } catch (err) { /* done already */ }
    }
  });

  // ---- the TV's player ----

  var player = $('player'), fill = $('fill'), knob = $('knob'), now = $('now'), total = $('total'), stateEl = $('state'),
    subs = $('subs'), menu = $('menu'), av = $('av'), skipEl = $('skip'), ctl = $('ctl'), info = $('info'), note = $('note'),
    clockEl = $('clock');
  var playing = false, paused = false, startedAt = 0, current = 0, length = 0, osdTimer = 0, seekTo = -1, seekTimer = 0;
  var menuItems = null, menuPick = 0;

  function clock(s) {
    s = Math.max(0, Math.floor(s));
    var h = Math.floor(s / 3600), m = Math.floor(s % 3600 / 60), sec = s % 60;
    return (h ? h + ':' + (m < 10 ? '0' : '') : '') + m + ':' + (sec < 10 ? '0' : '') + sec;
  }
  // showState: the middle of the screen — a word (ring: with the loading ring), or the paused sign (text 'pause')
  function showState(text, ring) {
    stateEl.hidden = !text;
    if (text === 'pause') {
      stateEl.innerHTML = '<svg viewBox="0 0 24 24"><path d="' + icons.pause + '"/></svg>';
      return;
    }
    stateEl.innerHTML = text ? (ring ? '<div class="ring"></div>' : '') + '<span></span>' : '';
    if (text) stateEl.querySelector('span').textContent = text;
  }
  function draw() {
    var t = seekTo >= 0 ? seekTo : current;
    var at = length ? Math.min(100, t / length * 100) + '%' : '0';
    now.textContent = clock(t);
    total.textContent = length ? '−' + clock(length - t) + ' · ' + clock(length) : '';
    fill.style.width = at;
    knob.style.left = at;
    var d = new Date();
    clockEl.textContent = (d.getHours() < 10 ? '0' : '') + d.getHours() + ':' + (d.getMinutes() < 10 ? '0' : '') + d.getMinutes();
  }
  // poke: the panel up (the top and the bottom, as the client's player), down again after 4 s unless paused or a menu
  function poke() {
    player.classList.remove('off');
    clearTimeout(osdTimer);
    osdTimer = setTimeout(function () {
      if (!paused && !menuItems) { player.classList.add('off'); ctlPick = -1; info.hidden = true; drawCtl(); }
    }, 4000);
    draw();
    drawCtl();
  }
  function hidePanel() {
    clearTimeout(osdTimer);
    player.classList.add('off');
    ctlPick = -1;
    info.hidden = true;
    skipEl.classList.remove('on');
    drawCtl();
  }
  // flash: a word in the middle for a moment (a seek's step)
  function flash(text) {
    note.textContent = text;
    note.hidden = false;
    clearTimeout(note.timer);
    note.timer = setTimeout(function () { note.hidden = true; }, 1000);
  }

  // ---- the control row: as the client's player (client/src/screens/player.tsx; the icons: its ui/icons.tsx) ----

  var icons = {
    play: 'M8 5.14v13.72a1 1 0 0 0 1.5.86l11-6.86a1 1 0 0 0 0-1.72l-11-6.86A1 1 0 0 0 8 5.14z',
    pause: 'M7 5h3.5v14H7zM13.5 5H17v14h-3.5z',
    back: 'M12 5V2L7 6l5 4V7a6 6 0 1 1-6 6H4a8 8 0 1 0 8-8zm-1.2 11h-1.3v-4.3l-1.3.4v-1l2.4-.9h.2zm5.6-2.3c0 .8-.2 1.4-.5 1.8-.3.4-.8.6-1.4.6-.6 0-1-.2-1.4-.6-.3-.4-.5-1-.5-1.8v-1c0-.8.2-1.4.5-1.8.3-.4.8-.6 1.4-.6.6 0 1 .2 1.4.6.3.4.5 1 .5 1.8zm-1.3-1.1c0-.5-.1-.8-.2-1-.1-.2-.3-.3-.5-.3s-.4.1-.5.3c-.1.2-.2.5-.2 1v1.3c0 .5.1.8.2 1 .1.2.3.3.5.3s.4-.1.5-.3c.1-.2.2-.6.2-1z',
    fwd: 'M12 5V2l5 4-5 4V7a6 6 0 1 0 6 6h2a8 8 0 1 1-8-8zm-1.2 11h-1.3v-4.3l-1.3.4v-1l2.4-.9h.2zm5.6-2.3c0 .8-.2 1.4-.5 1.8-.3.4-.8.6-1.4.6-.6 0-1-.2-1.4-.6-.3-.4-.5-1-.5-1.8v-1c0-.8.2-1.4.5-1.8.3-.4.8-.6 1.4-.6.6 0 1 .2 1.4.6.3.4.5 1 .5 1.8zm-1.3-1.1c0-.5-.1-.8-.2-1-.1-.2-.3-.3-.5-.3s-.4.1-.5.3c-.1.2-.2.5-.2 1v1.3c0 .5.1.8.2 1 .1.2.3.3.5.3s.4-.1.5-.3c.1-.2.2-.6.2-1z',
    next: 'M6 5.5v13l9.5-6.5zM16.5 5H19v14h-2.5z',
    audio: 'M12 3v10.55A4 4 0 1 0 14 17V7h4V3z',
    subs: 'M20 4H4a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zM4 12h4v2H4zm10 6H4v-2h10zm6 0h-4v-2h4zm0-4H10v-2h10z',
    info: 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm1 15h-2v-6h2zm0-8h-2V7h2z'
  };
  var ctlPick = -1; // the focused button, -1: off the row (the arrows seek)
  function buttons() {
    var b = [
      { title: paused ? 'Смотреть' : 'Пауза', icon: paused ? 'play' : 'pause', run: togglePause },
      { title: '−10 с', icon: 'back', run: function () { seek(-10); } },
      { title: '+10 с', icon: 'fwd', run: function () { seek(10); } }
    ];
    if (hasNext) b.push({ title: 'Следующая серия', icon: 'next', run: function () { stop('next'); } });
    b.push({ title: 'Звук', icon: 'audio', run: function () { openMenu('AUDIO'); } });
    b.push({ title: 'Субтитры', icon: 'subs', run: function () { openMenu('TEXT'); } });
    b.push({ title: 'Информация', icon: 'info', run: toggleInfo });
    return b;
  }
  function drawCtl() {
    var b = buttons();
    if (ctlPick >= b.length) ctlPick = b.length - 1;
    var html = '';
    for (var i = 0; i < b.length; i++) {
      html += '<div' + (i === ctlPick ? ' class="focus"' : '') + '><svg viewBox="0 0 24 24"><path d="' + icons[b[i].icon] + '"/></svg>' +
        (i === ctlPick ? '<span>' + b[i].title + '</span>' : '') + '</div>';
    }
    ctl.innerHTML = html + '<span id="track" class="muted"></span>';
    $('track').textContent = trackLine();
  }

  // the tracks playing now, in words: the sound's, the subtitles' when on (the row's right end, the info)
  function streams() {
    var cur = {};
    try {
      var all = avplay.getTotalTrackInfo() || [], on = avplay.getCurrentStreamInfo() || [], n = { AUDIO: 0, TEXT: 0, VIDEO: 0 };
      var picked = {};
      for (var k = 0; k < on.length; k++) picked[on[k].type + ':' + on[k].index] = true;
      for (var i = 0; i < all.length; i++) {
        var t = all[i], no = n[t.type]++;
        if (picked[t.type + ':' + t.index]) cur[t.type] = { name: trackName(t, no), raw: t };
      }
    } catch (e) { /* not ready */ }
    return cur;
  }
  function trackLine() {
    var c = streams();
    return (c.AUDIO ? c.AUDIO.name : '') + (c.TEXT && !subsOff ? ' · субтитры: ' + c.TEXT.name : '');
  }
  // the info: what plays, as the client's player shows it (the TV's player knows less: no peers, no buffer)
  function toggleInfo() {
    if (!info.hidden) { info.hidden = true; return; }
    var c = streams(), v = '';
    if (c.VIDEO) {
      var x = {};
      try { x = JSON.parse(c.VIDEO.raw.extra_info || '{}'); } catch (e) { /* plain */ }
      v = [x.fourCC, x.Width && x.Height ? x.Width + '×' + x.Height : ''].filter(Boolean).join(' · ');
    }
    var rows = [['Видео', v], ['Аудио', c.AUDIO ? c.AUDIO.name : ''], ['Субтитры', c.TEXT && !subsOff ? c.TEXT.name : 'выключены'],
      ['Плеер', 'телевизора (AVPlay)']];
    var html = '<h3>Информация</h3><table><tbody>';
    for (var i = 0; i < rows.length; i++) html += '<tr><td>' + rows[i][0] + '</td><td></td></tr>';
    info.innerHTML = html + '</tbody></table>';
    var cells = info.querySelectorAll('td:last-child');
    for (var j = 0; j < rows.length; j++) cells[j].textContent = rows[j][1] || '…';
    info.hidden = false;
  }

  // ---- the skip button: the intro, the recap, the end credits (marks from the client, for this video's length) ----

  var marks = {}, hasNext = false, skipNow = null;
  // skipAt: what to skip at t — {label, to: seconds | 'next'} or null (as the client's own player: screens/player.tsx)
  function skipAt(t) {
    var within = function (p) { return p && p[1] > p[0] && t >= p[0] && t < p[1] - 1; };
    if (within(marks.intro)) return { label: 'Пропустить заставку', to: marks.intro[1] };
    if (within(marks.recap)) return { label: 'Пропустить пересказ', to: marks.recap[1] };
    var c = marks.credits;
    if (c && c[0] > 0 && t >= c[0] && (!c[1] || t < c[1] - 1) && (hasNext || c[1])) {
      return hasNext ? { label: 'Следующая серия', to: 'next' } : { label: 'Пропустить титры', to: c[1] };
    }
    return null;
  }
  function drawSkip() {
    var s = playing && !menuItems ? skipAt(seekTo >= 0 ? seekTo : current) : null;
    if ((s ? s.label + s.to : '') === (skipNow ? skipNow.label + skipNow.to : '')) return;
    skipNow = s;
    skipEl.hidden = !s;
    skipEl.classList.remove('on');
    if (s) {
      skipEl.innerHTML = '<span></span><span class="muted"> · OK</span>';
      skipEl.querySelector('span').textContent = s.label;
    }
  }
  function doSkip() {
    clearTimeout(seekTimer); // an arrow's seek waiting: the skip goes over it
    seekTo = -1;
    var s = skipNow;
    if (!s) return;
    skipNow = null;
    skipEl.hidden = true;
    if (s.to === 'next') return stop('next');
    var to = s.to;
    current = to;
    try { avplay.seekTo(Math.floor(to * 1000), function () { draw(); drawSkip(); }, function () { drawSkip(); }); } catch (e) { /* not ready */ }
    poke();
  }

  // alt: the same at another address (TorrServer's home one), tried once when url fails — the TV's player may not take
  // the public address's TLS (a certificate's root its system does not know) while its browser does
  var altUrl = '', lastTitle = '', lastPos = 0;
  var lastMeta = { sub: '', poster: '' };
  var attempt = 0; // a play's number: a callback of an earlier one (AVPlay often reports one failure twice) is ignored
  var failTimer = 0;
  // want: the sound and subtitles chosen in this release before ({a, t}: the n-th of each kind, t -1: off), set as the
  // video opens; picked: what the viewer switches to in this play, told to the client when it stops
  var want = {}, picked = {};
  function play(url, title, position, alt, meta, tracks) {
    var my = ++attempt;
    if (tracks) want = tracks; // a retry at the other address (tryAlt) keeps them
    picked = {};
    var live = function () { return my === attempt && playing; };
    clearTimeout(failTimer);
    clearTimeout(seekTimer);
    seekTo = -1;
    failed = '';
    subsOff = false; // a new video: its subtitles as the file has them
    if (alt !== undefined) altUrl = alt && alt !== url ? alt : '';
    if (meta) lastMeta = meta;
    lastTitle = title;
    lastPos = position || 0;
    playing = true;
    paused = false;
    current = position || 0;
    length = 0;
    startedAt = Date.now();
    $('title').textContent = title;
    $('sub').textContent = lastMeta.sub;
    var pic = $('poster');
    pic.hidden = !lastMeta.poster;
    if (lastMeta.poster) pic.src = lastMeta.poster;
    info.hidden = true;
    note.hidden = true;
    named = { AUDIO: [], TEXT: [] };
    marks = {}; // the client sends them again for this video's length (prepareAsync below)
    hasNext = false;
    skipNow = null;
    skipEl.hidden = true;
    ctlPick = -1;
    subs.textContent = '';
    menu.hidden = true;
    menuItems = null;
    frame.hidden = true;
    av.hidden = false;
    player.hidden = false;
    document.body.classList.add('playing');
    player.focus();
    showState('Загружаю', true);
    poke();
    mark('play');
    try {
      try { avplay.close(); } catch (x) { /* none open */ }
      avplay.open(url);
      avplay.setDisplayRect(0, 0, 1920, 1080);
      avplay.setDisplayMethod('PLAYER_DISPLAY_MODE_LETTER_BOX');
      avplay.setListener({
        onbufferingstart: function () { if (live()) showState('Буферизация', true); },
        onbufferingprogress: function (p) { if (live()) showState('Буферизация · ' + p + '%', true); },
        onbufferingcomplete: function () { if (live()) showState(paused ? 'pause' : ''); },
        oncurrentplaytime: function (ms) { if (!live()) return; current = ms / 1000; if (!player.classList.contains('off')) draw(); drawSkip(); },
        onstreamcompleted: function () { if (live()) stop('playback_completion'); },
        onerror: function (type) { if (!live()) return; mark('avplay-error:' + type); if (!tryAlt()) fail('Телевизор не смог воспроизвести: ' + type, type); },
        onsubtitlechange: function (duration, text) {
          // turned off: nothing drawn (setSilentSubtitle before the play starts may be let pass by the TV)
          if (subsOff) { subs.textContent = ''; return; }
          subs.textContent = subText(text);
          clearTimeout(subs.timer);
          subs.timer = setTimeout(function () { subs.textContent = ''; }, +duration || 3000);
        }
      });
      avplay.prepareAsync(function () {
        if (!live()) return;
        length = avplay.getDuration() / 1000;
        if (length > 0) toClient({ kg: 'length', duration: length }); // the client answers with the marks for it
        var go = function () {
          avplay.play();
          // the tracks chosen before, once it plays: set before play (and before the seek) AVPlay lets them pass and the
          // file's default ones play; once more a moment later, for a TV still settling the start
          applyTracks();
          setTimeout(function () { if (live()) applyTracks(true); }, 1500);
          if (subsOff) try { avplay.setSilentSubtitle(true); } catch (e) { /* not now */ }
          showState('');
          poke();
        };
        // where it stopped (maybe in another release of the episode: past this file's end is from the start). A seek the
        // TV refuses (Tizen 5.5 threw TypeMismatchError here, and the start failed whole): it plays, then seeks once more
        var pos = +position || 0;
        var at = pos > 5 && (!(length > 0) || pos < length - 10) ? Math.floor(pos * 1000) : 0;
        if (!at) go();
        else {
          try { avplay.seekTo(at, go, go); } catch (e) {
            mark('avplay-seek:' + (e && (e.name || e.message)));
            go();
            setTimeout(function () {
              if (!live()) return;
              try { avplay.seekTo(at, function () { current = at / 1000; draw(); }, function () {}); } catch (x) { mark('avplay-seek2:' + (x && x.name)); }
            }, 1500);
          }
        }
      }, function (e) {
        if (!live()) return;
        mark('avplay-prepare:' + (e && e.name));
        if (!tryAlt()) fail('Телевизор не смог открыть поток' + (e && e.message ? ': ' + e.message : ''), (e && (e.name || e.message)) || 'error');
      });
    } catch (e) {
      mark('avplay-open:' + e.message);
      if (!tryAlt()) fail('Телевизор не смог открыть поток: ' + e.message, e.message);
    }
  }

  // subText: a subtitle line as AVPlay hands it — an SRT's markup still in (<br>, <i>, <font color>, {\an8}): its line
  // breaks kept, the rest dropped, the entities read
  function subText(t) {
    return String(t || '')
      .replace(/<br\s*\/?>|\\N/gi, '\n')
      .replace(/<[^>]*>/g, '')
      .replace(/\{\\[^}]*\}/g, '')
      .replace(/&nbsp;/g, ' ').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, '&')
      .replace(/[ \t]+\n/g, '\n').trim();
  }

  // tryAlt: the other address, once (an error comes again from it: it fails as usual)
  function tryAlt() {
    if (!altUrl) return false;
    var a = altUrl;
    altUrl = '';
    mark('alt');
    try { avplay.stop(); } catch (e) { /* not playing */ }
    play(a, lastTitle, Math.max(current, lastPos), '', lastMeta); // where it got to, not where it began
    return true;
  }

  // fail: a word on the screen, then back to the client (it shows its own error)
  // fail: a word on the screen, then back to the client with the player's error (it finds out why: client/src/torr.ts)
  var failed = '';
  function fail(text, type) {
    if (failed) return; // said once
    failed = type || text;
    showState(text, false);
    clearTimeout(failTimer);
    failTimer = setTimeout(function () { stop('error'); }, 3000);
  }

  function stop(end) {
    if (!playing) return;
    clearTimeout(failTimer);
    if (failed) end = 'error'; // Back while the failure shows: still the error (the client finds out why)
    playing = false;
    var pos = current;
    try { length = length || avplay.getDuration() / 1000; } catch (e) { /* closed */ }
    try { avplay.stop(); } catch (e) { /* not playing */ }
    try { avplay.close(); } catch (e) { /* not open */ }
    clearTimeout(osdTimer);
    clearTimeout(seekTimer);
    seekTo = -1;
    skipNow = null;
    skipEl.hidden = true;
    player.hidden = true;
    av.hidden = true;
    document.body.classList.remove('playing');
    frame.hidden = false;
    try { frame.focus(); } catch (e) { /* nothing */ }
    mark('stop:' + end + '@' + Math.round(pos));
    toClient({ kg: 'done', result: { ok: end !== 'error', elapsed: (Date.now() - startedAt) / 1000, position: pos, duration: length, end: end, error: end === 'error' ? failed : undefined, tracks: picked } });
    failed = '';
  }

  function togglePause() {
    try {
      if (paused) avplay.play(); else avplay.pause();
      paused = !paused;
      showState(paused ? 'pause' : '');
    } catch (e) { /* not ready */ }
    poke();
  }

  // seek: presses add up (a quick run of ← moves far), the player jumps once they stop
  function seek(by) {
    if (!length) return;
    seekTo = Math.max(0, Math.min(length - 5, (seekTo >= 0 ? seekTo : current) + by));
    var d = seekTo - current;
    flash((d >= 0 ? '+' : '−') + clock(Math.abs(d)));
    poke();
    clearTimeout(seekTimer);
    seekTimer = setTimeout(function () {
      var to = seekTo;
      seekTo = -1;
      try { avplay.seekTo(Math.floor(to * 1000), function () { current = to; draw(); }, function () { draw(); }); } catch (e) { /* not ready */ }
    }, 600);
  }

  // ---- tracks: the red key — sound, the green one — subtitles ----

  // trackName: what AVPlay says of a track, in words — "Русский · AC3 5.1"; subtitles come with no name: their number
  var langs = { rus: 'Русский', ru: 'Русский', eng: 'English', en: 'English', ukr: 'Українська', uk: 'Українська', jpn: '日本語',
    ja: '日本語', ger: 'Deutsch', deu: 'Deutsch', fre: 'Français', fra: 'Français', spa: 'Español', ita: 'Italiano', kor: '한국어', chi: '中文', zho: '中文' };
  var codecs = { 'audio/x-ac3': 'AC3', 'audio/x-eac3': 'E-AC3', 'audio/x-dts': 'DTS', 'audio/x-true-hd': 'TrueHD', 'audio/mpeg': 'MP3',
    'audio/x-aac': 'AAC', 'audio/mp4a-latm': 'AAC', 'audio/x-opus': 'Opus', 'audio/x-flac': 'FLAC' };
  // named: the file's tracks in words from the client (the server looked into the file) — by their order in it
  var named = { AUDIO: [], TEXT: [] };
  // fromClient: the client's name for the i-th track of a kind; subtitles only when the counts agree (AVPlay may leave
  // the picture ones out: then the text ones alone are tried), else none — a wrong name is worse than a number
  function fromClient(kind, i) {
    var list = named[kind] || [], total = 0;
    try {
      var all = avplay.getTotalTrackInfo() || [];
      for (var k = 0; k < all.length; k++) if (all[k].type === kind) total++;
    } catch (e) { return ''; }
    if (kind === 'TEXT' && list.length !== total) {
      // the text ones (not pictures, not teletext)
      list = list.filter(function (x) { return /subrip|srt|ass|ssa|webvtt|mov_text/i.test(x.codec || ''); });
    }
    return list.length === total && list[i] ? list[i].name : '';
  }
  function trackName(t, i) {
    var x = {};
    try { x = JSON.parse(t.extra_info || '{}'); } catch (e) { /* plain */ }
    var given = fromClient(t.type, i);
    if (t.type === 'TEXT') return given || (x.track_lang ? (langs[x.track_lang] || x.track_lang) : 'Субтитры ' + (i + 1));
    var parts = [];
    var lang = x.language || '';
    parts.push(given || (lang ? langs[lang] || lang : 'Дорожка ' + (i + 1)));
    if (x.fourCC) parts.push(codecs[x.fourCC] || x.fourCC.replace(/^audio\/(x-)?/, '').toUpperCase());
    var ch = +x.channels;
    if (ch) parts.push(ch === 6 ? '5.1' : ch === 8 ? '7.1' : ch === 2 ? 'стерео' : ch + ' кан.');
    return parts.join(' · ');
  }

  function openMenu(kind) {
    var all = [];
    try { all = avplay.getTotalTrackInfo() || []; } catch (e) { /* not ready */ }
    var cur = {};
    try {
      var info = avplay.getCurrentStreamInfo() || [];
      for (var k = 0; k < info.length; k++) cur[info[k].type + ':' + info[k].index] = true;
    } catch (e) { /* none */ }
    var items = [];
    if (kind === 'TEXT') items.push({ label: 'Выключены', off: true, on: subsOff });
    for (var i = 0, n = 0; i < all.length; i++) {
      if (all[i].type !== kind) continue;
      items.push({ label: trackName(all[i], n++), index: all[i].index, on: !(kind === 'TEXT' && subsOff) && !!cur[kind + ':' + all[i].index] });
    }
    if (items.length === (kind === 'TEXT' ? 1 : 0)) {
      showState(kind === 'TEXT' ? 'Субтитров нет' : 'Других дорожек нет');
      setTimeout(function () { if (playing && !paused) showState(''); }, 1500);
      return;
    }
    menuItems = { kind: kind, list: items };
    menuPick = 0;
    for (var j = 0; j < items.length; j++) if (items[j].on) menuPick = j;
    drawMenu();
    poke();
  }

  var subsOff = false;
  function drawMenu() {
    if (!menuItems) { menu.hidden = true; return; }
    menu.hidden = false;
    menu.innerHTML = '';
    var h = document.createElement('h3');
    h.textContent = menuItems.kind === 'AUDIO' ? 'Звук' : 'Субтитры';
    menu.appendChild(h);
    for (var i = 0; i < menuItems.list.length; i++) {
      var d = document.createElement('div');
      d.textContent = (menuItems.list[i].on ? '✓ ' : '') + menuItems.list[i].label;
      if (menuItems.list[i].on) d.className = 'on';
      if (i === menuPick) d.className += ' focus';
      menu.appendChild(d);
    }
  }

  // applyTracks: the chosen ones, if this file has them (the n-th of the kind); a track already playing is not set again
  // (AVPlay rebuffers on each switch). again: the second try — said to the server only when it had to change something
  function applyTracks(again) {
    if (want.a === undefined && want.t === undefined) return;
    // off is first and on its own: a sound track the TV refuses must not bring the subtitles back
    if (want.t === -1) silence();
    var all = [], cur = {};
    try { all = avplay.getTotalTrackInfo() || []; } catch (e) { mark('tracks-info:' + (e && (e.name || e.message))); return; }
    try {
      var on = avplay.getCurrentStreamInfo() || [];
      for (var k = 0; k < on.length; k++) cur[on[k].type + ':' + on[k].index] = true;
    } catch (e) { /* none yet */ }
    var nth = function (kind, n) {
      for (var i = 0, j = 0; i < all.length; i++) if (all[i].type === kind && j++ === n) return all[i];
      return null;
    };
    var did = [];
    try {
      var a = typeof want.a === 'number' ? nth('AUDIO', want.a) : null;
      if (a && !cur['AUDIO:' + a.index]) { avplay.setSelectTrack('AUDIO', a.index); did.push('a' + want.a); }
      if (typeof want.t === 'number' && want.t >= 0) {
        var t = nth('TEXT', want.t);
        if (t) {
          if (!cur['TEXT:' + t.index]) { avplay.setSelectTrack('TEXT', t.index); did.push('t' + want.t); }
          avplay.setSilentSubtitle(false);
          subsOff = false;
        }
      }
    } catch (e) { mark('tracks-apply:' + (e && (e.name || e.message))); return; }
    if (did.length) mark((again ? 'tracks-again:' : 'tracks:') + did.join(','));
  }

  // silence: no subtitles (our own mark first: no line is drawn then, whatever the TV answers)
  function silence() {
    subsOff = true;
    subs.textContent = '';
    try { avplay.setSilentSubtitle(true); } catch (e) { /* not now */ }
  }

  function pickMenu() {
    var it = menuItems.list[menuPick];
    // its place among the tracks of its kind (the subtitles' list starts with «Выключены»)
    var ord = menuItems.kind === 'TEXT' ? menuPick - 1 : menuPick;
    if (menuItems.kind === 'AUDIO') picked.a = ord;
    else picked.t = it.off ? -1 : ord;
    want = { a: picked.a !== undefined ? picked.a : want.a, t: picked.t !== undefined ? picked.t : want.t };
    try {
      if (it.off) silence();
      else {
        avplay.setSelectTrack(menuItems.kind, it.index);
        if (menuItems.kind === 'TEXT') { avplay.setSilentSubtitle(false); subsOff = false; }
      }
    } catch (e) { mark('track:' + e.message); }
    menuItems = null;
    drawMenu();
    poke();
  }

  // ---- keys ----

  document.addEventListener('keydown', function (e) {
    var k = e.keyCode;
    if (playing) {
      e.preventDefault();
      if (menuItems) {
        if (k === 38) menuPick = Math.max(0, menuPick - 1);
        else if (k === 40) menuPick = Math.min(menuItems.list.length - 1, menuPick + 1);
        else if (k === 13) return pickMenu();
        else if (k === 10009 || k === 403 || k === 404) menuItems = null;
        drawMenu();
        return poke();
      }
      if (ctlPick >= 0) {
        // the control row: ← → between the buttons, OK presses, ↑ or Back off it
        var list = buttons();
        if (k === 37) ctlPick = Math.max(0, ctlPick - 1);
        else if (k === 39) ctlPick = Math.min(list.length - 1, ctlPick + 1);
        else if (k === 38) ctlPick = -1;
        else if (k === 10009) return hidePanel();
        else if (k === 13) { list[ctlPick].run(); if (!playing) return; }
        else if (k !== 40) ctlPick = -1; // another key does its own (below)
        if (k === 37 || k === 39 || k === 38 || k === 10009 || k === 13 || k === 40) return poke();
      }
      // Back: the panel on the screen hides (with its row and the info); with it hidden, out of the film
      if (k === 10009 && !player.classList.contains('off')) { hidePanel(); return; }
      if (k === 10009 || k === 413) return stop('stop'); // Back, Stop
      if (k === 38 && skipNow) { skipEl.classList.add('on'); return poke(); } // ↑ stands on the skip button
      if (k !== 13) skipEl.classList.remove('on'); // off it: the key does its own
      if (k === 13 && skipNow) return doSkip(); // the skip button showing: OK presses it
      if (k === 13 || k === 10252) return togglePause(); // OK, Play/Pause
      if (k === 415) { if (paused) togglePause(); return; } // Play
      if (k === 19) { if (!paused) togglePause(); return; } // Pause
      if (k === 37) return seek(-10);
      if (k === 39) return seek(10);
      if (k === 40) { ctlPick = 0; return poke(); } // ↓ onto the control row
      if (k === 38) return poke(); // ↑ shows the panel (no seek: a minute jumped by mistake)
      if (k === 412) return seek(-30); // Rewind
      if (k === 417) return seek(30); // Fast forward
      if (k === 403) return openMenu('AUDIO'); // red
      if (k === 404) return openMenu('TEXT'); // green
      return poke();
    }
    if (!start.hidden) {
      // the remote's arrows between the field and the button (no spatial navigation here)
      if (!form.hidden) {
        if (k === 40 && document.activeElement === addr) { e.preventDefault(); submit.focus(); }
        else if (k === 38 && document.activeElement === submit) { e.preventDefault(); addr.focus(); }
      }
      // Back on the address page: out of the app
      if (k === 10009 && !form.hidden && document.activeElement !== addr) exitApp();
    }
  });

  // the app sent to the background (the Home key): the player stops where it was, the client keeps it
  document.addEventListener('visibilitychange', function () {
    if (document.hidden && playing) stop('stop');
  });

  // ---- the start ----

  var saved = localStorage.getItem(KEY) || DEFAULT;
  mark('start:' + (saved ? 'has-address' : 'ask') + ',avplay=' + !!avplay);
  if (!saved) return ask();
  drawBrand();
  going.hidden = false;
  form.hidden = true;
  $('going-text').textContent = 'Открываю ' + saved.replace(/^https?:\/\//, '');
  var stopWait = function (e) { clearTimeout(t); document.removeEventListener('keydown', stopWait); mark('key:' + (e && e.keyCode)); ask(); };
  var t = setTimeout(function () { document.removeEventListener('keydown', stopWait); open(saved); }, 2000);
  document.addEventListener('keydown', stopWait);
})();
