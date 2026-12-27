// the guide's script: /apps
(function () {
  var all = function (s) { return Array.prototype.slice.call(document.querySelectorAll(s)); };
  var brand = window.KG_BRAND || {}, name = brand.name || 'KinoGo';
  all('[data-brand]').forEach(function (e) { e.textContent = name; });
  if (brand.logo) document.getElementById('logo').src = brand.logo;
  document.title = document.body.getAttribute('data-title') + ' — ' + name;

  // inside the client (client/src/screens/guide.tsx): no header of our own, the client's theme; a link to the site
  // is the client's to open, a tab only scrolls (no history entries of the frame's), other sites open apart
  if (window.parent !== window) {
    var root = document.documentElement;
    root.classList.add('inside');
    try { if (window.parent.document.documentElement.classList.contains('theme-light')) root.classList.add('light'); } catch (e) {}
    all('a[href]').forEach(function (a) {
      if (a.origin !== location.origin) a.target = '_blank';
      else if (a.pathname === '/apk' || a.pathname === '/wgt' || a.pathname === '/ipa') a.target = '_top';
    });
    document.addEventListener('click', function (e) {
      var a = e.target.closest('a[href]');
      if (!a || a.target || e.ctrlKey || e.metaKey || e.shiftKey) return;
      e.preventDefault();
      if (a.getAttribute('href').charAt(0) === '#') document.querySelector(a.hash).scrollIntoView();
      else window.parent.postMessage('kg-home', location.origin);
    });
  }

  // another server's own address in place of kinom.net (the apps take a bare name as https, one with a port as http)
  var host = location.protocol === 'https:' || location.port ? location.host : location.origin;
  all('[data-host]').forEach(function (e) { e.textContent = host; });

  // «Скопировать»: the address, or the command above the button
  all('[data-copy]').forEach(function (b) {
    if (!navigator.clipboard) return;
    b.hidden = false;
    b.onclick = function () {
      var from = b.getAttribute('data-copy');
      navigator.clipboard.writeText(from ? document.getElementById(from).textContent.trim() : host).then(function () {
        b.textContent = 'Скопировано';
        setTimeout(function () { b.textContent = 'Скопировать'; }, 2000);
      }, function () {});
    };
  });

  // the ways in this server has
  var show = function (what) { all('[data-if="' + what + '"]').forEach(function (e) { e.hidden = false; }); };
  var ask = function (url, then) { fetch(url).then(function (r) { return r.json(); }).then(then).catch(function () {}); };
  // the plans with a price in roubles: the same cards as on /rent (modules/rent/pages.go)
  var plans = function (list) {
    var box = document.getElementById('plans');
    var add = function (to, tag, text) { var e = document.createElement(tag); if (text) e.textContent = text; return to.appendChild(e); };
    list.forEach(function (p) {
      var card = add(box, 'section');
      card.className = 'plan';
      add(card, 'h4', 'TorrServer на ' + p.period);
      add(card, 'b', p.price);
      var ul = add(card, 'ul');
      ['свой логин и пароль на весь срок', 'до ' + p.streams + ' видео одновременно', 'до ' + p.ips + ' мест одновременно',
        'подключение на ваших устройствах само'].forEach(function (t) { add(ul, 'li', t); });
      var a = add(card, 'a', 'Оплатить ' + p.price);
      a.className = 'btn';
      a.href = '/rent/pay?days=' + p.days;
      if (window.parent !== window) a.target = '_blank';
    });
    box.hidden = false;
  };
  if (document.querySelector('[data-if]')) {
    ask('/api/auth/telegram', function (x) { if (x.on) show('telegram'); });
    ask('/api/rent/offer', function (x) { // TorrServer for rent, while it is sold here
      if (!x.on) return;
      all('[data-rent-price]').forEach(function (e) { e.textContent = x.price; });
      if (x.try) { all('[data-rent-try]').forEach(function (e) { e.textContent = x.try; }); show('rent-try'); }
      if (x.plans) plans(x.plans); else show('rent-stars');
      var s = document.getElementById('support');
      if (x.bot) { s.href = 'https://t.me/' + x.bot + '?start=support'; s.textContent = 'Поддержка: @' + x.bot; s.hidden = false; }
      if (x.word) { var w = document.getElementById('word'); w.textContent = x.word; w.hidden = false; }
      show('rent');
    });
    ask('/api/auth', function (x) { if (x.guest) show('guest'); });
  }

  // the tab of the guide on the screen
  var tabs = all('.tabs a'), guides = all('.guide');
  var mark = function () {
    var at = guides[0];
    guides.forEach(function (g) { if (g.getBoundingClientRect().top < window.innerHeight * 0.4) at = g; });
    tabs.forEach(function (t) {
      if (t.hash === '#' + at.id) t.setAttribute('aria-current', 'true');
      else t.removeAttribute('aria-current');
    });
  };
  window.addEventListener('scroll', mark, { passive: true });
  mark();
})();
