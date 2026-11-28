"use strict";

/* ================= the big screen's template window =================
 *
 * The configuration of the five steps as the template window shows it
 * (PORTTOOL-FLOW.md C.3.10 「模板」): layer 2 is a block per step, layer 3
 * the chosen step's settings; the page is index.html?embed=template.
 */

// How many items a step's configuration runs on this board.
function subPicked(k) {
  return catalog.items.filter(it => it.stages.includes(k) && cfgPortOn(k, it.port) && cfgOn(k, it)).length;
}

// The aging items in three groups: [ports_off key, label key] (PORTTOOL-FLOW.md C.3.9, C.3.10).
const AGE_GROUPS = [
  ["tpl.age.grp.nowire", [["temp", "line.age.item.temp"], ["sd", "line.age.item.sd"], ["sdram", "line.age.item.sdram"],
    ["rtc", "line.age.item.rtc"]]],
  ["tpl.age.grp.harness", [["dout", "line.age.item.dout"], ["aout", "line.age.item.aout"], ["rs232", "line.age.item.rs232"],
    ["rs485", "tpl.age.rs485"]]],
  ["tpl.age.grp.peer", [["can", "tpl.age.can"], ["eth", "tpl.age.eth"], ["knx", "tpl.age.knx"], ["usb", "tpl.age.usb"]]],
];

function tplSub(k) {
  if (k === "func" || k === "user") { return T("full.picked", { n: subPicked(k) }); }
  if (k === "aging") { return durLabel(cfgDuration("aging")); }
  return T(k === "check" ? "tpl.why.notyet" : "tpl.why.undef");
}
// A greyed row: label, a disabled field showing what happens now, the reason.
function greyRow(g, label, value, why) {
  const inp = el("input"); inp.value = value; inp.disabled = true; inp.style.width = "120px";
  const v = el("span"); v.append(inp, el("span", "why", " " + T(why)));
  g.append(el("span", null, T(label)), v);
}
function tplCard(title, rows) {
  const c = el("div", "tplcard"), g = el("div", "gr");
  c.appendChild(el("b", null, T(title)));
  for (const r of rows) { greyRow(g, ...r); }
  c.appendChild(g);
  return c;
}
function tplAging(cards) {
  cards.appendChild(el("div", "note", T("tpl.note.aging")));
  const c = el("div", "tplcard"), g = el("div", "gr");
  c.appendChild(el("b", null, T("line.step.2")));
  // Typed in: "<n>" hours or "<n>m" minutes (decision 193; agingDurSecs in stagecfg.go).
  const d = cfgDuration("aging"), mins = /m$/.test(d);
  const num = el("input"), unit = el("select");
  num.type = "number"; num.min = "1"; num.step = "1"; num.style.width = "80px";
  num.value = mins ? d.slice(0, -1) : d;
  for (const [v, k] of [["m", "tpl.age.unit.min"], ["h", "tpl.age.unit.hour"]]) {
    const o = el("option", null, T(k)); o.value = v; o.selected = (v === "m") === mins; unit.appendChild(o);
  }
  const save = () => {
    const n = num.value.trim();
    if (!/^[1-9][0-9]*$/.test(n)) { showMessage(T("go.stagecfg.bad_aging"), true); renderShell(); return; }
    cfgSetDuration("aging", unit.value === "m" ? n + "m" : n);
  };
  num.onchange = save; unit.onchange = save;
  const dur = el("span"); dur.append(num, " ", unit);
  g.append(el("span", null, T("tpl.age.dur")), dur);
  // Only aging's limit; ① keeps the criteria plan's (decision 193; agingTemp in stagecfg.go).
  const tmax = el("input"), tcell = el("span");
  tmax.type = "number"; tmax.min = "1"; tmax.max = "100"; tmax.step = "1"; tmax.style.width = "80px";
  tmax.value = String(cfgOf("aging").temp_max || "");
  tmax.onchange = () => {
    const n = tmax.value.trim();
    if (!/^[1-9][0-9]*$/.test(n) || Number(n) > 100) { showMessage(T("go.stagecfg.bad_temp", { max: 100 }), true); renderShell(); return; }
    cfgChange("aging", c => { c.temp_max = Number(n); });
  };
  tcell.append(tmax, el("span", "why", " " + T("tpl.age.temp_note")));
  g.append(el("span", null, T("tpl.age.temp_max")), tcell);
  c.appendChild(g);
  cards.appendChild(c);
  for (const [title, items] of AGE_GROUPS) {
    const card = el("div", "tplcard"), hd = el("div", "th");
    hd.appendChild(el("b", null, T(title)));
    card.appendChild(hd);
    for (const [key, label] of items) {
      if (key === "usb") { card.appendChild(tplAgeUsb(label)); continue; }
      const lab = el("label"), cb = el("input");
      cb.type = "checkbox"; cb.dataset.agepick = key;
      cb.checked = cfgPortOn("aging", key); cb.onchange = () => cfgSetPort("aging", key, cb.checked);
      lab.append(cb, " " + T(label));
      lab.style.display = "block";
      card.appendChild(lab);
      if (key === "dout") { card.appendChild(tplAgeRelay()); }
    }
    infoButton(card, hd, title);
    cards.appendChild(card);
  }
}
// DO / relay -> DI: how often the next relay closes, seconds (agingRelay in stagecfg.go).
function tplAgeRelay() {
  const row = el("div", "par"), inp = el("input");
  inp.type = "number"; inp.min = "1"; inp.max = String(AGE_RELAY_MAX); inp.step = "1"; inp.style.width = "80px";
  inp.value = String(cfgOf("aging").relay_s || "");
  inp.dataset.agerelay = "1";
  inp.onchange = () => {
    const n = inp.value.trim();
    if (!/^[1-9][0-9]*$/.test(n) || Number(n) > AGE_RELAY_MAX) { showMessage(T("go.stagecfg.bad_relay", { max: AGE_RELAY_MAX }), true); renderShell(); return; }
    cfgChange("aging", c => { c.relay_s = Number(n); });
  };
  row.append(T("tpl.age.relay") + " ", inp, el("span", "why", " " + T("tpl.age.relay_note")));
  return row;
}
const AGE_RELAY_MAX = 3600;   // agingRelayMax in stagecfg.go
// USB: not connected, or run alongside a PC outside the oven, which ticks it (decision 202).
function tplAgeUsb(label) {
  const row = el("div"), sel = el("select");
  sel.dataset.ageusb = "1";
  for (const [v, k] of [["off", "tpl.age.usb.off"], ["run", "tpl.age.usb.run"]]) {
    const o = el("option", null, T(k)); o.value = v; o.selected = (v === "run") === cfgPortOn("aging", "usb"); sel.appendChild(o);
  }
  sel.onchange = () => cfgSetPort("aging", "usb", sel.value === "run");
  row.append(T(label) + " ", sel, expl(el("div", "why", T("tpl.age.usb_note"))));
  return row;
}
function tplStep(top, host, cards) {
  top.textContent = ""; host.textContent = "";
  const bl = el("div", "tplblocks");
  for (const s of TPL_SUBS) {
    const b = el("div", "tplblk" + (s.k === view ? " cur" : ""));
    b.dataset.tplstep = s.k;
    b.append(el("b", null, T(s.name)), el("div", "hint", tplSub(s.k)));
    b.onclick = () => pickView(s.k);
    bl.appendChild(b);
  }
  host.appendChild(bl);
  if (view === "aging") { tplAging(cards); return; }
  if (view === "check") {
    cards.appendChild(tplCard("line.step.3", [["tpl.check.fails", "0", "tpl.why.check"], ["tpl.check.temp", "—", "tpl.why.check"], ["tpl.check.rounds", T("tpl.check.full"), "tpl.why.check"]]));
    return;
  }
  if (view === "safety") {
    cards.appendChild(tplCard("tpl.safety.scan", [["tpl.safety.code", "—", "tpl.why.undef"]]));
    cards.appendChild(tplCard("tpl.safety.ins", [["tpl.safety.volt", "—", "tpl.why.undef"], ["tpl.safety.min", "—", "tpl.why.undef"]]));
    cards.appendChild(tplCard("tpl.safety.hv", [["tpl.safety.volt", "—", "tpl.why.undef"], ["tpl.safety.secs", "—", "tpl.why.undef"], ["tpl.safety.leak", "—", "tpl.why.undef"]]));
    return;
  }
  if (view === "user") {
    // Step ⑤ runs the demo on a real board (PORTTOOL-FLOW.md C.3.6 「功能 / 老化 / 用户级有什么不同」).
    cards.appendChild(el("div", "hint warn", T("cfg.user_demo"))).dataset.userdemo = "1";
    cards.appendChild(tplCard("tpl.user.title", [["tpl.user.boot", "—", "tpl.why.delivery"], ["tpl.user.demo", "FixtureDemo", "tpl.why.delivery"]]));
    cards.appendChild(tplUserDur());
  }
  const port = catalog.ports.find(p => p.port === lport);
  if (!port) { return; }
  const sub = TPL_SUBS.find(s => s.k === view);
  const hd = el("div", "sechd", T("full.sechd", { sub: T(sub.name), port: port.label }));
  hd.dataset.sechd = view + "|" + port.port;
  cards.appendChild(hd);
  if (!cfgPortOn(view, port.port)) {
    cards.appendChild(el("div", "hint", T("full.port_off", { sub: T(sub.name) }))).dataset.portoff = port.port;
    return;
  }
  cards.appendChild(el("div", "hint", T("shell.cfg_note")));
  renderPortCards(cards, port);
  if (view === "user") { cfgReadOnly(cards); }
}
// ⑤ takes everything but its duration from ① (decision 203; userFollowsFunc in stagecfg.go).
const USER_DURATIONS = ["once", "10m", "30m", "1"];   // stageDurations in stagecfg.go
function tplUserDur() {
  const c = el("div", "tplcard"), g = el("div", "gr"), sel = el("select");
  sel.dataset.userdur = "1";
  for (const d of USER_DURATIONS) {
    const o = el("option", null, durLabel(d)); o.value = d; o.selected = cfgDuration("user") === d; sel.appendChild(o);
  }
  sel.onchange = () => cfgSetDuration("user", sel.value);
  g.append(el("span", null, T("tpl.user.dur")), sel);
  c.append(el("b", null, T("line.step.5")), g, el("div", "hint", T("tpl.user.follow")));
  return c;
}
// Shows the cards as they are: only the 「说明」 buttons and ⑤'s time still work.
function cfgReadOnly(host) {
  for (const x of host.querySelectorAll("input, select:not([data-userdur]), textarea, button:not(.infobtn)")) { x.disabled = true; }
}
