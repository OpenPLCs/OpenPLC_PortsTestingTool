"use strict";

// The reference board's settings page (decision 135, PORTTOOL-FLOW.md C.3.6
// 「标准机设置页」): analog, digital and other ports on top, one save bar, then
// the notes and what the settings leave the fixture tests able to test. The
// impact is worked out by the server from the unsaved settings
// (/api/refboard/check), the same function the full-test gate uses.
// A Preact window (decision 207): the status tick patches the page, an open dropdown stays open.

let refPage = null;    // {state, draft: {wiring, ranges}, msg, problems, impact}
let refCheckTimer = 0;
let refStatusTimer = 0;
let refTyped = {};     // data-ref key -> what is typed in a number / address cell, until it is left

const REF_ANALOG = ["AO1", "AO2", "AI1", "AI2"];
const REF_BAUDS = [9600, 19200, 38400, 57600, 115200, 230400];
const REF_CAN_BAUDS = [125000, 250000, 500000, 1000000];

function refDraftOf(st) {
  const ranges = {};
  for (const ch of REF_ANALOG) { ranges[ch] = ((st.ranges || {})[ch] || {}).range; }
  return { wiring: JSON.parse(JSON.stringify(st.wiring || {})), ranges };
}

async function openRefPage() {
  const st = await api("/api/refboard");
  if (st.error) { showMessage(st.error, true); return; }
  refPage = { state: st, draft: refDraftOf(st), msg: null, problems: [], impact: st.impact || [], status: null };
  refTyped = {};
  renderRefPage();
  clearInterval(refStatusTimer);
  refStatusTimer = setInterval(refStatusTick, 1000);
  refStatusTick();
}

function closeRefPage() {
  clearInterval(refStatusTimer);
  refPage = null;
  const box = document.getElementById("refpage");
  if (box) { pvRender(null, box); box.remove(); }
}

// Every change: work the problems and the impact out again, not saved.
function refChanged() {
  renderRefPage();
  clearTimeout(refCheckTimer);
  refCheckTimer = setTimeout(async () => {
    if (!refPage) { return; }
    const j = await api("/api/refboard/check", refPage.draft);
    if (!refPage || j.error) { return; }
    refPage.problems = j.problems || [];
    refPage.impact = j.impact || [];
    renderRefPage();
  }, 250);
}

function RefSelect({ opts, cur, on, k }) {
  return html`<select data-ref=${k} value=${cur === undefined || cur === null ? undefined : String(cur)} onChange=${e => { on(e.currentTarget.value); refChanged(); }}>${
    opts.map(([v, label]) => html`<option value=${String(v)}>${label}</option>`)}</select>`;
}

// A typed cell: kept as typed while it is being typed, applied when it is left.
function RefText({ cur, on, k, ...attrs }) {
  const shown = refTyped[k] !== undefined ? refTyped[k] : String(cur ?? "");
  return html`<input ...${attrs} data-ref=${k} value=${shown} onInput=${e => { refTyped[k] = e.currentTarget.value; }}
    onChange=${e => { delete refTyped[k]; on(e.currentTarget.value); refChanged(); }}/>`;
}
const RefNum = ({ cur, on, k, min }) => html`<${RefText} type="number" size="5" class="pt" min=${min !== undefined ? String(min) : undefined}
  cur=${cur} k=${k} on=${x => on(Number(x))}/>`;

const refPill = (cls, text, attrs) => html`<span class=${"pill " + cls} ...${attrs || {}}>${text}</span>`;

function renderRefPage() {
  if (!refPage) { return; }
  let box = document.getElementById("refpage");
  if (!box) { box = document.createElement("div"); box.id = "refpage"; document.body.appendChild(box); }
  pvRender(html`<${RefPage}/>`, box);
}

function RefPage() {
  const st = refPage.state, w = refPage.draft.wiring, p = w.params;
  return [
    html`<div class="rphead">
      <b>${T("refpg.title")}</b>
      <span class="tag">${"UID " + (st.uid || "-")}</span>
      <span class="tag">${(st.port || "") + (st.firmware ? " · " + st.firmware : "")}</span>
      <span class="sp"></span>
      <span class="hint">${T("refpg.by_uid")}</span>
      <button data-refclose="1" onClick=${closeRefPage}>${T("refpg.close")}</button>
    </div>`,
    html`<${RefAnalogCard} st=${st} w=${w} p=${p}/>`,
    html`<${RefDigitalCard} w=${w} p=${p}/>`,
    html`<${RefPortsCard} st=${st} p=${p}/>`,
    html`<${RefSaveBar}/>`,
    html`<${RefNotes}/>`,
    html`<${RefImpactCard}/>`,
  ];
}

const refHeads = keys => html`<tr>${keys.map(k => html`<th>${T(k)}</th>`)}</tr>`;

/* ---------------- 模拟量 ---------------- */

function RefAnalogCard({ st, w, p }) {
  const used = {};
  for (const ch of REF_ANALOG) { const to = w.analog[ch]; if (to) { used[to] = (used[to] || 0) + 1; } }
  const rows = [];
  for (const ch of REF_ANALOG) {
    const opts = (((st.ranges || {})[ch] || {}).options || []).map(r => [r, anaRangeName(r)]);
    const targets = ch.startsWith("AO") ? ["AI1", "AI2"] : ["AO1", "AO2"];
    const to = w.analog[ch] || "";
    const kb = ((st.cal || {}).ch || {})[ch], burnt = (st.burnt || {})[ch];
    // A click on the row opens this channel's range block below it (decision 136).
    const open = refPage.open === ch;
    const click = e => {
      if (e.target.closest("select,input,button")) { return; }
      refPage.open = open ? "" : ch;
      renderRefPage();
    };
    rows.push(html`<tr data-refana=${ch} class=${"rpopen" + (open ? " on" : "")} onClick=${click}>
      <td class="mono">${ch}</td>
      <td><${RefSelect} opts=${opts} cur=${refPage.draft.ranges[ch]} on=${v => { refPage.draft.ranges[ch] = v; }} k=${"range|" + ch}/></td>
      <td><${RefSelect} opts=${[["", T("refpg.none")]].concat(targets.map(t => [t, t]))} cur=${to} on=${v => { w.analog[ch] = v; }} k=${"to|" + ch}/></td>
      <td>${kb ? [html`<span class="mono">${"k = " + Number(kb.k).toFixed(4) + "  b = " + Number(kb.b).toFixed(4)}</span>`,
        burnt ? html`<div class="hint">${T("refpg.burnt_as", { r: anaRangeName(burnt) })}</div>` : null] : refPill("fail", T("refpg.no_cal"))}</td>
      <td>${refAnalogState(ch, to, used[to] > 1, kb, burnt)}</td>
    </tr>`);
    if (open) {
      rows.push(html`<tr data-refrange=${ch}><td colSpan="5"><${RngBlock} ch=${ch} c=${(st.ranges || {})[ch]}
        opts=${{ range: refPage.draft.ranges[ch], kb: kb || null, calRange: burnt || "", why: T("refpg.no_cal") }}/></td></tr>`);
    }
  }
  return html`<div class="rpcard">
    <h3>${T("refpg.analog")}</h3>
    <table class="gtab"><tbody>
      ${refHeads(["refpg.col.refch", "ana.range", "refpg.col.to_dut", "refpg.col.cal", "refpg.col.state"])}
      ${rows}
    </tbody></table>
    <div class="hint">${T("refpg.analog_same_kind")}</div>
    <div class="hint">${T("rng.ref_open")}</div>
    <div class="row rpparams">
      <label>${T("refpg.ai_period") + " "}<${RefNum} cur=${p.ai_period_ms} on=${v => { p.ai_period_ms = v; }} k="ai_period_ms" min=${1}/></label>
      <label>${T("refpg.ai_frames") + " "}<${RefNum} cur=${p.ai_frames} on=${v => { p.ai_frames = v; }} k="ai_frames" min=${1}/></label>
    </div>
  </div>`;
}

// One analog row's state, the first problem in the order PORTTOOL-FLOW.md
// C.3.6 「模拟量」 lists them; the calibration range compares the exact range
// (0-20 mA vs 4-20 mA differs).
function refAnalogState(ch, to, twice, kb, burnt) {
  const r = refPage.draft.ranges[ch], a = { "data-refstate": ch };
  if (!to) { return refPill("", T("refpg.unwired"), a); }
  if (twice) { return refPill("fail", T("refpg.twice", { ch: to }), a); }
  if (!kb) { return refPill("fail", T("refpg.no_cal"), a); }
  if (burnt && burnt !== r) { return refPill("fail", T("rng.kb_other_range", { r: anaRangeName(burnt) }), a); }
  return refPill("pass", T("refpg.matched"), a);
}

/* ---------------- 数字量 ---------------- */

function RefDigitalCard({ w, p }) {
  const relays = {};
  for (const side of ["do", "di"]) {
    for (let n = 1; n <= 8; n++) { const l = (w[side] || {})[n]; if (l && l.via) { relays[l.via] = (relays[l.via] || 0) + 1; } }
  }
  const rows = [];
  for (const side of ["do", "di"]) {
    const name = side === "do" ? "DO" : "DI", refName = side === "do" ? "DI" : "DO";
    const refUse = {};
    for (let n = 1; n <= 8; n++) { const l = w[side][n]; if (l && l.to) { refUse[l.to] = (refUse[l.to] || 0) + 1; } }
    for (let n = 1; n <= 8; n++) {
      const l = w[side][n] = w[side][n] || { via: 0, to: 0 };
      const via = [[0, T("refpg.direct")]].concat([1, 2, 3, 4, 5, 6].map(k => [k, T("refpg.relay", { n: k })]));
      const to = [[0, T("refpg.none")]].concat([1, 2, 3, 4, 5, 6, 7, 8].map(k => [k, refName + k]));
      const state = !l.to ? refPill("", T("refpg.unwired"))
        : refUse[l.to] > 1 ? refPill("fail", T("refpg.twice", { ch: refName + l.to }))
        : l.via && relays[l.via] > 1 ? refPill("fail", T("refpg.relay_twice", { n: l.via }))
        : refPill("pass", T("refpg.matched"));
      rows.push(html`<tr data-refdig=${name + n}>
        <td class="mono">${name + n + (side === "do" ? " →" : " ←")}</td>
        <td><${RefSelect} opts=${via} cur=${l.via} on=${v => { l.via = Number(v); }} k=${"via|" + name + n}/></td>
        <td><${RefSelect} opts=${to} cur=${l.to} on=${v => { l.to = Number(v); }} k=${"to|" + name + n}/></td>
        <td data-refnow=${name + n}>${refNowText(name, n, l)}</td>
        <td>${state}</td>
      </tr>`);
    }
  }
  const onDO = [1, 2, 3, 4, 5, 6].filter(k => Object.values(w.do).some(l => l.via === k));
  const miss = [1, 2, 3, 4, 5, 6].filter(k => !onDO.includes(k));
  return html`<div class="rpcard">
    <h3>${T("refpg.digital")}</h3>
    <table class="gtab"><tbody>
      ${refHeads(["refpg.col.dutch", "refpg.col.via", "refpg.col.to_ref", "refpg.col.now", "refpg.col.state"])}
      ${rows}
    </tbody></table>
    <div class=${miss.length ? "chk bad" : "chk"} data-refrelays="1">${
      miss.length ? T("refpg.relays_unchained", { list: miss.map(k => "RY" + k).join(T("shell.list_sep")) }) : T("refpg.relays_all")}</div>
    <div class="row rpparams">
      <label>${T("refpg.di_period") + " "}<${RefNum} cur=${p.di_period_ms} on=${v => { p.di_period_ms = v; }} k="di_period_ms" min=${50}/></label>
      <label>${T("refpg.di_settle") + " "}<${RefNum} cur=${p.di_settle_frames} on=${v => { p.di_settle_frames = v; }} k="di_settle_frames" min=${1}/></label>
      <label>${T("refpg.do_hold") + " "}<${RefNum} cur=${p.do_hold_ms} on=${v => { p.do_hold_ms = v; }} k="do_hold_ms" min=${0}/></label>
    </div>
  </div>`;
}

/* ---------------- 其余端口 ---------------- */

function RefPortsCard({ st, p }) {
  const now = (port, k) => ((st.ports || {})[port] || {})[k] || "—";
  const rows = [];
  const row = (port, param, value, cur, use, curAttrs) => rows.push(html`<tr>
    <td>${port}</td><td>${param}</td>
    ${typeof value === "string" ? html`<td class="hint">${value}</td>` : html`<td>${value}</td>`}
    <td class="mono" ...${curAttrs || {}}>${cur}</td><td class="hint">${use}</td></tr>`);
  row(T("refpg.p.board"), T("refpg.p.uid_fw"), (st.uid || "-") + " · " + (st.firmware || "-"), T("refpg.p.connected"), "—");
  // Refreshed every second (refStatusTick): the control line, the network link, the CAN bus.
  for (const [k, port, param] of [["ctrl", "RS232", "refpg.p.ctrl"], ["eth", T("refpg.p.eth"), "refpg.p.link"], ["can", "CAN", "refpg.p.bus"]]) {
    row(port, T(param), T("refpg.p.not_set"), refStatText(k), "—", { "data-refstat": k });
  }
  row("RS232", T("refpg.p.baud"), html`<${RefSelect} opts=${REF_BAUDS.map(b => [b, String(b)])} cur=${p.rs232_baud}
    on=${v => { p.rs232_baud = Number(v); }} k="rs232_baud"/>`, now("rs232", "baud"), T("refpg.use.rs232"));
  row(T("refpg.p.eth"), T("refpg.p.ip"), html`<${RefText} cur=${p.eth_ip === "dhcp" ? "" : p.eth_ip} placeholder="DHCP" size="14" k="eth_ip"
    on=${x => { p.eth_ip = x.trim() === "" ? "dhcp" : x.trim(); }}/>`, now("eth", "ip"), T("refpg.use.none"));
  row(T("refpg.p.eth"), T("refpg.p.mask_gw"), T("refpg.p.mask_gw_fixed"), "—", T("refpg.use.none"));
  row("CAN", T("refpg.p.baud"), html`<${RefSelect} opts=${REF_CAN_BAUDS.map(b => [b, b / 1000 + " kbit/s"])} cur=${p.can_baud}
    on=${v => { p.can_baud = Number(v); }} k="can_baud"/>`, now("can", "baud"), T("refpg.use.can"));
  row("CAN", T("refpg.p.can_id"), T("refpg.p.can_id_fixed"), "0x123", T("refpg.use.can"));
  row("RS485", T("refpg.p.baud"), html`<${RefSelect} opts=${REF_BAUDS.map(b => [b, String(b)])} cur=${p.rs485_baud}
    on=${v => { p.rs485_baud = Number(v); }} k="rs485_baud"/>`, now("rs485", "baud"), T("refpg.use.none"));
  row("RS485", T("refpg.p.period"), html`<${RefNum} cur=${p.rs485_period_ms} on=${v => { p.rs485_period_ms = v; }} k="rs485_period_ms" min=${1}/>`,
    now("rs485", "period"), T("refpg.use.none"));
  row(T("refpg.p.temp"), "—", T("refpg.p.not_set"), refTempText(), T("refpg.use.none"), { "data-reftemp": "1" });
  row(T("refpg.p.others"), "—", T("refpg.p.not_set"), T("refpg.p.not_used"), T("refpg.use.none"));
  return html`<div class="rpcard">
    <h3>${T("refpg.ports")}</h3>
    <table class="gtab"><tbody>
      ${refHeads(["refpg.col.port", "refpg.col.param", "refpg.col.value", "refpg.col.now", "refpg.col.in_test"])}
      ${rows}
    </tbody></table>
  </div>`;
}

/* ---------------- 保存、注意事项、影响 ---------------- */

function RefSaveBar() {
  const save = async () => {
    const j = await api("/api/refboard", refPage.draft);
    if (j.error && !j.uid) { refPage.msg = ["fail", j.error]; renderRefPage(); return; }
    refPage.state = j.error ? refPage.state : j;
    refPage.problems = j.problems || [];
    refPage.msg = j.error ? ["fail", j.error] : ["pass", T("refpg.saved")];
    if (!j.error) { refPage.draft = refDraftOf(j); refPage.impact = j.impact || []; await loadStageCfgs(); }
    renderRefPage();
  };
  const back = () => { refPage.draft = refDraftOf(refPage.state); refPage.msg = null; refTyped = {}; refChanged(); };
  return html`<div class="rpsave">
    <button class="primary" data-refsave="1" onClick=${save}>${T("refpg.save")}</button>
    <button data-refrestore="1" onClick=${back}>${T("refpg.restore")}</button>
    ${refPage.msg ? refPill(refPage.msg[0], refPage.msg[1], { "data-refmsg": refPage.msg[0] }) : null}
    <span class="sp"></span>
    <span class="hint">${T("refpg.save_all")}</span>
    ${(refPage.problems || []).map(p => html`<div class="chk bad" data-refproblem="1">${p}</div>`)}
  </div>`;
}

function RefNotes() {
  return html`<div class="rpcard">
    <h3>${T("refpg.notes")}</h3>
    <ul>${["refpg.note.only_fixture", "refpg.note.digital", "refpg.note.analog", "refpg.note.cal", "refpg.note.gnd", "refpg.note.refuse"]
      .map(k => html`<li>${T(k)}</li>`)}</ul>
  </div>`;
}

function RefImpactCard() {
  return html`<div class="rpcard">
    <h3>${T("refpg.impact")}</h3>
    <table class="gtab" data-refimpact="1"><tbody>
      ${refHeads(["refpg.col.item", "refpg.col.by", "refpg.col.can"])}
      ${(refPage.impact || []).map(r => html`<tr data-impact=${r.item + "|" + r.ch}>
        <td>${r.name + " · " + r.ch}</td>
        <td class="mono">${r.ref ? r.ch + " ← " + r.ref : "—"}</td>
        <td>${refPill(r.ok ? "pass" : "fail", r.ok ? T("refpg.can") : r.why)}</td>
      </tr>`)}
    </tbody></table>
  </div>`;
}

/* ---------------- 状态，每秒 ---------------- */

// Every second while the page is open and nothing else runs: the reference
// DI levels and temperatures (/api/refboard/status), patched into the page.
async function refStatusTick() {
  if (!refPage) { return; }
  const j = await api("/api/refboard/status");
  if (!refPage) { return; }
  refPage.status = j;
  renderRefPage();
}

const refStatus = () => (refPage && refPage.status) || {};

function refNowText(name, n, l) {
  const st = refStatus();
  if (st.busy) { return T("refpg.busy"); }
  if (name === "DI") { return T("refpg.do_idle"); }   // the reference DOs are not driven here
  return l.to && st.din ? T(st.din[l.to - 1] ? "lib.live.level.hi" : "lib.live.level.lo") : "—";
}

function refStatText(k) {
  const st = refStatus();
  if (st.busy) { return T("refpg.busy"); }
  if (k === "ctrl") { return T(st.ctrl ? "refpg.s.ctrl_ok" : "refpg.s.ctrl_bad"); }
  if (k === "eth") {
    return !st.eth ? "—" : st.eth.link === "1"
      ? T("refpg.s.link_up", { speed: st.eth.speed || "?", duplex: T(st.eth.fd === "1" ? "refpg.s.full" : "refpg.s.half") }) : T("refpg.s.link_down");
  }
  return !st.can ? "—" : T("refpg.s.can", { tec: st.can.tec || "0", rec: st.can.rec || "0", lec: st.can.lec || "-", bus: st.can.bus || "-" });
}

function refTempText() {
  const st = refStatus();
  if (st.busy) { return T("refpg.busy"); }
  return (st.temp || []).map((v, i) => T("lib.chan.temp", { n: i + 1 }) + " " + (v ? v + " °C" : "—")).join(T("shell.list_sep")) || "—";
}
