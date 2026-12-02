"use strict";

// The SD file transfer block under the R&D SD port (decision 120,
// PORTTOOL-FLOW.md C.3.6 「SD 文件传递」, protocol B.11): write a file from this
// machine onto the card and have it read back, list the card's PORTTOOL
// folder, view / save / delete a file, eject. The board judges nothing; the
// two rows (bytes written, CRC read back) are compared here.

let sdfVia = "eth";
let sdfPut = null;      // the last write's result
let sdfFiles = null;    // the last listing
let sdfView = null;     // {name, ...} the file being shown
let sdfBusy = "";       // what is running: "put", "ls", "get:<name>", ...
let sdfPick = null;     // the File chosen on this machine
let sdfName = "";

const SDF_VIA = { eth: "sdf.via.eth", usb: "sdf.via.usb" };
const SDF_NAME_OK = /^[\x20-\x7e]{1,64}$/;
const SDF_NAME_BAD = /[\/\\:*?"<>|]/;

function sdfNameOk(n) { return SDF_NAME_OK.test(n) && !SDF_NAME_BAD.test(n) && n !== "." && n !== ".."; }

function sdfSize(n) {
  if (n >= 1048576) { return (n / 1048576).toFixed(1) + " MB"; }
  if (n >= 1024) { return (n / 1024).toFixed(1) + " KB"; }
  return n + " B";
}

async function sdfCall(what, path, opt) {
  sdfBusy = what; renderRight();
  try {
    const r = await fetch(apiURL(path), opt || {});
    if ((r.headers.get("Content-Type") || "").startsWith("application/octet-stream")) { return { blob: await r.blob() }; }
    return localize(await r.json().catch(() => ({ error: T("ui.api.1") })));
  } finally { sdfBusy = ""; renderRight(); }
}

// A Preact window (decision 207): the name being typed and the file chosen stay across redraws.
function SdfPanel() {
  const busy = !!sdfBusy;
  return html`<div class="item anacard sdfcard" data-sdfile="1">
    <div class="ih">
      <b>${T("sdf.title")}</b><span class="sp"></span>
      <label>${T("sdf.via") + " "}<select data-sdf="via" disabled=${busy} value=${sdfVia}
        onChange=${e => { sdfVia = e.currentTarget.value; }}>${["eth", "usb"].map(v => html`<option value=${v}>${T(SDF_VIA[v])}</option>`)}</select></label>
    </div>
    <${SdfPut} busy=${busy}/>
    <${SdfList} busy=${busy}/>
  </div>`;
}

function SdfPut({ busy }) {
  const r = sdfPut;
  const pick = e => { sdfPick = e.currentTarget.files[0] || null; if (sdfPick && !sdfName) { sdfName = sdfPick.name; } renderRight(); };
  const line = (what, want, got, ok) => html`<tr class=${ok ? "ok" : "bad"}><td>${what}</td><td>${want}</td><td>${(ok ? "✅ " : "❌ ") + got}</td></tr>`;
  return html`<div class="anablk">
    <div class="khead"><b>${T("sdf.put.title")}</b></div>
    <div class="hint">${T("sdf.put.what")}</div>
    <div class="row">
      <span>${T("sdf.put.file")}</span>
      <input type="file" data-sdf="file" onChange=${pick}/>
      ${sdfPick ? html`<span class="hint">${sdfPick.name + ", " + sdfSize(sdfPick.size)}</span>` : null}
      <span>${T("sdf.put.name")}</span>
      <input data-sdf="name" style="width:180px" value=${sdfName} onInput=${e => { sdfName = e.currentTarget.value; }} onChange=${() => renderRight()}/>
      <button class="primary" data-sdf="put" disabled=${busy || !sdfPick} onClick=${sdfDoPut}>${T("sdf.put.go")}</button>
    </div>
    ${sdfName && !sdfNameOk(sdfName) ? html`<div class="hint bad">${T("sdf.name_rule")}</div>` : null}
    ${sdfBusy === "put" ? html`<div class="hint">${T("sdf.put.running", { via: T(SDF_VIA[sdfVia]) })}</div>` : null}
    ${r && !r.error ? [html`<table class="gtab crit"><tbody>
        <tr>${[T("shell.item.col.item"), T("shell.item.col.want"), T("shell.item.col.got")].map(h => html`<th>${h}</th>`)}</tr>
        ${line(T("sdf.row.bytes"), String(r.bytes), String(r.wrote), r.wrote === r.bytes)}
        ${line(T("sdf.row.crc"), T("sdf.crc.pc", { crc: r.want_crc }), T("sdf.crc.board", { crc: r.got_crc }), r.want_crc === r.got_crc)}
      </tbody></table>`,
      html`<div class="hint">${T("sdf.put.rate", { kbps: r.kbps.toFixed(1), via: T(SDF_VIA[r.via]) })}</div>`]
      : r && r.error ? html`<div class="hint bad">${r.error}</div>` : null}
  </div>`;
}

async function sdfDoPut() {
  if (!sdfPick) { return; }
  if (!sdfNameOk(sdfName)) { showMessage(T("sdf.name_rule"), true); return; }
  const body = await sdfPick.arrayBuffer();
  const q = "via=" + encodeURIComponent(sdfVia) + "&name=" + encodeURIComponent(sdfName);
  sdfPut = await sdfCall("put", "/api/sd/put?" + q, { method: "POST", body });
  if (!sdfPut.error) { sdfList(); }
}

function SdfList({ busy }) {
  const files = (sdfFiles && sdfFiles.files) || null, v = sdfView;
  const ok = v && !v.error && v.board_crc === v.got_crc;
  return html`<div class="anablk">
    <div class="khead"><b>${T("sdf.ls.title")}</b><span class="sp"></span>
      <button data-sdf="ls" disabled=${busy} onClick=${sdfList}>${T("sdf.ls.refresh")}</button>
      <button data-sdf="eject" disabled=${busy} onClick=${sdfEject}>${T("sdf.eject")}</button></div>
    <div class="hint">${T("sdf.ls.what")}</div>
    ${sdfFiles && sdfFiles.error ? html`<div class="hint bad">${sdfFiles.error}</div>` : [
      sdfFiles && sdfFiles.ejected ? html`<div class="hint">${T("sdf.ejected")}</div>` : null,
      files && !files.length ? html`<div class="hint">${T("sdf.ls.empty")}</div>` : null,
      files && files.length ? html`<table class="gtab"><tbody>
        <tr>${[T("sdf.col.name"), T("sdf.col.size"), T("sdf.col.time"), T("sdf.col.act")].map(h => html`<th>${h}</th>`)}</tr>
        ${files.map(f => html`<tr data-sdfile=${f.name}>
          <td>${f.name}</td><td>${sdfSize(f.size)}</td><td>${f.date + " " + f.time}</td>
          <td><button disabled=${busy} onClick=${() => sdfShow(f.name)}>${T("sdf.view")}</button><button disabled=${busy}
            onClick=${() => sdfSave(f.name)}>${T("sdf.save")}</button><button disabled=${busy} onClick=${() => sdfRemove(f.name)}>${T("sdf.rm")}</button></td>
        </tr>`)}</tbody></table>` : null,
      sdfBusy.startsWith("get:") ? html`<div class="hint">${T("sdf.get.running", { name: sdfBusy.slice(4) })}</div>` : null,
      v && v.error ? html`<div class="hint bad">${v.error}</div>` : null,
      v && !v.error ? [html`<div class=${"hint " + (ok ? "" : "bad")}>${
          T(ok ? "sdf.view.ok" : "sdf.view.bad", { name: v.name, size: sdfSize(v.size), crc: v.board_crc, got: v.got_crc })}</div>`,
        html`<pre class="mono events" data-sdfview=${v.name}>${v.text !== undefined ? v.text : v.hex}</pre>`,
        v.truncated ? html`<div class="hint">${T("sdf.view.cut")}</div>` : null] : null,
    ]}
  </div>`;
}

async function sdfList() { sdfFiles = await sdfCall("ls", "/api/sd/ls"); }

async function sdfShow(name) {
  const j = await sdfCall("get:" + name, "/api/sd/get?via=" + encodeURIComponent(sdfVia) + "&name=" + encodeURIComponent(name));
  sdfView = Object.assign({ name }, j);
}

async function sdfSave(name) {
  const j = await sdfCall("get:" + name, "/api/sd/get?download=1&via=" + encodeURIComponent(sdfVia) + "&name=" + encodeURIComponent(name));
  if (j.error) { showMessage(j.error, true); return; }
  const a = el("a"); a.href = URL.createObjectURL(j.blob); a.download = name;
  document.body.appendChild(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 10000);
}

async function sdfRemove(name) {
  if (!confirm(T("sdf.rm.confirm", { name }))) { return; }
  const j = await sdfCall("rm", "/api/sd/rm?name=" + encodeURIComponent(name), { method: "POST" });
  if (j.error) { showMessage(j.error, true); return; }
  if (sdfView && sdfView.name === name) { sdfView = null; }
  sdfList();
}

async function sdfEject() {
  const j = await sdfCall("eject", "/api/sd/eject", { method: "POST" });
  if (j.error) { showMessage(j.error, true); return; }
  sdfFiles = { ejected: true };
  sdfView = null;
}
