"use strict";

// The KNX analyser window (decision 151 #8, PORTTOOL-FLOW.md C.3.6 "KNX 分析"):
// the same shell as the CAN window (canwin.js), with KNX content. Also the
// connection block's KNX USB interface row (C.3.6 "连接区").

const KNXWIN_MATCH = { wait: "canwin.match.wait", ok: "canwin.match.ok", bad: "canwin.match.bad",
  missing: "knxwin.match.missing", unsent: "knxwin.match.unsent", self: "knxwin.match.self" };
const KNXWIN_BUS = { ok: "knxwin.bus.ok", dead: "knxwin.bus.dead", odd: "knxwin.bus.odd" };
const KNXWIN_WHY = { sim: "knxwin.why.sim", unsupported: "knxwin.why.unsupported", none: "knxwin.why.none",
  pick: "knxwin.why.pick", open: "knxwin.why.open", lost: "knxwin.why.lost" };
const KNXWIN_APCI = { write: "knxwin.apci.write", read: "knxwin.apci.read", response: "knxwin.apci.response" };
const KNXWIN_CRC = { raw: "knxwin.crc.raw", inv: "knxwin.crc.inv", bad: "knxwin.crc.bad" };

// f: each side's send form as typed (31/7/255 is the quiet corner of the
// address space, as the board's own default); v: the live state the table
// shows, held while paused.
let knxWin = { id: null, st: null, shown: false, paused: false, filter: "", wasRunning: false, v: null,
  f: { board: { ga: "31/7/255", value: "1", src: "", every: "", count: "" },
       pc: { ga: "31/7/255", value: "1", every: "", count: "" } } };

const KNXWIN_CFG = { win: knxWin, id: "knxwin", p: "kw", title: "knxwin.title", hint: "knxwin.hint",
  filter: "knxwin.filter", endTip: "anawin.tip.end_knx", stop: "knx_stop", clear: "knx_clear", draw: f => knxWinDraw(f) };

// The page's check of one KNX send (decision 171): "" when fine. The
// addresses are checked by the server.
function knxWinCheck(value, every, count) {
  const n = Number(value.trim());
  if (value.trim() === "" || !Number.isInteger(n) || n < 0 || n > 63) { return T("anawin.err.value"); }
  return anaWinCheckRepeat(every, count, 100);
}

function KnxForm({ side, s, off }) {
  const f = knxWin.f[side];
  const act = body => anaWinAct(knxWin, knxWinDraw, body);
  const field = (name, label, size, ph) => html`<label>${T(label) + " "}<input data-kw=${name} size=${size} placeholder=${ph}
    disabled=${off} value=${f[name]} onInput=${e => { f[name] = e.currentTarget.value; }}/></label>`;
  const send = () => anaWinSend(knxWin, knxWinDraw, act, knxWinCheck(f.value, f.every, f.count),
    { op: "knx_send", side, ga: f.ga, value: f.value, src: side === "board" ? f.src : "",
      every: Number(f.every) || 0, count: Number(f.count) || 1 });
  // No stop of its own: 停止发包 at the top stops both sides.
  return html`<div class="cwform" data-kwside=${side}>
    <b>${T(side === "board" ? "knxwin.send.board" : "knxwin.send.pc")}</b>
    ${field("ga", "knxwin.f.ga", 9)}${field("value", "knxwin.f.value", 3)}
    ${side === "board" ? field("src", "knxwin.f.src", 10, "15.15.250") : null}
    ${field("every", "knxwin.f.every", 6)}${field("count", "canwin.f.count", 5)}
    <button class="primary" data-kwsend=${side} disabled=${off} onClick=${send}>${T("canwin.send")}</button>
    <div class="hint" data-kwrepeat=${side}>${s.every ? T("knxwin.repeating", { every: s.every, left: s.left }) : ""}</div>
  </div>`;
}

// Called by libLive for the knx.live card on every redraw.
const KnxWinCard = ({ it, st }) => html`<${AnaWinCard} win=${knxWin} kind="knx" summary=${a => T("knxwin.summary", a)} draw=${knxWinDraw} it=${it} st=${st}/>`;

function KnxTable({ v }) {
  const want = knxWin.filter;
  const rows = (v.rows || []).filter(r => !want || (r.dst || "").startsWith(want));
  return [
    rows.length ? null : html`<div class="hint">${T("knxwin.none")}</div>`,
    html`<table class="quad live cw"><tbody>
      <tr>${["canwin.col.time", "canwin.col.who", "canwin.col.dir", "knxwin.col.src", "knxwin.col.dst",
        "knxwin.col.type", "knxwin.col.value", "knxwin.col.crc", "canwin.col.match"].map(h => html`<th>${T(h)}</th>`)}</tr>
      ${rows.slice().reverse().map(r => {
        let m = r.match ? T(KNXWIN_MATCH[r.match] || "canwin.match.wait", { got: r.got || "-" }) : "";
        if (r.con) { m += (m ? "; " : "") + T(r.con === "ok" ? "knxwin.con.ok" : "knxwin.con.fail"); }
        const bad = (r.match && r.match !== "wait" && r.match !== "ok" && r.match !== "self") || r.con === "fail";
        return html`<tr data-kwrow=${r.side + "-" + r.dir} data-match=${r.match || ""}>
          <td class="mono">${(r.ms / 1000).toFixed(3)}</td>
          <td>${T(r.side === "board" ? "canwin.who.board" : "knxwin.who.pc")}</td>
          <td>${T(r.dir === "tx" ? "canwin.dir.tx" : "canwin.dir.rx")}</td>
          <td class="mono">${r.src || "-"}</td>
          <td class="mono">${r.dst || "-"}</td>
          <td>${r.dst ? T(KNXWIN_APCI[r.apci] || "knxwin.apci.other") : "-"}</td>
          <td class="mono">${r.value || "-"}</td>
          <td class=${r.crc === "bad" ? "bad" : undefined} title=${r.raw || undefined}>${r.crc ? T(KNXWIN_CRC[r.crc] || "knxwin.crc.bad") : ""}</td>
          <td class=${r.match === "ok" && !bad ? "ok" : bad ? "bad" : undefined}>${m}</td>
        </tr>`;
      })}
    </tbody></table>`,
    v.dropped ? html`<div class="hint">${T("knxwin.dropped", { n: v.dropped })}</div>` : null,
  ];
}

function knxWinDraw(force) {
  const w = anaWinHost("knxwin", knxWin);
  // st is null before the item's first run: an empty window that says why it cannot send.
  const st = knxWin.st || { live: {}, running: false };
  w.hidden = !knxWin.shown;
  if (w.hidden) { return; }
  const v = st.live.knx || {}, run = !!st.running;
  const b = v.board || {}, p = v.pc || {};
  w.dataset.running = run ? "1" : "0";
  // Paused: the table keeps the rows it had, the rest follows.
  if (!knxWin.paused || force || !knxWin.v) { knxWin.v = v; }
  const status = [
    html`<div class=${b.bus && b.bus !== "ok" ? "bad" : undefined}>${T("knxwin.board_status", {
      bus: T(KNXWIN_BUS[b.bus] || "knxwin.bus.unknown"), tx: b.tx || 0, rx: b.rx || 0,
      raw: b.crc_raw || 0, inv: b.crc_inv || 0, crcbad: b.crc_bad || 0, acks: b.acks || 0, other: b.ack_other || 0,
      partial: b.partial || 0, chars: b.bad_chars || 0, pulses: b.pulses || 0, dropped: b.dropped || 0,
      w: b.w_avg || 0, d: b.d_avg || 0 })}</div>`,
    p.open
      ? html`<div data-kwpc-why="">${T("knxwin.pc_status", { name: p.name || "-", emi: p.emi || "-", tx: p.tx || 0, rx: p.rx || 0,
          ok: p.con_ok || 0, fail: p.con_fail || 0 })}</div>`
      : html`<div class="bad" data-kwpc-why=${p.why || "none"}>${
          T("knxwin.pc_closed", { why: T(KNXWIN_WHY[p.why] || "knxwin.why.none") }) + (p.detail ? " (" + p.detail + ")" : "")}</div>`,
  ];
  const cfg = Object.assign({}, KNXWIN_CFG, { sum: T("knxwin.summary", { ok: v.matched || 0, miss: v.missing || 0, bad: v.bad || 0 }) });
  pvRender(html`<${AnaWinShell} cfg=${cfg} run=${run} status=${status}
    forms=${[html`<${KnxForm} side="board" s=${b} off=${!run}/>`, html`<${KnxForm} side="pc" s=${p} off=${!run || !p.open}/>`]}
    table=${html`<${KnxTable} v=${knxWin.v}/>`}/>`, w);
}

// ---- the connection block's KNX USB interface row ----

let knxUsbInfo = {};

async function knxUsbLoad(body) {
  try { knxUsbInfo = await api("/api/knxusb", body); } catch (e) { /* next refresh says so */ }
  refreshConnRows(true);
}

function knxConnRow() {
  const k = knxUsbInfo || {}, d = { key: "knxusb", label: "conn.knxusb", title: "conn.knxusb_d", vals: [] };
  const devs = k.devices || [];
  if (k.unsupported) { return Object.assign(d, { why: T("knxwin.why.unsupported") }); }
  if (devs.length && k.pick) {
    const i = devs.findIndex(x => x.path === k.pick);
    const label = (k.labels || [])[i] || k.pick;
    // A long name ends in an ellipsis; the whole of it is on its hover.
    d.vals.push(html`<span class="mono" title=${label} data-knxusb-pick=${k.pick}>${label}</span>`);
  }
  if (devs.length > 1 || (devs.length && !k.pick)) {
    const choices = devs.map((x, i) => ({ name: x.path, label: (k.labels || [])[i] || x.path }));
    d.vals.push(html`<${ConnSelect} k="knxusb" choices=${choices} preferred=${k.pick}/>`,
      html`<button onClick=${() => knxUsbLoad({ pick: connPick.knxusb && choices.some(o => o.name === connPick.knxusb) ? connPick.knxusb : (k.pick && choices.some(o => o.name === k.pick) ? k.pick : choices[0].name) })}>${T("conn.knxusb_use")}</button>`);
  }
  // Green once an interface is chosen; 重试 lists them again (decision 170).
  return Object.assign(d, { ok: !!k.pick && !k.error, why: k.error || (devs.length ? "" : T("conn.knxusb_none")),
    retry: () => knxUsbLoad({ rescan: true }) });
}

// After every script has run: the reply redraws through connzone.js, loaded later.
document.addEventListener("DOMContentLoaded", () => knxUsbLoad());
