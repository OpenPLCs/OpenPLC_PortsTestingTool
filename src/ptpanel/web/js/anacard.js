"use strict";

// The R&D AI / AO card: 「校准」 and 「实测」 blocks, each with its own start / stop,
// sessions run by rdvisit.js (decisions 117, 137, 138; PORTTOOL-FLOW.md C.3.6 「AI / AO 卡片」).
// Its members stay the catalogue's per-channel items, so configurations and calibration archives are unchanged.

const ANA_ROWS = 6;     // point-table rows; empty ones are not points (decision 117)

let anaActive = {};     // "cal<ch>" -> that AO channel's point being output: "<item id>|<row>"
let anaCalRow = {};     // cal item id -> [{raw, want}] per table row
let anaTyped = {};      // "<item id>|<row>" -> a meter reading typed by the person
let anaMeas = {};       // AO output item id -> {actual}: the meter reading typed
let anaTarget = {};     // read / output item id -> the target typed
let anaCardBusy = "";   // what the card is doing on the board, for the buttons
let anaAiBlock = "";    // the AI block whose reading runs: "cal" | "meas"

// A range change invalidates what the card measured on that channel.
function anaCardForget(port, ch) {
  for (const id of Object.keys(anaCalRow)) { if (id.startsWith(port + ".cal" + ch)) { delete anaCalRow[id]; } }
  for (const id of Object.keys(anaMeas)) { if (id.endsWith(String(ch)) && id.startsWith(port + ".")) { delete anaMeas[id]; } }
}

const anaCalOf = (port, ch) => itemsOf("rd", port).find(it => it.id === port + ".cal" + ch);
const anaReadOf = (port, ch) => itemsOf("rd", port).find(it => it.id === (port === "ain" ? "ain.read" : "aout.out") + ch);

// The AI / AO card, a Preact window (decision 207).
function AnaCard({ port }) {
  anaLoad(false);
  const p = port.port, id = "port:" + p;
  const chans = anaState ? [1, 2].filter(ch => anaCalOf(p, ch) || anaReadOf(p, ch)) : [];
  // No 说明 button: everything it used to open is a "?" now (decision 216), so
  // it opened nothing and looked dead (decision 236).
  return html`<div class="item anacard" data-anacard=${p}>
    <div class="ih">
      <b>${port.label}</b>
      ${p === "ain" ? html`<span class="sp"></span>` : null}
      ${p === "ain" ? html`<${AnaVrefBox}/>` : null}
    </div>
    ${p === "ain" ? html`<${AnaVrefNotes}/>` : null}
    ${!anaState ? html`<div class="hint">${T("ana.loading")}</div>` : [
      html`<${AnaRangesBlock} p=${p} chans=${chans}/>`,
      html`<${AnaCalBlock} p=${p} chans=${chans} info=${id}/>`,
      html`<${AnaMeasBlock} p=${p} chans=${chans} info=${id}/>`,
    ]}
  </div>`;
}

/* ---------------- 基准 (decision 158) ---------------- */

let anaVref = null;     // /api/analog/vref for the connected board: {chosen, src, mv, ok, error}
let anaVrefKey = "";    // which connection anaVref belongs to
let anaVrefBusy = false;

function anaVrefLoad() {
  const key = state.connected ? [state.port, state.firmware].join("|") : "";
  if (key === anaVrefKey) { return; }
  anaVrefKey = key; anaVref = null;
  if (!key) { return; }
  api("/api/analog/vref").then(j => { if (anaVrefKey === key && j.chosen) { anaVref = j; renderRight(); } });
}

// While the AI reads, each frame's vdda; otherwise the switch's reply.
function anaVrefNow() {
  const f = rdLive("ain") && reads.ain ? reads.ain.fields || {} : null;
  if (f && f.vdda !== undefined) { return { mv: Number(f.vdda), ok: f.ok === "1" }; }
  return anaVref && anaVref.src ? { mv: anaVref.mv, ok: !!anaVref.ok } : null;
}

// 片内 2.5 V / 外部 on the AI card head, with the measured VREF+ beside it.
function AnaVrefBox() {
  anaVrefLoad();
  const cur = anaVref ? anaVref.chosen : "", now = anaVrefNow();
  return html`<span class="vrefbox" data-vref="ain">
    <span class="sub">${T("ana.vref.title")}</span>
    ${[["int", "ana.vref.int"], ["ext", "ana.vref.ext"]].map(([src, key]) => html`<button class=${cur === src ? "act on" : "act"}
      data-vrefsrc=${src} data-active=${cur === src ? "1" : undefined} disabled=${anaVrefBusy || !anaVref || !state.connected || !!anaCardBusy}
      onClick=${() => anaVrefSet(src)}>${T(key)}</button>`)}
    <span class=${now && !now.ok ? "mono vrefbad" : "mono"} data-vrefmv=${now ? (now.ok ? "ok" : "bad") : ""}>${
      now ? T("ana.vref.mv", { mv: now.mv }) : T("ana.vref.unread")}</span>
    ${/* What the reference is and whether this reading is usable: one "?",
        red when VREF+ is out of range (decision 236). */ ""}
    <span class=${"vrefq " + (now && !now.ok ? "bad" : "ok")} data-vrefq=${now && !now.ok ? "bad" : "ok"}>${Help(
      (now && !now.ok ? T("ana.vref.bad") + "\n\n" : "") + T("ana.vref.what") +
      (anaVref && anaVref.chosen === "ext" ? "\n\n" + T("ana.vref.ext_note") : ""))}</span>
  </span>`;
}

// Under the head: what the reading or the switch said, and the wiring rule on external.
function AnaVrefNotes() {
  const now = anaVrefNow();
  return html`<div class="vrefnotes">
    ${anaVref && anaVref.error ? html`<div class="msg bad" data-vreferr="1">${anaVref.error}</div>` : null}
  </div>`;
}

// Select first, then wire; back to internal only once the external source is off (B.4 「外部基准」).
async function anaVrefSet(src) {
  if (!anaVref || anaVref.chosen === src) { return; }
  if (!confirm(T(src === "ext" ? "ana.vref.ask_ext" : "ana.vref.ask_int"))) { return; }
  anaVrefBusy = true; renderRight();
  try {
    const j = await api("/api/analog/vref", { src });
    if (j.chosen) { anaVref = j; } else if (j.error) { showMessage(j.error, true); }
    // Frames from two references must not mix.
    anaNoiseClear();
  } finally {
    anaVrefBusy = false;
    renderRight();
  }
}

/* ---------------- 档位与换算 ---------------- */

// On top of the card, each channel's range block with its picker (decision 136).
function AnaRangesBlock({ p, chans }) {
  // Its own state, handed down: the blocks re-draw with it (a global alone did not reach them).
  const [open, setOpen] = useState(!!rngOpen["rd|all"]);
  const flip = () => { rngOpen["rd|all"] = !open; setOpen(!open); };
  return html`<div class="anablk" data-anablk="range">
    <div class="khead"><b>${T("rng.title")}</b><${AnaRangeHint}/>
      <button class="rngtgl" type="button" data-rngtoggle="all" onClick=${flip}>${T(open ? "rng.less" : "rng.more")}</button></div>
    <div class="anachans">${chans.map(ch => html`<${AnaRangeRow} key=${ch} it=${anaCalOf(p, ch) || anaReadOf(p, ch)} v="rd" open=${open}/>`)}</div>
  </div>`;
}

/* ---------------- 1 校准 ---------------- */

// The point rows as typed, empty rows kept in place, while anaPtsText is what they made:
// a redraw while one is cleared and typed again does not move the rows below it.
let anaPtsRows = {};    // cal item id -> {text, rows}

function anaPtsRowsOf(it) {
  const r = anaPtsRows[it.id];
  if (r && r.text === anaPtsText[it.id]) { return r.rows.slice(); }
  const pts = anaParse(anaPtsText[it.id] !== undefined ? anaPtsText[it.id] : anaDefaultPoints(it)).slice(0, ANA_ROWS);
  const out = pts.map(String);
  while (out.length < ANA_ROWS) { out.push(""); }
  return out;
}

function anaPtsOf(it) {
  return anaPtsRowsOf(it).map(s => (s === "" || !isFinite(Number(s)) ? null : Number(s)));
}

// Row i typed x: only good rows make up the list; a red cell is left out (C.3.6 「填数超量程」).
function anaPtSet(it, i, x) {
  const rows = anaPtsRowsOf(it);
  rows[i] = x;
  rows.forEach((s, j) => { if (j !== i && memoDraft[view + "#pt|" + it.id + "|" + j] !== undefined) { rows[j] = ""; } });
  const text = rows.filter(s => s !== "").join(", ");
  anaPtsText[it.id] = text;
  anaPtsRows[it.id] = { text, rows };
  if (anaCalRow[it.id]) { anaCalRow[it.id][i] = undefined; }
  delete anaRes[it.id];
}

function AnaCalBlock({ p, chans, info }) {
  return html`<div class="anablk" data-anablk="cal">
    <div class="khead"><b>${"1  " + T("ana.blk.cal")}</b>${Help(T(p === "ain" ? "ana.cal_hint_ai" : "ana.cal_hint_ao"))}${p === "ain" ? html`<${AnaReadBtn} block="cal"/>` : null}<span class="sp"></span></div>
    ${p === "ain" ? html`<${AnaReadNote} block="cal"/>` : null}
    <div class="anachans">${chans.map(ch => anaCalOf(p, ch) ? html`<${AnaCalChan} key=${ch} it=${anaCalOf(p, ch)} info=${info}/>` : null)}</div>
  </div>`;
}

function AnaCalChan({ it, info }) {
  const c = anaInfo(it), u = c ? c.unit : "";
  if (!c) { return html`<div class="anachan" data-anachan=${it.id}><div class="row"><b>${anaChannel(it)}</b></div></div>`; }
  const pts = anaPtsOf(it), rows = anaCalRow[it.id] || [], ao = it.port === "aout";
  const act = T(ao ? "ana.cal.out" : "ana.cal.take");
  const busy = !!anaCardBusy;
  const res = anaRes[it.id];
  // Largest error before and after correction, over the rows that have both,
  // for the one summary line under the table (decision 211).
  let beforeMax = null;
  const row = (v, i) => {
    const key = it.id + "|" + i, r = rows[i] || {};
    let meas = null;
    if (!ao && typeof r.raw === "number") { meas = anaNominal(r.raw, c); }
    if (ao) { const t = Number(anaTyped[key]); if (anaTyped[key] !== undefined && anaTyped[key] !== "" && isFinite(t)) { meas = t; } }
    // Reference only: marked against the analog accuracy (ANA_TOL_PCT, the port spec table), never blocks 暂存.
    const errOk = v !== null && meas !== null ? Math.abs((meas - v) / c.fs * 100) <= CAL_REF_TOL_PCT : null;
    // Error before correction, for the summary's left side.
    if (v !== null && meas !== null) { const bp = Math.abs((meas - v) / c.fs * 100); if (beforeMax === null || bp > beforeMax) { beforeMax = bp; } }
    // Error after correction: the residual the fit left (decision 211); empty
    // before a fit. Shown as % of full scale, against the same reference.
    const resid = res && res.resByRow ? res.resByRow[i] : undefined;
    const afterPct = resid === undefined || resid === null ? null : resid / c.fs * 100;
    const afterOk = afterPct === null ? null : Math.abs(afterPct) <= CAL_REF_TOL_PCT;
    // AI: takes the calibration block's reading; AO: outputs this point, one per
    // channel at a time, both channels at once if wanted; pressing the point in
    // effect again cancels it (decisions 151, 209).
    const active = ao && anaActive["cal" + it.channel] === key;
    // A row with a measured value is a recorded point (decision 151).
    return html`<tr data-row=${i} class=${meas !== null ? "done" : undefined} data-done=${meas !== null ? "1" : undefined}>
      <td><${MemoInput} mkey=${"pt|" + key} get=${() => (v === null ? "" : String(v))} set=${x => anaPtSet(it, i, x)}
        onGood=${x => anaPtChanged(it, i, x)} cls="pt" data-anapt=${key} disabled=${busy}/></td>
      <td>${!ao && meas !== null ? html`<b class="gotval">${anaFmt(meas, u)}</b>` : null}${ao ? html`<${MemoInput} mkey=${"met|" + key}
        get=${() => anaTyped[key]} set=${x => { anaTyped[key] = x; }} onGood=${() => renderRight()}
        cls="pt" data-anagot=${key} type="text" inputMode="decimal" disabled=${busy}/>` : null}</td>
      <td class=${errOk === null ? undefined : errOk ? "ok" : "bad"} data-anaerr=${key}>${errOk === null ? "" : (errOk ? "✅ " : "❌ ") + anaErrText(meas, v, c.fs)}</td>
      <td class=${afterPct === null ? undefined : afterOk ? "ok" : "bad"} data-anaerraft=${key}>${afterPct === null ? "" : (afterOk ? "✅ " : "❌ ") + anaPctText(afterPct)}</td>
      <td><button class=${active ? "act on" : "act"} data-anaset=${key} data-active=${active ? "1" : undefined}
        title=${!ao && !anaAiOn("cal") ? T("ana.cal_need_read") : undefined}
        disabled=${v === null || busy || (ao ? libRunning() && !rdLive("aout") : !anaAiOn("cal"))}
        onClick=${() => (active ? anaCalCancel(it) : anaCalSet(it, i, v))}>${act}</button></td>
    </tr>`;
  };
  return html`<div class="anachan" data-anachan=${it.id}>
    <div class="row"><b>${anaChannel(it)}</b></div>
    <div class="hint">${anaRangeName(c.range) + " (" + c.unit + ")"}</div>
    <table class="gtab anapts"><tbody>
      <tr>${[T("ana.col.pt", { u }), T(ao ? "ana.col.measured_ao" : "ana.col.measured_ai"), T("ana.col.err_before"), T("ana.col.err_after"), act]
        .map(h => html`<th>${h}</th>`)}</tr>
      ${pts.map(row)}
    </tbody></table>
    ${res && res.fit && res.fit.known && beforeMax !== null ? html`<div class="sub" data-anaerrsum=${it.id}>${
      T("ana.err_summary", { before: anaMagText(beforeMax), after: anaMagText(res.fit.residual_pct_fs) })}</div>` : null}
    <div class="anafit">
      <button data-anafit=${it.id} disabled=${busy} onClick=${() => anaFit(it)}>${T("ana.fit")}</button>${Help(T("ana.fit_method"))}
      ${res && res.fit && res.fit.known ? html`<b class="calkb">${
        T("ui.fitBox.final", { k: res.fit.fit.gain.toFixed(5), b: res.fit.fit.offset.toFixed(4), unit: res.fit.unit })}</b>` : null}
    </div>
    ${res && res.note ? html`<div class=${"msg" + (res.bad ? " bad" : "")}>${res.note}</div>` : null}
    ${res && res.fit && !res.fit.known ? html`<div class="msg bad">${T("ana.fit_failed", { why: res.fit.why || "" })}</div>` : null}
    ${res && res.fit && res.fit.refuse ? html`<div class="msg bad" data-ana-refuse="1">${res.fit.refuse}</div>` : null}
    <${AnaButtons} it=${it}/>
    <${AnaCalLines} it=${it}/>
  </div>`;
}

// The calibration table's per-point reference, AI and AO alike.
const CAL_REF_TOL_PCT = ANA_TOL_PCT;

function anaErrText(got, want, fs) {
  return anaPctText((got - want) / fs * 100);
}

// A signed percentage, two decimals, for a per-point error cell.
function anaPctText(pct) { return (pct >= 0 ? "+" : "") + pct.toFixed(2) + " %"; }
// A magnitude percentage, for the largest-error summary line.
function anaMagText(pct) { return Math.abs(pct).toFixed(2) + " %"; }

// AI 记录该点: the person has set the source to this point; the running
// reading is averaged. AO 输出该点: the board outputs the point's nominal,
// the person reads the meter; pressing another releases it.
async function anaCalSet(it, i, v) {
  if (memoBlocked()) { return; }
  const n = it.channel, key = it.id + "|" + i;
  if (it.port === "aout") { anaActive["cal" + n] = key; }
  anaCardBusy = key; renderRight();
  try {
    const rows = anaCalRow[it.id] = anaCalRow[it.id] || [];
    if (it.port === "ain") {
      const raw = await aicalSampleRaw(n, ANA_FRAMES);
      if (raw === null) { anaRes[it.id] = { note: T("ana.no_frames"), bad: true }; return; }
      rows[i] = { raw };
    } else {
      if (rdLive("aout")) { await rdEnd("aout"); }
      const c = anaInfo(it), mv = anaAoMV(v, c);
      // One session carries both channels, the other one at 0 until its own
      // point is pressed: starting a session for one channel alone would drop
      // the other (decision 209).
      if (!(reads.aout && (anaAoOn[1] || anaAoOn[2]))) {
        await run("pt.start aout ch=1,2 mv=" + [1, 2].map(ch => ch + ":" + (ch === n ? mv : 0)).join(",") + " period=500");
      }
      anaAoOn[n] = true;
      await run("pt.set aout mv=" + n + ":" + mv);
      await waitForNewFrames("aout", 2, 5000);
      const f = (reads.aout || {}).fields || {};
      rows[i] = { want: anaAoWant(f, n, c) };
    }
    rdTouch();
    delete anaRes[it.id];
  } finally {
    anaCardBusy = "";
    renderRight();
  }
}
let anaAoOn = {};   // AO channel -> the card has a point in effect on it

// A point's value was changed and left: the table redraws, and a point that is
// being output goes out again at the new value (decision 209).
function anaPtChanged(it, i, x) {
  const v = Number(x);
  if (it.port === "aout" && anaActive["cal" + it.channel] === it.id + "|" + i && x !== "" && isFinite(v)) {
    anaCalSet(it, i, v);
    return;
  }
  renderRight();
}

// AO: the point in effect pressed again goes back to 0 (decision 151).
async function anaCalCancel(it) {
  anaCardBusy = it.id; renderRight();
  try { await anaAoOff(it.channel); } finally { anaCardBusy = ""; renderRight(); }
}

async function anaAoOff(n) {
  if (!anaAoOn[n]) { return; }
  await run("pt.set aout mv=" + n + ":0");
  anaAoOn[n] = false;
  anaActive["cal" + n] = "";
  // The session ends with its last channel.
  if (!anaAoOn[1] && !anaAoOn[2]) { await run("pt.stop aout"); }
}

// The points the fit gets: AI the reading as nominal and the point as the
// instrument; AO the frame's nominal and the meter (PORTTOOL-FLOW.md C.3.6).
function anaFitPointsOf(it) {
  const pts = anaPtsOf(it), rows = anaCalRow[it.id] || [], out = [];
  pts.forEach((v, i) => {
    const r = rows[i];
    if (v === null || !r) { return; }
    if (it.port === "ain" && typeof r.raw === "number") { out.push({ set: v, raw: r.raw, want: null, got: v, row: i }); }
    if (it.port === "aout") {
      const t = Number(r.got !== undefined ? r.got : anaTyped[it.id + "|" + i]);
      if (typeof r.want === "number" && isFinite(t) && String(r.got ?? anaTyped[it.id + "|" + i] ?? "") !== "") {
        out.push({ set: v, raw: null, want: r.want, got: t, row: i });
      }
    }
  });
  return out;
}

// The residual the server returned for each point, keyed by table row, so the
// row can show its error after correction (decision 211). The arithmetic is
// ptcal's; the panel only places it (/api/analog/fit points[].residual).
function anaResByRow(points, fit) {
  const out = {};
  const fp = fit && fit.points;
  if (!fp) { return out; }
  points.forEach((p, j) => { if (fp[j] && typeof fp[j].residual === "number") { out[p.row] = fp[j].residual; } });
  return out;
}

async function anaFit(it) {
  const points = anaFitPointsOf(it);
  if (it.port === "aout") { await anaAoOff(it.channel); }
  if (points.length < 3) { anaRes[it.id] = { note: T("ana.fit_need"), bad: true }; renderRight(); return; }
  const f = await api("/api/analog/fit", { channel: anaChannel(it), points });
  anaRes[it.id] = { rows: points, fit: f, points, resByRow: anaResByRow(points, f) };
  anaBtn = {};
  renderRight();
}

/* ---------------- 2 实测 ---------------- */

// Both channels are judged, no ticks (decision 151); AI's only after its 实测
// block read, the calibration block's reading records nothing.
function anaTickedOf(port) {
  const all = [1, 2].filter(ch => anaReadOf(port, ch));
  return { "": port === "aout" || anaAiBlock === "meas" ? all : [] };
}

const anaAiOn = block => !!rdLive("ain") && anaAiBlock === block;

// 开始 / 停止 of one AI block; starting one ends the other first.
function AnaReadBtn({ block }) {
  const on = anaAiOn(block);
  return html`<button class=${on ? "stop" : "primary"} data-anaread=${block}
    disabled=${rdBusy || !!rdStarting || libPageBusy || !!anaCardBusy || !state.connected || (libRunning() && !rdLive("ain"))}
    onClick=${() => rdOnce("ain", () => anaRead(block))}>${T(on ? "ana.blk_stop" : "ana.blk_start")}</button>`;
}

async function anaRead(block) {
  if (rdLive("ain")) {
    const mine = anaAiBlock === block;
    rdBusy = true; renderRight();
    try { await rdEnd("ain"); } finally { rdBusy = false; renderRight(); }
    if (mine) { return; }
  }
  if (memoBlocked()) { return; }
  anaAiBlock = block;
  rdRead("ain");
}

// Said in an AI block while its reading is not running.
function AnaReadNote({ block }) {
  if (anaAiOn(block) || (rdStarting && anaAiBlock === block)) { return null; }
  const why = anaAiBlock === block ? rdReadWhy : "";
  return html`<div class="hint" data-rdnote=${"ain|" + block} data-calneedread=${block === "cal" ? "1" : undefined}>${
    why ? T("rd.read_failed", { why }) : T(block === "cal" ? "ana.cal_need_read" : "ana.meas_idle")}</div>`;
}

// The board's k, b the session read at its start (decision 151).
function anaKbText(a, lv) {
  if (!lv || !a || a.ch === undefined) { return "-"; }
  if (typeof a.k === "number" && typeof a.b === "number") { return "k=" + a.k.toFixed(5) + "  b=" + a.b.toFixed(4); }
  return T("ana.kb_none");
}

// What the person typed, sent to a session as it opens (rdvisit.js): AI the
// targets, AO the meter readings.
function anaRefs(port) {
  const out = [];
  for (const ch of [1, 2]) {
    const it = anaReadOf(port, ch);
    if (!it) { continue; }
    const v = port === "ain" ? anaTarget[it.id] : (anaMeas[it.id] || {}).actual;
    if (v !== undefined && v !== "") { out.push({ block: "", ch, value: v }); }
  }
  return out;
}

function AnaMeasBlock({ p, chans, info }) {
  // The AI session belongs to this block only while it reads for it.
  const lv = p === "ain" && !anaAiOn("meas") ? null : rdLive(p);
  const tol = liveTol(p, 1);
  const devHead = tol === undefined ? T("ana.col.dev_pct") : T("ana.col.dev_lim", { tol });
  const heads = p === "ain"
    ? [T("ana.col.ch"), T("ana.col.kb"), T("lib.live.col.raw_ai"), T("ana.col.conv"), T("ana.col.target_ai"), devHead, T("lib.live.col.match")]
    : [T("ana.col.ch"), T("ana.col.kb"), T("ana.col.target"), T("ana.col.board_out"), T("ana.col.actual"), devHead, T("lib.live.col.match")];
  const notes = [];
  for (const a of (lv && lv.analog) || []) {
    if (!a.unit) { notes.push(html`<div class="hint">${T("lib.live.no_range")}</div>`); break; }
    if (!a.calibrated) { notes.push(html`<div class="hint">${T("lib.live.not_cal", { ch: (p === "ain" ? "AI" : "AO") + a.ch })}</div>`); }
  }
  // The last round's per-channel results, once the session has ended.
  const st = rdState(p), sit = (catalog.items || []).find(x => x.id === RD_SESSION[p].id);
  return html`<div class="anablk" data-anablk="meas">
    <div class="khead"><b>${"2  " + T("ana.blk.meas")}</b>${Help(T(p === "ain" ? "ana.meas_hint_ai" : "ana.meas_hint_ao"))}${p === "aout" ? html`<${AnaOutBtn}/>` : html`<${AnaReadBtn} block="meas"/>`}<span class="sp"></span></div>
    ${p === "ain" ? html`<${AnaReadNote} block="meas"/>` : null}
    ${lv ? html`<div class="hint" data-frames=${String(lv.frames)}>${T("lib.live.frames", { n: lv.frames })}</div>` : null}
    <table class="gtab anameas"><tbody>
      <tr>${heads.map(h => html`<th>${h}</th>`)}</tr>
      ${chans.map(ch => anaReadOf(p, ch) ? html`<${AnaMeasRow} key=${ch} it=${anaReadOf(p, ch)} lv=${lv}/>` : null)}
    </tbody></table>
    ${p === "ain" && anaVref && anaVref.chosen === "ext" ? html`<div class="hint vrefbad" data-convext="1">${T("ana.conv_ext")}</div>` : null}
    ${p === "ain" ? html`<${AnaNoise} chans=${chans} info=${info}/>` : null}
    ${notes}
    ${st && !st.running && sit && (st.chans || []).length
      ? html`<div class="anares" data-item=${sit.id}><${LibPill} it=${sit}/></div>` : null}
  </div>`;
}

function AnaMeasRow({ it, lv }) {
  const c = anaInfo(it), u = c ? c.unit : "";
  const ch = it.channel, ao = it.port === "aout";
  const a = ((lv && lv.analog) || []).find(x => x.ch === ch) || {};
  const r = ((lv && lv.ref) || []).find(x => x.ch === ch);
  const def = anaParse(anaDefaultPoints(it))[0];
  // Typed any time; a good value goes out at once (decision 151): AI's is the
  // reference the reading is judged against, AO's is output again.
  const sendTarget = x => {
    if (!ao) { rdRef("ain", "", ch, x); return; }
    if (rdLive("aout") && x !== "") { anaOutOne(ch); }
  };
  const target = html`<td><${MemoInput} mkey=${"tgt|" + it.id} get=${() => anaTarget[it.id]} set=${x => { anaTarget[it.id] = x; }}
    live=${true} onGood=${sendTarget} cls="pt" type="text" inputMode="decimal" data-anatarget=${it.id}
    placeholder=${def !== undefined ? String(def) : undefined}/><span class="hint">${" " + u}</span></td>`;
  const num = (x, d) => (typeof x === "number" ? x.toFixed(d) : null);
  const dp = a.unit === "mV" ? 0 : 3;
  // The value by the nominal formula (before the board's k, b); the board's own
  // value already carries k, b (decision 211). No calibration: say so, do not
  // repeat the nominal value.
  const nominal = c && typeof a.raw === "number" ? (ao ? rngAONominal(a.raw, rngSpec(c)) : anaNominal(a.raw, c)) : null;
  const calCell = cls => html`<div data-cal=${String(ch)}>${
    !a.calibrated ? T("ana.conv.nocal")
      : typeof a.value === "number" ? T("ana.conv.cal", { v: num(a.value, dp) + " " + a.unit }) : T("lib.live.no_conv")}</div>`;
  let mid;
  if (!ao) {
    const raw = (num(a.raw, 0) ?? "-") + " / " + (a.pin_mv !== undefined && a.pin_mv !== null ? a.pin_mv + " mV" : "-");
    mid = [html`<td class="mono">${lv ? raw : "-"}</td>`,
      html`<td class=${anaVref && anaVref.chosen === "ext" ? "mono vrefbad" : "mono"} data-anaconv=${String(ch)}>${!lv ? "-" : html`
        <div data-nom=${String(ch)}>${nominal !== null ? T("ana.conv.nom", { v: num(nominal, dp) + " " + a.unit }) : T("lib.live.no_conv")}</div>
        ${calCell()}`}</td>`,
      target];
  } else {
    mid = [target, html`<td class="mono" data-aoval=${String(ch)}>${!lv || typeof a.raw !== "number" ? "-" : html`
        <div data-nom=${String(ch)}>${a.raw + " mV → " + (nominal !== null ? num(nominal, dp) + " " + a.unit : "-")}</div>
        ${calCell()}`}</td>`,
      html`<td><${MemoInput} mkey=${"act|" + it.id} get=${() => (anaMeas[it.id] || {}).actual}
        set=${x => { (anaMeas[it.id] = anaMeas[it.id] || {}).actual = x; }} live=${true}
        onGood=${x => rdRef("aout", "", ch, x)} cls="pt" type="text" inputMode="decimal" data-anaactual=${it.id}/></td>`];
  }
  const ok = r && (r.pass === true || r.pass === false) ? r.pass : null;
  return html`<tr data-item=${it.id}>
    <td class="mono">${anaChannel(it)}</td>
    <td class="mono" data-anakb=${String(ch)}>${anaKbText(a, lv)}</td>
    ${mid}
    <td class="mono">${r && typeof r.dev === "number" ? (r.dev >= 0 ? "+" : "") + r.dev.toFixed(2) + " % FS" : "-"}</td>
    <td class=${ok === null ? "mono" : ok ? "mono ok" : "mono bad"} data-cmp=${String(ch)} data-pass=${ok === null ? "" : ok ? "1" : "0"}>${
      ok === null ? "-" : ok ? "✅" : "❌"}</td>
  </tr>`;
}

// AO 实测 开始 / 停止: both channels at their own targets (decisions 137, 138).
function AnaOutBtn() {
  const on = !!rdLive("aout");
  return html`<button class=${on ? "stop" : "primary"} data-rdout="aout"
    disabled=${rdBusy || libPageBusy || (!!anaCardBusy && anaCardBusy !== "out") || (libRunning() && !on)}
    onClick=${() => rdOnce("aout", anaOut)}>${T(on ? "ana.blk_stop" : "ana.blk_start")}</button>`;
}

async function anaOut() {
  if (rdLive("aout")) { await rdEnd("aout"); renderRight(); return; }
  if (memoBlocked()) { return; }
  const chs = [1, 2].filter(ch => anaReadOf("aout", ch));
  for (const ch of chs) {
    const t = anaTarget[(anaReadOf("aout", ch) || {}).id];
    if (t === undefined || t === "" || !isFinite(Number(t))) { showMessage(T("ana.need_target", { ch: "AO" + ch }), true); return; }
  }
  anaCardBusy = "out"; renderRight();
  try {
    await anaAoOff(1); await anaAoOff(2);
    const why = await rdStart("aout");
    if (why) { showMessage(why, true); return; }
    for (const ch of chs) { await anaOutOne(ch, true); }
  } finally {
    anaCardBusy = "";
    libRefresh();
  }
}

// One AO channel to its typed target on the running session.
async function anaOutOne(ch, quiet) {
  const j = await api("/api/lib/live", { id: "aout.manual", op: "ao", ch, ma: Number(anaTarget[anaReadOf("aout", ch).id]) });
  if (j.error) { showMessage(j.error, true); }
  if (!quiet) { libRefresh(); }
}

/* ---------------- 噪声统计 (decision 158) ---------------- */

let anaNoise = { 1: [], 2: [] };   // AI channel -> [{raw, pin}] of the last frames 实测 read
let anaNoiseN = 100;               // how many frames are kept
let anaNoiseText = "100";          // the frame count as typed

function anaNoiseClear() { anaNoise = { 1: [], 2: [] }; }

// Every AI frame while 实测 reads (conn.js). Pin mV on the frame's measured
// VREF+, the nominal one when the frame says it was not measured.
function anaNoiseFrame(d) {
  if (!anaAiOn("meas") || !anaState || !anaState.adc_max) { return; }
  const f = d.fields || {};
  const vref = f.ok === "1" && Number(f.vdda) > 0 ? Number(f.vdda) : anaState.vref_nominal_mv;
  for (const ch of [1, 2]) {
    const v = String(f["ch" + ch] || "");
    const raw = Number(v.split("/")[0]);
    if (!v.includes("/") || !isFinite(raw)) { continue; }
    const a = anaNoise[ch];
    a.push({ raw, pin: raw * vref / anaState.adc_max });
    if (a.length > anaNoiseN) { a.splice(0, a.length - anaNoiseN); }
  }
}

// Min, max, peak-to-peak and the sample standard deviation.
function anaNoiseStats(xs) {
  const n = xs.length;
  if (!n) { return null; }
  const lo = Math.min(...xs), hi = Math.max(...xs), mean = xs.reduce((a, x) => a + x, 0) / n;
  const sd = n > 1 ? Math.sqrt(xs.reduce((a, x) => a + (x - mean) * (x - mean), 0) / (n - 1)) : 0;
  return { lo, hi, pp: hi - lo, sd };
}

function AnaNoise({ chans, info }) {
  const typed = e => {
    anaNoiseText = e.currentTarget.value;
    const n = Number(anaNoiseText);
    if (!Number.isInteger(n) || n < 2) { return; }
    anaNoiseN = n;
    for (const ch of [1, 2]) { const a = anaNoise[ch]; if (a.length > n) { a.splice(0, a.length - n); } }
  };
  const rows = [];
  for (const ch of chans) {
    const pts = anaNoise[ch] || [];
    for (const [what, key, d, sdd] of [["raw", "ana.noise.raw", 0, 2], ["pin", "ana.noise.pin", 3, 3]]) {
      const st = anaNoiseStats(pts.map(x => x[what]));
      const vals = st ? [st.lo.toFixed(d), st.hi.toFixed(d), st.pp.toFixed(d), st.sd.toFixed(sdd)] : ["-", "-", "-", "-"];
      rows.push(html`<tr data-noise=${ch + "|" + what}>
        <td class="mono">${what === "raw" ? "AI" + ch : ""}</td><td>${T(key)}</td><td class="mono">${String(pts.length)}</td>
        ${vals.map(v => html`<td class="mono">${v}</td>`)}</tr>`);
    }
  }
  return html`<div class="ananoise" data-ananoise="ain">
    <div class="row">
      <b>${T("ana.noise.title")}</b>${Help(T("ana.noise.hint"))}
      <label>${T("ana.noise.frames") + " "}<input type="number" min="2" step="1" data-ananoisen="ain" value=${anaNoiseText} onInput=${typed}/></label>
      <button data-ananoiseclear="ain" onClick=${() => { anaNoiseClear(); renderRight(); }}>${T("ana.noise.clear")}</button>
    </div>
    <table class="gtab ananoisetab"><tbody>
      <tr>${[T("ana.col.ch"), "", T("ana.noise.col.n"), T("ana.noise.col.min"), T("ana.noise.col.max"),
        T("ana.noise.col.pp"), T("ana.noise.col.sd")].map(h => html`<th>${h}</th>`)}</tr>
      ${rows}
    </tbody></table>
  </div>`;
}
