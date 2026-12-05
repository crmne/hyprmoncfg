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
