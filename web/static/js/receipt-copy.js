/* Progressive enhancement for "Kopier lenke" on receipt cards.
   Records successful copies with a fixed event and no clipboard contents. */
(function () {
  "use strict";

  var COPIED_LABEL = "Lenke kopiert";
  var DEFAULT_LABEL = "Kopier lenke";
  var DEFAULT_COPY_MESSAGE = "Lenke til kvitteringen er kopiert.";
  var RESET_MS = 2200;
  var timers = new WeakMap();

  function copyWithFallback(text) {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
      return navigator.clipboard.writeText(text).catch(function () {
        return legacyCopy(text);
      });
    }
    return legacyCopy(text);
  }

  function legacyCopy(text) {
    return new Promise(function (resolve, reject) {
      var ta = document.createElement("textarea");
      ta.value = text;
      ta.setAttribute("readonly", "");
      ta.className = "visually-hidden";
      document.body.appendChild(ta);
      ta.select();
      var ok = false;
      try {
        ok = document.execCommand("copy");
      } catch (_) {
        ok = false;
      }
      document.body.removeChild(ta);
      if (ok) {
        resolve();
      } else {
        reject(new Error("copy failed"));
      }
    });
  }

  function announce(message) {
    var live = document.querySelector("[data-copy-status]");
    if (!live) {
      return;
    }
    live.textContent = "";
    window.setTimeout(function () {
      live.textContent = message;
    }, 20);
  }

  function showCopied(btn) {
    var orig = btn.getAttribute("data-original-label") || btn.textContent || DEFAULT_LABEL;
    if (!btn.getAttribute("data-original-label")) {
      btn.setAttribute("data-original-label", orig);
    }
    var prev = timers.get(btn);
    if (prev) {
      window.clearTimeout(prev);
    }
    btn.textContent = COPIED_LABEL;
    btn.classList.add("is-copied");
    var customMsg = btn.getAttribute("data-copy-message");
    var message = customMsg && customMsg.trim() ? customMsg.trim() : DEFAULT_COPY_MESSAGE;
    announce(message);
    timers.set(
      btn,
      window.setTimeout(function () {
        btn.textContent = orig;
        btn.classList.remove("is-copied");
        timers.delete(btn);
      }, RESET_MS)
    );
  }

  function revealHashTarget() {
    var hash = window.location.hash;
    if (!hash || hash.length < 2) {
      return;
    }
    var id;
    try {
      id = decodeURIComponent(hash.slice(1));
    } catch (_) {
      return;
    }
    var target = document.getElementById(id);
    if (!target) {
      return;
    }
    var details = target.closest("details");
    if (details && !details.open) {
      details.open = true;
      target.scrollIntoView();
    }
  }

  document.addEventListener("click", function (ev) {
    var btn = ev.target && ev.target.closest ? ev.target.closest("[data-copy-fragment]") : null;
    if (!btn) {
      return;
    }
    var fragment = btn.getAttribute("data-copy-fragment");
    if (!fragment) {
      return;
    }
    var url = window.location.origin + window.location.pathname + "#" + fragment;
    copyWithFallback(url).then(
      function () {
        showCopied(btn);
        if (typeof window.fetch === "function") {
          window.fetch("/api/event", { // network-allowlist: fixed copy event, no copied link
            method: "POST",
            headers: { "X-Funnel-Event": "share_copy" },
            credentials: "omit",
            referrerPolicy: "no-referrer",
            keepalive: true
          }).catch(function () {});
        }
      },
      function () {
        announce("Kunne ikke kopiere lenken automatisk.");
      }
    );
  });

  window.addEventListener("hashchange", revealHashTarget);
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", revealHashTarget);
  } else {
    revealHashTarget();
  }
})();
