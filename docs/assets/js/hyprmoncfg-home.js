// Install boxes: tabs switch the command and its note, Copy copies the
// command shown. The Keep or Revert sample counts down and starts over.
(function () {
  document.querySelectorAll('[data-tabs]').forEach(function (box) {
    var tabs = box.querySelectorAll('[data-tab]');
    function select(tab) {
      tabs.forEach(function (t) { t.setAttribute('aria-selected', String(t === tab)); });
      box.querySelectorAll('[data-pane]').forEach(function (p) { p.hidden = p.dataset.pane !== tab.dataset.tab; });
    }
    tabs.forEach(function (tab) { tab.addEventListener('click', function () { select(tab); }); });
    var copy = box.querySelector('.hm-copy');
    if (!copy) return;
    copy.addEventListener('click', function () {
      var code = box.querySelector('code[data-pane]:not([hidden])').textContent;
      if (!navigator.clipboard) return;
      navigator.clipboard.writeText(code).then(function () {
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
