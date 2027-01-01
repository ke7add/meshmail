"use strict";
// The guided first setup: what to do next, one step at a time, first on the
// practice channel and then on a real radio. A step is done when the station
// shows that it is, so there is nothing to tick off. The guide never turns
// transmit on: that is the operator's own step.

let gopen = null;    // the step held open; null is the first one that is not done
let gsound = false;  // the receiver has been heard since the page was opened
let gbad = 0;         // since when the modem has not been running
let gpicked = false; // the guide has already proposed a sound card

// What the sound chip in a radio interface usually calls itself.
const looksLikeRadio = /usb|c-?media|cm1(08|19)|codec|digirig|signalink/i;

// firstForm is all that a new station is asked: who it is, and where to start.
function firstForm() {
  const err = h("p", { class: "err", role: "alert", hidden: true });
  const callI = h("input", { maxlength: 12, required: true, spellcheck: "false", autocomplete: "off", autocapitalize: "characters", autofocus: true });
  const way = (v, name, more, on) => h("label", { class: "c way" }, h("input", { type: "radio", name: "way", value: v, checked: on }), h("span", {}, h("strong", {}, name), h("span", { class: "more" }, more)));
  const role = h("select", {}, ["Station", "Area cloud (area repeater)", "Backbone cloud (backbone repeater)"].map((t, i) => h("option", { value: i }, t)));
  const place = h("select", {}, S.places.map((p, i) => h("option", { value: i }, p.Name))); place.value = S.settings.place;
  const join = h("input", { placeholder: "192.168.1.20", spellcheck: "false" });
  const start = h("button", { type: "submit", class: "b main" }, "Start");
  const form = h("form", { id: "setup", class: "stack", onsubmit: async e => {
    e.preventDefault(); start.disabled = true; err.hidden = true;
    const radio = form.elements.way.value === "radio";
    try {
      await call("/api/settings", { call: callI.value, mode: radio ? "radio" : join.value.trim() ? "join" : "practice", join: join.value, role: +role.value, place: +place.value });
      form.remove(); rdraft = {}; page = tabNow.setup = "guide"; draw.top = last = ""; await refresh();
    } catch (x) { err.textContent = x.message; err.hidden = false; }
    start.disabled = false;
  } },
    h("h1", {}, "Welcome to SkyHop73"), h("p", {}, "Messages and live chat by radio, with no internet. Two questions, and then a guide takes you through the rest."),
    h("label", { class: "f" }, h("span", {}, "Your callsign", h("span", { class: "more" }, "Still waiting for your licence? Type N0CALL and try the practice channel. You can change it later.")), callI),
    h("fieldset", { class: "stack tight" }, h("legend", {}, "Where would you like to start?"),
      way("practice", "On the practice channel", "No radio needed. The other stations are made up and nothing is ever transmitted, so you can try anything.", true),
      way("radio", "With my radio", "For a radio connected to this computer through a sound card interface or a USB cable. SkyHop73 only listens until you turn transmit on yourself.")),
    h("details", { "data-k": "firstmore" }, h("summary", {}, "More choices"), h("div", { class: "stack" },
      h("p", { class: "note" }, "Most people can leave these alone. All of them can be changed later in Setup."),
      h("label", { class: "f" }, "This station is", role), h("label", { class: "f" }, "Where it stands on the practice map", place),
      h("label", { class: "f" }, "To share the practice channel of another computer, the address shown there", join))),
    err, h("div", { class: "row" }, start));
  return form;
}

const wrote = to => S.mail.sent.some(m => !m.kind && (!to || m.to === to));
// Made-up stations have calls in Q, which no real one has.
const real1 = a => !a.startsWith("Q");
// A modem that is only starting is not yet a failure.
const gfailed = () => gbad && Date.now() - gbad > 8000;
const gwrong = () => gfailed() ? h("p", { class: "err", role: "alert" }, rv(0).status) : null;
const talked = () => S.chat.lines.some(l => l.mine && (l.status === "sent" || l.status === "again"));

function guideSteps() {
  if (!S || !S.ready) return [];
  return S.settings.mode === "radio" ? radioSteps() : practiceSteps();
}

function practiceSteps() {
  const c = S.settings, first = S.mail.sent.find(m => m.to === "QK7PAL" && !m.kind), cloud = S.me.home;
  return [
    { title: "Let your station find a cloud", done: !!cloud, body: () => [
      h("p", {}, "A cloud is a repeater for messages: it passes them on to stations you cannot hear yourself. Your station is calling now, and the nearest cloud will answer. This takes up to a minute.")] },
    { title: "Send your first message", done: !!first && first.status === "delivered", body: () => [
      h("p", {}, "Write to QK7PAL, a made-up station six hops away. SkyHop73 finds the way there by itself, and QK7PAL writes back."),
      first ? h("p", { class: "box", role: "status" }, "Your message: " + status(first, "sent") + ". You can go on while it travels.") : null,
      h("div", { class: "row" }, btn(first ? "Look at it" : "Write to QK7PAL", () => { if (first) { folder = "sent"; go("mail"); } else write("QK7PAL", "Hello"); }, { main: !first }))] },
    { title: "Chat live", done: talked(), body: () => [
      h("p", {}, "Chat is for everyone in reach at once, like a net. QK7ANN, another made-up station, is there and answers."),
      h("div", { class: "row" }, btn("Open Chat", () => go("chat"), { main: true }))] },
    { title: "See mail wait for someone who is away", done: wrote("QK7SAM"), body: () => [
      h("p", {}, "QK7SAM is switched off. Write to it anyway: the message waits in a mailbox near it. Then switch QK7SAM on under Practice region, and it is delivered."),
      h("div", { class: "row" }, btn("Write to QK7SAM", () => write("QK7SAM", "When you are back"), { main: true }), btn("Open Practice region", () => go("region")))] },
    { title: "Move on to your radio", done: false, body: () => [
      h("p", {}, "When you have a licence and a radio, this is what you need:"),
      h("ul", {}, h("li", {}, "a VHF or UHF FM radio, or an HF radio with single sideband"), h("li", {}, "a sound card interface between the radio and this computer. Many newer radios have one built in and need only a USB cable"), h("li", {}, "another station nearby with SkyHop73, on the same frequency")),
      S.radio.builtin ? null : h("p", { class: "note" }, "This version has no built-in modem for this kind of computer, so you also need a modem program such as Dire Wolf."),
      h("p", {}, "The guide then goes on with your radio. SkyHop73 only listens until you turn transmit on yourself. Your practice mail stays on this computer."),
      c.call.startsWith("N0CALL") ? h("p", { class: "box" }, "N0CALL is only for practice. Put in your own callsign under ", h("button", { type: "button", class: "link", onclick: () => go("station") }, "Station"), " first.") :
        h("div", { class: "row" }, btn("Set up my radio", () => { gopen = null; rdraft = {}; change({ mode: "radio" }); }, { main: true }))] },
  ];
}

function gsave(k) {
  return btn(rsaving ? "Saving…" : "Save and go on", async () => {
    rsaving = true; last = ""; draw(true);
    try { await saveRadio(0, k.patch()); rdraft = {}; gopen = null; problem = ""; rsaving = false; last = ""; await refresh(); } catch (e) { rsaving = false; fail(e); }
  }, { main: true, disabled: rsaving });
}

function soundText() {
  const r = rv(0);
  return !r.ok ? r.status || "The modem is starting." : !r.live ? "Waiting for the modem to report the sound." : r.now > -50 ? "Sound is coming in: " + Math.round(r.now) + " dB." : "Almost silent: " + Math.round(r.now) + " dB.";
}

function radioSteps() {
  const c = S.settings, rc = radios()[0], r = rv(0), ns = S.me.neighbors || [], own = rc.kind === "kiss" || !S.radio.builtin, hf = rc.band === "hf";
  if (r.live && r.now > -50) gsound = true;
  gbad = r.ok || r.off ? 0 : gbad || Date.now();
  const other = () => [h("p", {}, "You use a modem program of your own, so the sound card and the keying are set there."), h("div", { class: "row" }, btn("Open the radio settings", () => go("radio"), { main: true }))];
  const t = S.radio.tune || {};
  return [
    { title: "Choose the sound card", done: own ? r.ok : !!rc.in && rc.in !== "default" && !gfailed(), body: () => {
      if (own) return other();
      const k = radioKit(0);
      // Propose the card that looks like a radio interface, if only one does.
      if (rdev && !gpicked) {
        gpicked = true;
        for (const w of ["in", "out"]) { const l = (rdev[w] || []).filter(x => looksLikeRadio.test(x.name)); if (k.d[w] === "default" && l.length === 1) k.d[w] = l[0].id; }
      }
      return [...radioBand(k), ...soundPart(k), proposed(k), gwrong(), h("div", { class: "row" }, gsave(k))];
    } },
    { title: "Say how the radio is keyed", done: own ? r.ok : !!rc.ptt && rc.ptt !== "none", body: () => {
      if (own) return other();
      const k = radioKit(0);
      return [h("p", {}, "Keying means switching the radio from receive to transmit. Saving this does not transmit anything."),
        h("ul", { class: "note" }, h("li", {}, "An interface box for an FM radio, such as a DRA or a Digirig: most key through the sound card's chip, some through a serial port line."), h("li", {}, "A SignaLink keys itself from the audio."), h("li", {}, "An HF radio on a USB cable: by command.")),
        ...keyPart(0, k, false), h("div", { class: "row" }, gsave(k))];
    } },
    { title: "Listen", done: ns.length > 0 || gsound && !own, body: () => [
      h("p", {}, hf ? "Set the radio to upper sideband, with the widest filter, on the frequency your group uses." : "Set the radio to FM on the frequency your group uses. It must be the same for everyone. Turn off any tone squelch."),
      h("p", { class: "box", id: "gsound", role: "status" }, soundText()),
      h("p", {}, "Open the squelch for a moment. The number should jump up. If it stays almost silent, turn up the radio's volume, or choose another sound card in the first step."),
      ns.length ? h("p", {}, "Heard so far: " + ns.map(n => n.call).join(", ") + ".") : h("p", { class: "note" }, "Stations with SkyHop73 call every ten minutes, and show up under Stations as they are heard."),
      h("div", { class: "row" }, btn("Go on", () => { gsound = true; gopen = null; last = ""; refresh(); }, { disabled: !r.ok }))] },
    { title: "Turn transmit on", done: !c.txOff, body: () => [
      h("p", {}, "This step is yours alone: SkyHop73 never turns it on for you. Check these first."),
      h("ul", {}, h("li", {}, "You transmit as ", mono(c.call), ". That must be the callsign on your licence."),
        h("li", {}, hf ? "The frequency is open to data, and your licence covers it. In the United States a Technician may send data from 28.000 to 28.300 MHz at up to 200 watts, and a General or higher on more bands." : "The frequency is open to data, and your licence covers it. In the United States every licence from Technician up may send data on 2 metres from 144.1 to 148 MHz and on 70 centimetres, but keep to the part your local band plan gives to data."),
        h("li", {}, "Nobody is using the frequency for something else. Listen first."), h("li", {}, "An antenna is connected, and the power is set low to start with. Data works a transmitter hard.")),
      h("div", { class: "box stack" }, txCheck()), h("p", { class: "note" }, txNote)] },
    { title: "Set the transmit level", done: !own && (t.radio === 0 && t.best > 0 && !t.running || !!rc.txLevel && rc.txLevel !== 60) || own && ns.some(n => n.said), body: () => own ? other() : [...[tuneBox(0)].flat().filter(Boolean).slice(1),
      h("p", { class: "note" }, "This can wait until a station is in reach. The test is also in Setup, Radio.")] },
    { title: "Say hello", done: S.chat.lines.some(l => l.mine && l.heard.some(real1)) || S.mail.sent.some(m => !m.kind && m.status === "delivered" && real1(m.to)), body: () => [
      h("p", {}, "Chat with everyone in reach, or write to one station. A message waits for a station that is away. Chat does not."),
      h("div", { class: "row" }, btn("Open Chat", () => go("chat"), { main: true }), btn("Write a message", () => write("", "")))] },
  ];
}
const radioBand = k => [h("p", {}, "Plug in the interface, or the radio's USB cable, and close any other program that uses it."), h("label", { class: "f" }, "What the radio is for", k.sel("band", [["", "VHF and UHF, on FM"], ["hf", "HF, on single sideband"]]))];
const proposed = k => { const x = ((rdev && rdev.in) || []).find(x => x.id === k.d.in); return h("p", { class: "note" }, x && looksLikeRadio.test(x.name) ? "“" + x.name + "” looks like a radio interface." : "A radio interface usually has “USB” in its name. Choose the same one for both. The computer's own speakers and microphone are not it."); };

show.guide = {
  key: () => {
    const e = $("gsound"); if (e && e.textContent !== soundText()) e.textContent = soundText();
    return [gopen, S.settings, guideSteps().map(x => x.done), S.mail.sent.filter(m => !m.kind).map(m => [m.to, m.status]), S.me.home, S.me.neighbors.map(n => [n.call, n.down, n.said, Math.round(n.their), Math.round(n.snr)]), S.radio.tune, rv(0).ok, rdev, rdevErr, rsaving];
  },
  draw(root) {
    const all = guideSteps(), n = all.filter(x => x.done).length, next = all.findIndex(x => !x.done), at = gopen == null ? next : gopen, real = S.settings.mode === "radio";
    root.replaceChildren(...title("guide"),
      h("div", { class: "stack guide" }, h("p", {}, real ? "Your radio, one step at a time. " : "Try things out on the practice channel. Nothing here is transmitted. ", h("strong", {}, n + " of " + all.length + " steps done.")),
        h("ol", {}, all.map((x, i) => h("li", { class: x.done ? "done" : i === next ? "next" : "" },
          h("button", { type: "button", "data-k": "step" + i, "aria-expanded": String(i === at), onclick: () => { gopen = i === at ? -1 : i; last = ""; draw(true); } }, h("span", { class: "tick", "aria-hidden": "true" }, x.done ? "✓" : String(i + 1)), h("span", {}, x.title, x.done ? h("span", { class: "sr" }, " (done)") : null)),
          i === at ? h("div", { class: "stack" }, x.body()) : null))),
        next < 0 ? h("div", { class: "box row between" }, h("strong", {}, "You are on the air. 73!"), btn("To the dashboard", () => { if (S.settings.guide) call("/api/settings", { guide: false }); go("dashboard"); }, { main: true })) : null));
  }
};
