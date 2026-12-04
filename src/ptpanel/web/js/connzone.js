"use strict";

// The wiring column at the left (PORTTOOL-FLOW.md C.3.6 「左 · 接线」, 「连接区」):
// the boards this PC sees, the control port, the far ends of the link ports,
// the reference board, this PC's devices. R&D is station 1: every row shows
// what its wiring registration chose, and a click opens that (gear.js).

// Each one is the far end of a loop=link port, bound through /api/link.
const CONN_LINKS = [
  { k: "usb",   name: "conn.usb",   d: "conn.usb_d" },
  { k: "eth",   name: "conn.eth",   d: "conn.eth_d" },
  { k: "rs485", name: "conn.rs485", d: "conn.rs485_d" },
  { k: "can",   name: "conn.can",   d: "conn.can_d" },
];

let connInfo = { clock: null, ref: {}, stlink: {} };
let connPick = {};       // row -> choice in its dropdown (the KNX interface), kept across redraws
let rdTile = {};         // station 1 on the big screen: the board seen, flashing (line.go rdAttach)
let rdRec = {};          // station 1's registration: control port, ST-Link
let connSig = "";        // what the rows were last drawn from
let connPolling = false;

// Adapter matching (decision 146, PORTTOOL-FLOW.md C.3.6 automatic adapter
// matching): the server's result per terminal, and the ports that appeared
// after it while a row waits for a manual choice (unplug and replug to find one).
let matchSeenAt = 0;     // the result the page last reacted to
let matchBase = null;    // port names present when that result arrived
let freshPorts = [];     // appeared since, newest last
let replugTick = 0;

function matchTerm(k) { return (((connInfo.match || {}).terms) || {})[k] || null; }

// A row of the connection zone: { key, label, title (keys), vals: short values ({ text, full,
// attrs }) or vnodes, ok, why, retry, busy, count, cls }. Its state is its dot only (decision 170):
// green when connected or found, gray otherwise, the reason on hover; a gray row offers 重试
// when retry is given, disabled while busy. A short value's full text goes on the hover (decision 190).
function ConnRow({ d }) {
  const [trying, setTrying] = useState(false);
  const vals = d.vals || [];
  const tips = [T(d.title)].concat(vals.filter(x => x && x.text !== undefined && x.full && x.full !== x.text).map(x => x.full), d.why ? [d.why] : []);
  const retry = async () => { setTrying(true); try { await d.retry(); } finally { setTrying(false); } };
  return html`<div class=${"crow" + (d.cls ? " " + d.cls : "")} data-conn=${d.key} title=${tips.join("\n")}>
    <span class="cl">${T(d.label)}</span>
    <span class="cv">${vals.map(x => x && x.text !== undefined ? html`<span class="mono" ...${x.attrs || {}}>${x.text}</span>` : x)}${
      !d.ok && d.retry ? html`<button data-retry=${d.key} title=${d.why || undefined} disabled=${!!d.busy || trying} onClick=${retry}>${T("conn.retry")}</button>` : null}</span>
    <span class=${"dot" + (d.ok ? " ok" : "")} title=${d.why || undefined}></span>
    ${d.count !== undefined ? html`<div class="ccount" data-linkcounts=${d.key}>${d.count}</div>` : null}
  </div>`;
}

// A dropdown kept across redraws: connPick holds the choice.
function ConnSelect({ k, choices, preferred }) {
  const want = connPick[k] || preferred;
  const cur = want && choices.some(o => o.name === want) ? want : (choices[0] || {}).name;
  return html`<select value=${cur} onChange=${e => { connPick[k] = e.currentTarget.value; }}>${
    choices.map(o => html`<option value=${o.name}>${o.label}</option>`)}</select>`;
}

// Serial ports other than the control port; the simulated board never stands
// in for an adapter.
function adapterChoices() {
  return (allPorts || []).filter(p => p.name !== state.port && p.name !== "sim" && !p.unavailable);
}

function linkConnRow(c) {
  const d = { key: c.k, label: c.name, title: c.d, vals: [] };
  if (!state.connected) { return Object.assign(d, { why: T("conn.need_control") }); }
  const p = (state.ports || []).find(x => x.name === c.k);
  if (!p || p.loop !== "link") { return Object.assign(d, { why: T("conn.no_port") }); }
  // Chosen in the registration, opened only by a test (decision 168): the
  // counts show while one has it open, and a failure turns the row gray with
  // the error on hover.
  const open = linkNow(c.k);
  const peerWhy = open && open.error ? T("conn.peer_err", { error: open.error }) : "";
  const mark = (ok, why, retry, busy) => Object.assign(d, { ok: ok && !peerWhy, why: peerWhy || why, retry, busy,
    count: open ? linkCounts(open) : undefined });
  if (c.k === "eth") {
    // Found by the server right after connecting (boardip.go), not from a test.
    const ip = connInfo.boardIP || state.boardIP || {};
    const again = async () => { connInfo = await api("/api/conn", { ip: true }); refreshConnRows(true); };
    if (!ip.addr) {
      const probing = ip.state === "probing";
      d.vals.push(html`<span data-ethip=""></span>`);
      return mark(false, probing ? T("conn.eth_probing") : (ip.why || T("conn.eth_probing")), again, probing);
    }
    const fr = reads.eth;
    const addr = ip.addr + ":" + ((fr && fr.fields && fr.fields.port) || "5000");
    d.vals.push({ text: ip.addr, full: addr + (ip.sim ? " " + T("conn.eth_sim") : ""), attrs: { "data-ethip": ip.addr } });
    return mark(true, "", again);
  }
  const mt = matchTerm(c.k);
  const m = connInfo.match || {};
  const rematch = async () => {
    const j = await api("/api/match", {});
    if (j.error) { showMessage(j.error, true); } else { connInfo.match = j.match; }
    refreshConnRows(true);
  };
  // The simulated board plays its own peers: what matching found is all there is.
  if (mt && mt.ok && m.sim) {
    d.vals.push({ text: mt.com, attrs: { "data-matched": c.k } });
    return mark(true, mt.why, rematch);
  }
  if (c.k === "usb") {
    const serial = (connInfo.usb || {}).board_serial || "";
    const found = usbFound();
    if (found && serial) { d.vals.push({ text: serial }); }
    return mark(found, found ? "" : T("conn.usb_unseen"), async () => { await loadPorts(); refreshConnRows(true); });
  }
  const was = (((state.saved || {}).peers || {})[c.k] || {}).com || "";
  if (was) { d.vals.push({ text: was, attrs: { "data-bound": c.k } }); }
  const why = (mt && mt.why) || m.error || (!adapterChoices().length ? T("conn.no_adapter") : "");
  return mark(!!was || !!(mt && mt.ok), why, rematch, !!m.running);
}

// A port plugged in while a row waits is bound to it (「手选时拔插」):
// CANables only to CAN, other serial ports only to RS485.
function bindFreshPorts() {
  if (!state.connected) { return; }
  for (const k of ["rs485", "can"]) {
    const p = (state.ports || []).find(x => x.name === k);
    if (!p || p.loop !== "link") { continue; }
    const mt = matchTerm(k), m = connInfo.match || {};
    if (mt && mt.ok && m.sim) { continue; }
    const was = (((state.saved || {}).peers || {})[k] || {}).com || "";
    const fits = o => k === "rs485" ? !o.canable : !!o.canable;
    const fresh = mt && !mt.ok && !was ? freshPorts.filter(n => adapterChoices().some(o => o.name === n && fits(o))).pop() : null;
    if (fresh) { api("/api/link", { port: k, com: fresh }).then(() => refreshState()); }
  }
}

// The board under test's own USB port is on this PC (by its USB serial,
// decision 163); the simulated board plays it itself.
function usbFound() {
  if (state.port === "sim") { return true; }
  const s = ((connInfo.usb || {}).board_serial || "").toUpperCase();
  return !!s && (allPorts || []).some(p => !p.unavailable && (p.serial || "").toUpperCase() === s);
}

// A bound peer: bound per the page's state (changed by bind / unbind at once),
// counts and error from the once-a-second /api/conn when it agrees.
function linkNow(k) {
  const b = (state.links || {})[k];
  if (!b) { return null; }
  const p = (connInfo.links || {})[k];
  return p && p.com === b.com ? p : b;
}
// While a row waits for a manual choice, the port list is looked at every two
// seconds: a port that appears (or comes back) is marked and chosen.
async function watchReplug() {
  const mt = connInfo.match || {};
  const waiting = state.connected && mt.at && !mt.running && !mt.sim &&
    ["rs485", "can"].some(k => { const t = matchTerm(k); return t && !t.ok && !linkNow(k); });
  if (!waiting) { matchBase = null; freshPorts = []; return; }
  if (++replugTick % 2 && matchBase) { return; }
  const j = await api("/api/ports");
  if (!j.ports) { return; }
  const now = j.ports.map(p => p.name);
  if (!matchBase) { matchBase = now.slice(); return; }
  const before = freshPorts.join(",");
  matchBase = matchBase.filter(n => now.includes(n));
  freshPorts = freshPorts.filter(n => now.includes(n));
  for (const n of now) {
    if (!matchBase.includes(n) && !freshPorts.includes(n)) { freshPorts.push(n); }
  }
  allPorts = j.ports;
  if (freshPorts.join(",") !== before) {
    for (const k of ["rs485", "can"]) { delete connPick[k]; }
    refreshConnRows(true);
  }
}

function linkCounts(b) { return T("conn.peer_counts", { rx_lines: b.rxLines || 0, echoed: b.echoed || 0 }); }

// Connected from the registration; 设置标准机 once it is (C.3.6 「标准机设置页」).
function refConnRow() {
  const ref = connInfo.ref || {}, d = { key: "ref", label: "conn.ref", title: "conn.ref_d", vals: [] };
  if (ref.connected) {
    d.vals.push({ text: ref.port, full: ref.port + (ref.firmware ? " · " + ref.firmware : "") },
      html`<button data-refopen="1" onClick=${() => openRefPage()}>${T("refpg.open")}</button>`);
  } else if (typeof stageCfgs !== "undefined" && stageCfgs && stageCfgs.ref_unused) {
    d.vals.push({ text: T("conn.ref_unused") });
  }
  return Object.assign(d, { ok: ref.connected && !ref.error, why: ref.error || "" });
}

function stlinkConnRow() {
  const st = connInfo.stlink || {}, d = { key: "stlink", label: "conn.stlink", title: "conn.stlink_d", vals: [] };
  const checking = !st.checked || st.busy;
  const found = !checking && (st.probes || []).length > 0;
  if (found) {
    const p = st.probes[0];
    d.vals.push({ text: T("conn.stlink_in"), full: (p.board || "ST-Link") + " · " + p.sn });
  }
  const why = checking ? T("conn.stlink_checking") : found ? "" : (st.error || T("conn.stlink_none"));
  return Object.assign(d, { ok: found, why, busy: checking, retry: async () => {
    connInfo = await api("/api/conn", { stlink: true });
    refreshConnRows(true);
  } });
}

const reservedConnRow = () => ({ key: "instrument", label: "conn.instrument", title: "conn.instrument_d", cls: "reserved",
  vals: [{ text: T("conn.reserved") }] });

// Station 1's control port as registered, and the board on it (C.3.6 「左 · 接线」).
function ctlConnRow() {
  const d = { key: "control", label: "line.gear.control", title: "conn.rs232_d", vals: [] };
  const reg = rdRec.control || "";
  if (!reg) { d.vals.push({ text: T("conn.ctl_unreg") }); return d; }
  let txt = reg === "sim" ? T("line.set.sim") : reg;
  if (state.connected) {
    txt += "\u3000" + T("conn.ctl_board", { uid: tail8((connInfo.usb || {}).board_uid || rdTile.uid), fw: state.firmware || "?" });
  }
  d.vals.push({ text: txt, attrs: { "data-ctl": reg } });
  // Not connected: the one short exact word for why the station cannot reach the
  // board (占用 / 打不开 / 没应答 / 不是工装固件 / 空片), the specifics behind a "?"
  // (the COM3 incident, 2026-12-04, line.go cantOpen / unidentified, decision 213).
  const t = rdTile || {};
  if (!state.connected && t.why_short) {
    d.vals.push(html`<span class="stword" data-ctlstate="">${t.why_short}</span>`, html`<${Qmark} tip=${t.why}/>`);
  }
  return Object.assign(d, { ok: state.connected && !state.linkError,
    why: state.connected ? (state.linkError || "") : (t.why || t.why_short || T("conn.ctl_wait")) });
}

// 「连着电脑的板子」: the real board on the control port or behind the ST-Link
// (line.go rdAttach), and other OpenPLC boards on USB, by their USB serial; the
// simulated board is not listed.
function SeenBoards() {
  const t = rdTile || {}, u = connInfo.usb || {}, rows = [];
  const needs = t.state === "needflash" || t.state === "flashing";
  if (state.connected && state.port !== "sim") {
    rows.push({ uid: u.board_uid || t.uid || "", via: state.port,
      fw: fwText({ fw: state.firmware, want: state.port === "sim" ? "" : t.want }), ok: !needs, flash: needs });
  } else if (!state.connected && needs) {
    rows.push({ uid: t.uid || "", via: t.uid ? t.port : "ST-Link", fw: fwText(t), ok: false, flash: true });
  }
  const mine = (u.board_serial || "").toUpperCase(), refS = (u.ref_serial || "").toUpperCase();
  // Until the connected board's USB serial is known, its own USB port would pass for another board.
  for (const p of state.connected && !mine ? [] : allPorts || []) {
    const s = (p.serial || "").toUpperCase();
    if (p.unavailable || !s || !/0483:5740/i.test(p.label || "") || s === mine || s === refS) { continue; }
    // Not connected to it, so what it runs is unknown.
    rows.push({ uid: s, via: p.name, fw: "", ok: false });
  }
  const flash = async () => {
    const j = await api("/api/line/act", { n: 1, act: "flash" });
    if (j.error) { showMessage(j.error, true); }
  };
  return [html`<div class="cghead">${T("conn.seen")}</div>`,
    !rows.length ? html`<div class="hint">${T("conn.board.none")}</div>` : rows.map(x => html`<div class="seenrow">
      <span class=${"dot" + (x.ok ? " ok" : "")}></span><span class="mono">${x.uid}</span><span class="hint">${x.via}</span>
      <span class=${x.ok ? "" : "bad"}>${x.fw}</span>
      ${x.flash ? html`<${FlashBtn} t=${t} onFlash=${flash}/>` : html`<span></span>`}
    </div>`)];
}

// 烧写 on a seen board: disabled once pressed until the tile says it is flashing.
function FlashBtn({ t, onFlash }) {
  const [pressed, setPressed] = useState(false);
  return html`<button data-flash="1" disabled=${pressed || t.state === "flashing" || !t.want}
    title=${t.want ? T("conn.seen.flash_hint", { v: t.want }) : T("line.why.no_image")}
    onClick=${() => { setPressed(true); onFlash(); }}>${t.state === "flashing" ? T("conn.seen.flashing")
      : boardNewer(t) ? T("line.btn.replace", { v: t.want }) : T("conn.seen.flash")}</button>`;
}

// Station 1's tile and registration, once a second with the connection rows.
async function pollStation1() {
  const [line, list] = await Promise.all([api("/api/line"), api("/api/stations")]);
  rdTile = (line.tiles || []).find(t => t.n === 1) || {};
  rdRec = (list.stations || []).find(s => s.n === 1) || {};
}

// After a change in the registration window: the state, the ports, the rows.
async function afterGear() {
  await pollStation1();
  await refreshState();
  await loadPorts();
  connInfo = await api("/api/conn");
  refreshConnRows(true);
}
$("#connzone").title = T("conn.zone_hint");
$("#connzone").onclick = e => {
  if (EMBED || e.target.closest("button, select, input, a, option, #leftgrip")) { return; }
  gearModal(1, afterGear);
};

// The whole zone is one Preact window; a redraw only patches what changed, so an
// open dropdown stays open. What follows a change (the shell, a fresh port) runs only then.
let refWasConnected = false;

function refreshConnRows(force) {
  const eth = JSON.stringify(connInfo.boardIP || state.boardIP || {});
  const sig = JSON.stringify([state.connected, state.port, Object.keys(state.links || {}),
    Object.keys(state.links || {}).map(k => (linkNow(k) || {}).error || ""),
    (allPorts || []).map(p => p.name), connInfo.ref, connInfo.stlink, eth, LANG, rdTile, rdRec, state.firmware, state.linkError,
    connInfo.match ? [connInfo.match.running, connInfo.match.at, connInfo.match.error] : null, freshPorts,
    !!(typeof stageCfgs !== "undefined" && stageCfgs && stageCfgs.ref_unused), connInfo.usb || null]);
  if (force || sig !== connSig) {
    connSig = sig;
    // The AI / AO / DI / DO cards' default peer follows the reference board
    // (defaultPeer in shell.js, decision 112).
    const refNow = !!(connInfo.ref || {}).connected;
    if (refNow !== refWasConnected) { refWasConnected = refNow; if (state.connected) { renderShell(); } }
    if (!refNow) { closeRefPage(); }
    bindFreshPorts();
  }
  pvRender(html`<${ConnZone}/>`, $("#connzone"));
}

// The clock line under the control port.
function BoardClock() {
  const c = connInfo.clock;
  const text = !state.connected ? "" : !c ? T("conn.clock_wait") : c.error ? T("conn.clock_err", { error: c.error })
    : T("conn.clock", { date: c.date, time: c.time }) + (c.init ? "" : " " + T("conn.clock_unset"));
  return html`<div id="boardclock" class=${"sub mono" + (state.connected && c && c.error ? " bad" : "")}>${text}</div>`;
}

// Grouped by machine (decision 163): the board under test, the reference
// board, this PC's devices; the group's name heads it.
function ConnZone() {
  const group = (k, title, rows) => html`<div class="cgroup" data-cgroup=${k}><div class="cghead">${T(title)}</div>${
    rows.map(d => html`<${ConnRow} key=${d.key} d=${d}/>`)}</div>`;
  return [
    html`<div class="step stepn">${T("conn.wiring")}</div>`,
    html`<div id="seenbox"><${SeenBoards}/></div>`,
    html`<div id="connbox">
      <div class="step stepn">${T("html.step1")}</div>
      <div id="ctlrow"><${ConnRow} d=${ctlConnRow()}/></div>
      <${BoardClock}/>
    </div>`,
    html`<div class="step stepn">${T("conn.title")}</div>`,
    html`<div class="hint">${T("conn.title_hint")}</div>`,
    html`<div id="connrows">
      ${group("dut", "line.gear.blk.dut", CONN_LINKS.map(linkConnRow))}
      ${group("ref", "line.gear.blk.ref", [refConnRow()])}
      ${group("pc", "line.gear.blk.pc", [knxConnRow(), stlinkConnRow(), reservedConnRow()])}
    </div>`,
    html`<${PanelAddr}/>`,
  ];
}

// PanelAddr is the unobtrusive footer with this panel's addresses: the one on
// this computer and, since the panel is open to the LAN, one per LAN IPv4 so a
// person can read the address off the screen (the LAN-access decision). The
// server fills PANEL_ADDRS in; it is loopback-only on a test instance.
function PanelAddr() {
  const addrs = (typeof PANEL_ADDRS !== "undefined" && PANEL_ADDRS) || [];
  if (!addrs.length) { return null; }
  return html`<div id="panaddr" class="sub">
    <div>${T("conn.addr_here")}</div>
    ${addrs.map((u, i) => html`<div class="mono">${u}${i === 0 ? "" : " " + T("conn.addr_lan")}</div>`)}
    ${addrs.length > 1 ? html`<div>${T("conn.addr_nologin")}</div>` : null}
  </div>`;
}

// Once a second: the server reads the board's time at most that often and
// skips a turn while a command is on the control port (conn.go).
async function pollConn() {
  if (connPolling) { return; }
  connPolling = true;
  try {
    connInfo = await api("/api/conn");
    await pollStation1();
    // Station 1 connects and drops by itself (line.go rdAttach).
    if ("connected" in connInfo && connInfo.connected !== !!state.connected) { await refreshState(); }
    // A finished match may have bound RS485 on the server: take the state with it.
    const at = (connInfo.match || {}).at || 0;
    if (at && at !== matchSeenAt) { matchSeenAt = at; matchBase = null; freshPorts = []; await refreshState(); }
    refreshConnRows(false);   // the clock and the counts change every second
    watchReplug();
  } catch (e) { /* the panel process went away; the next poll says so */ }
  connPolling = false;
}

refreshConnRows(true);
setInterval(pollConn, 1000);
