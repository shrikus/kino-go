// The bot's mini app (modules/telegram/app.go). No library and no script of telegram.org's: that address does not open
// for everybody, and without it the page would stand empty. What is said to the Telegram around the page:
// https://core.telegram.org/api/web-events
(function () {
  'use strict'
  // icons: Phosphor (MIT License, (c) 2020 Phosphor Icons)
  const ICONS = {
    home: '<path d="M219.31,108.68l-80-80a16,16,0,0,0-22.62,0l-80,80A15.87,15.87,0,0,0,32,120v96a8,8,0,0,0,8,8h64a8,8,0,0,0,8-8V160h32v56a8,8,0,0,0,8,8h64a8,8,0,0,0,8-8V120A15.87,15.87,0,0,0,219.31,108.68ZM208,208H160V152a8,8,0,0,0-8-8H104a8,8,0,0,0-8,8v56H48V120l80-80,80,80Z"/>',
    homeOn: '<path d="M224,120v96a8,8,0,0,1-8,8H160a8,8,0,0,1-8-8V164a4,4,0,0,0-4-4H108a4,4,0,0,0-4,4v52a8,8,0,0,1-8,8H40a8,8,0,0,1-8-8V120a16,16,0,0,1,4.69-11.31l80-80a16,16,0,0,1,22.62,0l80,80A16,16,0,0,1,224,120Z"/>',
    rent: '<path d="M208,136H48a16,16,0,0,0-16,16v48a16,16,0,0,0,16,16H208a16,16,0,0,0,16-16V152A16,16,0,0,0,208,136Zm0,64H48V152H208v48Zm0-160H48A16,16,0,0,0,32,56v48a16,16,0,0,0,16,16H208a16,16,0,0,0,16-16V56A16,16,0,0,0,208,40Zm0,64H48V56H208v48ZM192,80a12,12,0,1,1-12-12A12,12,0,0,1,192,80Zm0,96a12,12,0,1,1-12-12A12,12,0,0,1,192,176Z"/>',
    rentOn: '<path d="M208,40H48A16,16,0,0,0,32,56v48a16,16,0,0,0,16,16H208a16,16,0,0,0,16-16V56A16,16,0,0,0,208,40ZM180,92a12,12,0,1,1,12-12A12,12,0,0,1,180,92Z"/><path d="M208,136H48a16,16,0,0,0-16,16v48a16,16,0,0,0,16,16H208a16,16,0,0,0,16-16V152A16,16,0,0,0,208,136Zm-28,52a12,12,0,1,1,12-12A12,12,0,0,1,180,188Z"/>',
    help: '<path d="M140,128a12,12,0,1,1-12-12A12,12,0,0,1,140,128ZM84,116a12,12,0,1,0,12,12A12,12,0,0,0,84,116Zm88,0a12,12,0,1,0,12,12A12,12,0,0,0,172,116Zm60,12A104,104,0,0,1,79.12,219.82L45.07,231.17a16,16,0,0,1-20.24-20.24l11.35-34.05A104,104,0,1,1,232,128Zm-16,0A88,88,0,1,0,51.81,172.06a8,8,0,0,1,.66,6.54L40,216,77.4,203.53a7.85,7.85,0,0,1,2.53-.42,8,8,0,0,1,4,1.08A88,88,0,0,0,216,128Z"/>',
    helpOn: '<path d="M128,24A104,104,0,0,0,36.18,176.88L24.83,210.93a16,16,0,0,0,20.24,20.24l34.05-11.35A104,104,0,1,0,128,24ZM84,140a12,12,0,1,1,12-12A12,12,0,0,1,84,140Zm44,0a12,12,0,1,1,12-12A12,12,0,0,1,128,140Zm44,0a12,12,0,1,1,12-12A12,12,0,0,1,172,140Z"/>',
    stats: '<path d="M224,200h-8V40a8,8,0,0,0-8-8H152a8,8,0,0,0-8,8V80H96a8,8,0,0,0-8,8v40H48a8,8,0,0,0-8,8v64H32a8,8,0,0,0,0,16H224a8,8,0,0,0,0-16ZM160,48h40V200H160ZM104,96h40V200H104ZM56,144H88v56H56Z"/>',
    statsOn: '<path d="M232,208a8,8,0,0,1-8,8H32a8,8,0,0,1,0-16h8V136a8,8,0,0,1,8-8H72a8,8,0,0,1,8,8v64H96V88a8,8,0,0,1,8-8h32a8,8,0,0,1,8,8V200h16V40a8,8,0,0,1,8-8h40a8,8,0,0,1,8,8V200h8A8,8,0,0,1,232,208Z"/>',
    play: '<path d="M128,32a96,96,0,1,0,96,96A96,96,0,0,0,128,32ZM108,168V88l64,40Z" opacity=".2"/><path d="M128,24A104,104,0,1,0,232,128,104.11,104.11,0,0,0,128,24Zm0,192a88,88,0,1,1,88-88A88.1,88.1,0,0,1,128,216Zm48.24-94.78-64-40A8,8,0,0,0,100,88v80a8,8,0,0,0,12.24,6.78l64-40a8,8,0,0,0,0-13.56ZM116,153.57V102.43L156.91,128Z"/>',
    tv: '<path d="M224,80V200a8,8,0,0,1-8,8H40a8,8,0,0,1-8-8V80a8,8,0,0,1,8-8H216A8,8,0,0,1,224,80Z" opacity=".2"/><path d="M216,64H147.31l34.35-34.34a8,8,0,1,0-11.32-11.32L128,60.69,85.66,18.34A8,8,0,0,0,74.34,29.66L108.69,64H40A16,16,0,0,0,24,80V200a16,16,0,0,0,16,16H216a16,16,0,0,0,16-16V80A16,16,0,0,0,216,64Zm0,136H40V80H216V200Z"/>',
    server: '<path d="M216,152v48a8,8,0,0,1-8,8H48a8,8,0,0,1-8-8V152a8,8,0,0,1,8-8H208A8,8,0,0,1,216,152ZM208,48H48a8,8,0,0,0-8,8v48a8,8,0,0,0,8,8H208a8,8,0,0,0,8-8V56A8,8,0,0,0,208,48Z" opacity=".2"/><path d="M208,136H48a16,16,0,0,0-16,16v48a16,16,0,0,0,16,16H208a16,16,0,0,0,16-16V152A16,16,0,0,0,208,136Zm0,64H48V152H208v48Zm0-160H48A16,16,0,0,0,32,56v48a16,16,0,0,0,16,16H208a16,16,0,0,0,16-16V56A16,16,0,0,0,208,40Zm0,64H48V56H208v48ZM192,80a12,12,0,1,1-12-12A12,12,0,0,1,192,80Zm0,96a12,12,0,1,1-12-12A12,12,0,0,1,192,176Z"/>',
    gear: '<path d="M207.86,123.18l16.78-21a99.14,99.14,0,0,0-10.07-24.29l-26.7-3a81,81,0,0,0-6.81-6.81l-3-26.71a99.43,99.43,0,0,0-24.3-10l-21,16.77a81.59,81.59,0,0,0-9.64,0l-21-16.78A99.14,99.14,0,0,0,77.91,41.43l-3,26.7a81,81,0,0,0-6.81,6.81l-26.71,3a99.43,99.43,0,0,0-10,24.3l16.77,21a81.59,81.59,0,0,0,0,9.64l-16.78,21a99.14,99.14,0,0,0,10.07,24.29l26.7,3a81,81,0,0,0,6.81,6.81l3,26.71a99.43,99.43,0,0,0,24.3,10l21-16.77a81.59,81.59,0,0,0,9.64,0l21,16.78a99.14,99.14,0,0,0,24.29-10.07l3-26.7a81,81,0,0,0,6.81-6.81l26.71-3a99.43,99.43,0,0,0,10-24.3l-16.77-21A81.59,81.59,0,0,0,207.86,123.18ZM128,168a40,40,0,1,1,40-40A40,40,0,0,1,128,168Z" opacity=".2"/><path d="M128,80a48,48,0,1,0,48,48A48.05,48.05,0,0,0,128,80Zm0,80a32,32,0,1,1,32-32A32,32,0,0,1,128,160Zm88-29.84q.06-2.16,0-4.32l14.92-18.64a8,8,0,0,0,1.48-7.06,107.6,107.6,0,0,0-10.88-26.25,8,8,0,0,0-6-3.93l-23.72-2.64q-1.48-1.56-3-3L186,40.54a8,8,0,0,0-3.94-6,107.29,107.29,0,0,0-26.25-10.86,8,8,0,0,0-7.06,1.48L130.16,40Q128,40,125.84,40L107.2,25.11a8,8,0,0,0-7.06-1.48A107.6,107.6,0,0,0,73.89,34.51a8,8,0,0,0-3.93,6L67.32,64.27q-1.56,1.49-3,3L40.54,70a8,8,0,0,0-6,3.94,107.71,107.71,0,0,0-10.87,26.25,8,8,0,0,0,1.49,7.06L40,125.84Q40,128,40,130.16L25.11,148.8a8,8,0,0,0-1.48,7.06,107.6,107.6,0,0,0,10.88,26.25,8,8,0,0,0,6,3.93l23.72,2.64q1.49,1.56,3,3L70,215.46a8,8,0,0,0,3.94,6,107.71,107.71,0,0,0,26.25,10.87,8,8,0,0,0,7.06-1.49L125.84,216q2.16.06,4.32,0l18.64,14.92a8,8,0,0,0,7.06,1.48,107.21,107.21,0,0,0,26.25-10.88,8,8,0,0,0,3.93-6l2.64-23.72q1.56-1.48,3-3L215.46,186a8,8,0,0,0,6-3.94,107.71,107.71,0,0,0,10.87-26.25,8,8,0,0,0-1.49-7.06Zm-16.1-6.5a73.93,73.93,0,0,1,0,8.68,8,8,0,0,0,1.74,5.48l14.19,17.73a91.57,91.57,0,0,1-6.23,15L187,173.11a8,8,0,0,0-5.1,2.64,74.11,74.11,0,0,1-6.14,6.14,8,8,0,0,0-2.64,5.1l-2.51,22.58a91.32,91.32,0,0,1-15,6.23l-17.74-14.19a8,8,0,0,0-5-1.75h-.48a73.93,73.93,0,0,1-8.68,0,8.06,8.06,0,0,0-5.48,1.74L100.45,215.8a91.57,91.57,0,0,1-15-6.23L82.89,187a8,8,0,0,0-2.64-5.1,74.11,74.11,0,0,1-6.14-6.14,8,8,0,0,0-5.1-2.64L46.43,170.6a91.32,91.32,0,0,1-6.23-15l14.19-17.74a8,8,0,0,0,1.74-5.48,73.93,73.93,0,0,1,0-8.68,8,8,0,0,0-1.74-5.48L40.2,100.45a91.57,91.57,0,0,1,6.23-15L69,82.89a8,8,0,0,0,5.1-2.64,74.11,74.11,0,0,1,6.14-6.14A8,8,0,0,0,82.89,69L85.4,46.43a91.32,91.32,0,0,1,15-6.23l17.74,14.19a8,8,0,0,0,5.48,1.74,73.93,73.93,0,0,1,8.68,0,8.06,8.06,0,0,0,5.48-1.74L155.55,40.2a91.57,91.57,0,0,1,15,6.23L173.11,69a8,8,0,0,0,2.64,5.1,74.11,74.11,0,0,1,6.14,6.14,8,8,0,0,0,5.1,2.64l22.58,2.51a91.32,91.32,0,0,1,6.23,15l-14.19,17.74A8,8,0,0,0,199.87,123.66Z"/>',
    doc: '<path d="M208,88H152V32Z" opacity=".2"/><path d="M213.66,82.34l-56-56A8,8,0,0,0,152,24H56A16,16,0,0,0,40,40V216a16,16,0,0,0,16,16H200a16,16,0,0,0,16-16V88A8,8,0,0,0,213.66,82.34ZM160,51.31,188.69,80H160ZM200,216H56V40h88V88a8,8,0,0,0,8,8h48V216Zm-32-80a8,8,0,0,1-8,8H96a8,8,0,0,1,0-16h64A8,8,0,0,1,168,136Zm0,32a8,8,0,0,1-8,8H96a8,8,0,0,1,0-16h64A8,8,0,0,1,168,168Z"/>',
    lock: '<path d="M208,88H48a8,8,0,0,0-8,8V208a8,8,0,0,0,8,8H208a8,8,0,0,0,8-8V96A8,8,0,0,0,208,88Zm-80,72a20,20,0,1,1,20-20A20,20,0,0,1,128,160Z" opacity=".2"/><path d="M208,80H176V56a48,48,0,0,0-96,0V80H48A16,16,0,0,0,32,96V208a16,16,0,0,0,16,16H208a16,16,0,0,0,16-16V96A16,16,0,0,0,208,80ZM96,56a32,32,0,0,1,64,0V80H96ZM208,208H48V96H208V208Zm-80-96a28,28,0,0,0-8,54.83V184a8,8,0,0,0,16,0V166.83A28,28,0,0,0,128,112Zm0,40a12,12,0,1,1,12-12A12,12,0,0,1,128,152Z"/>',
    user: '<path d="M224,128a95.76,95.76,0,0,1-31.8,71.37A72,72,0,0,0,128,160a40,40,0,1,0-40-40,40,40,0,0,0,40,40,72,72,0,0,0-64.2,39.37h0A96,96,0,1,1,224,128Z" opacity=".2"/><path d="M128,24A104,104,0,1,0,232,128,104.11,104.11,0,0,0,128,24ZM74.08,197.5a64,64,0,0,1,107.84,0,87.83,87.83,0,0,1-107.84,0ZM96,120a32,32,0,1,1,32,32A32,32,0,0,1,96,120Zm97.76,66.41a79.66,79.66,0,0,0-36.06-28.75,48,48,0,1,0-59.4,0,79.66,79.66,0,0,0-36.06,28.75,88,88,0,1,1,131.52,0Z"/>',
    right: '<path d="M181.66,133.66l-80,80a8,8,0,0,1-11.32-11.32L164.69,128,90.34,53.66a8,8,0,0,1,11.32-11.32l80,80A8,8,0,0,1,181.66,133.66Z"/>',
    check: '<path d="M232.49,80.49l-128,128a12,12,0,0,1-17,0l-56-56a12,12,0,1,1,17-17L96,183,215.51,63.51a12,12,0,0,1,17,17Z"/>',
    again: '<path d="M244,56v48a12,12,0,0,1-12,12H184a12,12,0,1,1,0-24H201.1l-19-17.38c-.13-.12-.26-.24-.38-.37A76,76,0,1,0,127,204h1a75.53,75.53,0,0,0,52.15-20.72,12,12,0,0,1,16.49,17.45A99.45,99.45,0,0,1,128,228h-1.37A100,100,0,1,1,198.51,57.06L220,76.72V56a12,12,0,0,1,24,0Z"/>',
    star: '<path d="M234.29,114.85l-45,38.83L203,211.75a16.4,16.4,0,0,1-24.5,17.82L128,198.49,77.47,229.57A16.4,16.4,0,0,1,53,211.75l13.76-58.07-45-38.83A16.46,16.46,0,0,1,31.08,86l59-4.76,22.76-55.08a16.36,16.36,0,0,1,30.27,0l22.75,55.08,59,4.76a16.46,16.46,0,0,1,9.37,28.86Z"/>',
    card: '<path d="M224,48H32A16,16,0,0,0,16,64V192a16,16,0,0,0,16,16H224a16,16,0,0,0,16-16V64A16,16,0,0,0,224,48ZM136,176H120a8,8,0,0,1,0-16h16a8,8,0,0,1,0,16Zm64,0H168a8,8,0,0,1,0-16h32a8,8,0,0,1,0,16ZM32,88V64H224V88Z"/>',
    key: '<path d="M141.66,133.66l-40,40A8,8,0,0,1,88,168V136H24a8,8,0,0,1,0-16H88V88a8,8,0,0,1,13.66-5.66l40,40A8,8,0,0,1,141.66,133.66ZM200,32H136a8,8,0,0,0,0,16h56V208H136a8,8,0,0,0,0,16h64a8,8,0,0,0,8-8V40A8,8,0,0,0,200,32Z"/>',
    gift: '<path d="M216,72H180.92c.39-.33.79-.65,1.17-1A29.53,29.53,0,0,0,192,49.57,32.62,32.62,0,0,0,158.44,16,29.53,29.53,0,0,0,137,25.91a54.94,54.94,0,0,0-9,14.48,54.94,54.94,0,0,0-9-14.48A29.53,29.53,0,0,0,97.56,16,32.62,32.62,0,0,0,64,49.57,29.53,29.53,0,0,0,73.91,71c.38.33.78.65,1.17,1H40A16,16,0,0,0,24,88v32a16,16,0,0,0,16,16v64a16,16,0,0,0,16,16h60a4,4,0,0,0,4-4V120H40V88h80v32h16V88h80v32H136v92a4,4,0,0,0,4,4h60a16,16,0,0,0,16-16V136a16,16,0,0,0,16-16V88A16,16,0,0,0,216,72ZM84.51,59a13.69,13.69,0,0,1-4.5-10A16.62,16.62,0,0,1,96.59,32h.49a13.69,13.69,0,0,1,10,4.5c8.39,9.48,11.35,25.2,12.39,34.92C109.71,70.39,94,67.43,84.51,59Zm87,0c-9.49,8.4-25.24,11.36-35,12.4C137.7,60.89,141,45.5,149,36.51a13.69,13.69,0,0,1,10-4.5h.49A16.62,16.62,0,0,1,176,49.08,13.69,13.69,0,0,1,171.49,59Z"/>',
  }
  const root = document.getElementById('app')
  const SITE_NAME = root.dataset.name, LOGO = root.dataset.logo
  const icon = (id, size) => `<svg viewBox="0 0 256 256" width="${size}" height="${size}" aria-hidden="true">${ICONS[id]}</svg>`
  const esc = (s) => String(s == null ? '' : s).replace(/[&<>"']/g, (c) => '&#' + c.charCodeAt(0) + ';')

  // --- Telegram around the page
  const KEPT = 'tg-init-data'
  function tell(type, data) {
    try {
      const d = data || {}
      if (window.TelegramWebviewProxy) window.TelegramWebviewProxy.postEvent(type, JSON.stringify(d))
      else if (window.external && typeof window.external.notify === 'function') window.external.notify(JSON.stringify({ eventType: type, eventData: d }))
      else if (window.parent !== window) window.parent.postMessage(JSON.stringify({ eventType: type, eventData: d }), 'https://web.telegram.org')
    } catch (e) { /* an app too old for this event */ }
  }
  // Telegram's signed words of who opened the page: it puts them after the #
  const init = (() => {
    const given = new URLSearchParams(location.hash.slice(1)).get('tgWebAppData')
    try {
      if (given) sessionStorage.setItem(KEPT, given)
      return given || sessionStorage.getItem(KEPT) || ''
    } catch (e) { return given || '' }
  })()
  function heard(type) { if (type === 'invoice_closed') later() }
  const ears = { receiveEvent: (type) => heard(type) }
  if (!window.Telegram) window.Telegram = { WebView: ears }
  if (!window.TelegramGameProxy) window.TelegramGameProxy = ears
  window.addEventListener('message', (e) => {
    if (e.source !== window.parent || e.origin !== 'https://web.telegram.org') return
    try { heard(JSON.parse(e.data).eventType) } catch (x) { /* not Telegram's */ }
  })
  tell('iframe_ready')
  tell('web_app_ready')
  tell('web_app_expand')
  tell('web_app_setup_swipe_behavior', { allow_vertical_swipe: false }) // else a scroll down shuts the window
  for (const what of ['header', 'background', 'bottom_bar']) tell(`web_app_set_${what}_color`, { color: '#0b0c10' })
  const tap = () => tell('web_app_trigger_haptic_feedback', { type: 'selection_change' })

  // open: in the browser, not inside Telegram; a t.me address in Telegram itself
  function open(url) {
    const at = new URL(url, location.origin)
    if (!init) window.open(at.href, '_blank', 'noopener')
    else if (at.hostname === 't.me') {
      const slug = /^\/(?:\$|invoice\/)([\w-]+)$/.exec(at.pathname)
      if (slug) return tell('web_app_open_invoice', { slug: slug[1] })
      tell('web_app_open_tg_link', { path_full: at.pathname + at.search })
      tell('web_app_close') // the chat is under this window
    } else tell('web_app_open_link', { url: at.href })
  }

  // --- the server
  async function ask(action, more) {
    const r = await fetch('/api/tg/' + action, { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-KinoGo': '1' }, body: JSON.stringify(Object.assign({ init }, more)) })
    const said = await r.json().catch(() => null)
    if (!r.ok || !said) throw new Error(said && said.error || 'Не удалось загрузить. Попробуйте ещё раз.')
    return said
  }

  let state = null, tab = 'home', failed = '', note = '', busy = false
  const date = (at, clock) => new Date(at * 1000).toLocaleString('ru-RU', Object.assign({ day: 'numeric', month: 'long' }, clock ? { hour: '2-digit', minute: '2-digit' } : {}))
  const count = (n) => Number(n).toLocaleString('ru-RU')
  const plural = (n, one, few, many) => n % 100 > 10 && n % 100 < 15 ? many : n % 10 === 1 ? one : n % 10 > 1 && n % 10 < 5 ? few : many

  // --- pieces of the screens; data-do names what a press does (acts)
  const main = (act, text, sign, more) => `<button type="button" class="tg-main${more ? ' ' + more : ''}" data-do="${esc(act)}"${busy ? ' disabled' : ''}>${sign ? icon(sign, 20) : ''}${text}</button>`
  const row = (act, sign, title, small) => `<button type="button" class="tg-row" data-do="${esc(act)}"><i>${icon(sign, 22)}</i><span><strong>${esc(title)}</strong>${small ? `<small>${esc(small)}</small>` : ''}</span>${icon('right', 18)}</button>`
  const words = () => (failed ? `<p class="tg-error" role="alert">${esc(failed)}</p>` : '') + (note ? `<p class="tg-good" role="status">${esc(note)}</p>` : '')

  function term(r) { // the rental, as a card
    const sec = (r.until || 0) - Date.now() / 1000
    if (!r.active) {
      const ended = r.until ? `Закончилась ${date(r.until)}` : 'Смотрите торренты без своего сервера: ставить и настраивать ничего не нужно.'
      return `<section class="tg-card"><h2>${r.until ? 'Аренда закончилась' : 'Аренда TorrServer'}</h2><p>${esc(ended)}</p>
        ${r.try && state.user ? main('try', esc(r.try) + ' бесплатно', 'gift') : ''}
        ${r.plans.length ? main('go:rent', 'Посмотреть цены', '', r.try && state.user ? 'tg-quiet' : '') : ''}</section>`
    }
    const days = Math.floor(sec / 86400), hours = Math.max(1, Math.floor(sec / 3600))
    const n = days > 0 ? days : hours, unit = days > 0 ? plural(days, 'день', 'дня', 'дней') : 'ч'
    const share = Math.min(1, Math.max(0.03, sec / ((r.trial ? 1 : 30) * 86400)))
    return `<section class="tg-card tg-sub"><div class="tg-ring"><svg viewBox="0 0 120 120" aria-hidden="true">
      <defs><linearGradient id="tg-fire" x1="0" y1="1" x2="1" y2="0"><stop stop-color="#ff4d1a"/><stop offset=".5" stop-color="#ff8a1a"/><stop offset="1" stop-color="#ffd22e"/></linearGradient></defs>
      <circle cx="60" cy="60" r="52"/><circle cx="60" cy="60" r="52" pathLength="100" stroke-dasharray="${share * 100} 100"/></svg><div><b>${n}</b><small>${unit}</small></div></div>
      <div class="tg-sub-words"><small>${r.trial ? 'Бесплатный тест' : 'Аренда'}</small><h2 class="tg-fire">TorrServer</h2><p>До ${date(r.until, true)}</p></div>
      ${r.plans.length ? main('go:rent', r.trial ? 'Купить' : 'Продлить') : ''}</section>`
  }

  const screens = {
    home() {
      const s = state
      const hero = s.user ? `<p>Здравствуйте,</p><h1>${esc(s.user)}</h1>` : '<h1>Кино<br>на всех экранах</h1><p>Фильмы и сериалы на телевизоре, в телефоне и в браузере</p>'
      const login = s.user ? '' : s.pending
        ? '<section class="tg-card"><h2>Заявка отправлена</h2><p>Как только администратор её одобрит, бот напишет вам в чат.</p></section>'
        : `<section class="tg-card"><h2>Войдите на сайт</h2><p>Откройте сайт и нажмите «Войти через Telegram». Пароль не нужен.</p>${main('site', 'Войти', 'key')}</section>`
      const asks = s.admin && s.admin.requests.length
      return `<header class="tg-hero${s.user ? '' : ' tg-hero-guest'}"><div class="tg-logo"><img src="${esc(LOGO)}" alt=""><span>${esc(SITE_NAME)}</span></div>${hero}</header>${words()}
        ${asks ? row('go:stats', 'user', `Ждут входа: ${asks}`, 'Пустить или отклонить') : ''}${login}${s.rent ? term(s.rent) : ''}
        <div class="tg-list">${row('site', 'play', 'Открыть сайт', 'Смотреть в браузере')}${row('open:/apps', 'tv', 'Приложения для телевизора', 'Samsung, Android TV, Apple TV')}</div>`
    },
    rent() {
      const r = state.rent
      const best = r.plans.length > 1 ? r.plans[r.plans.length - 1].days : 0
      const plans = r.plans.map((p) => {
        const price = p.price || (p.stars ? p.stars + ' ⭐' : '')
        let buy = ''
        if (!r.why) {
          buy = state.user
            ? (p.pay ? main('open:' + p.pay, 'Оплатить на сайте', 'card') : '') + (p.stars ? main('buy:' + p.days, `Звёздами: ${p.stars} ⭐`, p.pay ? '' : 'star', p.pay ? 'tg-quiet' : '') : '')
            : main('site', 'Войти и купить', 'key')
        }
        return `<section class="tg-card tg-plan${p.days === best ? ' tg-best' : ''}"><h2>${esc(p.period)}</h2><div class="tg-price">${esc(price)}</div>${buy ? `<div class="tg-buys">${buy}</div>` : ''}</section>`
      }).join('')
      const has = ['Свой логин и пароль на весь срок', `До ${r.streams} видео одновременно`, `До ${r.ips} мест одновременно`, 'Подключается на ваших устройствах само']
      return `<h1>Аренда</h1>${words()}${r.active || r.until || (r.try && state.user) ? term(Object.assign({}, r, { plans: [] })) : ''}
        ${r.why ? `<p class="tg-gift">${esc(r.why)}</p>` : ''}${plans}
        <section class="tg-card"><h2>Что входит</h2><ul class="tg-has">${has.map((t) => `<li>${icon('check', 17)}${t}</li>`).join('')}</ul></section>
        <div class="tg-list">${state.docs ? row('open:/rent', 'server', 'Подробнее об аренде') : ''}${(state.docs || []).map((d) => row('open:/rent/' + d.id, d.id === 'privacy' ? 'lock' : 'doc', d.title)).join('')}</div>
        <p class="tg-note">Подписка сама не продлевается, деньги без вас не спишутся.</p>`
    },
    help() {
      return `<h1>Помощь</h1><section class="tg-card"><h2>Напишите нам</h2><p>Вопрос можно задать прямо боту, со снимком экрана. Ответ придёт в тот же чат.</p>${main('help', 'Написать в чат', 'helpOn')}</section>
        <div class="tg-list">${row('open:/apps', 'tv', 'Как поставить приложение', 'Телевизор, приставка, телефон')}${row('site', 'play', 'Открыть сайт')}</div>
        <p class="tg-note">Если вопрос об оплате, укажите дату и сумму. Пароли и коды входа не присылайте.</p>`
    },
    stats() {
      const a = state.admin, r = a.rent
      const tile = (name, value, small) => `<section><small>${name}</small><b>${value}</b><small>${small}</small></section>`
      const money = r && (r.roubles ? count(r.roubles) + ' ₽' : count(r.stars) + ' ⭐')
      const asks = a.requests.map((q) => `<section class="tg-card tg-ask"><div><strong>${esc(q.name || q.username || 'id ' + q.id)}</strong><small>${q.username ? '@' + esc(q.username) + ', ' : ''}${date(q.at, true)}</small></div>
        <div class="tg-two">${main('yes:' + q.id, 'Пустить')}${main('no:' + q.id, 'Отклонить', '', 'tg-quiet')}</div></section>`).join('')
      return `<div class="tg-title"><h1>Сводка</h1><button type="button" aria-label="Обновить" data-do="again">${icon('again', 20)}</button></div>${words()}
        ${asks ? `<h2 class="tg-h">Ждут входа</h2>${asks}` : ''}
        <div class="tg-tiles">${tile('Пользователи', count(a.users), 'за неделю +' + count(a.week))}${tile('С Telegram', count(a.linked), 'из ' + count(a.users))}
        ${r ? tile('Аренда', count(r.rented), 'из них на тесте ' + count(r.trials)) + tile('Оплаты, 30 дней', money, r.roubles && r.stars ? 'и ' + count(r.stars) + ' ⭐' : `серверы: ${r.alive} из ${r.servers}`) : ''}</div>
        ${r && r.last.length ? `<h2 class="tg-h">Последние оплаты</h2><section class="tg-card tg-sums">${r.last.map((p) => `<div><span>${esc(p.user)}<small>${esc(p.for)}, ${date(p.at)}</small></span><b>${esc(p.sum)}</b></div>`).join('')}</section>` : ''}
        <div class="tg-list">${row('site', 'gear', 'Открыть настройки на сайте')}</div>`
    },
  }

  function draw(fresh) {
    if (!state) {
      root.innerHTML = `<div class="tg-empty"><div class="tg-logo"><img src="${esc(LOGO)}" alt=""><span>${esc(SITE_NAME)}</span></div>${failed ? `<p role="alert">${esc(failed)}</p>${init ? main('again', 'Повторить') : main('open:/', 'На сайт')}` : '<div class="tg-wait"></div>'}</div>`
      return
    }
    const tabs = [['home', 'Главная']]
    if (state.rent) tabs.push(['rent', 'Аренда'])
    if (state.docs || state.rent) tabs.push(['help', 'Помощь'])
    if (state.admin) tabs.push(['stats', 'Сводка'])
    if (!tabs.some((t) => t[0] === tab)) tab = 'home'
    root.innerHTML = `<div class="tg-screen"${fresh ? '' : ' style="animation:none"'}>${screens[tab]()}</div>` +
      (tabs.length > 1 ? `<nav class="tg-tabs">${tabs.map(([id, name]) => `<button type="button" data-do="go:${id}"${id === tab ? ' aria-current="page"' : ''}>${icon(id === tab ? id + 'On' : id, 24)}${name}</button>`).join('')}</nav>` : '')
  }

  async function load() {
    if (!init) { failed = 'Эта страница открывается из бота в Telegram.'; return draw() }
    try { state = await ask('me'); failed = '' } catch (e) { failed = e.message }
    draw()
  }
  // later: after a payment — the days are there in a few seconds
  function later() { load(); setTimeout(load, 3000); setTimeout(load, 10000) }

  async function run(work, done) {
    if (busy) return
    busy = true; failed = note = ''; draw()
    try { await work(); note = done || '' } catch (e) { failed = e.message }
    busy = false; draw()
  }
  const acts = {
    go: (to) => { tab = to; failed = note = ''; draw(true); window.scrollTo(0, 0) },
    open: (url) => open(url),
    site: () => open(state && state.site || '/'),
    help: () => open('https://t.me/' + state.bot + '?start=support'),
    again: () => load(),
    try: () => run(async () => { state = await ask('try') }, 'Готово: сервер подключится на ваших устройствах сам.'),
    buy: (days) => run(async () => { open((await ask('order', { days: Number(days) })).url) }),
    yes: (id) => run(async () => { state = await ask('let', { id: Number(id), yes: true }) }, 'Пущен'),
    no: (id) => run(async () => { state = await ask('let', { id: Number(id), yes: false }) }, 'Заявка отклонена'),
  }
  root.addEventListener('click', (e) => {
    const b = e.target.closest('[data-do]')
    if (!b) return
    const [, name, arg] = /^(\w+):?(.*)$/.exec(b.dataset.do)
    tap()
    acts[name](arg)
  })
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible' && !busy) load() }) // from the payment, say
  draw()
  load()
})()
