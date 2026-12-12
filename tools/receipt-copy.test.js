// Node check for web/static/js/receipt-copy.js.
//
//   node tools/receipt-copy.test.js
//
// Executes the real shipped browser script inside a minimal vm sandbox with
// fake DOM/window/navigator objects to verify:
//   1. Malformed percent-encoded hashes (e.g. #%E0%A4%A) never throw URIError.
//   2. hashchange is registered before the initial revealHashTarget() runs.
//   3. Valid fragment hashes inside closed <details> open the disclosure and
//      scroll the target card into view (on init and on hashchange).
//   4. Clicking [data-copy-fragment] copies the canonical fragment URL,
//      updates button state + aria-live status, and resets after 2200ms.

"use strict";

var fs = require("fs");
var path = require("path");
var vm = require("vm");

var SCRIPT_PATH = path.join(__dirname, "..", "web", "static", "js", "receipt-copy.js");
var SCRIPT_SRC = fs.readFileSync(SCRIPT_PATH, "utf8");

var failures = 0;

function check(name, got, want) {
  var ok = JSON.stringify(got) === JSON.stringify(want);
  if (!ok) {
    failures++;
    console.error("FAIL " + name + ": got " + JSON.stringify(got) + ", want " + JSON.stringify(want));
  } else {
    console.log("ok   " + name + " = " + JSON.stringify(got));
  }
}

function makeClassList() {
  var set = new Set();
  return {
    add: function (c) { set.add(c); },
    remove: function (c) { set.delete(c); },
    contains: function (c) { return set.has(c); },
  };
}

function makeButton(fragment, copyMessage) {
  var attrs = { "data-copy-fragment": fragment };
  if (copyMessage !== undefined) {
    attrs["data-copy-message"] = copyMessage;
  }
  var btn = {
    textContent: "Kopier lenke",
    classList: makeClassList(),
    getAttribute: function (k) {
      return Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null;
    },
    setAttribute: function (k, v) {
      attrs[k] = String(v);
    },
    closest: function (sel) {
      if (sel === "[data-copy-fragment]" && attrs["data-copy-fragment"]) {
        return btn;
      }
      return null;
    },
  };
  return btn;
}

function makeCardInDetails(id, initiallyOpen) {
  var details = { open: !!initiallyOpen };
  var card = {
    id: id,
    scrolled: 0,
    details: details,
    closest: function (sel) {
      return sel === "details" ? details : null;
    },
    scrollIntoView: function () {
      card.scrolled++;
    },
  };
  return card;
}

function createEnv(opts) {
  opts = opts || {};
  var events = [];
  var windowListeners = {};
  var docListeners = {};
  var timers = [];
  var nextTimerId = 1;
  var liveRegion = { textContent: "" };
  var elementsById = opts.elementsById || {};
  var currentHash = opts.hash || "";
  var clipboardCalls = [];
  var execCommandCalls = [];
  var appendedNodes = [];

  var location = {
    origin: opts.origin || "https://ektevalgomat.no",
    pathname: opts.pathname || "/sagt-og-stemt",
  };
  Object.defineProperty(location, "hash", {
    get: function () {
      events.push("read:hash");
      return currentHash;
    },
    set: function (v) {
      currentHash = v;
    },
  });

  var win = {
    location: location,
    addEventListener: function (type, fn) {
      events.push("window.addEventListener:" + type);
      if (!windowListeners[type]) windowListeners[type] = [];
      windowListeners[type].push(fn);
    },
    setTimeout: function (fn, ms) {
      var id = nextTimerId++;
      timers.push({ id: id, fn: fn, ms: ms, cleared: false });
      return id;
    },
    clearTimeout: function (id) {
      for (var i = 0; i < timers.length; i++) {
        if (timers[i].id === id) timers[i].cleared = true;
      }
    },
  };

  var doc = {
    readyState: opts.readyState || "complete",
    addEventListener: function (type, fn) {
      events.push("document.addEventListener:" + type);
      if (!docListeners[type]) docListeners[type] = [];
      docListeners[type].push(fn);
    },
    getElementById: function (id) {
      return Object.prototype.hasOwnProperty.call(elementsById, id) ? elementsById[id] : null;
    },
    querySelector: function (sel) {
      if (sel === "[data-copy-status]") return liveRegion;
      return null;
    },
    createElement: function (tag) {
      return {
        tagName: tag,
        value: "",
        className: "",
        setAttribute: function () {},
        select: function () {},
      };
    },
    body: {
      appendChild: function (node) { appendedNodes.push(node); },
      removeChild: function (node) {
        var idx = appendedNodes.indexOf(node);
        if (idx >= 0) appendedNodes.splice(idx, 1);
      },
    },
    execCommand: function (cmd) {
      execCommandCalls.push(cmd);
      return opts.execCommandResult !== undefined ? opts.execCommandResult : true;
    },
  };

  var nav = {};
  if (opts.clipboardMode !== "missing") {
    nav.clipboard = {
      writeText: function (text) {
        clipboardCalls.push(text);
        if (opts.clipboardMode === "reject") {
          return Promise.reject(new Error("denied"));
        }
        return Promise.resolve();
      },
    };
  }

  var sandbox = {
    window: win,
    document: doc,
    navigator: nav,
    WeakMap: WeakMap,
    Promise: Promise,
    Error: Error,
    decodeURIComponent: decodeURIComponent,
  };

  return {
    run: function () {
      vm.runInNewContext(SCRIPT_SRC, sandbox, { filename: "receipt-copy.js" });
    },
    emitWindow: function (type) {
      var fns = windowListeners[type] || [];
      for (var i = 0; i < fns.length; i++) fns[i]();
    },
    emitDocClick: function (target) {
      var fns = docListeners.click || [];
      for (var i = 0; i < fns.length; i++) fns[i]({ target: target });
    },
    flushTimers: function (minMs) {
      var due = timers.filter(function (t) {
        return !t.cleared && (minMs === undefined || t.ms <= minMs);
      });
      for (var i = 0; i < due.length; i++) {
        due[i].cleared = true;
        due[i].fn();
      }
    },
    setHash: function (h) { currentHash = h; },
    events: events,
    liveRegion: liveRegion,
    clipboardCalls: clipboardCalls,
    execCommandCalls: execCommandCalls,
    windowListeners: windowListeners,
    timers: timers,
  };
}

function flushMicrotasks() {
  return new Promise(function (resolve) { setImmediate(resolve); });
}

async function main() {
  // --- 1. Malformed percent-encoded hash on init must not throw and must
  //        still register hashchange listener ---
  var cardAfterMalformed = makeCardInDetails("ss-mdg-1", false);
  var env1 = createEnv({
    hash: "#%E0%A4%A",
    elementsById: { "ss-mdg-1": cardAfterMalformed },
  });
  var threwOnMalformed = null;
  try {
    env1.run();
  } catch (err) {
    threwOnMalformed = err;
  }
  check("malformed hash #%E0%A4%A does not throw on init", threwOnMalformed, null);
  check("hashchange listener still registered after malformed hash", (env1.windowListeners.hashchange || []).length, 1);

  // Verify hashchange was registered BEFORE initial revealHashTarget read location.hash.
  var hashchangeIdx = env1.events.indexOf("window.addEventListener:hashchange");
  var hashReadIdx = env1.events.indexOf("read:hash");
  check("hashchange registered before initial revealHashTarget", hashchangeIdx >= 0 && (hashReadIdx === -1 || hashchangeIdx < hashReadIdx), true);

  // Changing hash later to a valid fragment should still reveal the details.
  env1.setHash("#ss-mdg-1");
  env1.emitWindow("hashchange");
  check("hashchange after malformed init opens closed details", cardAfterMalformed.details.open, true);
  check("hashchange after malformed init scrolls target into view", cardAfterMalformed.scrolled, 1);

  // Malformed hash on hashchange event must also not throw.
  env1.setHash("#%E0%A4%A");
  var threwOnHashchange = null;
  try {
    env1.emitWindow("hashchange");
  } catch (err) {
    threwOnHashchange = err;
  }
  check("malformed hash #%E0%A4%A does not throw on hashchange", threwOnHashchange, null);

  // --- 2. Normal #ss-mdg-1 reveals closed <details> on init ---
  var cardInit = makeCardInDetails("ss-mdg-1", false);
  var env2 = createEnv({
    hash: "#ss-mdg-1",
    elementsById: { "ss-mdg-1": cardInit },
  });
  env2.run();
  check("valid #ss-mdg-1 opens closed details on init", cardInit.details.open, true);
  check("valid #ss-mdg-1 calls scrollIntoView once on init", cardInit.scrolled, 1);

  // Percent-encoded valid UTF-8 fragment decodes properly.
  var cardUtf8 = makeCardInDetails("ss-rødt-1", false);
  var env2b = createEnv({
    hash: "#ss-r%C3%B8dt-1",
    elementsById: { "ss-rødt-1": cardUtf8 },
  });
  env2b.run();
  check("percent-encoded valid UTF-8 hash opens closed details", cardUtf8.details.open, true);

  // --- 3. Clipboard click flow and reset ---
  var env3 = createEnv({
    origin: "https://ektevalgomat.no",
    pathname: "/sagt-og-stemt",
  });
  env3.run();
  var btn = makeButton("ss-mdg-1");
  env3.emitDocClick(btn);
  await flushMicrotasks();

  check("clipboard.writeText called with canonical fragment URL", env3.clipboardCalls, ["https://ektevalgomat.no/sagt-og-stemt#ss-mdg-1"]);
  check("button text switches to Lenke kopiert", btn.textContent, "Lenke kopiert");
  check("button receives is-copied class", btn.classList.contains("is-copied"), true);

  env3.flushTimers(50);
  check("live region announces copy confirmation", env3.liveRegion.textContent, "Lenke til kvitteringen er kopiert.");

  env3.flushTimers(3000);
  check("button text resets to Kopier lenke after 2200ms", btn.textContent, "Kopier lenke");
  check("is-copied class removed after 2200ms", btn.classList.contains("is-copied"), false);

  // --- 4. Fallback copy when navigator.clipboard rejects ---
  var env4 = createEnv({
    origin: "https://ektevalgomat.no",
    pathname: "/utsagn/1",
    clipboardMode: "reject",
    execCommandResult: true,
  });
  env4.run();
  var btn4 = makeButton("party-ap");
  env4.emitDocClick(btn4);
  await flushMicrotasks();
  await flushMicrotasks();

  check("rejected clipboard falls back to execCommand copy", env4.execCommandCalls, ["copy"]);
  check("fallback copy still updates button label", btn4.textContent, "Lenke kopiert");

  // --- 5. Custom data-copy-message and empty fallback ---
  var env5 = createEnv({
    origin: "https://ektevalgomat.no",
    pathname: "/person/B%C3%85H",
  });
  env5.run();
  var btnPerson = makeButton("dossier", "Lenke til representantsiden er kopiert.");
  env5.emitDocClick(btnPerson);
  await flushMicrotasks();
  env5.flushTimers(50);
  check("custom data-copy-message announces representantsiden", env5.liveRegion.textContent, "Lenke til representantsiden er kopiert.");

  var btnEmptyMsg = makeButton("dossier", "");
  env5.emitDocClick(btnEmptyMsg);
  await flushMicrotasks();
  env5.flushTimers(50);
  check("empty data-copy-message falls back to default message", env5.liveRegion.textContent, "Lenke til kvitteringen er kopiert.");

  if (failures > 0) {
    console.error("\n" + failures + " failure(s)");
    process.exit(1);
  }
  console.log("\nall receipt-copy.js checks passed");
}

main().catch(function (err) {
  console.error(err);
  process.exit(1);
});
