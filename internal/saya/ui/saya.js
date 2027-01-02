"use strict";
// Saya's window. The page is drawn from one snapshot that the engine sends
// whenever something changes. Forms are drawn once, so typing is never lost.

// Saya opens the window at an address that ends in #t= and the window's token.
// The page keeps it for this window only, takes it out of the address and
// sends it with every request, because the cookie alone reaches every port.
const token = (() => {
  const m = location.hash.match(/^#t=([0-9a-f]+)$/);
  if (m) {
    sessionStorage.setItem("saya-token", m[1]);
    history.replaceState(null, "", location.pathname + location.search);
  }
  return sessionStorage.getItem("saya-token") || "";
})();
const head = { "X-Saya": token, "Content-Type": "application/json" };

let S = null; // the last snapshot
const GAMES = "~games"; // the Manager's page; no module can have this id
let tab = location.hash.slice(1) || "saya";
let view = "overview";
let drawn = ""; // which page's frame is on screen
let picked = null; // model chosen in the first setup
let shownKey = {}; // module id -> key, shown once
const talk = []; // the test conversation
let talking = null;
const open = new Set(); // details the user opened

const $ = (id) => document.getElementById(id);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
const gb = (mib) => (mib / 1024 >= 100 ? Math.round(mib / 1024) : (mib / 1024).toFixed(1)) + " GB";
const size = (bytes) => (bytes / 1e9).toFixed(bytes < 1e9 ? 2 : 1) + " GB";
const count = (n) => Number(n || 0).toLocaleString();
const perToken = 0.75; // words, a rule of thumb for English
const words = (n) => speed(n * perToken) + " words per second";
const speed = (n) => (n >= 100 ? Math.round(n) : n.toFixed(1));
// What each goal gives. Without a graphics card of 7 GB or more, Saya answers
// fewer at once (goalSize in engine.go).
const goals = {
  balanced: ["Balanced", (big) => (big ? "Good for most work. Two conversations at once." : "Good for most work. One conversation at a time.")],
  fast: ["Fastest single answer", () => "One conversation at a time, shorter texts."],
  long: ["Long texts", () => "Reads very long documents, one at a time."],
  many: ["Many at once", (big) => (big ? "Up to eight modules can ask at the same moment." : "Up to four modules can ask at the same moment.")],
};
const bigCard = () => S.computer.cards.some((k) => !k.problem && k.total >= 7000);

async function send(path, body, method = "POST") {
  const r = await fetch("/api/" + path, { method, headers: head, body: body === undefined ? undefined : JSON.stringify(body) });
  const a = await r.json().catch(() => ({}));
  if (r.status === 403) throw new Error("This window is no longer connected to Saya. Open Saya again from your applications menu.");
  if (!r.ok) throw new Error(a.error?.message || "Saya did not accept this.");
  return a;
}
let toastTimer;
function toast(text) {
  $("toast").textContent = text;
  $("toast").classList.add("show");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $("toast").classList.remove("show"), 5000);
}
function put(id, html) {
  const el = $(id);
  if (!el || el.dataset.was === html) return;
  const focus = document.activeElement?.closest?.("[data-act]");
  const again = focus && el.contains(focus) ? [focus.dataset.act, focus.dataset.id] : null;
  el.dataset.was = html;
  el.innerHTML = html;
  if (again) [...el.querySelectorAll("[data-act]")].find((b) => b.dataset.act === again[0] && b.dataset.id === again[1])?.focus();
}
const btn = (act, text, id = "", cls = "", more = "") => `<button class="b ${cls}" data-act="${act}" data-id="${esc(id)}" ${more}>${esc(text)}</button>`;
const fold = (key, title, body) => `<details data-fold="${esc(key)}" ${open.has(key) ? "open" : ""}><summary>${esc(title)}</summary>${body}</details>`;
const module = (id) => S.modules.find((m) => m.id === id);
const loaded = () => S.models.filter((m) => m.state);
const job = (id) => S.jobs.find((j) => j.id === id);

// --- the lateral tabs

function drawSide() {
  const lamp = (c, words) => `<span class="dot ${c}" title="${esc(words[c])}"><span class="hide">, ${esc(words[c])}</span></span>`;
  const mineWords = { on: "running", busy: "busy", "": "nothing running" };
  const theirs = { on: "connected", busy: "connecting", bad: "problem", "": "not connected" };
  const one = (id, mark, name, role, light, color, cls = "") =>
    `<button class="tab ${cls}" data-act="tab" data-id="${esc(id)}" style="--c:${esc(color)}" ${tab === id ? 'aria-current="page"' : ""}>${mark}<span><b>${esc(name)}</b><small>${esc(role)}</small></span>${light}</button>`;
  const mine = S.jobs.length || S.tuning || loaded().some((m) => m.state === "loading") ? "busy" : loaded().length ? "on" : "";
  let h = one("saya", '<img src="icon.svg" alt="">', "Saya", "The engine", lamp(mine, mineWords), "var(--saya)", "main") + one(GAMES, '<span class="mark" aria-hidden="true">M</span>', "Manager", "Your games", "", "#8a6fd1") + '<div class="group">Modules</div>';
  const mark = (m) => `<span class="mark" aria-hidden="true">${esc(m.name[0].toUpperCase())}</span>`;
  const real = S.modules.filter(setUp), examples = S.modules.filter((m) => !setUp(m));
  for (const m of real) {
    const light = { connected: "on", connecting: "busy", problem: "bad" }[m.link.state] || (active(m) ? "on" : "");
    h += one(m.id, mark(m), m.name, m.role, lamp(light, theirs), m.color);
  }
  if (!real.length) h += '<div class="none">None set up yet</div>';
  if (examples.length) h += '<div class="group">Examples, not set up yet</div>' + examples.map((m) => one(m.id, mark(m), m.id === "manager" ? "Manager API" : m.name, m.role, '<span class="hide">, example, not set up</span>', m.color, "example")).join("");
  h += one("new", '<span class="mark">+</span>', "Add a module", "", "", "", "add");
  put("side", h + `${btn("workshop","Module Workshop")}<div class="group">Support</div>${btn("report", "Report a problem")}`);
}
// A module from the examples that nobody has set up or used yet.
const setUp = (m) => Boolean(m.command || m.url || m.has_key || m.link.state || m.link.requests || active(m));
// A module that the user starts by themselves counts as active for a minute after it was heard.
const active = (m) => m.link.active > 0 || Date.now() - new Date(m.link.seen) < 60000;

// --- pages

// The welcome page stays until the first model answers. Then the chat opens.
let welcomed = false;
let justSetUp = false; // the first setup ended while this window was open
function first() {
  const now = S.beginning || (!S.ready && !S.models.length);
  if (!now && welcomed && loaded().length) { view = "talk"; justSetUp = true; }
  welcomed = now;
  if (!now && plan) { plan = null; remember("plan", "null"); }
  return now;
}

// Closing the window does not stop Saya. This is said once, until the user has read it.
const remember = (k, v) => { try { if (v === undefined) return localStorage.getItem("saya." + k); localStorage.setItem("saya." + k, v); } catch { return null; } };
function closingNote() {
  if (remember("told-closing")) return "";
  const n = S.settings.sleep_after;
  const stop = n > 0 ? `Models stop by themselves after ${n} ${n === 1 ? "minute" : "minutes"} without use.` : "Models keep running until you stop them. You can change this in Settings.";
  return `<div class="sheet pad note row"><p class="grow">With a system tray, closing this window hides Saya. Click the tray icon to bring it back. ${stop} Quit Saya stops everything.</p>${btn("toldclosing", "Got it")}</div>`;
}

function draw() {
  if (!S) return;
  drawSide();
  const m = module(tab);
  if (tab !== "saya" && tab !== "new" && tab !== GAMES && !m) tab = "saya";
  const page = tab === "saya" ? (first() ? "first" : "saya/" + view) : tab;
  if (page !== drawn) {
    drawn = page;
    $("page").innerHTML = '<div id="lost"></div><div id="news"></div>' + (page === "first" ? firstFrame() : tab === "saya" ? sayaFrame() : tab === "new" ? newFrame() : tab === GAMES ? '<div id="game"></div>' : moduleFrame(m));
    document.title = (tab === "saya" ? "" : (tab === GAMES ? "Your games" : m?.name || "New module") + " · ") + "Saya";
  }
  put("news", news());
  if (page === "first") fillFirst();
  else if (tab === "saya") fillSaya();
  else if (tab === GAMES) Games.fill();
  else if (m) fillModule(m);
  showFault();
}

// What happened at this start, from the address Saya opened: that it was added
// to the applications menu, or updated. Shown until the user closes it.
const told = (() => {
  const q = new URLSearchParams(location.search), out = { added: q.has("added"), updated: q.get("updated") };
  if (out.added || out.updated) {
    q.delete("added");
    q.delete("updated");
    const rest = q.toString();
    history.replaceState(null, "", location.pathname + (rest ? "?" + rest : "") + location.hash);
  }
  return out;
})();
function news() {
  const say = told.updated && told.updated === S.version ? `Saya was updated to ${S.version}.` : told.added ? "Saya is now in your applications menu. You can delete the file you downloaded." : "";
  return say ? `<div class="sheet pad note row" role="status"><p class="grow">${esc(say)}</p>${btn("closenews", "Close")}</div>` : "";
}

// --- first setup

function firstFrame() {
  return `<header class="top"><div><h1>Welcome to Saya</h1><p id="f-intro"></p></div></header>
  <div class="sheet pad"><div id="f-model"></div><div id="f-go"></div><p class="hide" id="f-now" aria-live="polite"></p></div>
  <div id="activity"></div><div id="f-details"></div>`;
}
function fillFirst() {
  const c = S.computer, main = S.builds.find((b) => b.main), extra = S.builds.filter((b) => !b.main);
  const busy = S.beginning || S.jobs.length;
  const stop = !busy && blocker();
  const none = !busy && !S.catalog.some((y) => y.offer.variant);
  put("f-intro", busy ? "Setting up. Saya gets everything it needs and starts the model, then the chat opens." : "Saya runs AI on your own computer. " + (stop ? "One thing needs fixing first." : none ? "None of its own models fits this computer, but it can run a smaller model file of yours." : "Pick a model, press the button, and Saya does the rest."));
  if (stop) {
    put("f-model", blockPanel(stop));
    put("f-go", "");
    put("activity", warnings(stop));
    put("f-details", fold("first", "Details", `<dl class="facts" style="margin-top:12px"><dt>Computer</dt><dd>${esc(stop.name)}, which Saya cannot use yet, ${gb(c.memory)} of system memory, ${size(c.disk_free)} free on the drive</dd><dt>What Saya sees</dt><dd>${esc(stop.problem)}</dd></dl>`));
    return;
  }
  picked ??= (runsWell() || S.catalog.find((x) => x.offer.variant))?.id;
  const x = S.catalog.find((y) => y.id === picked), need = S.builds.reduce((n, b) => n + (b.installed ? 0 : b.size), 0) + (x?.offer.download || 0);
  const rec = runsWell();
  put("f-model", busy ? "" : none ? nothingFits() : `<h2 class="h3">Choose a model</h2><div class="pick">${S.catalog.map((x) => `<label><input type="radio" name="first" value="${esc(x.id)}" ${picked === x.id ? "checked" : ""} ${x.offer.variant ? "" : "disabled"}><b>${esc(x.name)}</b>${x === rec ? ' <span class="tag first">Recommended for your computer</span>' : ""}<p class="small" style="margin-top:6px">${esc(uses[x.id] || x.about)}</p>${x.offer.variant ? `<p class="small soft num" style="margin-top:4px">${size(x.offer.download)} to download</p>` : ""}${x.offer.fit === "good" ? "" : fitNote(x)}</label>`).join("")}</div>`);
  const wait = loaded().find((m) => m.state === "loading");
  const bad = failure(), setup = job("setup");
  put("f-now", !busy ? "" : setup ? esc(plainStep(setup.step) || "Getting the engine") : S.jobs.length ? "Getting the model" : wait ? "Starting " + esc(wait.name) : "Getting ready");
  put("f-go", none ? "" : busy
    ? (S.jobs.length ? overall(need - (x?.offer.download || 0), x?.offer.download || 0) : `<b>${wait ? "Starting " + esc(wait.name) : "Getting ready"}</b><progress aria-label="Getting ready"></progress>`) + '<p class="soft" style="margin-top:14px">You can keep using your computer. If you close Saya or turn the computer off, it carries on the next time you open it.</p>'
    : `${x ? `<p style="margin-top:20px">${esc(planLine(x))}</p>` : ""}<div class="acts" style="margin-top:12px">${btn("begin", bad ? "Try again" : "Set everything up", picked, "go big", x ? "" : "disabled")}<span class="soft num">${!x ? "" : size(need) + " to download"}${x && main.compiles && !main.installed ? ", then Saya builds its engine for your card, which can take up to an hour" : ""}</span></div>${c.disk_free && need + 2e9 > c.disk_free ? `<p class="small" style="color:var(--bad);margin-top:10px">The drive has only ${size(c.disk_free)} free. Please make room first.</p>` : ""}`);
  put("activity", warnings() + (bad && !busy ? `<div class="sheet pad" style="margin-top:18px" role="alert"><h2 class="h3">The setup did not finish</h2><p style="margin-top:6px">${esc(bad.text)}</p>${causeHint[bad.cause] ? `<p class="soft" style="margin-top:6px">${esc(causeHint[bad.cause])}</p>` : ""}${technical([bad])}</div>` : ""));
  put("f-details", fold("first", "Details", `<dl class="facts" style="margin-top:12px"><dt>Computer</dt><dd>${c.cards.filter((k) => !k.problem).map((k) => `${esc(k.name)} with ${gb(k.total)}`).join(", ") || "No graphics card that Saya can use"}, ${gb(c.memory)} of system memory, ${size(c.disk_free)} free on the drive</dd>
    <dt>Engine</dt><dd>${engineLine(x, main, extra)}</dd>${x ? `<dt>Model</dt><dd>${offer(x)}. <span class="soft">${esc(x.offer.why)} ${esc(x.about)}</span></dd>` : ""}${x && need ? `<dt>Download</dt><dd class="num">${esc(holds(x))}</dd>` : ""}</dl>
    ${busy ? "" : `<p class="small soft" style="margin:14px 0">Already have model files? ${btn("engineonly", "Set up only the engine")}</p>`}${S.events.length ? events(6, false) : ""}`));
}
// When no model fits at all, say what would be enough and what this computer has.
function nothingFits() {
  const c = S.computer, card = c.cards.some((k) => !k.problem && !k.integrated);
  const need = Math.min(...S.catalog.map((x) => Number(/needs about (\d+) GB/.exec(x.offer.why)?.[1]) || Infinity));
  const why = Number.isFinite(need)
    ? `${card ? "With this computer's graphics card, these" : "These"} models need at least ${need} GB of system memory. This computer has ${gb(c.memory)}.`
    : S.catalog.map((x) => `${x.name}: ${x.offer.why}`).join(" ");
  return `<h2>None of Saya's models fits this computer</h2><p style="margin-top:8px">${esc(why)}</p><p class="soft" style="margin-top:8px">Saya can still run a smaller model file of your own. Open Details below to set up only the engine.</p>`;
}
// What suits this computer, and in plain words what does not.
const runsWell = (not) => S.catalog.find((x) => x.offer.fit === "good" && x !== not);
const fitTag = { good: "", slow: '<span class="tag first">Slow on this computer</span>', none: '<span class="tag bad">Too big for this computer</span>' };
const fitNote = (x) => {
  const other = runsWell(x);
  return `<p style="margin-top:8px">${fitTag[x.offer.fit]}</p><p class="small soft" style="margin-top:6px">${esc(x.offer.why)}${other ? ` <b>${esc(other.name)} runs well here.</b>` : ""}</p>`;
};
// One line on what each known model is good for.
const uses = { "qwen4-35b": "Fast, good for most work.", "muse-glimmer-1.5": "Slower, and it uses all of itself for every word." };
const planLine = (x) => {
  const card = S.computer.cards.some((k) => !k.problem);
  const kind = x.offer.engine !== "llama" ? "made for your card" : card ? "that suits your card" : "that runs on the processor";
  return `${x.name}, the version ${kind} (${size(x.offer.download)}).`;
};
// The engine that runs the chosen model, not just the one Saya would use first.
function engineLine(x, main, extra) {
  const last = extra.length ? ", with llama.cpp as the last resort" : "";
  if (!x || x.offer.engine === main.id) return main.id ? `${esc(main.name)}, the fastest one for your card${last}` : "llama.cpp. " + esc(main.why);
  if (x.offer.engine === "strata") return `Strata, the best one for this model on your card${last}`;
  return `llama.cpp${main.id ? `, because ${esc(main.name)} has no version of this model that fits` : ". " + esc(main.why)}`;
}
// What the download holds: each engine that the setup gets, then the model.
function holds(x) {
  const parts = S.builds.filter((b) => !b.installed && b.size).map((b) => `${b.main ? b.name + ", the engine for your card" : b.name}, ${size(b.size)}`);
  if (x.offer.download) parts.push(`the model, ${size(x.offer.download)}`);
  return parts.join("; ") + ".";
}
// The steps of the setup in plain words. The exact names stay in the log.
const plainStep = (s) => String(s || "")
  .replace(/^Getting llama\.cpp.*$/, "Getting the backup engine")
  .replace(/^Getting Python$/, "Getting the engine's helper tools")
  .replace(/\b(Caldera|Basalt)( for your card)?/, "the engine for your card");
const engineLabel = { basalt: "Basalt", caldera: "Caldera", strata: "Strata", llama: "llama.cpp" };
const offer = (x) => (x.offer.variant ? `<b>${esc(x.offer.variant)}</b> on ${engineLabel[x.offer.engine]}, <span class="num">${size(x.offer.download)}</span>` : esc(x.offer.why));
const warnings = (but) => [...S.warnings, ...S.computer.cards.filter((c) => c.problem && c !== but).map((c) => c.name + ": " + c.problem)].map((w) => `<p class="small" style="color:var(--bad);margin-top:6px">${esc(w)}</p>`).join("");
// A graphics card that the user can fix stops the welcome page, so the big
// button never sets up a slow model on the processor while the card waits.
let useProcessor = remember("use-processor") === "1";
function blocker() {
  if (useProcessor || S.computer.cards.some((k) => !k.problem && !k.integrated)) return null;
  return S.computer.cards.find((k) => k.fix && !k.integrated) || S.computer.cards.find((k) => k.fix) || null;
}
const fixes = {
  groups: {
    why: "Your user account is not allowed to use the graphics card for computing yet. One command lets it.",
    command: "sudo usermod -aG render,video $USER",
    how: "Open a terminal, paste the command and press Enter. It asks for your password.",
    then: "Log out and back in, then open Saya again.",
  },
  amdgpu: { then: "Install your system's updates, then restart the computer and open Saya again. If the card still does not work, its driver may be turned off in your system's settings." },
  nvidia: { then: "Install or repair NVIDIA's driver with your system's driver tool, then restart the computer and open Saya again." },
};
function blockPanel(k) {
  const f = fixes[k.fix] || fixes.nvidia;
  return `<h2>Saya can't use your ${esc(k.name)} yet</h2><p style="margin-top:8px">${esc(f.why || k.problem)}</p>
    ${f.command ? `<div class="command"><code class="key" id="fix-command">${esc(f.command)}</code>${btn("copyfix", "Copy", "", "go")}</div><p class="small soft">${esc(f.how)}</p>` : ""}
    <p style="margin-top:14px"><b>${esc(f.then)}</b></p>
    <p class="small" style="margin-top:22px">${btn("useprocessor", "Use the processor instead (much slower)", "", "quiet")}</p>`;
}
const jobs = () =>
  S.jobs.map((j) => `<div><div class="row"><b>${esc(j.title)}</b>${btn("canceljob", "Stop", j.id)}</div><progress ${j.total ? `max="${j.total}" value="${j.done}"` : ""} aria-label="${esc(j.title)}"></progress><p class="small soft num">${j.step ? esc(j.step) + (j.total ? ". " : "") : ""}${j.total ? `${size(j.done)} of ${size(j.total)}` : ""}${j.speed && j.done < j.total ? `, ${(j.speed / 1e6).toFixed(0)} MB per second, ${left((j.total - j.done) / j.speed)}` : ""}</p></div>`).join('<div style="height:16px"></div>');
// The first setup is one bar for the whole plan: the engine, then the model.
// The plan is counted from the moment the button is pressed, and kept over a reload.
let plan = (() => { try { return JSON.parse(remember("plan")); } catch { return null; } })();
function overall(engineSize, modelSize) {
  const setup = job("setup"), get = S.jobs.find((j) => j.id.startsWith("get-")), now = setup || get || S.jobs[0];
  const p = plan || { engine: engineSize, model: modelSize };
  const engine = Math.max(p.engine, setup?.total || 0), model = Math.max(p.model, get?.total || 0);
  const done = (setup ? setup.done : engine) + (get ? get.done : 0), total = Math.max(engine + model, done);
  const step = setup ? plainStep(setup.step) || "Getting the engine" : get ? "Getting the model" : now.title;
  return `<div class="row"><b>Setting up Saya</b>${btn("canceljob", "Stop", now.id)}</div><progress ${total ? `max="${total}" value="${done}"` : ""} aria-label="Setting up Saya"></progress>
    <p class="num">${total ? `${size(done)} of ${size(total)}` : ""}${now.speed && done < total ? `, ${left((total - done) / now.speed)}` : ""}</p><p class="small soft">Now: ${esc(step)}${now.speed ? `, ${(now.speed / 1e6).toFixed(0)} MB per second` : ""}</p>`;
}
const left = (s) => (s < 90 ? "about a minute left" : s < 5400 ? Math.round(s / 60) + " minutes left" : (s / 3600).toFixed(1) + " hours left");

// --- Saya

const views = { overview: "Home", talk: "Chat", models: "Models", settings: "Settings" };
function sayaFrame() {
  const body = {
    overview: `<div id="busy"></div><div id="keepnote"></div><section id="inuse"></section>
      <section><h2>Memory</h2><p>Saya makes room by itself when a module needs it.</p><div class="sheet pad" id="memory"></div></section>
      <section><h2>What happened</h2><div class="sheet pad" id="activity"></div></section><div id="who"></div>`,
    models: `<div id="busy"></div><section><h2>On this computer</h2><div id="mine"></div></section>
      <section><h2>Get a model</h2><p>Saya picks the best version for your computer.</p><div class="sheet rows" id="catalog"></div></section>
      <section><h2>Use your own files</h2><p>Put GGUF files or .basalt packs into Saya's models folder.</p><div class="acts">${btn("folder", "Open the folder")}${btn("rescan", "Look again")}</div></section>`,
    talk: `<div id="keepnote"></div><section><p class="soft" style="margin-bottom:16px">Nothing you write here leaves this computer. Saya does not save this chat: it is gone when you start a new chat or close the window.</p><div class="field" style="max-width:420px;margin-bottom:20px"><label for="t-model">Model</label><select id="t-model"></select></div><div class="talk" id="said"></div><div id="t-new" style="margin-bottom:12px"></div>
      <form class="write" data-form="talk"><textarea id="t-text" aria-label="Your message" placeholder="Write a message"></textarea><span id="t-send"></span></form></section>`,
    settings: settingsFrame(),
  }[view];
  return `<header class="top"><div><h1>Saya</h1><p id="say" aria-live="polite"></p></div><div class="acts" id="headacts"></div></header><nav class="views" aria-label="Saya">${Object.entries(views).map(([k, v]) => `<button data-act="view" data-id="${k}" ${k === view ? 'aria-current="page"' : ""}>${v}</button>`).join("")}</nav>${body}`;
}
// Work that Saya starts by itself stops for anyone who asks something.
const givesWay = "You can chat at any time, but that stops it, and it starts over later.";
// What runs now. While Saya tunes or tests, it starts and stops the model itself.
function running(on) {
  if (on.length) return `<div class="sheet rows">${on.map((m) => modelRow(m)).join("")}</div>`;
  const t = S.tuning, id = best(), name = id && S.models.find((m) => m.id === id).name;
  const say = t ? `Saya is ${t.update ? "testing" : "tuning"} ${esc(t.name)}, and starts and stops models for that.` : "Nothing is running.";
  // Work that the user started is stopped with its own button.
  const start = id && (!t || t.auto) ? btn("load", `${t ? "Stop this and start" : "Start"} ${name}`, id) : "";
  return `<div class="sheet pad row"><p class="soft grow">${say}</p>${start}</div>`;
}
function fillSaya() {
  const on = loaded(), ready = on.filter((m) => m.state !== "loading"), wait = on.find((m) => m.state === "loading");
  const usable = S.models.some((m) => !m.error);
  const say = wait ? `Starting ${esc(wait.name)}. This can take a minute.` : S.tuning?.update ? `Testing ${esc(S.tuning.name)}. ${S.tuning.auto ? givesWay : "Requests wait until it is done."}` : S.tuning ? `Making ${esc(S.tuning.name)} faster. ${S.tuning.auto ? givesWay : "Requests wait until the current step is done."}` : ready.length ? `Ready. ${ready.map((m) => esc(m.name)).join(", ")} ${ready.length > 1 ? "are" : "is"} running.` : usable ? "Ready. A model starts by itself when it is needed." : "Get a model to begin.";
  put("say", say);
  put("headacts", `${view === "talk" ? "" : usable ? btn("view", "Chat", "talk", "go") : view === "models" ? "" : btn("view", "Get a model", "models", "go")}${btn("quit", "Quit Saya")}`);
  put("busy", (S.jobs.length ? `<section class="sheet pad">${jobs()}</section>` : "") + pending() + missing() + tuning() + newer() + oldCopy() + unfit());
  if (view === "overview" || (view === "talk" && justSetUp)) put("keepnote", closingNote());
  if (view === "overview") {
    put("memory", memory());
    put("inuse", `<h2>Running now</h2>` + running(on));
    put("who", fold("who", "What each module has used", `<div class="wide"><table><tr><th>Module</th><th>State</th><th class="right">Requests</th><th class="right">Words written</th></tr>${S.modules.map((m) => `<tr><td>${esc(m.name)}</td><td>${state(m)}</td><td class="right num">${count(m.link.requests)}</td><td class="right num">${count(Math.round(m.link.tokens * perToken))}</td></tr>`).join("")}</table></div>`));
    put("activity", S.events.length ? events(open.has("log") ? 40 : 3) + (S.events.length > 3 ? btn("log", open.has("log") ? "Show less" : "Show more") : "") : '<p class="soft">Nothing yet.</p>');
  } else if (view === "models") {
    put("mine", S.models.length ? `<div class="sheet rows">${S.models.map((m) => modelRow(m, true)).join("")}</div>` : '<p class="soft">No models yet. Get one below.</p>');
    put("catalog", S.catalog.map(catalogRow).join(""));
  } else if (view === "talk") fillTalk();
  else put("engines", engines());
}
function best() {
  const ok = S.models.filter((m) => !m.error && !m.info?.embedding);
  return (ok.find((m) => m.id === S.settings.default) || ok.find((m) => m.kind === "pack" || m.kind === "strata") || ok[0] || {}).id;
}
function missing() {
  const b = S.builds.find((x) => x.main && x.id && !x.installed && !x.why);
  if ((!b && S.ready) || S.jobs.length) return "";
  return `<section class="sheet pad row"><div class="grow"><h3>${b ? esc(b.name) + " is not set up yet" : "The engine is not set up yet"}</h3><p class="soft">${b ? "It is the fastest engine for your card." : "Saya needs it to run models."}</p></div>${btn("engineonly", "Set up", "", "go")}</section>`;
}
// A large second download waits for the user's yes.
function pending() {
  const p = S.pending;
  if (!p || S.jobs.length) return "";
  return `<section class="sheet pad" role="alert"><h3>${esc(p.name)} did not work here as planned</h3><p>Saya can get another version of it, ${esc(p.variant)} on ${esc(p.engine)}. That is <b class="num">${size(p.download)}</b> more to download.</p>${fold("pending", "What did not work", `<p class="small soft">${esc(p.why)}</p>`)}<div class="acts" style="margin-top:14px">${btn("pendingyes", "Download it", "", "go")}${btn("pendingno", "Not now")}</div></section>`;
}
// Newer engines that are worth a test, unless the user wants no word of them.
function newer() {
  const list = (S.engines || []).filter((x) => x.newer && !x.refused);
  if (!list.length || S.tuning || S.jobs.length || ["off", "auto"].includes(S.settings.engine_updates)) return "";
  return list.map((x) => `<section class="sheet pad row"><div class="grow"><h3>A newer ${esc(x.name)} is ready to test</h3><p class="soft">Saya gets version ${esc(x.newer)}, compares it with the one you have and keeps the better one. This takes some minutes, and requests wait during the test.</p></div>${btn("engineupdate", "Test and update", x.id, "go")}</section>`).join("");
}
// The package runs, and a Saya that was once downloaded is still in the menu.
function oldCopy() {
  if (!S.old_copy || view !== "overview") return "";
  return `<section class="sheet pad row"><div class="grow"><h3>An earlier Saya is still in your menu</h3><p class="soft">You once opened a downloaded Saya, which added its own copy and menu entry. Saya can remove both. Your models and settings stay.</p></div>${btn("oldkeep", "Keep it")}${btn("oldremove", "Remove it", "", "go")}</section>`;
}
// What did not work on this computer, with a way to try it again.
function unfit() {
  const list = S.unfit || [];
  if (!list.length) return "";
  return `<section class="sheet pad"><h3>Startup checks</h3><p class="soft small">Choose Try again to clear a saved failure, then start the model again.</p>${list.map((u) => `<div class="row"><div class="grow"><b>${esc(u.name)}</b>${u.engine ? ` <span class="soft small">on ${esc(engineLabel[u.engine] || u.engine)}</span>` : ""}<p class="small soft">${esc(u.reason)}${u.lasting ? "" : " Saya forgets this when it closes."}</p></div>${btn("unfitclear", "Try again", u.model)}</div>`).join("")}</section>`;
}
function tuning() {
  const t = S.tuning;
  if (!t) return "";
  if (t.update) return `<section class="sheet pad"><div class="row"><h3>Testing ${esc(t.name)}</h3>${btn("stoptune", "Stop")}</div><progress aria-label="Testing"></progress><p class="soft">${esc(t.step)}</p></section>`;
  return `<section class="sheet pad"><div class="row"><h3>Making ${esc(t.name)} faster</h3>${btn("stoptune", "Stop")}</div><progress ${t.planned ? `max="${t.planned}" value="${t.trials.length}"` : ""} aria-label="Tuning"></progress><p class="soft">${esc(t.step)}${t.planned ? `, step ${Math.min(t.trials.length + 1, t.planned)} of ${t.planned}` : ""}</p>${t.trials.length ? fold("trials", "Results so far", trials(t.trials)) : ""}</section>`;
}
const trials = (list) => `<div class="wide"><table style="margin-top:12px"><tr><th>What was tried</th><th class="right">Reads, words/s</th><th class="right">Writes, words/s</th><th class="right">Whole job</th><th></th></tr>${list.map((x, i) => `<tr><td>${esc(x.label)}${x.note ? `<div class="small soft">${esc(x.note)}</div>` : ""}</td><td class="right num">${x.speed.read ? speed(x.speed.read * perToken) : ""}</td><td class="right num">${x.speed.write ? speed(x.speed.write * perToken) : ""}</td><td class="right num">${i && x.speed.write ? (x.gain >= 0 ? "+" : "−") + Math.abs(x.gain * 100).toFixed(0) + "%" : ""}</td><td>${x.kept ? '<span class="tag good">Kept</span>' : ""}</td></tr>`).join("")}</table></div>`;

function memory() {
  const bar = (name, total, parts, note = "") => {
    const used = parts.reduce((n, p) => n + p[1], 0);
    return `<div class="mem"><div class="row"><b>${esc(name)}</b><span class="num soft">${gb(Math.max(0, total - used))} free of ${gb(total)}</span></div><div class="bar" role="img" aria-label="${esc(parts.map((p) => p[0] + " " + gb(p[1])).join(", "))}">${parts.filter((p) => p[1] > 0).map((p) => `<i style="--c:${esc(p[2])};width:${(100 * p[1]) / total}%" title="${esc(p[0])}: ${gb(p[1])}"></i>`).join("")}</div><div class="keys num">${parts.filter((p) => p[1] > 0).map((p) => `<span style="--c:${esc(p[2])}">${esc(p[0])} ${gb(p[1])}</span>`).join("")}</div>${note}</div>`;
  };
  // What a module was promised but has not taken yet still counts as its own.
  const leases = (card, kind) => S.leases.filter((l) => (kind === "ram" || l.card === card) && l[kind]).map((l) => { const m = module(l.module); return [m?.name || "You", l[kind], m?.color || "#7a7f94"]; });
  const row = (name, total, used, models, promised) => {
    const p = promised.reduce((n, x) => n + x[1], 0);
    return bar(name, total, [["Models", Math.min(models, total), "var(--saya)"], ...promised, [S.tuning ? (S.tuning.update ? "The model being tested, and other programs" : "The model being tuned, and other programs") : "Other programs", Math.max(0, used - models - p), "var(--other)"]]);
  };
  const c = S.computer;
  const cards = c.cards.map((k) => (k.problem ? "" : row(k.name, k.total, k.total - k.free, k.models, leases(k.place, "vram")))).join("");
  const held = S.leases.length ? `<div class="acts" style="margin-top:18px">${S.leases.map((l) => btn("endlease", `Take back ${gb(l.vram + l.ram)} from ${module(l.module)?.name || "you"}`, l.id)).join("")}</div>` : "";
  return cards + row("System memory", c.memory, c.memory - c.available, c.models, leases(0, "ram")) + held;
}

function modelRow(m, all) {
  const tags = [];
    if (m.state === "ready") tags.push(`<span class="tag good">${m.busy > 0 ? "Answering" + (m.waiting ? `, ${m.waiting} waiting` : "") : "Running"}</span>`);
  if (m.state === "loading") tags.push('<span class="tag">Starting</span>');
  if (m.state === "leaving") tags.push('<span class="tag">Stopping</span>');
  if (m.error) tags.push('<span class="tag bad">Cannot be used</span>');
  if (m.id === S.settings.default) tags.push('<span class="tag">Used first</span>');
  const bits = [];
  if (m.error) bits.push(esc(m.error));
  else if (m.kind === "program") bits.push("Another AI program that Saya starts");
  else bits.push(size(m.info.size), m.images ? "sees pictures" : "", m.tuned && m.tuned.after.write ? "writes " + words(m.tuned.after.write) : m.speed.write ? "writes " + words(m.speed.write) : "");
  if (m.pin) bits.push("Pinned to " + esc(m.pin));
  if (m.squeezed) bits.push("slower for now, because a module needs memory");
  let acts = "";
  if (!m.error) {
    acts += m.state === "ready" ? btn("unload", "Stop", m.id) : btn("load", "Start", m.id, all ? "go" : "", m.state || S.tuning ? "disabled" : "");
  }
  let more = "";
  if (all && !m.error) {
    if (m.kind !== "program") acts += btn("engineChoice", "Engine", m.id);
    const r = m.tuned, tunes = m.kind !== "program" && m.kind !== "strata" && !m.info.embedding;
    const facts = [m.engine ? `Runs on ${esc(m.engine)}.` : "", m.state === "ready" ? `Uses ${gb(m.on_cards)} on the card and ${gb(m.host)} of system memory.` : "", m.kind === "strata" ? "Strata picks its own settings." : tunes && r?.failures >= 3 ? "Tuning did not work three times in a row, so Saya no longer tunes it by itself. Tune now tries again." : tunes && r?.failures ? `Tuning did not work ${r.failures === 1 ? "once" : r.failures + " times"}. Saya tries again in a day.` : tunes && !r ? "Saya finds its fastest settings when nothing else is running. Modules wait while it does." : ""].filter(Boolean).join(" ");
    more = `<div style="flex-basis:100%">${fold("more-" + m.id, "More", `<p class="soft" style="margin:8px 0 12px">${facts}</p><div class="acts">${tunes ? btn("tune", r ? "Tune again" : "Tune now", m.id, "", S.tuning ? "disabled" : "") : ""}${m.id !== S.settings.default ? btn("default", "Use this one first", m.id) : ""}</div>${r?.trials?.length ? `<p class="soft" style="margin-top:14px">Tuned for “${esc(goals[r.goal]?.[0])}” on ${new Date(r.at).toLocaleString()}. Before: ${words(r.before.write)}. After: ${words(r.after.write)}. ${r.confidence ? esc(r.confidence) + ". " : ""}${esc(r.checks)}.</p>` + trials(r.trials) : ""}`)}</div>`;
  }
  return `<div class="row"><div class="grow"><div class="name"><h3 class="path">${esc(m.name)}</h3>${tags.join("")}</div><p class="small soft num">${bits.filter(Boolean).join(" · ")}</p></div><div class="acts">${acts}</div>${more}</div>`;
}
// Muse Glimmer has no reported run on Caldera with a Radeon card yet (review lane 5, M1).
const untried = (x) => (x.id === "muse-glimmer-1.5" && x.offer.engine === "caldera" ? "Nobody has reported this model working on Caldera with a Radeon card yet. Saya checks its answers before it uses it, and tries another version if they are wrong." : "");
function catalogRow(x) {
  const have = (v) => S.models.find((m) => m.id === v.have);
  const mine = x.variants.find((v) => v.name === x.offer.variant), busy = job("get-" + x.id);
  const table = `<div class="wide"><table><tr><th>Size</th><th>Engine</th><th>On this computer</th><th class="right">Download</th><th></th></tr>${x.variants.map((v) => `<tr><td>${esc(v.name)} ${v === mine ? '<span class="tag first">Best for you</span>' : ""}</td><td>${esc(v.engine)}</td><td title="${esc(v.why)}">${{ good: "Runs well", slow: "Slow", none: "Does not fit" }[v.fit]}</td><td class="right num">${size(v.download)}</td><td class="right">${have(v) ? '<span class="tag good">Here</span>' : v.fit === "none" ? "" : btn("get", "Get", x.id + "|" + v.name, "", busy ? "disabled" : "")}</td></tr>`).join("")}</table></div>`;
  return `<div class="row"><div class="grow"><h3>${esc(x.name)} <span class="soft" style="font-weight:400">by ${esc(x.maker)}</span></h3><p class="small soft" style="max-width:66ch">${esc(x.about)}</p><p class="small soft num" style="margin-top:6px">${mine && !have(mine) ? size(x.offer.download) + " to download" : ""}</p>${untried(x) ? `<p class="small soft" style="margin-top:6px">${untried(x)}</p>` : ""}${x.offer.fit === "good" || (mine && have(mine)) ? "" : fitNote(x)}</div>${mine ? (have(mine) ? '<span class="tag good">Here</span>' : btn("get", "Get", x.id + "|" + mine.name, "go", busy ? "disabled" : "")) : ""}<div style="flex-basis:100%">${fold("sizes-" + x.id, "Other versions", `<p class="small soft" style="margin:8px 0">For you: ${offer(x)}. ${x.offer.fit === "good" ? esc(x.offer.why) : ""} Licence: ${esc(x.licence)}.</p>` + table)}</div></div>`;
}
const clock = (at) => new Date(at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
const events = (n, raw = true) => `<ul class="log">${S.events.slice(-n).reverse().map((e) => `<li class="${e.kind}"><span class="soft small num">${clock(e.at)}</span><span>${esc(e.text)}</span></li>`).join("")}</ul>${raw && S.events.some((e) => e.kind === "problem") ? technical(S.events.filter((e) => e.detail).slice(-3)) : ""}`;

// The newest problem, when nothing went well after it.
function failure() {
  const i = S.events.findLastIndex((e) => e.kind === "problem");
  return i >= 0 && !S.events.slice(i + 1).some((e) => e.kind === "ok") ? S.events[i] : null;
}
// What to do next, by the kind of problem the engine reports (when it reports one).
const causeHint = {
  network: "Nothing is lost: the download carries on where it stopped.",
  disk: "Make room on the drive, then press Try again.",
  fingerprint: "A downloaded file was not what Saya expected, so it was thrown away. Press Try again to fetch it again.",
  permission: "Saya was not allowed to write a file it needs.",
  tools: "The tools Saya needs to build the engine are missing.",
  engine: "Saya will use another engine when you try again.",
};
// The raw text, for whoever helps the user, folded away with a button that copies all of it.
function technical(list) {
  const raw = list.filter((e) => e.detail && e.detail !== e.text);
  return fold("technical", "Technical details", `${raw.length ? `<pre class="detail">${esc(raw.map((e) => e.detail).join("\n\n"))}</pre>` : '<p class="small soft">Copy these details if someone helps you with Saya.</p>'}<div class="acts" style="margin-top:10px">${btn("copydetails", "Copy details")}</div>`);
}
function supportText() {
  const c = S.computer;
  const cards = c.cards.map((k) => `${k.name}, ${gb(k.total)}${k.problem ? " (" + k.problem + ")" : ""}`).join("; ") || "no graphics card";
  const lines = S.events.map((e) => `${new Date(e.at).toISOString()} ${e.kind}${e.cause ? " [" + e.cause + "]" : ""}: ${e.text}${e.detail && e.detail !== e.text ? "\n    " + e.detail : ""}`);
  return [`Saya ${S.version}`, `Computer: ${c.processor}, ${c.cores} cores, ${gb(c.memory)} of system memory, ${size(c.disk_free)} free; ${cards}`, `Engines: ${S.builds.map((b) => b.name + (b.installed ? " (set up)" : "") + (b.why ? " (" + b.why + ")" : "")).join("; ")}`, `Logs: ${S.folder}/logs`, "", ...lines].join("\n");
}

// --- try it

function fillTalk() {
  const list = S.models.filter((m) => !m.error && !m.info?.embedding), sel = $("t-model"), was = sel.value;
  const html = list.map((m) => `<option value="${esc(m.id)}">${esc(m.name)}</option>`).join("");
  if (sel.dataset.was !== html) {
    sel.dataset.was = html;
    sel.innerHTML = html || "<option value=''>No model yet</option>";
    sel.value = list.some((m) => m.id === was) ? was : (list.find((m) => m.state === "ready")?.id ?? best() ?? "");
  }
  put("t-send", talking ? btn("hush", "Stop") : `<button class="b go" ${list.length ? "" : "disabled"}>Send</button>`);
  drawTalk();
}
function drawTalk() {
  // Follow the answer as it grows, unless the user has scrolled up to read.
  const page = document.documentElement, follow = page.scrollHeight - page.scrollTop - page.clientHeight < 120;
  put("said", talk.map((t, i) => t.me
    ? `<div class="said me">${esc(t.text)}</div>`
    : `<div class="said">${t.thought && !t.text ? `<span class="soft">Thinking: ${esc(t.thought.slice(-300))}</span>` : ""}<div class="md">${md(t.text)}</div>${t.note ? `<span class="soft num">${esc(t.note)}</span>` : ""}${t.text && !(talking && i === talk.length - 1) ? `<div class="acts" style="margin-top:6px">${btn("copyanswer", "Copy", String(i), "quiet")}</div>` : ""}</div>`).join(""));
  put("t-new", talk.length && !talking ? btn("newchat", "New chat") : "");
  if (follow && talking) scrollTo(0, page.scrollHeight);
}
// A small, safe part of Markdown: paragraphs, lists, code blocks, bold and
// inline code. The text is escaped first, so a model cannot add its own markup.
function md(text) {
  const inline = (t) => t.replace(/`([^`\n]+)`/g, "<code>$1</code>").replace(/\*\*([^*\n]+)\*\*/g, "<b>$1</b>");
  return esc(text).split(/^```[^\n]*\n?/m).map((part, i) => {
    if (i % 2) return `<pre><code>${part.replace(/\n$/, "")}</code></pre>`;
    return part.split(/\n{2,}/).filter((b) => b.trim()).map((b) => {
      const lines = b.split("\n").filter((l) => l.trim());
      if (lines.every((l) => /^\s*[-*] /.test(l))) return `<ul>${lines.map((l) => `<li>${inline(l.replace(/^\s*[-*] /, ""))}</li>`).join("")}</ul>`;
      if (lines.every((l) => /^\s*\d+[.)] /.test(l))) return `<ol>${lines.map((l) => `<li>${inline(l.replace(/^\s*\d+[.)] /, ""))}</li>`).join("")}</ol>`;
      if (/^#{1,6} /.test(lines[0]) && lines.length === 1) return `<p><b>${inline(lines[0].replace(/^#+ /, ""))}</b></p>`;
      return `<p>${inline(lines.join("<br>"))}</p>`;
    }).join("");
  }).join("");
}
async function say(text) {
  talk.push({ me: true, text });
  const a = { text: "", thought: "", note: "Waiting for the model" };
  talk.push(a);
  talking = new AbortController();
  fillTalk();
  try {
    const messages = talk.filter((t) => t !== a && t.text).map((t) => ({ role: t.me ? "user" : "assistant", content: t.text }));
    const r = await fetch("/api/chat", { method: "POST", signal: talking.signal, headers: head, body: JSON.stringify({ model: $("t-model").value, messages, stream: true, stream_options: { include_usage: true } }) });
    if (!r.ok) throw new Error((await r.json()).error.message);
    a.note = "";
    const read = r.body.pipeThrough(new TextDecoderStream()).getReader();
    let rest = "";
    for (;;) {
      const { value, done } = await read.read();
      if (done && !rest) break;
      const lines = (rest + (done ? "\n" : value)).split("\n");
      rest = lines.pop();
      for (const l of lines) {
        if (!l.startsWith("data:")) continue;
        const payload = l.slice(5).trim();
        if (!payload || payload === "[DONE]") continue;
        const d = JSON.parse(payload), x = d.choices?.[0]?.delta || {};
        a.text += x.content || "";
        a.thought += x.reasoning_content || x.reasoning || "";
        if (d.timings?.predicted_per_second) a.note = words(d.timings.predicted_per_second);
        if (d.error) throw new Error(d.error.message);
      }
      drawTalk();
    }
  } catch (e) {
    a.note = e.name === "AbortError" ? "Stopped" : e.message;
  }
  talking = null;
  if (view === "talk" && tab === "saya") fillTalk();
}

// --- settings

function settingsFrame() {
  const s = S.settings;
  const check = (id, on, title, hint) => `<div class="check"><input type="checkbox" id="${id}" ${on ? "checked" : ""}><label for="${id}"><b>${title}</b><br><span class="soft small">${hint}</span></label></div>`;
  return `<section><h2>How Saya should work</h2><p>Changes are kept at once.</p><form class="form" data-form="settings">
    <div class="field"><span class="label">What matters most</span><div class="pick">${Object.entries(goals).map(([k, v]) => `<label><input type="radio" name="goal" value="${k}" ${s.goal === k ? "checked" : ""}><b>${v[0]}</b><p class="small soft">${v[1](bigCard())}</p></label>`).join("")}</div></div>
    ${check("s-tune", s.auto_tune, "Tune new models by itself", "When nothing else is running. Any request stops it at once.")}
    ${check("s-keep", s.keep_running, "Keep a model running when a module takes memory", "It is loaded again with less graphics memory, so it is slower but still answers.")}
    </form><p class="small saved" id="s-saved" role="status"></p></section>
    ${fold("advanced", "Advanced", `<section><form class="form" data-form="settings2"><div class="two"><div class="field"><label for="s-sleep">Stop unused models</label><div class="hint" id="s-sleep-hint">After this many minutes. 0 keeps them running.</div><input type="number" id="s-sleep" aria-describedby="s-sleep-hint" min="0" max="1440" value="${s.sleep_after}"></div>
    <div class="field"><label for="s-context">Longest conversation</label><div class="hint" id="s-context-hint">In tokens. 0 lets Saya decide.</div><input type="number" id="s-context" aria-describedby="s-context-hint" min="0" max="1048576" value="${s.context}"></div></div>
    <div class="field"><label for="s-folders">More folders with models</label><div class="hint" id="s-folders-hint">One on each line.</div><textarea id="s-folders" aria-describedby="s-folders-hint" rows="2">${esc(s.folders.join("\n"))}</textarea></div>
    <div class="acts"><button class="b go">Save</button><span class="small saved" id="s-saved2" role="status"></span></div></form></section>
    <section><h2>Engines</h2><p>Saya uses the first one that can run a model on your card.</p><div class="sheet rows" id="engines"></div>
    <form class="form" data-form="updates" style="margin-top:14px"><div class="field"><label for="s-updates">Newer engines</label><div class="hint" id="s-updates-hint">Saya tests a newer engine beside the one you have, and only uses it when its answers are as good and it is not clearly slower. To find one, it reads a public list once a day and sends nothing about you.</div><select id="s-updates" aria-describedby="s-updates-hint">${[["ask", "Tell me, and I decide"], ["auto", "Test and use them when nobody is using Saya"], ["off", "Do not look for them"]].map(([k, v]) => `<option value="${k}" ${(s.engine_updates || "ask") === k ? "selected" : ""}>${v}</option>`).join("")}</select></div></form><div class="acts" style="margin-top:10px">${btn("enginecheck", "Look now")}</div></section>
    <section><h2>Other AI programs</h2><p>Saya can also start and stop another AI program, such as an image generator, and share the memory with it. It must have an address that works like OpenAI's.</p>
    <div id="servers">${S.models.filter((m) => m.server).map((m) => `<div class="row" style="margin-bottom:8px"><b>${esc(m.name)}</b>${btn("dropserver", "Remove", m.id)}</div>`).join("")}</div>
    ${fold("server", "Add a program", `<form class="form" data-form="server"><div class="field"><label for="v-name">Name</label><input type="text" id="v-name" required></div><div class="field"><label for="v-command">Command that starts it</label><div class="hint" id="v-command-hint">Write {port} where the port number belongs.</div><input type="text" id="v-command" aria-describedby="v-command-hint" placeholder="/home/me/tool/run.sh --port {port}" required></div><div class="field"><label for="v-health">Page that answers when it is ready</label><input type="text" id="v-health" value="/health"></div><div class="two"><div class="field"><label for="v-vram">Graphics memory, GB</label><input type="number" id="v-vram" min="0" step="0.5" value="0"></div><div class="field"><label for="v-ram">System memory, GB</label><input type="number" id="v-ram" min="0" step="0.5" value="0"></div></div><div><button class="b go">Add</button></div></form>`)}</section>`)}
    <section><h2>About</h2><dl class="facts"><dt>Version</dt><dd>${esc(S.version)}</dd><dt>Address for modules</dt><dd class="path">${esc(S.address)}/v1</dd><dt>Folder</dt><dd class="path">${esc(S.folder)}</dd></dl></section>`;
}
const engines = () => S.builds.map((b) => `<div class="row"><div class="grow"><div class="name"><h3>${esc(b.name)}</h3>${b.installed ? '<span class="tag good">Set up</span>' : b.id ? '<span class="tag">Not set up</span>' : '<span class="tag">Does not fit</span>'}${b.main ? '<span class="tag first">Used first</span>' : ""}</div><p class="small soft">${esc(b.why || (b.main ? "The fastest engine for your card." : "Last resort, and for GGUF files."))}</p></div>${b.id && !b.installed && !job("setup") ? btn("engineonly", b.why ? "Try again" : "Set up", b.id) : ""}</div>`).join("") + versions();
// The engines that are set up, with their versions and the way back.
function versions() {
  const still = S.tuning || S.jobs.length ? "disabled" : "";
  return (S.engines || []).map((x) => `<div class="row"><div class="grow"><b>${esc(x.name)}</b> <span class="num soft">version ${esc(x.version)}</span>${x.result ? `<p class="small soft">${esc(x.result)}</p>` : ""}</div>${x.newer ? btn("engineupdate", `${x.refused ? "Test again" : "Test and update"}: ${x.newer}`, x.id, x.refused ? "" : "go", still) : ""}${x.before ? btn("engineundo", "Go back to " + x.before, x.id, "", still) : ""}</div>`).join("");
}

// --- modules

const state = (m) => ({ connected: '<span class="tag good">Connected</span>', connecting: '<span class="tag">Connecting</span>', problem: '<span class="tag bad">Problem</span>' })[m.link.state] || (active(m) ? '<span class="tag good">Active</span>' : '<span class="tag">Not connected</span>');
function moduleForm(m) {
  return `<form class="form" data-form="module" data-id="${esc(m.id || "")}">
    <div class="two"><div class="field"><label for="m-name">Name</label><input type="text" id="m-name" value="${esc(m.name)}" required></div><div class="field"><label for="m-role">What it is for</label><input type="text" id="m-role" value="${esc(m.role)}"></div></div>
    <div class="field"><label for="m-command">Command that starts it</label><div class="hint" id="m-command-hint">Saya runs this when you press Connect, and hands it the address and a key. For example: python3 main.py. Leave it empty if you start the module yourself.</div><input type="text" id="m-command" value="${esc(m.command)}" aria-describedby="m-command-hint"></div>
    <div class="two"><div class="field"><label for="m-folder">Folder it runs in</label><div class="hint" id="m-folder-hint">For example: ~/projects/${esc((m.name || "module").toLowerCase())}. When it is empty, the command runs in your home folder.</div><input type="text" id="m-folder" value="${esc(m.folder)}" aria-describedby="m-folder-hint"></div><div class="field"><label for="m-url">Address it answers on</label><div class="hint" id="m-url-hint">For example: http://127.0.0.1:9000. Leave it empty if the module only asks and never answers.</div><input type="text" id="m-url" value="${esc(m.url)}" aria-describedby="m-url-hint"></div></div>
    ${fold("m-more", "Advanced", `<div class="form" style="margin-top:14px"><div class="two"><div class="field"><label for="m-vram">Graphics memory it needs, GB</label><div class="hint" id="m-vram-hint">Kept free while it is connected. It is also the most it may borrow from Saya.</div><input type="number" id="m-vram" aria-describedby="m-vram-hint" min="0" step="0.5" value="${(m.vram || 0) / 1024}"></div><div class="field"><label for="m-ram">System memory it needs, GB</label><div class="hint" id="m-ram-hint">Kept free while it is connected. It is also the most it may borrow from Saya.</div><input type="number" id="m-ram" aria-describedby="m-ram-hint" min="0" step="0.5" value="${(m.ram || 0) / 1024}"></div></div>
    <div class="two"><div class="field"><label for="m-priority">Whose turn it is</label><div class="hint" id="m-priority-hint">When several modules wait for the same model.</div><select id="m-priority" aria-describedby="m-priority-hint">${[[3, "Gets more turns"], [2, "Normal"], [1, "After others"]].map(([k, v]) => `<option value="${k}" ${(m.priority || 2) === k ? "selected" : ""}>${v}</option>`).join("")}</select></div>
    <div class="field"><label for="m-env">Settings it may read</label><div class="hint" id="m-env-hint">Names from Saya's environment that its program gets, such as HF_TOKEN, separated by spaces. Others are kept from it.</div><input type="text" id="m-env" aria-describedby="m-env-hint" value="${esc((m.env || []).join(" "))}"></div>
    <div class="field"><label for="m-model">Model it uses</label><div class="hint" id="m-model-hint">When it does not ask for one itself.</div><select id="m-model" aria-describedby="m-model-hint"><option value="">Saya's default</option>${S.models.filter((x) => !x.error).map((x) => `<option value="${esc(x.id)}" ${x.id === m.model ? "selected" : ""}>${esc(x.name)}</option>`).join("")}</select></div></div></div>`)}
    <div class="acts"><button class="b go">${m.id ? "Save" : "Add this module"}</button></div></form>`;
}
// A module's problem in a sentence, with where its program's whole log is.
function linkProblem(m) {
  const p = m.link.problem || "", last = /^its program ended: ?(.*)$/s.exec(p);
  const log = `The whole log is in ${S.folder}/logs/${m.id}.program.log.`;
  if (last) return `${m.name} stopped right after starting.${last[1] ? " Last line: " + last[1] : ""} ${log}`;
  return p.charAt(0).toUpperCase() + p.slice(1) + (m.command ? " " + log : "");
}
function newFrame() {
  return `<header class="top"><div><h1>Add a module</h1><p>A module is any program that uses Saya. It gets its own tab, its own key and a share of the memory.</p></div></header>${moduleForm({ priority: 2 })}`;
}
function moduleFrame(m) {
  return `<header class="top" id="m-head"></header><div id="m-now"></div><div class="acts">${btn("registry","Capabilities and permissions",m.id)}</div>
    ${fold("setup-" + m.id, "Set up " + m.name, `<section><p>Fill this in once. After that, Connect is all you need.</p>${moduleForm(m)}</section>
    <section><h2>If you start ${esc(m.name)} yourself</h2><p>Give the program this address and a key. Any program that can use OpenAI's API works.</p><div class="sheet pad" id="m-key"></div></section>
    <section>${btn("dropmodule", "Remove this module", m.id, "bad")}</section>`)}`;
}
function fillModule(m) {
  const l = m.link, on = l.state === "connected" || l.state === "connecting", can = m.command || m.url;
  put("m-head", `<div><div class="name"><span class="dot" style="background:${esc(m.color)};width:14px;height:14px"></span><h1>${esc(m.name)}</h1>${state(m)}</div><p>${esc(m.about || m.role)}</p></div><div class="acts">${on ? btn("disconnect", "Disconnect", m.id) : btn("connect", "Connect", m.id, "go", can ? "" : "disabled")}</div>`);
  const held = S.leases.filter((x) => x.module === m.id);
  put("m-now", `<section class="sheet pad"><dl class="facts num">${l.problem ? `<dt>Problem</dt><dd style="color:var(--bad)">${esc(linkProblem(m))}</dd>` : ""}<dt>Requests</dt><dd>${count(l.requests)}${l.active ? `, ${l.active} being answered` : ""}</dd>${l.address ? `<dt>Address it reported</dt><dd class="path">${esc(l.address)}</dd>` : ""}<dt>Words written for it</dt><dd>${count(Math.round(l.tokens * perToken))}</dd><dt>Memory it holds</dt><dd>${held.length ? held.map((x) => [x.vram ? gb(x.vram) + " graphics" : "", x.ram ? gb(x.ram) + " system" : ""].filter(Boolean).join(", ")).join("; ") : "None"}</dd>${can ? "" : `<dt>Next step</dt><dd>This module has no program yet. When there is one, open “Set up ${esc(m.name)}” below.</dd>`}</dl></section>`);
  const key = shownKey[m.id];
  put("m-key", `<dl class="facts"><dt>Address</dt><dd class="path">${esc(S.address)}/v1</dd><dt>Key</dt><dd>${key ? `<div class="key">${esc(key)}</div><p class="small soft" style="margin-top:6px">Copy it now. It is not shown again.</p>` : m.has_key ? "Made earlier" : "None yet"}</dd></dl><div class="acts" style="margin-top:14px">${key ? btn("copy", "Copy the key", m.id, "go") : ""}${btn("key", m.has_key ? "Make a new key" : "Make a key", m.id)}</div>`);
}

// --- actions

// An action that failed says why beside its button, until the next action.
// Toasts are only for what went well.
let fault = null;
function fail(f) {
  fault = f;
  document.querySelector(".fault")?.remove();
  showFault();
}
function showFault() {
  if (!fault || document.querySelector(".fault")) return;
  const at = fault.form
    ? [...document.querySelectorAll("form[data-form]")].find((f) => f.dataset.form === fault.form && (f.dataset.id || "") === fault.id)?.querySelector(".acts, button")
    : [...document.querySelectorAll("[data-act]")].find((b) => b.dataset.act === fault.act && b.dataset.id === fault.id);
  const html = `<p class="fault" role="alert">${esc(fault.text)}</p>`;
  if (at) (at.closest(".acts") || at).insertAdjacentHTML("afterend", html);
  else $("page").insertAdjacentHTML("afterbegin", html);
}

function sure(title, text, yes) {
  const d = $("ask");
  d.innerHTML = `<h2 id="ask-title">${esc(title)}</h2><p>${esc(text)}</p><form method="dialog" class="acts"><button class="b go" value="yes">${esc(yes)}</button><button class="b" value="no">Cancel</button></form>`;
  // Escape closes the dialog without an answer and leaves returnValue as it
  // was, so the last "yes" must not still be there.
  d.returnValue = "";
  d.showModal();
  return new Promise((done) => d.addEventListener("close", () => done(d.returnValue === "yes"), { once: true }));
}
function go(to) {
  if (tab === GAMES && to !== GAMES) Games.leave();
  tab = to;
  location.hash = to;
  draw();
  $("page").focus({ preventScroll: true });
  scrollTo(0, 0);
}
const path = (kind, id, act) => `${kind}/${encodeURIComponent(id)}${act ? "/" + act : ""}`;
function panel(title, html) {
  let d = $("workspace");
  if (!d) {
    d = document.createElement("dialog");
    d.id = "workspace";
    d.setAttribute("aria-labelledby", "workspace-title");
    document.body.append(d);
  }
  d.innerHTML = `<div class="row"><h2 class="grow" id="workspace-title">${esc(title)}</h2>${btn("dismissPanel","Close")}</div>${html}<p id="panelStatus" role="status"></p>`;
  if (!d.open) d.showModal();
  d.scrollTop = 0;
}
const acts = {
  async registry(id) {
    const v = (await send("registry",undefined,"GET"))[id] || {};
    panel("Capabilities and permissions", `<h3>${esc(module(id).name)}</h3><p>List what this module accepts, separated by commas. Only checked senders can discover these capabilities and send text. Messages expire after 15 minutes or on restart. The receiving module must poll its inbox.</p>
    <div class="field"><label for="offers">Capabilities</label><input id="offers" placeholder="godot.scene, godot.playtest" value="${esc((v.offers || []).join(", "))}"></div>
    <h3>Allow messages from</h3>${S.modules.filter(x=>x.id!==id).map(x=>`<p><label><input type="checkbox" name="allowSender" value="${esc(x.id)}" ${v.from?.includes(x.id) ? "checked":""}> ${esc(x.name)}</label></p>`).join("")}
    ${btn("saveRegistry","Save permissions",id,"go")}`);
  },
  async saveRegistry(id) {
    const offers = [...new Set($("offers").value.split(",").map(t=>t.trim()).filter(Boolean))];
    const from = [...document.querySelectorAll("#workspace input[name=allowSender]:checked")].map(x=>x.value);
    await send("registry",{id,offers,from}); $("workspace").close(); toast("Permissions saved.");
  },
  async engineChoice(id) {
    const m = S.models.find(x => x.id === id);
    const builds = m.kind === "strata" ? [{id:"strata", name:"Strata"}] : S.builds.filter(b => b.installed && b.id && (m.kind === "pack" ? b.main : !b.main));
    panel("Choose engine", `<h3>${esc(m.name)}</h3><p>Automatic can try a different file when startup fails. Pinning keeps this file on the selected engine. GGUF uses llama.cpp. Basalt packs require a compatible pack engine.</p>
    <div class="field"><select id="engineSelect" aria-label="Engine"><option value="">Automatic</option>${builds.map(b => `<option value="${esc(b.id)}" ${m.pin === b.id ? "selected" : ""}>${esc(b.name)}</option>`).join("")}</select></div>
    <p>${m.state ? "Stop the model before changing engines." : ""}</p>${btn("pinEngine","Save",id,"go",m.state ? "disabled":"")} ${btn("checks","View startup checks")}`);
  },
  async pinEngine(id) {
    await send("engine",{model:id,build:$("engineSelect").value});
    $("workspace").close(); toast("Engine selection saved.");
  },
  async checks() {
    const rows = (await send("checks",undefined,"GET")) || [];
    panel("Startup checks", "<p>Recent pack and Strata checks from this session. Previously verified files may skip the check. Only the first 1,000 characters of the final answer are shown here.</p>" + (rows.reverse().map(a => `<section class="sheet pad"><b>${esc(a.Engine)} · ${esc(a.Model)} · ${esc(a.Result)}</b><p>${a.Words} words · attempt ${a.Attempt} · expected ${esc(a.Expected)}</p><pre>${esc(a.Answer || "No final answer")}</pre></section>`).join("") || "<p>No checks recorded yet.</p>"));
  },
  dismissPanel() { $("workspace").close(); },
  async report() {
    const a = await send("report");
    panel("Report a problem", `<pre class="detail" id="safeSummary">${esc(a.summary)}</pre>
      <p>Save a local ZIP with hardware, engine versions, model sizes, startup checks and event categories. No chats, project notes, keys or raw logs are attached. Review the ZIP before sharing it.</p>
      <div class="acts">${btn("copySummary","Copy summary")}${btn("saveReport","Save report","","go")}${btn("showLogs","Open logs")}${btn("checks","Startup checks")}</div><p id="savedPath"></p>`);
  },
  async copySummary() { await navigator.clipboard.writeText($("safeSummary").textContent); $("panelStatus").textContent = "Summary copied."; },
  async saveReport() {
    const a = await send("report?save=1");
    $("savedPath").innerHTML = `Saved to ${esc(a.file)} ${btn("showLogs","Open reports","reports")}`;
  },
  async showLogs(id) { await send("report/folder" + (id === "reports" ? "?reports=1" : "")); },
  tab: go,
  async unfitclear(id) { await send("unfit/clear", { model: id }); toast("Saya tries it again next time."); },
  async copydetails() { await navigator.clipboard.writeText(supportText()); toast("The details are copied."); },
  async copyfix() { await navigator.clipboard.writeText(fixes[blocker()?.fix]?.command || ""); toast("Copied."); },
  async useprocessor() {
    const k = blocker();
    if (!(await sure("Use the processor instead?", `Answers come many times more slowly than on the ${k?.name || "graphics card"}, and the download is just as large. You can fix the card later and set Saya up again.`, "Use the processor"))) return;
    useProcessor = true;
    remember("use-processor", "1");
    drawn = "";
    draw();
  },
  closenews() { told.added = false; told.updated = null; draw(); },
  async copyanswer(i) { await navigator.clipboard.writeText(talk[Number(i)]?.text || ""); toast("Copied."); },
  newchat() { if (talking) return; talk.length = 0; drawTalk(); $("t-text").focus(); },
  skip() { $("page").focus(); },
  toldclosing() { remember("told-closing", "1"); draw(); },
  log() { open.has("log") ? open.delete("log") : open.add("log"); draw(); },
  folder: () => send("folder"),
  view(id) { view = id; draw(); },
  async begin() {
    const x = S.catalog.find((y) => y.id === picked);
    plan = { engine: S.builds.reduce((n, b) => n + (b.installed ? 0 : b.size), 0), model: x?.offer.download || 0 };
    remember("plan", JSON.stringify(plan));
    await send("begin", { entry: picked });
  },
  async engineonly() { await send("begin", {}); toast("Setting up the engine."); },
  canceljob: (id) => send(path("jobs", id, "cancel")),
  async get(id) { const [entry, variant] = id.split("|"); await send("get", { entry, variant }); toast("The download has started."); scrollTo(0, 0); },
  load: (id) => send(path("models", id, "load")),
  unload: (id) => send(path("models", id, "unload")),
  async tune(id) { await send(path("models", id, "tune")); toast("Tuning has started. It takes a few minutes."); scrollTo(0, 0); },
  stoptune: () => send("tuning/cancel"),
  async pendingyes() { await send("pending", { yes: true }); toast("The download has started."); },
  pendingno: () => send("pending", { yes: false }),
  async oldremove() { await send("oldcopy", { remove: true }); toast("The earlier Saya is removed."); },
  async oldkeep() { await send("oldcopy", { remove: false }); },
  async engineupdate(id) { await send("engines/update", { id }); toast("Saya gets the newer engine and tests it."); scrollTo(0, 0); },
  async engineundo(id) { await send("engines/undo", { id }); toast("The other version is in use."); },
  async enginecheck() { await send("engines/check"); const n = S.engines.filter((x) => x.newer && !x.refused).length; toast(n ? "There is something newer." : "Saya has looked. Anything newer shows up here."); },
  async default(id) { await send("settings", { ...S.settings, default: id }); toast("This is now the default model."); },
  async rescan() { await send("rescan"); toast("The list is up to date."); },
  endlease: (id) => send(path("leases", id, "end")),
  connect: (id) => send(path("modules", id, "connect")),
  disconnect: (id) => send(path("modules", id, "disconnect")),
  async key(id) {
    if (module(id).has_key && !(await sure("Make a new key?", "The old key stops working at once.", "Make a new key"))) return;
    shownKey[id] = (await send(path("modules", id, "key"))).key;
    draw();
  },
  async copy(id) { await navigator.clipboard.writeText(shownKey[id]); toast("Copied."); },
  async dropmodule(id) {
    if (!(await sure(`Remove ${module(id).name}?`, "Its tab, settings and key are deleted. The program itself is not touched.", "Remove"))) return;
    await send(path("modules", id), undefined, "DELETE");
    go("saya");
  },
  async dropserver(id) { await send(path("servers", id), undefined, "DELETE"); drawn = ""; },
  hush: () => talking?.abort(),
  async quit() {
    if (!(await sure("Quit Saya?", "Running models and the modules that Saya started are stopped too.", "Quit Saya"))) return;
    live.close();
    await send("quit");
    $("page").innerHTML = "<h1>Saya has stopped</h1><p class='soft'>You can close this window. Open Saya again from your applications menu.</p>";
    $("side").innerHTML = "";
    S = null;
  },
};
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-act]");
  if (!b || b.disabled || (document.body.classList.contains("gone") && b.dataset.act !== "skip")) return;
  if (b.tagName === "BUTTON") e.preventDefault();
  fail(null);
  try { await acts[b.dataset.act](b.dataset.id); } catch (x) { if ($("workspace")?.open) { $("panelStatus").textContent = x.message; $("panelStatus").scrollIntoView({block:"nearest"}); return; } fail({ act: b.dataset.act, id: b.dataset.id, text: x.message }); }
});
document.addEventListener("change", (e) => { if (["settings", "updates"].includes(e.target.form?.dataset.form)) e.target.form.requestSubmit(); });
document.addEventListener("change", (e) => { if (e.target.name === "first") { picked = e.target.value; draw(); } });
document.addEventListener("toggle", (e) => { const k = e.target.dataset?.fold; if (k) open[e.target.open ? "add" : "delete"](k); }, true);
document.addEventListener("keydown", (e) => { if (e.target.id === "t-text" && e.key === "Enter" && !e.shiftKey) { e.preventDefault(); e.target.form.requestSubmit(); } });
// A change of goal or conversation length starts the running models again.
const restarts = () => S.models.some((m) => m.state === "ready" && !m.server);
const saved = (again) => (again ? "Saved. The running model starts again with the new setting, which takes a moment." : "Saved.");
const val = (id) => $(id).value.trim();
const mib = (id) => Math.round((Number($(id).value) || 0) * 1024);
const forms = {
  async talk() { const t = val("t-text"); if (!t || talking) return; $("t-text").value = ""; await say(t); },
  async settings(f) {
    const goal = f.elements.goal.value, again = goal !== S.settings.goal && restarts();
    $("s-saved").textContent = "";
    await send("settings", { ...S.settings, goal, auto_tune: $("s-tune").checked, keep_running: $("s-keep").checked });
    $("s-saved").textContent = saved(again);
  },
  async updates() { await send("settings", { ...S.settings, engine_updates: val("s-updates") }); toast("Saved."); },
  async settings2() {
    const context = Number(val("s-context")) || 0, again = context !== S.settings.context && restarts();
    $("s-saved2").textContent = "";
    await send("settings", { ...S.settings, sleep_after: Number(val("s-sleep")) || 0, context, folders: val("s-folders").split("\n").filter((x) => x.trim()) });
    $("s-saved2").textContent = saved(again);
  },
  async server() { await send("servers", { name: val("v-name"), command: val("v-command"), health: val("v-health"), vram: mib("v-vram"), ram: mib("v-ram") }); toast("Added. You find it on the Models page."); drawn = ""; open.delete("server"); },
  async module(f) {
    const id = f.dataset.id, old = module(id) || {};
    const r = await send("modules", { ...old, link: undefined, id, name: val("m-name"), role: val("m-role"), command: val("m-command"), folder: val("m-folder"), url: val("m-url"), vram: mib("m-vram"), ram: mib("m-ram"), priority: Number(val("m-priority")), model: val("m-model"), env: val("m-env").split(/[\s,]+/).filter(Boolean) });
    toast(id ? "Saved." : "Added.");
    if (!id) { S = await (await fetch("/api/state", { headers: head })).json(); plainNames(); go(r.id); }
  },
};
document.addEventListener("submit", async (e) => {
  const kind = e.target.dataset.form;
  if (!kind) return;
  e.preventDefault();
  if (document.body.classList.contains("gone")) return;
  fail(null);
  try { await forms[kind](e.target); } catch (x) { fail({ form: kind, id: e.target.dataset.id || "", text: x.message }); }
});
addEventListener("hashchange", () => { const to = location.hash.slice(1) || "saya"; if (to !== tab) go(to); });

const live = new EventSource("/api/live?t=" + encodeURIComponent(token)); // EventSource cannot send the header
// Models that Saya knows are shown under their plain names.
function plainNames() {
  for (const x of S.catalog) {
    const mine = x.variants.filter((v) => v.have);
    for (const v of mine) {
      const m = S.models.find((y) => y.id === v.have);
      if (m) m.name = x.name + (mine.length > 1 ? ` (${v.name})` : "");
    }
  }
}
// While Saya does not answer, the page's controls rest, because none of them could work.
live.onmessage = (e) => { S = JSON.parse(e.data); plainNames(); document.body.classList.remove("gone"); draw(); put("lost", ""); };
// A stream that Saya refused, because another Saya started or another window
// took over, does not come back; one that only broke off tries again by itself.
live.onerror = () => {
  document.body.classList.add("gone");
  if (live.readyState === EventSource.CLOSED) {
    put("lost", '<div class="lost" role="alert">This window lost Saya. Close it and open Saya again.</div>');
    globalThis.webkit?.messageHandlers?.saya?.postMessage("lost"); // Saya's own window then opens itself again
  } else {
    put("lost", '<div class="lost" role="alert">Saya does not answer. If it has stopped, open Saya from your applications menu to start it again.</div>');
  }
};
