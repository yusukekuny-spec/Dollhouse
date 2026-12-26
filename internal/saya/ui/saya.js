"use strict";
// Saya's window. The page is drawn from one snapshot that the engine sends
// whenever something changes. Forms are drawn once, so typing is never lost.

let S = null; // the last snapshot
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
const speed = (n) => (n >= 100 ? Math.round(n) : n.toFixed(1));
const goals = {
  balanced: ["Balanced", "Good for most work. Two conversations at once."],
  fast: ["Fastest single answer", "One conversation at a time, shorter texts."],
  long: ["Long texts", "Reads very long documents, one at a time."],
  many: ["Many at once", "Up to eight modules can ask at the same moment."],
};

async function send(path, body, method = "POST") {
  const r = await fetch("/api/" + path, { method, headers: { "X-Saya": "1", "Content-Type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) });
  const a = await r.json().catch(() => ({}));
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
  const lamp = (c) => `<span class="dot ${c}"></span>`;
  const one = (id, mark, name, role, light, color, cls = "") =>
    `<button class="tab ${cls}" data-act="tab" data-id="${esc(id)}" style="--c:${esc(color)}" ${tab === id ? 'aria-current="page"' : ""}>${mark}<span><b>${esc(name)}</b><small>${esc(role)}</small></span>${light}</button>`;
  const mine = S.jobs.length || S.tuning || loaded().some((m) => m.state === "loading") ? "busy" : loaded().length ? "on" : "";
  let h = one("saya", '<img src="icon.svg" alt="">', "Saya", "The engine", lamp(mine), "var(--saya)", "main") + '<div class="group">Modules</div>';
  for (const m of S.modules) {
    const light = { connected: "on", connecting: "busy", problem: "bad" }[m.link.state] || (active(m) ? "on" : "");
    h += one(m.id, `<span class="mark">${esc(m.name[0].toUpperCase())}</span>`, m.name, m.role, lamp(light), m.color);
  }
  h += one("new", '<span class="mark">+</span>', "Add a module", "", "", "", "add");
  put("side", h);
}
// A module that the user starts by themselves counts as active for a minute after it was heard.
const active = (m) => m.link.active > 0 || Date.now() - new Date(m.link.seen) < 60000;

// --- pages

function draw() {
  if (!S) return;
  drawSide();
  const m = module(tab);
  if (tab !== "saya" && tab !== "new" && !m) tab = "saya";
  const page = tab === "saya" ? (S.ready || S.models.length ? "saya/" + view : "first") : tab;
  if (page !== drawn) {
    drawn = page;
    $("page").innerHTML = '<div id="lost"></div>' + (page === "first" ? firstFrame() : tab === "saya" ? sayaFrame() : tab === "new" ? newFrame() : moduleFrame(m));
    document.title = (tab === "saya" ? "" : (m?.name || "New module") + " · ") + "Saya";
  }
  if (page === "first") fillFirst();
  else if (tab === "saya") fillSaya();
  else if (m) fillModule(m);
}

// --- first setup

function firstFrame() {
  return `<header class="top"><div><h1>Welcome to Saya</h1><p>Saya runs AI models on this computer, makes them as fast as it can, and shares the memory between your modules. One button sets everything up.</p></div></header>
  <div class="sheet pad"><ol class="steps"><li><div id="f-computer"></div></li><li><div id="f-engine"></div></li><li><div id="f-model"></div></li></ol><div id="f-go"></div></div>
  <section style="margin-top:28px"><div id="activity"></div></section>`;
}
function fillFirst() {
  const c = S.computer, main = S.builds.find((b) => b.main), extra = S.builds.filter((b) => !b.main);
  put("f-computer", `<h2>Your computer</h2><p class="soft">${c.cards.filter((k) => !k.problem).map((k) => `${esc(k.name)} with ${gb(k.total)}`).join(", ") || "No graphics card that Saya can use"}. ${gb(c.memory)} of system memory. ${size(c.disk_free)} free on the drive.</p>${warnings()}`);
  put("f-engine", `<h2>The engine</h2>${main.id ? `<p class="soft">${esc(main.name)}, the fastest one for your card${extra.length ? ", and llama.cpp as the last resort" : ""}.</p>${main.id === "caldera" ? '<p class="soft small">Caldera is built on your computer from its source. That takes between a few minutes and an hour, depending on your processor.</p>' : ""}` : `<p class="soft">llama.cpp. ${esc(main.why)}</p>`}`);
  picked ??= S.catalog[0]?.id;
  put("f-model", `<h2>Your first model</h2><p class="soft">Saya picks the best size for your card. You can add others later.</p><div class="pick">${S.catalog.map((x) => `<label><input type="radio" name="first" value="${esc(x.id)}" ${picked === x.id ? "checked" : ""}><b>${esc(x.name)}</b> <span class="soft">by ${esc(x.maker)}</span><p class="small soft" style="margin-top:6px">${esc(x.about)}</p><p class="small" style="margin-top:8px">${offer(x)}</p></label>`).join("")}</div>`);
  const need = S.builds.reduce((n, b) => n + (b.installed ? 0 : b.size), 0), x = S.catalog.find((y) => y.id === picked);
  put("f-go", S.jobs.length ? jobs() : `<div class="acts">${btn("begin", "Set everything up", picked, "go big")}<span class="soft num">${size(need + (x?.offer.download || 0))} to download</span></div><p class="small soft" style="margin-top:12px">Already have model files? ${btn("engineonly", "Set up only the engine")}</p>`);
  put("activity", S.events.length ? "<h2>What happened</h2>" + events(6) : "");
}
const engineLabel = { basalt: "Basalt", caldera: "Caldera", strata: "Strata", llama: "llama.cpp" };
const offer = (x) => (x.offer.variant ? `<b>${esc(x.offer.variant)}</b> on ${engineLabel[x.offer.engine]}, <span class="num">${size(x.offer.download)}</span>` : esc(x.offer.why));
const warnings = () => [...S.warnings, ...S.computer.cards.filter((c) => c.problem).map((c) => c.name + ": " + c.problem)].map((w) => `<p class="small" style="color:var(--bad);margin-top:6px">${esc(w)}</p>`).join("");
const jobs = () =>
  S.jobs.map((j) => `<div><div class="row"><b>${esc(j.title)}</b>${btn("canceljob", "Stop", j.id)}</div><progress ${j.total ? `max="${j.total}" value="${j.done}"` : ""} aria-label="${esc(j.title)}"></progress><p class="small soft num">${j.step ? esc(j.step) + (j.total ? ". " : "") : ""}${j.total ? `${size(j.done)} of ${size(j.total)}` : ""}${j.speed && j.done < j.total ? `, ${(j.speed / 1e6).toFixed(0)} MB per second, ${left((j.total - j.done) / j.speed)}` : ""}</p></div>`).join('<div style="height:16px"></div>');
const left = (s) => (s < 90 ? "about a minute left" : s < 5400 ? Math.round(s / 60) + " minutes left" : (s / 3600).toFixed(1) + " hours left");

// --- Saya

const views = { overview: "Overview", models: "Models", talk: "Try it", settings: "Settings" };
function sayaFrame() {
  const body = {
    overview: `<div id="busy"></div><section><h2>Memory</h2><p>Who is using the computer's memory right now. Saya makes room when a module needs it.</p><div class="sheet pad" id="memory"></div></section>
      <section><h2>Models in use</h2><p>A model is loaded when a module asks for it. You can also load one yourself on the Models page.</p><div id="inuse"></div></section>
      <section><h2>Modules</h2><p>What each module has asked for since Saya started.</p><div class="sheet pad wide" id="who"></div></section>
      <section><h2>Activity</h2><div class="sheet pad" id="activity"></div></section>`,
    models: `<div id="busy"></div><section><h2>On this computer</h2><p>Tuning measures different settings on your hardware and keeps the fastest ones. Saya does it by itself when nothing else is running.</p><div id="mine"></div></section>
      <section><h2>Get a model</h2><p>Models Saya knows well. The size marked for you is the best one for your card.</p><div class="sheet rows" id="catalog"></div></section>
      <section><h2>Use your own files</h2><p class="path">Put GGUF files or .basalt packs into <b>${esc(S.folder)}/models</b>, or add their folder in Settings.</p>${btn("rescan", "Look again")}</section>`,
    talk: `<section><h2>Try it</h2><p>A quick test of the model and its speed. Nothing you write here is kept.</p><div class="field" style="max-width:420px;margin-bottom:20px"><label for="t-model">Model</label><select id="t-model"></select></div><div class="talk" id="said"></div>
      <form class="write" data-form="talk"><textarea id="t-text" aria-label="Your message" placeholder="Write a message"></textarea><span id="t-send"></span></form></section>`,
    settings: settingsFrame(),
  }[view];
  return `<header class="top" id="head"></header><div class="views" role="tablist">${Object.entries(views).map(([k, v]) => `<button role="tab" aria-selected="${k === view}" data-act="view" data-id="${k}">${v}</button>`).join("")}</div>${body}`;
}
function fillSaya() {
  const on = loaded(), ready = on.filter((m) => m.state !== "loading"), wait = on.find((m) => m.state === "loading");
  const say = S.tuning ? `Tuning ${esc(S.tuning.name)}. Requests ${S.tuning.auto ? "stop it and are answered first" : "wait until it is done"}.` : wait ? `Loading ${esc(wait.name)}.` : ready.length ? `Ready. ${ready.map((m) => esc(m.name) + (m.engine ? " is loaded on " + esc(m.engine) : " is running")).join(", ")}.` : S.models.some((m) => !m.error) ? "Ready. No model is loaded; the first request loads one." : "The engine is ready. Get a model next.";
  put("head", `<div><h1>Saya</h1><p>${say}</p></div><div class="acts">${!on.length && S.models.some((m) => !m.error) ? btn("load", "Load a model", best(), "go") : !S.models.length ? btn("view", "Get a model", "models", "go") : ""}${btn("quit", "Stop Saya")}</div>`);
  put("busy", (S.jobs.length ? `<section class="sheet pad">${jobs()}</section>` : "") + missing() + tuning());
  if (view === "overview") {
    put("memory", memory());
    put("inuse", on.length ? `<div class="sheet rows">${on.map((m) => modelRow(m)).join("")}</div>` : '<p class="soft">None right now.</p>');
    put("who", `<table><tr><th>Module</th><th>State</th><th class="right">Requests</th><th class="right">Tokens written</th><th>Turn</th></tr>${S.modules.map((m) => `<tr><td><a href="#${esc(m.id)}" style="color:inherit">${esc(m.name)}</a></td><td>${state(m)}</td><td class="right num">${count(m.link.requests)}</td><td class="right num">${count(m.link.tokens)}</td><td>${["", "After others", "Normal", "Gets more turns"][m.priority]}</td></tr>`).join("")}</table>`);
    put("activity", S.events.length ? events(12) : '<p class="soft">Nothing yet.</p>');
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
function tuning() {
  const t = S.tuning;
  if (!t) return "";
  return `<section class="sheet pad"><div class="row"><h3>Tuning ${esc(t.name)}</h3>${btn("stoptune", "Stop")}</div><progress ${t.planned ? `max="${t.planned}" value="${t.trials.length}"` : ""} aria-label="Tuning"></progress><p class="soft">${esc(t.step)}${t.planned ? `, step ${Math.min(t.trials.length + 1, t.planned)} of ${t.planned}` : ""}</p>${t.trials.length ? trials(t.trials) : ""}</section>`;
}
const trials = (list) => `<div class="wide"><table style="margin-top:12px"><tr><th>What was tried</th><th class="right">Reads, tokens/s</th><th class="right">Writes, tokens/s</th><th class="right">Whole job</th><th></th></tr>${list.map((x, i) => `<tr><td>${esc(x.label)}${x.note ? `<div class="small soft">${esc(x.note)}</div>` : ""}</td><td class="right num">${x.speed.read ? speed(x.speed.read) : ""}</td><td class="right num">${x.speed.write ? speed(x.speed.write) : ""}</td><td class="right num">${i && x.speed.write ? (x.gain >= 0 ? "+" : "−") + Math.abs(x.gain * 100).toFixed(0) + "%" : ""}</td><td>${x.kept ? '<span class="tag good">Kept</span>' : ""}</td></tr>`).join("")}</table></div>`;

function memory() {
  const bar = (name, total, parts, note = "") => {
    const used = parts.reduce((n, p) => n + p[1], 0);
    return `<div class="mem"><div class="row"><b>${esc(name)}</b><span class="num soft">${gb(Math.max(0, total - used))} free of ${gb(total)}</span></div><div class="bar" role="img" aria-label="${esc(parts.map((p) => p[0] + " " + gb(p[1])).join(", "))}">${parts.filter((p) => p[1] > 0).map((p) => `<i style="--c:${esc(p[2])};width:${(100 * p[1]) / total}%" title="${esc(p[0])}: ${gb(p[1])}"></i>`).join("")}</div><div class="keys num">${parts.filter((p) => p[1] > 0).map((p) => `<span style="--c:${esc(p[2])}">${esc(p[0])} ${gb(p[1])}</span>`).join("")}</div>${note}</div>`;
  };
  // What a module was promised but has not taken yet still counts as its own.
  const leases = (card, kind) => S.leases.filter((l) => (kind === "ram" || l.card === card) && l[kind]).map((l) => { const m = module(l.module); return [m?.name || "You", l[kind], m?.color || "#7a7f94"]; });
  const row = (name, total, used, models, promised) => {
    const p = promised.reduce((n, x) => n + x[1], 0);
    return bar(name, total, [["Models", Math.min(models, total), "var(--saya)"], ...promised, ["Other programs", Math.max(0, used - models - p), "var(--other)"]]);
  };
  const c = S.computer;
  const cards = c.cards.map((k) => (k.problem ? "" : row(k.name, k.total, k.total - k.free, k.models, leases(k.place, "vram")))).join("");
  const held = S.leases.length ? `<div class="acts" style="margin-top:18px">${S.leases.map((l) => btn("endlease", `Take back ${gb(l.vram + l.ram)} from ${module(l.module)?.name || "you"}`, l.id)).join("")}</div>` : "";
  return cards + row("System memory", c.memory, c.memory - c.available, c.models, leases(0, "ram")) + held;
}

function modelRow(m, all) {
  const tags = [];
  if (m.engine && !m.error) tags.push(`<span class="tag ${m.kind === "pack" || m.kind === "strata" ? "first" : ""}">${esc(m.engine)}</span>`);
  if (m.state === "ready") tags.push(`<span class="tag good">${m.busy > 0 ? "Answering" + (m.waiting ? `, ${m.waiting} waiting` : "") : "Loaded"}</span>`);
  if (m.state === "loading") tags.push('<span class="tag">Loading</span>');
  if (m.state === "leaving") tags.push('<span class="tag">Unloading</span>');
  if (m.error) tags.push('<span class="tag bad">Cannot be used</span>');
  if (m.id === S.settings.default) tags.push('<span class="tag">Default</span>');
  const bits = [];
  if (m.error) bits.push(esc(m.error));
  else if (m.kind === "program") bits.push("Another AI program that Saya starts");
  else bits.push(size(m.info.size), m.images ? "sees pictures" : "", m.tuned && m.tuned.after.write ? `tuned: writes ${speed(m.tuned.after.write)} tokens/s` : m.kind === "strata" ? "Strata picks its settings" : "not tuned yet");
  if (m.state === "ready") bits.push(`${gb(m.on_cards)} on the card, ${gb(m.host)} in system memory`);
  if (m.speed.write) bits.push(`last answer ${speed(m.speed.write)} tokens/s`);
  if (m.squeezed) bits.push("has less memory than it could use");
  let acts = "";
  if (!m.error) {
    acts += m.state === "ready" ? btn("unload", "Unload", m.id) : btn("load", "Load", m.id, "go", m.state || S.tuning ? "disabled" : "");
    if (all && m.kind !== "program" && m.kind !== "strata" && !m.info.embedding) acts += btn("tune", m.tuned ? "Tune again" : "Tune now", m.id, "", S.tuning ? "disabled" : "");
    if (all && m.id !== S.settings.default) acts += btn("default", "Make default", m.id);
  }
  let more = "";
  if (all && m.tuned?.trials?.length) {
    const r = m.tuned;
    more = `<div style="flex-basis:100%">${fold("tuned-" + m.id, "What tuning found", `<p class="soft">Before: ${speed(r.before.write)} tokens/s. After: ${speed(r.after.write)} tokens/s. ${esc(r.checks)}. ${esc(goals[r.goal]?.[0])}, ${new Date(r.at).toLocaleString()}.</p>` + trials(r.trials))}</div>`;
  }
  return `<div class="row"><div class="grow"><div class="name"><h3 class="path">${esc(m.name)}</h3>${tags.join("")}</div><p class="small soft num">${bits.filter(Boolean).join(" · ")}</p></div><div class="acts">${acts}</div>${more}</div>`;
}
function catalogRow(x) {
  const have = (v) => S.models.find((m) => m.id === v.have);
  const mine = x.variants.find((v) => v.name === x.offer.variant), busy = job("get-" + x.id);
  const table = `<div class="wide"><table><tr><th>Size</th><th>Engine</th><th class="right">Download</th><th></th></tr>${x.variants.map((v) => `<tr><td>${esc(v.name)} ${v === mine ? '<span class="tag first">Best for you</span>' : ""}</td><td>${esc(v.engine)}</td><td class="right num">${size(v.download)}</td><td class="right">${have(v) ? '<span class="tag good">Here</span>' : btn("get", "Get", x.id + "|" + v.name, "", busy ? "disabled" : "")}</td></tr>`).join("")}</table></div>`;
  return `<div class="row"><div class="grow"><h3>${esc(x.name)} <span class="soft" style="font-weight:400">by ${esc(x.maker)}, ${esc(x.licence)}</span></h3><p class="small soft" style="max-width:66ch">${esc(x.about)}</p><p class="small" style="margin-top:6px">For you: ${offer(x)}. <span class="soft">${x.offer.variant ? esc(x.offer.why) : ""}</span></p></div>${mine ? (have(mine) ? '<span class="tag good">Here</span>' : btn("get", "Get", x.id + "|" + mine.name, "go", busy ? "disabled" : "")) : ""}<div style="flex-basis:100%">${fold("sizes-" + x.id, "All sizes", table)}</div></div>`;
}
const events = (n) => `<ul class="log">${S.events.slice(-n).reverse().map((e) => `<li class="${e.kind}"><span class="soft small num">${new Date(e.at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })}</span><span>${esc(e.text)}</span></li>`).join("")}</ul>`;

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
  put("said", talk.map((t) => `<div class="said ${t.me ? "me" : ""}">${t.thought && !t.text ? `<span class="soft">Thinking: ${esc(t.thought.slice(-300))}</span>` : ""}${esc(t.text)}${t.note ? `<span class="soft num">${esc(t.note)}</span>` : ""}</div>`).join(""));
}
async function say(text) {
  talk.push({ me: true, text });
  const a = { text: "", thought: "", note: "Waiting for the model" };
  talk.push(a);
  talking = new AbortController();
  fillTalk();
  try {
    const messages = talk.filter((t) => t !== a && t.text).map((t) => ({ role: t.me ? "user" : "assistant", content: t.text }));
    const r = await fetch("/api/chat", { method: "POST", signal: talking.signal, headers: { "X-Saya": "1", "Content-Type": "application/json" }, body: JSON.stringify({ model: $("t-model").value, messages, stream: true, stream_options: { include_usage: true } }) });
    if (!r.ok) throw new Error((await r.json()).error.message);
    a.note = "";
    const read = r.body.pipeThrough(new TextDecoderStream()).getReader();
    let rest = "";
    for (;;) {
      const { value, done } = await read.read();
      if (done) break;
      const lines = (rest + value).split("\n");
      rest = lines.pop();
      for (const l of lines) {
        if (!l.startsWith("data: ") || l === "data: [DONE]") continue;
        const d = JSON.parse(l.slice(6)), x = d.choices?.[0]?.delta || {};
        a.text += x.content || "";
        a.thought += x.reasoning_content || x.reasoning || "";
        if (d.timings?.predicted_per_second) a.note = `${speed(d.timings.predicted_per_second)} tokens per second, read ${speed(d.timings.prompt_per_second || 0)} per second`;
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
  return `<section><h2>How Saya should work</h2><p>Saya tunes itself for what you pick here.</p><form class="form" data-form="settings">
    <div class="field"><span class="label">What matters most</span><div class="pick">${Object.entries(goals).map(([k, v]) => `<label><input type="radio" name="goal" value="${k}" ${s.goal === k ? "checked" : ""}><b>${v[0]}</b><p class="small soft">${v[1]}</p></label>`).join("")}</div></div>
    ${check("s-tune", s.auto_tune, "Tune new models by itself", "When nothing else is running. Any request stops it at once.")}
    ${check("s-keep", s.keep_running, "Keep a model running when a module takes memory", "It is loaded again with less graphics memory, so it is slower but still answers.")}
    <div class="two"><div class="field"><label for="s-sleep">Unload unused models</label><div class="hint">After this many minutes. 0 keeps them loaded.</div><input type="number" id="s-sleep" min="0" max="1440" value="${s.sleep_after}"></div>
    <div class="field"><label for="s-context">Longest conversation</label><div class="hint">In tokens. 0 lets Saya decide.</div><input type="number" id="s-context" min="0" max="1048576" value="${s.context}"></div></div>
    <div class="field"><label for="s-folders">More folders with models</label><div class="hint">One on each line.</div><textarea id="s-folders" rows="2">${esc(s.folders.join("\n"))}</textarea></div>
    <div>${'<button class="b go">Save</button>'}</div></form></section>
    <section><h2>Engines</h2><p>Saya uses the first one that can run a model on your card.</p><div class="sheet rows" id="engines"></div></section>
    <section><h2>Other AI programs</h2><p>Saya can also start and stop another AI program, such as an image generator, and share the memory with it. It must have an address that works like OpenAI's.</p>
    <div id="servers">${S.models.filter((m) => m.server).map((m) => `<div class="row" style="margin-bottom:8px"><b>${esc(m.name)}</b>${btn("dropserver", "Remove", m.id)}</div>`).join("")}</div>
    ${fold("server", "Add a program", `<form class="form" data-form="server"><div class="field"><label for="v-name">Name</label><input type="text" id="v-name" required></div><div class="field"><label for="v-command">Command that starts it</label><div class="hint">Write {port} where the port number belongs.</div><input type="text" id="v-command" placeholder="/home/me/tool/run.sh --port {port}" required></div><div class="field"><label for="v-health">Page that answers when it is ready</label><input type="text" id="v-health" value="/health"></div><div class="two"><div class="field"><label for="v-vram">Graphics memory, GB</label><input type="number" id="v-vram" min="0" step="0.5" value="0"></div><div class="field"><label for="v-ram">System memory, GB</label><input type="number" id="v-ram" min="0" step="0.5" value="0"></div></div><div><button class="b go">Add</button></div></form>`)}</section>
    <section><h2>About</h2><dl class="facts"><dt>Version</dt><dd>${esc(S.version)}</dd><dt>Address for modules</dt><dd class="path">${esc(S.address)}/v1</dd><dt>Folder</dt><dd class="path">${esc(S.folder)}</dd></dl></section>`;
}
const engines = () => S.builds.map((b) => `<div class="row"><div class="grow"><div class="name"><h3>${esc(b.name)}</h3>${b.installed ? '<span class="tag good">Set up</span>' : b.id ? '<span class="tag">Not set up</span>' : '<span class="tag">Does not fit</span>'}${b.main ? '<span class="tag first">Used first</span>' : ""}</div><p class="small soft">${esc(b.why || (b.main ? "The fastest engine for your card." : "Last resort, and for GGUF files."))}</p></div>${b.id && !b.installed && !job("setup") ? btn("engineonly", b.why ? "Try again" : "Set up", b.id) : ""}</div>`).join("");

// --- modules

const state = (m) => ({ connected: '<span class="tag good">Connected</span>', connecting: '<span class="tag">Connecting</span>', problem: '<span class="tag bad">Problem</span>' })[m.link.state] || (active(m) ? '<span class="tag good">Active</span>' : '<span class="tag">Not connected</span>');
function moduleForm(m) {
  return `<form class="form" data-form="module" data-id="${esc(m.id || "")}">
    <div class="two"><div class="field"><label for="m-name">Name</label><input type="text" id="m-name" value="${esc(m.name)}" required></div><div class="field"><label for="m-role">What it is for</label><input type="text" id="m-role" value="${esc(m.role)}"></div></div>
    <div class="field"><label for="m-command">Command that starts it</label><div class="hint">Saya runs this when you press Connect, and hands it the address and a key. Leave it empty if you start the module yourself.</div><input type="text" id="m-command" value="${esc(m.command)}" placeholder="python3 main.py"></div>
    <div class="two"><div class="field"><label for="m-folder">Folder it runs in</label><input type="text" id="m-folder" value="${esc(m.folder)}" placeholder="~/projects/${esc((m.name || "module").toLowerCase())}"></div><div class="field"><label for="m-url">Address it answers on</label><input type="text" id="m-url" value="${esc(m.url)}" placeholder="http://127.0.0.1:9000"></div></div>
    <div class="two"><div class="field"><label for="m-vram">Graphics memory it needs, GB</label><div class="hint">Kept free while it is connected.</div><input type="number" id="m-vram" min="0" step="0.5" value="${(m.vram || 0) / 1024}"></div><div class="field"><label for="m-ram">System memory it needs, GB</label><div class="hint">Kept free while it is connected.</div><input type="number" id="m-ram" min="0" step="0.5" value="${(m.ram || 0) / 1024}"></div></div>
    <div class="two"><div class="field"><label for="m-priority">Whose turn it is</label><div class="hint">When several modules wait for the same model.</div><select id="m-priority">${[[3, "Gets more turns"], [2, "Normal"], [1, "After others"]].map(([k, v]) => `<option value="${k}" ${(m.priority || 2) === k ? "selected" : ""}>${v}</option>`).join("")}</select></div>
    <div class="field"><label for="m-model">Model it uses</label><div class="hint">When it does not ask for one itself.</div><select id="m-model"><option value="">Saya's default</option>${S.models.filter((x) => !x.error).map((x) => `<option value="${esc(x.id)}" ${x.id === m.model ? "selected" : ""}>${esc(x.name)}</option>`).join("")}</select></div></div>
    <div class="check"><input type="checkbox" id="m-directs" ${m.directs ? "checked" : ""}><label for="m-directs"><b>May direct other modules</b><br><span class="soft small">It can connect them, disconnect them and give them work. Meant for the Manager.</span></label></div>
    <div class="acts"><button class="b go">${m.id ? "Save" : "Add this module"}</button></div></form>`;
}
function newFrame() {
  return `<header class="top"><div><h1>Add a module</h1><p>A module is any program that uses Saya. It gets its own tab, its own key and a share of the memory.</p></div></header>${moduleForm({ priority: 2 })}`;
}
function moduleFrame(m) {
  return `<header class="top" id="m-head"></header><div id="m-now"></div>
    <section><h2>How ${esc(m.name)} connects</h2><p>Fill this in once. After that, Connect is all you need.</p>${moduleForm(m)}</section>
    <section><h2>If you start ${esc(m.name)} yourself</h2><p>Give the program this address and a key. Any program that can use OpenAI's API works.</p><div class="sheet pad" id="m-key"></div></section>
    <section>${btn("dropmodule", "Remove this module", m.id, "bad")}</section>`;
}
function fillModule(m) {
  const l = m.link, on = l.state === "connected" || l.state === "connecting", can = m.command || m.url;
  put("m-head", `<div><div class="name"><span class="dot" style="background:${esc(m.color)};width:14px;height:14px"></span><h1>${esc(m.name)}</h1>${state(m)}</div><p>${esc(m.about || m.role)}</p></div><div class="acts">${on ? btn("disconnect", "Disconnect", m.id) : btn("connect", "Connect", m.id, "go", can ? "" : "disabled")}</div>`);
  const held = S.leases.filter((x) => x.module === m.id);
  put("m-now", `<section class="sheet pad"><dl class="facts num">${l.problem ? `<dt>Problem</dt><dd style="color:var(--bad)">${esc(l.problem)}</dd>` : ""}<dt>Requests</dt><dd>${count(l.requests)}${l.active ? `, ${l.active} being answered` : ""}</dd><dt>Tokens written for it</dt><dd>${count(l.tokens)}</dd><dt>Memory it holds</dt><dd>${held.length ? held.map((x) => [x.vram ? gb(x.vram) + " graphics" : "", x.ram ? gb(x.ram) + " system" : ""].filter(Boolean).join(", ")).join("; ") : "None"}</dd>${can ? "" : `<dt>Next step</dt><dd>This module has no program yet. When there is one, fill in how it starts below.</dd>`}</dl></section>`);
  const key = shownKey[m.id];
  put("m-key", `<dl class="facts"><dt>Address</dt><dd class="path">${esc(S.address)}/v1</dd><dt>Key</dt><dd>${key ? `<div class="key">${esc(key)}</div><p class="small soft" style="margin-top:6px">Copy it now. It is not shown again.</p>` : m.has_key ? "Made earlier" : "None yet"}</dd></dl><div class="acts" style="margin-top:14px">${key ? btn("copy", "Copy the key", m.id, "go") : ""}${btn("key", m.has_key ? "Make a new key" : "Make a key", m.id)}</div>`);
}

// --- actions

function sure(title, text, yes) {
  const d = $("ask");
  d.innerHTML = `<h2>${esc(title)}</h2><p>${esc(text)}</p><form method="dialog" class="acts"><button class="b go" value="yes">${esc(yes)}</button><button class="b" value="no">Cancel</button></form>`;
  d.showModal();
  return new Promise((done) => d.addEventListener("close", () => done(d.returnValue === "yes"), { once: true }));
}
function go(to) {
  tab = to;
  location.hash = to;
  draw();
  $("page").focus({ preventScroll: true });
  scrollTo(0, 0);
}
const path = (kind, id, act) => `${kind}/${encodeURIComponent(id)}${act ? "/" + act : ""}`;
const acts = {
  tab: go,
  view(id) { view = id; draw(); },
  async begin() { await send("begin", { entry: picked }); },
  async engineonly() { await send("begin", {}); toast("Setting up the engine."); },
  canceljob: (id) => send(path("jobs", id, "cancel")),
  async get(id) { const [entry, variant] = id.split("|"); await send("get", { entry, variant }); toast("The download has started."); scrollTo(0, 0); },
  load: (id) => send(path("models", id, "load")),
  unload: (id) => send(path("models", id, "unload")),
  async tune(id) { await send(path("models", id, "tune")); toast("Tuning has started. It takes a few minutes."); scrollTo(0, 0); },
  stoptune: () => send("tuning/cancel"),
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
    if (!(await sure("Stop Saya?", "Loaded models and the modules that Saya started are stopped too.", "Stop Saya"))) return;
    live.close();
    await send("quit");
    $("page").innerHTML = "<h1>Saya has stopped</h1><p class='soft'>Open Saya again from your applications menu, or with the command saya.</p>";
    $("side").innerHTML = "";
    S = null;
  },
};
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-act]");
  if (!b || b.disabled) return;
  if (b.tagName === "BUTTON") e.preventDefault();
  try { await acts[b.dataset.act](b.dataset.id); } catch (x) { toast(x.message); }
});
document.addEventListener("change", (e) => { if (e.target.name === "first") { picked = e.target.value; draw(); } });
document.addEventListener("toggle", (e) => { const k = e.target.dataset?.fold; if (k) open[e.target.open ? "add" : "delete"](k); }, true);
document.addEventListener("keydown", (e) => { if (e.target.id === "t-text" && e.key === "Enter" && !e.shiftKey) { e.preventDefault(); e.target.form.requestSubmit(); } });
const val = (id) => $(id).value.trim();
const mib = (id) => Math.round((Number($(id).value) || 0) * 1024);
const forms = {
  async talk() { const t = val("t-text"); if (!t || talking) return; $("t-text").value = ""; await say(t); },
  async settings(f) {
    await send("settings", { ...S.settings, goal: f.elements.goal.value, auto_tune: $("s-tune").checked, keep_running: $("s-keep").checked, sleep_after: Number(val("s-sleep")) || 0, context: Number(val("s-context")) || 0, folders: val("s-folders").split("\n").filter((x) => x.trim()) });
    toast("Saved.");
  },
  async server() { await send("servers", { name: val("v-name"), command: val("v-command"), health: val("v-health"), vram: mib("v-vram"), ram: mib("v-ram") }); toast("Added. You find it on the Models page."); drawn = ""; open.delete("server"); },
  async module(f) {
    const id = f.dataset.id, old = module(id) || {};
    const r = await send("modules", { ...old, link: undefined, id, name: val("m-name"), role: val("m-role"), command: val("m-command"), folder: val("m-folder"), url: val("m-url"), vram: mib("m-vram"), ram: mib("m-ram"), priority: Number(val("m-priority")), model: val("m-model"), directs: $("m-directs").checked });
    toast(id ? "Saved." : "Added.");
    if (!id) { S = await (await fetch("/api/state")).json(); go(r.id); }
  },
};
document.addEventListener("submit", async (e) => {
  const kind = e.target.dataset.form;
  if (!kind) return;
  e.preventDefault();
  try { await forms[kind](e.target); } catch (x) { toast(x.message); }
});
addEventListener("hashchange", () => { const to = location.hash.slice(1) || "saya"; if (to !== tab) go(to); });

const live = new EventSource("/api/live");
live.onmessage = (e) => { S = JSON.parse(e.data); draw(); put("lost", ""); };
live.onerror = () => put("lost", '<div class="lost">Saya does not answer. This page comes back by itself when Saya runs again.</div>');
