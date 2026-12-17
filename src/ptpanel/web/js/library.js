"use strict";

// The top-right Start and what comes back onto the item cards: /api/lib runs
// the ticked items, /api/ask asks the person. Judging is the server's (ptcheck,
// decision 77); this only draws it. PORTTOOL-FLOW.md C.3.6 "测试项怎么跑".

let libData = { running: false, states: {}, ports: {}, defaults: {}, ask: null };
let libEdits = {};      // `${item}` -> {param: value} typed on an R&D card
let libTimer = null;
let libAskShown = 0;    // id of the question on screen, so typing is not redrawn away

// R&D port pages run side by side (decision 205): the run of a page is its
// port's; elsewhere the run holding the whole board.
const libRunOn = port => (libData.runs || {})[port] || null;
const libCur = () => view === "rd" ? libRunOn(lport) : (libData.running ? libData : null);
// A test of the page on screen is running; a card session does not count.
const libRunning = () => { const r = libCur(); return !!r && !r.live; };
const libTimedOn = port => { const r = libRunOn(port); return !!r && !r.live && !!r.duration && r.duration !== "once"; };
// Any R&D timed run: its frames go under 「时长测试逐帧」.
const libTimedRun = () => Object.keys(libData.runs || {}).some(libTimedOn);
const libState = id => (libData.states || {})[id];

async function libRefresh() {
  const j = await api("/api/lib");
  if (!j || j.error) { return; }
  // A run on the crystal page may have left another drive: read it again (decision 166).
  const rtcRun = !!(j.runs || {}).rtc;
  if (lseWasRunning && !rtcRun && view === "rd" && lport === "rtc") { lseRead(); }
  lseWasRunning = rtcRun;
  libData = j;
  libLogRounds();
  rdOnRefresh();
  libDrawAsk();
  renderShell();
  anaWinsSync();
  const busy = j.running || j.ask || Object.keys(j.runs || {}).length;   // every port page's run polls (decision 205)
  if (busy && !libTimer) { libTimer = setInterval(libRefresh, 500); }
  if (!busy && libTimer) { clearInterval(libTimer); libTimer = null; }
}

// Which of the two card groups an item runs with (decision 115): "once" -
// checked once or asking a person - or "repeat", run for the duration. The AO
// load hold runs for the duration outside R&D (decision 114).
function itemKind(it, v) {
  if (it.load && v !== "rd") { return "repeat"; }
  // once_rd: once in R&D, repeated in the fixture tests (decision 151).
  return (it.once || (it.once_rd && v === "rd") || it.human || it.live || it.watch_s) ? "once" : "repeat";
}
const cardKind = (c, v) => c.items.some(it => itemKind(it, v) === "once") ? "once" : "repeat";

// The items Start sends: R&D the port on screen, a configuration every ticked port;
// calibration items are walked on the page instead (decision 97). kind limits it to one group.
function libPicks(kind) {
  const items = view === "rd" ? itemsOf(view, lport)
    : catalog.items.filter(it => it.stages.includes(view));
  // The other group's items are left out, so their last results stay on screen.
  return items.filter(it => !libPageItem(it) && (!kind || itemKind(it, view) === kind)).map(it => {
    const cfg = isCfgView(view);
    const params = cfg ? (cfgItem(view, it.id).params || {}) : (libEdits[it.id] || {});
    const peer = cfg ? cfgPeer(view, it) : WIRE_PAIR[it.port] ? wireOf(it.port) : (itemPeer[view + "|" + it.id] || defaultPeer(it));
    const pick = { id: it.id, on: itemOnIn(view, it), params, peer };
    const pts = cfg ? cfgItem(view, it.id).points : (ITEM_BODIES[it.id] ? anaPickPoints(it) : undefined);
    if (pts && pts.length) { pick.points = pts; }
    return pick;
  });
}

// A person's AI / AO walk runs on the page; any other wiring runs on the server (decision 191).
const libPageItem = it => !!(ITEM_BODIES[it.id] && ITEM_BODIES[it.id].run) && (view !== "rd" || defaultPeer(it) === "human");
let libPageBusy = false;   // a calibration walk is running on the page
let libPageIds = [];       // which walks, so only their card's button turns to Stop

// R&D's ticked calibration walks first, one by one, then the rest on the
// server (PORTTOOL-FLOW.md C.3.6 "校准项").
async function libStart(kind) {
  if (memoBlocked()) { return; }
  await rdLeaving;   // the page left a moment ago may still be ending its session
  const dur = kind === "once" ? "once" : duration[view]; // R&D only: sub-tests start from the full test (decision 125)
  const walks = view === "rd" && kind !== "repeat"
    ? itemsOf(view, lport).filter(it => libPageItem(it) && itemOnIn(view, it)) : [];
  if (walks.length) {
    libPageBusy = true; renderShell();
    try {
      for (const it of walks) {
        if (await ITEM_BODIES[it.id].run(it, view) === null) { return; }
      }
    } finally { libPageBusy = false; renderShell(); }
  }
  const picks = libPicks(kind);
  // An analyser (the KNX / CAN window) starts only from its own 打开高级窗口,
  // never with the page's 只测一次 / 按时长跑 (decision 226, user 2026-12-09:
  // 「打开高级窗口，关掉，按时长跑就会启动」).
  for (const p of picks) { if (ANAWIN_CARDS[p.id]) { p.on = false; } }
  if (walks.length && !picks.some(p => p.on)) { return; }
  const j = await api("/api/lib/start", { stage: view, duration: dur, items: picks });
  showMessage(j.error || "", !!j.error);
  libRefresh();
}

// R&D 「只测一次」: one card's own Start runs just its items (decision 116).
// Returns the server's reply, undefined when nothing was sent.
async function libStartOnly(ids) {
  if (memoBlocked()) { return; }
  await rdLeaving;
  const set = new Set(ids);
  const its = itemsOf(view, lport).filter(it => set.has(it.id));
  const walks = its.filter(libPageItem);
  if (walks.length) {
    libPageBusy = true; libPageIds = walks.map(it => it.id); renderShell();
    try {
      for (const it of walks) {
        if (await ITEM_BODIES[it.id].run(it, view) === null) { return; }
      }
    } finally { libPageBusy = false; libPageIds = []; renderShell(); }
  }
  if (!its.some(it => !libPageItem(it))) { return; }
  const picks = libPicks().filter(p => set.has(p.id)).map(p => Object.assign(p, { on: true }));
  const j = await api("/api/lib/start", { stage: view, duration: "once", items: picks });
  showMessage(j.error || "", !!j.error);
  libRefresh();
  return j;
}

// The Start beside an R&D 「只测一次」 card's name: Stop while this card runs.
// onStart replaces the plain start (the relay card checks its rows first).
function LibItemStart({ ids, label, onStart }) {
  const mine = ids.some(id => (libState(id) || {}).running) || (libPageBusy && ids.some(id => libPageIds.includes(id)));
  if (mine) { return html`<button class="stop" data-startitem=${ids.join(",")} onClick=${libStop}>${T("lib.stop")}</button>`; }
  return html`<button class="primary" data-startitem=${ids.join(",")} disabled=${libRunning() || libPageBusy || !ids.length}
    onClick=${onStart || (() => libStartOnly(ids))}>${label || T("shell.item.start")}</button>`;
}

async function libStop() {
  if (libPageBusy) { meterDone(null); return; }
  await api("/api/lib/stop", view === "rd" ? { port: lport } : {});
  libRefresh();
}

// A card group's Start: Start, or Stop while running.
function LibGroupStart({ kind, ticked }) {
  const id = kind === "once" ? "shellstart1" : "shellstart";
  if (libRunning() || libPageBusy) { return html`<button class="stop" id=${id} data-start=${kind} onClick=${libStop}>${T("lib.stop")}</button>`; }
  return html`<button class="primary" id=${id} data-start=${kind} disabled=${!ticked}
    onClick=${() => libStart(kind)}>${T("shell.start_n", { n: ticked })}</button>`;
}

// Progress under the Start button.
function LibRunNote() {
  const r = libCur();
  const ended = view === "rd" ? (libData.ended_on || {})[lport] : libData.ended;
  if (!r || r.live) { return html`<div class="why">${ended || ""}</div>`; }
  const t = fmtSecs(r.elapsed_s || 0);
  return html`<div class="why">${r.left_s === undefined ? T("lib.elapsed", { t }) : T("lib.elapsed_left", { t, left: fmtSecs(r.left_s) })}${
    r.log ? html`<div class="mono" data-runlog="1">${T("lib.runlog", { path: r.log })}</div>` : null}</div>`;
}

/* ---- a timed R&D run: what, how long, which round (decision 151) ---- */

let libRoundSeen = {};   // item id -> the round already logged

// A round's key values in words.
const libRoundVals = (port, r) => (r.values || []).map(([k, v]) => fieldLabel(port, k) + " " + fieldValue(k, v)).join(T("shell.list_sep"));
const libVerdict = o => T(LIB_OUTCOME[o] || "lib.o.error");

// One log line per finished round, not per frame (PORTTOOL-FLOW.md C.3.6 「时长测试看得懂」).
function libLogRounds() {
  for (const [id, st] of Object.entries(libData.states || {})) {
    const r = st.round;
    if (!r) { delete libRoundSeen[id]; continue; }
    if (libRoundSeen[id] === r.no || view !== "rd") { continue; }
    const it = catalog.items.find(x => x.id === id);
    if (!it) { continue; }
    // A run that ended before this page saw it is not logged again.
    if (!libRunOn(it.port) && !(id in libRoundSeen)) { libRoundSeen[id] = r.no; continue; }
    libRoundSeen[id] = r.no;
    const vals = libRoundVals(it.port, r);
    const args = { item: it.name, n: r.no, verdict: libVerdict(r.outcome), vals };
    addLog("panel", () => T(vals ? "lib.tm.log_vals" : "lib.tm.log", args));
  }
}

// The block at the top of a timed card: what it measures, time, rounds.
function LibTimedNow({ it, st }) {
  const running = st.running && libTimedOn(it.port);
  const run = libRunOn(it.port) || {};
  if (!running && !st.round) { return null; }
  const t = fmtSecs(run.elapsed_s || 0), r = st.round;
  const verdict = r && libVerdict(r.outcome), vals = r && libRoundVals(it.port, r);
  return html`<div class="timednow" data-timednow=${it.id}>
    ${running ? [html`<div>${T("lib.tm.what", { item: it.name, what: it.goal })}</div>`,
      html`<div>${run.total_s ? T("lib.tm.time", { t, total: fmtSecs(run.total_s) }) : T("lib.tm.time_open", { t })}</div>`] : null}
    ${!r ? html`<div>${T("lib.tm.first")}</div>` : [
      html`<div data-round=${r.no}>${r.frames ? T("lib.tm.round_frames", { n: r.no, frames: r.frames, verdict }) : T("lib.tm.round", { n: r.no, verdict })}</div>`,
      vals ? html`<div class="mono">${T("lib.tm.vals", { vals })}</div>` : null]}
  </div>`;
}

function fmtSecs(s) {
  const h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60, x = s % 60;
  return (h ? h + ":" : "") + String(m).padStart(h ? 2 : 1, "0") + ":" + String(x).padStart(2, "0");
}

const LIB_OUTCOME = { PASS: "lib.o.pass", FAIL: "lib.o.fail", TIMEOUT: "lib.o.timeout", ERROR: "lib.o.error",
  SKIPPED: "lib.o.skipped", STOPPED: "lib.o.stopped", RECORDED: "lib.o.recorded" };
const LIB_PILL = { PASS: "pass", FAIL: "fail", TIMEOUT: "fail", ERROR: "fail", SKIPPED: "skip",
  STOPPED: "skip", RECORDED: "rec" };

// Same names as ptlib.ChanName.
const chanName = (port, ch) => port === "temp" ? T("lib.chan.temp_at", { n: ch, where: T(String(ch) === "1" ? "gloss.temp.where1" : "gloss.temp.where2") })
  : ({ din: "DI", dout: "DO", relay: "RY", aout: "AO", ain: "AI" }[port] || "") + ch;

function LibPill({ it }) {
  if (ITEM_BODIES[it.id] && ITEM_BODIES[it.id].pill) { return ITEM_BODIES[it.id].pill(it); }
  const st = libState(it.id);
  if (!st) { return html`<span class="pill">${T("shell.item.notrun")}</span>`; }
  if (st.running) { return html`<span class="pill run">${T("lib.o.running")}</span>`; }
  // A multi-channel item has no result of its own, only one per channel (decision 129).
  if (st.chans && st.chans.length) {
    // A channel stopped or skipped for want of an expectation is not listed (decision 237).
    const chans = st.chans.filter(c => c.outcome !== "STOPPED" && c.outcome !== "SKIPPED");
    if (!chans.length) { return null; }
    return html`<span class="chpills" data-chpills=${it.id}>${chans.map(c => html`<span class=${"pill " + (LIB_PILL[c.outcome] || "")}
      data-chan=${c.name} data-outcome=${c.outcome}>${(it.port === "temp" ? chanName("temp", c.ch) : c.name) + " "
      + T(LIB_OUTCOME[c.outcome] || "lib.o.error") + (c.why ? " · " + c.why : "")}</span>`)}</span>`;
  }
  return html`<span class=${"pill " + (LIB_PILL[st.outcome] || "")}>${T(LIB_OUTCOME[st.outcome] || "lib.o.error")}</span>`;
}

// R&D card parameters (decision 207): the catalogue's editable ones, or those in keys,
// starting at the criteria step's value or the board's. onSet runs after a changed value is kept.
function LibParams({ it, keys, onSet }) {
  const [, redraw] = useState(0);
  keys = keys || it.params || [];
  const def = (libData.defaults || {})[it.id] || {};
  const off = libRunning() && !rdOnlyCard();   // an R&D card's own session keeps its settings open
  // The margin card's Set / Restore follow the dropdown: the whole card is drawn again.
  const after = () => { if (it.id === "rtc.lsemargin") { renderRight(); } else { redraw(n => n + 1); } if (onSet) { setTimeout(onSet, 0); } };
  const box = html`<div class="params">${keys.map(k => {
    const now = (libEdits[it.id] || {})[k] ?? def[k] ?? "";
    // A limit cleared on purpose is kept empty: not judged, only recorded (decision 164).
    const isLimit = k in (it.limits || {});
    const keep = x => {
      const e = libEdits[it.id] = libEdits[it.id] || {};
      if ((x === "" && !isLimit) || x === def[k]) { delete e[k]; } else { e[k] = x; }
    };
    const help = paramHelp(it.port, k) || undefined, src = (LIMIT_SOURCE[it.id] || {})[k];
    const opts = libParamOptions(it, k, now);
    const field = opts
      ? html`<select data-libparam=${it.id + "." + k} title=${help} disabled=${off} value=${String(now)} style=${selWidth(opts.map(o => o[1]))}
          onChange=${e => { keep(e.currentTarget.value); after(); }}>${opts.map(([v, t]) => html`<option value=${v}>${t}</option>`)}</select>`
      : html`<${MemoInput} mkey=${"par|" + it.id + "|" + k} get=${() => (libEdits[it.id] || {})[k] ?? def[k] ?? ""} set=${keep}
          onGood=${after} data-libparam=${it.id + "." + k} title=${help} disabled=${off}
          style=${inWidth(def[k])}/>`;
    // The crystal cards' Start / Stop sits beside the parameter that sets what it does (decision 166).
    const start = INLINE_START[it.id] === k ? html`<${LibItemStart} ids=${[it.id]}
      label=${it.id === "rtc.lsemargin" && lseChosenDrv() !== "all" ? T("lse.set") : undefined}/>` : null;
    const notes = opts ? paramValueNotes(it.port, k) : [];
    return [html`<span class="pl">${paramLabel(it, k)}</span>`,
      html`<span>${field}${start}${help ? Help(help) : null}${src ? Help(T(src)) : null}${notes.length ? Help(notes.join(" ")) : null}</span>`];
  })}</div>`;
  // The margin card says which drive the board is on, above its parameters (decision 166).
  return it.id === "rtc.lsemargin" ? html`<div><${LseCurrentLine}/>${box}</div>` : box;
}

// The [value, label] pairs a parameter is picked from: a fixed list (ptitems Choices), or the
// list the board states (pt.caps limits=); null when it is typed.
function libParamOptions(it, k, now) {
  const ch = (it.choices || {})[k];
  if (ch) { return ch.map(v => [v, choiceLabel(k, v)]); }
  const p = (state.ports || []).find(x => x.name === it.port);
  const en = p && p.limits && p.limits[k] && p.limits[k].enum;
  if (!en || !en.length) { return null; }
  const out = en.map(v => [v, valueCN(v)]);
  if (now !== "" && !en.includes(String(now))) { out.push([String(now), String(now)]); }
  return out;
}

// Cards whose Start / Stop is drawn beside this parameter, not in the card header.
const INLINE_START = { "rtc.lsefreq": "minutes", "rtc.lsemargin": "drv" };

// The drive the dropdown has chosen: "all" or one level; the Set / Restore buttons follow it, not the board.
function lseChosenDrv() {
  return (libEdits["rtc.lsemargin"] || {}).drv || (((libData.defaults || {})["rtc.lsemargin"] || {}).drv) || "all";
}

// The sentence beside each limit parameter: where its default comes from (decision 164).
const LIMIT_SOURCE = {
  "rtc.lsefreq": { ppm_max: "lse.src.ppm_max", drift_max: "lse.src.drift_max" },
  "rtc.lsemargin": { start_ms_max: "lse.src.start_ms_max" },
  "dout.load": { drop_max: "dio.src.drop_max" },
};

// The crystal frequency's minutes: 0 once, -1 until stopped (decision 162).
function choiceLabel(k, v) {
  if (k === "drv") { return v === "all" ? T("lse.drv.all") : lseDrvName(v); }
  if (k !== "minutes") { return valueCN(v); }
  if (v === "0") { return T("shell.dur.once"); }
  if (v === "-1") { return T("shell.dur.forever"); }
  return T("shell.dur.min", { n: v });
}

// The unjudged readings a port's card shows; the rest of what the board
// reported goes under 其他读数, folded (user 2026-12-14). Ports not listed show
// everything, as before.
const LIB_SHOWN = { eth: ["ip", "mode", "conn", "link"], usb: ["state", "mode"] };

// A criterion without its field name: the 预期 column (decision 113).
function expectCN(port, c) { return checkCN(port, Object.assign({}, c, { field: "\u0001" })).replace("\u0001", "").trim(); }

// 项目 / 预期 / 结果, one row per criterion; 结果 stays empty until the item has
// run. The board's other reported fields follow with an empty 预期 (decision 116).
// plain drops 结果: a sub-test's card shows no measured values (decision 125).
// peer, when given, keeps only the criteria that peer runs (a configuration card).
// cls is added to the root (a card's 说明 parts).
function LibCritTable({ it, st, plain, peer, cls }) {
  const rows = [], judged = new Set();
  const done = (st && st.checks) || [];
  for (const cr of it.criteria || []) {
    if (peer && cr.peers && !cr.peers.includes(peer)) { continue; }
    if (cr.missing) { rows.push([T("shell.item.crit_missing", { step: cr.step }), "", null]); continue; }
    for (const ch of cr.checks || []) {
      const r = done.find(x => x.check && x.check.field === ch.field && x.check.op === ch.op && !x.used);
      if (r) { r.used = true; }
      judged.add(ch.field);
      rows.push([checkField(it.port, ch, cr.step), expectCN(it.port, ch), r || null, ch.field]);
    }
  }
  // Checks the run reported that the catalogue did not list (a plan step changed).
  for (const r of done) {
    if (!r.used) { judged.add((r.check || {}).field); rows.push([checkField(it.port, r.check || {}), expectCN(it.port, r.check || {}), r, (r.check || {}).field]); }
  }
  for (const r of done) { delete r.used; }
  const shown = LIB_SHOWN[it.port], folded = [];
  if (st && !st.live) {
    for (const [k, v] of st.values || []) {
      if (judged.has(k)) { continue; }
      // A board temperature's raw "763/263": sensor mV and tenths of a degree, said in words (decision 244).
      const tv = it.port === "temp" && /^ch\d$/.test(k) ? /^(\d+)\/(-?\d+)$/.exec(String(v)) : null;
      const row = [fieldLabel(it.port, k), "", { raw: tv ? T("lib.temp.raw", { raw: v, mv: tv[1], c: (Number(tv[2]) / 10).toFixed(1) }) : fieldValue(k, v) }, k];
      (shown && !shown.includes(k) ? folded : rows).push(row);
    }
  }
  if (!rows.length) { return html`<div class=${"hint" + (cls || "")}>${it.live || it.watch_s ? "" : T("shell.item.crit_none")}</div>`; }
  // Met: a green tick, the value on hover; missed: the value in red (decision 237).
  const val = r => r.got === "" ? T("ui.failCN.3") : checkGot(r.check, r.got);
  const got = r => !r ? "" : r.raw !== undefined ? valueCN(r.raw) : r.missing ? "❌ " + T("ui.failCN.3")
    : r.absent ? html`<span class="tick" title=${T("ui.check.absent")}>✅</span>`
    : r.pass ? html`<span class="tick" title=${val(r)}>✅</span>` : "❌ " + val(r);
  // Fixed column widths (项目 / 预期 / 结果), the same on every card, so the
  // columns do not shift as readings arrive (decision 217).
  const tr = ([name, want, r, field]) => html`<tr class=${r && r.raw === undefined ? (r.pass ? "ok" : "bad") : ""}>
      <td>${name}${rateHint(field)}</td><td>${want}</td>${plain ? null : html`<td class="mono">${got(r)}</td>`}</tr>`;
  return [html`<table class=${"crit fixcols" + (cls || "")}><colgroup><col class="c-item"/><col class="c-want"/>${plain ? null : html`<col/>`}</colgroup><tbody>
    <tr>${["shell.item.col.item", "shell.item.col.want", "shell.item.col.got"].slice(0, plain ? 2 : 3).map(k => html`<th>${T(k)}</th>`)}</tr>
    ${rows.map(tr)}
  </tbody></table>`,
    // The readings only a diagnosis needs, folded (they are all in the report).
    folded.length && !plain ? html`<details class="foldvals" data-foldvals=${it.id}><summary>${T("lib.res.more_values", { n: folded.length })}</summary>
      <table class="crit fixcols"><colgroup><col class="c-item"/><col class="c-want"/><col/></colgroup><tbody>${folded.map(tr)}</tbody></table></details>` : null];
}

// An item's result: timed rounds and criteria above the live session, the rest below.
function LibResultHead({ it, st }) {
  const Lse = LSE_CARDS[it.id], Win = ANAWIN_CARDS[it.id];
  const a = st && st.answer;
  return [
    st ? html`<${LibTimedNow} it=${it} st=${st}/>` : null,
    // Only the picked peer's criteria, as on a configuration card.
    Lse ? html`<${Lse} it=${it} st=${st}/>` : html`<${LibCritTable} it=${it} st=${st} plain=${false} peer=${itemPeer["rd|" + it.id] || defaultPeer(it)}/>`,
    // An analyser opens its window from the card before any run (decision 171).
    !st ? (Win ? html`<${Win} it=${it} st=${null}/>` : html`<div class="sub emptynote">—${Help(T("shell.item.empty"))}</div>`) : null,
    st && st.running ? html`<div class="hint">${T("lib.res.running")}</div>` : null,
    a ? html`<div>${T("lib.res.answer", { a: a === "yes" ? T("lib.res.yes") : a === "no" ? T("lib.res.no") : a })}</div>` : null,
  ];
}

function LibResultTail({ it, st }) {
  // On loop=ctrl ports the counts ride the control port, not this one (decision 9).
  const p = (state.ports || []).find(x => x.name === it.port);
  const ctrl = p && p.loop === "ctrl" && !st.live && (st.values || []).some(([k]) => k === "seq" || k === "rx" || k === "miss");
  return [
    st.drop ? html`<${LibDrop} d=${st.drop}/>` : null,
    st.din_walk ? html`<${LibDinWalk} d=${st.din_walk}/>` : null,
    ctrl ? html`<div class="hint" data-ctrlcounts=${it.id}>${T("lib.res.ctrl_counts")}</div>` : null,
    // Below the table: each failed criterion said as a sentence.
    (st.checks || []).filter(r => !r.pass).map(r => html`<div class="chk bad">${"❌ " + failCN(it.port, r)}</div>`),
    // A watched session's event frames, as the board wrote them (decision 105).
    (st.events || []).length ? [html`<div class="sub">${T("lib.res.events", { n: st.events.length })}</div>`,
      html`<pre class="mono events" data-events=${it.id}>${st.events.join(String.fromCharCode(10))}</pre>`] : null,
    st.rounds > 1 && !st.round ? html`<div class="hint">${T("lib.res.rounds", { n: st.rounds })}</div>` : null,
    // A multi-channel item's reasons are on its channels' pills (decision 129).
    st.reason && !(st.chans && st.chans.length) ? html`<div class="hint">${st.reason}</div>` : null,
    st.detail ? html`<div class="hint mono">${T("lib.res.detail", { detail: st.detail })}</div>` : null,
    st.outcome === "RECORDED" ? html`<div class="hint">${T("lib.res.recorded")}</div>` : null,
  ];
}

function LibResult({ it }) {
  const st = libState(it.id);
  return html`<div>
    <${LibResultHead} it=${it} st=${st}/>
    ${st && st.live ? html`<${LibLive} it=${it} st=${st}/>` : null}
    ${st ? html`<${LibResultTail} it=${it} st=${st}/>` : null}
  </div>`;
}

// The crystal page's two cards, recorded only (decision 160, PORTTOOL-FLOW.md
// C.3.6 「晶振页」).
const LSE_DRV = { low: "lse.drv.low", mlow: "lse.drv.mlow", mhigh: "lse.drv.mhigh", high: "lse.drv.high" };
const lseGet = (vals, k) => { const f = (vals || []).find(([x]) => x === k); return f ? f[1] : ""; };

const LseTable = ({ head, rows }) => html`<table class="crit"><tbody>
  <tr>${head.map(h => html`<th>${h}</th>`)}</tr>
  ${rows.map(r => html`<tr>${r.map(c => html`<td class="mono">${c}</td>`)}</tr>`)}
</tbody></table>`;

// Frequency, deviation and window; with minutes, the run's spread too. The
// HSE error is in every ppm and cancels out of the drift, so both are only
// recorded; a stopped crystal or a missed capture fails it (decision 162).
function LseFreqCard({ st }) {
  const v = (st && st.values) || [], lf = st && st.lse_freq;
  return html`<div data-lse="freq">
    ${v.length && lseGet(v, "ready") !== "1" ? html`<div class="chk bad">${T("lse.freq.off")}</div>`
      : lseGet(v, "error") ? html`<div class="chk bad">${T("lse.error", { e: lseGet(v, "error") })}</div>`
      : v.length ? html`<${LseTable} head=${[T("shell.item.col.item"), T("shell.item.col.got")]} rows=${[
        [T("lse.freq.hz"), lseGet(v, "hz")], [T("lse.freq.ppm"), lseGet(v, "ppm")], [T("lse.freq.ms"), lseGet(v, "ms")]]}/>` : null}
    ${lf && lf.minutes !== 0 && lf.count ? [html`<${LseRunTable} lf=${lf} running=${st.running}/>`,
      (lf.series || []).length > 1 ? html`<${LseLine} series=${lf.series}/>` : null] : null}
    <div data-lsefreqnote="1">${Help(T("lse.freq.note"))}</div>
  </div>`;
}

// A parameter's value as the card has it: typed, else the default ("" = cleared, not judged).
function libVal(id, k) {
  const e = (libEdits[id] || {})[k];
  return e !== undefined ? e : ((((libData.defaults || {})[id] || {})[k]) ?? "");
}

// 项目 / 预期 / 结果 for a timed run, expectations from the card's settings; a
// result is marked when it meets or breaks its limit (decision 164).
// The drift is judged when a timed run has measured to its end, so it is not marked while running.
function LseRunTable({ lf, running }) {
  const f = x => x.toFixed(2);
  const timed = lf.minutes > 0;
  const ppmMax = libVal("rtc.lsefreq", "ppm_max"), driftMax = libVal("rtc.lsefreq", "drift_max");
  const within = x => ppmMax === "" ? null : Math.abs(x) <= Number(ppmMax);
  const wantPpm = ppmMax === "" ? T("lse.exp.unjudged") : T("lse.exp.within", { max: ppmMax });
  const rows = [
    [T("lse.run.count"), timed ? T("shell.dur.min", { n: lf.minutes }) : "", String(lf.count), null],
    [T("lse.run.elapsed"), timed ? fmtSecs(lf.minutes * 60) : "", fmtSecs(Math.round(lf.elapsed_ms / 1000)), null],
    [T("lse.run.min"), wantPpm, f(lf.min), within(lf.min)],
    [T("lse.run.max"), wantPpm, f(lf.max), within(lf.max)],
    [T("lse.run.avg"), "", f(lf.avg), null],
  ];
  if (timed) {
    rows.push([T("lse.run.drift"), driftMax === "" ? T("lse.exp.unjudged") : T("lse.exp.drift", { max: driftMax }), f(lf.drift),
      driftMax === "" || running ? null : lf.drift <= Number(driftMax)]);
  }
  return html`<table class="crit" data-lse="run"><tbody>
    <tr>${["shell.item.col.item", "shell.item.col.want", "shell.item.col.got"].map(k => html`<th>${T(k)}</th>`)}</tr>
    ${rows.map(([name, want, got, ok]) => html`<tr class=${ok === null ? "" : (ok ? "ok" : "bad")}>
      <td>${name}</td><td>${want}</td><td class="mono">${(ok === null ? "" : ok ? "✅ " : "❌ ") + got}</td></tr>`)}
  </tbody></table>`;
}

// ppm against time: a fixed 70 px, at most one point per pixel column (the
// series is averaged down), and a y-range of at least +-1 ppm around the data
// so a flat series is a centred line, not a degenerate one.
function LseLine({ series }) {
  const W = 260, H = 70;
  let ys = series;
  if (ys.length > W) {
    const step = ys.length / W;
    ys = Array.from({ length: W }, (_, i) => {
      const part = series.slice(Math.floor(i * step), Math.max(Math.floor(i * step) + 1, Math.floor((i + 1) * step)));
      return part.reduce((a, b) => a + b, 0) / part.length;
    });
  }
  const dmin = Math.min(...series), dmax = Math.max(...series);
  const mid = (dmin + dmax) / 2, half = Math.max((dmax - dmin) / 2, 1);
  const lo = mid - half, hi = mid + half, span = hi - lo;
  const pts = ys.map((y, i) => (i * W / (ys.length - 1)).toFixed(1) + "," + (H - 4 - (y - lo) * (H - 8) / span).toFixed(1));
  return html`<div class="lseline">
    <svg viewBox=${"0 0 " + W + " " + H} width=${W} height=${H} data-lse="line">
      <polyline points=${pts.join(" ")} fill="none" stroke="currentColor" stroke-width="1.5"/></svg>
    <div class="hint">${T("lse.run.axis", { lo: lo.toFixed(1), hi: hi.toFixed(1) })}</div>
  </div>`;
}

// One row per drive that was restarted, and where the run is (decision 166).
// The verdict is the server's: every mlow restart must start within start_ms_max.
function LseMarginCard({ st }) {
  const lm = st && st.lse_margin;
  if (!lm) { return html`<div data-lse="margin"></div>`; }
  // What this run was set to (the dropdown and fields as they are now).
  const lim = lm.limit === undefined || lm.limit === null ? T("lse.ms.nolimit") : T("lse.ms.limit", { max: lm.limit });
  const drvSet = libVal("rtc.lsemargin", "drv") || "all";
  const f = x => (Math.round(x * 100) / 100).toFixed(2);
  const rows = (lm.drives || []).map(r => [lseDrvName(r.drv), String(r.runs), String(r.started), String(r.failed),
    r.started ? r.min_ms + " / " + r.max_ms + " / " + Math.round(r.avg_ms) : "—",
    r.ppm_n ? f(r.min_ppm) + " / " + f(r.max_ppm) + " / " + f(r.avg_ppm) : "—"]);
  // What the verdict rests on: the slowest mlow restart against the limit.
  const ml = (lm.drives || []).find(r => r.drv === "mlow");
  return html`<div data-lse="margin">
    <div class="hint" data-lsesettings="1">${T("lse.margin.settings", { drv: drvSet === "all" ? T("lse.drv.all") : lseDrvName(drvSet),
      count: libVal("rtc.lsemargin", "count") || "1", limit: lim })}</div>
    ${st.running && lm.rounds > 0 ? html`<div class="hint" data-lseprogress="1">${
      T(lm.single ? "lse.margin.progress1" : "lse.margin.progress", { round: lm.round, rounds: lm.rounds })}</div>` : null}
    <${LseTable} head=${[T("lse.col.drv"), T("lse.col.times"), T("lse.col.started"), T("lse.col.failed"), T("lse.col.ms3"), T("lse.col.ppm3")]} rows=${rows}/>
    ${lm.skipped ? html`<div class="chk bad">${T("lse.margin.skipped")}</div>` : null}
    <div class="hint" data-lsebasis="1">${ml ? T("lse.margin.basis", { max: ml.started ? ml.max_ms : "—", limit: lim }) : T("lse.margin.basis_none")}</div>
    ${!lm.single && ml ? html`<span data-lseextra="1">${Help(T("lse.margin.extra"))}</span>` : HelpSlot("")}
  </div>`;
}

const LSE_CARDS = { "rtc.lsefreq": LseFreqCard, "rtc.lsemargin": LseMarginCard };
const lseDrvName = d => (d && LSE_DRV[d] ? T(LSE_DRV[d]) : (d || "?"));

/* ---- the drive the board is on, and the way back to the factory one (decision 166) ---- */

let lseDrv = { key: "", drv: "", busy: false };
let lseWasRunning = false;

// One target's reply fields ("OK lse drv=mlow ready=1" -> {drv, ready}); null without one.
function lseReply(j, target) {
  const line = ((j && j.lines) || []).find(l => l.startsWith("OK " + target + " "));
  if (!line) { return null; }
  const out = {};
  for (const f of line.slice(4 + target.length).trim().split(/\s+/)) {
    const i = f.indexOf("=");
    if (i > 0) { out[f.slice(0, i)] = f.slice(i + 1); }
  }
  return out;
}

// Read the current drive: on entering the page, after connecting, after each run.
async function lseRead() {
  if (!state.connected) { lseDrv.drv = ""; return; }
  const f = lseReply(await run("pt.run lse"), "lse");
  lseDrv.drv = f ? (f.drv || "") : "";
  renderRight();
}

// Factory is mlow: set it, say so when it did not start or fell back, read again.
async function lseRestore() {
  lseDrv.busy = true; renderRight();
  try {
    const f = lseReply(await run("pt.run lse drv=mlow"), "lse");
    if (!f || f.ready !== "1" || f.fallback || f.error) { showMessage(T("lse.restore.failed"), true); }
  } finally { lseDrv.busy = false; }
  await lseRead();
}

function LseCurrentLine() {
  const key = (rdVisit ? rdVisit.tag : "") + "|" + (state.connected ? state.port : "");
  if (state.connected && lseDrv.key !== key && !lseDrv.busy) { lseDrv.key = key; lseRead(); }
  // Follows the dropdown: with 全部 the run ends on mlow by itself; with one level this is the way back.
  return html`<div class="row">
    <span data-lsecur=${lseDrv.drv}>${T("lse.cur", { drv: lseDrv.drv ? lseDrvName(lseDrv.drv) : T("lse.cur.unknown") })}</span>
    <button class="warnbtn" data-lserestore="1" disabled=${!lseDrv.drv || lseDrv.drv === "mlow"} onClick=${lseRestore}>${T("lse.restore")}</button>
  </div>`;
}

// Port list: the port's verdict from the last run of its items.
function LibPortBadge({ port }) {
  const v = (libData.ports || {})[port];
  if (!v) { return html`<span></span>`; }
  return html`<span class=${"pv " + v} data-portverdict=${v}>${T({ pass: "lib.pv.pass", fail: "lib.pv.fail", unjudged: "lib.pv.unjudged" }[v] || "lib.pv.unjudged")}</span>`;
}

// The question box lives outside the cards, its own Preact window (decision 207):
// each poll patches it, what is being typed stays.
let libAskTyped = "";   // the number typed for the question on screen

function LibAsk({ q }) {
  const send = async body => {
    const j = await api("/api/ask", Object.assign({ id: q.id }, body));
    if (j.error) { showMessage(j.error, true); return; }
    libAskShown = 0; $("#libask").hidden = true; libRefresh();
  };
  const dw = (libState(q.item) || {}).din_walk;
  let row;
  if (q.kind === "wait") {
    row = null;
  } else if (q.kind === "yes_no") {
    row = [html`<button class="primary" data-ask="yes" onClick=${() => send({ yes: true })}>${T("lib.ask.yes")}</button>`,
      html`<button data-ask="no" onClick=${() => send({ yes: false })}>${T("lib.ask.no")}</button>`];
  } else {
    row = [html`<input type="number" step="any" data-ask="value" value=${libAskTyped} onInput=${e => { libAskTyped = e.currentTarget.value; }}/>`,
      q.unit ? html`<span class="hint">${q.unit}</span>` : null,
      html`<button class="primary" data-ask="ok" onClick=${() => send({ value: libAskTyped })}>${T("lib.ask.ok")}</button>`];
  }
  return [
    html`<b>${"🍍 " + q.text}</b>`,
    q.hint ? html`<div class="hint">${q.hint}</div>` : null,
    q.prompt ? html`<div class="hint">${T("lib.ask.plan_prompt", { text: q.prompt })}</div>` : null,
    // Nothing to type: the board's reading ends the question (decision 128).
    q.kind === "wait" ? html`<div class="mono" data-ask="now">${dw && dw.now ? T("lib.ask.din_now", { v: dinBitsText(dw.now) }) : ""}</div>` : null,
    html`<div class="row">${row}<button data-ask="stop" onClick=${() => send({ stop: true })}>${T("lib.stop")}</button></div>`,
  ];
}

function libDrawAsk() {
  let box = $("#libask");
  const q = libData.ask;
  if (!q && !box) { return; }
  if (!box) { box = document.createElement("div"); box.id = "libask"; box.className = "handbox"; document.body.appendChild(box); }
  if (!q) { box.hidden = true; libAskShown = 0; pvRender(null, box); return; }
  if (q.id !== libAskShown) { libAskShown = q.id; libAskTyped = ""; box.hidden = false; }
  pvRender(html`<${LibAsk} key=${q.id} q=${q}/>`, box);
}
