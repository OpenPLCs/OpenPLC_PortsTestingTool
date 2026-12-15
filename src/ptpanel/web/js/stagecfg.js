"use strict";

// The functional / user-level configurations and the line's aging (decisions 97, 190).
// Kept by the panel in porttool_stagecfg.json via /api/stagecfg;
// every change is saved on the spot and sends nothing to the board.
// PORTTOOL-FLOW.md C.3.6 "三种配置".

const CFG_VIEWS = ["func", "aging", "user"];
let stageCfgs = null;     // the last /api/stagecfg reply
let stageCfgLoading = false;

const isCfgView = v => CFG_VIEWS.includes(v);
const cfgOf = v => (stageCfgs && stageCfgs[v]) || {};
const cfgItem = (v, id) => (cfgOf(v).items || {})[id] || {};

async function loadStageCfgs() {
  if (stageCfgLoading) { return; }
  stageCfgLoading = true;
  try { stageCfgs = await api("/api/stagecfg"); } finally { stageCfgLoading = false; }
  renderShell();
}

// Same rule as stageCfg.on in stagecfg.go.
function cfgOn(v, it) {
  const c = cfgItem(v, it.id);
  if (c.on !== undefined) { return c.on; }
  // Reference board unused: what needs it starts unticked, the step is not greyed (decision 188).
  if (cfgRefUnused() && v !== "aging" && cfgFixedRef(it) && !it.peers.includes("ext") && cfgMethod(v, it.port) !== "self") { return false; }
  if (it.default_off) { return false; }   // the reference board cannot test it as wired by default (defaultOff, decisions 129, 135)
  return !it.exclusive || itemsOf(v, it.port).find(o => o === it || excludes(v, o, it)) === it; // shell.js
}
const cfgRefUnused = () => !!(stageCfgs && stageCfgs.ref_unused);
// AI / AO / DI / DO run against the reference board outside R&D, never a
// person; one with no such route is refused at the start (decisions 129, 130; fixedRef in stagecfg.go).
const cfgFixedRef = it => ["ain", "aout", "din", "dout", "relay"].includes(it.port);
// Functional / user-level: an item offering its port's test method runs with it (stageCfg.peer, decisions 196, 197).
const cfgOffers = (it, m) => m === "self" ? !!it.loop : it.peers.includes(m);
const cfgPeer = (v, it) => cfgFixedRef(it) && cfgHasMethod(v, it.port) && cfgOffers(it, cfgMethod(v, it.port))
    ? cfgMethod(v, it.port)
  : cfgFixedRef(it) ? (it.peers.includes("ref") ? "ref" : it.peers[0])
  : cfgItem(v, it.id).peer || (cfgRefUnused() ? it.peers[0] : cfgDefaultPeer(it));
// Ports whose functional / user-level card picks a test method (methodPorts in stagecfg.go, decisions 196, 197).
const CFG_METHOD_PORTS = ["din", "ain", "dout", "aout", "relay"];
const cfgHasMethod = (v, port) => v !== "aging" && CFG_METHOD_PORTS.includes(port);
// The loop-back harness a port sits on (ptitems.HarnessGroup): a group loops as a whole (decision 197).
const cfgGroup = port => ["din", "dout", "relay"].includes(port) ? "digital" : ["ain", "aout"].includes(port) ? "analog" : "";
// The methods a port offers (methodOK in stagecfg.go): AO has no outside instrument.
const cfgMethods = port => port === "aout" ? ["self", "ref"] : ["self", "ref", "ext"];
// Same rule as stageCfg.method: the harness when any port of the group is on it, else saved,
// else the reference board, or an outside instrument while it is unused.
function cfgMethod(v, port) {
  if (!cfgHasMethod(v, port)) { return "ref"; }
  const ms = cfgOf(v).methods || {};
  if (Object.keys(ms).some(o => ms[o] === "self" && cfgGroup(o) === cfgGroup(port))) { return "self"; }
  const m = ms[port];
  if (cfgMethods(port).includes(m)) { return m; }
  return cfgRefUnused() && cfgMethods(port).includes("ext") ? "ext" : "ref";
}
// Same rule as stageCfg.inMethod: only the chosen method's items are shown and run.
function cfgInMethod(v, it) {
  if (!cfgHasMethod(v, it.port)) { return true; }
  if (cfgPersonOnly(it)) { return true; }   // a person's check is shown with any method (user 2026-12-14)
  const m = cfgMethod(v, it.port);
  const extOnly = it.peers.length === 1 && it.peers[0] === "ext";
  if (m === "self") { return !!it.loop; }
  if (m === "ext") { return extOnly || (it.peers.includes("ext") && it.peers.includes("ref")); }
  return !extOnly;
}
// Same rule as ptitems.DefaultPeer (decision 112): an item that offers the
// reference board takes it while it is connected, else its other peer.
function cfgDefaultPeer(it) {
  const refOn = typeof connInfo === "object" && (connInfo.ref || {}).connected;
  if (it.peers.includes("ref") && !refOn) { return it.peers.find(p => p !== "ref") || it.peers[0]; }
  return it.peers[0];
}
// Aging items needing more than the harness start unticked; false in ports_off ticks them (agingOff in agetask.go).
const CFG_AGING_DEFAULT_OFF = ["rs485", "can", "eth", "knx", "usb"];
const cfgDefaultOff = (v, port) => v === "aging" && CFG_AGING_DEFAULT_OFF.includes(port);
function cfgPortOn(v, port) {
  const off = cfgOf(v).ports_off || {};
  return port in off ? !off[port] : !cfgDefaultOff(v, port);
}
const cfgDuration = v => cfgOf(v).duration || "once";
// A sub-test's time in seconds: "10m" / "30m", else whole hours (stageDurations in stagecfg.go).
const cfgSeconds = v => { const d = cfgDuration(v); return d === "once" ? 0 : /m$/.test(d) ? Number(d.slice(0, -1)) * 60 : Number(d) * 3600; };

// Applies one change to a copy, refuses it when the timed part would overrun
// the control port, else saves it; a refusal leaves the saved config as it was.
async function cfgChange(v, mutate) {
  const next = JSON.parse(JSON.stringify(cfgOf(v)));
  next.items = next.items || {};
  next.ports_off = next.ports_off || {};
  const note = mutate(next);
  // ⑤ runs ①'s items for its own duration (decision 203).
  const warn = cfgBandwidthWarning(v, next) || (v === "func" ? cfgBandwidthWarning("user", { ...next, duration: cfgDuration("user") }) : "");
  if (warn) { showMessage(warn.replace(/\n/g, " "), true); renderShell(); return; }
  const j = await api("/api/stagecfg", { stage: v, cfg: next });
  stageCfgs = j;
  showMessage(j.error || note || "", !!j.error);
  renderShell();
}

function cfgTick(v, it, on) {
  cfgChange(v, c => {
    (c.items[it.id] = c.items[it.id] || {}).on = on;
    if (!on || !it.exclusive) { return ""; }
    // One session cannot run in two modes at once (decision 102).
    const dropped = [];
    for (const o of itemsOf(v, it.port)) {
      if (excludes(v, o, it) && cfgOn(v, o)) {
        (c.items[o.id] = c.items[o.id] || {}).on = false;
        dropped.push(o.name);
      }
    }
    return dropped.length ? T("cfg.excl_dropped", { list: dropped.join(T("shell.list_sep")), item: it.name }) : "";
  });
}
const cfgSetPeer = (v, it, peer) => cfgChange(v, c => { (c.items[it.id] = c.items[it.id] || {}).peer = peer; });
// The harness takes the whole group; leaving it puts the group's other ports back on the reference board.
// The harness's other ends: picking it on one port ticks them (PORTTOOL-FLOW.md C.3.6 「测试方式」).
const CFG_HARNESS_END = { din: ["dout"], dout: ["din"], ain: ["aout"], aout: ["ain"], relay: ["din", "dout"] };
const cfgSetMethod = (v, port, m) => cfgChange(v, c => {
  const ms = c.methods = c.methods || {};
  for (const o of CFG_METHOD_PORTS) {
    if (o === port || cfgGroup(o) !== cfgGroup(port)) { continue; }
    if (m === "self") { ms[o] = "self"; } else if (ms[o] === "self") { ms[o] = "ref"; }
  }
  ms[port] = m;
  if (m === "self") { for (const o of CFG_HARNESS_END[port] || []) { delete c.ports_off[o]; } }
  return "";
});
const cfgSetDuration = (v, d) => cfgChange(v, c => { c.duration = d; });
const cfgSetPort = (v, port, on) => cfgChange(v, c => {
  if (on === !cfgDefaultOff(v, port)) { delete c.ports_off[port]; } else { c.ports_off[port] = !on; }
});
function cfgSetParam(v, it, k, val) {
  cfgChange(v, c => {
    const ic = c.items[it.id] = c.items[it.id] || {};
    ic.params = ic.params || {};
    if (val === "") { delete ic.params[k]; } else { ic.params[k] = val; }
  });
}

// One AI / AO channel's range, shared by the three configurations; the server
// drops that channel's test points so they follow the new range (decision 139).
async function cfgSetRange(ch, r) {
  const j = await api("/api/stagecfg", { ranges: { [ch]: r } });
  stageCfgs = j;
  // A red, unsaved point typed on the old range no longer applies either.
  const ids = catalog.items.filter(it => (it.port === "ain" || it.port === "aout") && it.channel > 0 && anaChannel(it) === ch).map(it => it.id);
  for (const v of CFG_VIEWS) { for (const id of ids) { delete memoDraft[v + "#pts|" + id]; } }
  showMessage(j.error || "", !!j.error);
  renderShell();
}

// AI / AO test points; empty = the defaults (C.3.2). Not a firmware parameter.
function cfgSetPoints(v, it, pts) {
  cfgChange(v, c => {
    const ic = c.items[it.id] = c.items[it.id] || {};
    if (pts.length) { ic.points = pts; } else { delete ic.points; }
  });
}

// One session frame, its pt.echo and the OK all share the 115200 control line;
// a full line blocks printf and every port's sample period drifts silently.
const LINE_BYTES_PER_SEC = 11520;   // 115200 8N1
const FRAME_BYTES = 90, ECHO_BYTES = 16, OK_BYTES = 20;

// With a duration the ticked sessions run together and must fit 80 % of the
// line (PORTTOOL-FLOW.md C.3.6 "带宽"); bandwidthOf is the bytes per second.
function bandwidthOf(period) {
  let bytes = 0;
  for (const [name, ms] of Object.entries(period)) {
    const p = (state.ports || []).find(x => x.name === name);
    if (!p || p.kind !== "session") { continue; }
    bytes += ((p.loop === "ctrl" || p.loop === "self") ? FRAME_BYTES + ECHO_BYTES + OK_BYTES : FRAME_BYTES) * 1000 / ms;
  }
  return bytes;
}

function cfgBandwidthWarning(v, c) {
  if ((c.duration || "once") === "once") { return ""; }
  const period = {};
  let line = LINE_BYTES_PER_SEC;   // RS232 at another rate slows the whole line (B.7)
  for (const it of catalog.items) {
    if (!it.stages.includes(v) || (c.ports_off || {})[it.port] || it.once) { continue; }
    const ic = (c.items || {})[it.id] || {};
    const on = ic.on !== undefined ? ic.on : cfgOn(v, it);
    if (!on || cfgEffPeer(v, it) === "human") { continue; }
    if (it.port === "rs232" && Number((ic.params || {}).baud) > 0) { line = Math.min(line, Number(ic.params.baud) / 10); }
    for (const tg of it.targets) {
      if (!tg.session) { continue; }
      const want = Number((ic.params || {}).period);
      const p = (state.ports || []).find(x => x.name === tg.session);
      const board = Number(p && p.values && p.values.period);
      const ms = want >= 50 ? want : board >= 50 ? board : 200;
      period[tg.session] = Math.min(period[tg.session] || Infinity, ms);
    }
  }
  const bytes = bandwidthOf(period);
  if (bytes <= line * 0.8) { return ""; }
  return T("ui.bandwidthWarning.1", { pct: Math.round(bytes * 100 / line), used: Math.round(bytes), line_bytes_per_sec: line });
}

// The editable parameters of an item on a configuration page; empty = the board's value.
// A Preact piece (decision 207): it draws its own lock and keeps what is typed; a bad
// typed value stays red in the cell and is not sent (memo.js, C.3.6 「填数超量程」).
function CfgParams({ v, it, locked }) {
  if (!(it.params || []).length) { return html`<div class="cfgparams"><div>${T("shell.item.noparams")}</div></div>`; }
  const p = (state.ports || []).find(x => x.name === it.port);
  const set = cfgItem(v, it.id).params || {};
  return html`<div class="cfgparams">${(it.params || []).map(k => {
    const blank = String(((libData.defaults || {})[it.id] || {})[k] ?? ((p && p.values) || {})[k] ?? "");
    const en = p && p.limits && p.limits[k] && p.limits[k].enum;
    let field;
    if (en && en.length) {
      const now = set[k] || "", notes = paramValueNotes(it.port, k);
      const opts = [["", T("param.default_opt", { v: blank })]].concat(en.map(x => [x, valueCN(x)]));
      if (now !== "" && !en.includes(String(now))) { opts.push([String(now), String(now)]); }
      field = html`<span><select data-cfgparam=${it.id + "|" + k} disabled=${locked} value=${String(now)} style=${selWidth(opts.map(o => o[1]))}
        onChange=${e => cfgSetParam(v, it, k, e.currentTarget.value.trim())}>${opts.map(([x, t]) => html`<option value=${x}>${t}</option>`)}</select>${notes.length ? Help(notes.join(" ")) : null}</span>`;
    } else {
      field = html`<${MemoInput} mkey=${"par|" + it.id + "|" + k} get=${() => set[k] || ""} set=${() => {}}
        onGood=${x => cfgSetParam(v, it, k, x)} data-cfgparam=${it.id + "|" + k} placeholder=${blank} disabled=${locked}
        style=${inWidth(blank)}/>`;
    }
    return html`<label>${paramLabel(it, k) + " "}${field}</label>`;
  })}</div>`;
}

// What the card says when the reference board is unused and this item needed it.
function CfgSubstNote({ v, it }) {
  const s = stageCfgs && stageCfgs.ref_unused && (stageCfgs.subst || {})[it.id];
  if (!s || cfgPeer(v, it) !== "ref") { return null; }
  return html`<div class="hint warn" data-subst=${it.id}>${T("cfg.subst", { note: s.note })}</div>`;
}

// The peer an item runs with in this configuration: with the reference board
// unused, what it is swapped for (decision 135).
function cfgEffPeer(v, it) {
  const p = cfgPeer(v, it);
  const s = p === "ref" && cfgRefUnused() && (stageCfgs.subst || {})[it.id];
  return s ? s.peer : p;
}

// What a person gives for an item with a person as the peer; "" when nothing.
function cfgHumanText(it, peer) {
  if (peer !== "human") { return ""; }
  if (it.live) { return ""; }
  return T(it.human === "number" ? "shell.item.human_number" : "shell.item.human_yesno");
}

// How the item runs in this sub-test; the same split as runConfig
// (stagecfg.go) and ptlib's timed part (PORTTOOL-FLOW.md C.3.6
// 「功能 / 老化 / 用户级有什么不同」).
function cfgRunText(v, it, peer) {
  const timed = cfgDuration(v) !== "once", d = durLabel(cfgDuration(v));
  // One way each with an outside instrument (decision 187, C.3.8).
  if (peer === "ext") {
    const judged = it.id === "din.expect" || it.id === "ain.expect";
    return timed ? T(judged ? "cfg.run.expect_timed" : "cfg.run.emit_timed", { d }) : T(judged ? "cfg.run.expect_once" : "cfg.run.emit_once");
  }
  if (it.id === "relay.cycle") { return timed ? T("cfg.run.relay_timed", { d }) : T("cfg.run.single"); }
  // The DO chain runs before the relays share it (decision 133, ptlib Engine.Run).
  if (it.id === "dout.load" && (peer === "ref" || peer === "self")) { return timed ? T("cfg.run.chain_first") : T("cfg.run.single"); }
  if (it.load && timed) { return T("cfg.run.load_timed", { d }); }
  if (!timed) { return T("cfg.run.single"); }
  if (it.once) { return T("cfg.run.once_first"); }
  if ((it.port === "ain" || it.port === "aout") && it.channel > 0) { return T("cfg.run.points_first"); }
  if (peer === "human") { return T("cfg.run.ask_first"); }
  return T("cfg.run.timed", { d });
}

// Same rule as personOnly in stagecfg.go: DO's drop and PWM, checked by a person.
const cfgPersonOnly = it => it.peers.length === 1 && it.peers[0] === "human";
// What the person does, for the red 「需要人工」 line (user 2026-12-14).
const CFG_PERSON_WHAT = { "dout.drop": "cfg.person_what.drop", "dout.square": "cfg.person_what.pwm" };
const cfgPersonWarn = (v, it) => cfgPersonOnly(it) && v !== "rd" && cfgOn(v, it);

// The warnings CfgItemNotes keeps in sight while the card's 说明 is closed (decision 195).
function cfgItemWarns(v, it) {
  const peer = cfgEffPeer(v, it);
  if (cfgPersonWarn(v, it)) { return true; }
  return !!(peer === "ref" && ((stageCfgs || {}).mismatch || {})[it.id]) || (cfgFixedRef(it) && peer === "human");
}

// The lines a configuration card adds below the item's settings: what a
// person gives, how it runs here, which sub-tests have it. xid: the card whose 说明 opens them.
function CfgItemNotes({ v, it, xid }) {
  const peer = cfgEffPeer(v, it), h = cfgHumanText(it, peer);
  const mm = peer === "ref" && ((stageCfgs || {}).mismatch || {})[it.id];   // decision 134
  const subs = TPL_SUBS.filter(s => s.k !== "safety" && it.stages.includes(s.k)).map(s => T(s.name));
  return [
    cfgPersonWarn(v, it) ? html`<div class="hint person" data-cfgperson=${it.id}>${T("cfg.person_warn", { what: T(CFG_PERSON_WHAT[it.id] || "cfg.person_what.drop") })}</div>` : null,
    mm ? html`<div class="hint warn" data-cfgmismatch=${it.id}>${mm}</div>` : null,
    cfgPersonOnly(it) ? null : cfgFixedRef(it) && peer === "human" ? html`<div class="hint warn" data-cfgnoauto=${it.id}>${T("cfg.no_auto")}</div>`
      : h ? html`<div class=${explCls(xid, "hint")} data-cfghuman=${it.id}>${h}</div>` : null,
    // Explanation, behind the card's 「说明」 (decision 195); the warnings above stay in sight.
    html`<h3 class=${explCls(xid, "")}>${T("cfg.run.head")}</h3>`,
    html`<div class=${explCls(xid, "")} data-cfgrun=${it.id}>${cfgRunText(v, it, peer)}</div>`,
    html`<div class=${explCls(xid, "hint")} data-cfgin=${it.id}>${T("cfg.run.in", { list: subs.join(T("shell.list_sep")) })}</div>`,
  ];
}

// One item's description, criteria and notes for the AI / AO / DI / DO and
// relay cards of a configuration (cfgcard.js, relay.js). keep: the box and its name stay in sight (the relay card).
function CfgItemInfo({ v, it, xid, keep }) {
  const ib = ITEM_BODIES[it.id], peer = cfgEffPeer(v, it), x = cls => explCls(xid, cls);
  let crit;
  if (peer === "ext") { crit = T({ "din.expect": "cfg.crit.din_expect", "ain.expect": "cfg.crit.ain_expect" }[it.id] || "cfg.crit.emit"); }
  else if (it.id === "relay.cycle") { crit = T(peer === "self" ? "cfg.crit.relay_loop" : "cfg.crit.relay"); }
  else if (it.id === "dout.load" && peer === "ref") { crit = T("cfg.crit.dout_chain"); }
  else if (it.id === "dout.load" && peer === "self") { crit = T("cfg.crit.dout_loop"); }
  else if (ib) { crit = ib.crit(it, v); }
  // Only a warning keeps the box (and its item name) in sight while closed (decision 195).
  return html`<div class=${keep || cfgItemWarns(v, it) ? "cfginfo" : x("cfginfo")} data-cfginfo=${it.id}>
    <b>${it.name}</b>
    <div class=${x("")}><${GoalHow} goal=${it.goal} how=${it.how}/></div>
    <${CfgItemNotes} v=${v} it=${it} xid=${xid}/>
    <h3 class=${x("")}>${T("full.crit")}</h3>
    ${crit !== undefined ? html`<div class=${x("hint")}>${crit}</div>` : html`<${LibCritTable} it=${it} plain=${true} peer=${peer} cls=${x("")}/>`}
  </div>`;
}
