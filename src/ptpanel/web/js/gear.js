"use strict";

// One station's wiring registration window (PORTTOOL-FLOW.md C.3.10 「接线登记」),
// opened from the big screen's left column and from R&D's connection zone (R&D
// is station 1). Uses T, $, the page's own api() and pv.js; every page has
// #lnmodal / #lnbox.

const tail8 = uid => (uid ? "…" + uid.slice(-8) : "");

// Qmark: a small "?" that hides a detail (decision 213, extended to the whole
// panel by decision 216). A short exact state word, a parameter label, a block
// heading, a column head or a button keeps the "?" next to it; a hover, a keyboard
// focus or a tap shows the detail (touch screens are on the line). tip is the
// already-worded text (user 2026-12-04 「边上可以用一个小问号将具体原因隐藏，鼠标移
// 上去才显示」; 「这种小的灰色字全部做成自动隐藏的，用一个问号…所有的位置都是」).
// One shared implementation; no per-card tooltip code.
function closeAllQtips() {
  document.querySelectorAll(".qmark.open").forEach(q => q.classList.remove("open"));
  document.querySelectorAll(".qtip[style*='display']").forEach(t => { t.style.display = ""; });
}
// Tap elsewhere closes an open tip. A Preact Qmark stops its own click from
// reaching here (it toggles itself); a static "?" in a page's shell HTML (e.g.
// index.html's raw-send help) has no handler, so toggle it here instead.
if (!window.__qtipDocClose) {
  window.__qtipDocClose = true;
  document.addEventListener("click", e => {
    const q = e.target.closest(".qmark");
    if (!q) { closeAllQtips(); return; }
    const on = q.classList.contains("open");
    closeAllQtips();
    if (!on) { q.classList.add("open"); }
  });
}
// Keep the whole tip in sight (decision 231): measured while shown, inside
// the window and every box around it that clips (a dialog, a scrolled list).
// Near the top it opens below the "?"; near a side it moves toward the middle.
function qtipPlace(el) {
  if (!el) { return; }
  el.style.display = "block";
  el.style.top = ""; el.style.bottom = "";
  el.style.transform = "translateX(-50%)";
  const m = 8;
  let L = m, R = window.innerWidth - m, Tp = m, B = window.innerHeight - m;
  for (let a = el.parentElement.parentElement; a && a !== document.body; a = a.parentElement) {
    const cs = getComputedStyle(a);
    if (cs.overflowX === "visible" && cs.overflowY === "visible") { continue; }
    const rr = a.getBoundingClientRect();
    L = Math.max(L, rr.left + 4); R = Math.min(R, rr.right - 4); Tp = Math.max(Tp, rr.top + 4); B = Math.min(B, rr.bottom - 4);
  }
  let r = el.getBoundingClientRect();
  if (r.top < Tp) {
    el.style.bottom = "auto"; el.style.top = "calc(100% + 7px)";
    r = el.getBoundingClientRect();
    // Below does not fit either: whichever side has more room.
    if (r.bottom > B && (el.parentElement.getBoundingClientRect().top - Tp) > (B - el.parentElement.getBoundingClientRect().bottom)) {
      el.style.top = ""; el.style.bottom = "";
    }
    r = el.getBoundingClientRect();
  }
  let dx = 0;
  if (r.right > R) { dx = R - r.right; }
  if (r.left + dx < L) { dx = L - r.left; }
  if (dx) { el.style.transform = `translateX(calc(-50% + ${Math.round(dx)}px))`; }
}
// The "?" written straight into a page's HTML (index.html's raw-command help)
// is placed the same way when the pointer comes onto it (decision 231).
if (!window.__qtipHover) {
  window.__qtipHover = true;
  document.addEventListener("mouseover", e => {
    const q = e.target.closest && e.target.closest(".qmark");
    if (q && !q.contains(e.relatedTarget)) { qtipPlace(q.querySelector(".qtip")); }
  });
  document.addEventListener("mouseout", e => {
    const q = e.target.closest && e.target.closest(".qmark");
    if (q && !q.contains(e.relatedTarget) && !q.classList.contains("open")) { const t = q.querySelector(".qtip"); if (t) { t.style.display = ""; } }
  });
}
function Qmark({ tip }) {
  if (!tip) { return null; }
  const tipRef = useRef(null);
  const place = () => qtipPlace(tipRef.current);
  const close = e => {
    e.currentTarget.classList.remove("open");
    const el = tipRef.current;
    if (el) { el.style.display = ""; }
  };
  const toggle = e => {
    e.stopPropagation();
    const on = e.currentTarget.classList.contains("open");
    closeAllQtips();
    if (!on) { e.currentTarget.classList.add("open"); place(); }
  };
  return html`<span class="qmark" tabindex="0" role="button" aria-label=${tip}
    onClick=${toggle} onMouseEnter=${place} onMouseLeave=${close} onFocus=${place} onBlur=${close}
    onKeyDown=${e => { if (e.key === "Enter" || e.key === " ") { toggle(e); } else if (e.key === "Escape") { close(e); } }}
    >?<span class="qtip" ref=${tipRef}>${tip}</span></span>`;
}
// fmtBytes and fmtRate: every size and every transfer rate on every page is
// worded here, in bytes - B, KB, MB, 1 KB = 1024 bytes (decision 253).
function fmtBytes(n) {
  n = Number(n) || 0;
  if (n >= 1048576) { return (n / 1048576).toFixed(1) + " MB"; }
  if (n >= 1024) { return (n / 1024).toFixed(1) + " KB"; }
  return Math.round(n) + " B";
}
function fmtRate(bytesPerSec) { return fmtBytes(bytesPerSec) + "/s"; }

// Help: the "?" for a grey explanatory hint (decision 216). Same component as
// Qmark; a distinct name marks "this used to be a small grey hint line". Accepts
// either a string or {tip} so cards can write ${Help("...")} or <${Help} tip=.../>.
function Help(arg) { const tip = typeof arg === "string" ? arg : (arg && arg.tip); return tip ? html`<${Qmark} tip=${tip}/>` : null; }
// HelpSlot: a "?" that comes and goes with the state keeps its place while it
// has nothing to say - an invisible "?" of the same size - so nothing beside it
// moves when a click makes it appear (user 2026-12-16).
function HelpSlot(tip) { return tip ? Help(tip) : html`<span class="qmark qslot" aria-hidden="true">?</span>`; }
// selWidth: the fixed width of a parameter dropdown, one character more than
// its longest option (a CJK character counts two), plus room for the arrow
// (decision 217). Used as style=${selWidth(labels)}.
function selWidth(labels) {
  const n = Math.max(1, ...labels.map(t => [...String(t)].reduce((a, c) => a + (c.charCodeAt(0) > 0x2e7f ? 2 : 1), 0)));
  return "width:calc(" + (n + 1) + "ch + 30px)";
}
// inWidth: a parameter box longer than the standard one (it holds 100000) when
// its default is longer: one character more than the default (decision 217).
function inWidth(def) {
  const n = String(def ?? "").length;
  return n > 6 ? "width:calc(" + (n + 1) + "ch + 16px)" : undefined;
}
// titleMark prefixes the browser tab title with the test-instance mark so a
// test instance is told apart at a glance (decision 214). Pages that set their
// own title (line.js, usbrun.js) pass it through here.
function titleMark(s) { return (typeof TEST_INSTANCE !== "undefined" && TEST_INSTANCE) ? T("html.test_instance") + " \u00b7 " + s : s; }

// On every page (R&D, line, USB): a test instance marks its tab title and shows
// a visible 「测试实例」 bar at the top (decision 214, gear.js is loaded by all
// three pages). The real panel shows neither.
(function () {
  if (typeof TEST_INSTANCE === "undefined" || !TEST_INSTANCE) { return; }
  const put = () => {
    document.title = titleMark(document.title);
    if (document.getElementById("testbadge")) { return; }
    const bar = document.createElement("div");
    bar.id = "testbadge";
    bar.textContent = T("html.test_instance");
    document.body.insertBefore(bar, document.body.firstChild);
  };
  if (document.body) { put(); } else { document.addEventListener("DOMContentLoaded", put); }
})();

// verCmp compares dotted version numbers: <0 when a is older than b, >0 when newer.
function verCmp(a, b) {
  const x = String(a).split("."), y = String(b).split(".");
  for (let i = 0; i < Math.max(x.length, y.length); i++) {
    const d = (parseInt(x[i], 10) || 0) - (parseInt(y[i], 10) || 0);
    if (d) { return d; }
  }
  return 0;
}
// The board's fixture is a build for another KNX TX circuit (pt.id knx_tx=,
// ptproto.ID.KNXTx). It has the same version number as the normal build this
// package ships, so it is said right after the version wherever that shows
// (PORTTOOL-FLOW C.3.6 「顶栏」); never a reason to offer a flash.
function knxTxWord(v) {
  return !v ? "" : v === "idle_high" ? T("fw.knx_tx.idle_high") : T("fw.knx_tx.other", { v });
}
function knxTxHint(v) {
  return !v ? "" : v === "idle_high" ? T("fw.knx_tx.idle_high_d") : T("fw.knx_tx.other_d", { v });
}
// KnxTxTag: the word and its "?", for beside a version on screen.
function KnxTxTag({ v }) {
  if (!v) { return null; }
  return html`<span class="knxtx" data-knxtx=${v}>${" " + knxTxWord(v)}</span>${Help(knxTxHint(v))}`;
}
// What a tile says is on its board: the fixture version, older or newer than the
// one this package ships, none, an empty chip; the KNX TX variant after it.
function fwText(t) {
  if (t.fw === "blank") { return T("line.fw.blank"); }
  if (t.fw === "unknown") { return T("line.fw.unknown"); }
  if (!t.fw) { return T("line.fw.none"); }
  const knx = t.knx_tx ? " " + knxTxWord(t.knx_tx) : "";
  if (t.want && t.fw !== t.want) { return T(verCmp(t.fw, t.want) > 0 ? "line.fw.newer" : "line.fw.old", { v: t.fw }) + knx; }
  return t.fw + knx;
}
// boardNewer: the board runs a fixture newer than the one this package ships.
const boardNewer = t => !!(t.want && t.fw && t.fw !== "blank" && verCmp(t.fw, t.want) > 0);

// A menu under anchor: items are [label, f]; any click closes it.
function popMenu(anchor, items) {
  document.querySelectorAll(".popmenu").forEach(x => { pvRender(null, x); x.remove(); });
  const m = document.createElement("div"), r = anchor.getBoundingClientRect();
  m.className = "popmenu";
  m.style.left = (r.left + scrollX) + "px"; m.style.top = (r.bottom + scrollY + 4) + "px";
  const close = () => { pvRender(null, m); m.remove(); };
  document.body.appendChild(m);
  pvRender(items.map(([label, f]) => html`<div onClick=${e => { e.stopPropagation(); close(); f(); }}>${label}</div>`), m);
  // Kept inside the window when the anchor sits near its right edge.
  const over = r.left + m.offsetWidth - (innerWidth - 8);
  if (over > 0) { m.style.left = Math.max(8, r.left - over) + scrollX + "px"; }
  setTimeout(() => document.addEventListener("click", close, { once: true }));
}
// The window #lnbox shows vnode; fit sizes it to its content.
function modal(vnode, fit) {
  $("#lnbox").classList.toggle("fit", !!fit);
  pvRender(vnode, $("#lnbox"));
  $("#lnmodal").classList.add("open");
}
function closeModal() { $("#lnmodal").classList.remove("open"); pvRender(null, $("#lnbox")); }

// The window closes when the person clicks the dimmed backdrop (outside the box)
// or presses Esc; a click inside #lnbox never closes it (decision 219, user
// 2026-12-07: 「接线登记，可以做到我点击窗口外，自动关闭么？」). All three pages
// share this gear.js modal. Set up once; the backdrop is #lnmodal, the box #lnbox.
if (!window.__modalOutside) {
  window.__modalOutside = true;
  document.addEventListener("mousedown", e => {
    const md = document.getElementById("lnmodal");
    if (md && md.classList.contains("open") && e.target === md) { closeModal(); }
  });
  document.addEventListener("keydown", e => {
    const md = document.getElementById("lnmodal");
    if (e.key === "Escape" && md && md.classList.contains("open")) { closeModal(); }
  });
}

// The test type chip every page starts its top bar with (C.3.6, C.3.9 「USB 陪跑页」, C.3.10).
const TYPE_PAGES = { rd: "/st/1/", line: "/", usb: "/usb.html" };
const TYPE_NAMES = { rd: "line.type.rd", line: "line.type.line", usb: "line.type.usb" };
async function setType(t) {
  const ui = Object.assign({}, ((await api("/api/memo")) || {}).ui || {}, { type: t });
  await api("/api/memo", { section: "ui", cells: ui });
  location.href = TYPE_PAGES[t];
}
const typeMenu = (anchor, cur) => popMenu(anchor, ["rd", "line", "usb"].map(t => [T(TYPE_NAMES[t]), () => cur !== t && setType(t)]));
const TypeChip = ({ cur }) => [html`<span class="lab">${T("line.chip.type")}</span>`, html`<b>${T(TYPE_NAMES[cur])}</b>`, html`<span class="lab">▾</span>`];
// The chip of a page whose top bar is static markup (the big screen, the USB page).
function typeChip(cur) {
  const tc = $("#typechip");
  pvRender(html`<${TypeChip} cur=${cur}/>`, tc);
  tc.onclick = () => typeMenu(tc, cur);
}

// The rows of one station's wiring. d: its panel's /api/conn, /api/state and
// /api/ports, its /api/stations record, its big-screen tile, ref_unused.
function gearRows(d) {
  const cn = d.conn || {}, st = d.state || {}, tile = d.tile || {}, rec = d.rec || {};
  const peers = (st.saved || {}).peers || {};
  const usbSerial = (cn.usb || {}).board_serial || "";
  const usbOn = !!usbSerial && ((cn.boardIP || {}).sim || (d.ports || []).some(p => p.serial === usbSerial));
  const ip = cn.boardIP || {};
  const ref = cn.ref || {};
  const probes = ((cn.stlink || {}).probes || []);
  const knxCur = ((d.knx || {}).ifaces || []).find(x => x.id === (d.knx || {}).pick) || null;
  // The simulated board is chosen in the ST-Link row (user 2026-12-16: 「stlink
  // 可以选模拟板（从 rs232 移出来）」): its control port is the simulated one and
  // is not changed on its own; every other row follows the simulated board.
  const sim = rec.control === "sim" && !rec.stlink;
  return [
    { blk: "line.gear.blk.dut", name: "line.gear.control", on: !!st.connected || (!!tile.state && tile.state !== "empty"),
      val: rec.control === "sim" ? T("line.set.sim") : rec.control || "", reg: sim ? undefined : "control" },
    { blk: "line.gear.blk.dut", name: "line.gear.usb", on: usbOn, val: usbSerial, note: "line.gear.usb_note" },
    { blk: "line.gear.blk.dut", name: "line.gear.eth", on: ip.state === "ok", val: ip.addr || "", note: "line.gear.eth_note" },
    { blk: "line.gear.blk.dut", name: "line.gear.rs485", on: !!(peers.rs485 && peers.rs485.com), val: (peers.rs485 || {}).com || "", reg: "rs485" },
    { blk: "line.gear.blk.dut", name: "line.gear.can", on: !!(peers.can && peers.can.com), val: (peers.can || {}).com || "", reg: "can" },
    { blk: "line.gear.blk.ref", name: "line.gear.ref", on: !!ref.connected,
      val: ref.port || (d.refUnused ? T("conn.ref_unused") : ""), reg: "ref" },
    { blk: "line.gear.blk.pc", name: "line.gear.stlink", on: sim || probes.some(p => !rec.stlink || p.sn === rec.stlink),
      val: sim ? T("line.set.sim") : rec.stlink || "", reg: "stlink" },
    // The PC's KNX interface: a KNX USB one or a KNXnet/IP one on the network (decisions 221, 234).
    { blk: "line.gear.blk.pc", name: "line.gear.knx", on: !!knxCur && !knxCur.secure, reg: "knx",
      val: knxCur ? knxCur.label : (d.knx || {}).missing ? T("knxwin.iface.missing", { id: d.knx.missing.replace(/^ip:|:3671$/g, "") }) : "" },
    { blk: "line.gear.blk.pc", name: "line.gear.safety", reserved: true },
    { blk: "line.gear.blk.pc", name: "line.gear.scanner", reserved: true },
  ];
}

// gearData fetches what gearRows needs for station n.
async function gearData(n, stlink) {
  const b = "/st/" + n;
  const [conn, st, ports, list, line, cfg, knx] = await Promise.all([api(b + "/api/conn", stlink ? { stlink: true } : undefined),
    api(b + "/api/state"), api(b + "/api/ports"), api("/api/stations"), api("/api/line"), api(b + "/api/stagecfg"),
    api(b + "/api/knxusb").catch(() => ({}))]);
  return { conn, state: st, ports: ports.ports || [], rec: (list.stations || []).find(s => s.n === n) || {},
    tile: (line.tiles || []).find(t => t.n === n) || {}, refUnused: !!cfg.ref_unused, knx: knx || {} };
}

// gearModal opens station n's registration window; after runs once something was changed.
// redraw: only refresh a window still open; one closed meanwhile stays closed.
async function gearModal(n, after, redraw) {
  const d = await gearData(n, true);
  if (redraw && !$("#lnmodal").classList.contains("open")) { return; }
  const rows = gearRows(d);
  // The R&D page (it has the connection column) tests one board: no station number.
  const rdPage = !!document.getElementById("connzone");
  modal(html`<div class="mhd"><h2>${rdPage ? T("line.gear.title_rd") : T("line.gear.title", { n })}${Help(T("line.gear.serial_note"))}</h2>
      <button class="x" title=${T("line.detail.close")} onClick=${closeModal}>✕</button></div>
    <table class="reg"><tbody>${rows.map((r, i) => {
      const first = !i || rows[i - 1].blk !== r.blk;
      const val = r.reserved ? T("line.gear.reserved") : r.note ? T(r.note) + (r.val ? " · " + r.val : "") : (r.val || T("line.gear.none"));
      return html`<tr class=${first ? "first" : undefined}>
        <td class="g">${first ? T(r.blk) : ""}</td><td>${T(r.name)}</td><td class="d">${val}</td>
        <td>${r.reg ? html`<button data-gear=${r.reg} onClick=${e => gearPick(n, r.reg, d, e.currentTarget, after)}>${T("line.gear.change")}</button>` : null}</td>
      </tr>`;
    })}</tbody></table>`, true);
}

// gearPick lists this kind's candidates and stores the one picked.
function gearPick(n, reg, d, anchor, after) {
  const base = "/st/" + n, items = [];
  async function store(v) {
    let r = {};
    if (reg === "knx") {
      r = await api(base + "/api/knxusb", v === KNX_RESCAN ? { rescan: true } : { pick: v });
      // A search runs in the background: wait for it, then show the window again.
      for (let i = 0; i < 20 && r && r.scanning; i++) { await new Promise(t => setTimeout(t, 500)); r = await api(base + "/api/knxusb"); }
      if (typeof knxUsbLoad === "function") { knxUsbLoad(); }
    } else if (reg === "control") { r = await api("/api/stations/set", { n, control: v }); }
    else if (reg === "stlink" && v === STLINK_SIM) {
      // The simulated board: no ST-Link, the simulated control port; the
      // detection and the real probes are left alone from here on.
      r = await api("/api/stations/set", { n, sn: "", control: "sim" });
    }
    else if (reg === "stlink") {
      // Selecting an ST-Link registers it and answers at once (decision 219); the
      // detection and the LED blink run in the background on the server (blinking
      // holds the probe 8 s, so it follows the read). The registration window only
      // starts the flow on station 1 (R&D tests one board).
      if (v && n === 1) { r = await api("/api/stlink/select", { n, sn: v }); }
      else { r = await api("/api/stations/set", { n, sn: v }); if (!r.error && v) { blinkPicked(v); } }
    }
    else if (reg === "ref") {
      // "Not used" is kept with the configurations (decision 135); connecting one clears it.
      r = await api(base + "/api/ref", { port: v === REF_NOT_USED ? "" : v });
      if (!r.error && (v === REF_NOT_USED) !== d.refUnused && (v === REF_NOT_USED || r.connected)) {
        await api(base + "/api/stagecfg", { ref_unused: v === REF_NOT_USED });
      }
    }
    else if (v) { r = await api(base + "/api/link", { port: reg, com: v }); }
    else { r = await api(base + "/api/unlink", { port: reg }); }
    if (r.error) { alert(r.error); }
    if (after) { await after(); }
    // Closed while the choice was being saved: it stays closed.
    if ($("#lnmodal").classList.contains("open")) { gearModal(n, after, true); }
  }
  if (reg === "knx") {
    // Every interface found, USB and IP alike, then a new search (decision 234).
    for (const x of (d.knx.ifaces || [])) { items.push([x.label + (x.secure ? " · Secure" : ""), () => store(x.id)]); }
    items.push([T("knxwin.iface.rescan"), () => store(KNX_RESCAN)]);
  } else if (reg === "stlink") {
    // Each probe with the board behind it (decision 218): the serials alone look
    // alike. A 闪灯 button per item blinks that probe's LED so the person can see
    // which physical probe it is before choosing (its click does not select).
    for (const p of ((d.conn.stlink || {}).probes || [])) {
      const word = p.powered ? (p.target ? T("conn.stlink_board", { uid: tail8(p.target) }) : T("conn.stlink_no_target")) : T("conn.stlink_no_power");
      const label = html`<span>${tail8(p.sn)} · ${word}</span><button class="blinkmini" title=${T("conn.stlink_blink_hint")}
        onClick=${e => { e.stopPropagation(); api("/api/stlink/blink", { sn: p.sn, seconds: 8 }); }}>${T("conn.stlink_blink")}</button>`;
      items.push([label, () => store(p.sn)]);
    }
    // Invented data: after every real probe, only 「没登记」 below it.
    items.push([T("line.set.sim"), () => store(STLINK_SIM)]);
  } else {
    const want = reg === "can" ? (p => p.canable) : (p => !p.canable && !p.bt);
    if (reg === "control") {
      // Asks every candidate for pt.caps and takes the one fixture that answers (decision 146).
      items.push([T("html.ctl_auto"), async () => {
        const j = await api(base + "/api/match/control", {});
        if (j.error) {
          const tried = (j.tried || []).map(t => t.com + ": " + t.why).join("; ");
          alert(tried ? T("html.ctl_auto_tried", { error: j.error, tried }) : j.error);
          return;
        }
        store(j.found);
      }]);
    }
    if (reg === "rs485" || reg === "can") {
      // From scratch (decision 263): the adapter this panel holds is let go,
      // every converter sends its code word again, and what the board hears is
      // chosen; an old choice it does not confirm is forgotten.
      items.push([T("html.ctl_auto"), async () => {
        const j = await api(base + "/api/match", { fresh: true });
        if (j.error) { alert(j.error); return; }
        for (let i = 0; i < 40; i++) {
          await new Promise(t => setTimeout(t, 500));
          const c = await api(base + "/api/conn");
          if (!(c.match || {}).running) { break; }
        }
        if (after) { await after(); }
        if ($("#lnmodal").classList.contains("open")) { gearModal(n, after, true); }
      }]);
    }
    for (const p of d.ports.filter(p => p.name !== "sim" && want(p))) {
      const rs232 = reg === "control" && looksLikeRs232(p.label || "");
      items.push([(p.label || p.name) + (rs232 ? T("ui.loadPorts.2") : ""), () => store(p.name)]);
    }
    // The simulated board is picked in the ST-Link row; the reference board may still be one.
    if (reg === "ref") { items.push([T("line.set.sim"), () => store("sim")]); }
    if (reg === "ref") { items.push([T("conn.ref_unused"), () => store(REF_NOT_USED)]); }
  }
  items.push([T("line.gear.none"), () => store("")]);
  popMenu(anchor, items);
}
const REF_NOT_USED = "-";
const STLINK_SIM = "\u0000sim";
const KNX_RESCAN = "\u0000rescan";

// A hint, never a choice: the label is all there is, and adapters can share a VID/PID.
function looksLikeRs232(label) {
  return /pl2303|prolific|ft232|ftdi|cp210|ch343|usb-serial ch34/i.test(label);
}
