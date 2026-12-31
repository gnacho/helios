// sidebar.js - static helper (no app logic): keeps the expanded sidebar as
// wide as its content and its fold animated (#395, #309), slides the accent
// bar of the active entry from the entry you left, and lets the active entry
// of every menu (sidebar, rail, bottom row) come in from that side (#399).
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
  // Hub frame crossing fallback: en navegadores sin view transitions
  // cross-document (Firefox) el cruce entre el tablero a ancho completo y una
  // instalacion con barra lateral funde <main> en vez de cambiar de golpe.
  // Con soporte nativo lo anima la hoja (@view-transition) y no se engancha.
  if (document.body && document.body.getAttribute("data-hub") === "1" && !("onpagereveal" in window)) {
    document.documentElement.classList.add("no-cross-vt");
    document.addEventListener("click", function (ev) {
      if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) {
        return;
      }
      var a = ev.target && ev.target.closest ? ev.target.closest("a[href]") : null;
      if (!a || a.target === "_blank" || a.hasAttribute("data-on:click__prevent")) {
        return;
      }
      var href = a.getAttribute("href") || "";
      if (!(href === "/hub" || href.indexOf("/hub/") === 0 || href === "/settings" || href.indexOf("/settings/") === 0)) {
        return;
      }
      ev.preventDefault();
      document.documentElement.classList.add("hub-leaving");
      var url = a.href;
      setTimeout(function () { window.location.href = url; }, 150);
    }, true);
  }
  // Direccion del deslizamiento lateral movil (#93, #450): las reglas CSS
  // html[data-nav-dir='forward'|'back'] siguen en la hoja, pero los parches
  // Datastar van sin Referer. Se marca la direccion en el click comparando el
  // indice de la pagina actual y la destino en el orden del menu visible.
  function menuHrefs() {
    var out = [];
    var nodes = document.querySelectorAll("#nav-bottom a[href], #nav-primary nav a[href], #nav-rail nav a[href]");
    for (var i = 0; i < nodes.length; i++) {
      var h = nodes[i].getAttribute("href");
      if (h && h.charAt(0) === "/" && out.indexOf(h) === -1) {
        out.push(h);
      }
    }
    return out;
  }
  function menuIndex(path, list) {
    var clean = path.split("?")[0].split("#")[0];
    for (var i = 0; i < list.length; i++) {
      if (list[i] === clean) {
        return i;
      }
    }
    for (var j = 0; j < list.length; j++) {
      var p = list[j];
      if (p !== "/" && clean.indexOf(p + "/") === 0) {
        return j;
      }
    }
    return -1;
  }
  document.addEventListener("click", function (ev) {
    if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) {
      return;
    }
    var a = ev.target && ev.target.closest ? ev.target.closest("a[href]") : null;
    if (!a || a.target === "_blank") {
      return;
    }
    var href = (a.getAttribute("href") || "").split("?")[0].split("#")[0];
    if (href.charAt(0) !== "/") {
      return;
    }
    // El servidor manda Referrer-Policy: no-referrer, asi que el cruce entre
    // el tablero (ancho completo) y una instalacion, que recarga la pagina,
    // deja la direccion en sessionStorage para que el documento nuevo la lea.
    var here = location.pathname;
    var hereBoard = here === "/hub";
    var hereSite = here.indexOf("/hub/") === 0;
    var thereBoard = href === "/hub";
    var thereSite = href.indexOf("/hub/") === 0;
    if (hereBoard && thereSite) {
      try { sessionStorage.setItem("helios-nav-dir", "forward"); } catch (e) { /* privado */ }
      return;
    }
    if (hereSite && thereBoard) {
      try { sessionStorage.setItem("helios-nav-dir", "back"); } catch (e) { /* privado */ }
      return;
    }
    var list = menuHrefs();
    if (!list.length) {
      return;
    }
    var from = menuIndex(here, list);
    var to = menuIndex(href, list);
    if (to === -1 || to === from) {
      document.documentElement.removeAttribute("data-nav-dir");
    } else if (from === -1 || to > from) {
      document.documentElement.dataset.navDir = "forward";
    } else {
      document.documentElement.dataset.navDir = "back";
    }
  }, true);

  var root = document.documentElement;
  var key = "helios-sb-w:" + (root.lang || "") + ":" +
    (location.pathname.indexOf("/hub") === 0 ? "hub" : "site");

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

  // ── Active entry ────────────────────────────────────────────────────
  // Same reason as the bar: the server cannot tell where you came from, so
  // each menu remembers the index of its active entry and the new one gets
  // nav-in-down / nav-in-up (keyframes in app.css) for one run.
  function menuLinks(box) {
    var nav = box.tagName === "NAV" ? box : box.querySelector("nav");
    return nav ? Array.prototype.slice.call(nav.querySelectorAll("a")) : [];
  }

  function trackEntry(box) {
    var links = menuLinks(box);
    var el = null;
    var cur = -1;
    for (var i = 0; i < links.length; i++) {
      if (links[i].classList.contains("vt-slide")) { el = links[i]; cur = i; break; }
    }
    if (!el || el === box._heliosActive) {
      return;
    }
    var store = "helios-entry:" + box.id + ":" + key;
    var prev = box._heliosIndex;
    if (prev === undefined) {
      try {
        var saved = sessionStorage.getItem(store);
        prev = saved === null ? undefined : parseInt(saved, 10);
      } catch (e) { prev = undefined; }
    }
    box._heliosActive = el;
    box._heliosIndex = cur;
    try { sessionStorage.setItem(store, String(cur)); } catch (e) { /* private mode */ }
    if (prev === undefined || prev === cur || reducedMotion()) {
      return;
    }
    var cls = cur > prev ? "nav-in-down" : "nav-in-up";
    el.classList.add(cls);
    el.addEventListener("animationend", function done() {
      el.classList.remove(cls);
      el.removeEventListener("animationend", done);
    });
  }

  function watchMenu(box) {
    trackEntry(box);
    new MutationObserver(function () {
      // Before the next paint, or the entry flashes at rest first.
      trackEntry(box);
    }).observe(box, { childList: true, subtree: true, attributes: true, attributeFilter: ["class"] });
  }

  function init() {
    ["nav-rail", "nav-bottom"].forEach(function (id) {
      var box = document.getElementById(id);
      if (box) { watchMenu(box); }
    });
    var a = aside();
    if (!a) {
      return;
    }
    trackAccent(a);
    trackEntry(a);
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
      trackEntry(a);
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
