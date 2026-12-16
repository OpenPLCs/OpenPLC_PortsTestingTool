"use strict";

// The wiring column at the left (PORTTOOL-FLOW.md C.3.6 「左 · 接线」, 「连接区」):
// the ST-Link, the control port, the far ends of the link ports, the reference
// board, this PC's devices, then the boards this PC sees, by UID (decision 264).
// R&D is station 1: every row shows what its wiring registration chose, and a
// click opens that (gear.js).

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
    const j = await api("/api/match", { fresh: true });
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
  // The port list is read again every 3 s (pollConn): a registered converter
  // that was pulled out says so instead of staying green (decision 224).
  const gone = !!was && !(allPorts || []).some(p => p.name === was);
  if (was) { d.vals.push({ text: was, attrs: { "data-bound": c.k } }); }
  if (gone) {
    d.vals.push(html`<span class="stword bad" data-gone=${c.k}>${T("conn.port_gone")}</span>`);
    return mark(false, T("conn.port_gone_d", { com: was }), rematch, !!m.running);
  }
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

// blinkPicked: choosing an ST-Link makes its board's LED3 blink at once, so the
// person sees at a glance which board was chosen (decision 218, user 2026-12-07).
// Not awaited: the blink runs its 8 s on the server.
function blinkPicked(sn) {
  api("/api/stlink/blink", { sn, seconds: 8 }).then(j => { if (j && j.error) { showMessage(j.error, true); } }).catch(() => {});
}

// The 闪板子灯 button: blinks the board's LED3 (PE2, green) behind the probe for
// 8 s so a person can tell two identical probes apart by which board's green
// light blinks (decision 218; the old COM-LED method did not blink). Disabled
// while blinking, counting down the seconds. Its state survives the once-a-second
// redraw (the component keeps its place and key in the window).
function BlinkBtn({ sn }) {
  const [left, setLeft] = useState(0);
  const blink = async () => {
    const secs = 8;
    setLeft(secs);
    const t = setInterval(() => setLeft(x => (x > 1 ? x - 1 : 0)), 1000);
    try { const j = await api("/api/stlink/blink", { sn, seconds: secs }); if (j && j.error) { showMessage(j.error, true); } }
    catch (e) { /* the panel went away; the next poll says so */ }
    finally { clearInterval(t); setLeft(0); }
  };
  if (left > 0) { return html`<button class="blink" disabled>${T("conn.stlink_blinking", { s: left })}</button>`; }
  return html`<button class="blink" data-blink=${sn} onClick=${blink}>${T("conn.stlink_blink")}</button>`;
}

// pushBoardState adds the one short word for the board behind a probe, with the
// details (full UID, voltage) behind a "?" (decision 213/216): 板子没上电 /
// 板子 …uid8 (+ 控制口这块 when it is the control-port board) / 没读到板子.
function pushBoardState(d, p) {
  const volts = typeof p.volts === "number" ? p.volts.toFixed(2) + " V" : "";
  // The probe itself did not answer, even after a reset: not a board without
  // power (decision 232). The row's 重试 reads it again.
  if (p.noanswer) {
    d.vals.push({ text: T("conn.stlink_noanswer"), attrs: { "data-stnoanswer": "" } },
      html`<${Qmark} tip=${T("conn.stlink_noanswer_d") + (p.target_err ? " · " + p.target_err : "")}/>`);
    return;
  }
  if (!p.powered) {
    const tip = T("conn.stlink_no_power_d", { v: volts || "?" });
    d.vals.push({ text: T("conn.stlink_no_power") }, html`<${Qmark} tip=${tip}/>`);
    return;
  }
  if (p.target) {
    // Only the board's UID: which board this ST-Link is wired to (user 2026-12-07:
    // 「stlink 右边东西太多没重点，只显示 uid」). Serial and voltage on the hover.
    d.vals.push({ text: p.target, full: p.sn + (volts ? " · " + volts : ""), attrs: { "data-stlinkboard": p.target } });
  } else {
    d.vals.push({ text: T("conn.stlink_no_target") },
      html`<${Qmark} tip=${T("conn.stlink_no_target_d") + (p.target_err ? " · " + p.target_err : "")}/>`);
  }
}

// ONE ST-Link row: station 1's registered probe only (R&D tests one board, not
// many; decision 218). Not registered: 未登记 with a "?" telling to choose it in
// 接线登记; if exactly one probe is plugged in, offer it directly. Registered but
// not plugged in: 没插. A 闪灯 button identifies the physical probe.
function stlinkConnRows() {
  const st = connInfo.stlink || {};
  // The simulated board, chosen in this row of the registration (user
  // 2026-12-16): no probe is looked for, the rest of the column follows it.
  if (rdSimChosen()) {
    return [{ key: "stlink", label: "conn.stlink", title: "conn.stlink_d", ok: true,
      vals: [{ text: T("line.set.sim"), attrs: { "data-stlinksim": "" } }] }];
  }
  // A re-read of the list (every few seconds) waits while a detection or the
  // 8-s LED blink holds the probe; meanwhile the last list stays on screen.
  // Only the very first read, with nothing to show yet, says 正在查 (the row used
  // to vanish for the length of the blink after every select).
  const checking = !st.checked || (st.busy && !(st.probes || []).length);
  const retry = async () => { connInfo = await api("/api/conn", { stlink: true }); refreshConnRows(true); };
  const d = { key: "stlink", label: "conn.stlink", title: "conn.stlink_d", vals: [], retry };
  if (checking) { return [Object.assign(d, { ok: false, busy: true, why: T("conn.stlink_checking") })]; }
  const probes = st.probes || [];
  const reg = rdRec.stlink || "";
  // Selecting an ST-Link registers it and answers at once (decision 219); the
  // detection (read chip, BOR, find control port) and the LED blink run in the
  // background, and the 1-s poll shows the column update. No blink call here: the
  // server blinks after the read (blinking holds the probe 8 s).
  const select = async sn => {
    const j = await api("/api/stlink/select", { n: 1, sn });
    if (j && j.error) { showMessage(j.error, true); }
    await afterGear();
  };
  if (!reg) {
    // Not registered. Exactly one probe plugged in: show it with a 就用这个 button.
    if (probes.length === 1) {
      const p = probes[0];
      d.vals.push({ text: tail8(p.sn), full: (p.fw || "ST-Link") + " · " + p.sn });
      pushBoardState(d, p);
      d.vals.push(html`<button data-stlinkpick=${p.sn} onClick=${() => select(p.sn)}>${T("conn.stlink_use_this")}</button>`,
        html`<${BlinkBtn} sn=${p.sn}/>`);
      return [Object.assign(d, { ok: false, why: T("conn.stlink_unreg_one") })];
    }
    d.vals.push({ text: T("conn.stlink_unreg") }, html`<${Qmark} tip=${T("conn.stlink_unreg_d")}/>`);
    return [Object.assign(d, { ok: false, why: T("conn.stlink_unreg_d") })];
  }
  const p = probes.find(x => x.sn === reg);
  if (!p) {
    d.vals.push({ text: T("conn.stlink_unplugged"), full: reg }, html`<${Qmark} tip=${T("conn.stlink_unplugged_d", { sn: reg })}/>`);
    // Another ST-Link is plugged in (decision 251): say which, and offer it -
    // the registration window lists it, the column must not look blind.
    for (const o of probes) {
      d.vals.push(html`<span class="stother" data-stother=${o.sn}>${T("conn.stlink_other", { sn: tail8(o.sn) })}</span>`);
      pushBoardState(d, o);
      d.vals.push(html`<button data-stlinkpick=${o.sn} onClick=${() => select(o.sn)}>${T("conn.stlink_switch")}</button>`, html`<${BlinkBtn} sn=${o.sn}/>`);
    }
    const why = probes.length ? T("conn.stlink_other_d", { sn: reg, other: probes.map(o => tail8(o.sn)).join(", ") }) : T("conn.stlink_unplugged_d", { sn: reg });
    return [Object.assign(d, { ok: false, busy: !!st.busy, retry, why })];
  }
  // Step 1 says only whether the ST-Link is there and its board powered
  // (decision 223): no 不是同一块板 and no BOR word here. A board swapped behind
  // the control port is re-identified by the server (reid.go); BOR is set
  // without a prompt and a failure goes to the log.
  pushBoardState(d, p);
  return [Object.assign(d, { ok: !!p.powered, why: p.powered ? "" : T("conn.stlink_no_power") })];
}

const reservedConnRow = () => ({ key: "instrument", label: "conn.instrument", title: "conn.instrument_d", cls: "reserved",
  vals: [{ text: T("conn.reserved") }] });

// Station 1's control port as registered, and the board on it (C.3.6 「左 · 接线」).
function ctlConnRow() {
  const d = { key: "control", label: "line.gear.control", title: "conn.rs232_d", vals: [] };
  const reg = rdRec.control || "";
  if (!reg) { d.vals.push({ text: T("conn.ctl_unreg") }); return d; }
  // Only the port's name; the board's time is the line under it (user
  // 2026-12-07: 「控制口那只显示 com 口名字和系统时间」). No ID at all, not even on
  // the hover (user 2026-12-01: 「232口不用任何id」, decision 264): the board's
  // UID is in 「连着电脑的板子」. The firmware version on the hover.
  const txt = reg === "sim" ? T("line.set.sim") : reg;
  const full = state.connected ? T("conn.ctl_fw", { fw: (state.firmware || "?") + (state.knxTx ? " " + knxTxWord(state.knxTx) : "") }) : "";
  d.vals.push({ text: txt, full: full || undefined, attrs: { "data-ctl": reg } });
  // Not connected: the one short exact word for why the station cannot reach the
  // board (占用 / 打不开 / 没应答 / 不是工装固件 / 空片), the specifics behind a "?"
  // (the COM3 incident, 2026-12-04, line.go cantOpen / unidentified, decision 213).
  const t = rdTile || {};
  if (!state.connected && t.why_short) {
    d.vals.push(html`<span class="stword" data-ctlstate="">${t.why_short}</span>`, html`<${Qmark} tip=${t.why}/>`);
  }
  // Open but silent for more than 5 s: the board is gone or hung (decision 224).
  // Still sending lines but answering no command: its command loop is starved
  // by what a test floods the line with, not dead (decision 261).
  const quiet = state.connected ? (connInfo.ctl_quiet_ms ?? -1) : -1;
  const silent = quiet > 5000;
  const heard = connInfo.ctl_heard_ms ?? -1;
  const busy = silent && heard >= 0 && heard < 2000;
  const silentWhy = busy ? T("conn.ctl_busy_d", { s: Math.round(quiet / 1000) }) : T("conn.ctl_silent_d", { s: Math.round(quiet / 1000) });
  if (silent) {
    d.vals.push(html`<span class="stword bad" data-ctlstate=${busy ? "busy" : "silent"}>${T(busy ? "conn.ctl_busy" : "conn.ctl_silent")}</span>`,
      html`<${Qmark} tip=${silentWhy}/>`);
  }
  // What the registered ST-Link saw of the silent board (decision 262).
  const hw = silent && connInfo.hang ? hangWord(connInfo.hang) : null;
  if (hw) {
    d.vals.push(html`<span class=${"stword" + (hw.bad ? " bad" : "")} data-ctlhang=${connInfo.hang.word}>${hw.text}</span>`);
    if (hw.tip) { d.vals.push(html`<${Qmark} tip=${hw.tip}/>`); }
  }
  // 重试 is 自动找 (decision 263): our own handle on the port is closed, every
  // port is asked again and the one fixture that answers is registered.
  const retry = reg === "sim" ? undefined : async () => {
    const j = await api("/st/1/api/match/control", {});
    if (j.error) {
      const tried = (j.tried || []).map(x => x.com + ": " + x.why).join("; ");
      showMessage(tried ? T("html.ctl_auto_tried", { error: j.error, tried }) : j.error, true);
      return;
    }
    const r = await api("/api/stations/set", { n: 1, control: j.found });
    if (r.error) { showMessage(r.error, true); }
    await pollStation1();
    refreshConnRows(true);
  };
  return Object.assign(d, { ok: state.connected && !state.linkError && !silent, retry,
    why: state.connected ? (silent ? silentWhy + (hw ? " · " + hw.text : "") : (state.linkError || "")) : (t.why || t.why_short || T("conn.ctl_wait")) });
}

// 「连着电脑的板子」 (decision 264): every real board this PC sees, one row each,
// named by its UID, from GET /api/conn's seen (seenboards.go). A board seen only
// on USB shows the UID remembered for its USB serial; with none it says
// UID 未知, with several it lists them and says it cannot tell, the reason
// behind a "?" (the serial is computed from the UID and cannot be reversed).
function SeenBoards() {
  const rows = connInfo.seen || [];
  const via = r => [r.ctl ? T("conn.seen_ctl", { com: r.ctl }) : "", r.sn ? T("conn.seen_st", { sn: tail8(r.sn) }) : "",
    r.usb ? T("conn.seen_usb", { com: r.usb }) : ""].filter(Boolean).join(" · ");
  const known = r => !!(r.uid && !r.remembered);
  const uidPart = r => {
    if (r.uid) {
      return html`<span class="mono" data-seenuid=${r.uid} title=${r.remembered ? T("conn.seen_remembered_d", { serial: r.serial || "" }) : undefined}>${r.uid}</span>`;
    }
    if ((r.maybe || []).length) {
      return html`<span>${r.maybe.map(u => html`<div class="mono" data-seenmaybe=${u}>${u}</div>`)}<span class="bad" data-seenambig="">${T("conn.seen_maybe")}</span>${
        Help(T("conn.seen_maybe_d", { serial: r.serial || "", com: r.usb || "" }))}</span>`;
    }
    return html`<span><span class="bad" data-seenunknown=${r.serial || ""}>${T("conn.seen_unknown")}</span>${
      Help(T("conn.seen_unknown_d", { serial: r.serial || "", com: r.usb || "" }))}</span>`;
  };
  return html`<div id="seenboards" class="rdstep">
    <div class="step stepn">${T("conn.seen")}${Help(T("conn.seen_hint"))}</div>
    ${!rows.length ? html`<div class="hint" data-seennone="">${T("conn.seen_none")}</div>` : rows.map(r => html`<div class="seenrow" data-seen=${r.uid || r.serial || ""}>
      <span class=${"dot" + (known(r) ? " ok" : "")}></span>${uidPart(r)}
      <span></span><span class="hint">${via(r)}</span>
    </div>`)}
  </div>`;
}

// hangWord words the ST-Link's look at a silent board (hangcheck.go).
function hangWord(h) {
  const tip = h.regs ? T("conn.hang_d", { regs: h.regs }) : "";
  switch (h.word) {
    case "checking": return { text: T("conn.hang.checking") };
    case "run": return { text: T("conn.hang.run"), tip };
    case "fault": return { text: T("conn.hang.fault", { fault: h.fault || "?", pc: h.pc || "?" }), tip, bad: true };
    case "halted": return { text: T("conn.hang.halted"), tip, bad: true };
    case "noread": return { text: T("conn.hang.noread"), tip: T("conn.hang.noread_d", { detail: h.detail || "" }), bad: true };
  }
  return null;
}

// The 烧录最新工装固件 button of R&D step 2: disabled once pressed until the tile
// says it is flashing. 「换成本包的 X」 when the board is newer than this package.
function FlashBtn({ t, onFlash }) {
  const [pressed, setPressed] = useState(false);
  // A press the server did not take (or a flash that ended) must not leave the
  // button dead until the page is reloaded: it comes back after 5 s unless the
  // tile says flashing (decision 229, found by the simulated world).
  const press = () => { setPressed(true); setTimeout(() => setPressed(false), 5000); onFlash(); };
  return html`<button data-flash="1" disabled=${pressed || t.state === "flashing" || !t.want}
    title=${t.want ? T("conn.seen.flash_hint", { v: t.want }) : T("line.why.no_image")}
    onClick=${press}>${t.state === "flashing" ? T("conn.seen.flashing")
      : boardNewer(t) ? T("line.btn.replace", { v: t.want }) : T("rd.flash_offer")}</button>`;
}

// SwdPick: the SWD clock for flashing, beside 烧录. It belongs to the registered
// ST-Link: each probe's clock is recorded by its serial number on the server
// (/api/stlink/swd, src/stlink freq.go) and looked up when that probe flashes;
// a probe with no record runs at the default. There is no clock for all probes
// (user 2026-12-12).
let rdSwd = { sn: "", khz: 0, loading: "" };
function SwdPick() {
  const sn = rdRec.stlink || "";
  if (sn && rdSwd.sn !== sn && rdSwd.loading !== sn) {
    rdSwd.loading = sn;
    api("/api/stlink/swd?sn=" + encodeURIComponent(sn)).then(j => {
      if (j && j.khz && (rdRec.stlink || "") === sn) { rdSwd = { sn, khz: j.khz, def: j.default, loading: "" }; refreshConnRows(true); }
    });
  }
  const khz = rdSwd.sn === sn ? rdSwd.khz : 0;
  const pick = async e => {
    const k = Number(e.currentTarget.value);
    const j = await api("/api/stlink/swd", { sn, khz: k });
    if (j && j.error) { showMessage(j.error, true); return; }
    rdSwd = Object.assign({}, rdSwd, { sn, khz: k, loading: "" });
  };
  return html`<select data-swd="" disabled=${!sn || !khz} value=${String(khz || "")} onChange=${pick} style=${selWidth([T("rd.swd_1"), T("rd.swd_4"), T("rd.swd_8")])}>
    <option value="1000">${T("rd.swd_1")}</option><option value="4000">${T("rd.swd_4")}</option><option value="8000">${T("rd.swd_8")}</option></select>${Help(T("rd.swd_hint", { def: rdSwd.def ? String(rdSwd.def / 1000) : "…" }))}`;
}

// R&D's wiring column is three gated steps (decisions 225, 227): 1 ST-Link,
// 2 控制口（RS232）, 3 其余端口. Without the chosen ST-Link and a powered board
// behind it the column is in the offline mode: steps 2-3 grey, nothing
// connected (the server's rdAttach lets everything go). The simulated board has
// no ST-Link and goes straight to step 2.
let rdFlashSince = 0;                     // when the header first showed 正在烧录 (decision 225)

// The flash success notice stays ~10 s so a person can read it (decision 219).
// flashedActive tracks when a given version was first seen; the once-a-second
// poll redraws, so it clears itself after the window.
let flashedSeen = { ver: "", at: 0 };
function flashedActive(ver) {
  if (!ver) { flashedSeen = { ver: "", at: 0 }; return false; }
  if (flashedSeen.ver !== ver) { flashedSeen = { ver, at: Date.now() }; }
  return Date.now() - flashedSeen.at < 10000;
}

// The first two numbers name one set of panel and firmware (decision 120): a
// board on the same set may be used and is offered the upgrade; another set
// must be flashed first (decision 227).
const verSet = v => String(v || "").split(".").slice(0, 2).join(".");
function fwVerdict(fw, want) {
  if (!want || fw === want) { return "same"; }
  return fw && verSet(fw) === verSet(want) ? "upgrade" : "must";
}

// The simulated board was chosen as station 1's board (the ST-Link row of the
// registration, user 2026-12-16): no ST-Link, the simulated control port.
const rdSimChosen = () => (rdRec.control || "") === "sim" && !rdRec.stlink;

// rdSteps derives the steps' state from the polled data (connInfo.stlink,
// rdTile, rdRec, state): what each step is ("show" / "gate") and the values
// the bodies need.
function rdSteps() {
  const st = connInfo.stlink || {};
  const det = connInfo.detect || {};   // the cached ST-Link detection (decision 219)
  const reg = rdRec.stlink || "";
  const probes = st.probes || [];
  const probe = reg ? probes.find(x => x.sn === reg) : null;
  const powered = !!(probe && probe.powered);
  const detecting = !!det.running;
  // The simulated board behind a (test) ST-Link is treated as a real one (decision 229).
  const sim = ((rdRec.control || "") === "sim" || state.port === "sim") && !reg;
  const connected = !!state.connected;
  const t = rdTile || {};
  const want = t.want || "";
  const flashing = t.state === "flashing";
  const flashed = flashedActive(t.flashed) ? t.flashed : "";
  const verdict = connected ? fwVerdict(state.firmware, sim ? "" : want) : "";
  // Offline (decision 227): no ST-Link chosen, it is not plugged in, or its board has no power.
  const offline = !sim && (!reg || !probe || !powered);
  const S = { sim, powered, probe, reg, connected, want, flashing, flashed, detecting, det, verdict, offline,
    skip: false, fwShipped: verdict === "same" };
  S.step2 = offline ? "gate" : "show";
  S.step3 = connected && verdict !== "must" ? "show" : (connected ? "fw" : "gate");
  return S;
}

// stepGate wraps a step: its heading (with a "?" hint), then its body when it is
// enabled, or 「先完成第 X 步」/「已跳过」 when it is not.
function stepGate(n, title, hint, kind, body, side) {
  return html`<div id=${"rdstep" + n} class=${"rdstep" + (kind === "show" ? "" : " rdgate")}>
    <div class="step stepn" data-rdstep=${n}>${T(title)}${hint ? Help(hint) : null}${side ? html`<span class="stepside">${side}</span>` : null}</div>
    ${kind === "show" ? body : html`<div class="rdgated">${kind === "skip" ? T("rd.skipped") : kind === "fw" ? T("rd.gated_fw") : T("rd.gated", { n: n - 1 })}</div>`}
  </div>`;
}

// Step 1 body: the one ST-Link row (stlinkConnRows); with no ST-Link plugged in,
// also the note that steps 1-2 are skipped and RS232 is checked instead.
function step1Body(S) {
  const kids = stlinkConnRows().map(d => html`<${ConnRow} key=${d.key} d=${d}/>`);
  if (S.offline) { kids.push(html`<div class="rdskiprow" data-rdoffline=""><span class="bad">${T("rd.offline")}</span>${Help(T("rd.offline_d"))}</div>`); }
  return kids;
}

// 重新检测 beside 接线 (decision 224): every row asked again, in the order of the
// steps - the ST-Link list, the chip behind it, the control port (pt.id), the
// serial ports, the converters, the board's address, the KNX interfaces. What
// is not found says 未连接 / 没应答, never the last thing seen.
let rdChecking = false;
// auto: the check every page open runs (decisions 227, 247): everything is
// looked for again - a row not found says 未连接 - except while a test runs on
// some port: finding the address and the converters starts a session / sends
// code words on the board's ports, and tests on other ports run in parallel.
async function rdRecheckAll(auto) {
  if (rdChecking) { return; }
  rdChecking = true; refreshConnRows(true);
  try {
    // On the simulated board no real ST-Link or KNX interface is looked for.
    const sim = rdSimChosen();
    connInfo = await api("/api/conn", sim ? {} : { stlink: true });
    refreshConnRows(true);
    if (rdRec.stlink) { await api("/api/line/act", { n: 1, act: "redetect" }); }
    const anyRun = typeof libData !== "undefined" && (!!libData.running || Object.keys(libData.runs || {}).length > 0);
    connInfo = await api("/api/conn", { ctl: true, ip: !auto || !anyRun });
    await refreshState();
    await loadPorts();
    refreshConnRows(true);
    const busy = typeof libRunning === "function" && libRunning();
    if (state.connected && !busy && !(connInfo.match || {}).sim && (!auto || !anyRun)) {
      const j = await api("/api/match", { fresh: !auto });
      if (j && !j.error) { connInfo.match = j.match; }
    }
    if (typeof knxRescan === "function" && !sim) { await knxRescan(false, !!auto); }
    await afterGear();
  } finally { rdChecking = false; if (auto) { rdAutoDone = true; } refreshConnRows(true); }
}
// The page-open check has run once (tests wait for it before counting what menus send).
let rdAutoDone = false;
function redetectBtn() {
  return html`<button class="redetect" data-redetect="" disabled=${rdChecking} onClick=${() => rdRecheckAll(false)}>${
    T(rdChecking ? "rd.rechecking" : "rd.redetect")}</button>${Help(T("rd.redetect_hint"))}`;
}
// The board's firmware, handled beside the version in the header (decision 225):
// connected with a fixture that is not this package's (older, newer, no
// readable version), or not connected because the chip has no usable fixture -
// a red word and 烧录 through the ST-Link; while flashing the seconds; after it
// the one-time notice; a failure says so with the reason behind the "?".
function FwHeadAction() {
  // The simulated board behind a (test) ST-Link is a real one here too (decision 229).
  if (typeof rdTile === "undefined" || (state.port === "sim" && !rdRec.stlink)) { return null; }
  const t = rdTile || {}, det = connInfo.detect || {}, want = t.want || "";
  if (t.state === "flashing") {
    if (!rdFlashSince) { rdFlashSince = Date.now(); }
    return html`<span class="fwhead" data-fwhead="flashing">${T("rd.flashing")} ${Math.round((Date.now() - rdFlashSince) / 1000)} s</span>`;
  }
  rdFlashSince = 0;
  const flashed = flashedActive(t.flashed) ? t.flashed : "";
  if (flashed) { return html`<span class="fwhead ok" data-fwhead="flashed">${T("rd.flashed", { v: flashed })}</span>`; }
  const connected = !!state.connected;
  const verdict = connected ? fwVerdict(state.firmware, want) : "";
  const old = verdict === "upgrade" || verdict === "must";
  // A failed flash stays said while the board is not (yet) back on RS232.
  const none = !connected && ((det.done && det.state === "needflash") || !!det.flash_err);
  if (!old && !none) { return null; }
  const st = connInfo.stlink || {}, reg = rdRec.stlink || "";
  const probe = reg ? (st.probes || []).find(x => x.sn === reg) : null;
  const canFlash = !!(probe && probe.powered);
  const failed = det.flash_err ? localize(det.flash_err) : "";
  const word = failed ? T("rd.flash_failed") : verdict === "upgrade" ? T("rd.fw_upgrade") : verdict === "must" ? T("rd.fw_must") : T("rd.fw_none");
  const flash = async () => { const j = await api("/api/line/act", { n: 1, act: "flash" }); if (j && j.error) { showMessage(j.error, true); } };
  return html`<span class="fwhead" data-fwhead=${old ? "old" : "none"}>
    ${word ? html`<span class=${verdict === "upgrade" && !failed ? "warn" : "bad"}>${word}</span>` : null}${failed ? html`<${Qmark} tip=${failed}/>` : (none && det.why ? html`<${Qmark} tip=${localize(det.why)}/>` : null)}
    ${canFlash ? html`<${FlashBtn} t=${Object.assign({}, t, { state: t.state === "flashing" ? "flashing" : "needflash" })} onFlash=${flash}/><${SwdPick}/>`
      : html`<span class="sub">${T("rd.fw_need_stlink")}</span>`}
  </span>`;
}

// Step 3 body: the control port found by the board's UID, and the board's clock.
// No ST-Link and nothing found on RS232: stop here (user 2026-12-07).
function step3Body(S) {
  if (S && !S.skip && !S.connected && S.detecting) {
    return html`<div class="rdfw" data-rdfind="running">${T("rd.autofind")}</div>`;
  }
  if (S && !S.skip && !S.connected && S.det && S.det.done && S.reg && !S.flashing) {
    // The ST-Link sees the board, but no serial port answered pt.id with its UID.
    const tip = S.det.state === "needflash" ? T("rd.rs232_none_fw") : S.det.state === "unpowered" ? T("conn.stlink_no_power") : T("rd.rs232_none_wire");
    return html`<div class="rdfw" data-rdstop="rs232"><span class="dot"></span><span class="bad">${T("conn.port_gone")}</span>${Help(tip)}</div>`;
  }
  return [html`<div id="ctlrow"><${ConnRow} d=${ctlConnRow()}/></div>`, html`<${BoardClock}/>`];
}

// Step 4 body: the rest of the ports, grouped by machine (decision 163).
function step4Body() {
  const group = (k, title, rows) => html`<div class="cgroup" data-cgroup=${k}><div class="cghead">${T(title)}</div>${
    rows.map(d => html`<${ConnRow} key=${d.key} d=${d}/>`)}</div>`;
  return html`<div id="connrows">
    ${group("dut", "line.gear.blk.dut", CONN_LINKS.map(linkConnRow))}
    ${group("ref", "line.gear.blk.ref", [refConnRow()])}
    ${group("pc", "line.gear.blk.pc", [knxConnRow(), reservedConnRow()])}
  </div>`;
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
  // The KNX row follows a change between the simulated board and a real one.
  if (typeof knxUsbLoad === "function") { knxUsbLoad(); }
}
$("#connzone").title = T("conn.zone_hint");
$("#connzone").onclick = e => {
  // The panel address at the bottom is text to read or copy, not a control (decision 231).
  if (EMBED || e.target.closest("button, select, input, a, option, #leftgrip, #panaddr")) { return; }
  gearModal(1, afterGear);
};

// The whole zone is one Preact window; a redraw only patches what changed, so an
// open dropdown stays open. What follows a change (the shell, a fresh port) runs only then.
let refWasConnected = false;

function refreshConnRows(force) {
  const eth = JSON.stringify(connInfo.boardIP || state.boardIP || {});
  const sig = JSON.stringify([state.connected, state.port, Object.keys(state.links || {}),
    Object.keys(state.links || {}).map(k => (linkNow(k) || {}).error || ""),
    (allPorts || []).map(p => p.name), connInfo.ref, connInfo.stlink, (connInfo.ctl_quiet_ms ?? -1) > 5000, rdChecking, connInfo.detect || null, eth, LANG, rdTile, rdRec, state.firmware, state.linkError,
    connInfo.match ? [connInfo.match.running, connInfo.match.at, connInfo.match.error] : null, freshPorts,
    !!(typeof stageCfgs !== "undefined" && stageCfgs && stageCfgs.ref_unused), connInfo.usb || null, connInfo.seen || null]);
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
  // The header's firmware action reads the same state (decision 225).
  if (typeof renderHeader === "function") { renderHeader(); }
}

// The clock line under the control port.
function BoardClock() {
  const c = connInfo.clock;
  const text = !state.connected ? "" : !c ? T("conn.clock_wait") : c.error ? T("conn.clock_err", { error: c.error })
    : T("conn.clock", { date: c.date, time: c.time }) + (c.init ? "" : " " + T("conn.clock_unset"));
  return html`<div id="boardclock" class=${"sub mono" + (state.connected && c && c.error ? " bad" : "")}>${text}</div>`;
}

// R&D's connection column is four gated steps (decision 219): 1 ST-Link, 2 固件,
// 3 控制口（RS232）, 4 其余端口. Each step opens only once the one before it is done.
function ConnZone() {
  const S = rdSteps();
  return [
    html`<div class="step stepn wirehead">${T("conn.wiring")}<span class="stepside">${redetectBtn()}</span></div>`,
    html`<div id="rdstep1" class="rdstep"><div class="step stepn" data-rdstep="1">${T("rd.step1")}${
      Help(T("rd.step1_hint"))}</div>${step1Body(S)}</div>`,
    stepGate(2, "rd.s2", T("rd.s2_hint"), S.step2, step3Body(S)),
    stepGate(3, "rd.s3", T("conn.title_hint"), S.step3, step4Body()),
    html`<${SeenBoards}/>`,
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
    // Station 1 connects and drops by itself (line.go rdAttach); another board
    // on the same control port changes the firmware or UID (reid.go) - the page
    // takes the new state then, not only on connect (decision 224).
    if ("connected" in connInfo && connInfo.connected !== !!state.connected) { await refreshState(); }
    else if (state.connected && connInfo.firmware && connInfo.firmware !== state.firmware) { await refreshState(); }
    // The normal and the KNX TX test build of one version swapped by a flash.
    else if (state.connected && "knx_tx" in connInfo && (connInfo.knx_tx || "") !== (state.knxTx || "")) { await refreshState(); }
    if (++connPortTick % 3 === 0 && !rdChecking) { await loadPorts(); }
    // A finished match may have bound RS485 on the server: take the state with it.
    const at = (connInfo.match || {}).at || 0;
    if (at && at !== matchSeenAt) { matchSeenAt = at; matchBase = null; freshPorts = []; await refreshState(); }
    refreshConnRows(false);   // the clock and the counts change every second
    watchReplug();
  } catch (e) { /* the panel process went away; the next poll says so */ }
  connPolling = false;
}

let connPortTick = 0;
refreshConnRows(true);
setInterval(pollConn, 1000);
// Every open or refresh of the page checks everything again, from the ST-Link
// on (decision 227); the first poll fills the registration first.
if (!EMBED) { setTimeout(async () => { await pollConn(); rdRecheckAll(true); }, 800); }
