"use strict";

/* ================= the big screen's template window =================
 *
 * The configuration of the five steps as the template window shows it
 * (PORTTOOL-FLOW.md C.3.10 「模板」): layer 2 is a block per step, layer 3
 * the chosen step's settings; the page is index.html?embed=template.
 */

// How many items a step's configuration runs on this board.
function subPicked(k) {
  return catalog.items.filter(it => it.stages.includes(k) && cfgPortOn(k, it.port) && cfgOn(k, it)).length;
}

// The aging items in three groups: [ports_off key, label key] (PORTTOOL-FLOW.md C.3.9, C.3.10).
const AGE_GROUPS = [
  ["tpl.age.grp.nowire", [["temp", "line.age.item.temp"], ["sd", "line.age.item.sd"], ["sdram", "line.age.item.sdram"],
    ["rtc", "line.age.item.rtc"]]],
  ["tpl.age.grp.harness", [["dout", "line.age.item.dout"], ["aout", "line.age.item.aout"], ["rs232", "line.age.item.rs232"],
    ["rs485", "tpl.age.rs485"]]],
  ["tpl.age.grp.peer", [["can", "tpl.age.can"], ["eth", "tpl.age.eth"], ["knx", "tpl.age.knx"], ["usb", "tpl.age.usb"]]],
];

function tplSub(k) {
  if (k === "func" || k === "user") { return T("full.picked", { n: subPicked(k) }); }
  if (k === "aging") { return durLabel(cfgDuration("aging")); }
  return T(k === "check" ? "tpl.why.notyet" : "tpl.why.undef");
}
// A card of greyed rows: label, a disabled field showing what happens now, the reason.
const TplCard = ({ title, rows }) => html`<div class="tplcard"><b>${T(title)}</b><div class="gr">
  ${rows.map(([label, value, why]) => [html`<span>${T(label)}</span>`,
    html`<span><input value=${value} disabled style="width:120px"/>${Help(T(why))}</span>`])}
</div></div>`;
// What is typed in the aging step's number cells, kept while the save is on its way.
let tplTyped = {};

// A number cell of the aging step: saved when it is left; a refused value shows the saved one again.
function TplNum({ k, cur, onSave, ...attrs }) {
  const shown = tplTyped[k] !== undefined ? tplTyped[k] : String(cur ?? "");
  return html`<input type="number" ...${attrs} value=${shown} onInput=${e => { tplTyped[k] = e.currentTarget.value; }}
    onChange=${e => { tplTyped[k] = e.currentTarget.value; if (!onSave(e.currentTarget.value.trim())) { delete tplTyped[k]; renderShell(); } }}
    onBlur=${() => { setTimeout(() => { delete tplTyped[k]; }, 0); }}/>`;
}

// The aging step (PORTTOOL-FLOW.md C.3.9, C.3.10), a Preact window (decision 207).
function TplAging() {
  // Typed in: "<n>" hours or "<n>m" minutes (decision 193; agingDurSecs in stagecfg.go).
  const d = cfgDuration("aging"), mins = /m$/.test(d);
  const saveDur = (n, unit) => {
    if (!/^[1-9][0-9]*$/.test(n)) { showMessage(T("go.stagecfg.bad_aging"), true); return false; }
    cfgSetDuration("aging", unit === "m" ? n + "m" : n);
    return true;
  };
  const num = () => (tplTyped.agedur !== undefined ? tplTyped.agedur : mins ? d.slice(0, -1) : d).trim();
  // Only aging's limit; ① keeps the criteria plan's (decision 193; agingTemp in stagecfg.go).
  const saveTemp = n => {
    if (!/^[1-9][0-9]*$/.test(n) || Number(n) > 100) { showMessage(T("go.stagecfg.bad_temp", { max: 100 }), true); return false; }
    cfgChange("aging", c => { c.temp_max = Number(n); });
    return true;
  };
  const group = ([title, items]) => {
    const info = items.some(([key]) => key === "usb");
    return html`<div class="tplcard" key=${title}>
      <div class="th"><b>${T(title)}</b>${info ? [html`<span class="sp"></span>`, html`<${InfoBtn} id=${title} redraw=${renderRight}/>`] : null}</div>
      ${items.map(([key, label]) => key === "usb" ? html`<${TplAgeUsb} label=${label} info=${title}/>` : [
        html`<label style="display:block"><input type="checkbox" data-agepick=${key} checked=${cfgPortOn("aging", key)}
          onChange=${e => cfgSetPort("aging", key, e.currentTarget.checked)}/>${" " + T(label)}</label>`,
        key === "dout" ? html`<${TplAgeRelay}/>` : null])}
    </div>`;
  };
  return [
    html`<div class="note">${T("tpl.note.aging")}</div>`,
    html`<div class="tplcard"><b>${T("line.step.2")}</b><div class="gr">
      <span>${T("tpl.age.dur")}</span>
      <span><${TplNum} k="agedur" cur=${mins ? d.slice(0, -1) : d} min="1" step="1" style="width:80px"
        onSave=${n => saveDur(n, mins ? "m" : "h")}/>${" "}<select value=${mins ? "m" : "h"}
        onChange=${e => { if (!saveDur(num(), e.currentTarget.value)) { renderShell(); } }}>${
        [["m", "tpl.age.unit.min"], ["h", "tpl.age.unit.hour"]].map(([v, k]) => html`<option value=${v}>${T(k)}</option>`)}</select></span>
      <span>${T("tpl.age.temp_max")}</span>
      <span><${TplNum} k="agetemp" cur=${cfgOf("aging").temp_max || ""} min="1" max="100" step="1" style="width:80px" onSave=${saveTemp}/>${Help(T("tpl.age.temp_note"))}</span>
    </div></div>`,
    ...AGE_GROUPS.map(group),
  ];
}

// DO / relay -> DI: how often the next relay closes, seconds (agingRelay in stagecfg.go).
function TplAgeRelay() {
  const save = n => {
    if (!/^[1-9][0-9]*$/.test(n) || Number(n) > AGE_RELAY_MAX) { showMessage(T("go.stagecfg.bad_relay", { max: AGE_RELAY_MAX }), true); return false; }
    cfgChange("aging", c => { c.relay_s = Number(n); });
    return true;
  };
  return html`<div class="par">${T("tpl.age.relay") + " "}<${TplNum} k="agerelay" cur=${cfgOf("aging").relay_s || ""} min="1"
    max=${String(AGE_RELAY_MAX)} step="1" style="width:80px" data-agerelay="1" onSave=${save}/>${Help(T("tpl.age.relay_note"))}</div>`;
}
const AGE_RELAY_MAX = 3600;   // agingRelayMax in stagecfg.go
// USB: not connected, or run alongside a PC outside the oven, which ticks it (decision 202).
function TplAgeUsb({ label, info }) {
  return html`<div>${T(label) + " "}<select data-ageusb="1" value=${cfgPortOn("aging", "usb") ? "run" : "off"}
    onChange=${e => cfgSetPort("aging", "usb", e.currentTarget.value === "run")}>${
    [["off", "tpl.age.usb.off"], ["run", "tpl.age.usb.run"]].map(([v, k]) => html`<option value=${v}>${T(k)}</option>`)}</select>${Help(T("tpl.age.usb_note"))}</div>`;
}
// Layer 2: one block per step.
function TplTiles() {
  return [html`<${TplPlan}/>`, html`<div class="tplblocks">${TPL_SUBS.map(s => html`<div class=${"tplblk" + (s.k === view ? " cur" : "")} data-tplstep=${s.k}
    onClick=${() => pickView(s.k)}><b>${T(s.name)}</b><div class="hint">${tplSub(s.k)}</div></div>`)}</div>`];
}

// The template's criteria plan (decision 241): which pass / fail limits its
// boards are judged by; in force once the template is used.
let tplPlans = null;
function TplPlan() {
  if (tplPlans === null) { tplPlans = []; api("/api/plans").then(r => { tplPlans = (r.plans || []).map(p => p.name || p); renderRight(); }).catch(() => {}); }
  const cur = (stageCfgs && stageCfgs.plan) || "";
  const names = tplPlans.slice();
  const pick = async e => {
    const j = await api("/api/stagecfg", { plan: e.currentTarget.value });
    if (j.error) { showMessage(j.error, true); }
    if (j.func) { stageCfgs = j; }
    renderRight();
  };
  return html`<div class="row tplplan" data-tplplan="1"><b>${T("tpl.plan")}</b>
    <select data-tplplanpick="1" value=${cur} onChange=${pick}>
      <option value="">${T("tpl.plan_default")}</option>${names.map(n => html`<option value=${n}>${n}</option>`)}</select>${Help(T("tpl.plan_hint"))}</div>`;
}

// Layer 3: the chosen step's settings, then its port's cards.
function TplCards() {
  if (view === "aging") { return html`<${TplAging} key="tpl:aging"/>`; }
  if (view === "check") {
    return html`<${TplCard} title=${"line.step.3"} rows=${[["tpl.check.fails", "0", "tpl.why.check"], ["tpl.check.temp", "—", "tpl.why.check"], ["tpl.check.rounds", T("tpl.check.full"), "tpl.why.check"]]}/>`;
  }
  if (view === "safety") {
    return [html`<${TplCard} title=${"tpl.safety.scan"} rows=${[["tpl.safety.code", "—", "tpl.why.undef"]]}/>`,
      html`<${TplCard} title=${"tpl.safety.ins"} rows=${[["tpl.safety.volt", "—", "tpl.why.undef"], ["tpl.safety.min", "—", "tpl.why.undef"]]}/>`,
      html`<${TplCard} title=${"tpl.safety.hv"} rows=${[["tpl.safety.volt", "—", "tpl.why.undef"], ["tpl.safety.secs", "—", "tpl.why.undef"], ["tpl.safety.leak", "—", "tpl.why.undef"]]}/>`];
  }
  const port = catalog.ports.find(p => p.port === lport), sub = TPL_SUBS.find(s => s.k === view);
  return [
    // Step ⑤ runs the demo on a real board (PORTTOOL-FLOW.md C.3.6 「功能 / 老化 / 用户级有什么不同」).
    view === "user" ? [html`<div class="hint warn" data-userdemo="1">${T("cfg.user_demo")}</div>`,
      html`<${TplCard} title=${"tpl.user.title"} rows=${[["tpl.user.boot", "—", "tpl.why.delivery"], ["tpl.user.demo", "FixtureDemo", "tpl.why.delivery"]]}/>`,
      html`<${TplUserDur}/>`] : null,
    port ? html`<div class="sechd" data-sechd=${view + "|" + port.port}>${T("full.sechd", { sub: T(sub.name), port: port.label })}${Help(T("shell.cfg_note"))}</div>` : null,
    !port ? null : !cfgPortOn(view, port.port) ? html`<div class="hint" data-portoff=${port.port}>${T("full.port_off", { sub: T(sub.name) })}</div>`
      : html`<${PortCardsOf} port=${port}/>`,
    /* shell.cfg_note now lives in the section heading's "?" above (decision 216). */
  ];
}
// ⑤ takes everything but its duration from ① (decision 203; userFollowsFunc in stagecfg.go).
const USER_DURATIONS = ["once", "10m", "30m", "1"];   // stageDurations in stagecfg.go
function TplUserDur() {
  return html`<div class="tplcard"><b>${T("line.step.5")}</b><div class="gr">
    <span>${T("tpl.user.dur")}</span>
    <select data-userdur="1" value=${cfgDuration("user")} onChange=${e => cfgSetDuration("user", e.currentTarget.value)}>${
      USER_DURATIONS.map(d => html`<option value=${d}>${durLabel(d)}</option>`)}</select>
  </div>${Help(T("tpl.user.follow"))}</div>`;
}
// What a Preact window's settings are locked by: a run, or ⑤ following ① (decision 203).
const cfgLocked = v => libRunning() || v === "user";
