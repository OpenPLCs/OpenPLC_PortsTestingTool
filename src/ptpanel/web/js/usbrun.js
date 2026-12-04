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

function UsbPage({ d }) {
  const ports = d.ports || [];
  const flip = async () => { usbRender(await api("/api/usbrun", { on: !d.on })); };
  return [html`<h2>${T("line.type.usb")}</h2>`, html`<div class="kv">${T("usb.note")}</div>`,
    html`<p><button class="act" data-usbrun=${d.on ? "on" : "off"} onClick=${flip}>${T(d.on ? "usb.stop" : "usb.start")}</button>${" "}<span
      class="kv">${T(d.on ? "usb.state_on" : "usb.state_off")}</span></p>`,
    !ports.length ? html`<div class="kv">${T(d.on ? "usb.none" : "usb.off_hint")}</div>` : html`<table><tbody>
      <tr>${["usb.col.serial", "usb.col.com", "usb.col.state", "usb.col.bytes", "usb.col.last"].map(k => html`<th>${T(k)}</th>`)}</tr>
      ${ports.map(p => html`<tr class=${p.stale ? "bad" : ""} data-usbserial=${p.serial || p.com}>${
        // stale: more than 10 s without data, or disconnected (usbRunStale)
        [p.serial || "—", p.com, T(p.reading ? "usb.reading" : "usb.gone"), usbBytes(p.bytes),
          p.idle_ms < 0 ? T("usb.never") : T("usb.ago", { s: Math.round(p.idle_ms / 1000) })].map(v => html`<td>${v}</td>`)}</tr>`)}
    </tbody></table>`];
}
const usbRender = d => pvRender(html`<${UsbPage} d=${d}/>`, $("#lnpage"));

async function usbBoot() {
  document.title = titleMark(T("line.type.usb"));
  typeChip("usb");                                   // gear.js
  const tick = async () => usbRender(await api("/api/usbrun"));
  await tick();
  setInterval(tick, 1000);
}
usbBoot();
