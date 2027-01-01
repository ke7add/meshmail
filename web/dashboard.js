"use strict";
// The Dashboard screen and the local map. It loads after app.js and uses its
// helpers. Unlike the other screens it is built once and then kept up to date
// in place, so the map stays where it was put and typing is never disturbed.

// ---- the map ----
// Places on the map are in dots, 1720 to a degree of longitude, on the
// Mercator projection, as in the map pieces (maps/README.md).
const DOTS = 1720, MILE = 1609.34;
const merc = la => Math.asinh(Math.tan(la * Math.PI / 180)) * 180 / Math.PI;
const spot = (lat, lon) => [(lon + 180) * DOTS, -merc(lat) * DOTS];
const mileAt = lat => MILE / (111320 * Math.cos(lat * Math.PI / 180)) * DOTS; // dots to a mile there
function apart(a, b) { // miles and bearing from a to b
  const r = Math.PI / 180, x = (b.lon - a.lon) * r * Math.cos((a.lat + b.lat) / 2 * r), y = (b.lat - a.lat) * r;
  const way = ["north", "northeast", "east", "southeast", "south", "southwest", "west", "northwest"][(Math.round(Math.atan2(x, y) * 4 / Math.PI) + 8) % 8];
  return { miles: Math.hypot(x, y) * 3958.8, way };
}
// Our map's cloud means a repeater. The APRS cloud symbol does not say that:
// every new station starts with it.
const cloudy = s => s === "/#";
const far = (a, b) => { const d = apart(a, b); return (d.miles < 10 ? d.miles.toFixed(1) : Math.round(d.miles)) + " mi " + d.way; };
const DOT = "M-7 0a7 7 0 1 0 14 0a7 7 0 1 0 -14 0z", CLOUD = "M-6 7a5 5 0 0 1 -.5 -9.9a6.5 6.5 0 0 1 12.3 -1.2a5.6 5.6 0 0 1 .7 11.1z";
const stale = p => !p.me && (p.down || p.ago >= 7200);
const look = p => "mark" + (p.me ? " me" : stale(p) ? " old" : p.hops === 1 ? "" : " two");
const mark = (p, size = 44) => s("svg", { width: size, height: size, viewBox: size > 30 ? "-22 -22 44 44" : "-11 -11 22 22", "aria-hidden": "true", class: look(p) }, s("path", { d: p.cloud ? CLOUD : DOT }));

const out = (href, t) => h("a", { href, target: "_blank", rel: "noreferrer" }, t);

const drawn = new Map(); // the lines of pieces already read
function linesOf(p) {
  const k = p.name + "/lines.json?v=" + p.time;
  if (!drawn.has(k)) drawn.set(k, fetch("/api/map/" + k).then(r => r.ok ? r.json() : Promise.reject()).catch(() => { drawn.delete(k); return null; }));
  return drawn.get(k);
}

// LocalMap is one map on a page. update() takes what S.map says is kept and
// the stations to show.
class LocalMap {
  constructor(pick) {
    this.pick = pick; this.pieces = new Map(); this.pts = []; this.v = null; this.moved = false; this.w = 0; this.h = 0; this.sel = null;
    this.base = h("div", {}); this.over = s("svg", { class: "over", "aria-hidden": "true" }); this.names = h("div", { "aria-hidden": "true" }); this.pins = h("div", {});
    // The makers of the map ask to be named on it, with these links.
    this.credit = h("div", { class: "credit", hidden: true }, out("https://openfreemap.org", "OpenFreeMap"), " ", out("https://www.openmaptiles.org/", "© OpenMapTiles"), " ", out("https://www.openstreetmap.org/copyright", "© OpenStreetMap"));
    this.bar = h("span", {}); this.barText = h("span", {});
    const c = (name, text, f) => h("button", { type: "button", class: "b", "aria-label": name, title: name, onclick: f }, text);
    this.el = h("div", { class: "lmap", role: "group", "aria-label": "Map of stations around you" }, this.base, this.over, this.names, this.pins,
      h("div", { class: "zoom" }, c("Zoom in", "+", () => this.zoom(1.5)), c("Zoom out", "−", () => this.zoom(1 / 1.5)),
        c("Show everyone", s("svg", { width: 20, height: 20, viewBox: "0 0 20 20", fill: "none", stroke: "currentColor", "stroke-width": 2, "aria-hidden": "true" }, s("path", { d: "M2 7V2h5M13 2h5v5M18 13v5h-5M7 18H2v-5" })), () => { this.moved = false; this.fit(); this.draw(); })),
      h("div", { class: "scale", "aria-hidden": "true" }, this.bar, this.barText), this.credit);
    let from = null;
    this.el.addEventListener("pointerdown", e => { if (e.button || e.target.closest("button, a") || !this.v) return; from = [e.clientX, e.clientY, this.v.x, this.v.y]; this.el.setPointerCapture(e.pointerId); });
    this.el.addEventListener("pointermove", e => { if (!from) return; this.v.x = from[2] - (e.clientX - from[0]) / this.v.s; this.v.y = from[3] - (e.clientY - from[1]) / this.v.s; this.moved = true; this.draw(); });
    for (const n of ["pointerup", "pointercancel"]) this.el.addEventListener(n, () => { from = null; });
    this.el.addEventListener("dblclick", e => { if (!e.target.closest("button")) this.zoom(1.5); });
    new ResizeObserver(() => { const w = this.el.clientWidth, t = this.el.clientHeight; if (w && t && (w !== this.w || t !== this.h)) { this.w = w; this.h = t; if (!this.moved) this.fit(); this.draw(); } }).observe(this.el);
  }
  zoom(f) { if (!this.v) return; this.v.s = Math.max(.012, Math.min(14, this.v.s * f)); this.moved = true; this.draw(); }
  // fit shows every station, but never closer than about a mile across.
  fit() {
    const ps = this.pts.map(p => spot(p.lat, p.lon)), m = S && S.map;
    if (!this.w || !ps.length && !(m && m.here)) { if (!ps.length) this.v = null; return; }
    if (m && m.here) ps.push(spot(m.lat, m.lon));
    const xs = ps.map(p => p[0]), ys = ps.map(p => p[1]), a = Math.min(...xs), b = Math.max(...xs), c = Math.min(...ys), d = Math.max(...ys);
    const least = (this.pts.length > 1 ? 1 : 50) * mileAt(this.pts.length ? this.pts[0].lat : m.lat);
    const k = Math.min(14, Math.max(this.w - 190, 120) / Math.max(b - a, least), Math.max(this.h - 90, 120) / Math.max(d - c, least * .7));
    this.v = { s: k, x: (a + b) / 2 + 25 / k, y: (c + d) / 2 };
  }
  update(pts, sel) {
    const calls = l => l.map(p => p.call).sort().join();
    const fresh = calls(pts) !== calls(this.pts);
    this.pts = pts; this.sel = sel;
    if (this.w && (!this.v || fresh && !this.moved)) this.fit();
    this.draw();
  }
  draw() {
    const v = this.v, W = this.w, H = this.h;
    if (!v || !W) return;
    const X = x => W / 2 + (x - v.x) * v.s, Y = y => H / 2 + (y - v.y) * v.s, px = n => n.toFixed(1) + "px";
    // The pieces in view. Each is a picture of the hills with its lines over it.
    const live = new Set(), towns = [], shields = [];
    for (const p of (S.map && S.map.pieces) || []) {
      const lat = +p.name.slice(1, 3) * (p.name[0] === "S" ? -1 : 1), lon = +p.name.slice(4) * (p.name[3] === "W" ? -1 : 1);
      const [x, y] = spot(lat + 1, lon), t = spot(lat, lon)[1] - y, k = p.name + p.time;
      if (X(x) > W || X(x + DOTS) < 0 || Y(y) > H || Y(y + t) < 0) continue;
      live.add(k);
      let q = this.pieces.get(k);
      if (!q) {
        q = { el: h("div", { class: "piece" }, h("img", { src: "/api/map/" + p.name + "/relief.jpg?v=" + p.time, alt: "", draggable: "false" })), l: null };
        this.pieces.set(k, q); this.base.append(q.el);
        linesOf(p).then(l => {
          if (!l) return;
          q.l = l;
          q.el.append(s("svg", { viewBox: `0 0 ${l.width} ${l.height}`, preserveAspectRatio: "none" }, s("path", { class: "water", d: l.water }), ...["rivers", "minor", "mid", "major"].map(c => s("path", { class: c, d: l[c] }))));
          this.draw();
        });
      }
      Object.assign(q.el.style, { left: px(X(x)), top: px(Y(y)), width: px(DOTS * v.s + .6), height: px(t * v.s + .6) });
      q.el.classList.toggle("far", v.s < .18);
      if (q.l) {
        for (const [n, a, b, rank] of q.l.towns) if (v.s >= [.9, .5, .2, .05][rank]) towns.push([n, X(x + a), Y(y + b), rank]);
        if (v.s > .16) for (const [n, a, b] of q.l.shields) shields.push([n, X(x + a), Y(y + b)]);
      }
    }
    for (const [k, q] of this.pieces) if (!live.has(k)) { q.el.remove(); this.pieces.delete(k); }

    // Rings and the ways reports came.
    const at = {}, me = this.pts.find(p => p.me) || (S.map && S.map.here ? { lat: S.map.lat, lon: S.map.lon } : null), lines = [], label = [];
    this.pts.forEach(p => { const q = spot(p.lat, p.lon); at[p.call] = [X(q[0]), Y(q[1])]; });
    if (me) {
      const c = spot(me.lat, me.lon), mi = mileAt(me.lat) * v.s, x = X(c[0]), y = Y(c[1]);
      const step = [.1, .2, .5, 1, 2, 5, 10, 20, 50, 100, 200].find(n => n * mi > 75) || 500;
      for (const n of [1, 2, 3]) { const r = n * step * mi; lines.push(s("circle", { class: "ring", cx: x, cy: y, r })); label.push([+(n * step).toFixed(1) + " mi", x + r * .819, y + r * .574]); }
      for (const p of this.pts) if (!p.me) {
        const via = p.hops > 1 && at[p.via], end = p.hops > 1 && !via ? null : [x, y];
        lines.push(s("path", { class: "way" + (p.call === this.sel ? " on" : "") + (stale(p) || !end || p.hops > 2 ? " dash" : ""), d: "M" + [at[p.call], via, end || [x, y]].filter(Boolean).map(q => q.map(n => n.toFixed(1)).join(" ")).join("L") }));
      }
      lines.sort((a, b) => a.classList.contains("on") - b.classList.contains("on"));
      const nice = [.1, .2, .5, 1, 2, 5, 10, 20, 50, 100, 200].filter(n => n * mi < 130).pop() || .1;
      this.bar.style.width = px(nice * mi); this.barText.textContent = nice + " mi";
    }
    this.bar.parentNode.hidden = !me;
    // The scale moves to the other corner when a station stands where it is.
    this.bar.parentNode.classList.toggle("other", Object.values(at).some(([x, y]) => x < 170 && y > H - 75 && x > -10 && y < H + 10));
    this.credit.hidden = !S.map.pieces.length;
    this.over.setAttribute("viewBox", `0 0 ${W} ${H}`); this.over.replaceChildren(...lines);

    // Station names go where they cover the least: right, left, over or under.
    const full = [], hit = (a, b) => a[0] < b[2] && b[0] < a[2] && a[1] < b[3] && b[1] < a[3];
    const free = r => !full.some(o => hit(r, o)), inside = r => r[0] > 2 && r[2] < W - 2;
    const controls = [W - 60, 0, W, 170];
    const order = [...this.pts].sort((a, b) => (b.call === this.sel) - (a.call === this.sel) || (b.me || 0) - (a.me || 0) || (b.cloud || 0) - (a.cloud || 0));
    for (const p of order) { const [x, y] = at[p.call]; full.push([x - 9, y - 9, x + 9, y + 9]); }
    full.push(controls);
    const has = new Map([...this.pins.children].map(b => [b.dataset.call, b]));
    for (const p of order) {
      const [x, y] = at[p.call], w = p.call.length * 8.6 + 12, r = { right: [x + 13, y - 11, x + 13 + w, y + 11], left: [x - 13 - w, y - 11, x - 13, y + 11], over: [x - w / 2, y - 33, x + w / 2, y - 11], under: [x - w / 2, y + 11, x + w / 2, y + 33] };
      const side = Object.keys(r).find(k => free(r[k]) && inside(r[k])) || Object.keys(r).find(k => free(r[k])) || "right";
      full.push(r[side]);
      let b = has.get(p.call);
      if (!b) { b = h("button", { type: "button", "data-call": p.call, onclick: () => this.pick(b.dataset.call) }, h("i", {}), h("span", { class: "mono" }, p.call)); this.pins.append(b); }
      has.delete(p.call);
      const kind = look(p) + (p.cloud ? " c" : "");
      if (b.dataset.kind !== kind) { b.dataset.kind = kind; b.firstChild.replaceWith(mark(p)); }
      const say = p.me ? p.call + ", this station" : p.call + (me ? ", " + far(me, p) : "") + ", " + heard(p).toLowerCase() + ", " + ago(p.ago);
      if (b.getAttribute("aria-label") !== say) b.setAttribute("aria-label", say);
      b.setAttribute("aria-pressed", String(p.call === this.sel));
      b.className = "pin at-" + side + (stale(p) ? " old" : "");
      b.style.left = px(x); b.style.top = px(y);
    }
    for (const b of has.values()) b.remove();
    const names = [];
    const put = (t, x, y, w, c) => { const r = [x - w / 2, y - 9, x + w / 2, y + 9]; if (x < 0 || x > W || y < 0 || y > H || !free(r)) return false; full.push(r); names.push(h("span", { class: c, style: `left:${px(x)};top:${px(y)}` }, t)); return true; };
    for (const [n, x, y, rank] of towns.sort((a, b) => b[3] - a[3])) put(n, x, y, n.length * 8, "town") || put(n, x, y + 21, n.length * 8, "town") || put(n, x, y - 21, n.length * 8, "town");
    for (const [n, x, y] of label) put(n, x, y, 44, "dist");
    for (const [n, x, y] of shields) put(n, x, y, n.length * 8 + 12, "shield");
    this.names.replaceChildren(...names);
  }
}

// ---- stations, from what is heard and from the positions shared ----
const heard = p => p.hops === 1 ? "Directly" : p.via ? "Through " + p.via : "Through a cloud";
function around() {
  const all = {}, mine = S.settings.call;
  for (const n of S.me.neighbors) {
    if (all[n.call] && (n.down || !all[n.call].down)) continue;
    all[n.call] = { call: n.call, hops: 1, via: n.call, cloud: n.role !== "station", role: n.role, db: n.snr, their: n.said ? n.their : null, ago: n.ago, down: n.down, lat: n.lat, lon: n.lon, mailbox: n.mailbox, comment: "" };
  }
  for (const p of (S.aprs && S.aprs.positions) || []) {
    if (p.call === mine) continue;
    const o = all[p.call];
    all[p.call] = { cloud: cloudy(p.symbol), hops: p.hops, via: p.via, ...o, call: p.call, lat: p.lat, lon: p.lon, comment: p.comment, secret: p.private, ago: o ? Math.min(o.ago, p.ago) : p.ago };
  }
  return Object.values(all).map(p => ({ ...p, placed: !!(p.lat || p.lon) })).sort((a, b) => a.hops - b.hops || (b.cloud - a.cloud) || (a.call < b.call ? -1 : 1));
}
const mePoint = () => S.map && S.map.here ? [{ call: S.settings.call, me: true, cloud: S.settings.role > 0, lat: S.map.lat, lon: S.map.lon, hops: 0, ago: 0 }] : [];

// ---- the dashboard ----
const SHORT = 75; // bytes: a short message goes in one transmission
let D = null; // the screen once built, and what is chosen on it
const set = (e, key, make) => { const k = JSON.stringify(key); if (e.dataset.key === k) return; e.dataset.key = k; e.replaceChildren(...[make()].flat(2).filter(x => x != null && x !== false)); };

function talks() {
  const by = {};
  for (const [box, out] of [["inbox", false], ["sent", true]]) for (const m of S.mail[box]) {
    const c = out ? toWho(m) : fromWho(m), t = by[c] || (by[c] = { call: c, list: [], fresh: 0 });
    t.list.push({ m, out }); if (!out && !m.read) t.fresh++;
  }
  for (const t of Object.values(by)) { t.list.sort((a, b) => a.m.time - b.m.time); t.last = t.list[t.list.length - 1].m.time; }
  return by;
}
const seen = t => { if (t && t.fresh) call("/api/mail", { action: "read", ids: t.list.filter(x => !x.out && !x.m.read).map(x => x.m.id) }).then(refresh, fail); };
function choosePeer(c) {
  if (!D || c === S.settings.call) return;
  D.peer = c; D.chosen = true; D.err.hidden = true;
  const t = talks()[c];
  if (t) D.marked = t.last;
  seen(t); update();
}
function dashSend() {
  const to = D.peer, body = D.text.value.trim();
  if (!to || !body || D.busy) return;
  D.busy = true; D.err.hidden = true; count();
  const on = onAPRS(to);
  call("/api/send", on ? { aprs: true, to: on, via: aprsVia(), body: plain(body) } : { to, subject: "", body }).then(() => { if (D.text.value.trim() === body) D.text.value = ""; D.chosen = true; seen(talks()[to]); }, x => { D.err.textContent = x.message; D.err.hidden = false; })
    .then(() => { D.busy = false; count(); return refresh(); });
}
// A conversation with someone on APRS is kept apart from one with the SkyHop73
// station of the same callsign.
const onAPRS = c => c && c.endsWith(" on APRS") ? c.slice(0, -8) : "";
function count() {
  const on = onAPRS(D.peer), most = on ? 67 : SHORT, n = new TextEncoder().encode(on ? plain(D.text.value) : D.text.value.trim()).length, over = n > most;
  D.count.textContent = on ? `${n} of 67 characters. This goes on the internet, where anyone can read it.` : over ? `${n} of ${SHORT}: too long for a short message. The Mailbox takes long ones.` : `${n} of ${SHORT} characters. Anyone listening can read it.`;
  D.count.className = over ? "note err" : "note";
  D.send.disabled = !D.peer || !n || over || D.busy;
}
async function mapDo(o) { try { await call("/api/map", o); problem = ""; } catch (e) { fail(e); } await refresh(); }
async function mapLoad(f) {
  if (!f) return;
  try {
    const r = await fetch("/api/map/file", { method: "POST", headers: { "X-Meshmail": "1" }, body: f }), j = await r.json();
    if (!r.ok) throw new Error(j.error); problem = "";
  } catch (e) { fail(e); }
  await refresh();
}
const mapLegend = () => h("div", { class: "legend" }, [["You", { me: true }], ["Heard directly", { hops: 1 }], ["Through a cloud", { hops: 2 }], ["Cloud: a repeater or iGate", { hops: 1, cloud: true }], ["Not heard for 2 hours", { hops: 1, ago: 7200 }]].map(([t, p]) => h("span", {}, mark(p, 20), t)));
function buildDash() {
  D = { peer: null, chosen: false, filter: "all", busy: false };
  D.map = new LocalMap(choosePeer);
  D.stats = h("section", { class: "stats", "aria-label": "Status" });
  D.filters = h("div", { class: "row tight" });
  D.legend = mapLegend();
  D.area = h("div", { class: "stack tight", role: "status" });
  const at = (l, k) => h("input", { "aria-label": l, placeholder: l, spellcheck: "false", autocomplete: "off", inputmode: "text", maxlength: 12, "data-k": k }), lat = at("Latitude", "mlat"), lon = at("Longitude", "mlon");
  const file = h("input", { type: "file", accept: ".zip,.map", hidden: true, onchange: () => { mapLoad(file.files[0]); file.value = ""; } });
  D.keep = h("div", { class: "row tight" });
  D.more = h("details", {}, h("summary", {}, "Map options"), h("div", { class: "stack tight" },
    h("p", { class: "note" }, "Going somewhere? Get the map for that place before you leave. South and west are negative."),
    h("form", { class: "row tight", onsubmit: e => { e.preventDefault(); const a = Number(lat.value), b = Number(lon.value); if (!lat.value.trim() || !lon.value.trim() || !isFinite(a) || !isFinite(b)) return fail(new Error("Enter the latitude and longitude as numbers, such as 44.05 and -121.3.")); mapDo({ action: "fetch", lat: a, lon: b }); } }, h("div", { class: "half" }, lat), h("div", { class: "half" }, lon), h("button", { type: "submit", class: "b" }, "Get that map")),
    h("p", { class: "note" }, "No internet here? Save the map to a file on a computer that has it, carry the file over, and load it here."),
    D.keep, file));
  D.loadFile = () => file.click();
  D.chips = h("div", { class: "row tight" });
  D.who = h("div", { class: "box who" });
  D.thread = h("div", { class: "thread", "aria-live": "polite" });
  D.label = h("span", {}, "Message");
  D.text = h("textarea", { rows: 2, "data-k": "short", oninput: count });
  D.count = h("p", { class: "note" }); D.err = h("p", { class: "err", role: "alert", hidden: true });
  D.send = h("button", { type: "submit", class: "b main" }, "Send");
  D.form = h("form", { class: "stack tight", onsubmit: e => { e.preventDefault(); dashSend(); } }, h("label", { class: "f" }, D.label, D.text), h("div", { class: "row between nowrap" }, D.count, D.send), D.err);
  D.list = h("div", { class: "people" });
  D.guide = h("div", {});
  D.el = [h("h1", {}, "Dashboard"), D.guide, D.stats,
    h("div", { class: "cols dash" },
      h("section", { class: "wide stack tight", "aria-label": "Local map" }, h("div", { class: "row tight" }, h("h2", {}, "Local map"), D.filters), D.map.el, D.legend, D.area, D.more),
      h("section", { class: "stack tight talk", "aria-label": "Short messages" }, h("h2", {}, "Short messages"), D.chips, D.who, D.thread, D.form)),
    h("section", { class: "stack tight", "aria-label": "Stations" }, h("div", { class: "row between" }, h("h2", {}, "Stations in reach"), btn("More about them", () => go("stations"))), D.list)];
  count();
}

function drawStats(ps) {
  const todo = S.settings.guide ? guideSteps() : [], next = todo.find(x => !x.done);
  set(D.guide, [todo.length, todo.filter(x => x.done).length, next && next.title], () => todo.length ? h("div", { class: "box row between" },
    h("span", {}, h("strong", {}, next ? "Next: " + next.title : "You are all set up"), h("span", { class: "more" }, todo.filter(x => x.done).length + " of " + todo.length + " steps done")),
    h("div", { class: "row tight" }, next ? btn("Go on", () => { gopen = null; go("guide"); }, { main: true }) : null, btn(next ? "Hide the guide" : "Close", () => change({ guide: false })))) : null);
  const c = S.settings, real = c.mode === "radio", rs = S.radios || [], a = c.aprs, g = (S.aprs && S.aprs.gate) || {}, home = S.me.home, hn = home && ps.find(p => p.call === home);
  const one = ps.filter(p => p.hops === 1).length, two = ps.length - one, unread = S.mail.inbox.filter(m => !m.read).length;
  const waiting = S.mail.sent.filter(m => ["waiting", "sending", "held"].includes(m.status)).length, use = "Channel " + Math.round(S.me.load * 100) + "% in use";
  const tiles = [
    ["radio", rs.length > 1 ? "Radios" : "Radio", !real ? "Practice" : rs.every(x => x.off) ? "Switched off" : !S.linkOk ? "Not working" : c.txOff ? "Transmit is off" : rs.some(x => x.keyed) ? "Transmitting" : "Transmit is on", !real ? "Nothing goes on the air" : rs.every(x => x.off) ? "Other programs can use it" : !S.linkOk ? S.link || "The modem is not running" : (rs.length > 1 ? rs.filter(x => !x.off).map(x => x.name).join(" and ") + ". " : "") + use],
    ["routes", "Home cloud (repeater)", home || (c.role === 2 ? "Not needed" : "Looking"), hn && hn.db != null ? "You hear it at " + Math.round(hn.db) + " dB" + (hn.their != null ? ", it hears you at " + Math.round(hn.their) + " dB" : "") : home ? "" : c.role === 2 ? "This station is a backbone cloud" : "Nobody has answered yet"],
    ["stations", "In reach", ps.length + (ps.length === 1 ? " station" : " stations"), one + " heard directly, " + two + " through a cloud"],
    ["mail", "Mail", unread ? unread + " new" : "Nothing new", waiting ? waiting + " waiting to be delivered" : "Nothing waiting to go"],
    ["positions", "My position", a.share ? "Shared" : "Not shared", a.share ? real && c.txOff ? "Waiting for transmit to be on" : "Goes out every " + (a.minutes === 60 ? "hour" : a.minutes + " min") + (a.gps ? a.follow ? ", from the GPS, and more often while moving" : ", from the GPS" : "") : a.gps ? (S.aprs && S.aprs.gps && S.aprs.gps.ok ? "From the GPS, kept on this computer" : "No place from the GPS yet") : a.lat || a.lon ? "Kept on this computer" : "Not entered yet"],
    ["igate", "iGate to APRS", !a.gate ? "Off" : g.ok ? "Connected" : "Not connected", !a.gate ? "Nothing goes to the internet" : g.ok ? g.sent + (g.sent === 1 ? " report" : " reports") + " passed on" : g.status || ""]];
  set(D.stats, tiles, () => tiles.map(([p, t, v, n]) => h("button", { type: "button", onclick: () => go(p) }, h("span", {}, t), h("strong", {}, v), h("span", {}, n))));
}

function drawArea() {
  const m = S.map, mb = n => n > 0 ? "about " + Math.max(1, Math.round(n * 1.6)) + " MB" : "";
  set(D.area, [m.here, m.need, m.busy, m.done, m.total, m.note, m.bad, m.pieces.length], () => [
    !m.here ? h("div", { class: "box row between" }, h("span", {}, "To see a map of your area, enter this station's latitude and longitude. You do not have to share them."), btn("Enter it", () => go("positions"))) :
      m.busy ? h("p", { class: "box" }, `Getting the map: ${m.done} of ${m.total} squares. This can take a few minutes on a slow connection.`) :
        m.need.length ? h("div", { class: "box stack tight" }, h("p", {}, m.pieces.length ? "Part of the map around you is not on this computer yet." : "The map around you is not on this computer yet. It is downloaded once and then works without internet."),
          h("p", { class: "note" }, "The roads come from OpenFreeMap and the hills from Amazon's public data. Both can tell roughly where you are from what is asked for."),
          h("div", { class: "row tight" }, btn("Get the map (" + mb(m.need.length) + ")", () => mapDo({ action: "fetch" }), { main: true }), btn("Load it from a file", () => D.loadFile()))) : null,
    m.note && !m.busy ? h("p", { class: m.bad ? "note err" : "note" }, m.note) : null,
    m.pieces.length ? h("p", { class: "note" }, "Roads, water and towns: ", out("https://openfreemap.org", "OpenFreeMap"), " ", out("https://www.openmaptiles.org/", "© OpenMapTiles"), " Data from ", out("https://www.openstreetmap.org/copyright", "© OpenStreetMap contributors"), ", some through Overture Maps Foundation, under the Open Database License. Hills: Terrain Tiles by Mapzen. United States and global terrain data courtesy of the U.S. Geological Survey. Canada terrain data contains information licensed under the Open Government Licence – Canada. ", out("/api/map/LICENSE.txt", "All credits and the license"), ".") : null]);
  set(D.keep, [m.pieces.length, m.busy, arm === "maps"], () => [btn("Load a map from a file", () => D.loadFile(), { disabled: m.busy }),
    m.pieces.length ? h("a", { class: "b", href: "/api/map/skyhop73-map.zip", download: "skyhop73-map.zip" }, "Save the map to a file (" + Math.max(1, Math.round(m.pieces.reduce((n, p) => n + p.size, 0) / 1048576)) + " MB)") : null,
    m.pieces.length ? btn(arm === "maps" ? "Remove them: are you sure?" : "Remove saved maps", () => { if (confirmOnce("maps")) mapDo({ action: "clear" }); }, { disabled: m.busy }) : null]);
}

function drawTalk(ps) {
  const all = talks(), order = Object.values(all).sort((a, b) => b.last - a.last);
  if (!D.peer && order.length) D.peer = order[0].call;
  const c = D.peer, t = c && all[c], p = ps.find(x => x.call === c);
  // What comes in for the conversation on the screen has been seen.
  if (D.chosen && t && t.fresh && document.visibilityState === "visible" && D.marked !== t.last) { D.marked = t.last; seen(t); }
  const chips = order.slice(0, 6).map(x => [x.call, x.fresh]);
  if (c && !chips.some(x => x[0] === c)) chips.push([c, 0]);
  set(D.chips, [chips, c], () => chips.map(([n, f]) => h("button", { type: "button", class: "b mono", "aria-pressed": String(n === c), onclick: () => choosePeer(n) }, n + (f ? " " + f + " new" : ""))));
  const me = S.map.here ? S.map : null;
  const who = !c ? null : [c, p ? [p.comment, p.secret ? "(position for the mesh only)" : ""].filter(Boolean).join(" ") : "", p ? [p.placed && me ? far(me, p) + " of you" : "", "last heard " + ago(p.ago)].filter(Boolean).join(", ") : onAPRS(c) ? "Through the iGate " + (aprsVia() || "of your choice") + ". Messages from APRS are not verified." : "Not heard lately. Clouds will look for it.",
    !p ? "" : p.down ? "Not answering now" : p.hops > 1 ? "Reached through " + p.via : "Direct: you hear it at " + Math.round(p.db) + " dB" + (p.their != null ? ", it hears you at " + Math.round(p.their) + " dB" : "")];
  if (p && p.hops === 1 && p.db == null) who[3] = "Heard directly";
  set(D.who, who, () => who ? [h("div", {}, h("span", { class: "mono" }, who[0]), " " + who[1]), h("div", {}, who[2]), who[3] ? h("div", {}, who[3]) : null] : "Choose a station on the map or in the list to write to it.");
  const list = (t ? t.list : []).slice(-20).map(({ m, out }) => {
    const x = parts(m.body), long = x.text.length > 240 || x.files.length > 0;
    return [m.id, out, m.aprs ? "" : m.subject, x.text.trim().slice(0, 240) + (x.text.trim().length > 240 ? "…" : ""), long, out ? status(m, "sent") : when(m.time) + (m.read ? "" : ", new") + (m.aprs ? ", not verified" : "") + (m.keyState === "changed" ? ". Warning: signed with a different key than before" : ""), out ? when(m.time) : ""];
  });
  const key = JSON.stringify(list);
  if (D.shown !== key || D.for !== c) {
    const low = D.for !== c || D.thread.scrollHeight - D.thread.scrollTop - D.thread.clientHeight < 40;
    D.shown = key; D.for = c;
    D.thread.replaceChildren(...(list.length ? list.map(([id, out, subj, text, long, note, at]) => h("div", { class: out ? "say out" : "say" }, h("div", {}, subj ? h("strong", {}, subj) : null, subj && text ? h("br", {}) : null, text, long ? h("button", { type: "button", class: "link", onclick: () => openMail(id, out) }, "Open in the Mailbox") : null), h("span", {}, [at, note].filter(Boolean).join(", "))))
      : c ? [h("p", { class: "note" }, "No messages with this station yet.")] : []));
    if (low) D.thread.scrollTop = D.thread.scrollHeight;
  }
  D.label.textContent = c ? "Message to " + c + (S.settings.mode === "radio" && S.settings.txOff ? " (transmit is off, so it will wait here)" : "") : "Message";
  count();
}
function openMail(id, out) { const m = S.mail[out ? "sent" : "inbox"].find(x => x.id === id); if (!m) return; folder = out ? "sent" : "inbox"; page = "mail"; pick(m); window.scrollTo(0, 0); }

function drawList(ps) {
  const me = S.map.here ? S.map : null;
  const rows = ps.map(p => [p.call, p.placed && me ? far(me, p) : p.placed ? p.lat.toFixed(5) + ", " + p.lon.toFixed(5) : "Not given", heard(p), p.db == null ? "" : Math.round(p.db) + " dB" + (p.their != null ? ", hears you at " + Math.round(p.their) + " dB" : "") + (p.down ? ", not answering" : ""), ago(p.ago), [p.cloud ? "Cloud: repeater" + (p.mailbox ? " and mailbox" : "") : "", p.comment, p.secret ? "(for the mesh only)" : ""].filter(Boolean).join(". ")]);
  set(D.list, [rows, D.peer], () => {
    const t = table(["Station", "Where", "Heard", "Signal", "Last heard", "About"], rows.map(([c, ...r]) => [h("button", { type: "button", class: "link mono", "data-k": "s" + c, onclick: () => choosePeer(c) }, c), ...r]), "Nobody heard yet. Stations announce themselves when they start, and every 10 minutes.");
    t.querySelectorAll("tbody tr").forEach((e, i) => e.classList.toggle("on", rows[i][0] === D.peer));
    return t;
  });
}

function update() {
  const ps = around();
  drawStats(ps);
  const names = [["all", "Everyone"], ["one", "Heard directly"], ["two", "Through a cloud"]];
  set(D.filters, D.filter, () => names.map(([id, n]) => btn(n, () => { D.filter = id; update(); }, { on: D.filter === id })));
  drawTalk(ps);
  // The cloud a station was heard through stays on the map with it.
  const vias = new Set(ps.filter(p => p.hops > 1).map(p => p.via));
  D.map.update([...mePoint(), ...ps.filter(p => p.placed && (D.filter === "all" || (D.filter === "one" ? p.hops === 1 : p.hops > 1 || vias.has(p.call))))], D.peer);
  drawArea(); drawList(ps);
}
show.dashboard = {
  live: true, // it never disturbs what is being typed
  key: () => [S.settings, S.me.home, S.me.neighbors.map(n => [n.call, Math.round(n.snr), Math.round(n.their), n.down, n.lat, n.lon, n.role, Math.floor(n.ago / 60)]), Math.round(S.me.load * 100), S.aprs, S.map, S.radio.keyed, S.radio.ok, S.radio.status, arm === "maps", S.mail.inbox.map(m => [m.id, m.read]), S.mail.sent.map(m => [m.id, m.status, m.heldAt])],
  draw(root) {
    if (!D) buildDash();
    if (D.el.some(e => e.parentNode !== root) || root.children.length !== D.el.length) { root.replaceChildren(...D.el); D.thread.scrollTop = D.thread.scrollHeight; }
    update();
  }
};

// The map on the Stations screen, with everyone whose place is known.
let posMap = null;
function positionsMap() {
  if (!posMap) posMap = new LocalMap(c => { if (c === S.settings.call) return; go("dashboard"); if (!D) buildDash(); choosePeer(c); });
  posMap.update([...mePoint(), ...around().filter(p => p.placed)], null);
  return posMap.el;
}
