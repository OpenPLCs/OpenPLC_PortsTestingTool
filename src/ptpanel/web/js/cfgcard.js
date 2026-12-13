"use strict";

// The AI / AO / DI / DO card on a configuration page: R&D's shape, settings only, kept in
// /api/stagecfg under the catalogue's item ids (decision 121, PORTTOOL-FLOW.md C.3.6 「配置里的 AI / AO / DI / DO」).
// A Preact window (decision 207): it draws its own lock (cfgLocked).

function CfgPortCard({ port }) {
  const p = port.port, v = view, locked = cfgLocked(v), id = "port:" + p;
  const its = itemsOf(v, p);
  // AI / AO readings and outputs: one row per channel with its test points.
  const reads = its.filter(it => (p === "ain" || p === "aout") && it.channel > 0 && !anaIsCal(it));
  if (reads.length) { anaLoad(false); }
  // The port's other items (DI / DO, AO with a load): one row each, its parameters.
  const rest = its.filter(it => !reads.includes(it));
  const readRow = it => {
    const c = anaInfo(it), ch = anaChannel(it);
    // The range shared by the three fixture tests (decision 139), then the
    // summary that opens to the range block (decision 136). What the reference
    // board as registered cannot test here, in the gate's own words (Server.refCannot).
    const cannot = ((typeof stageCfgs !== "undefined" && stageCfgs && stageCfgs.mismatch) || {})[it.id] || "";
    return html`<tr data-item=${it.id} key=${it.id}>
      <td><${CfgOnBox} v=${v} it=${it} locked=${locked}/></td>
      <td class="mono">${ch}</td>
      <td>${c ? [html`<select data-cfgrange=${ch} disabled=${locked} value=${c.range} onChange=${e => cfgSetRange(ch, e.currentTarget.value)}>${
          (c.options || []).map(r => html`<option value=${r}>${anaRangeName(r)}</option>`)}</select>`,
        html`<${RngSummary} ch=${ch} c=${c} opts=${Object.assign(anaKbOpts(ch), { cannot })}/>`] : html`<span>-</span>`}</td>
      <td><${MemoInput} mkey=${"pts|" + it.id} get=${() => anaPointsText(it, v)} set=${() => {}}
          onGood=${x => cfgSetPoints(v, it, anaParse(x))} data-ana-points=${it.id} style="width:220px" disabled=${locked}/>
        <${AnaOverlapNote} it=${it} v=${v}/></td>
    </tr>`;
  };
  // Each item's description, criteria and how it runs (PORTTOOL-FLOW.md C.3.6 layer 3).
  // AI / AO readings and outputs: one short note, method and criterion only (decision 139).
  // The box is an explanation itself when no item in it carries a warning.
  const infos = its.filter(x => !anaIsCal(x) && !reads.includes(x));
  const info = html`<div class=${infos.some(it => cfgItemWarns(v, it)) ? "cfginfos" : explCls(id, "cfginfos")}>
    ${reads.length ? html`<${CfgAnaNote} port=${p} it=${reads[0]} cls=${explCls(id, "cfginfo")}/>` : null}
    ${infos.map(it => html`<${CfgItemInfo} key=${it.id} v=${v} it=${it} xid=${id}/>`)}
  </div>`;
  // Under the head, with the reference board set to unused: what each item uses
  // instead (PORTTOOL-FLOW.md C.3.6 「标准机「不用」」).
  return html`<div class="item anacard cfgcard" data-cfgcard=${p}>
    <div class="ih">
      <b>${port.label}</b><span class="sp"></span>
      <${CfgMethodHead} v=${v} port=${p} locked=${locked}/>
      ${its.length ? html`<${InfoBtn} id=${id} redraw=${renderRight}/>` : null}
    </div>
    ${its.map(it => html`<${CfgSubstNote} key=${it.id} v=${v} it=${it}/>`)}
    ${reads.length ? [html`<table class="gtab"><tbody>
        <tr>${[T("cfg.col.on"), T("lib.live.col.ch"), T("ana.range"), T("ana.test_points", { unit: "" })].map(h => html`<th>${h}</th>`)}</tr>
        ${reads.map(readRow)}</tbody></table>`,
      html`<div data-cfgrangeshared=${p}>${Help(T("cfg.range_shared"))}</div>`] : null}
    ${rest.length ? html`<table class="gtab"><tbody>
        <tr>${[T("cfg.col.on"), T("shell.item.col.item"), T("shell.item.params")].map(h => html`<th>${h}</th>`)}</tr>
        ${rest.map(it => html`<tr data-item=${it.id} key=${it.id}>
          <td><${CfgOnBox} v=${v} it=${it} locked=${locked}/></td>
          <td>${it.name}</td>
          <td>${(it.params || []).length ? html`<${CfgParams} v=${v} it=${it} locked=${locked}/>` : html`<span class="hint">-</span>`}</td>
        </tr>`)}</tbody></table>` : null}
    ${info}
  </div>`;
}

// How an AI / AO channel is measured and judged; the tolerance is the plan's (anaLimit).
function CfgAnaNote({ port, it, cls }) {
  const lim = anaLimit(it);
  return html`<div class=${cls} data-cfgananote=${port}>
    <div>${T(port === "ain" ? "cfg.ana.method_ai" : "cfg.ana.method_ao")}</div>
    <div>${lim.check ? T("cfg.ana.crit", { tol: lim.check.max }) : T("shell.item.crit_missing", { step: lim.step || "-" })}</div>
  </div>`;
}

// The card header's test method (decisions 196, 197): a drop-down on DI / DO /
// AI / AO / relay in the functional and user-level tests, a fixed line in aging.
function CfgMethodHead({ v, port, locked }) {
  if (!cfgHasMethod(v, port)) { return html`<span class="hint" data-cfgsrc=${port}>${T("cfg.src_fixed")}</span>`; }
  const keys = { self: "lib.peer.self", ref: "lib.peer.ref", ext: "lib.peer.ext" };
  return html`<label class="hint">${T("cfg.method") + " "}<select data-cfgmethod=${port} disabled=${locked} value=${cfgMethod(v, port)}
    onChange=${e => cfgSetMethod(v, port, e.currentTarget.value)}>${cfgMethods(port).map(pe => html`<option value=${pe}>${T(keys[pe])}</option>`)}</select></label>`;
}

function CfgOnBox({ v, it, locked }) {
  return html`<input type="checkbox" data-pick=${it.id} checked=${cfgOn(v, it)} disabled=${locked} onChange=${e => cfgTick(v, it, e.currentTarget.checked)}/>`;
}
