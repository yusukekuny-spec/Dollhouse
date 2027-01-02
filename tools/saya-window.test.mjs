// Tests for Saya's main window script, with a small fake page instead of a
// browser. Run with node --test tools/saya-window.test.mjs. No network needed.
import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const ui = new URL("../internal/saya/ui/", import.meta.url);
const scripts = ["saya.js", "piya.js", "answers.js", "sketches.js", "developer.js", "manager.js", "workshop.js"];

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
  return { ctx, $, body, page, els: () => els, run: (code) => vm.runInContext(code, ctx) };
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

// A snapshot in which every name that people or programs choose tries to
// add markup. The window must show it as text.
const hostile = '<img src=x onerror=alert(1)>';
function hostileState() {
  const S = JSON.parse(readFileSync(new URL("testdata/state-first-start-no-gpu-16gb.json", import.meta.url), "utf8"));
  S.ready = true;
  S.folder = "/home/me/" + hostile;
  S.models = [{ id: "m-" + hostile, name: "Model " + hostile, state: "ready", kind: "gguf", engine: "llama.cpp " + hostile, error: "", busy: 0,
    info: { size: 4e9, embedding: false }, speed: { write: 20 }, on_cards: 0, host: 4096, pin: hostile }];
  S.settings.default = S.models[0].id;
  S.settings.folders = ["/models/" + hostile];
  for (const m of S.modules) {
    m.name = m.name + " " + hostile;
    m.role = "Role " + hostile;
    m.about = "About " + hostile;
    m.command = "run " + hostile;
    m.link.state = "problem";
    m.link.problem = "its program ended: " + hostile;
    m.link.address = "http://127.0.0.1:9/" + hostile;
  }
  S.events = [{ at: "2026-12-30T10:00:00Z", kind: "problem", text: "Event " + hostile, detail: "Detail " + hostile }];
  S.warnings = ["Warning " + hostile];
  S.unfit = [{ model: S.models[0].id, name: "Unfit " + hostile, engine: hostile, reason: "Reason " + hostile }];
  return S;
}

// draw shows the snapshot on the page that tab and view name, and gives all
// the markup that the page now holds.
function draw(S, tab, view) {
  const w = load();
  w.run(`tab = ${JSON.stringify(tab)}; view = ${JSON.stringify(view)};`);
  w.page.live.onmessage({ data: JSON.stringify(S) });
  return Object.values(w.els()).map((e) => e.innerHTML).join("\n");
}

test("names, paths and messages are shown as text on every page", () => {
  const S = hostileState();
  const pages = [["saya", "overview"], ["saya", "models"], ["saya", "settings"], ["saya", "talk"], ...S.modules.map((m) => [m.id, ""])];
  for (const [tab, view] of pages) {
    const html = draw(S, tab, view);
    assert.ok(!html.includes(hostile), `${tab} ${view}: a name was put into the page as markup`);
    assert.ok(html.includes("&lt;img src=x onerror=alert(1)&gt;"), `${tab} ${view}: the names were not drawn at all`);
  }
});

const firstStart = () => JSON.parse(readFileSync(new URL("testdata/state-first-start-no-gpu-16gb.json", import.meta.url), "utf8"));
const text = (html) => html.replace(/<[^>]+>/g, " ").replace(/\s+/g, " ");

test("when no model fits, the first page does not ask to pick one and gives memory one way", () => {
  const w = load();
  w.page.live.onmessage({ data: JSON.stringify(firstStart()) });
  const intro = w.$("f-intro").innerHTML, page = text(w.$("f-model").innerHTML + w.$("f-details").innerHTML);
  assert.doesNotMatch(intro, /Pick a model|press the button/);
  assert.match(intro, /None of its own models fits this computer/);
  assert.match(page, /This computer has 15\.7 GB\./);
  assert.match(page, /15\.7 GB of system memory/);
  assert.doesNotMatch(page, /has 16 GB/);
});

test("the setup step is shown as text", () => {
  const S = firstStart();
  S.beginning = true;
  S.jobs = [{ id: "setup", title: "Setting up", step: "Getting " + hostile, done: 0, total: 0 }];
  const w = load();
  w.page.live.onmessage({ data: JSON.stringify(S) });
  assert.ok(!w.$("f-now").innerHTML.includes(hostile), w.$("f-now").innerHTML);
  assert.match(w.$("f-now").innerHTML, /&lt;img/);
});

test("the goals say what this computer gets", () => {
  const S = hostileState(); // no graphics card
  let html = text(draw(S, "saya", "settings"));
  assert.match(html, /Good for most work\. One conversation at a time\./);
  assert.match(html, /Up to four modules can ask at the same moment\./);
  S.computer.cards = [{ name: "Radeon RX 7900 XTX", total: 24560, free: 24000, models: 0, place: 1 }];
  html = text(draw(S, "saya", "settings"));
  assert.match(html, /Two conversations at once\./);
  assert.match(html, /Up to eight modules/);
});

test("while Saya tunes, the first page says what runs and that using Saya stops it", () => {
  const page = (tuning, models = []) => {
    const S = { ...firstStart(), ready: true, tuning, beginning: false };
    S.models = [{ id: "q", name: "Qwen", kind: "gguf", engine: "llama.cpp", state: "", info: { size: 2e10 }, speed: {}, on_cards: 0, ...models[0] }];
    const w = load();
    w.page.live.onmessage({ data: JSON.stringify(S) });
    return ["inuse", "memory", "say"].map((id) => text(w.$(id).innerHTML)).join(" ");
  };
  const t = { model: "q", name: "Qwen", auto: true, step: "x", trials: [], planned: 0 };
  const auto = page(t);
  assert.match(auto, /Saya is tuning Qwen/);
  assert.match(auto, /Stop this and start Qwen/);
  assert.match(auto, /The model being tuned, and other programs/);
  assert.match(auto, /that stops it, and it starts over later/);
  assert.doesNotMatch(auto, /Nothing is running/);
  const asked = page({ ...t, auto: false });
  assert.doesNotMatch(asked, /start Qwen|Start Qwen|stops it/);
  assert.match(page({ ...t, update: true }), /Saya is testing Qwen.*The model being tested, and other programs/);
  const idle = page(null);
  assert.match(idle, /Nothing is running\. Start Qwen/);
  assert.match(idle, / Other programs/);
  assert.doesNotMatch(idle, /being tuned/);
});

test("the first page offers to remove an earlier Saya, until it is answered", () => {
  const w = load();
  w.run('view = "overview"; S = { old_copy: true }');
  assert.match(w.run("oldCopy()"), /An earlier Saya is still in your menu.*Keep it.*Remove it/s);
  w.run("S.old_copy = false");
  assert.equal(w.run("oldCopy()"), "");
});

test("the window asks before a large second download, and offers a newer engine", () => {
  const w = load();
  w.run('S = { jobs: [], tuning: null, settings: {}, pending: { name: "Qwen4", variant: "Q4<", engine: "llama.cpp", download: 29e9, why: "it <b>stopped" }, engines: [{ id: "caldera", name: "Caldera", version: "abc", newer: "def", before: "old" }, { id: "llama", name: "llama.cpp", version: "b1", newer: "b2", refused: true }] }');
  const ask = w.run("pending()");
  assert.match(ask, /29\.0 GB/);
  assert.match(ask, /data-act="pendingyes"/);
  assert.doesNotMatch(ask, /<b>stopped|Q4</, "text from outside is not escaped");
  assert.match(w.run("newer()"), /A newer Caldera/);
  assert.doesNotMatch(w.run("newer()"), /llama/, "a version that failed its test is offered again");
  assert.match(w.run("versions()"), /Go back to old[\s\S]*Test again: b2/);
  w.run('S.settings.engine_updates = "off"');
  assert.equal(w.run("newer()"), "");
  w.run("S.jobs = [{}]");
  assert.equal(w.run("pending()"), "");
});
