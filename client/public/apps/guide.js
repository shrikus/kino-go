// the guides' script: /apps and /torrserver
(function () {
  var all = function (s) { return Array.prototype.slice.call(document.querySelectorAll(s)); };
  var brand = window.KG_BRAND || {}, name = brand.name || 'KinoGo';
  all('[data-brand]').forEach(function (e) { e.textContent = name; });
  if (brand.logo) document.getElementById('logo').src = brand.logo;
  document.title = document.body.getAttribute('data-title') + ' — ' + name;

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
  if (document.querySelector('[data-if]')) {
    ask('/api/auth/telegram', function (x) { if (x.on) show('telegram'); });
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
