// Install boxes: Copy copies the installer line. The Keep or Revert sample counts down and starts over.
(function () {
  document.querySelectorAll('.hm-install').forEach(function (box) {
    var copy = box.querySelector('.hm-copy');
    copy.addEventListener('click', function () {
      if (!navigator.clipboard) return;
      navigator.clipboard.writeText(box.querySelector('code').textContent.replace(/\u00a0/g, ' ')).then(function () {
        copy.textContent = 'Copied';
        setTimeout(function () { copy.textContent = 'Copy'; }, 1500);
      });
    });
  });

  var count = document.querySelector('[data-count]');
  var meter = document.querySelector('[data-meter]');
  if (!count || !meter || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  var total = 30, left = 27;
  setInterval(function () {
    left = left <= 1 ? total : left - 1;
    count.textContent = left;
    meter.style.width = (left / total * 100) + '%';
  }, 1000);
})();

// Omarchy panel or TUI. The choice is kept in localStorage; only the shown
// view's video loads, and it plays muted on a loop unless motion is reduced.
(function () {
  var root = document.documentElement;
  var still = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  var buttons = document.querySelectorAll('[data-hm-pick]');

  // Copy copies the line the view shows: line 1 is the panel's, line 2 the TUI's.
  var lines = document.querySelectorAll('.VPHeroInstallCommands > .VPHeroInstallCommand');

  function show(view) {
    root.dataset.hmView = view;
    lines.forEach(function (line, i) {
      var text = line.querySelector('[data-vp-hero-copy-text], [data-hm-copy-off]');
      if (!text) return;
      var on = (i === 0) === (view === 'panel');
      text.toggleAttribute('data-vp-hero-copy-text', on);
      text.toggleAttribute('data-hm-copy-off', !on);
    });
    buttons.forEach(function (b) { b.setAttribute('aria-pressed', String(b.dataset.hmPick === view)); });
    document.querySelectorAll('video[data-hm-src]').forEach(function (video) {
      if (video.closest('[data-hm-only]').dataset.hmOnly !== view) { video.pause(); return; }
      if (!video.getAttribute('src')) {
        video.poster = video.dataset.hmPoster;
        video.src = video.dataset.hmSrc;
      }
      if (still) video.controls = true; else video.play().catch(function () {});
    });
  }

  buttons.forEach(function (b) {
    b.addEventListener('click', function () {
      try { localStorage.setItem('hyprmoncfg-view', b.dataset.hmPick); } catch (e) {}
      show(b.dataset.hmPick);
    });
  });
  show(root.dataset.hmView === 'tui' ? 'tui' : 'panel');

  // Pin the switch under the nav only once the install box has scrolled
  // past where the pinned switch sits, so it never covers the command.
  var slot = document.querySelector('.hm-view-slot');
  var bar = slot && slot.querySelector('.hm-view');
  if (!bar) return;
  var install = document.querySelector('.VPHeroCta .VPHeroInstall') || slot;
  function pin() {
    var nav = parseFloat(getComputedStyle(root).getPropertyValue('--vp-nav-height')) || 64;
    bar.classList.toggle('is-stuck', install.getBoundingClientRect().bottom < nav + 10 + bar.offsetHeight + 8);
  }
  window.addEventListener('scroll', pin, { passive: true });
  window.addEventListener('resize', pin);
  pin();
})();
