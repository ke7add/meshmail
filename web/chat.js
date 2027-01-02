"use strict";
// Live chat: the Chat screen, and the count of new lines beside its name and in
// the browser tab.

// The number of the last line seen is kept in this browser, for each callsign.
const talkKey = () => "meshmail.chat." + S.settings.call;
let rang = null;
function newTalk() {
  if (!S.ready || !S.chat) return 0;
  const ls = S.chat.lines, top = ls.length ? ls[ls.length - 1].n : 0;
  let at = +(pref.get(talkKey()) || 0);
  if (at > top || page === "chat" && document.visibilityState === "visible" && at < top) pref.set(talkKey(), at = top);
  const fresh = ls.filter(l => l.n > at && !l.mine);
  // A sound for what comes while this screen is not in view.
  if (S.chat.in && rang && rang.call === S.settings.call && fresh.some(l => l.n > rang.n) && soundOn("chat")) chime("chat");
  rang = { call: S.settings.call, n: top };
  return fresh.length;
}

// What became of a line of our own.
function lineStatus(l) {
  const by = l.passed ? "passed on by " + l.passed : "";
  const named = cs => cs.map(c => (l.newKey || []).includes(c) ? c + " (new key, not accepted)" : c).join(", ");
  const idle = l.idle || [], read = l.heard.filter(c => !idle.includes(c));
  if (l.heard.length) return [read.length ? "Got by " + named(read) : "", idle.length ? (read.length ? "reached " : "Reached ") + named(idle) + ", where nobody has the page open" : "", by].filter(Boolean).join(", ");
  if (l.status === "waiting") return S.chat.busy ? "Waiting for mail on the channel" : "Waiting for the channel";
  if (l.status === "failed") return "Not sent";
  return (l.status === "again" ? "Sent more than once" : "Sent") + (by ? ", " + by : "") + (by ? "" : ". Nobody has said they got it" + (l.status === "again" ? "" : " yet"));
}

// A line that had to be sent again can come after the writer's next one. Within
// three minutes each writer's lines are shown in the order they were written.
function inOrder(ls) {
  const out = [...ls];
  for (let i = 1; i < out.length; i++)
    for (let j = i, k = i - 1; k >= 0 && new Date(out[i].at) - new Date(out[k].at) < 180e3; k--)
      if (out[k].from === out[j].from && out[k].num > out[j].num) { [out[k], out[j]] = [out[j], out[k]]; j = k; }
  return out;
}

let C = null;
async function chatDo(action, text) { try { await call("/api/chat", { action, text }); problem = ""; return true; } catch (e) { C.err.textContent = e.message; C.err.hidden = false; return false; } finally { last = ""; await refresh(); } }
function chatCount() {
  const n = [...C.text.value].length, most = S.chat ? S.chat.most : 200;
  C.count.textContent = n ? n + " of " + most : "";
  C.send.disabled = !C.text.value.trim() || n > most;
}
async function chatSay() {
  const t = C.text.value;
  if (C.sending || !t.trim() || [...t].length > S.chat.most) return;
  C.sending = true; C.err.hidden = true;
  C.text.value = ""; chatCount();
  if (!await chatDo("say", t) && !C.text.value) C.text.value = t; // nothing typed is lost
  C.sending = false; chatCount();
}
function buildChat() {
  C = { shown: "" };
  C.top = h("div", { class: "stack" });
  C.lines = h("div", { class: "thread chat", role: "log", "aria-live": "polite", "aria-label": "Chat", tabindex: 0 });
  C.text = h("input", { autocomplete: "off", "data-k": "chat", oninput: () => { C.err.hidden = true; chatCount(); } });
  C.send = h("button", { type: "submit", class: "b main" }, "Send");
  C.count = h("p", { class: "note" }); C.err = h("p", { class: "err", role: "alert", hidden: true });
  C.form = h("form", { class: "stack tight", onsubmit: e => { e.preventDefault(); chatSay(); } },
    h("label", { class: "f" }, "Say something to everyone in reach", C.text),
    h("div", { class: "row between nowrap" }, C.count, C.send), C.err);
  C.keys = h("div", { class: "stack" });
  C.who = h("div", { class: "stack" });
  C.set = h("div", { class: "stack" });
  C.el = [C.top, C.keys, h("div", { class: "cols" }, h("section", { class: "wide stack", "aria-label": "Lines" }, C.lines, C.form), h("div", { class: "stack" }, C.who, C.set))];
  chatCount();
}
// put redraws a part only when what it shows has changed.
function put(el, key, kids) { key = JSON.stringify(key); if (el.dataset.key === key) return; el.dataset.key = key; el.replaceChildren(...kids().filter(Boolean)); }
show.chat = {
  live: true,
  key: () => [S.chat, S.settings.chat, S.settings.mode, S.settings.txOff, S.settings.role, S.me.home],
  draw(root) {
    if (!C) buildChat();
    if (C.el.some(e => e.parentNode !== root) || root.children.length !== C.el.length) { root.replaceChildren(...C.el); C.lines.scrollTop = C.lines.scrollHeight; }
    const v = S.chat, c = S.settings, real = c.mode === "radio";
    put(C.top, [v.in, real && c.txOff], () => [
      h("div", { class: "row between" }, h("h1", {}, "Chat"), v.in ? btn("Leave the chat", () => chatDo("leave")) : btn("Join the chat", () => chatDo("join").then(() => C.text.focus()), { main: true })),
      h("p", {}, "Type to everyone at once, like a net or a round table. Lines go out as soon as the channel is free, and clouds (repeaters) pass them on. Nothing is kept for someone who is not there: for that, write a message."),
      h("p", { class: "note" }, "Anyone listening can read this. Lines are signed with your callsign, never hidden." + (v.in ? "" : " You can read along without joining. Joining tells the others that you are here, and then your station says which lines it has got.")),
      real && c.txOff ? h("p", { class: "box" }, "Transmit is off, so you can only read along. Switch it on in Setup, Radio to take part.") : null]);
    const odd = v.who.filter(w => w.key);
    put(C.keys, odd.map(w => [w.call, w.key]), () => odd.map(w => h("div", { class: "box stack tight", role: "status" },
      h("p", { class: w.key === "two" ? "err" : "" }, w.key === "two" ? "Two different keys have been in use for " + w.call + " in the last half hour. Two stations may be using the callsign, and one of them may not be who it says." : w.call + " has a new key. That is normal after setting SkyHop73 up again or on a new computer, but it could also be someone else using the callsign."),
      h("p", { class: "note" }, w.key === "two" ? "If you find out which is the right one, you can accept a new key on the Stations page." : "Ask its owner by phone or in person. Until you accept the key, its lines are marked and your station does not pass them on."),
      w.key === "two" ? null : h("div", {}, btn("Accept the new key for " + w.call, () => call("/api/key/accept", { call: w.call }).then(refresh))))));
    put(C.who, v.who.map(w => [w.call, w.key, Math.floor(w.ago / 60)]), () => [h("h2", {}, "Who is here"),
      v.who.length ? h("div", { class: "present" }, v.who.map(w => h("div", { class: "row between" }, h("span", {}, mono(w.call), " ", h("span", { class: "note" }, "heard " + ago(w.ago))), btn("Message", () => write(w.call))))) :
        h("p", { class: "note" }, "Nobody else is in the chat as far as this station knows. Say hello: someone may be reading along.")]);
    put(C.set, [c.chat, v.hasHF, c.role, v.lines.length > 0, arm === "chat"], () => {
      const far = h("select", { "data-k": "chathops", onchange: () => { const n = +far.value; far.blur(); change({ chat: { hops: n } }); } },
        [[1, "Only stations that hear me directly"], [2, "Through one cloud"], [3, "Through two clouds"], [4, "Through three clouds"]].map(([n, t]) => h("option", { value: n }, t)));
      far.value = c.chat.hops;
      return [h("label", { class: "f" }, "How far your lines go", far), h("p", { class: "note" }, "Every cloud sends the line again, so further takes more of everyone's air time."),
        v.hasHF ? check("Chat on HF too", c.chat.hf, x => change({ chat: { hf: x } }), "chathf") : null,
        v.hasHF ? h("p", { class: "note" }, "HF is slow: a line takes 4 to 7 seconds there, and may be heard very far away." + (c.role ? " As a cloud, your station then also passes what it hears on VHF on to HF." : "")) : null,
        v.lines.length ? h("div", {}, btn(arm === "chat" ? "Press again to clear it" : "Clear this page", () => { if (confirmOnce("chat")) chatDo("clear"); })) : null];
    });
    const shown = inOrder(v.lines).map(l => [l.n, l.from, l.text, l.mine, l.mine ? lineStatus(l) : l.key, when(new Date(l.at) / 1000)]), key = JSON.stringify(shown);
    if (C.shown !== key) {
      const low = !C.shown || C.lines.scrollHeight - C.lines.scrollTop - C.lines.clientHeight < 60 || (shown.length && shown[shown.length - 1][3] && shown[shown.length - 1][0] !== C.top1);
      C.shown = key; C.top1 = shown.length ? shown[shown.length - 1][0] : 0;
      C.lines.replaceChildren(...(shown.length ? shown.map(([, from, text, mine, st, at]) => h("div", { class: mine ? "say out" : "say" },
        h("span", {}, mine ? at : [mono(from), " " + at]), h("div", {}, text),
        mine ? h("span", {}, st) : st ? h("span", { class: st === "changed" ? "err" : "" }, st === "changed" ? "Warning: signed with a different key than the one known for " + from : "Not checked yet: this station does not know " + from + "'s key") : null)) :
        [h("p", { class: "note" }, "No lines yet.")]));
      if (low) C.lines.scrollTop = C.lines.scrollHeight;
    }
    chatCount();
  }
};
