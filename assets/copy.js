// Adds a "Copy" button to each <div class="code"> block. Without JavaScript
// the commands stay selectable as plain text. No network calls.
(function () {
  if (!navigator.clipboard) return;
  document.querySelectorAll('.code').forEach(function (box) {
    var pre = box.querySelector('pre');
    if (!pre) return;
    var btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'copy';
    btn.textContent = 'Copy';
    btn.setAttribute('aria-label', 'Copy ' + (box.getAttribute('data-label') || 'command'));
    var status = document.createElement('span');
    status.setAttribute('role', 'status');
    status.className = 'copy-status';
    box.appendChild(status);
    var timer;
    btn.addEventListener('click', function () {
      var text = Array.prototype.map.call(pre.querySelectorAll('code'), function (c) {
        return c.innerText;
      }).join('\n') || pre.innerText;
      navigator.clipboard.writeText(text.trim()).then(function () {
        status.textContent = 'Copied ' + (box.getAttribute('data-label') || 'command');
        btn.textContent = 'Copied';
        clearTimeout(timer);
        timer = setTimeout(function () { btn.textContent = 'Copy'; status.textContent = ''; }, 1500);
      }, function () {
        status.textContent = 'Copy failed. Select the text and copy it manually.';
        btn.textContent = 'Select and copy';
      });
    });
    box.appendChild(btn);
  });
})();
