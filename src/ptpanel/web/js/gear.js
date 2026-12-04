"use strict";

// One station's wiring registration window (PORTTOOL-FLOW.md C.3.10 「接线登记」),
// opened from the big screen's left column and from R&D's connection zone (R&D
// is station 1). Uses T, $, the page's own api() and pv.js; every page has
// #lnmodal / #lnbox.

const tail8 = uid => (uid ? "…" + uid.slice(-8) : "");

// Qmark: a small "?" next to a short exact state word that hides the specifics;
// a hover, a keyboard focus or a tap shows them (touch screens are on the line).
// tip is the already-worded detail (decision 213, user 2026-12-04 「边上可以用一个
// 小问号将具体原因隐藏，鼠标移上去才显示」). Reused on tiles and rows.
function Qmark({ tip }) {
  if (!tip) { return null; }
  const toggle = e => { e.stopPropagation(); e.currentTarget.classList.toggle("open"); };
  return html`<span class="qmark" tabindex="0" role="button" title=${tip} aria-label=${tip}
    onClick=${toggle} onKeyDown=${e => { if (e.key === "Enter" || e.key === " ") { toggle(e); } }}>?<span class="qtip">${tip}</span></span>`;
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
// What a tile says is on its board: the fixture version, older or newer than the
// one this package ships, none, an empty chip.
function fwText(t) {
  if (t.fw === "blank") { return T("line.fw.blank"); }
  if (t.fw === "unknown") { return T("line.fw.unknown"); }
  if (!t.fw) { return T("line.fw.none"); }
  if (t.want && t.fw !== t.want) { return T(verCmp(t.fw, t.want) > 0 ? "line.fw.newer" : "line.fw.old", { v: t.fw }); }
  return t.fw;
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
  return [
    { blk: "line.gear.blk.dut", name: "line.gear.control", on: !!st.connected || (!!tile.state && tile.state !== "empty"),
      val: rec.control === "sim" ? T("line.set.sim") : rec.control || "", reg: "control" },
    { blk: "line.gear.blk.dut", name: "line.gear.usb", on: usbOn, val: usbSerial, note: "line.gear.usb_note" },
    { blk: "line.gear.blk.dut", name: "line.gear.eth", on: ip.state === "ok", val: ip.addr || "", note: "line.gear.eth_note" },
    { blk: "line.gear.blk.dut", name: "line.gear.rs485", on: !!(peers.rs485 && peers.rs485.com), val: (peers.rs485 || {}).com || "", reg: "rs485" },
    { blk: "line.gear.blk.dut", name: "line.gear.can", on: !!(peers.can && peers.can.com), val: (peers.can || {}).com || "", reg: "can" },
    { blk: "line.gear.blk.ref", name: "line.gear.ref", on: !!ref.connected,
      val: ref.port || (d.refUnused ? T("conn.ref_unused") : ""), reg: "ref" },
    { blk: "line.gear.blk.pc", name: "line.gear.stlink", on: probes.some(p => !rec.stlink || p.sn === rec.stlink), val: rec.stlink || "", reg: "stlink" },
    { blk: "line.gear.blk.pc", name: "line.gear.safety", reserved: true },
    { blk: "line.gear.blk.pc", name: "line.gear.scanner", reserved: true },
  ];
}

// gearData fetches what gearRows needs for station n.
async function gearData(n, stlink) {
  const b = "/st/" + n;
  const [conn, st, ports, list, line, cfg] = await Promise.all([api(b + "/api/conn", stlink ? { stlink: true } : undefined),
    api(b + "/api/state"), api(b + "/api/ports"), api("/api/stations"), api("/api/line"), api(b + "/api/stagecfg")]);
  return { conn, state: st, ports: ports.ports || [], rec: (list.stations || []).find(s => s.n === n) || {},
    tile: (line.tiles || []).find(t => t.n === n) || {}, refUnused: !!cfg.ref_unused };
}

// gearModal opens station n's registration window; after runs once something was changed.
// redraw: only refresh a window still open; one closed meanwhile stays closed.
async function gearModal(n, after, redraw) {
  const d = await gearData(n, true);
  if (redraw && !$("#lnmodal").classList.contains("open")) { return; }
  const rows = gearRows(d);
  modal(html`<div class="mhd"><h2>${T("line.gear.title", { n })}</h2>
      <button class="x" title=${T("line.detail.close")} onClick=${closeModal}>✕</button></div>
    <table class="reg"><tbody>${rows.map((r, i) => {
      const first = !i || rows[i - 1].blk !== r.blk;
      const val = r.reserved ? T("line.gear.reserved") : r.note ? T(r.note) + (r.val ? " · " + r.val : "") : (r.val || T("line.gear.none"));
      return html`<tr class=${first ? "first" : undefined}>
        <td class="g">${first ? T(r.blk) : ""}</td><td>${T(r.name)}</td><td class="d">${val}</td>
        <td>${r.reg ? html`<button data-gear=${r.reg} onClick=${e => gearPick(n, r.reg, d, e.currentTarget, after)}>${T("line.gear.change")}</button>` : null}</td>
      </tr>`;
    })}</tbody></table>
    <div class="hint">${T("line.gear.serial_note")}</div>`, true);
}

// gearPick lists this kind's candidates and stores the one picked.
function gearPick(n, reg, d, anchor, after) {
  const base = "/st/" + n, items = [];
  async function store(v) {
    let r = {};
    if (reg === "control") { r = await api("/api/stations/set", { n, control: v }); }
    else if (reg === "stlink") { r = await api("/api/stations/set", { n, sn: v }); }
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
  if (reg === "stlink") {
    for (const p of ((d.conn.stlink || {}).probes || [])) { items.push([p.sn + (p.board ? " · " + p.board : ""), () => store(p.sn)]); }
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
    for (const p of d.ports.filter(p => p.name !== "sim" && want(p))) {
      const rs232 = reg === "control" && looksLikeRs232(p.label || "");
      items.push([(p.label || p.name) + (rs232 ? T("ui.loadPorts.2") : ""), () => store(p.name)]);
    }
    if (reg === "control" || reg === "ref") { items.push([T("line.set.sim"), () => store("sim")]); }
    if (reg === "ref") { items.push([T("conn.ref_unused"), () => store(REF_NOT_USED)]); }
  }
  items.push([T("line.gear.none"), () => store("")]);
  popMenu(anchor, items);
}
const REF_NOT_USED = "-";

// A hint, never a choice: the label is all there is, and adapters can share a VID/PID.
function looksLikeRs232(label) {
  return /pl2303|prolific|ft232|ftdi|cp210|ch343|usb-serial ch34/i.test(label);
}
