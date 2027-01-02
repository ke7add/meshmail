"use strict";
const $ = id => document.getElementById(id);
// h builds an element. Text is always set as text, so messages cannot carry markup.
function h(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith("on")) e.addEventListener(k.slice(2), v);
    else if (k === "value" || k === "checked") e[k] = v;
    else e.setAttribute(k, v === true ? "" : v);
  }
  for (const c of kids.flat(Infinity)) if (c != null && c !== false) e.append(c);
  return e;
}
const SVG = "http://www.w3.org/2000/svg";
function s(tag, props, ...kids) {
  const e = document.createElementNS(SVG, tag);
  for (const [k, v] of Object.entries(props || {})) if (v != null) e.setAttribute(k, v);
  e.append(...kids);
  return e;
}
const mono = t => h("span", { class: "mono" }, t);
const btn = (t, f, o = {}) => h("button", { type: "button", class: "b " + (o.main ? "main" : ""), onclick: f, "aria-pressed": o.on == null ? null : String(o.on), disabled: o.disabled }, t);

let S = null, page = "dashboard", folder = "inbox", open = null, draft = null, view = "QB1WST", undo = null, last = "", gone = 0, loaded = "";

async function call(path, body) {
  const r = await fetch(path, body === undefined ? {} : { method: "POST", headers: { "X-Meshmail": "1", "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const j = await r.json();
  if (!r.ok) throw new Error(j.error || "That did not work.");
  return j;
}
async function refresh() {
  try {
    S = await call("/api/state?view=" + encodeURIComponent(page === "region" ? view : ""));
    gone = 0;
    if (loaded && loaded !== S.version && !draft) return location.reload();
    loaded = loaded || S.version;
  } catch (e) { gone++; }
  draw(); liveGPS();
}
let timer = 0;
async function tick() { clearTimeout(timer); await refresh(); timer = setTimeout(tick, 1000); }

function say(text) { const a = $("alert"); a.hidden = !text; if (a.textContent !== text) a.textContent = text; }
let problem = "", problemAt = 0;
function fail(e) { problem = e.message; problemAt = Date.now(); draw(true); }
async function change(o) { try { await call("/api/settings", o); problem = ""; } catch (e) { fail(e); } last = ""; await refresh(); }

const ago = n => n < 60 ? "just now" : n < 3600 ? Math.floor(n / 60) + " min ago" : n < 86400 ? Math.floor(n / 3600) + " h ago" : Math.floor(n / 86400) + " d ago";
function when(t) { const d = new Date(t * 1000), n = new Date(); return d.toDateString() === n.toDateString() ? d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" }) : d.toLocaleDateString([], { month: "short", day: "numeric" }); }
const clock = t => new Date(t).toLocaleTimeString([], { hour: "numeric", minute: "2-digit", second: "2-digit" });

// Sped-up practice time leaves Meshmail's clock ahead until it is restarted.
function ahead() { const m = S && S.ready ? Math.round((S.now - Date.now() / 1000) / 60) : 0; return m < 2 ? "" : m < 120 ? m + " minutes" : Math.round(m / 60) + " hours"; }

const pages = [["dashboard", "Dashboard"], ["mail", "Mailbox"], ["chat", "Chat"], ["board", "Bulletins"], ["stations", "Stations"], ["setup", "Setup"], ["region", "Practice region"]];
// Some of them have tabs. Each tab is a screen of its own in show, and the
// menu opens the tab used last.
const tabs = { stations: [["stations", "In reach"], ["routes", "Routes"]], setup: [["guide", "Guide"], ["station", "Station"], ["radio", "Radio"], ["positions", "My position"], ["igate", "iGate to APRS"], ["boardset", "Bulletin board"], ["updates", "Updates"]] };
const tabNow = { stations: "stations", setup: "station" };
const parent = id => Object.keys(tabs).find(k => tabs[k].some(t => t[0] === id)) || id;
const title = id => { const k = parent(id); return [h("h1", {}, pages.find(p => p[0] === k)[1]),
  h("nav", { class: "tabs", "aria-label": "Parts of this screen" }, tabs[k].filter(t => t[0] !== "boardset" || S.settings.role).map(([t, name]) => h("button", { type: "button", "data-k": "tab" + t, "aria-current": t === id ? "page" : null, onclick: () => go(t) }, name, t === "updates" && S.update.found ? h("span", { class: "count" }, "1") : null)))]; };

function draw(force) {
  if (problem && Date.now() - problemAt > 12000) problem = "";
  say(gone > 1 ? "SkyHop73 has stopped. Start it again, and this page will carry on." : problem || (S && S.error) || (S && !S.linkOk ? S.link : ""));
  if (!S) return;
  const real = S.settings.mode === "radio";
  const a = ahead(), b = real ? (S.settings.txOff ? "Real radio: transmit is OFF. SkyHop73 is only listening." : "Real radio: transmit is ON. SkyHop73 keys the radio by itself when it has something to send.")
    : "Practice channel: nothing here transmits on the air." + (a ? " Its clock is " + a + " ahead of yours because time was sped up. Restarting SkyHop73 sets it right." : "");
  if ($("banner").textContent !== b) $("banner").textContent = b;
  const need = !S.settings.call;
  const unread = S.ready ? S.mail.inbox.filter(m => !m.read).length : 0;
  const talk = newTalk();
  tabCounts(unread, talk);
  incoming();
  const bwait = S.boards ? S.boards.waiting.length : 0;
  if (page === "boardset" && !S.settings.role) page = tabNow.setup = "station"; // no longer a cloud
  const top = JSON.stringify([need, page, unread, bwait, talk, S.settings, S.me && S.me.home, S.me && Math.round(S.me.load * 100), S.update && S.update.found]);
  if (top !== draw.top) {
    draw.top = top;
    $("who").replaceChildren(...(need ? [] : ["You are ", mono(S.settings.call)]));
    $("nav").replaceChildren(...(need ? [] : pages.filter(p => p[0] !== "region" || S.settings.mode === "practice").map(([id, name]) =>
      h("button", { type: "button", "aria-current": id === parent(page) ? "page" : null, onclick: () => go(tabNow[id] || id) }, name, id === "mail" && unread ? h("span", { class: "count" }, String(unread)) : id === "chat" && talk ? h("span", { class: "count talk" }, String(talk)) : id === "board" && bwait ? h("span", { class: "count" }, String(bwait)) : id === "setup" && S.update.found ? h("span", { class: "count", title: "An update is ready" }, "1") : null))));
    $("facts").replaceChildren(...(need || !S.me ? [] : [h("div", {}, "Transmit: ", S.settings.txOff ? "off" : "on", real ? " (real radio)" : " (simulated)"),
      h("div", {}, "Home cloud: ", S.me.home || (S.settings.role === 2 ? "not needed" : "looking")), h("div", {}, "Channel use: ", Math.round(S.me.load * 100) + "%"), h("div", {}, "Version ", S.version)]));
  }
  const body = need ? null : page;
  // Rebuild a screen only when what it shows has changed, and never under someone's typing.
  const key = JSON.stringify([body, folder, open, view, undo, draft && draft.id, need ? 0 : show[body].key()]);
  if (key === last && !force) return;
  const f = document.activeElement;
  if (!force && body && !show[body].live && f && $("page").contains(f) && /^(INPUT|SELECT|TEXTAREA)$/.test(f.tagName) && f.type !== "checkbox" && last && JSON.parse(last)[0] === body && !draft) return;
  last = key;
  if (need) { if (!$("setup")) $("page").replaceChildren(firstForm()); return; }
  const focus = f && f.dataset ? f.dataset.k : null;
  const folds = [...document.querySelectorAll("details[open][data-k]")].map(e => e.dataset.k); // a redraw does not fold up what was being read
  show[body].draw($("page"));
  for (const k of folds) { const e = document.querySelector(`details[data-k="${CSS.escape(k)}"]`); if (e) e.open = true; }
  if (focus) { const e = document.querySelector(`[data-k="${CSS.escape(focus)}"]`); if (e) e.focus(); }
}
// New mail shows three ways: a count in the browser tab, a bar across the top
// of every screen, and a short sound. The bar stays until the message is opened
// or the bar is closed. New chat lines have a count and a sound of their own.
// The sounds can be switched off; the choice is kept in this browser.
let seenMail = null, hushed = "";
const pref = { get: k => { try { return localStorage.getItem(k); } catch (e) { return null; } }, set: (k, v) => { try { localStorage.setItem(k, v); } catch (e) {} } };
// Until 0.3.26 one switch was for both, so chat follows it until it is set.
const soundOn = kind => ((kind === "chat" && pref.get("meshmail.sound.chat")) || pref.get("meshmail.sound")) !== "off";
// Each note is its pitch, when it starts, how long it lasts, and the shape of
// its wave. Mail is a bell that rises; chat is two quick, low knocks.
const sounds = {
  mail: [[660, 0, 0.3, "sine"], [880, 0.16, 0.5, "sine"]],
  chat: [[294, 0, 0.09, "triangle"], [294, 0.13, 0.09, "triangle"]],
};
function play(c, kind, t) {
  for (const [f, at, long, wave] of sounds[kind]) {
    const o = c.createOscillator(), g = c.createGain(), a = t + at;
    o.type = wave; o.frequency.value = f;
    g.gain.setValueAtTime(0.0001, a); g.gain.exponentialRampToValueAtTime(kind === "chat" ? 0.45 : 0.2, a + 0.01); g.gain.exponentialRampToValueAtTime(0.0001, a + long);
    o.connect(g); g.connect(c.destination); o.start(a); o.stop(a + long + 0.02);
  }
}
async function chime(kind) {
  try {
    const A = window.AudioContext || window.webkitAudioContext; if (!A) return;
    const c = chime.c || (chime.c = new A()), asked = Date.now();
    // A browser lets a page make no sound before the first click on it. What
    // was missed until then is not played late.
    if (c.state !== "running") { await c.resume(); if (Date.now() - asked > 2000) return; }
    const t = Math.max(c.currentTime, chime.free || 0); // one after the other when both come at once
    chime.free = t + 0.8;
    play(c, kind, t);
  } catch (e) {}
}
// The tab's title has the exact counts, and its picture has them in small, for
// when the tab is too narrow for its title.
function tabCounts(unread, talk) {
  const title = (unread ? "\u2709" + unread + " " : "") + (talk ? "\u{1F4AC}" + talk + " " : "") + "SkyHop73";
  if (document.title !== title) document.title = title;
  const few = n => Math.min(n, 10), href = "/favicon.svg" + (unread || talk ? "?mail=" + few(unread) + "&chat=" + few(talk) : "");
  const icon = document.querySelector("link[rel=icon]");
  if (icon.getAttribute("href") !== href) icon.setAttribute("href", href);
}
function incoming() {
  const bar = $("newmail");
  if (!S.ready) { bar.hidden = true; return; }
  const fresh = S.mail.inbox.filter(m => !m.read), ids = S.mail.inbox.map(m => m.id);
  if (seenMail && fresh.some(m => !seenMail.has(m.id)) && soundOn("mail")) chime("mail"); // not for what was there when the page opened
  seenMail = new Set(ids);
  const m = fresh[0], key = m ? m.id + "/" + fresh.length : "";
  if (!m || hushed === m.id || page === "mail" && folder === "inbox" && !whose) { if (!bar.hidden) { bar.hidden = true; bar.dataset.k = ""; } return; }
  if (bar.dataset.k === key && !bar.hidden) return;
  bar.dataset.k = key;
  bar.replaceChildren(h("span", {}, fresh.length > 1 ? fresh.length + " new messages. The newest is from " : "New message from ", h("strong", {}, fromWho(m)), m.aprs ? " (not verified): " + subjectOf(m) : m.subject ? ": " + m.subject : ""),
    h("button", { type: "button", class: "go", onclick: () => { leave(); folder = "inbox"; page = "mail"; pick(m); window.scrollTo(0, 0); } }, "Read it"),
    h("button", { type: "button", onclick: () => { hushed = m.id; bar.hidden = true; } }, "Close"));
  bar.hidden = false;
}
function go(p) { page = p; if (tabs[parent(p)]) tabNow[parent(p)] = p; leave(); bdraft = null; bset = null; draft = p === "mail" ? draft : null; undo = null; refresh(); window.scrollTo(0, 0); }

const show = {};

// ---- mailbox ----
const folders = [["inbox", "Inbox"], ["sent", "Sent"], ["held", "Held for others"], ["trash", "Deleted"]];
const notes = { inbox: "Mail for you, saved on this computer.", sent: "Mail you wrote, and where each message is now.", held: "Mail this station is keeping for others until they are heard.", trash: "Kept for 14 days, then removed." };
const oldNotes = { inbox: "Mail received under ", sent: "Mail written under ", held: "Mail kept for others under ", trash: "Mail deleted under " };
// Mail kept under a callsign this station used before: to read only.
let whose = "", oldMail = null;
const box = () => whose ? oldMail : S.mail;
function leave() { whose = ""; oldMail = null; }
async function lookAt(c) {
  open = null; draft = null; undo = null; sel = null; arm = null; folder = "inbox";
  if (c === S.settings.call) leave();
  else try { const m = await call("/api/oldmail?call=" + encodeURIComponent(c)); whose = c; oldMail = m; if (!m.inbox.length && m.sent.length) folder = "sent"; } catch (e) { leave(); fail(e); }
  draw(true);
}
function callsigns() {
  if (!(S.boxes || []).length) return null;
  const e = h("select", { "data-k": "whose", onchange: x => { x.target.blur(); lookAt(x.target.value); } }, h("option", { value: S.settings.call }, S.settings.call + " (your callsign now)"), S.boxes.map(c => h("option", { value: c }, c + " (before)")));
  e.value = whose || S.settings.call;
  return h("label", { class: "whose" }, "Mail under the callsign", e);
}
// Messages to and from people on APRS go through an iGate. What comes from
// there is shown as theirs but never as signed: see aprsMail in app.go.
const outwho = m => m.aprs.call + " on APRS";
const fromWho = m => m.aprs && m.aprs.from ? outwho(m) : m.from;
const toWho = m => m.all ? names(m.all.map(x => x.aprs ? x.aprs.call : x.to)) + (m.aprs ? " on APRS" : "") : m.aprs && !m.aprs.from ? outwho(m) : m.to;
const UNSURE = "Not verified: from APRS by internet";
// A message for several stations is one message for each of them, which the
// screens show as one. Its text begins with a line that says who else has it.
const TO_ALL = /^To: ([A-Z0-9\/-]+(?:, [A-Z0-9\/-]+)+)\n\n/;
const toAll = m => { const t = m.aprs ? null : TO_ALL.exec(m.body); return t ? t[1].split(", ") : []; };
const textOf = m => toAll(m).length ? m.body.replace(TO_ALL, "") : m.body;
const names = l => l.length < 2 ? l.join("") : l.slice(0, -1).join(", ") + " and " + l[l.length - 1];
function folded(list) { // one row for each message to several; the one written first stands for all
  const by = {}, out = [];
  for (const m of list) {
    if (!m.group) { out.push(m); continue; }
    if (by[m.group]) { by[m.group].unshift(m); continue; }
    out.push(by[m.group] = [m]);
  }
  return out.map(m => !Array.isArray(m) ? m : m.length < 2 ? m[0] : { ...m[0], all: m });
}
const idsOf = m => m.all ? m.all.map(x => x.id) : [m.id];
function allStatus(m) { // for a message to several
  const A = m.aprs, n = m.all.length, k = m.all.filter(x => A ? x.aprs.state === "confirmed" : x.status === "delivered").length, lost = m.all.filter(x => x.status === "expired" || A && x.aprs.state === "failed").length;
  const word = A ? "Confirmed by " : "Delivered to ";
  return k === n ? word + (n > 2 ? "all " + n : "both") : (k ? word + k + " of " + n : A ? "Not confirmed yet by any of " + n : "On its way to " + n + " stations") + (lost ? ". " + (A ? "Not confirmed: " : "Not delivered: ") + lost : "");
}
const subjectOf = m => m.aprs ? m.body.slice(0, 70) : m.subject || (m.kind ? "Receipt" : "(no subject)");
function aprsVia() { // the iGate used last, this station if it is one, or the home cloud
  if (S.aprs && S.aprs.messages.on) return S.settings.call;
  const l = [...S.mail.inbox.filter(m => m.aprs).map(m => [m.time, m.from]), ...S.mail.sent.filter(m => m.aprs && m.aprs.state !== "failed").map(m => [m.time, m.to])].sort((a, b) => b[0] - a[0]);
  return l.length ? l[0][1] : S.me.home || "";
}
// plain turns the curly quotes and dashes that phones type into ones APRS can carry in one byte.
const plain = t => t.replace(/[\u2018\u2019]/g, "'").replace(/[\u201c\u201d]/g, '"').replace(/[\u2013\u2014]/g, "-").replace(/\u2026/g, "...").replace(/\s+/g, " ").trim();
function status(m, box = folder) {
  if (m.all && box !== "trash") return allStatus(m);
  if (m.aprs && m.aprs.from) return box === "held" ? "For " + m.to + ". " + UNSURE : UNSURE;
  if (m.aprs && box === "sent" && m.status === "delivered") return { confirmed: "Confirmed by " + outwho(m), failed: "Not confirmed: " + m.aprs.note }[m.aprs.state] || (m.to === S.settings.call ? "Waiting for " : "The iGate " + m.to + " has it. Waiting for ") + m.aprs.call + " to confirm";
  if (box === "inbox") return m.keyState === "changed" ? "Warning: signed with a different key than before" : "";
  if (box === "held") return "For " + m.to + (m.kind === 1 ? ", a receipt" : m.kind === 2 ? ", a delivery notice" : "");
  if (whose && m.status === "waiting") return "Not delivered when the callsign changed";
  if (whose && m.status === "sending") return "On its way when the callsign changed";
  return { waiting: "Waiting on this computer", sending: "On its way", held: "Waiting in the mailbox at " + m.heldAt, delivered: "Delivered" + took(m), expired: "Not delivered", received: "" }[m.status];
}
// took says how long a delivered message was on its way, from its own steps.
function took(m) {
  const s = m.steps || [];
  if (s.length < 2) return "";
  const d = (new Date(s[s.length - 1].at) - new Date(s[0].at)) / 1000;
  if (!(d >= 0)) return "";
  return d < 90 ? " in " + Math.max(1, Math.round(d)) + " s" : d < 5400 ? " in " + Math.round(d / 60) + " min" : " in " + Math.round(d / 3600) + " h";
}
// meter draws a signal reading as a bar: 0 to 35 dB, the range these modes work over.
function meter(db, label) {
  const w = Math.max(0, Math.min(100, db / 35 * 100));
  return h("span", { class: "meter", role: "img", "aria-label": label + " " + Math.round(db) + " dB" }, h("span", { style: "width:" + w.toFixed(0) + "%", class: db >= 20 ? "good" : db >= 14 ? "mid" : "low" }));
}
// link is how well a station heard by radio is heard, each way, and how fast
// long messages to it go.
function link(n) {
  const real = S.settings.mode === "radio";
  return h("div", { class: "sig" }, h("span", { class: "sigone" },
    h("span", {}, "You hear it ", meter(n.snr, "You hear " + n.call + " at"), " " + Math.round(n.snr) + " dB" + (!real || (S.radios || []).length > 1 ? " on " + n.band : "")),
    (S.radios || []).length > 1 && n.use && !n.down ? h("span", {}, "Mail goes this way") : null,
    n.said ? h("span", {}, "It hears you ", meter(n.their, n.call + " hears you at"), " " + Math.round(n.their) + " dB") : h("span", {}, "It has not yet said how it hears you")),
    h("span", {}, n.down ? "Not answering now" : !real ? (n.wide ? "Takes wide data" : "Narrow only") : n.step6 ? "Wide, step " + n.step6 + " of 3" + (n.their6 ? " (it hears your wide frames at " + Math.round(n.their6) + " dB)" : "") : n.steps ? (n.rate ? "Long messages at speed step " + n.rate + " of " + n.steps + " (" + n.mode + ")" : "Long messages the sturdy way (" + n.mode + ")") : ["Sturdy speed", "Faster speed", "Fastest speed"][n.rate || 0]));
}
let sel = null; // the messages ticked, while choosing several; null when not choosing
async function bulk(action) {
  const ids = folded(box()[folder]).filter(m => sel.has(m.id)).flatMap(idsOf);
  if (!ids.length) return;
  if ((folder === "held" || folder === "trash") && action === "delete" && !confirmOnce("bulk")) return;
  sel = null; open = null;
  try { await call("/api/mail", { action, ids }); } catch (e) { fail(e); }
  await refresh();
}
show.mail = {
  key: () => [whose, S.boxes, box()[folder], S.mail.inbox.filter(m => !m.read).length, S.mail.held.length, new Date().getDate(), sel && [...sel].join(), arm],
  draw(root) {
    if (whose && !(S.boxes || []).includes(whose)) leave(); // the callsign was changed back
    const list = folded(box()[folder]), cur = list.find(m => idsOf(m).includes(open));
    const left = h("div", { class: "stack" },
      whose ? h("p", { class: "note" }, oldNotes[folder], mono(whose), ". You can read it here, and it stays as it is. Nothing here is sent. Messages you write go out as ", mono(S.settings.call), ".") : h("p", { class: "note" }, notes[folder]),
      list.length && !whose ? (sel ? h("div", { class: "row bulk" },
        h("span", { class: "note" }, sel.size + " chosen"),
        btn("All", () => { sel = new Set(list.map(m => m.id)); draw(true); }), btn("None", () => { sel = new Set(); draw(true); }),
        folder === "inbox" ? btn("Mark as read", () => bulk("read"), { disabled: !sel.size }) : null,
        folder === "trash" ? btn("Put back", () => bulk("restore"), { disabled: !sel.size }) : null,
        btn(folder === "held" ? "Remove from this mailbox" : folder === "trash" ? "Delete for good" : "Delete", () => bulk("delete"), { disabled: !sel.size }),
        btn("Done", () => { sel = null; arm = null; draw(true); }),
        arm === "bulk" ? h("span", { class: "note" }, "This cannot be undone. Press again to remove them.") : null)
        : h("div", { class: "row bulk" }, btn("Choose several", () => { sel = new Set(); open = null; draw(true); }), h("span", { class: "note" }, "Ctrl-click and Shift-click work too"))) : null,
      list.length ? h("div", { class: "list" }, list.map(m => h("button", { type: "button", class: m.read || whose || folder !== "inbox" ? "" : "unread", "data-k": m.id, "aria-pressed": String(sel ? sel.has(m.id) : m === cur), onclick: e => whose ? pick(m) : choose(e, m, list) },
        h("span", { class: "top" }, mono((sel ? (sel.has(m.id) ? "\u2611 " : "\u2610 ") : "") + (folder === "sent" ? toWho(m) : fromWho(m))), h("span", {}, when(m.time))),
        h("span", { class: "subj" }, subjectOf(m)), status(m) ? h("span", { class: "st" }, status(m)) : null))) : h("p", {}, whose ? "Nothing here." : "Nothing here yet." + (folder === "inbox" && (S.boxes || []).length ? " Mail from before you changed your callsign is under “Mail under the callsign” above." : "")));
    let right = $("compose");
    if (!draft) right = cur ? reader(cur) : h("p", { class: "note" }, list.length ? "Pick a message to read it." : "");
    else if (!right || right.dataset.id !== String(draft.id)) right = compose();
    const heads = [h("div", { class: "row between" }, h("h1", {}, "Mailbox"), btn("Write a message", () => write(""), { main: true })), callsigns(),
      h("div", { class: "row", role: "group", "aria-label": "Folders" }, folders.filter(f => f[0] !== "held" || (!whose && S.settings.hold) || box().held.length).map(([id, name]) => {
        const n = whose ? box()[id].length : id === "inbox" ? S.mail.inbox.filter(m => !m.read).length : id === "held" ? S.mail.held.length : 0;
        return btn(name + (n ? " (" + n + ")" : ""), () => { folder = id; open = null; draft = null; undo = null; sel = null; arm = null; draw(true); }, { on: folder === id });
      })), undo ? h("div", { class: "row" }, "Message deleted.", btn("Undo", async () => { const id = undo; undo = null; await act("restore", id); })) : null];
    if (draft && right.isConnected) { // keep the form, with its cursor, where it is
      const cols = right.parentNode;
      cols.firstChild.replaceWith(left);
      while (root.firstChild !== cols) root.firstChild.remove();
      cols.before(...heads.filter(Boolean));
      return;
    }
    root.replaceChildren(...heads.filter(Boolean), h("div", { class: "cols" }, left, h("div", { class: "wide", id: "right" }, right)));
    if (draft) { const c = $("compose"); $("right").replaceWith(c); c.classList.add("wide"); }
  }
};
let anchor = null; // the message last clicked, where a Shift-click range starts
function choose(e, m, list) {
  const many = e.ctrlKey || e.metaKey;
  if (e.shiftKey) { // everything from the last one clicked to this one
    const from = list.findIndex(x => x.id === (anchor ?? open)), to = list.indexOf(m);
    if (!sel) sel = new Set();
    const a = from < 0 ? to : Math.min(from, to), b = Math.max(from, to);
    for (let i = a; i <= b; i++) sel.add(list[i].id);
    open = null; arm = null; getSelection().removeAllRanges(); draw(true);
    return;
  }
  anchor = m.id;
  if (!sel && many) { sel = new Set(open !== null && open !== m.id && list.some(x => x.id === open) ? [open] : []); open = null; }
  if (sel) { sel.has(m.id) ? sel.delete(m.id) : sel.add(m.id); arm = null; draw(true); } else pick(m);
}
// A file rides inside the message text as a marked block, so stations and
// repeaters carry it like any other message and it is signed with the rest.
const FILE = /\n?----- file: ([^\n]{1,120}) \((\d+) bytes\), base64 -----\n([A-Za-z0-9+\/=\n]*)\n----- end of file -----/g;
function parts(body) {
  const files = [];
  const text = (body || "").replace(FILE, (all, name, n, b64) => {
    try { const raw = atob(b64.replace(/\n/g, "")), u = new Uint8Array(raw.length); for (let i = 0; i < raw.length; i++) u[i] = raw.charCodeAt(i); files.push({ name, bytes: u }); return ""; } catch (x) { return all; }
  });
  return { text, files };
}
function safeName(n) { return (n.replace(/[^\p{L}\p{N} ._-]/gu, "_").replace(/^\.+/, "").slice(0, 80) || "file"); }
function fileLink(x) {
  const a = h("a", { href: "#", class: "b" }, "Save " + safeName(x.name) + " (" + x.bytes.length.toLocaleString() + " bytes)");
  a.addEventListener("click", e => { // made only when asked for, and always saved, never opened in the page
    e.preventDefault();
    const u = URL.createObjectURL(new Blob([x.bytes], { type: "application/octet-stream" })), d = h("a", { href: u, download: safeName(x.name) });
    document.body.append(d); d.click(); d.remove(); setTimeout(() => URL.revokeObjectURL(u), 5000);
  });
  return a;
}
async function act(action, id) { try { await call("/api/mail", Array.isArray(id) ? { action, ids: id } : { action, id }); } catch (e) { fail(e); } await refresh(); }
function pick(m) { open = m.id; draft = null; undo = null; if (folder === "inbox" && !m.read && !whose) act("read", m.id); draw(true); }
const unfolded = new Set(); // whose steps are open, as the page is drawn again with each new one
function reader(m) {
  const key = { first: "Signed. This is the first message seen from this callsign, so its key is now remembered.", same: "Signed with the same key as before.", changed: "Warning: this callsign used a different key before. Someone else may be using the callsign, or the sender set up a new computer." }[m.keyState];
  const A = m.aprs, P = A ? { text: m.body, files: [] } : parts(textOf(m)), T = toAll(m), me = S.settings.call;
  return h("article", { class: "stack" }, h("h2", {}, A ? "APRS message" : m.subject || (m.kind ? "Receipt" : "(no subject)")),
    A && A.from ? h("p", { class: "box" }, h("strong", {}, "Not verified. "), "This came from APRS by internet, where anyone can use any callsign. The iGate ", mono(m.from), " passed it on and signed it. ", mono(A.call), " did not.") : null,
    A && !A.from && !m.all ? h("p", { class: "note" }, status(m, "sent") || null) : null,
    !m.all && astray(m) ? h("div", { class: "box stack" }, h("p", {}, h("strong", {}, "This did not go to APRS. "), "It was written to a SkyHop73 station with the callsign ", mono(m.to), ", but ", mono(m.to), " was last seen on APRS."),
      P.files.length ? null : h("div", { class: "row" }, btn("Send it on APRS instead", () => { const old = m.id, text = P.text || m.subject; writeAPRS(m.to); Object.assign(draft, { body: text, instead: old }); }, { main: true }))) : null,
    h("p", { class: "note" }, "From ", mono(fromWho(m)), " to ", mono(T.length && !m.all ? names(T) : toWho(m)), A && m.from !== m.to ? " through the iGate " + (A.from ? m.from : m.to) : "", ", " + new Date(m.time * 1000).toLocaleString([], { dateStyle: "medium", timeStyle: "short" })),
    P.text ? h("p", { class: "body" }, P.text) : null,
    P.files.length ? h("div", { class: "box" }, h("h3", {}, P.files.length > 1 ? "Files sent with this message" : "File sent with this message"), h("div", { class: "row" }, P.files.map(fileLink)), h("p", { class: "note" }, "SkyHop73 cannot tell what is in a file. Open it only if you trust ", mono(m.from), ".")) : null, key && (!A || m.keyState === "changed") ? h("p", { class: m.keyState === "changed" ? "err" : "note" }, key) : null,
    m.all ? h("div", { class: "box stack" }, h("h3", {}, allStatus(m)),
      h("div", { class: "scroll" }, h("table", {}, h("thead", {}, h("tr", {}, h("th", {}, A ? "On APRS" : "Station"), h("th", {}, "Where it is"))), h("tbody", {}, m.all.map(x => h("tr", {}, h("td", {}, mono(x.aprs ? x.aprs.call : x.to)), h("td", {}, status(x, "sent"))))))),
      m.all.map(x => h("details", { open: unfolded.has(x.id), ontoggle: e => unfolded[e.target.open ? "add" : "delete"](x.id) }, h("summary", {}, "Steps to ", mono(x.aprs ? x.aprs.call : x.to)), h("ol", { class: "steps" }, x.steps.map(y => h("li", {}, y.text, h("time", {}, clock(y.at)))))))) :
    m.steps && m.steps.length ? h("div", { class: "box" }, h("h3", {}, folder === "inbox" ? "How it got here" : "Where this message is"), h("ol", { class: "steps", "aria-live": "polite" }, m.steps.map(x => h("li", {}, x.text, h("time", {}, clock(x.at)))))) : null,
    h("div", { class: "row" }, folder === "inbox" ? btn("Reply", () => A ? writeAPRS(A.call, m.from) : write(m.from, /^Re: /.test(m.subject) ? m.subject : [..."Re: " + m.subject].slice(0, 60).join("")), { main: true }) : null,
      folder === "inbox" && T.length ? btn("Reply to all", () => write([m.from, ...T.filter(c => c !== me && c !== m.from)].join(", "), /^Re: /.test(m.subject) ? m.subject : [..."Re: " + m.subject].slice(0, 60).join(""))) : null,
      whose ? null : folder === "trash" ? btn("Put back", () => { open = null; act("restore", idsOf(m)); }) : null,
      whose ? null : btn(folder === "held" ? "Remove from this mailbox" : folder === "trash" ? "Delete for good" : "Delete", () => {
        if (folder === "held" && !confirmOnce(m.id)) return;
        open = null; if (folder === "inbox" || folder === "sent") undo = idsOf(m); act("delete", idsOf(m));
      }), arm === m.id ? h("span", { class: "note" }, "This cannot be undone. Press again to remove it.") : null));
}
let arm = null;
function confirmOnce(id) { if (arm === id) { arm = null; return true; } arm = id; draw(true); return false; }
function write(to, subject) { if (whose) { leave(); folder = "inbox"; open = null; } page = "mail"; undo = null; draft = { id: Date.now(), to: to || "", subject: subject || "", kind: to ? "mesh" : "" }; if ($("compose")) $("compose").remove(); refresh().then(() => { const f = $("compose"); if (f) (to ? f.querySelector("textarea") : f.querySelector("input")).focus(); }); }
function writeAPRS(call, via) { write(call, ""); Object.assign(draft, { kind: "aprs", via: via || "" }); }
// lastSeen is when a callsign was last known to be on APRS and when as a
// SkyHop73 station, in seconds, 0 for never. Only what came from it counts: a
// message of ours that nobody took says nothing. The same callsign can move
// from one to the other, so the newer of the two is the better guess.
function lastSeen(c) {
  const t = { aprs: 0, mesh: 0 }, note = (k, at) => { t[k] = Math.max(t[k], at); };
  for (const m of S.mail.inbox) if (m.aprs ? m.aprs.call === c : m.from === c) note(m.aprs ? "aprs" : "mesh", m.time);
  for (const m of S.mail.sent) if (m.aprs ? m.aprs.call === c && m.aprs.state === "confirmed" : m.to === c && m.status === "delivered") note(m.aprs ? "aprs" : "mesh", m.time);
  for (const p of around()) if (p.call === c) note("mesh", S.now - p.ago);
  for (const x of S.sites || []) if (x.call === c) note("mesh", S.now);
  return t;
}
function guessKind(c) {
  const t = lastSeen(c);
  return t.aprs > t.mesh ? "aprs" : t.mesh || S.settings.mode !== "radio" ? "mesh" : "";
}
// astray says whether a message waits here as SkyHop73 mail for a callsign
// that is on APRS.
const astray = m => !m.aprs && !m.kind && !whose && folder === "sent" && m.status !== "delivered" && guessKind(m.to) === "aprs";
function known() {
  const all = new Set();
  for (const m of [...S.mail.inbox.filter(m => !m.aprs).map(m => m.from), ...S.mail.sent.filter(m => !m.aprs).map(m => m.to)]) all.add(m);
  for (const n of S.me.neighbors) all.add(n.call);
  for (const x of S.sites || []) if (x.role === "station") all.add(x.call);
  all.delete(S.settings.call);
  return [...all].sort();
}
// Saved groups of callsigns. One's own is left out, as a list is often shared
// by all who are in it.
const groups = () => S.settings.groups || [];
const callsIn = g => g.calls.filter(c => c !== S.settings.call);
const same = (a, b) => a.trim().toLowerCase() === b.trim().toLowerCase();
const sameCalls = (a, b) => a.length === b.length && a.every(c => b.includes(c));
function compose() {
  const size = h("p", { class: "note" }), err = h("p", { class: "err", role: "alert", hidden: true });
  const bytes = t => new TextEncoder().encode(t).length;
  const f = h("form", { id: "compose", class: "stack", "data-id": draft.id, onsubmit: async e => {
    e.preventDefault(); go.disabled = true; err.hidden = true;
    try {
      const r = await call("/api/send", kind.value === "aprs" ? { aprs: true, to: callsOf().join(", "), via: via.value, body: plain(body.value) } 
        : { to: callsOf().join(", "), subject: subj.value, body: whole() });
      const instead = draft.instead;
      draft = null; f.remove(); folder = "sent"; open = r.id;
      if (instead) await call("/api/mail", { action: "delete", id: instead }).catch(fail); // it would go on calling for a station that is not there
      await refresh();
    } catch (x) { err.textContent = x.message; err.hidden = false; go.disabled = false; }
  } }, h("h2", {}, "New message"));
  const kind = h("select", { name: "kind", required: true, onchange: () => { picked = true; turn(); } }, h("option", { value: "" }, "Choose one"), h("option", { value: "mesh" }, "SkyHop73, by radio"), h("option", { value: "aprs" }, "APRS, by internet")); kind.value = draft.kind;
  let picked = !!draft.kind; // by the writer, or by what was pressed to get here
  const why = h("span", { class: "more" });
  const via = h("input", { value: draft.via || aprsVia(), autocomplete: "off", spellcheck: "false", maxlength: 12 });
  const to = h("input", { value: draft.to, list: "calls", autocomplete: "off", spellcheck: "false", maxlength: 160, required: true });
  const subj = h("input", { value: draft.subject, maxlength: 60 });
  const body = h("textarea", { rows: 7, value: draft.body || "" });
  const go = h("button", { type: "submit", class: "b main" }, "Send");
  let att = []; // files to go with the message: { name, b64, size }
  const block = a => "\n----- file: " + a.name + " (" + a.size + " bytes), base64 -----\n" + a.b64 + "\n----- end of file -----";
  const whole = () => body.value + att.map(block).join("");
  const files = h("div", { class: "stack" });
  const pickFile = h("input", { type: "file", multiple: true });
  let reading = 0; // Send waits until the files chosen have been read
  pickFile.addEventListener("change", async () => {
    const chosen = [...pickFile.files];
    pickFile.value = ""; err.hidden = true; reading++; count();
    for (const x of chosen) {
      const name = safeName(x.name);
      // One that can never fit is not read at all: it could be a film.
      if (x.size > 45000) { err.textContent = name + " is too big (" + x.size.toLocaleString() + " bytes). About 44,000 bytes of files is the most."; err.hidden = false; continue; }
      try {
        const u = new Uint8Array(await x.arrayBuffer()); let t = "";
        for (let i = 0; i < u.length; i += 3000) t += String.fromCharCode.apply(null, u.subarray(i, i + 3000));
        att.push({ name, size: u.length, b64: btoa(t) });
      } catch (e) { err.textContent = name + " could not be read."; err.hidden = false; }
    }
    reading--; count();
  });
  const count = () => {
    if (!kind.value) {
      const ks = callsOf(), at = k => ks.filter(c => guessKind(c) === k), un = at("");
      size.textContent = !ks.length ? "" : un.length ? "Choose where " + names(un) + (un.length > 1 ? " are first. SkyHop73 has not heard of these callsigns yet." : " is first. SkyHop73 has not heard of this callsign yet.") : names(at("aprs")) + (at("aprs").length > 1 ? " were" : " was") + " last seen on APRS, and " + names(at("mesh")) + " as SkyHop73. Write to them in two messages, or choose one way for all.";
      go.disabled = true;
      return;
    }
    if (kind.value === "aprs") {
      const n = bytes(plain(body.value)), bad = /[|~{]/.test(body.value);
      size.textContent = bad ? "APRS cannot carry the characters | ~ and {." : att.length ? "APRS cannot carry files. Remove them, or choose SkyHop73." : n > 67 ? "Too long: " + n + " of 67 characters." : n + " of 67 characters." + (callsOf().length > 1 ? " One copy goes to the iGate, which writes to each of the " + callsOf().length + "." : "") + (subj.value.trim() && !draft.to ? " APRS has no subject, so the one you typed is left out." : "") + " This goes on the internet, where anyone can read it and it may be kept for years.";
      if (callsOf().length > 10) size.textContent = "A message can go to 10 callsigns at most.";
      go.disabled = bad || n > 67 || !n || att.length > 0 || callsOf().length > 10;
      return;
    }
    files.replaceChildren(...att.map((a, i) => h("div", { class: "row" }, h("span", {}, a.name + " (" + a.size.toLocaleString() + " bytes)"), btn("Remove", () => { att.splice(i, 1); count(); }))));
    const all = bytes(whole()), me = S.me, over = all > 60000;
    // From this station's own radio. A repeater answers every piece; a station
    // in reach answers once for a run of about twelve seconds of them.
    const many = callsOf().length, nb = many > 1 ? null : me.neighbors.find(x => x.call === callOf() && !x.down);
    // A station that reads squeezed mail gets English text in under half the bytes, and a file in three quarters.
    // By the second method text takes about a third, and what the station knows already is left out.
    const text = bytes(body.value), n = nb && nb.mixed ? 75 + .36 * (text + bytes(subj.value)) + .77 * (all - text) : 130 + bytes(subj.value) + (nb && nb.squeeze && all > 60 ? .45 * text + .77 * (all - text) : all), one = n <= 205;
    const run = nb ? Math.ceil(n / nb.piece) * nb.secs : 0;
    if (many > 10) { size.textContent = "A message can go to 10 stations at most. This is for " + many + "."; go.disabled = true; return; }
    if (many > 1) { // the text squeezed, a signature for each, and then their answers one after another
      const k = 100 + 75 * many + .36 * text + .77 * (all - text), secs = Math.ceil(k / me.piece) * me.pieceSecs + many * (me.ackSecs + 1);
      size.textContent = over ? "Too long: 60,000 characters is the most, files included." : "One copy goes out for " + (many > 2 ? "all " + many : "both") + ", and each answers in turn. About " + (secs < 90 ? secs.toFixed(0) + " seconds" : (secs / 60).toFixed(1) + " minutes") + " at the sturdy speed, less on good links. A cloud passes it on to those out of your reach. Older versions get their own copy. Anyone listening can read this: messages are signed, not hidden.";
      go.disabled = over || reading > 0;
      return;
    }
    const sec = one ? me.shortSecs + me.ackSecs : nb ? run + Math.ceil(run / 12) * me.ackSecs : Math.ceil(n / me.piece) * (me.pieceSecs + me.ackSecs);
    const time = sec < 90 ? sec.toFixed(0) + " seconds" : (sec / 60).toFixed(sec < 600 ? 1 : 0) + " minutes";
    const how = one ? " for each hop" : nb ? " straight to " + nb.call + " at the speed it takes now" + (nb.rate ? "" : " (the sturdy one)") : " for each hop at the sturdy speed, less on a good link";
    size.textContent = over ? (att.length ? "Too big: the message and its files can be 60,000 characters in all, which is about 44,000 bytes of file. This is " + all.toLocaleString() + "." : "Too long: 60,000 characters is the most.") : `About ${time} of airtime${how}.${sec > 120 ? " Others on the channel will mostly have to wait." : ""} Anyone listening can read this: messages are signed, not hidden.`;
    go.disabled = over || reading > 0;
  };
  // What is in "To": callsigns, and names of saved groups, which stand for theirs.
  const callsOf = () => {
    const l = [...new Set(to.value.split(/[,;]/).flatMap(p => { const g = groups().find(g => same(g.name, p)); return g ? callsIn(g) : p.toUpperCase().split(/\s+/).filter(Boolean); }))];
    return l.length > 1 ? l.filter(c => c !== S.settings.call) : l; // one's own is left out
  };
  const callOf = () => names(callsOf());
  // Where all of them were last seen, or "" if that differs or is not known of one.
  const guessAll = () => { const k = new Set(callsOf().map(c => c.length > 2 ? guessKind(c) : "")); return k.size === 1 ? [...k][0] : ""; };
  // ---- saved groups ----
  const sets = h("div", { class: "stack tight" });
  let from = null, naming = null, sure = false; // the group picked last; the name being typed, for a new one or a new name; Remove pressed once
  const saveGroup = async (was, name, calls) => {
    err.hidden = true;
    try { await call("/api/group", { was, name, calls }); } catch (x) { err.textContent = x.message; err.hidden = false; return; }
    from = name; naming = null; sure = false;
    await refresh(); turn();
  };
  const drawSets = () => {
    const cs = callsOf(), G = groups(), is = G.find(g => sameCalls(callsIn(g), cs)), was = G.find(g => g.name === from && callsIn(g).some(c => cs.includes(c)));
    if (is) from = is.name;
    const key = JSON.stringify([G, is && is.name, from, cs.length > 1 && cs.length < 11, naming && naming.was, sure]);
    if (sets.dataset.k === key) return; // so that what is being typed keeps its place
    sets.dataset.k = key;
    const name = naming && h("input", { value: naming.was, maxlength: 24, autocomplete: "off", placeholder: "Net", "aria-label": "Name of the group", onkeydown: e => { if (e.key === "Enter") { e.preventDefault(); keep(); } } });
    const keep = () => { if (name.value.trim()) saveGroup(naming.was, name.value.trim(), naming.was ? G.find(g => g.name === naming.was).calls : callsOf()); else name.focus(); };
    const link = (t, f) => h("button", { type: "button", class: "link", onclick: f }, t);
    sets.replaceChildren(...[
      G.length ? h("div", { class: "row tight", role: "group", "aria-label": "Saved groups" }, h("span", { class: "note" }, "Your groups:"), G.map(g => btn(g.name + " (" + callsIn(g).length + ")", () => { to.value = callsIn(g).join(", "); from = g.name; naming = null; sure = false; retype(); }, { on: is === g }))) : null,
      naming ? h("div", { class: "row tight" }, name, btn(naming.was ? "Rename" : "Save group", keep), link("Cancel", () => { naming = null; drawSets(); })) :
      is ? h("div", { class: "row note" }, link("Rename " + is.name, () => { naming = { was: is.name }; drawSets(); }), link(sure ? "Press again to remove " + is.name : "Remove " + is.name, () => { if (sure) saveGroup(is.name, "", []); else { sure = true; drawSets(); } }), h("span", {}, "To change who is in it, change the callsigns above.")) :
      cs.length > 1 && cs.length < 11 ? h("div", { class: "row note" }, was ? link("Save the change to " + was.name, () => saveGroup(was.name, was.name, callsOf())) : null, link(was ? "Save as a new group" : "Save these as a group", () => { naming = { was: "" }; drawSets(); })) : null].filter(Boolean));
    if (name) name.focus();
  };
  const retype = () => { sure = false; if (!picked) kind.value = guessAll(); turn(); };
  to.addEventListener("change", () => { const t = callsOf().join(", "); if (to.value.split(/[,;]/).some(p => groups().some(g => same(g.name, p)))) { from = (groups().find(g => to.value.split(/[,;]/).some(p => same(g.name, p))) || {}).name; to.value = t; retype(); } });
  to.addEventListener("input", () => { sure = false; if (!picked) kind.value = guessAll(); turn(); }); subj.addEventListener("input", count); body.addEventListener("input", count);
  const list = h("datalist", { id: "calls" });
  const mesh = [h("label", { class: "f" }, "Subject", subj), h("label", { class: "f" }, "Attach small files (about 44,000 bytes in all)", pickFile), files];
  const aprs = [h("label", { class: "f" }, h("span", {}, "Through the iGate", h("span", { class: "more" }, "A SkyHop73 station with internet whose owner passes messages on. Yours is usually your home cloud.")), via)];
  const turn = () => {
    const on = kind.value === "aprs", seen = callsOf().map(c => ({ c, ...lastSeen(c) })), A = seen.filter(t => t.aprs > t.mesh).map(t => t.c), M = seen.filter(t => t.mesh > t.aprs).map(t => t.c);
    const was = l => names(l) + (l.length > 1 ? " were" : " was") + " last ";
    why.textContent = on && M.length ? was(M) + "heard as SkyHop73." : kind.value === "mesh" && A.length ? was(A) + "seen on APRS. Sent this way, it probably will not arrive." : on && A.length ? was(A) + "seen on APRS." : "";
    why.className = kind.value === "mesh" && why.textContent ? "more err" : "more";
    for (const e of mesh) e.hidden = on;
    for (const e of aprs) e.hidden = !on;
    via.required = on;
    const before = (/^.*[,;\s]/.exec(to.value) || [""])[0]; // a browser only offers what begins with all that is typed
    list.replaceChildren(...[...new Set([...(picked && !on ? [] : [...S.mail.inbox, ...S.mail.sent].filter(m => m.aprs).map(m => m.aprs.call)), ...(picked && on ? [] : known())])].sort().filter(c => !before || !callsOf().includes(c)).map(c => h("option", { value: before + c })), ...groups().map(g => h("option", { value: before + g.name }, callsIn(g).join(", "))));
    drawSets(); count();
  };
  f.append(h("label", { class: "f" }, h("span", {}, "To (callsign)", h("span", { class: "more" }, "For several, put commas between them, up to 10.")), to), list, sets, h("label", { class: "f" }, h("span", {}, "Send it by", why), kind), mesh[0], h("label", { class: "f" }, "Message", body), mesh[1], files, aprs[0], size, err,
    h("div", { class: "row" }, go, btn("Cancel", () => { draft = null; f.remove(); draw(true); })));
  turn();
  return f;
}

// ---- stations ----
function table(heads, rows, empty) { return rows.length ? h("div", { class: "scroll" }, h("table", {}, h("thead", {}, h("tr", {}, heads.map(x => h("th", { scope: "col" }, x)))), h("tbody", {}, rows.map(r => h("tr", {}, r.map((c, i) => h(i ? "td" : "th", i ? {} : { scope: "row" }, c))))))) : h("p", { class: "note" }, empty); }
const KM = lat => 111.32 * Math.cos(lat * Math.PI / 180); // kilometres in a degree of longitude
function miles(a, b) { const x = (b.lon - a.lon) * KM((a.lat + b.lat) / 2), y = (b.lat - a.lat) * 111.2; return Math.hypot(x, y) * 0.6214; }
const mi = d => d < 0.1 ? Math.round(d * 5280) + " ft" : (d < 10 ? d.toFixed(1) : d.toFixed(0)) + " mi";
function map(points, links, label) {
  const k = KM(points.reduce((a, p) => a + p.lat, 0) / points.length), lons = points.map(p => p.lon * k), lats = points.map(p => -p.lat * 111.2);
  const span = l => Math.max(...l) - Math.min(...l), mid = l => (Math.max(...l) + Math.min(...l)) / 2;
  // The picture is 110 wide or more. Stations close together are drawn larger,
  // until the whole of it is about a mile across.
  const zoom = Math.max(1, Math.min(78 / Math.max(span(lons), .01), 30 / Math.max(span(lats), .01), 110 / 1.6));
  const xs = lons.map(x => (x - mid(lons)) * zoom), ys = lats.map(y => (y - mid(lats)) * zoom), at = {};
  const w = Math.max(span(xs) + 32, 110), hh = Math.max(span(ys) + 28, 36), x0 = -w / 2, y0 = -hh / 2;
  points.forEach((p, i) => at[p.call] = [xs[i], ys[i]]);
  const g = s("svg", { class: "map", viewBox: `${x0} ${y0} ${w} ${hh}`, role: "img", "aria-label": label });
  for (const [a, b, strong] of links) if (at[a] && at[b]) g.append(s("line", { x1: at[a][0], y1: at[a][1], x2: at[b][0], y2: at[b][1], stroke: strong ? "#f0a07f" : "#5f8d93", "stroke-width": strong ? .7 : .5 }));
  const f = Math.max(2.6, w / 62);
  // Each callsign goes above or below its mark, or beside it, where it covers
  // no mark and no other callsign.
  const taken = points.map((p, i) => [xs[i] - f * .8, ys[i] - f * .8, xs[i] + f * .8, ys[i] + f * .6]);
  const clear = b => b[0] > x0 && b[2] < x0 + w && b[1] > y0 && b[3] < y0 + hh && !taken.some(t => b[0] < t[2] && b[2] > t[0] && b[1] < t[3] && b[3] > t[1]);
  for (const p of points) {
    const [x, y] = at[p.call], name = p.call + (p.off ? " off" : ""), half = name.length * f * .29;
    g.append(p.role === "station" ? s("circle", { cx: x, cy: y, r: f * .45, fill: p.off ? "none" : p.me ? "#f0a07f" : "#fff", stroke: "#fff", "stroke-width": .3 }) : s("path", { d: `M${x} ${y - f * .8}l${f * .8} ${f * 1.4}h${-f * 1.6}z`, fill: p.off ? "none" : p.role[0] === "b" ? "#fff" : "#9cc3c8", stroke: "#fff", "stroke-width": .3 }));
    const over = [x, y - f * 1.05], under = [x, y + f * 1.65], spots = p.role === "station" ? [over, under] : [under, over];
    for (const n of [1, 2, 3]) spots.push([x + half + f, y + f * (.35 + 1.1 * (n - 1))], [x - half - f, y + f * (.35 + 1.1 * (n - 1))], [x, y - f * (1.05 + 1.1 * n)], [x, y + f * (1.65 + 1.1 * n)]);
    const box = ([a, b]) => [a - half, b - f * .75, a + half, b + f * .2], spot = spots.find(q => clear(box(q))) || spots[0];
    taken.push(box(spot));
    g.append(s("text", { x: spot[0], y: spot[1], "text-anchor": "middle", "font-size": f, "font-family": "Consolas,monospace", "font-weight": 600, fill: p.off ? "#9cc3c8" : "#fff" }, name));
  }
  const unit = zoom * 1.609, size = [100, 50, 20, 10, 5, 2, 1, .5, .2].find(n => n * unit < w / 4) || .1, sx = x0 + f, sy = y0 + hh - f * .8;
  g.append(s("path", { d: `M${sx} ${sy - f * .5}v${f * .5}h${size * unit}v${-f * .5}`, fill: "none", stroke: "#fff", "stroke-width": .3 }), s("text", { x: sx + size * unit + f * .5, y: sy, "font-size": f * .8, fill: "#fff" }, size + (size === 1 ? " mile" : " miles")));
  return g;
}
const meAt = () => ({ call: S.settings.call, role: S.me.role, lat: S.lat, lon: S.lon, me: true });
show.stations = {
  key: () => [S.settings.mode, S.me.neighbors.map(n => [n.call, n.role, n.band, n.use, n.home, n.down, n.wide, n.mailbox, Math.round(n.snr), n.said, Math.round(n.their), n.rate, n.mode, n.step6, Math.round(n.their6 || 0), n.signed, n.lat, n.lon, Math.floor(n.ago / 60)]), S.me.home, S.me.keyChanged, S.map.here, S.map.lat, S.map.lon,
    (S.aprs.positions || []).map(p => [p.call, p.lat, p.lon, p.symbol, p.comment, p.private, p.via, p.speed, p.course, Math.floor(p.ago / 60)])],
  draw(root) {
    const ps = around(), me = S.map.here ? S.map : null, own = (S.aprs.positions || []).find(p => p.call === S.settings.call);
    const where = p => [p.placed && me && !p.me ? far(me, p) : null, p.placed ? h("span", { class: "note place" }, p.lat.toFixed(5) + ", " + p.lon.toFixed(5)) : "Not given", moving(p) ? "Moving " + moving(p) : null].filter(Boolean).map(x => h("div", {}, x));
    const rows = ps.map(p => {
      const ns = S.me.neighbors.filter(n => n.call === p.call), n = ns[0], q = (S.aprs.positions || []).find(x => x.call === p.call) || {};
      const about = [n ? n.role + (n.call === S.me.home ? ", your home cloud" : "") : p.cloud ? "cloud" : "", n && n.mailbox ? "mailbox" : "", n && !n.signed ? "not yet signed" : ""].filter(Boolean).join(", ");
      return [mono(p.call), [about, p.comment, p.secret ? "Not for the internet" : ""].filter(Boolean).map(x => h("div", {}, x[0].toUpperCase() + x.slice(1))), where({ ...p, speed: q.speed, course: q.course }), ns.length ? ns.map(link) : heard(p), ago(p.ago), btn("Write", () => write(p.call))];
    });
    if (own) rows.unshift([mono(own.call), [h("div", {}, "This station"), own.comment ? h("div", {}, own.comment) : null], where({ ...own, me: true, placed: true }), "Its position was last sent " + ago(own.ago), "", ""]);
    root.replaceChildren(...title("stations"), h("p", {}, ps.length ? "Stations heard directly, and those a cloud has passed a position on for. Everyone else is reached through a cloud." : "Nobody heard yet. Stations announce themselves when they start, and every 10 minutes."),
      h("details", { "data-k": "cloud" }, h("summary", {}, "What is a cloud?"), h("p", { class: "note" }, "A cloud is what hams know as a repeater or an iGate: a station that passes messages on for others, or passes positions on to the internet. An area cloud serves the stations near it. A backbone cloud also keeps the routes between clouds. Most clouds hold mail for stations that are off.")),
      ...(S.me.keyChanged || []).map(c => h("p", { class: "err" }, c + " is signing with a different key than the one this station has on file, so what it says about itself and about routes is being ignored. If you know that station was set up again, accept its new key. ", btn("Accept the new key for " + c, () => call("/api/key/accept", { call: c }).then(refresh)))),
      rows.length ? h("div", { class: "people" }, table(["Station", "What it is", "Where", "How it is heard", "Last heard", ""], rows, "")) : "");
  }
};

// ---- routes ----
function logBox(v) { return h("details", { open: page === "region" }, h("summary", {}, "What it has been doing"), h("ol", { class: "steps", reversed: true }, v.log.map(l => h("li", {}, l.text, h("time", {}, ago(l.ago)))))); }
const logKey = v => v.log.map(l => [l.text, Math.floor(l.ago / 60)]);
show.routes = {
  key: () => [S.me.home, S.me.routes, S.me.directory.map(d => [d.call, d.home]), logKey(S.me), S.me.attached],
  draw(root) {
    const r = S.settings.role;
    root.replaceChildren(...title("routes"),
      h("p", {}, r === 2 ? "This station is a backbone cloud, so it keeps a route to every other backbone cloud and the directory of who uses which cloud." : "Your station only needs to know its home cloud. The big tables live on the backbone clouds, which look up the rest of the way."),
      h("div", { class: "box row" }, h("span", {}, "Home cloud: "), S.me.home ? mono(S.me.home) : r === 2 ? "not needed" : "looking for one"),
      r === 2 ? tables(S.me) : r === 1 ? h("div", { class: "stack" }, h("h2", {}, "Stations using this cloud"), h("p", {}, S.me.attached.length ? S.me.attached.join(", ") : "None yet.")) : "", logBox(S.me));
  }
};
function tables(v) {
  return h("div", { class: "cols" }, h("div", { class: "stack" }, h("h2", {}, "Routes between backbone clouds"), table(["To", "Next hop", "Airtime"], v.routes.map(r => [mono(r.to), r.lost ? "no route" : mono(r.via), r.lost ? "" : r.cost.toFixed(1) + " s"]), "None yet.")),
    h("div", { class: "stack" }, h("h2", {}, "Directory: who uses which cloud"), table(["Callsign", "Cloud"], v.directory.map(d => [mono(d.call), mono(d.home)]), "None yet.")));
}

// ---- bulletins ----
// bsel: the cloud, thread and bulletin being looked at. bdraft: a bulletin being
// written. bset: the owner's settings while they are being changed.
const bsel = { cloud: "", thread: 0, n: 0 };
let bdraft = null, bset = null;
async function bact(o) { pblur(); try { await call("/api/board", o); problem = ""; last = ""; await refresh(); return true; } catch (e) { fail(e); return false; } }
function clouds() {
  const all = new Set(S.boards.boards.map(b => b.cloud));
  if (S.me.home) all.add(S.me.home);
  for (const n of S.me.neighbors) if (/cloud|repeater/.test(n.role)) all.add(n.call);
  for (const d of S.me.directory) if (d.home) all.add(d.home);
  return [...all].filter(Boolean);
}
function boardNow() {
  const l = clouds();
  if (!bsel.cloud || (bsel.cloud === S.settings.call && !S.boards.boards.some(b => b.own))) bsel.cloud = (S.boards.boards[0] || {}).cloud || S.me.home || l[0] || "";
  return S.boards.boards.find(b => b.cloud === bsel.cloud);
}
const kb = n => n < 1000 ? n + " characters" : (n / 1000).toFixed(1) + " thousand characters";
function bstatus(m) {
  if (m.withdrawn) return "Being taken back";
  return { waiting: "Waiting on this computer", sending: "On its way", held: "Waiting in the mailbox at " + m.heldAt, delivered: "Taken by " + m.cloud, expired: "Not put up" }[m.status] || "";
}
show.board = {
  key: () => [S.boards, S.settings.board, S.settings.role, S.settings.txOff, S.me.home, clouds(), bsel, bdraft && bdraft.id, arm].map((x, i) => i ? x : { ...x, boards: x.boards.map(b => ({ ...b, ago: Math.floor(b.ago / 60) })) }),
  draw(root) {
    const B = S.boards, cur = boardNow(), own = cur && cur.own, here = bsel.cloud;
    const asking = B.asking && B.asking === here, note = B.notes[here];
    if (cur && bsel.thread && !cur.threads.some(t => t.id === bsel.thread)) bsel.thread = 0;
    const posts = cur ? cur.posts.filter(p => !bsel.thread || p.thread === bsel.thread) : [];
    const post = cur && cur.posts.find(p => p.n === bsel.n);
    const tname = id => ((cur && cur.threads.find(t => t.id === id)) || {}).name || "Thread " + id;
    const sel = h("select", { "data-k": "bcloud", "aria-label": "Cloud", onchange: () => {
      if (sel.value === "+") { bsel.other = true; } else { bsel.cloud = sel.value; bsel.other = false; }
      bsel.thread = bsel.n = 0; bdraft = null; pblur(); draw(true);
    } }, [...new Set([...(here ? [here] : []), ...clouds()])].map(c => h("option", { value: c }, c === S.settings.call ? c + " (this station)" : c)), h("option", { value: "+" }, "Another cloud…"));
    sel.value = bsel.other ? "+" : here;
    const other = bsel.other ? h("form", { class: "row", onsubmit: async e => { e.preventDefault(); const c = oi.value.trim().toUpperCase(); if (await bact({ action: "get", cloud: c })) { bsel.cloud = c; bsel.other = false; draw(true); } } }) : null;
    const oi = h("input", { maxlength: 12, spellcheck: "false", autocomplete: "off", "aria-label": "Callsign of the cloud", placeholder: "Callsign", "data-k": "bother" });
    if (other) other.append(oi, h("button", { type: "submit", class: "b main" }, "Get titles"));
    const line = asking ? (B.titles ? "Asking " + here + " for its titles. " : "Fetching the bulletin from " + here + ". ") + (B.sent ? "Waiting for the answer." : "Waiting for a quiet moment on the channel.")
      : note ? note.text : own ? "" : cur ? "" : here ? "The titles on " + here + " have not been fetched yet." : "No cloud has been heard yet.";
    const left = h("div", { class: "stack" },
      h("div", { class: "row pickcloud" }, sel, own || bsel.other || !here ? null : btn(cur ? "Get new titles" : "Get titles", () => bact({ action: "get", cloud: here }), { main: !cur, disabled: !!asking || S.settings.txOff })),
      other,
      line || cur && !own ? h("p", { class: note && note.bad && !asking ? "err" : "note", role: "status" }, line, cur && !own ? (line ? " " : "") + "Titles last checked " + ago(cur.ago) + "." : "") : null,
      S.settings.txOff && !own ? h("p", { class: "note" }, "Transmit is off, so a cloud cannot be asked. Titles and bulletins already fetched can be read.") : null,
      cur && cur.threads.length > 1 ? h("div", { class: "row", role: "group", "aria-label": "Threads" }, btn("All", () => { bsel.thread = 0; draw(true); }, { on: !bsel.thread }), cur.threads.map(t => btn(t.name, () => { bsel.thread = t.id; draw(true); }, { on: bsel.thread === t.id }))) : null,
      cur ? posts.length ? h("div", { class: "list" }, posts.map(p => h("button", { type: "button", "data-k": "b" + p.n, "aria-pressed": String(p.n === bsel.n), onclick: () => { bsel.n = p.n; bdraft = null; draw(true); } },
        h("span", { class: "top" }, mono(p.from), h("span", {}, when(p.time))), h("span", { class: "subj" }, p.title),
        h("span", { class: "st" }, [tname(p.thread), p.asked ? "being fetched" : p.have ? "" : kb(p.size) + ", not fetched"].filter(Boolean).join(" · "))))) : h("p", {}, "No bulletins here.") : null);
    let right = $("bwrite");
    if (bdraft) { if (!right || right.dataset.id !== String(bdraft.id)) right = bcompose(cur); }
    else if (post) right = h("article", { class: "stack" }, h("h2", {}, post.title),
      h("p", { class: "note" }, "From ", mono(post.from), " in " + tname(post.thread) + ", " + new Date(post.time * 1000).toLocaleString([], { dateStyle: "medium", timeStyle: "short" }) + ". Comes down in " + post.days + (post.days === 1 ? " day." : " days.")),
      post.have ? h("p", { class: "body" }, post.body) : h("div", { class: "stack" }, h("p", {}, post.asked ? "The bulletin is being fetched. It appears here when it arrives." : "Only the title has been fetched so far. The bulletin is " + kb(post.size) + " long."),
        btn("Fetch it", () => bact({ action: "read", cloud: here, n: post.n }), { main: true, disabled: post.asked || S.settings.txOff })),
      post.have ? h("p", { class: post.key === "changed" ? "err" : "note" }, { same: "Signed with the key this station knows for " + post.from + ".", new: "Signed. This station has not had mail from " + post.from + " yet, so it cannot say whether the key is the usual one.", changed: "Warning: signed with a different key than the one this station knows for " + post.from + "." }[post.key]) : null,
      h("div", { class: "row" }, post.from !== S.settings.call ? btn("Write to " + post.from, () => write(post.from, [..."Re: " + post.title].slice(0, 60).join(""))) : null,
        own ? btn(arm === "rm" + post.n ? "Press again to remove it" : "Remove from the board", () => { if (confirmOnce("rm" + post.n)) { bsel.n = 0; bact({ action: "remove", n: post.n }); } }) : null,
        own && post.from !== S.settings.call ? btn(arm === "bl" + post.n ? "Press again to block " + post.from : "Block " + post.from, () => { if (confirmOnce("bl" + post.n)) bact({ action: "block", call: post.from }); }) : null));
    else right = h("p", { class: "note" }, posts.length ? "Pick a title to read the bulletin." : "");
    root.replaceChildren(h("div", { class: "row between" }, h("h1", {}, "Bulletins"), btn("Write a bulletin", () => { bdraft = { id: Date.now() }; draw(true); }, { main: true, disabled: !cur || !cur.threads.length })),
      h("p", {}, "A cloud (repeater) can keep a board of bulletins that anyone may read. Your station fetches the titles first, then only the bulletins you pick."),
      h("div", { class: "cols" }, left, h("div", { class: "wide" }, right)),
      B.mine.length ? h("div", { class: "stack" }, h("h2", {}, "Bulletins you sent"), table(["Title", "Cloud", "Where it is", ""], B.mine.map(m => [m.title, mono(m.cloud), h("span", {}, bstatus(m), m.status === "delivered" && !m.withdrawn ? h("span", { class: "note" }, " If its owner checks new stations first, it shows after that.") : m.status === "expired" && !m.withdrawn && m.step ? h("span", { class: "note" }, " " + m.step + ".") : null),
        m.withdrawn ? "" : btn(m.status === "expired" ? "Clear" : arm === "w" + m.id ? "Press again to take it back" : "Take it back", () => { if (m.status === "expired" || confirmOnce("w" + m.id)) bact({ action: "withdraw", id: m.id }); })]), "")) : "",
      S.settings.role ? bwaiting() : "");
  }
};
function bcompose(cur) {
  const err = h("p", { class: "err", role: "alert", hidden: true }), size = h("p", { class: "note" });
  const thread = h("select", {}, cur.threads.map(t => h("option", { value: t.id }, t.name))); if (bsel.thread) thread.value = bsel.thread;
  const days = h("select", {}, [[1, "1 day"], [3, "3 days"], [7, "1 week"], [14, "2 weeks"], [30, "30 days"]].map(([d, t]) => h("option", { value: d }, t))); days.value = 14;
  const title = h("input", { maxlength: 60, required: true }), body = h("textarea", { rows: 8, required: true });
  const go = h("button", { type: "submit", class: "b main" }, cur.own ? "Put it up" : "Send to " + cur.cloud);
  const count = () => { const n = [...body.value].length; size.textContent = n.toLocaleString() + " of 2,000 characters."; go.disabled = n > 2000; }; body.addEventListener("input", count); count();
  const f = h("form", { id: "bwrite", class: "stack", "data-id": bdraft.id, onsubmit: async e => {
    e.preventDefault(); go.disabled = true; err.hidden = true;
    try { await call("/api/board", { action: "post", cloud: cur.cloud, thread: +thread.value, days: +days.value, title: title.value, body: body.value }); bdraft = null; f.remove(); bsel.n = 0; last = ""; await refresh(); }
    catch (x) { err.textContent = x.message; err.hidden = false; go.disabled = false; }
  } }, h("h2", {}, "New bulletin on " + cur.cloud),
    h("label", { class: "f" }, "Thread", thread), h("label", { class: "f" }, "Title", title), h("label", { class: "f" }, "Bulletin", body), size,
    h("label", { class: "f" }, "Take it down after", days),
    h("p", { class: "note" }, "Anyone can read a bulletin. Keep it to things of interest to radio amateurs. You may offer your own ham gear for sale, but not on a regular basis."), err,
    h("div", { class: "row" }, go, btn("Cancel", () => { bdraft = null; f.remove(); draw(true); })));
  return f;
}
// bwaiting is what only the owner of a cloud sees.
const bname = id => (S.settings.board.threads[id - 1] || {}).name || "thread " + id;
function bwaiting() {
  const l = S.boards.waiting;
  return h("div", { class: "stack" }, l.length ? [h("h2", {}, "Waiting for your approval"), l.map(m => h("div", { class: "box stack" },
      h("p", {}, h("strong", {}, m.title), " from ", mono(m.from), " for " + bname(m.thread) + ", " + when(m.time)), h("p", { class: "body" }, m.body),
      m.why === "changed" ? h("p", { class: "err" }, "Signed with a different key than when you last approved " + m.from + ".") : null,
      h("div", { class: "row" }, btn("Approve", () => bact({ action: "approve", id: m.id }), { main: true }), btn("Reject", () => bact({ action: "reject", id: m.id })), btn("Block " + m.from, () => bact({ action: "block", call: m.from })))))] : null,
    h("p", { class: "note" }, S.settings.board.on ? "Your cloud's own board is on. " : "Your cloud can keep a board of its own. It is off now. ", h("button", { type: "button", class: "link", onclick: () => go("boardset") }, "Board settings")));
}
show.boardset = { key: () => [S.settings.board, S.settings.role, S.boards.blocked], draw(root) { root.replaceChildren(...title("boardset"), bowner()); } };
function bowner() {
  const B = S.boards, c = S.settings.board, d = bset || (bset = JSON.parse(JSON.stringify(c)));
  const save = async o => { pblur(); try { await call("/api/settings", { board: { ...d, ...o } }); bset = null; problem = ""; } catch (e) { fail(e); return; } last = ""; await refresh(); };
  return h("div", { class: "stack" }, h("h2", {}, "The board on this cloud"),
    h("p", { class: "box" }, h("strong", {}, c.on ? "Your board is on. " : "Your board is off. "), "You answer for what your cloud sends on the air. You can remove any bulletin and block any station."),
    h("form", { class: "stack threads", onsubmit: e => { e.preventDefault(); save({}); } },
      h("h3", {}, "Threads"), h("p", { class: "note" }, "Name each one as you like. One is enough. A thread that is off is hidden, and its bulletins come back if you switch it on again before they expire."),
      d.threads.map((t, i) => h("div", { class: "row" }, h("input", { value: t.name, maxlength: 24, "aria-label": "Name of thread " + (i + 1), placeholder: "Thread " + (i + 1), "data-k": "bt" + i, oninput: e => { t.name = e.target.value; } }), check("On", t.on, v => { t.on = v; }, "bo" + i))),
      check("Check a new station’s first bulletin before it goes up", d.approve, v => { d.approve = v; }, "bappr"),
      h("div", { class: "row" }, c.on ? [h("button", { type: "submit", class: "b main" }, "Save"), btn("Switch the board off", () => save({ on: false }))] : [btn("Switch the board on", () => save({ on: true }), { main: true }), h("button", { type: "submit", class: "b" }, "Save without switching on")])),
    B.blocked.length ? h("div", { class: "row" }, h("h3", {}, "Blocked"), B.blocked.map(x => btn("Unblock " + x, () => bact({ action: "unblock", call: x })))) : null);
}

// ---- positions ----
const symbols = [["\\(", "Cloud"], ["/-", "House"], ["/>", "Car"], ["/k", "Truck"], ["/[", "Person on foot"], ["/;", "Campsite"], ["/Y", "Boat"], ["/#", "Repeater"], ["/r", "Tower"]];
// What is being typed is kept here, so a redraw does not undo it.
let pdraft = null;
const pfresh = () => { const a = S.settings.aprs; return { lat: a.lat || a.lon ? String(a.lat) : "", lon: a.lat || a.lon ? String(a.lon) : "", symbol: a.symbol, comment: a.comment, meshOnly: a.meshOnly, minutes: String(a.minutes), hops: String(a.hops), follow: a.follow, login: a.login, server: a.server, block: a.block }; };
// The place may come from a GPS. gpsList is what this computer has, asked for
// when the screen is opened, because looking takes a moment.
let gpsList = null, gpsLine = null;
async function loadGPS() { gpsList = gpsList || []; try { gpsList = await call("/api/gps"); } catch (e) { fail(e); } last = ""; draw(true); }
const ways = ["north", "northeast", "east", "southeast", "south", "southwest", "west", "northwest"];
const moving = p => p.speed >= 1.4 ? Math.round(p.speed * 2.237) + " mph " + ways[Math.round(p.course / 45) % 8] : "";
const gpsText = g => (g.status || "") + (g.ok ? " " + g.lat.toFixed(5) + ", " + g.lon.toFixed(5) + (moving(g) ? ", moving " + moving(g) : "") + (g.sats ? ", from " + g.sats + " satellites" : "") + "." : "");
// liveGPS keeps the line current without redrawing the screen.
function liveGPS() { if (!S || !S.aprs) return; if (page === "positions" && gpsLine && gpsLine.isConnected) { const t = gpsText(S.aprs.gps || {}); if (gpsLine.textContent !== t) gpsLine.textContent = t; } }
async function setGPS(id, more) { pblur(); try { await call("/api/settings", { aprs: { gps: id, ...more } }); if (more) Object.assign(pdraft, { lat: String(more.lat), lon: String(more.lon) }); problem = ""; } catch (e) { fail(e); } last = ""; await refresh(); }
const pbody = d => { const n = (t, what) => { const v = Number(t); if (!String(t).trim() || !isFinite(v)) throw new Error("Enter the " + what + " as a number, such as " + (what === "latitude" ? "44.05823" : "-121.31531") + ". West and south are negative."); return v; };
  return { ...(S.settings.aprs.gps ? { follow: d.follow } : { lat: n(d.lat, "latitude"), lon: n(d.lon, "longitude") }), symbol: d.symbol, comment: d.comment, meshOnly: d.meshOnly, minutes: +d.minutes, hops: +d.hops }; };
// fromUTM reads a UTM place such as "10T 634960 4879840" (WGS 84). The letter
// is a latitude band: N and later lie north of the equator. It is null for
// anything else, and for a place that is not in the band named.
function fromUTM(t) {
  const m = /^\s*(\d{1,2})\s*([C-HJ-NP-X])[\s,]+(\d{6}(?:\.\d+)?)\s*m?\s*E?[\s,]+(\d{1,8}(?:\.\d+)?)\s*m?\s*N?\s*$/i.exec(t);
  if (!m || +m[1] < 1 || +m[1] > 60) return null;
  const a = 6378137, e = .00669437999014, band = "CDEFGHJKLMNPQRSTUVWX".indexOf(m[2].toUpperCase()), north = band >= 10;
  const x = +m[3] - 500000, y = north ? +m[4] : +m[4] - 1e7, e2 = e / (1 - e), g = (1 - Math.sqrt(1 - e)) / (1 + Math.sqrt(1 - e));
  const u = y / .9996 / (a * (1 - e / 4 - 3 * e * e / 64 - 5 * e ** 3 / 256));
  const p = u + (3 * g / 2 - 27 * g ** 3 / 32) * Math.sin(2 * u) + (21 * g * g / 16 - 55 * g ** 4 / 32) * Math.sin(4 * u) + 151 * g ** 3 / 96 * Math.sin(6 * u) + 1097 * g ** 4 / 512 * Math.sin(8 * u);
  const T = Math.tan(p) ** 2, C = e2 * Math.cos(p) ** 2, w = 1 - e * Math.sin(p) ** 2, N = a / Math.sqrt(w), R = a * (1 - e) / w ** 1.5, D = x / (N * .9996);
  const lat = p - N * Math.tan(p) / R * (D * D / 2 - (5 + 3 * T + 10 * C - 4 * C * C - 9 * e2) * D ** 4 / 24 + (61 + 90 * T + 298 * C + 45 * T * T - 252 * e2 - 3 * C * C) * D ** 6 / 720);
  const lon = (D - (1 + 2 * T + C) * D ** 3 / 6 + (5 - 2 * C + 28 * T - 3 * C * C + 8 * e2 + 24 * T * T) * D ** 5 / 120) / Math.cos(p);
  const q = { lat: lat * 180 / Math.PI, lon: lon * 180 / Math.PI + +m[1] * 6 - 183 }, low = band * 8 - 80;
  return q.lat >= low - .1 && q.lat <= low + (band === 19 ? 12 : 8) + .1 ? q : null;
}
const pblur = () => { if (document.activeElement) document.activeElement.blur(); }; // a screen is not redrawn under someone's typing
async function psave(o) { pblur(); try { await call("/api/settings", { aprs: typeof o === "function" ? o() : o }); pdraft = null; problem = ""; } catch (e) { fail(e); } last = ""; await refresh(); }
show.positions = {
  key: () => { const a = S.aprs || {}; return [S.settings.aprs, S.settings.txOff, !!(a.gps && a.gps.ok)]; },
  draw(root) {
    const c = S.settings, a = c.aprs, v = S.aprs || {}, d = pdraft || (pdraft = pfresh());
    const txt = (k, o) => h("input", { value: d[k], spellcheck: "false", autocomplete: "off", "data-k": "p" + k, ...o, oninput: e => { d[k] = e.target.value; } });
    const pick = (k, l) => { if (!l.some(x => x[0] === d[k])) l = [...l, [d[k], d[k]]]; const e = h("select", { "data-k": "p" + k, onchange: () => { d[k] = e.value; } }, l.map(([x, t]) => h("option", { value: x }, t))); e.value = d[k]; return e; };
    if (!gpsList) setTimeout(loadGPS);
    const g = v.gps || {}, list = [["", "Typed in by hand"], ["auto", "A GPS: whichever is found"], ...(gpsList || []).map(x => [x.id, x.label])];
    if (!list.some(x => x[0] === a.gps)) list.push([a.gps, a.gps.replace(/^port:/, "") + (g.ok || !gpsList ? "" : " (not plugged in)")]);
    const from = h("select", { "data-k": "pgps", onchange: () => setGPS(from.value) }, list.map(([x, t]) => h("option", { value: x }, t))); from.value = a.gps;
    gpsLine = a.gps ? h("span", {}, gpsText(g)) : null;
    const utm = h("input", { spellcheck: "false", autocomplete: "off", "data-k": "putm", placeholder: "10T 634960 4879840", oninput: () => {
      const q = fromUTM(utm.value); utmErr.textContent = q || !utm.value.trim() ? "" : "Give the zone with its letter, then easting and northing in metres, such as 10T 634960 4879840.";
      if (q) ["lat", "lon"].forEach(k => { d[k] = q[k].toFixed(5); root.querySelector(`[data-k=p${k}]`).value = d[k]; });
    } }), utmErr = h("p", { class: "note", role: "status" });
    const put = a.share ? "Your position is being shared. " : "Your position is not shared. ";
    root.replaceChildren(...title("positions"), h("p", { class: "box" }, h("strong", {}, put), "Sharing tells everyone who can hear the mesh exactly where you are. An internet cloud (iGate) may put it on public maps such as aprs.fi, which keeps it for up to two years and does not remove it on request."),
        h("form", { class: "stack", onsubmit: e => { e.preventDefault(); psave(() => pbody(d)); } }, h("div", { class: "cols" }, h("div", { class: "stack" }, h("h2", {}, "Where this station is"),
          h("label", { class: "f" }, "Where the place comes from", from),
          h("div", { class: "row" }, btn("Look for GPS units again", loadGPS)),
          (gpsList || []).some(x => x.id.startsWith("port:")) ? h("p", { class: "note" }, "“Whichever is found” uses only units that say they are a GPS. Pick a port yourself if yours does not. Never pick a radio's cable: opening its port can key the radio for a moment.") : null,
          a.gps ? [h("p", { class: "box" }, h("strong", {}, g.ok ? "The GPS has a place. " : "No place from the GPS yet. "), gpsLine),
            check("Report more often while moving: about every 3 minutes on the highway, and at turns and stops", d.follow, x => { d.follow = x; }, "pfollow"),
            g.ok ? h("div", { class: "row" }, btn("Keep this place and stop using the GPS", () => { const q = S.aprs.gps; if (q.ok) setGPS("", { lat: +q.lat.toFixed(5), lon: +q.lon.toFixed(5) }); })) : null] : [
          h("div", { class: "pair" }, h("label", { class: "f" }, "Latitude (south is negative)", txt("lat", { placeholder: "44.05823", maxlength: 20 })),
            h("label", { class: "f" }, "Longitude (west is negative)", txt("lon", { placeholder: "-121.31531", maxlength: 20 }))),
          h("label", { class: "f" }, "Or UTM: zone, easting and northing, in WGS 84", utm), utmErr]),
          h("div", { class: "stack" }, h("h2", {}, "What is sent"),
          h("label", { class: "f" }, "Map symbol", pick("symbol", symbols)),
          h("label", { class: "f" }, "Comment, up to 43 characters", txt("comment", { maxlength: 43 })),
          h("label", { class: "f" }, a.gps && d.follow ? "While standing still, send it every" : "Send it every", pick("minutes", [["10", "10 minutes"], ["20", "20 minutes"], ["30", "30 minutes"], ["60", "hour"], ["120", "2 hours"]])),
          h("label", { class: "f" }, "Hop limit", pick("hops", [["1", "1: stations that hear you"], ["2", "2: one cloud passes it on"], ["3", "3: two clouds pass it on"], ["4", "4: three clouds pass it on"]])),
          check("For the mesh only: ask internet clouds (iGates) not to put it on the internet", d.meshOnly, x => { d.meshOnly = x; }, "pmesh"))),
          h("div", { class: "row" }, a.share ? [h("button", { type: "submit", class: "b main" }, "Save"), btn("Stop sharing", () => psave({ share: false }))] : [btn("Start sharing my position", () => psave(() => ({ ...pbody(d), share: true })), { main: true }), h("button", { type: "submit", class: "b" }, "Save without sharing")]),
          a.share && c.txOff ? h("p", { class: "note" }, "Transmit is off, so nothing goes on the air. The position will go out within a minute or so of your switching transmit on.") : null));
  }
};
show.igate = {
  key: () => { const a = S.aprs || {}; return [S.settings.aprs, S.settings.mode, S.settings.call, a.haveCode, a.gate, a.messages]; },
  draw(root) {
    const c = S.settings, a = c.aprs, v = S.aprs || {}, real = c.mode === "radio", d = pdraft || (pdraft = pfresh());
    const txt = (k, o) => h("input", { value: d[k], spellcheck: "false", autocomplete: "off", "data-k": "p" + k, ...o, oninput: e => { d[k] = e.target.value; } });
    const code = h("input", { type: "password", autocomplete: "off", "aria-label": "APRS-IS passcode", inputmode: "numeric", maxlength: 5 });
    const saveCode = async t => { pblur(); try { await call("/api/aprs/passcode", { passcode: t }); code.value = ""; problem = ""; } catch (e) { fail(e); } last = ""; await refresh(); };
    root.replaceChildren(...title("igate"),
        h("div", { class: "stack narrow" },
          h("p", {}, "With this on, a station that has internet passes the positions it hears to APRS-IS, the network aprs.fi reads. It goes one way unless you also pass on messages, below. You answer for what your iGate passes on."),
          h("p", { class: "box" }, h("strong", {}, a.gate ? "The iGate is on. " : "The iGate is off. "), v.gate && v.gate.status || "", v.gate && v.gate.on ? " Reports passed on: " + v.gate.sent + "." : "", v.gate && v.gate.late ? " Refused because the sender's clock, or this one, is more than 15 minutes off: " + v.gate.late + "." : ""),
          h("form", { class: "stack", onsubmit: e => { e.preventDefault(); if (code.value) saveCode(code.value); } },
            h("label", { class: "f" }, v.haveCode ? "APRS-IS passcode (one is saved; type a new one to replace it)" : "APRS-IS passcode for your callsign", code),
            h("div", { class: "row" }, h("button", { type: "submit", class: "b" }, "Save passcode"), v.haveCode ? btn("Remove passcode", () => saveCode("")) : null),
            h("p", { class: "note" }, "It is kept in a file of its own on this computer and never shown again. APRS-IS itself does not encrypt it.")),
          h("label", { class: "f" }, "Log in as (empty for " + c.call + "). It must not be in use by another APRS program", txt("login", { maxlength: 9, placeholder: c.call })),
          h("label", { class: "f" }, "Server (empty for " + (v.server || "the usual one") + ")", txt("server", { placeholder: v.server })),
          h("div", { class: "row" }, a.gate ? [btn("Save", () => psave({ login: d.login, server: d.server })), btn("Switch the iGate off", () => psave({ gate: false }))] : btn("Switch the iGate on", () => psave({ gate: true, login: d.login, server: d.server }), { main: true, disabled: !v.haveCode })),
          real ? null : h("p", { class: "note" }, "It connects only when SkyHop73 runs a real radio. Going on a real radio switches sharing and the iGate off, so choose them again there."),
          igateMessages(a, v, d, txt)));
  }
};

function igateMessages(a, v, d, txt) {
  const m = v.messages || { log: [], served: [] }, words = { waiting: "Waiting", confirmed: "Confirmed", failed: "Not confirmed", owed: "Delivered", done: "Delivered", stopped: "Stopped" };
  return [h("h2", {}, "Messages to and from APRS"),
    h("p", {}, "With this on too, anyone on APRS can write to a SkyHop73 station near you, and your stations can write back. What comes in goes out on your radio, and only while transmit is on."),
    h("p", { class: "box" }, h("strong", {}, a.messages ? a.gate ? "Messages are passed on. " : "Messages start when the iGate is on. " : "Messages are not passed on. "), a.messages && m.on ? "From APRS, delivered: " + m.in + ". To APRS, confirmed: " + m.out + ". Refused: " + m.refused + ". Stations served: " + m.served.join(", ") + "." : ""),
    h("p", { class: "note" }, h("strong", {}, "You answer for what strangers send through it. "), "By FCC rule 97.219, the first station to pass a message on must know who sent it or accept responsibility for what it says, and a callsign on APRS proves little. Look at the list below now and then, and block whoever does not belong on the air. At most 1 message a minute and 10 an hour go to one station, 10 an hour come from one sender, and 30 an hour are let in altogether."),
    h("label", { class: "f" }, h("span", {}, "Take nothing from", h("span", { class: "more" }, "Callsigns with spaces between. One without a number blocks all its numbers.")), txt("block", {})),
    h("div", { class: "row" }, a.messages ? [btn("Save blocked callsigns", () => psave({ block: d.block })), btn("Stop passing on messages", () => psave({ messages: false }))] : btn("Pass on messages both ways", () => psave({ messages: true, block: d.block }), { main: true, disabled: !a.gate })),
    m.log.length ? table(["From", "To", "Message", "What became of it", "When"], m.log.map(l => [mono(l.from + (l.fromAprs ? " on APRS" : "")), mono(l.to + (l.fromAprs ? "" : " on APRS")), l.text, (words[l.state] || l.state) + (l.note ? ": " + l.note : ""), when(new Date(l.at) / 1000)]), "") : null];
}

// ---- radio and setup ----
function setupForm() {
  const c = S.settings, err = h("p", { class: "err", role: "alert", hidden: true });
  const callI = h("input", { value: c.call, maxlength: 12, required: true, spellcheck: "false", autocomplete: "off" });
  const mode = h("select", { onchange: () => sync() }, h("option", { value: "practice" }, "A made-up region on this computer"), h("option", { value: "join" }, "The practice channel on another computer"), h("option", { value: "radio" }, "A real radio, through a modem")); mode.value = c.mode;
  const join = h("input", { value: c.join, placeholder: "192.168.1.20", spellcheck: "false" });
  const role = h("select", {}, ["Station", "Area cloud (area repeater)", "Backbone cloud (backbone repeater)"].map((t, i) => h("option", { value: i }, t))); role.value = c.role;
  const place = h("select", {}, S.places.map((p, i) => h("option", { value: i }, p.Name))); place.value = c.place;
  const joinRow = h("label", { class: "f" }, "Address shown on the other computer", join);
  const placeRow = h("label", { class: "f" }, "Where it stands on the practice map", place);
  const realNote = h("p", { class: "box" }, "On a real radio, transmit starts switched off. Choose the sound card and how the radio is keyed under Setup, Radio, then switch transmit on yourself when you are ready.");
  const sync = () => { joinRow.hidden = mode.value !== "join"; placeRow.hidden = realNote.hidden = false; placeRow.hidden = mode.value === "radio"; realNote.hidden = mode.value !== "radio" || c.mode === "radio"; }; sync();
  const go = h("button", { type: "submit", class: "b main" }, "Save setup");
  return h("form", { id: "setup", class: "stack", onsubmit: async e => {
    e.preventDefault(); go.disabled = true; err.hidden = true;
    try { await call("/api/settings", { call: callI.value, mode: mode.value, join: join.value, role: +role.value, place: +place.value }); rdraft = {}; if (document.activeElement) document.activeElement.blur(); const was = S.settings.mode; draw.top = last = ""; await refresh(); if (was !== "radio" && S.settings.mode === "radio" && S.settings.guide) { gopen = null; return go("guide"); } }
    catch (x) { err.textContent = x.message; err.hidden = false; }
    go.disabled = false;
  } }, h("h2", {}, "This station"),
    h("label", { class: "f" }, "Your callsign", callI), h("label", { class: "f" }, "Connect to", mode), joinRow, h("label", { class: "f" }, "This station is", role), placeRow, realNote, err, h("div", { class: "row" }, go));
}
const check = (text, on, f, k, more) => h("label", { class: "c" }, h("input", { type: "checkbox", checked: on, "data-k": k, onchange: e => f(e.target.checked) }), h("span", {}, text, more ? h("span", { class: "more" }, more) : null));
// field is a labelled box with an explanation under its name.
const field = (name, more, box) => h("label", { class: "f" }, h("span", {}, name, h("span", { class: "more" }, more)), box);
// The real-radio form keeps what is being chosen here, so a redraw while
// the modem reports does not undo it.
let rdev = null, rdevErr = "", rdraft = {}, rsaving = false;
async function loadDevices() {
  try { rdev = await call("/api/radio/devices"); rdevErr = ""; } catch (e) { rdev = { in: [], out: [], cm108: [] }; rdevErr = e.message; }
  last = ""; draw(true);
}
const radios = () => [S.settings.radio || {}, ...(S.settings.moreRadios || [])];
// saveRadio changes one radio and leaves the others as they are.
const saveRadio = (i, patch) => { const all = radios(); all[i] = { ...all[i], ...patch }; return call("/api/settings", i ? { moreRadios: all.slice(1) } : { radio: all[0] }); };
async function setRadio(i, patch) { try { await saveRadio(i, patch); problem = ""; } catch (e) { fail(e); } last = ""; await refresh(); }
async function addRadio() {
  const n = radios().length;
  try {
    await call("/api/settings", { ...(n === 1 && !S.settings.radio.name ? { radio: { ...S.settings.radio, name: S.settings.radio.band === "hf" ? "HF" : S.settings.radio.group === "uhf" ? "UHF" : "VHF" } } : {}), moreRadios: [...(S.settings.moreRadios || []), { name: n === 1 && S.settings.radio.band !== "hf" ? "HF" : "Radio " + (n + 1), band: n === 1 && S.settings.radio.band !== "hf" ? "hf" : "", kind: S.radio.builtin ? "builtin" : "kiss", addr: S.radio.builtin ? "" : "127.0.0.1:8002", off: true }] });
    ropen = n; problem = "";
  } catch (e) { fail(e); }
  rdraft = {}; last = ""; await refresh();
}
async function removeRadio(i) {
  if (!confirmOnce("radio" + i)) return;
  const all = radios(); all.splice(i, 1);
  try { await call("/api/settings", { radio: all[0], moreRadios: all.slice(1) }); problem = ""; } catch (e) { fail(e); }
  rdraft = {}; ropen = -1; last = ""; await refresh();
}
let ropen = -1; // the radio whose setup is open, when there are several
const catBauds = { yaesu: 38400, icom: 19200, kenwood: 9600 };
// What to set on the radio itself. The menu numbers are from the makers' manuals.
const rigNotes = {
  yaesu: ["Yaesu FTDX3000", ["One USB cable carries the sound, the keying and the commands. On Windows, install the Silicon Labs CP210x driver first. The radio then shows up as two serial ports: use the one called “Enhanced”.",
    "Menu 037 CAT SELECT: USB. Menu 038 CAT RATE: 38400. Menu 040 CAT RTS: DISABLE.",
    "Menu 075 DATA IN SELECT: USB. Menu 077 DATA OUT LEVEL: start at 1, because its sound is loud.",
    "Menu 043 TX TIME OUT TIMER: 5 minutes, so that the radio lets go by itself if the computer ever stops in the middle of a transmission.",
    "Mode DATA-USB, speech processor off. Choose “USB Audio CODEC” for both sound cards here."]],
  icom: ["Icom IC-7300", ["One USB cable carries the sound, the keying and the commands. On Windows, install Icom's USB driver first.",
    "MENU, SET, Connectors: DATA MOD: USB. CI-V Address: 94h, unless it has been changed.",
    "CI-V USB Port: Unlink from [REMOTE], and CI-V USB Baud Rate the same as chosen here. With “Auto”, any speed will do.",
    "If Winlink or another program already works with this radio, change nothing on the radio. Choose the same port and speed here as in that program.",
    "Mode USB-D with the widest filter (FIL1, 3.0 kHz), speech compressor off. Choose “USB Audio CODEC” for both sound cards here."]],
  kenwood: ["Kenwood", ["The radio's menus must take the transmit sound from USB, or from the data socket, when it is keyed by command. The speed here must match the radio's menu."]],
  rigctld: ["Hamlib's rigctld", ["For radios not listed here. Start rigctld yourself for your model and enter its address."]],
};
// The bands, in the order they are used where several reach a station.
const bandPicks = hf => [["uhf", "UHF, on FM: 70 cm and up"], ["", "VHF high band, on FM: 2 m or 220 MHz"], ["low", "VHF low band, on FM: 6 m"], ...(hf ? [["hf", "HF, on single sideband"]] : [])];
// radioKit is what the radio form and the guide both build their boxes from.
function radioKit(i) {
  const c = radios()[i] || {}, many = radios().length > 1;
  const from = c => ({ name: c.name || "", use: c.band === "hf" ? "hf" : c.group || "", turns: !!c.turns, kind: c.kind || (S.radio.builtin ? "builtin" : "kiss"), addr: c.addr || "", in: c.in || "default", out: c.out || "default", ptt: c.ptt || "none", comPort: c.comPort || "", comLine: c.comLine || "rts", gpio: c.gpio || 3, chip: c.chip || "", cat: c.cat || "yaesu", catBaud: String(c.catBaud || catBauds[c.cat || "yaesu"] || 0), catAddr: c.catAddr || "94", txLevel: c.txLevel || 60, txDelay: c.txDelay || 300, voxLead: c.voxLead || 550, voxTail: c.voxTail || 500, fastAt: c.fastAt || 20, center: String(c.center || 2400), wide6: !!c.wide6, sense: !!c.sense, cwId: !!c.cwId });
  if (!rdraft[i]) rdraft[i] = from(c);
  const d = rdraft[i], hf = d.use === "hf";
  const again = () => { last = ""; draw(true); };
  const sel = (k, opts) => { const e = h("select", { "data-k": "r" + i + k, onchange: () => { d[k] = e.value; if (k === "cat") d.catBaud = String(catBauds[d.cat] || 0); last = ""; draw(true); } }, opts.map(([v, t]) => h("option", { value: v }, t))); e.value = d[k]; return e; };
  const txt = (k, ph, num) => h("input", { value: d[k], placeholder: ph, spellcheck: "false", "data-k": "r" + i + k, inputmode: num ? "numeric" : null, oninput: e => { d[k] = num ? +e.target.value || 0 : e.target.value; } });
  const cards = (k, list) => { const l = (list || []).map(x => [x.id, x.name]); if (!l.some(x => x[0] === d[k])) l.push([d[k], d[k] + " (not connected now)"]); return sel(k, l); };
  const changed = JSON.stringify(d) !== JSON.stringify(from(c)), patch = () => { const { use, ...r } = d; return { ...r, band: use === "hf" ? "hf" : "", group: use === "hf" ? "" : use, center: +d.center, catBaud: d.ptt === "cat" ? +d.catBaud : 0 }; };
  if (d.kind === "builtin" && !rdev) loadDevices();
  return { c, d, hf, again, sel, txt, cards, changed, patch };
}
function soundPart({ sel, cards }) {
  return [rdevErr ? h("p", { class: "err" }, rdevErr) : null,
    h("label", { class: "f" }, "Sound card the radio's receive audio comes in on", cards("in", rdev && rdev.in)),
    h("label", { class: "f" }, "Sound card the transmit audio goes out on", cards("out", rdev && rdev.out)),
    h("div", { class: "row" }, btn("Look for sound cards again", () => { rdev = null; loadDevices(); }))];
}
function keyPart(i, { d, sel, txt }, many) {
  return [h("label", { class: "f" }, "How the radio is keyed", sel("ptt", [["none", "Not at all: listen only"], ["cm108", "Through the sound card's chip (CM108 or CM119, as on a DRA)"], ["cat", "By command over the radio's USB or CAT cable (most HF radios)"], ["com", "A serial port line (RTS or DTR)"], ["vox", "The interface keys itself from the audio (VOX)"]])),
    d.ptt === "cm108" ? [h("p", { class: "note" }, rdev && (rdev.cm108 || []).length ? "Found: " + rdev.cm108.map(x => x.name).join(", ") + "." : "No CM108 keying interface is connected right now."),
      many || d.chip ? h("label", { class: "f" }, "Which chip", sel("chip", [["", "The one on the transmit sound card, or the first one found"], ...((rdev && rdev.cm108) || []).map(x => [x.id, x.name + ", " + x.id]), ...(d.chip && !((rdev && rdev.cm108) || []).some(x => x.id === d.chip) ? [[d.chip, d.chip + " (not connected now)"]] : [])])) : null, h("label", { class: "f" }, "Pin on the chip (3 on nearly every interface)", txt("gpio", "3", true))] : null,
    d.ptt === "com" ? [h("label", { class: "f" }, "Serial port", txt("comPort", "COM4 or /dev/ttyUSB0")), h("label", { class: "f" }, "Line", sel("comLine", [["rts", "RTS"], ["dtr", "DTR"], ["both", "Both"], ["-rts", "RTS, inverted"], ["-dtr", "DTR, inverted"]]))] : null,
    d.ptt === "cat" ? [h("label", { class: "f" }, "Commands", sel("cat", [["yaesu", "Yaesu, such as the FTDX3000, FTDX10, FT-991A and FT-710"], ["icom", "Icom, such as the IC-7300"], ["kenwood", "Kenwood, such as the TS-590 and TS-890"], ["rigctld", "Hamlib's rigctld, for any other radio"]])),
      d.cat === "rigctld" ? h("label", { class: "f" }, "Address of rigctld", txt("addr", "127.0.0.1:4532")) : [h("label", { class: "f" }, "Serial port for commands", txt("comPort", "COM5 or /dev/ttyUSB0")), h("label", { class: "f" }, "Speed, the same as in the radio's menu", sel("catBaud", [4800, 9600, 19200, 38400, 57600, 115200].map(x => [String(x), x + " baud"])))],
      d.cat === "icom" ? h("label", { class: "f" }, "CI-V address (94 is the IC-7300)", txt("catAddr", "94")) : null,
      h("details", { "data-k": "rig" + i }, h("summary", {}, "How to set up the radio: " + rigNotes[d.cat][0]), h("ul", {}, rigNotes[d.cat][1].map(x => h("li", {}, x))))] : null];
}
function radioForm(i) {
  const many = radios().length > 1, k = radioKit(i), { d, hf, again, sel, txt, changed } = k, err = h("p", { class: "err", role: "alert", hidden: true });
  const builtin = d.kind === "builtin";
  const tuned = d.txDelay !== 300 || !hf && (d.fastAt !== 20 || d.center !== "2400" || d.sense || d.wide6);
  const save = h("button", { type: "submit", class: "b main", disabled: rsaving }, changed ? "Save" : "Restart the modem");
  return h("form", { class: "stack", onsubmit: async e => {
    e.preventDefault(); rsaving = true; err.hidden = true;
    try { await saveRadio(i, k.patch()); rdraft = {}; problem = ""; } catch (x) { err.textContent = x.message; err.hidden = false; rsaving = false; return; }
    rsaving = false; last = ""; await refresh();
  } },
    many ? h("label", { class: "f" }, "Name", txt("name", "HF")) : null,
    h("label", { class: "f" }, "What the radio is for", sel("use", bandPicks(builtin))),
    many ? h("p", { class: "note" }, "Mail goes by the first of these that works to the other station right now: UHF, VHF high band, VHF low band, HF.") : null,
    d.kind === "builtin" && hf ? h("div", { class: "box stack" }, h("p", {}, "On HF, SkyHop73 uses slower, sturdier modes that stand fading. A page of text takes about a minute. Every HF station must be set to HF here, on the same frequency, upper sideband."),
      h("p", {}, "You tune the radio yourself. To start with, try a dial setting of 10.144 MHz on 30 metres, and listen first. In the United States this takes a General licence or higher, at 200 watts or less, and 10.140 to 10.150 MHz is one of the few places where a station may send data by itself. Elsewhere on HF, stay at the controls while transmit is on."),
      h("p", { class: "note" }, "Positions are not sent on HF, and mail goes by VHF or UHF wherever that works.")) : null,
    h("label", { class: "f" }, "Modem", sel("kind", [...(S.radio.builtin ? [["builtin", "Built in: modem73 " + S.radio.modem73 + ", run by SkyHop73"]] : []), ["kiss", "Another modem you start yourself (KISS over TCP)"]])),
    builtin ? [
      soundPart(k), keyPart(i, k, many),
      h("label", { class: "f" }, "Transmit audio level, 5 to 100 percent", txt("txLevel", "60", true)),
      d.ptt === "vox" ? h("label", { class: "f" }, "VOX tone before each frame, 50 to 2000 ms. Shorter is faster; too short and the start of each frame is lost", txt("voxLead", "550", true)) : null,
      d.ptt === "vox" ? h("label", { class: "f" }, "VOX tone after each frame, 50 to 2000 ms", txt("voxTail", "500", true)) : null,
      check("Send your callsign in Morse too", d.cwId, v => { d.cwId = v; again(); }, "r" + i + "cwid", "About every 10 minutes while the station is transmitting. Every frame already carries your callsign as data; this lets anyone listening by ear know who it is. It waits for a quiet channel and takes about 4 seconds."),
      h("details", { class: "fine", "data-k": "fine" + i }, h("summary", {}, "Fine tuning", tuned ? h("span", { class: "note" }, " Some of these are not as usual") : null), h("div", { class: "stack" },
        field("Wait after keying", "Milliseconds before the data starts, 20 to 2500.", txt("txDelay", "300", true)),
        hf ? null : field("Signal needed for speed step 5 of 12 (64-QAM 2/3)", "What the other station must report, 15 to 40 dB. The other steps are set from this one. Lower is faster, but frames are lost more often; a step that fails is left alone for a while.", txt("fastAt", "20", true)),
        hf ? null : field("Where the signal sits in the audio", "Every station must use the same, or they cannot hear each other.", sel("center", [["1500", "Centre 1500 Hz (before 0.3.17)"], ["1800", "Centre 1800 Hz"], ["2100", "Centre 2100 Hz"], ["2400", "Centre 2400 Hz (usual)"], ["2700", "Centre 2700 Hz"], ["3000", "Centre 3000 Hz"], ["3300", "Centre 3300 Hz"]])),
        hf ? null : check("Hold off while the receiver passes any sound", d.sense, v => { d.sense = v; again(); }, "r" + i + "sense", "A station then knows within a quarter of a second that another has keyed up, not after a second, so far fewer transmissions meet. Only for a radio whose squelch is set so that an empty channel is silent" + (rv(i).live && rv(i).open ? ". Your squelch is open, and SkyHop73 already hears other stations key up by the hiss going quiet, so you do not need this" : rv(i).live && rv(i).stuck ? ". Right now the sound never stops, so the squelch looks open and this is not being used" : "") + "."),
        hf ? null : check("Wide mode, a trial", d.wide6, v => { d.wide6 = v; again(); }, "r" + i + "wide6", "Long messages to stations that also have it go in a signal about 6 kHz wide, in less time. Only for a radio connection that passes audio from 300 to 6300 Hz (the flat “9600” kind). Other stations are still worked the usual way."))),
    ] : [h("label", { class: "f" }, "Address of the modem's KISS port", txt("addr", "127.0.0.1:8001")),
      h("p", { class: "note" }, "For Dire Wolf and similar. Sound card, keying and speed are set in that modem. SkyHop73 cannot tell when its channel is busy, and sends everything at one speed.")],
    many ? check("Take turns with my other radios. For radios that share an antenna, or whose antennas are so close that one drowns the other. They never send at the same moment, and one waits while another is being answered. Switch this on for each radio it concerns", d.turns, v => { d.turns = v; again(); }, "r" + i + "turns") : null,
    err, h("div", { class: "row" }, save));
}
// The transmit switch for real radios. Only the operator ever turns it on.
const txCheck = () => check("Allow transmit on the real radio", !S.settings.txOff, v => change({ txOff: !v }), "tx", S.settings.txOff ? "Transmit is off. SkyHop73 is listening only and will not key the radio." : "Transmit is on. SkyHop73 keys the radio by itself: a hello every ten minutes, answers to other stations, and your mail.");
const txNote = "Transmit goes back to off every time SkyHop73 starts. You are the control operator: stay with the station while it is on, and identify as your licence requires. Every frame carries your callsign.";
// The transmit level test: the stations work out the best level between them.
let tuneWith = "", tuneWas = false;
const rv = i => (S.radios || [])[i] || S.radio || {};
function tuneBox(i) {
  const all = S.radio.tune || { steps: [] }, t = all.radio === i || all.running ? all : { steps: [] }, ns = ((S.me && S.me.neighbors) || []).filter(n => n.band === rv(i).name && !n.down), off = S.settings.txOff || radios()[i].mute;
  if (tuneWas && !t.running) rdraft = {}; // the form shows the level the test chose
  tuneWas = !!t.running;
  if (!ns.some(n => n.call === tuneWith)) tuneWith = ns.length ? ns[0].call : "";
  const pick = h("select", { "data-k": "tunewith" + i, disabled: t.running, onchange: e => { tuneWith = e.target.value; } }, ns.map(n => h("option", { value: n.call }, n.call + (n.said ? ", hears you at " + Math.round(n.their) + " dB" : ""))));
  pick.value = tuneWith;
  const err = h("p", { class: "err", role: "alert", hidden: true });
  const lop = ns.find(n => n.said && n.their < n.snr - 8);
  return [h("h2", {}, "Transmit level test"),
    h("p", { class: "note" }, "Too loud is as bad as too quiet: a radio that is overdriven distorts, and the other station hears you badly however strong your signal. This test sends about twenty short frames to a station in reach at a row of levels, reads how well that station says it heard each one, and keeps the best. It takes about two minutes. Nobody needs to be at the other station, but it needs SkyHop73 0.3.4 or later."),
    lop && !t.running ? h("p", { class: "err" }, lop.call + " hears you at " + Math.round(lop.their) + " dB, but you hear it at " + Math.round(lop.snr) + " dB. Your transmit level may be wrong. Run this test.") : null,
    ns.length ? h("div", { class: "row ends" }, h("label", { class: "f" }, "Test with", pick), btn(t.running ? "Testing…" : "Start the level test", async () => { err.hidden = true; try { await call("/api/radio/tune", { with: tuneWith, radio: i }); } catch (x) { err.textContent = x.message; err.hidden = false; return; } last = ""; await refresh(); }, { main: true, disabled: t.running || off }))
      : h("p", { class: "note" }, "No station is in reach on the radio yet. The test needs one."),
    off && ns.length ? h("p", { class: "note" }, "Transmit is off, so the test cannot run.") : null,
    err,
    t.with ? [h("p", {}, t.running ? "Testing with " + t.with + ". Transmit level before the test: " + t.before + "." : "Last test, with " + t.with + ":"),
      table(["Level", "Frames answered", t.with + " heard you at"], (t.steps || []).map(x => [String(x.level) + (x.level === t.best ? " (chosen)" : ""), x.heard + " of " + x.sent, x.heard ? x.snr.toFixed(1) + " dB" : "not heard"]), "No level tried yet."),
      t.note ? h("p", {}, h("strong", {}, t.note)) : null] : null];
}
function liveText(i) { const r = rv(i); return r.live ? "Sound from the receiver right now: " + Math.round(r.now) + " dB. " + (r.keyed ? "Transmitting." : "") : ""; }
// radioBox is one radio: how it is, its switches and its setup.
function radioBox(i) {
  const c = radios()[i], r = rv(i), many = radios().length > 1, open = !many || ropen === i;
  const how = r.off ? "Switched off. Other programs can use it." : !r.ok ? r.status : r.keyed ? "Transmitting now." : S.settings.txOff || c.mute ? "Listening only." : "Listening, and may transmit.";
  return [h("h2", {}, many ? r.name : "Modem"), many && !r.off && r.ok ? null : h("p", { class: r.ok || r.off ? "" : "err" }, many ? how : r.status, !many && r.keyed ? " Transmitting now." : ""),
    many && !r.off && r.ok ? h("p", {}, how) : null,
    r.live ? h("p", { class: "note", id: "livelv" + i }, liveText(i)) : null,
    many || c.mute ? check("Let this radio transmit, when transmit is on for the station", !c.mute, v => setRadio(i, { mute: !v }), "mute" + i) : null,
    h("div", { class: "row" }, btn(c.off ? "Switch this radio on" : "Switch this radio off", () => setRadio(i, { off: !c.off }), { main: !!c.off }),
      many ? btn(open ? "Close setup" : "Set up", () => { ropen = open ? -1 : i; last = ""; draw(true); }) : null,
      many ? btn("Remove", () => removeRadio(i)) : null),
    c.off ? null : h("p", { class: "note" }, "Switched off, a radio lets go of its port and sound, so that another program such as Winlink can use it." + (many ? " Your other radios carry on." : "")),
    arm === "radio" + i ? h("p", { class: "note" }, "This forgets the radio's settings. Press Remove again to go on.") : null,
    open ? h("div", { class: "cols" }, radioForm(i), h("div", { class: "stack" }, S.radio.builtin && c.kind === "builtin" && !c.off ? tuneBox(i) : null,
      c.kind === "builtin" ? [h("h2", {}, "If frames are lost"), h("p", { class: "note" }, h("a", { href: "/api/radio/recording.wav?radio=" + i }, "Save the last 40 seconds of what the radio heard"), " as a sound file, for finding out why. Nothing is sent.")] : null,
      h("details", { "data-k": "said" + i }, h("summary", {}, "What the modem last said"), h("pre", { class: "note log" }, (r.lines || []).join("\n") || "Nothing yet.")))) : null];
}
const soundBox = (kind, text, more) => check(text, soundOn(kind), v => {
  if (kind === "mail") pref.set("meshmail.sound.chat", soundOn("chat") ? "on" : "off"); // chat no longer follows
  pref.set(kind === "chat" ? "meshmail.sound.chat" : "meshmail.sound", v ? "on" : "off");
  if (v) chime(kind); last = ""; draw(true);
}, "sound" + kind, more);
show.station = {
  key: () => [S.settings, S.link, S.linkOk, S.address, S.peers, S.places.length, soundOn("mail"), soundOn("chat")],
  draw(root) {
    const c = S.settings, real = c.mode === "radio", lim = c.hopLimit, set = n => change({ hopLimit: n });
    root.replaceChildren(...title("station"), h("div", { class: "cols" }, setupForm(), h("div", { class: "stack" }, h("h2", {}, "Mail and chat"),
        soundBox("mail", "Play a sound when mail arrives", "A bell that rises. This choice is for this browser."),
        soundBox("chat", "Play a sound when a chat line arrives", "Two low knocks, while you are in the chat and its screen is not in view. This choice is for this browser."),
        check("Hold mail here for stations that are off the air", c.hold, v => change({ hold: v }), "hold"),
        h("div", { class: "row" }, h("strong", {}, "Hop limit"), btn("−", () => set(lim - 1), { disabled: lim <= 1 }), h("span", { class: "mono big", "aria-live": "polite" }, String(lim)), btn("+", () => set(lim + 1), { disabled: lim >= 16 }), h("span", { class: "note" }, lim === 8 ? "8 is the recommended limit: you plus 7 relays." : lim < 8 ? "Distant stations may only be reached by way of a mailbox." : "More than 8 can take over 30 seconds and uses everyone's airtime.")),
        c.mode === "practice" ? [h("h2", {}, "Other computers"), check("Let other computers on this network join this practice channel", c.share, v => change({ share: v }), "share"),
          c.share && S.linkOk ? h("div", { class: "box stack" }, h("p", {}, "On the other computer, choose “The practice channel on another computer” and enter ", (S.address || []).length ? S.address.map((a, i) => [i ? " or " : "", mono(a)]) : "this computer's network address", "."), h("p", {}, (S.peers || []).length ? ["Joined: ", mono(S.peers.join(", "))] : "Nobody has joined yet."), h("p", { class: "note" }, "Windows may ask to allow SkyHop73 on private networks. Turn this on only on a network you trust.")) : null] : real ? null : h("p", {}, S.link))));
  }
};
show.radio = {
  key: () => { radios().forEach((_, i) => { const e = $("livelv" + i); if (e) e.textContent = liveText(i); }); return [ropen, arm, (S.radios || []).map(r => ({ ...r, now: 0, quiet: 0, level: 0 })), S.settings, S.link, S.linkOk, { ...S.radio, now: 0, quiet: 0, level: 0 }, rdev, rdevErr, rsaving, S.me && S.me.neighbors.map(n => [n.call, n.band, n.down, n.said, Math.round(n.their), Math.round(n.snr)])]; },
  draw(root) {
    const c = S.settings, real = c.mode === "radio";
    const faster = check(real ? "Use faster modes for long messages to stations that report hearing this one strongly" : "Use wide data for long messages when the next station can take it", !c.narrow, v => change({ narrow: !v }), "wide");
    if (!real) return root.replaceChildren(...title("radio"), h("div", { class: "stack" },
      check("Allow transmit. When off, mail waits on this computer.", !c.txOff, v => change({ txOff: !v }), "tx"), faster,
      h("p", { class: "box" }, "The modem in use is a simulation. To use a real radio, choose “A real radio, through a modem” under ", h("button", { type: "button", class: "link", onclick: () => go("station") }, "Station"), ".")));
    root.replaceChildren(...title("radio"),
      h("div", { class: "box stack" }, txCheck(), faster, h("p", { class: "note" }, txNote)),
      ...[radios().length === 1 ? h("section", { class: "stack" }, radioBox(0)) : radios().map((_, i) => h("section", { class: "stack radio", "aria-label": rv(i).name }, radioBox(i)))].flat(),
      h("section", { class: "stack radio" }, h("h2", {}, "Another radio"), h("p", { class: "note" }, "A station can have several radios at once, such as VHF and HF. Mail then goes out on whichever reaches the next station soonest, and a cloud passes mail from one to the other. Each needs a sound card and keying of its own. A new radio starts switched off and listening only."),
        h("div", { class: "row" }, btn("Add a radio", addRadio))));
  }
};

// ---- practice region ----
show.region = {
  key: () => [S.sites, S.settings.speed, S.settings.loss, S.peers, S.view && [S.view.routes, S.view.directory.map(d => [d.call, d.home]), S.view.home, S.view.attached, logKey(S.view), S.view.held, S.view.neighbors.map(n => [n.call, n.down])], S.me.home, S.me.neighbors.map(n => [n.call, n.down])],
  draw(root) {
    const c = S.settings, sites = S.sites || [], cur = sites.find(x => x.call === view) || sites[0], v = S.view;
    const links = [...S.me.neighbors.filter(n => !n.down).map(n => [c.call, n.call, false])];
    if (v) for (const n of v.neighbors) if (!n.down) links.push([v.call, n.call, true]);
    const sel = (opts, val, f, k) => { const e = h("select", { "data-k": k, onchange: x => { x.target.blur(); f(+x.target.value); } }, opts.map(([a, b]) => h("option", { value: a }, b))); e.value = val; return e; };
    root.replaceChildren(h("h1", {}, "Practice region"), h("p", {}, "These stations are made up. No real callsign starts with Q. Switch one off to see mail wait for it, or to see traffic find another way."),
      map([meAt(), ...sites], links, "Map of the practice region"),
      h("p", { class: "note" }, "Triangles are clouds, white for the backbone. Orange lines are the links of the station picked below."),
      h("div", { class: "cols" }, h("label", { class: "f" }, "Speed of time", sel([[1, "Real time"], [5, "5 times faster"], [20, "20 times faster"]], c.speed, x => change({ speed: x }), "speed")),
        h("label", { class: "f" }, "Extra signal loss", sel([[0, "None"], [.1, "1 frame in 10"], [.3, "3 frames in 10"], [.5, "Half of all frames"]], c.loss, x => change({ loss: x }), "loss"))),
      h("div", { class: "scroll" }, table(["Station", "What it is", "Mail", "Power", "Tables"], sites.map(x => [mono(x.call), x.note, x.role === "station" ? x.inbox + " received" : x.held + " held", btn(x.off ? "Switch on" : "Switch off", () => change({ off: { ...c.off, [x.call]: !x.off } })), btn("Look inside", () => { view = x.call; refresh().then(() => { const e = $("inside"); if (e) e.scrollIntoView({ block: "start" }); }); }, { on: x.call === cur.call })]), "")),
      h("section", { class: "stack", id: "inside" }, h("h2", {}, "Inside ", mono(cur.call)), !v || v.call !== cur.call ? h("p", {}, "This station is switched off.") : [h("p", {}, cur.note + ". " + (v.home ? "Its home cloud is " + v.home + "." : "")),
        v.role === "backbone cloud" ? tables(v) : v.role === "area cloud" ? h("p", {}, "Stations using it: ", v.attached.length ? v.attached.join(", ") : "none", ".") : null, logBox(v)]));
  }
};

// ---- updates ----
let waiting = false;
async function upd(f) { waiting = true; draw(true); try { await f(); problem = ""; } catch (e) { fail(e); } waiting = false; last = ""; await refresh(); }
show.updates = {
  key: () => [S.version, S.update, S.settings.autoUpdate, S.settings.testing, waiting],
  draw(root) {
    const u = S.update, idle = !waiting && !u.busy;
    const addr = h("input", { value: u.url, "aria-label": "Update address", spellcheck: "false", autocomplete: "off" });
    const test = S.settings.testing && u.tests;
    // Look at once, so that the page tells what the choice means today.
    const pick = (to, name, text) => h("label", { class: "c" }, h("input", { type: "radio", name: "channel", checked: (to === "testing") === !!test, disabled: !idle, "data-k": to, onchange: () => upd(async () => { await call("/api/update", { action: to }); await call("/api/update", { action: "check" }); }) }), h("span", {}, h("strong", {}, name), " ", text));
    const setAddr = url => upd(() => call("/api/update", { action: "address", url }));
    const file = h("input", { type: "file", accept: ".zip", "aria-label": "Update file", onchange: () => { const f = file.files[0]; file.blur(); if (f) upd(async () => {
      const r = await fetch("/api/update/file", { method: "POST", headers: { "X-Meshmail": "1" }, body: f });
      if (!r.ok) throw new Error((await r.json()).error);
    }); } });
    root.replaceChildren(...[...title("updates"), h("p", {}, "Version ", mono(S.version), " is running."), u.note ? h("p", { class: "box" }, u.note) : null,
      !u.ready ? h("p", {}, "Updating is not set up in this version yet. It will be switched on once the release keys are chosen.") : null,
      u.online ? h("div", { class: "stack" }, h("h2", {}, "From the internet"),
        u.found ? h("p", {}, "Version ", mono(u.found), " is ready to install. ", u.notes) : u.back ? h("p", {}, "The newest stable version is ", mono(u.back), ", which is older than the one running. ", u.byHand ? "Version " + S.version + " or a later one was installed here by hand, so to go back, install " + u.back + " by hand as well. Otherwise this" : "You can go back to it now. Your mail and settings stay. Otherwise this", " station stays on ", mono(S.version), " until a newer stable version comes out.") : h("p", { class: "note" }, u.checked ? "No newer version at the last check, " + when(u.checked) + "." : "Checked once a day."),
        h("div", { class: "row" }, u.found ? btn("Install and restart", () => upd(() => call("/api/update", { action: "install" })), { main: true, disabled: !idle }) : null, u.back && !u.byHand ? btn("Go back to " + u.back, () => upd(() => call("/api/update", { action: "back" })), { disabled: !idle }) : null, btn("Check now", () => upd(() => call("/api/update", { action: "check" })), { disabled: !idle })),
        u.tests ? h("fieldset", { class: "pick" }, h("legend", {}, "Which versions"),
          pick("stable", "Stable.", "Versions that have proved themselves. Best for most stations."),
          pick("testing", "Testing.", "New versions first, before they have been tried much. Things may break.")) : null,
        check("Install new versions by themselves", S.settings.autoUpdate, v => change({ autoUpdate: v }), "auto")) : null,
      u.ready ? h("details", {}, h("summary", {}, "Where updates come from"), h("p", {}, "Change this only if the project moves. A GitHub project address works too."),
        h("div", { class: "row" }, addr, btn("Save address", () => setAddr(addr.value), { disabled: !idle }), u.own ? btn("Use the built-in address", () => setAddr(""), { disabled: !idle }) : null)) : null,
      u.ready ? h("div", { class: "stack" }, h("h2", {}, "From a file"), h("p", {}, "For a computer with no internet. Pick an update file from a USB stick."), h("div", {}, file)) : null,
      !idle ? h("p", { role: "status" }, u.busy || "Working", u.size ? ": " + (u.got / 1e6).toFixed(1) + " of " + (u.size / 1e6).toFixed(1) + " MB" : "", "…") : null, u.error && !problem ? h("p", { class: "err" }, u.error) : null,
      u.ready ? h("p", { class: "note" }, "Only updates signed with the release keys are accepted. A new version must pass a self-check, or the old one comes back. Your mail is kept separately.") : null].filter(Boolean));
  }
};
addEventListener("DOMContentLoaded", tick); // once dashboard.js is here too
