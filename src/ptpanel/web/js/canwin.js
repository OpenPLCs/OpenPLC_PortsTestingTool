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
  dir: "board", last: null, bad: {}, ran: false,
  f: { id: "123", data: "11 22 33", every: "500", count: "10" }, rep: false };

// A labelled field of the send form: label, input, tip, the red line under it.
function CanField({ name, label, tip, size, run }) {
  const why = canWin.bad[name] || "";
  return html`<div class="cwfld">
    <label>${T(label)}</label>
    <input class=${"mono" + (why ? " bad" : "")} data-cw=${name} size=${size} disabled=${!run}
      value=${canWin.f[name]} onInput=${e => { canWin.f[name] = e.currentTarget.value; }}/>
    ${tip ? html`<span class="cwtip">${T(tip)}</span>` : null}
    <span class="cwfe" data-cwerr=${name}>${why}</span>
  </div>`;
}

function CanNode({ side, name, bad, children }) {
  return html`<div class=${"cwnode" + (bad ? " bad" : "")} data-cwnode=${side}>
    <div class="cwnt"><span class="cwdot"></span><span>${T(name)}</span></div>
    <div data-cwlines=${side}>${children}</div>
  </div>`;
}

function CanWin({ st, run }) {
  const v = st.live.can || {};
  const b = v.board || {}, p = v.pc || {};
  const close = () => { canWin.shown = false; $("#canwin").hidden = true; };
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
      <span class="cwlive" id="cwlive" hidden=${!run}>${T("canwin.live")}</span>
      <button class="cwx" id="cwclose" title=${T("anawin.tip.close")} onClick=${close}>×</button>
    </div>`,
    // Refusals that are not one box's fault (decision 171): the main page's
    // message box is behind this window.
    html`<div class="cwerr" id="cwerr" hidden=${!why}>${why}</div>`,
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
            CANWIN_BAUDS.map(x => html`<option value=${String(x)}>${x / 1000 + " kbit/s"}</option>`)}</select>
          <span class="cwtip">${T("canwin.baud_hint")}</span>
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
        <label><input type="checkbox" id="cwrep" checked=${canWin.rep} disabled=${!run}
          onChange=${e => { canWin.rep = e.currentTarget.checked; canWinDraw(); }}/>${" " + T("canwin.rep")}</label>
        <span class="cwrepf" id="cwrepf" hidden=${!canWin.rep}>
          <${CanField} name="every" label=${"canwin.rep.every"} size="6" run=${run}/>
          <${CanField} name="count" label=${"canwin.f.count"} size="6" run=${run}/>
        </span>
        <span class="cwtip" id="cwrepnow">${repeating ? T("canwin.repeating", { every: r.every, left: r.left }) : ""}</span>
      </div>
      <${CanResult} v=${v} b=${b} p=${p}/>
    </div>`,
    // ③ the record: a list of fixed height, so the window does not grow
    html`<div class="cwsec">
      <div class="cwbar">
        <h2>${T("canwin.sec.log")}</h2>
        <span class="cwpill ok" id="cwsum-ok">${T("canwin.pill.ok", { n: v.matched || 0 })}</span>
        <span class="cwpill miss" id="cwsum-miss">${T("canwin.pill.miss", { n: v.missing || 0 })}</span>
        <span class="cwpill bad" id="cwsum-bad">${T("canwin.pill.bad", { n: v.bad || 0 })}</span>
        <span class="cwsp"></span>
        <input id="cwfilter" size="12" placeholder=${T("canwin.filter")} value=${canWin.filterText || ""}
          onInput=${e => { canWin.filterText = e.currentTarget.value; canWin.filter = canWin.filterText.trim(); canWinDraw(); }}/>
        <button id="cwclear" disabled=${!run} onClick=${() => { canWin.last = null; canWinAct({ op: "can_clear" }); }}>${T("canwin.clear")}</button>
      </div>
      <div class="cwlist" id="cwtable"><table>
        <thead><tr>${["canwin.col.time", "canwin.col.way", "canwin.col.id", "canwin.col.data", "canwin.col.result"]
          .map(h => html`<th>${T(h)}</th>`)}</tr></thead>
        <tbody id="cwrows">${canWinRows(v)}</tbody>
      </table></div>
      <div class="cwtip" id="cwdropped">${v.dropped ? T("canwin.dropped", { n: v.dropped }) : ""}</div>
    </div>`,
    html`<div class="cwfoot">
      <span class="cwtip">${T("canwin.foot")}</span>
      <button class="stop" id="cwend" title=${T("anawin.tip.end_can")} disabled=${!run} onClick=${() => canWinAct({ op: "end" })}>${T("canwin.end")}</button>
    </div>`,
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

function canWinRows(v) {
  const want = canWin.filter.toLowerCase().replace(/^0x/, "");
  const rows = (v.rows || []).filter(r => !want || r.id.toLowerCase().replace(/^0x0*/, "").includes(want.replace(/^0*/, "")));
  if (!rows.length) { return html`<tr><td class="cwempty" colSpan="5">${T("canwin.none")}</td></tr>`; }
  return rows.slice().reverse().map(r => html`<tr data-cwrow=${r.side + "-" + r.dir} data-match=${r.match || ""}>
    <td class="mono">${(r.ms / 1000).toFixed(3)}</td>
    <td>${T(CANWIN_WAY[r.side + "-" + r.dir] || "canwin.row.pc_rx")}</td>
    <td class="mono">${r.id}</td>
    <td class="mono">${r.data || "-"}</td>
    <td class=${r.match === "ok" ? "ok" : (r.match && r.match !== "wait") ? "bad" : undefined}>${
      r.match ? T(CANWIN_MATCH[r.match] || "canwin.match.wait", { got: r.got || "-" }) : ""}</td>
  </tr>`);
}

// The window is its own Preact window (decision 207), outside the cards.
function canWinDraw() {
  let w = $("#canwin");
  if (!w) {
    w = document.createElement("div"); w.id = "canwin"; w.hidden = true;
    document.addEventListener("keydown", e => { if (e.key === "Escape" && !w.hidden) { canWin.shown = false; w.hidden = true; } });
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
  pvRender(html`<${CanWin} st=${st} run=${run}/>`, w);
}
