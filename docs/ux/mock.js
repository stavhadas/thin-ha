// thin-HA mockups: switch between alternative states of one screen.
// Markup: <div class="state-switch"><button data-s="a">A</button>…</div> and <div data-state="a">…</div>
(function () {
  var buttons = document.querySelectorAll('.state-switch button');
  if (!buttons.length) return;
  function show(s) {
    document.querySelectorAll('[data-state]').forEach(function (el) {
      el.classList.toggle('shown', el.getAttribute('data-state') === s);
    });
    buttons.forEach(function (b) { b.classList.toggle('active', b.getAttribute('data-s') === s); });
    if (history.replaceState) history.replaceState(null, '', '#' + s);
  }
  buttons.forEach(function (b) { b.addEventListener('click', function () { show(b.getAttribute('data-s')); }); });
  function isState(s) {
    return Array.prototype.some.call(buttons, function (b) { return b.getAttribute('data-s') === s; });
  }
  // in-page links like <a href="#admin"> move to that state
  window.addEventListener('hashchange', function () {
    var s = location.hash.slice(1);
    if (isState(s)) { show(s); window.scrollTo(0, 0); }
  });
  var initial = location.hash.slice(1);
  show(isState(initial) ? initial : buttons[0].getAttribute('data-s'));
})();
