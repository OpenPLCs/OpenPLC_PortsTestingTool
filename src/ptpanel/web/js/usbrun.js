"use strict";

/* ================= USB companion page =================
 *
 * The PC outside the aging room keeps the aging boards' USB ports read
 * (decision 202, PORTTOOL-FLOW.md C.3.9 「USB 陪跑页」). The reading runs in
 * PortTool (/api/usbrun); this page only switches it and shows the boards.
 */

function usbBytes(n) {
  if (n >= 1048576) { return (n / 1048576).toFixed(1) + " MB"; }
  return (n / 1024).toFixed(1) + " KB";
}

function usbRender(d) {
  const page = $("#lnpage"); page.textContent = "";
  add(page, el("h2", null, T("line.type.usb")), el("div", "kv", T("usb.note")));
  const btn = el("button", "act", T(d.on ? "usb.stop" : "usb.start"));
  btn.dataset.usbrun = d.on ? "on" : "off";
  btn.onclick = async () => { usbRender(await api("/api/usbrun", { on: !d.on })); };
  const bar = el("p"); bar.append(btn, " ", el("span", "kv", T(d.on ? "usb.state_on" : "usb.state_off")));
  page.appendChild(bar);
  const ports = d.ports || [];
  if (!ports.length) { page.appendChild(el("div", "kv", T(d.on ? "usb.none" : "usb.off_hint"))); return; }
  const tb = el("table"), hr = el("tr");
  for (const k of ["usb.col.serial", "usb.col.com", "usb.col.state", "usb.col.bytes", "usb.col.last"]) { hr.appendChild(el("th", null, T(k))); }
  tb.appendChild(hr);
  for (const p of ports) {
    const tr = el("tr", p.stale ? "bad" : "");   // more than 10 s without data, or disconnected (usbRunStale)
    tr.dataset.usbserial = p.serial || p.com;
    const last = p.idle_ms < 0 ? T("usb.never") : T("usb.ago", { s: Math.round(p.idle_ms / 1000) });
    for (const v of [p.serial || "—", p.com, T(p.reading ? "usb.reading" : "usb.gone"), usbBytes(p.bytes), last]) { tr.appendChild(el("td", null, v)); }
    tb.appendChild(tr);
  }
  page.appendChild(tb);
}

async function usbBoot() {
  document.title = T("line.type.usb");
  typeChip("usb");                                   // gear.js
  const tick = async () => usbRender(await api("/api/usbrun"));
  await tick();
  setInterval(tick, 1000);
}
usbBoot();
