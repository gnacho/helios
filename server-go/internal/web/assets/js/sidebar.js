// sidebar.js - static helper (no app logic): keeps the expanded sidebar as
// wide as its content and its fold animated (#395, #309).
//
// The aside is width: var(--sb-w, max-content). Without this script it is
// already sized to its labels, which change with the language; the fold just
// does not animate, because CSS cannot interpolate to max-content in every
// browser. Here the natural width is measured once the expanded markup is in
// place and written to --sb-w in px, so collapsing (64px) and expanding go
// between two lengths and the width transition runs. The value is remembered
// per language and frame, so a page loaded folded also expands smoothly.
(function () {
  "use strict";
  var root = document.documentElement;
  var key = "helios-sb-w:" + (root.lang || "") + ":" +
    (location.pathname.indexOf("/hub/") === 0 ? "hub" : "site");

  function aside() {
    return document.getElementById("nav-primary");
  }

  function expandedMarkup(a) {
    return !!a.querySelector('nav[data-sb="side"]');
  }

  function setWidth(w) {
    root.style.setProperty("--sb-w", w + "px");
  }

  function measure() {
    var a = aside();
    if (!a || !expandedMarkup(a)) {
      return;
    }
    // Read the natural width without painting it: no frame runs between
    // the two style writes.
    var prevWidth = a.style.width;
    var prevTransition = a.style.transition;
    a.style.transition = "none";
    a.style.width = "max-content";
    var w = Math.ceil(a.getBoundingClientRect().width);
    a.style.width = prevWidth;
    void a.offsetWidth;
    a.style.transition = prevTransition;
    if (w > 64) {
      setWidth(w);
      try { localStorage.setItem(key, String(w)); } catch (e) { /* private mode */ }
    }
  }

  function init() {
    var a = aside();
    if (!a) {
      return;
    }
    if (!expandedMarkup(a)) {
      var saved = 0;
      try { saved = parseInt(localStorage.getItem(key) || "0", 10); } catch (e) { saved = 0; }
      if (saved > 64) {
        setWidth(saved);
      }
    }
    measure();
    // Folding and unfolding patch the inner HTML of the aside: measure again
    // once the expanded markup has landed.
    var queued = false;
    new MutationObserver(function () {
      if (queued) { return; }
      queued = true;
      requestAnimationFrame(function () { queued = false; measure(); });
    }).observe(a, { childList: true, subtree: true });
    // The brand font may land after the first measure and change the width.
    if (document.fonts) {
      if (document.fonts.ready) { document.fonts.ready.then(measure); }
      if (document.fonts.addEventListener) {
        document.fonts.addEventListener("loadingdone", measure);
      }
    }
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
