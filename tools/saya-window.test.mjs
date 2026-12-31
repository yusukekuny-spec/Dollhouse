// Tests for Saya's main window script, with a small fake page instead of a
// browser. Run with node --test tools/saya-window.test.mjs. No network needed.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const ui = new URL("../internal/saya/ui/", import.meta.url);
const scripts = ["saya.js", "piya.js", "developer.js", "manager.js", "workshop.js"];

// A fake element: enough of the DOM for the window's drawing code.
function element(id) {
  const listeners = {};
  return {
    id, dataset: {}, innerHTML: "", textContent: "", value: "", open: false, returnValue: "",
    classList: { names: new Set(), add(c) { this.names.add(c); }, remove(c) { this.names.delete(c); }, contains(c) { return this.names.has(c); } },
    focus() {}, scrollIntoView() {}, contains: () => false, querySelectorAll: () => [], querySelector: () => null,
    insertAdjacentHTML(_, h) { this.innerHTML += h; },
    addEventListener(kind, f, opts) { (listeners[kind] ??= []).push({ f, once: opts?.once }); },
    fire(kind) { for (const l of listeners[kind] ?? []) l.f({ target: this }); listeners[kind] = (listeners[kind] ?? []).filter((l) => !l.once); },
    // A <dialog>, as the HTML standard has it: closing with no value, as
    // Escape does, leaves returnValue as it was.
    showModal() { this.open = true; },
    close(value) {
      if (!this.open) return;
      this.open = false;
      if (value !== undefined && value !== null) this.returnValue = String(value);
      this.fire("close");
    },
  };
}

// load runs the window's scripts on a fake page and gives back its context.
function load(extra = {}) {
  const els = {};
  const $ = (id) => (els[id] ??= element(id));
  const body = element("body");
  const document = { getElementById: $, addEventListener() {}, querySelector: () => null, querySelectorAll: () => [], activeElement: null,
    documentElement: { scrollHeight: 0, scrollTop: 0, clientHeight: 0 }, body, title: "", createElement: () => element("") };
  body.append = () => {};
  const page = { live: null };
  class EventSource {
    static CONNECTING = 0; static OPEN = 1; static CLOSED = 2;
    constructor(url) { this.url = url; this.readyState = 0; page.live = this; }
    close() { this.readyState = 2; }
  }
  const ctx = vm.createContext({ document, location: { hash: "#t=abc", search: "", pathname: "/" }, history: { replaceState() {} },
    sessionStorage: { data: {}, getItem(k) { return this.data[k] ?? null; }, setItem(k, v) { this.data[k] = v; } },
    localStorage: { getItem: () => null, setItem() {} }, EventSource, URLSearchParams, addEventListener() {}, scrollTo() {},
    setTimeout, clearTimeout, console, Date, Intl, navigator: {}, ...extra });
  for (const f of scripts) vm.runInContext(readFileSync(new URL(f, ui), "utf8"), ctx, { filename: f });
  return { ctx, $, body, page, run: (code) => vm.runInContext(code, ctx) };
}

test("Escape on a confirmation means no, even after an earlier yes", async () => {
  const w = load();
  const ask = w.$("ask");
  const first = w.run('sure("Make a new key?", "The old key stops working at once.", "Make a new key")');
  assert.equal(ask.open, true);
  ask.close("yes"); // the user presses the yes button
  assert.equal(await first, true);
  const second = w.run('sure("Remove Misa?", "Its tab, settings and key are deleted.", "Remove")');
  ask.close(null); // the user presses Escape
  assert.equal(await second, false, "Escape carried out the removal");
  const third = w.run('sure("Quit Saya?", "Running models are stopped too.", "Quit Saya")');
  ask.close("no");
  assert.equal(await third, false);
});

test("a refused live stream says that the window lost Saya, and asks the window to open again", () => {
  const posted = [];
  const w = load({ webkit: { messageHandlers: { saya: { postMessage: (m) => posted.push(m) } } } });
  w.page.live.readyState = 0; // the stream broke off and tries again by itself
  w.page.live.onerror();
  assert.match(w.$("lost").innerHTML, /Saya does not answer\. If it has stopped, open Saya from your applications menu/);
  assert.doesNotMatch(w.$("lost").innerHTML, /comes back by itself/);
  assert.deepEqual(posted, []);
  assert.ok(w.body.classList.contains("gone"));
  w.page.live.readyState = 2; // Saya answered 403: the stream does not come back
  w.page.live.onerror();
  assert.match(w.$("lost").innerHTML, /This window lost Saya\. Close it and open Saya again\./);
  assert.deepEqual(posted, ["lost"]);
});

test("in a web browser, a lost window only says so", () => {
  const w = load();
  w.page.live.readyState = 2;
  w.page.live.onerror();
  assert.match(w.$("lost").innerHTML, /This window lost Saya/);
});
