// sidebar.js - static helper (no app logic): keeps the expanded sidebar as
// wide as its content and its fold animated (#395, #309), and slides the
// accent bar of the active entry from the entry you left.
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

  // ── Accent bar ──────────────────────────────────────────────────────
  // The menu is repainted by a patch, so the bar of the new entry is a new
  // element. The server used to send the offset from the Referer, but the
  // patch request goes out after pushState and without a usable Referer, so
  // the bar only faded in place. Here the last position is remembered and
  // the new bar is animated from it. transform adds to the translate that
  // centres the bar and ends at none, so it lands where the CSS puts it.
  var accentKey = "helios-accent:" + key;
  var lastAccent = null;
  var lastTop = null;

  function reducedMotion() {
    return root.classList.contains("reduce-motion") ||
      (window.matchMedia && matchMedia("(prefers-reduced-motion: reduce)").matches);
  }

  function accentTop(el, a) {
    return el.getBoundingClientRect().top - a.getBoundingClientRect().top;
  }

  function trackAccent(a) {
    var el = a.querySelector('nav[data-sb="side"] .vt-accent');
    if (!el) {
      lastAccent = null;
      return;
    }
    if (el === lastAccent) {
      return;
    }
    var top = accentTop(el, a);
    var from = lastTop;
    if (from === null) {
      try {
        var saved = sessionStorage.getItem(accentKey);
        if (saved !== null) { from = parseFloat(saved); }
      } catch (e) { from = null; }
    }
    lastAccent = el;
    lastTop = top;
    try { sessionStorage.setItem(accentKey, String(top)); } catch (e) { /* private mode */ }
    if (from === null || Math.abs(from - top) < 1 || reducedMotion() || !el.animate) {
      return;
    }
    el.getAnimations().forEach(function (an) { an.cancel(); });
    el.animate(
      [{ transform: "translateY(" + (from - top) + "px)" }, { transform: "translateY(0)" }],
      { duration: 320, easing: "cubic-bezier(0.25, 1, 0.5, 1)" }
    );
  }

  function init() {
    var a = aside();
    if (!a) {
      return;
    }
    trackAccent(a);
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
      // Before the next paint, or the new bar flashes at its final place.
      trackAccent(a);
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
