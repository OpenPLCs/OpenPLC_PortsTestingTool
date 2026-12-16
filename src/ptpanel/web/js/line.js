"use strict";

// The fixture line's big screen, as on the agreed demo page (decision 190,
// PORTTOOL-FLOW.md C.3.10): stations' wiring on the left, one tile per
// station, the oven and the records on the right, a board page per station
// and the template window. Every word comes from strings.json.

const NUMS = "①②③④⑤";
const STEP_KEY = { 1: "line.step.1", 2: "line.step.2", 3: "line.step.3", 4: "line.step.4", 5: "line.step.5" };
const STATE_KEY = { empty: "line.st.empty", needflash: "line.st.needflash", flashing: "line.st.flashing", wire: "line.st.wire", ready: "line.st.ready",
  run: "line.st.run", fail: "line.st.fail", blocked: "line.st.blocked", done: "line.st.done_long", agego: "line.st.agego",
  short: "line.st.short", back: "line.st.back", cancel: "line.st.cancel" };
const STATE_CLS = { needflash: "wait", flashing: "run", wire: "wait", ready: "wait", run: "run", fail: "fail", blocked: "wait", done: "done",
  agego: "wait", short: "wait", back: "run", cancel: "fail" };
// Steps a person acts in: ② (unplug, carry to the oven) and the wiring.
const MANUAL = { 2: true };
// Preparation states: flashing and wiring, Start included (decision 193).
const PREP = ["needflash", "flashing", "wire", "ready"];
// States with a board the tile can start over from (decision 193).
const HAS_BOARD = s => !["empty", "needflash", "flashing"].includes(s);
const STEP_OF_ID = { functional: 1, aging: 2, aging_check: 3, safety: 4, user: 5 };

let tiles = [], now = Date.now();
let hist = { oven: [], subs: [] }, histNow = Date.now();
let tpls = { list: [], using: {} };
let stations = {};           // n -> /api/stations row
let conns = {};              // n -> { conn, state, ports } of the station's panel
let view = { page: "wall", n: 0 }, boardTab = -1, boardFor = 0;
const shippedUIDs = new Set();

function fmt(ms) {
  const s = Math.max(0, Math.floor(ms / 1000)), h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60;
  const p = n => String(n).padStart(2, "0");
  return h ? h + ":" + p(m) + ":" + p(s % 60) : p(m) + ":" + p(s % 60);
}
const since = t => (t && !t.startsWith("0001") ? now - Date.parse(t) : 0);
function tplName(r) { return !r || !r.name ? T("line.tpl.none") : r.name === "default" ? T("line.tpl.default") : r.name; }

function act(n, a) { return api("/api/line/act", { n, act: a }).then(refresh); }

/* ---------------- top bar ---------------- */

function topChips() {
  typeChip("line");                                   // gear.js
  const pc = $("#tplchip");
  pvRender([html`<span class="lab">${T("line.chip.tpl")}</span>`, html`<b>${tplName(tpls.using) + (tpls.using.ver ? " v" + tpls.using.ver : "")}</b>`,
    html`<span class="lab">▾</span>`], pc);
  pc.onclick = openTemplates;
  pvRender(T("line.subto"), $("#subto"));
}

/* ---------------- left: every station's wiring ---------------- */

// The rows of one station's wiring (gear.js) from what the big screen keeps.
function stationRows(n) {
  const c = conns[n] || {};
  return gearRows({ conn: c.conn, state: c.state, ports: c.ports, rec: stations[n], tile: tiles.find(t => t.n === n) });
}
function Side() {
  return [html`<h3>${T("line.side.wiring")}${Help(T("line.side.wiring_hint"))}</h3>`,
    tiles.map(t => html`<div class="sblk" key=${t.n} onClick=${() => gearModal(t.n, refreshSlow)}>
      <div class="st-hd"><span>${T("line.station", { n: t.n })}</span><span class="mono">${tail8(t.uid)}</span><span class="sp"></span></div>
      ${t.state === "empty" ? html`<div class="hint">${T("line.side.empty")}</div>` : stationRows(t.n).filter(r => !r.reserved).map(r => html`<div class="srow" title=${r.val}>
        <span class=${"dot" + (r.on ? " on" : "")}></span><span>${T(r.name)}</span><span class="d">${r.on ? r.val : T("line.gear.unseen")}</span></div>`)}
    </div>`)];
}

/* ---------------- middle: the wall ---------------- */

function stepTitle(t) {
  if (t.state === "done") { return T("line.st.done"); }
  if (t.state === "needflash" || t.state === "flashing") { return T("line.prep.flash"); }
  if (t.state === "wire" || t.state === "ready") { return T("line.prep.wire"); }
  return t.step ? T(STEP_KEY[t.step]) : "";
}
// startOver asks, then sends the board back to "wired, press Start" (decision 193).
function startOver(n) { if (confirm(T("line.confirm.restart", { n }))) { act(n, "restart"); } }
function tileMenu(btn, t) {
  const items = [];
  if (t.state !== "empty" && t.state !== "done") { items.push([t.paused ? T("line.btn.resume") : T("line.btn.pause"), () => act(t.n, t.paused ? "resume" : "pause")]); }
  if (HAS_BOARD(t.state)) { items.push([T("line.btn.restart"), () => startOver(t.n)]); }
  if (t.state !== "empty") { items.push([T("line.btn.remove_board"), () => { if (confirm(T("line.confirm.remove_board", { n: t.n }))) { act(t.n, "remove"); } }]); }
  items.push([T("line.btn.settings"), () => gearModal(t.n, refreshSlow)]);
  if (t.state === "empty" && t.n !== 1) { items.push([T("line.btn.delete"), () => removeStation(t.n)]); }
  popMenu(btn, items);
}
const MenuBtn = ({ t }) => html`<button class="tmenu" title=${T("line.btn.menu_tip")}
  onClick=${e => { e.stopPropagation(); tileMenu(e.currentTarget, t); }}>⋯</button>`;
async function removeStation(n) {
  const r = await api("/api/stations/remove", { n });
  if (r.error) { alert(r.error); }
  refresh();
}
function stopClick(f) { return e => { e.stopPropagation(); f(); }; }
function Chain({ t }) {
  const prepDone = !PREP.includes(t.state);
  return html`<div class="chain"><span class=${prepDone ? "ok" : "man"}>${T("line.prep")}</span>${[1, 2, 3, 4, 5].map(i => {
    const r = (t.results || {})[i], passed = (t.passed || {})[i];
    const cur = t.step === i && !["done", "empty"].includes(t.state);
    return html`<span class=${passed ? "ok" : r && r !== "PASS" ? "bad" : cur ? (MANUAL[i] || t.state === "agego" ? "man" : "cur") : ""}
      title=${T(STEP_KEY[i])}>${NUMS[i - 1]}</span>`;
  })}</div>`;
}
// curText is the running item, "port|item", in words.
function curText(c) {
  const [port, item] = c.split("|");
  return portName(port) + " " + itemName(item);
}
function Tile({ t }) {
  if (t.state === "empty") {
    return html`<div class="tile empty">
      <div class="th" style="align-self:stretch"><span class="sp"></span><${MenuBtn} t=${t}/></div>
      <div>${T("line.tile.empty", { n: t.n })}</div>
      ${t.why ? html`<div class="why">${t.why}</div>` : null}
    </div>`;
  }
  const cls = t.paused ? "paused" : STATE_CLS[t.state] || "wait";
  const warn = t.fw === "blank" || t.fw === "unknown" || !t.fw || (t.want && t.fw !== t.want);
  const est = t.est_ms ? T("line.time_est", { e: fmt(t.est_ms) }) : "";
  const btn = (key, args, f, dis) => html`<button class="act" disabled=${dis} onClick=${stopClick(f)}>${T(key, args)}</button>`;
  const acts = [];
  if (t.state === "needflash") {
    acts.push(btn(boardNewer(t) ? "line.btn.replace" : t.fw && t.fw !== "blank" && t.fw !== "unknown" ? "line.btn.upgrade" : "line.btn.flash", { v: t.want }, () => act(t.n, "flash"), !t.want));
  }
  if (t.state === "ready") { acts.push(btn("line.btn.start", null, () => act(t.n, "start"))); }
  if (t.state === "fail" || t.state === "blocked") {
    acts.push(btn("line.btn.continue", null, () => act(t.n, "continue")), btn("line.btn.restart", null, () => startOver(t.n)));
  }
  if (t.state === "short") {
    acts.push(btn("line.btn.keepaging", null, () => act(t.n, "keepaging")), btn("line.btn.reage", null, () => act(t.n, "reage")),
      btn("line.btn.cancelage", null, () => { if (confirm(T("line.confirm.cancelage"))) { act(t.n, "cancelage"); } }));
  }
  return html`<div class=${"tile " + cls} onClick=${() => go("board", t.n)}>
    <div class="th"><b>${T("line.station", { n: t.n })}</b><span class="uid">${tail8(t.uid) || T("line.uid_unknown")}</span>
      <span class=${"uid" + (warn ? " warn" : "")}>${fwText(t)}</span><span class="sp"></span>
      <span class=${"led" + (t.led ? " on" : "")} title=${T("line.led_tip")}></span><${MenuBtn} t=${t}/></div>
    <div class="stepname">${stepTitle(t)}</div>
    <div class=${"st " + cls}>${t.paused ? T("line.st.paused") : (t.why_short || T(STATE_KEY[t.state]))}${
      !t.paused && t.why_short && t.why ? html`<${Qmark} tip=${t.why}/>` : null}</div>
    ${!t.why_short && t.why ? html`<div class="why">${t.why}</div>` : null}
    ${t.missing && t.missing.length ? html`<div class="miss">${T("line.missing", { list: t.missing.join(", ").toUpperCase() })}</div>` : null}
    ${t.state === "run" && !t.paused && t.total ? html`<div class="time">${T("line.items", { k: Math.min(t.total, t.done + 1), n: t.total })
      + (t.cur ? T("line.items_cur", { cur: curText(t.cur) }) : "")}</div>` : null}
    <div class="time">${T("line.time", { a: fmt(since(t.step_at)) + est, b: fmt(since(t.since)) })}</div>
    ${(t.state === "run" || t.state === "flashing") && t.est_ms ? html`<div class="bar"><i style=${"width:" + Math.min(100, 100 * since(t.step_at) / t.est_ms) + "%"}></i></div>` : null}
    ${t.ask ? html`<${TileAsk} n=${t.n} q=${t.ask}/>` : null}
    ${acts.length ? html`<div class="acts">${acts}</div>` : null}
    <${Chain} t=${t}/>
  </div>`;
}
// The question the running step waits on (DO drop, PWM: user 2026-12-14),
// answered here; the same reply as the R&D page's (ask.go).
function TileAsk({ n, q }) {
  const send = r => api("/api/line/ask", Object.assign({ n, id: q.id }, r)).then(j => { if (j && j.error) { alert(j.error); } refresh(); });
  let typed = "";
  const row = q.kind === "yes_no"
    ? [html`<button class="primary" onClick=${() => send({ yes: true })}>${T("lib.ask.yes")}</button>`,
      html`<button onClick=${() => send({ yes: false })}>${T("lib.ask.no")}</button>`]
    : q.kind === "number"
      ? [html`<input class="mono" inputmode="decimal" onInput=${e => { typed = e.currentTarget.value; }}
          onKeyDown=${e => { if (e.key === "Enter") { send({ value: typed }); } }}/>${q.unit ? " " + q.unit : ""}`,
        html`<button class="primary" onClick=${() => send({ value: typed })}>${T("lib.ask.ok")}</button>`]
      : [];
  return html`<div class="tileask" onClick=${e => e.stopPropagation()}>
    <div class="askhead">${T("line.ask.head")}</div>
    <div>${q.text}</div>
    ${q.hint ? html`<div class="hint">${q.hint}</div>` : null}
    <div class="acts">${row}</div>
  </div>`;
}
function Wall() {
  const del = e => {
    const free = tiles.filter(t => t.state === "empty" && t.n !== 1);
    if (!free.length) { alert(T("line.del_none")); return; }
    popMenu(e.currentTarget, free.map(t => [T("line.del_one", { n: t.n }), () => removeStation(t.n)]));
  };
  return [html`<h2>${T("line.wall.title")}${Help(T("line.wall.hint"))}</h2>`,
    html`<div class="row" style="margin:8px 0"><span class="kv">${T("line.shipped", { n: shippedUIDs.size })}</span></div>`,
    html`<div class="wallgrid">
      <div><div class="grid">${tiles.map(t => html`<${Tile} key=${t.n} t=${t}/>`)}</div>
        <div class="wallend"><button onClick=${() => api("/api/stations/add", {}).then(refresh)}>${T("line.add")}</button><button onClick=${del}>${T("line.del")}</button></div></div>
      <${SideCards}/>
    </div>`];
}

/* ---------------- right: oven and records ---------------- */

const Pill = ({ o }) => html`<span class=${"pill " + (o === "PASS" ? "ok" : "bad")}>${o === "PASS" ? T("line.res.pass") : T("line.res.fail")}</span>`;
function stepName(id) { return STEP_OF_ID[id] ? T(STEP_KEY[STEP_OF_ID[id]]) : id; }
const hms = d => [d.getHours(), d.getMinutes(), d.getSeconds()].map(v => String(v).padStart(2, "0")).join(":");
function SideCards() {
  return html`<div>
    <div class="card"><b>${T("line.side.oven")}</b>${Help(T("line.side.oven_hint"))}
      ${hist.oven.length ? hist.oven.map(o => html`<div class="th"><span class="mono">${tail8(o.uid)}</span><span class="time">${T("line.side.oven_away", { t: fmt(histNow - Date.parse(o.since)) })}</span></div>`)
        : html`<div class="sub emptynote">—${Help(T("line.side.oven_none"))}</div>`}
    </div>
    <div class="card" style="margin-top:12px"><b>${T("line.side.subs")}</b>
      ${!hist.subs.length ? html`<div class="sub emptynote">—${Help(T("line.side.subs_none"))}</div>` : html`<div class="sub"><table><tbody>
        <tr>${["line.col.time", "line.col.station", "line.col.board", "line.col.step", "line.detail.outcome"].map(k => html`<th>${T(k)}</th>`)}</tr>
        ${hist.subs.map(x => html`<tr style="cursor:pointer" onClick=${() => showRecord(x.uid, x.file)}>
          <td class="mono">${hms(new Date(x.at))}</td><td>${x.station ? String(x.station) : "—"}</td><td class="mono">${tail8(x.uid)}</td>
          <td>${stepName(x.step)}</td><td><${Pill} o=${x.outcome}/></td></tr>`)}
      </tbody></table></div>`}
    </div>
  </div>`;
}
// A step's reason. A ticked item that could not run (Go's NotRunHint,
// ptpanel/notrun.go) is said in words, in red, with what to do (user 2026-12-14).
const NOT_RUN = /^([a-z0-9_.]+)(?: [a-z_]+=\S+)?: ([a-z_]+): untick it and run again$/;
function StepReason(r) {
  const m = NOT_RUN.exec(r);
  if (!m) { return html`<div class="hint">${T("line.detail.reason", { r })}</div>`; }
  const rk = "lib.reason." + m[2];
  const why = STRINGS[rk] ? T(rk, { why: "" }) : m[2];
  return html`<div class="hint notrun">${T("line.reason.not_run", { item: itemName(m[1]), why })}</div>`;
}
async function showRecord(uid, file) {
  const j = await api("/api/line/record?uid=" + encodeURIComponent(uid) + "&file=" + encodeURIComponent(file));
  const rec = j.record || {};
  modal([html`<div class="mhd"><h2>${tail8(uid) + " · " + stepName((rec.steps || [{}])[0].id)}</h2><button class="x" onClick=${closeModal}>✕</button></div>`,
    (rec.steps || []).map(st => [st.reason ? StepReason(st.reason) : null,
      (st.items || []).length ? html`<${ItemTable} rows=${st.items}/>` : null])]);
}

/* ---------------- one board ---------------- */

const PILL = { PASS: ["line.res.pass", "ok"], RUN: ["line.res.run", "run"], SKIPPED: ["line.res.skip", "off"], "": ["line.res.wait", "off"] };
function ResPill({ o }) {
  const [k, c] = PILL[o] || ["line.res.fail", "bad"];
  return html`<span class=${"pill " + c}>${T(k)}</span>`;
}
function itemName(id) {
  const k = "lib.item." + id + ".name";
  return STRINGS[k] ? T(k) : id || "—";
}
function portName(p) { return PORT_NAME[p] || (p || "").toUpperCase(); }
function paramsText(port, ps) {
  return Object.entries(ps || {}).map(([k, v]) => paramCN(k) + " " + valueCN(v)).join(T("shell.list_sep")) || "—";
}
function readingText(r) {
  const out = [];
  for (const c of (r.checks || []).slice().sort((a, b) => (a.pass ? 1 : 0) - (b.pass ? 1 : 0)).slice(0, 3)) {
    out.push(checkField(r.port, c.check || {}) + " " + (c.missing ? T("ui.failCN.3") : checkGot(c.check, c.got)));
  }
  if (!out.length && r.value) { out.push(r.value); }
  if (!out.length && r.values) { for (const [k, v] of r.values.slice(0, 3)) { out.push(fieldLabel(r.port, k) + " " + fieldValue(k, v)); } }
  return out.join(T("shell.list_sep")) || "—";
}
// itemTable lists a step's numbered items: port, item, parameters, criterion, reading, result.
function ItemTable({ rows }) {
  return html`<table><tbody>
    <tr>${["line.col.port", "line.col.item", "line.col.params", "line.col.crit", "line.col.reading", "line.detail.outcome"].map(k => html`<th>${T(k)}</th>`)}</tr>
    ${rows.map(r => {
      const o = r.outcome || r.state || "";
      const crit = (r.checks || []).map(c => checkCN(r.port, c.check || {})).join(T("shell.list_sep")) || "—";
      return html`<tr class=${o === "RUN" ? "cur" : o && o !== "PASS" && o !== "SKIPPED" ? "bad" : ""}>
        <td>${portName(r.port) + (r.ch || r.channel ? " " + (r.ch || r.channel) : "")}</td><td>${itemName(r.item)}</td>
        <td>${paramsText(r.port, r.params)}</td><td>${crit}</td><td class="mono">${readingText(r)}</td><td><${ResPill} o=${o}/></td></tr>`;
    })}
  </tbody></table>`;
}

const TABS = ["line.tab.flash", "line.tab.wire", "line.step.1", "line.step.2", "line.step.3", "line.step.4", "line.step.5", "line.tab.ship"];
// tabOf is the tab a tile is on: 0 flash, 1 wiring, 2..6 steps ①..⑤, 7 shipping sheet.
function tabOf(t) {
  if (t.state === "done") { return 7; }
  if (t.state === "needflash" || t.state === "flashing") { return 0; }
  if (t.state === "wire" || t.state === "ready") { return 1; }
  return t.step ? t.step + 1 : 0;
}
function tabMark(t, i) {
  if (i === 0) { return ["needflash", "flashing"].includes(t.state) ? "cur" : "ok"; }
  if (i === 1) { return t.state === "wire" || t.state === "ready" ? "cur" : ["needflash", "flashing"].includes(t.state) ? "" : "ok"; }
  if (i === 7) { return t.state === "done" ? "ok" : ""; }
  const s = i - 1, r = (t.results || {})[s];
  if ((t.passed || {})[s]) { return "ok"; }
  if (r && r !== "PASS") { return "bad"; }
  return t.step === s ? "cur" : "";
}
let boardFull = null, boardRec = {};
async function loadBoard(t) {
  boardFull = await api("/st/" + t.n + "/api/full");
  for (const [i, f] of Object.entries(t.records || {})) {
    if (!boardRec[i + f] && t.uid) {
      const j = await api("/api/line/record?uid=" + encodeURIComponent(t.uid) + "&file=" + encodeURIComponent(f));
      boardRec[i + f] = j.record || {};
    }
  }
}
function StatusLine({ t, i }) {
  const m = tabMark(t, i);
  const waiting = ["needflash", "wire", "ready", "agego", "short", "blocked"].includes(t.state);
  const [k, c] = m === "ok" ? ["line.bst.ok", "ok"] : m === "bad" ? ["line.bst.bad", "bad"] : m === "cur" ? (waiting ? ["line.bst.wait", "blue"] : ["line.bst.run", "run"]) : ["line.bst.later", "off"];
  return html`<div class="row"><span class=${"pill " + c}>${T(k)}</span>
    ${m === "cur" ? html`<span class="time">${T("line.bst.took", { t: fmt(since(t.step_at)) })}</span>` : null}
    ${m === "bad" && t.why ? html`<span class="why">${t.why}</span>` : null}</div>`;
}
const STEP_NOTES = ["line.note.flash", "line.note.wire", "line.note.1", "line.note.2", "line.note.3", "line.note.4", "line.note.5"];
function StepPage({ t, i }) {
  const s = i - 1, out = [html`<h3>${T(TABS[i])}</h3>`, html`<${StatusLine} t=${t} i=${i}/>`, html`<div class="note">${T(STEP_NOTES[i])}</div>`];
  if (i === 1) { return out.concat(html`<${ConnRows} n=${t.n}/>`); }
  if (i === 3) {
    const o = hist.oven.find(x => x.uid === t.uid);
    out.push(html`<div class="big">${t.state === "agego" ? T("line.age.big_go") : o ? T("line.age.big_away", { t: fmt(histNow - Date.parse(o.since)) }) : (t.passed || {})[2] ? T("line.age.big_back") : T("line.bst.later")}</div>`,
      html`<h3>${T("line.age.leds_title")}${Help(T("line.age.leds"))}</h3>`);
  }
  if (i < 2) { return out; }
  const run = boardFull && boardFull.run;
  if (t.step === s && t.state === "run" && run && run.steps) { return out.concat(html`<${ItemTable} rows=${run.steps}/>`); }
  const f = (t.records || {})[s], rec = f && boardRec[s + f];
  if (rec) {
    for (const st of rec.steps || []) {
      if (st.reason) { out.push(StepReason(st.reason)); }
      if ((st.items || []).length) { out.push(html`<${ItemTable} rows=${st.items}/>`); }
    }
  } else if (i !== 3) { out.push(html`<div class="sub emptynote">—${Help(T("line.detail.none"))}</div>`); }
  return out;
}
function ShipSheet({ t }) {
  return [html`<h3>${T("line.tab.ship")}</h3>`,
    t.state !== "done" ? html`<div class="warnbox">${T("line.ship.not_yet", { at: stepTitle(t) })}</div>` : html`<div class="big">${T("line.detail.ship_ok")}</div>`,
    html`<table><tbody>
      <tr><th>${T("line.col.step")}</th><th>${T("line.detail.outcome")}</th><th>${T("line.col.record")}</th></tr>
      ${[1, 2, 3, 4, 5].map(s => {
        const r = (t.results || {})[s], ok = (t.passed || {})[s];
        return html`<tr><td>${T(STEP_KEY[s])}</td><td><span class=${"pill " + (ok ? "ok" : r ? "bad" : "off")}>${T(ok ? "line.res.pass" : r ? "line.res.fail" : "line.res.notyet")}</span></td>
          <td class="mono">${(t.records || {})[s] || ""}</td></tr>`;
      })}
    </tbody></table>`,
    html`<div class="hint">${T("line.ship.foot", { uid: t.uid || "—", tpl: tplName(t.tpl) + " v" + (t.tpl || {}).ver, n: t.n })}</div>`];
}
// The station's wiring as rows, for the board page's wiring tab.
function ConnRows({ n }) {
  const rows = stationRows(n).filter(r => !r.reserved);
  return html`<div class="conn">${rows.map((r, i) => [i && rows[i - 1].blk === r.blk ? null : html`<div class="blkhd">${T(r.blk)}</div>`,
    html`<div class="crow"><span class=${"dot" + (r.on ? " on" : "")}></span><span class="nm">${T(r.name)}</span>
      <span class="mono">${r.on ? r.val : T("line.gear.unseen")}</span></div>`])}</div>`;
}
function logLines(run) {
  return ((run || {}).log || []).map(l => {
    const at = new Date(l.at);
    const ts = [at.getHours(), at.getMinutes(), at.getSeconds()].map(v => String(v).padStart(2, "0")).join(":");
    return ts + "  " + (l.msg ? (typeof l.msg === "string" ? l.msg : "") : l.text || "");
  }).join("\n");
}
// The run's log, kept scrolled to its end.
function BoardLog({ text }) {
  const ref = useRef(null);
  useLayoutEffect(() => { ref.current.scrollTop = ref.current.scrollHeight; });
  return html`<div class="log" ref=${ref}>${text}</div>`;
}
function Board({ n }) {
  const t = tiles.find(x => x.n === n);
  if (!t || t.state === "empty") { return [html`<div class="warnbox">${T("line.board.empty")}</div>`, html`<button onClick=${() => go("wall")}>${T("line.board.back")}</button>`]; }
  if (boardFor !== n) { boardFor = n; boardTab = tabOf(t); }
  const s = boardTab - 1, f = (t.records || {})[s];
  const remove = () => { if (confirm(T("line.confirm.remove_board", { n }))) { act(n, "remove"); go("wall"); } };
  return [
    html`<div class="row">
      <button onClick=${() => go("wall")}>${T("line.board.back")}</button>
      <h2>${T("line.board.title", { n, uid: t.uid || T("line.uid_unknown") })}</h2><span class="kv">${fwText(t)}</span>${Help(knxTxHint(t.knx_tx))}<span class="sp"></span>
      <span class="kv">${T("line.board.tpl", { tpl: tplName(t.tpl), v: (t.tpl || {}).ver || "" })}</span>
      <span class=${"led" + (t.led ? " on" : "")} title=${T("line.led_tip")}></span>
      ${t.state !== "done" ? html`<button class=${t.paused ? "primary" : undefined} onClick=${() => act(n, t.paused ? "resume" : "pause")}>${T(t.paused ? "line.btn.resume" : "line.btn.pause")}</button>` : null}
      <button class="stop" onClick=${remove}>${T("line.btn.remove_board")}</button>
    </div>`,
    t.paused ? html`<div class="warnbox">${T("line.board.paused", { at: stepTitle(t) })}</div>` : null,
    html`<div class="tabs">${TABS.map((k, i) => {
      const m = tabMark(t, i);
      return html`<button class=${(boardTab === i ? "on " : "") + (m === "ok" ? "ok" : m === "bad" ? "bad" : "")}
        onClick=${() => { boardTab = i; route(); }}>${T(k) + (m === "ok" ? " ✓" : m === "bad" ? " ✗" : m === "cur" ? " …" : "")}</button>`;
    })}</div>`,
    html`<div class="bcols">
      <div>${boardTab === 7 ? html`<${ShipSheet} t=${t}/>` : html`<${StepPage} t=${t} i=${boardTab}/>`}</div>
      <div><b>${T("line.board.log")}</b><${BoardLog} text=${logLines(boardFull && boardFull.run) || T("line.board.log_none")}/>
        ${boardTab >= 2 && boardTab <= 6 && f ? [html`<b>${T("line.board.form")}</b>`, html`<div class="form">${JSON.stringify(boardRec[s + f] || {}, null, 1)}</div>`] : null}</div>
    </div>`,
  ];
}

/* ---------------- templates ---------------- */

let tplEdit = "";
async function openTemplates() {
  tpls = await api("/api/templates");
  tplEdit = tplEdit || (tpls.using || {}).id || ((tpls.list || [])[0] || {}).id;
  await api("/api/templates", { act: "edit", id: tplEdit });
  renderTemplates();
}
// The name being typed in the template window; a redraw of the window starts from the saved one.
let tplTyped = null, tplLoads = 0;
const tplNameOut = () => { const v = tplTyped !== null ? tplTyped : tplName((tpls.list || []).find(r => r.id === tplEdit) || {}); return v === T("line.tpl.default") ? "default" : v; };
function renderTemplates() {
  tplTyped = null; tplLoads++;   // the embedded page is loaded again: it edits the template picked now
  modal(html`<${TplWindow} loads=${tplLoads}/>`);
}
function TplWindow({ loads }) {
  const cur = (tpls.list || []).find(r => r.id === tplEdit) || {};
  const save = () => api("/api/templates", { act: "save", id: tplEdit, name: tplNameOut() });
  const pickTpl = async r => { tplEdit = r.id; await api("/api/templates", { act: "edit", id: r.id }); renderTemplates(); };
  const newTpl = async () => {
    const j = await api("/api/templates", { act: "new", name: T("line.tpl.new_name", { n: (tpls.list || []).length + 1 }) });
    if (j.error) { alert(j.error); return; }
    tpls = j; tplEdit = j.id; renderTemplates();
  };
  const saveNow = async () => { const j = await save(); if (j.error) { alert(j.error); } tpls = j.list ? j : tpls; renderTemplates(); };
  const useNow = async () => {
    const j = await save();
    if (j.error) { alert(j.error); return; }
    const u = await api("/api/templates", { act: "use", id: tplEdit });
    tpls = u.list ? u : tpls; closeModal(); refresh();
  };
  // Export / import (decision 194): one file with the version, the criteria plan and the AI / AO ranges.
  const exportNow = async () => {
    const j = await save();
    if (j.error) { alert(j.error); return; }
    tpls = j.list ? j : tpls;
    const r = await fetch("/api/templates/export?id=" + encodeURIComponent(tplEdit));
    if (!r.ok) { alert(localize(await r.json()).error); renderTemplates(); return; }
    const c = (tpls.list || []).find(x => x.id === tplEdit) || {};
    const a = document.createElement("a"); a.href = URL.createObjectURL(await r.blob());
    a.download = "porttool-template-" + tplName(c) + "-v" + c.ver + ".json";
    document.body.appendChild(a); a.click(); a.remove();
    renderTemplates();
  };
  const importNow = () => {
    const pick = document.createElement("input"); pick.type = "file"; pick.accept = ".json,application/json";
    pick.onchange = async () => {
      const file = pick.files[0];
      if (!file || !confirm(T("line.tpl.import_confirm"))) { return; }
      const j = await api("/api/templates/import", { data: await file.text(), suffix: T("line.tpl.import_suffix"), default_name: T("line.tpl.default") });
      if (j.list) { tpls = j; }
      if (j.error) { alert(j.error); renderTemplates(); return; }
      tplEdit = j.id;
      alert((j.done || []).join(String.fromCharCode(10)));
      renderTemplates();
    };
    pick.click();
  };
  return [
    // The template's name and its buttons sit in the title row (decision 231).
    html`<div class="row tplhead"><h2>${T("line.tpl.title")}${Help(T("line.tpl.hint"))}</h2>
      <b>${T("line.tpl.name")}</b>
      <input data-tplname="" style="width:220px" value=${tplTyped !== null ? tplTyped : tplName(cur)} onInput=${e => { tplTyped = e.currentTarget.value; }}/>
      <span class="hint">${"v" + (cur.ver || "")}</span><span class="sp"></span>
      <button onClick=${exportNow}>${T("line.tpl.export")}</button><button onClick=${importNow}>${T("line.tpl.import")}</button>
      <button onClick=${saveNow}>${T("line.tpl.save")}</button><button class="primary" data-tpluse="" onClick=${useNow}>${T("line.tpl.use")}</button>
      <button onClick=${() => { closeModal(); refresh(); }}>${T("line.detail.close")}</button></div>`,
    html`<div class="tplwrap">
      <div class="tpllist">${(tpls.list || []).map(r => html`<div class=${r.id === tplEdit ? "on" : ""} onClick=${() => pickTpl(r)}>
          <span>${tplName(r)}</span><small>${"v" + r.ver + ((tpls.using || {}).id === r.id ? T("line.tpl.using") : "")}</small></div>`)}
        <div class="new" onClick=${newTpl}>${T("line.tpl.new")}</div></div>
      <div>
        <iframe class="tplframe" key=${loads} src="/st/1/?embed=template"></iframe>
      </div>
    </div>`,
  ];
}

/* ---------------- data and routing ---------------- */

function go(page, n) { view = { page, n: n || 0 }; boardFor = 0; boardRec = {}; route(); if (page === "board") { refreshBoard(); } }
function route() {
  topChips();
  pvRender(html`<${Side}/>`, $("#lnside"));
  pvRender(view.page === "board" ? html`<${Board} n=${view.n}/>` : html`<${Wall}/>`, $("#lnpage"));
}
async function refreshStations() {
  const j = await api("/api/stations");
  stations = {};
  for (const s of j.stations || []) { stations[s.n] = s; }
}
async function refreshConn(n) {
  const [conn, st, ports] = await Promise.all([api("/st/" + n + "/api/conn"), api("/st/" + n + "/api/state"), api("/st/" + n + "/api/ports")]);
  conns[n] = { conn, state: st, ports: ports.ports || [] };
}
async function refresh() {
  const j = await api("/api/line");
  if (!j.tiles) { return; }
  tiles = j.tiles; now = Date.parse(j.now) || Date.now();
  for (const t of tiles) { if (t.state === "done" && t.uid) { shippedUIDs.add(t.uid); } }
  if (!$("#lnmodal").classList.contains("open")) { route(); }
}
async function refreshSlow() {
  const [h, tp] = await Promise.all([api("/api/line/history"), api("/api/templates")]);
  if (h.oven) { hist = h; histNow = Date.parse(h.now) || Date.now(); }
  if (tp.list) { tpls = tp; }
  await refreshStations();
  await Promise.all(tiles.map(t => refreshConn(t.n)));
}
async function refreshBoard() {
  const t = tiles.find(x => x.n === view.n);
  if (view.page === "board" && t) { await loadBoard(t); if (!$("#lnmodal").classList.contains("open")) { route(); } }
}

// Drag the left column's edge; the width is kept in the page memo (decision 190).
function leftGrip() {
  const g = $("#lngrip");
  g.title = T("html.leftgrip");
  g.onpointerdown = e => {
    e.preventDefault(); g.setPointerCapture(e.pointerId); g.classList.add("drag");
    g.onpointermove = m => { document.documentElement.style.setProperty("--leftw", Math.max(200, Math.min(640, m.clientX)) + "px"); };
    g.onpointerup = async () => {
      g.onpointermove = null; g.classList.remove("drag");
      const w = parseInt(getComputedStyle(document.documentElement).getPropertyValue("--leftw"), 10);
      const ui = Object.assign({}, ((await api("/api/memo")) || {}).ui || {}, { leftw: String(w) });
      api("/api/memo", { section: "ui", cells: ui });
    };
  };
}

async function boot() {
  document.title = titleMark(T("line.title"));
  const memo = await api("/api/memo"), ui = memo.ui || {};
  if (ui.type === "rd" || ui.type === "usb") { location.href = TYPE_PAGES[ui.type]; return; }   // gear.js
  if (ui.leftw) { document.documentElement.style.setProperty("--leftw", ui.leftw + "px"); }
  leftGrip();
  $("#lnmodal").onclick = e => { if (e.target.id === "lnmodal") { closeModal(); refresh(); } };
  await refresh();
  await refreshSlow();
  route();
  // Entering the fixture test asks first which template it runs (decision 231):
  // 用这个模板 confirms it, 关闭 keeps the one in use.
  openTemplates();
  setInterval(refresh, 1000);
  setInterval(refreshSlow, 5000);
  setInterval(refreshBoard, 2000);
}
boot();
