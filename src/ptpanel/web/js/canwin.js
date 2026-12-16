"use strict";

// The CAN analyser window (decisions 111, 172, PORTTOOL-FLOW.md C.3.6 "CAN 分析"):
// the can.bus item's live state drawn in a window of its own, outside the
// cards. Closing the window does not stop the item.

const CANWIN_LEC = ["canwin.lec.0", "canwin.lec.1", "canwin.lec.2", "canwin.lec.3",
  "canwin.lec.4", "canwin.lec.5", "canwin.lec.6", "canwin.lec.7"];
const CANWIN_STATE = { active: "canwin.state.active", warning: "canwin.state.warning",
  passive: "canwin.state.passive", off: "canwin.state.off" };
const CANWIN_MATCH = { wait: "canwin.match.wait", ok: "canwin.match.ok", bad: "canwin.match.bad",
  missing: "canwin.match.missing", unsent: "canwin.match.unsent" };
const CANWIN_WAY = { "board-tx": "canwin.dir.board_to_pc", "pc-tx": "canwin.dir.pc_to_board",
  "board-rx": "canwin.row.board_rx", "pc-rx": "canwin.row.pc_rx" };
// The send result, by the sent frame's match state and who sent it.
const CANWIN_RES = { ok: { board: "canwin.res.ok_pc", pc: "canwin.res.ok_board" },
  missing: { board: "canwin.res.missing_pc", pc: "canwin.res.missing_board" },
  bad: { board: "canwin.res.bad_pc", pc: "canwin.res.bad_board" },
  unsent: { board: "canwin.res.unsent", pc: "canwin.res.unsent" } };
const CANWIN_BAUDS = [125000, 250000, 500000, 1000000];

// dir: who sends; last: the frame the last 发送 put out ({side, id, data, mark,
// lec: the board's last error seen since, as the board clears it on each read});
// bad: field -> why it was refused; ran: running at the last draw; f: the
// send form as typed; rep: 连续发 ticked.
let canWin = { id: null, st: null, shown: false, filter: "", wasRunning: false,
  dir: "board", last: null, bad: {}, ran: false, seq: 0,
  // The record (decision 245): which filter, one row per ID, the table held while paused.
  view: "all", merge: false, paused: false, v: null,
  f: { id: "123", data: "11 22 33", every: "500", count: "10" }, rep: false };

// A labelled field of the send form: label, input, tip, the red line under it.
function CanField({ name, label, tip, size, run }) {
  const why = canWin.bad[name] || "";
  return html`<div class="cwfld">
    <label>${T(label)}</label>
    <input class=${"mono" + (why ? " bad" : "")} data-cw=${name} size=${size} disabled=${!run}
      value=${canWin.f[name]} onInput=${e => { canWin.f[name] = e.currentTarget.value; canLiveUpdate(); }}/>
    ${tip ? html`<span class="cwtip">${T(tip)}</span>` : null}
    <span class="cwfe" data-cwerr=${name}>${why}</span>
  </div>`;
}

// canLiveUpdate: while the chosen direction repeats, an edit of the form goes
// to the running repeat a moment after the last keystroke - ID, data,
// interval, count - without stopping it (decision 231).
let canUpdTimer = null;
function canLiveUpdate() {
  const v = (canWin.st && canWin.st.live && canWin.st.live.can) || {};
  const mine = (canWin.dir === "board" ? v.board : v.pc) || {};
  if (!mine.every) { return; }
  clearTimeout(canUpdTimer);
  canUpdTimer = setTimeout(() => {
    const f = canWin.f, bad = canWinCheck(f.id, f.data, true, f.every, f.count);
    canWin.bad = bad;
    if (Object.keys(bad).length) { canWinDraw(); return; }
    if (canWin.last) {
      const hex = f.data.replace(/[\s,:]/g, "").toUpperCase();
      canWin.last.id = "0x" + parseInt(f.id.trim().replace(/^0x/i, ""), 16).toString(16).toUpperCase().padStart(3, "0");
      canWin.last.data = (hex.match(/../g) || []).join(" ");
    }
    canWinAct({ op: "can_update", side: canWin.dir, can_id: f.id, data: f.data, every: Number(f.every) || 0, count: Number(f.count) || 1 });
  }, 400);
}

function CanNode({ side, name, bad, children }) {
  return html`<div class=${"cwnode" + (bad ? " bad" : "")} data-cwnode=${side}>
    <div class="cwnt"><span class="cwdot"></span><span>${T(name)}</span></div>
    <div data-cwlines=${side}>${children}</div>
  </div>`;
}

function CanWin({ st, run }) {
  const v = (st.live && st.live.can) || {};   // no live part after the offline mode (decision 229)
  const b = v.board || {}, p = v.pc || {};
  // 开始 starts afresh; 暂停 ends the session - the board stops, the PC lets its
  // adapter go - and the table stays (decision 245, as the KNX window).
  const goRun = () => run ? canWinAct({ op: "end" }) : anaWinFresh(canWin, canWin.id || "can.bus", canWinDraw);
  const lec = canWinLec(b), bad = b.state === "off" || b.state === "passive" || !!lec;
  const repeating = !!(b.every || p.every), r = b.every ? b : p;
  const mine = canWin.dir === "board" ? b : p;
  // While the chosen direction repeats, the send button stops it (decision 172);
  // the session stays up and the other direction can still send.
  const go = () => (mine.every ? canWinAct({ op: "can_stop", side: canWin.dir })
    : canWinSend(canWin.f.id, canWin.f.data, canWin.rep, canWin.f.every, canWin.f.count));
  const why = anaWinWhy(canWin, run);
  // The bit rate the board has, unless the dropdown is being chosen.
  const baudBusy = document.activeElement && document.activeElement.id === "cwbaud";
  return [
    html`<div class="cwhead">
      <b>${T("canwin.title")}</b>
      <span class="cwerr" id="cwerr" hidden=${!why}>${why}</span><span class="cwsp"></span>
      <button class=${run ? "stop" : "primary"} id="cwstart" data-cwgo=${run ? "pause" : "start"} disabled=${!!canWin.starting} onClick=${goRun}>${T(run ? "knxwin.pause" : "knxwin.start")}</button>
      <button class="cwx" id="cwclose" title=${T("canwin.tip.close")} onClick=${canWinClose}>×</button>
    </div>`,
    // ① both ends, the bit rate between them
    html`<div class="cwsec">
      <h2>${T("canwin.sec.nodes")}</h2>
      <div class="cwnodes">
        <${CanNode} side="board" name=${"canwin.node.board"} bad=${bad}>
          <div>${T("canwin.node.counts", { tx: b.tx || 0, rx: b.rx || 0 })}</div>
          <div>${T("canwin.node.state", { state: T(CANWIN_STATE[b.state] || "canwin.state.unknown") })}</div>
          ${lec ? html`<div class="cwbadtxt">${T("canwin.node.lec", { lec })}</div>` : null}
          ${b.tec || b.rec || b.lost ? html`<div class="cwtip">${T("canwin.node.errs", { tec: b.tec || 0, rec: b.rec || 0, lost: b.lost || 0 })}</div>` : null}
        </${CanNode}>
        <div class="cwwire">
          <div class=${"cwline" + (bad ? " cut" : "")} id="cwline"></div>
          <select id="cwbaud" title=${T("anawin.tip.baud_set")} disabled=${!run} value=${!baudBusy && v.baud ? String(v.baud) : undefined}
            onChange=${e => { canWin.last = null; canWinAct({ op: "can_baud", baud: Number(e.currentTarget.value) }); }}>${
            CANWIN_BAUDS.map(x => html`<option value=${String(x)}>${x / 1000 + " kbit/s"}</option>`)}</select>${Help(T("canwin.baud_hint"))}
        </div>
        <${CanNode} side="pc" name=${"canwin.node.pc"}>
          <div>${T("canwin.node.counts", { tx: p.tx || 0, rx: p.rx || 0 })}</div>
          <div>${T("canwin.node.state", { state: p.bells ? T("canwin.node.bells", { n: p.bells }) : T("canwin.state.active") })}</div>
        </${CanNode}>
      </div>
    </div>`,
    // ② one send form, the direction first
    html`<div class="cwsec">
      <h2>${T("canwin.sec.send")}</h2>
      <div class="cwsend">
        <div class="cwfld">
          <label>${T("canwin.f.dir")}</label>
          <div class="cwseg">${[["board", "canwin.dir.board_to_pc"], ["pc", "canwin.dir.pc_to_board"]].map(([side, key]) => html`
            <button class=${canWin.dir === side ? "on" : undefined} data-cwdir=${side} disabled=${!run}
              onClick=${() => { canWin.dir = side; canWinDraw(); }}>${T(key)}</button>`)}</div>
        </div>
        <${CanField} name="id" label=${"canwin.f.id"} tip=${"canwin.f.id_tip"} size="6" run=${run}/>
        <${CanField} name="data" label=${"canwin.f.data"} tip=${"canwin.f.data_tip"} size="26" run=${run}/>
        <div class="cwfld"><label>${" "}</label>
          <button class="primary" id="cwsend" data-stop=${mine.every ? "1" : "0"} disabled=${!run} onClick=${go}>${
            T(mine.every ? "canwin.stop_rep" : "canwin.send")}</button></div>
      </div>
      <div class="cwrep">
        <label title=${mine.every ? T("canwin.rep.locked") : undefined}><input type="checkbox" id="cwrep" checked=${canWin.rep} disabled=${!run || !!mine.every}
          onChange=${e => { canWin.rep = e.currentTarget.checked; canWinDraw(); }}/>${" " + T("canwin.rep")}</label>
        <span class="cwrepf" id="cwrepf" hidden=${!canWin.rep}>
          <${CanField} name="every" label=${"canwin.rep.every"} size="6" run=${run}/>
          <${CanField} name="count" label=${"canwin.f.count"} size="6" run=${run}/>
        </span>
        <span class="cwtip" id="cwrepnow">${repeating ? T("canwin.repeating", { every: r.every, left: r.left }) : ""}</span>
      </div>
      <${CanResult} v=${v} b=${b} p=${p}/>
    </div>`,
    // ③ the record, one frame a row (decision 245)
    html`<div class="cwsec"><h2>${T("canwin.sec.log")}${Help(T("canwin.log_tip"))}</h2><${CanTable} v=${canWin.v || v}/></div>`,
  ];
}

// canWinClose: × or Esc ends the session, so the board's CAN and the PC's
// adapter are let go (decision 245).
function canWinClose() {
  canWin.seq = (canWin.seq || 0) + 1;
  canWin.shown = false;
  const w = $("#canwin");
  if (w) { w.hidden = true; }
  const id = canWin.id;
  if (id && (libState(id) || {}).running) { api("/api/lib/live", { id, op: "end" }).then(() => libRefresh()); }
}
window.addEventListener("pagehide", () => {
  const id = canWin.id;
  if (id && (libState(id) || {}).running && navigator.sendBeacon) {
    navigator.sendBeacon(apiURL("/api/lib/live"), JSON.stringify({ id, op: "end" }));
  }
});

// ---- the record: one frame a row, both sides beside each other (decision 245) ----

const CANWIN_VIEWS = { all: "knxwin.view.all", board_tx: "knxwin.view.board_tx", pc_tx: "knxwin.view.pc_tx",
  board_only: "knxwin.view.board_only", pc_only: "knxwin.view.pc_only", err: "canwin.view.err" };
const CANWIN_FROM = { board: "knxwin.from.board", pc: "knxwin.from.pc", bus: "knxwin.from.bus" };
const CANWIN_SAME_MS = 1000;

// canMsgs folds the two sides' rows into one entry per frame on the bus.
function canMsgs(rows) {
  const out = [];
  for (const r of rows.slice().sort((a, b) => a.ms - b.ms)) {
    const key = r.id + "|" + (r.data || "");
    let m = null;
    for (let i = out.length - 1; i >= 0 && r.ms - out[i].ms <= CANWIN_SAME_MS; i--) {
      if (out[i].key === key && !out[i][r.side]) { m = out[i]; break; }
    }
    if (!m) { m = { key, ms: r.ms, id: r.id, data: r.data || "", from: "bus", board: null, pc: null }; out.push(m); }
    if (r.dir === "tx") { m.from = r.side; }
    m[r.side] = r;
  }
  return out;
}

function canSideWord(m, side, now) {
  const r = m[side];
  if (r && r.dir === "tx") { return r.match === "unsent" ? { w: T("knxwin.s.unsent"), cls: "bad" } : { w: T("knxwin.s.sent"), cls: "ok" }; }
  if (r) { return { w: T("knxwin.s.got"), cls: "ok" }; }
  if (now - m.ms < 1500) { return { w: T("canwin.match.wait"), cls: "" }; }
  return { w: T("knxwin.s.miss"), cls: m.from === "bus" ? "warn" : "bad" };
}

// canBusSay: are the board and the PC on one working bus?
function canBusSay(msgs, v, now) {
  const old = msgs.filter(m => now - m.ms >= 1500);
  const bMiss = old.filter(m => m.from === "board" && !m.pc && m.board && m.board.match !== "unsent").length;
  const pMiss = old.filter(m => m.from === "pc" && !m.board && m.pc && m.pc.match !== "unsent").length;
  const both = msgs.filter(m => m.board && m.pc).length;   // received by both: no need to wait
  if ((v.err_total || 0) > 0) { return { cls: "bad", w: T("canwin.bus.errs", { n: v.err_total }) }; }
  if (bMiss >= 2 && bMiss >= both) { return { cls: "bad", w: T("canwin.bus.pc_miss", { n: bMiss }) }; }
  if (pMiss >= 2 && pMiss >= both) { return { cls: "bad", w: T("canwin.bus.board_miss", { n: pMiss }) }; }
  if (both > 0) { return { cls: "ok", w: T("canwin.bus.ok", { n: both, baud: (v.baud || 0) / 1000 }) }; }
  return null;
}

function CanTable({ v }) {
  const now = Date.now() - (v.began || Date.now());
  const want = canWin.filter.toLowerCase().replace(/^0x0*/, "");
  const keep = m => !want || m.id.toLowerCase().replace(/^0x0*/, "").startsWith(want);
  const all = canMsgs(v.rows || []), msgs = all.filter(keep), errs = v.errs || [];
  const pick = { all: () => true, board_tx: m => m.from === "board", pc_tx: m => m.from === "pc",
    board_only: m => !!m.board && !m.pc, pc_only: m => !!m.pc && !m.board };
  const counts = {};
  for (const k of Object.keys(pick)) { counts[k] = msgs.filter(pick[k]).length; }
  counts.err = v.err_total || 0;
  const view = canWin.view in counts ? canWin.view : "all";
  const tm = ms => knxTime(v.began, ms);
  const chip = k => html`<button class=${"kwchip" + (view === k ? " on" : "") + (k === "err" ? " badc" : "")} data-cwview=${k}
    onClick=${() => { canWin.view = k; canWinDraw(); }}>${T(CANWIN_VIEWS[k])}<span class="n">${counts[k]}</span></button>`;
  let head = [], body = [];
  if (view === "err") {
    head = ["knxwin.col.time", "canwin.col.side", "canwin.col.err"];
    body = errs.slice().reverse().map(e => html`<tr class="badr" data-cwrow="err"><td class="mono">${tm(e.ms)}</td>
      <td>${T(CANWIN_FROM[e.side] || "knxwin.from.bus")}</td>
      <td>${e.side === "board" ? T(CANWIN_LEC[e.lec] || "canwin.lec.7") : T("canwin.node.bells", { n: e.n || 1 })}</td></tr>`);
  } else if (canWin.merge) {
    const g = new Map();
    for (const m of msgs.filter(pick[view])) {
      const o = g.get(m.id), rb = m.board && m.board.dir === "rx" ? 1 : 0, rp = m.pc && m.pc.dir === "rx" ? 1 : 0;
      if (o) { o.n++; o.nb += rb; o.np += rp; if (m.ms >= o.m.ms) { o.m = m; } } else { g.set(m.id, { m, n: 1, nb: rb, np: rp }); }
    }
    head = ["knxwin.col.last", "canwin.col.id", "canwin.col.data_last", "knxwin.col.from", "knxwin.col.count", "knxwin.col.n_board", "knxwin.col.n_pc"];
    body = [...g.values()].sort((a, b) => b.m.ms - a.m.ms).map(({ m, n, nb, np }) => html`<tr data-cwrow="msg" data-from=${m.from}>
      <td class="mono">${tm(m.ms)}</td><td class="mono">${m.id}</td><td class="mono">${m.data || "-"}</td><td>${T(CANWIN_FROM[m.from])}</td>
      <td>${n}</td><td>${nb}</td><td>${np}</td></tr>`);
  } else {
    head = ["knxwin.col.time", "canwin.col.id", "canwin.col.data", "knxwin.col.from", "knxwin.col.board", "knxwin.col.pc", "knxwin.col.note"];
    body = msgs.filter(pick[view]).reverse().map(m => {
      const b = canSideWord(m, "board", now), p = canSideWord(m, "pc", now);
      const tx = m.from === "board" ? m.board : m.from === "pc" ? m.pc : null;
      const res = tx && CANWIN_RES[tx.match] ? T(CANWIN_RES[tx.match][m.from], { id: m.id, data: m.data || "-", got: tx.got || "-" }) : "";
      const rcls = tx ? (tx.match === "ok" ? "ok" : tx.match && tx.match !== "wait" ? "bad" : "") : "";
      return html`<tr data-cwrow="msg" data-from=${m.from} data-board=${m.board ? "1" : "0"} data-pc=${m.pc ? "1" : "0"} data-match=${tx ? tx.match || "" : ""}>
        <td class="mono">${tm(m.ms)}</td><td class="mono">${m.id}</td><td class="mono">${m.data || "-"}</td><td>${T(CANWIN_FROM[m.from])}</td>
        <td class=${b.cls} data-cwside="board">${b.w}</td><td class=${p.cls} data-cwside="pc">${p.w}</td><td class=${rcls}>${res}</td></tr>`;
    });
  }
  const say = canBusSay(all, v, now);
  return [
    html`<div class="kwbar">${Object.keys(CANWIN_VIEWS).map(chip)}${say
      ? html`<span class=${"kwlineq " + (say.cls === "ok" ? "ok" : "bad")} data-cwbus=${say.cls}>${Help(say.w + "\n\n" + T("canwin.bus.tip"))}</span>` : HelpSlot("")}</div>`,
    html`<div class="kwbar">
      <label>${T("canwin.col.id")} <input id="cwfilter" size="9" placeholder=${T("canwin.filter")} value=${canWin.filterText || ""}
        onInput=${e => { canWin.filterText = e.currentTarget.value; canWin.filter = canWin.filterText.trim(); canWinDraw(); }}/></label>
      ${view === "err" ? null : html`<label><input type="checkbox" data-cwmerge="" checked=${canWin.merge}
        onChange=${e => { canWin.merge = e.currentTarget.checked; canWinDraw(); }}/> ${T("knxwin.merge")}</label>`}
      <span class="kwsp"></span>
      <button id="cwpause" onClick=${() => { canWin.paused = !canWin.paused; canWinDraw(); }}>${T(canWin.paused ? "canwin.resume" : "canwin.pause")}</button>
      <button id="cwclear" disabled=${!(canWin.st && canWin.st.running)} onClick=${() => { canWin.last = null; canWinAct({ op: "can_clear" }); }}>${T("canwin.clear")}</button>
    </div>`,
    html`<div class="cwlist" id="cwtable">${body.length
      ? html`<table class="kwtbl"><thead><tr>${head.map(h => html`<th>${T(h)}</th>`)}</tr></thead><tbody id="cwrows">${body}</tbody></table>`
      : html`<div class="cwempty">${T("canwin.none")}</div>`}</div>`,
    v.dropped ? html`<div class="cwtip" id="cwdropped">${T("canwin.dropped", { n: v.dropped })}</div>` : null,
  ];
}

// One window action. A refused box goes under that box, anything else on the
// error line. True when taken.
async function canWinAct(body) {
  const j = await api("/api/lib/live", Object.assign({ id: canWin.id }, body));
  canWin.bad = {};
  canWin.err = "";
  if (j.error && j.field) { canWin.bad[j.field] = j.error; } else { canWin.err = j.error || ""; }
  canWinDraw();
  libRefresh();
  return !j.error;
}

// The page's check of one send (decision 171): field -> why, empty when fine.
function canWinCheck(id, data, rep, every, count) {
  const bad = {};
  const i = id.trim().replace(/^0x/i, "");
  if (!/^[0-9a-f]{1,3}$/i.test(i) || parseInt(i, 16) > 0x7FF) { bad.id = T("anawin.err.id"); }
  if (!/^([0-9a-f]{2}){0,8}$/i.test(data.replace(/[\s,:]/g, ""))) { bad.data = T("anawin.err.data"); }
  const r = rep ? anaWinRepeatField(every, count, 50) : null;
  if (r) { bad[r.field] = r.msg; }
  return bad;
}

function canWinSend(id, data, rep, every, count) {
  const bad = canWinCheck(id, data, rep, every, count);
  if (Object.keys(bad).length) { canWin.bad = bad; canWin.err = ""; canWinDraw(); return; }
  // The rows this send makes come after every row there now (ms only grows).
  const rows = ((canWin.st && canWin.st.live && canWin.st.live.can) || {}).rows || [];
  const hex = data.replace(/[\s,:]/g, "").toUpperCase();
  canWin.last = { side: canWin.dir, mark: rows.length ? rows[rows.length - 1].ms : -1,
    id: "0x" + parseInt(id.trim().replace(/^0x/i, ""), 16).toString(16).toUpperCase().padStart(3, "0"),
    data: (hex.match(/../g) || []).join(" "), lec: 0 };
  canWinAct({ op: "can_send", side: canWin.dir, can_id: id, data,
    every: rep ? Number(every) || 0 : 0, count: rep ? Number(count) || 1 : 1 }).then(ok => {
    if (!ok) { canWin.last = null; canWinDraw(); }
  });
}

// Called by libLive for the can.bus card on every redraw.
const CanWinCard = ({ it, st }) => html`<${AnaWinCard} win=${canWin} kind="can" summary=${a => T("canwin.summary", a)} draw=${canWinDraw} it=${it} st=${st}/>`;

// The board's last error in words, "" when there is none worth saying.
function canWinLec(b) { return b.last_lec >= 1 && b.last_lec <= 6 ? T(CANWIN_LEC[b.last_lec]) : ""; }

// The big line under the form: what became of the last send.
function CanResult({ v, b, p }) {
  const l = canWin.last;
  if (!l) { return html`<div class="cwres" id="cwresult" hidden></div>`; }
  if (b.last_lec >= 1 && b.last_lec <= 6) { l.lec = b.last_lec; }
  const mine = (v.rows || []).filter(r => r.side === l.side && r.dir === "tx" && r.ms > l.mark &&
    r.id === l.id && (r.data || "") === l.data);
  // A repeat follows its newest settled frame.
  const r = mine.slice().reverse().find(x => x.match && x.match !== "wait") || mine[mine.length - 1];
  const m = r ? r.match : "wait";
  const cls = "cwres " + (m === "ok" ? "ok" : CANWIN_RES[m] ? "bad" : "wait");
  if (!CANWIN_RES[m]) { return html`<div class=${cls} id="cwresult"><div>${T("canwin.match.wait")}</div></div>`; }
  const why = [];
  if (m === "missing" || m === "unsent") {
    if (m === "unsent" && l.side === "board") { why.push(T("canwin.why.unsent")); }
    if (l.lec) { why.push(T("canwin.why.lec", { lec: T(CANWIN_LEC[l.lec]) })); }
    if (p.bells) { why.push(T("canwin.why.bells", { n: p.bells })); }
    why.push(T("canwin.why.wiring"));
  }
  return html`<div class=${cls} id="cwresult">
    <div>${T(CANWIN_RES[m][l.side], { id: l.id, data: l.data || "-", got: r.got || "-" })}</div>
    ${why.length ? html`<div class="cwwhy">${why.join(" ")}</div>` : null}
  </div>`;
}

// The window is its own Preact window (decision 207), outside the cards.
function canWinDraw() {
  let w = $("#canwin");
  if (!w) {
    w = document.createElement("div"); w.id = "canwin"; w.hidden = true;
    document.addEventListener("keydown", e => { if (e.key === "Escape" && !w.hidden) { canWinClose(); } });
    document.body.appendChild(w);
  }
  // st is null before the item's first run: an empty window that says why it cannot send.
  const st = canWin.st || { live: {}, running: false };
  const run = !!st.running;
  // A new session starts its clock from zero: the last send and refusals belong to the old one.
  if (run && !canWin.ran) { canWin.last = null; canWin.bad = {}; }
  canWin.ran = run;
  w.hidden = !canWin.shown;
  if (w.hidden) { return; }
  w.dataset.running = run ? "1" : "0";
  // Paused: the table keeps what it had, the rest follows.
  const live = (st.live && st.live.can) || {};
  if (!canWin.paused || !canWin.v) { canWin.v = live; }
  pvRender(html`<${CanWin} st=${st} run=${run}/>`, w);
}
