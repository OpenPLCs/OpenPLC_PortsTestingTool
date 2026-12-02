"use strict";

// Live cards, a person standing in for the reference board: one row per channel, board
// side, typed reference and their deviation (decision 108, PORTTOOL-FLOW.md C.3.6 "实时卡片").
// The server keeps the session and judges; this draws and forwards to /api/lib/live.

const liveMA = {};       // `${item}|${ch}` -> mA typed for an AO, kept across redraws
const liveRefTyped = {}; // `${item}|${ch}` -> reference value as typed

async function liveAct(id, body) {
  const j = await api("/api/lib/live", Object.assign({ id }, body));
  if (j.error) { showMessage(j.error, true); return; }
  libRefresh();
}

// The reference field of one channel: a select for a level, a number otherwise.
function LiveRef({ it, ch, kind, run }) {
  const key = it.id + "|" + ch;
  const send = value => liveAct(it.id, { op: "ref", ch, value });
  if (kind === "din" || kind === "dout") {
    const [hi, lo] = kind === "din" ? ["lib.live.level.hi", "lib.live.level.lo"] : ["lib.live.do.has", "lib.live.do.none"];
    const pick = e => { const s = e.currentTarget; liveRefTyped[key] = s.value; s.blur(); send(s.value); };
    return html`<select data-liveref=${key} disabled=${!run} value=${liveRefTyped[key] ?? ""} onChange=${pick}>
      <option value="">${T("lib.live.ref_unset")}</option><option value="1">${T(hi)}</option><option value="0">${T(lo)}</option></select>`;
  }
  // The quadrature step count is a typed cell: checked, kept only when good (memo.js).
  if (kind === "quad") {
    return html`<${MemoInput} mkey=${"quad|" + ch} get=${() => liveRefTyped[key]} set=${x => { liveRefTyped[key] = x; }}
      onGood=${send} type="text" inputMode="decimal" data-liveref=${key} disabled=${!run}/>`;
  }
  return html`<input type="text" inputMode="decimal" data-liveref=${key} disabled=${!run} value=${liveRefTyped[key] ?? ""}
    onInput=${e => { liveRefTyped[key] = e.currentTarget.value; }} onChange=${e => { liveRefTyped[key] = e.currentTarget.value; send(e.currentTarget.value); }}/>`;
}

// The last cell of a row: matched or not for levels and counts, the
// deviation in % FS (marked against the plan's criterion) for AI / AO.
function liveCmp(lv, ch) {
  const r = (lv.ref || []).find(x => x.ch === ch);
  if (!r) { return html`<td class="mono" data-cmp=${String(ch)}>-</td>`; }
  if (r.board === undefined || r.board === null) { return html`<td class="mono" data-cmp=${String(ch)}>${T("lib.live.no_board_short")}</td>`; }
  const analog = lv.kind === "ain" || lv.kind === "aout";
  let text = analog ? (r.dev === undefined || r.dev === null ? "-" : r.dev.toFixed(2) + " % FS") : "";
  let cls = "mono";
  if (r.pass === true || r.pass === false) {
    const word = analog ? (r.pass ? "lib.live.pass" : "lib.live.fail") : (r.pass ? "lib.live.match" : "lib.live.mismatch");
    text = (r.pass ? "✅ " : "❌ ") + (text ? text + " " : "") + T(word);
    cls = "mono " + (r.pass ? "ok" : "bad");
  }
  return html`<td class=${cls} data-cmp=${String(ch)} data-pass=${r.pass === true ? "1" : r.pass === false ? "0" : ""}>${text}</td>`;
}

// The criterion's tolerance for a live AI / AO column head, from the matching
// read / output item (the same plan step the server judges by).
function liveTol(kind, ch) {
  const id = (kind === "ain" ? "ain.read" : "aout.out") + ch;
  const it = (catalog.items || []).find(x => x.id === id);
  return it ? (anaLimit(it).check || {}).max : undefined;
}

const liveTab = (heads, rows) => html`<table class="quad live"><tbody><tr>${heads.map(h => html`<th>${h}</th>`)}</tr>${rows}</tbody></table>`;

// A live session's card, a Preact piece (decision 207): the typed references stay while it is redrawn.
function LibLive({ it, st }) {
  if (st.live.kind === "can") { return html`<${CanWinCard} it=${it} st=${st}/>`; }
  if (st.live.kind === "knx") { return html`<${KnxWinCard} it=${it} st=${st}/>`; }
  const lv = st.live, run = st.running;
  const refHead = T("lib.live.col.ref"), cmpHead = T("lib.live.col.match");
  const ref = (ch, kind) => html`<td><${LiveRef} it=${it} ch=${ch} kind=${kind} run=${run}/></td>`;
  const devHead = kind => { const tol = liveTol(kind, 1); return tol === undefined ? T("ana.col.dev_pct") : T("ana.col.dev_lim", { tol }); };
  const parts = [];

  if (lv.kind === "din") {
    parts.push(html`<div class="hint">${T("lib.live.di_hint")}</div>`, liveTab([T("lib.live.col.ch"), T("lib.live.col.state"), refHead, cmpHead],
      (lv.bits || []).map((on, i) => html`<tr data-ch=${String(i + 1)}>
        <td class="mono">${"DI" + (i + 1)}</td>
        <td><span class=${on ? "lamp on" : "lamp"} data-di=${String(i + 1)} data-on=${on ? "1" : "0"}>${T(on ? "lib.live.level.hi" : "lib.live.level.lo")}</span></td>
        ${ref(i + 1, "din")}${liveCmp(lv, i + 1)}</tr>`)));
  }

  if (lv.kind === "quad") {
    parts.push(html`<div class="hint">${T("lib.live.quad_hint")}</div>`, liveTab([T("lib.quad.col.group"), T("lib.quad.col.pins"), T("lib.live.col.count"),
      T("lib.live.col.dir"), T("lib.live.ref_quad_head"), cmpHead], (lv.groups || []).map((g, i) => {
      const dir = g.dir > 0 ? "lib.live.dir.up" : g.dir < 0 ? "lib.live.dir.down" : "lib.live.dir.still";
      return html`<tr data-group=${String(i + 1)}>
        ${[String(i + 1), "DI" + (2 * i + 1) + " / DI" + (2 * i + 2), String(g.count), T(dir)].map(x => html`<td class="mono">${x}</td>`)}
        ${ref(i + 1, "quad")}${liveCmp(lv, i + 1)}</tr>`;
    })), html`<div class=${"chk " + (lv.err ? "bad" : "ok")}>${T("lib.quad.err", { n: lv.err })}</div>`);
    if (run) { parts.push(html`<button data-livereset=${it.id} onClick=${() => liveAct(it.id, { op: "reset" })}>${T("lib.live.reset")}</button>`); }
  }

  if (lv.kind === "dout") {
    parts.push(html`<div class="hint">${T("lib.live.do_hint")}</div>`, liveTab([T("lib.live.col.ch"), T("lib.live.col.raw_do"), T("lib.live.col.state"), refHead, cmpHead],
      (lv.bits || []).map((on, i) => html`<tr data-ch=${String(i + 1)}>
        <td class="mono">${"DO" + (i + 1)}</td>
        <td class="mono">${String((lv.duty || [])[i] ?? "-")}</td>
        <td><button class=${on ? "lamp on" : "lamp"} data-do=${String(i + 1)} disabled=${!run}
          onClick=${() => liveAct(it.id, { op: "do", ch: i + 1, on: !on })}>${T(on ? "lib.live.on" : "lib.live.off")}</button></td>
        ${ref(i + 1, "dout")}${liveCmp(lv, i + 1)}</tr>`)));
  }

  if (lv.kind === "ain") {
    const unit = ((lv.analog || []).find(a => a.unit) || {}).unit || "";
    parts.push(liveTab([T("lib.live.col.ch"), T("lib.live.col.raw_ai"), T("lib.live.col.conv", { u: unit }),
      T("lib.live.col.ref_unit", { u: unit }), devHead("ain")], (lv.analog || []).map(a => {
      const raw = (a.raw !== undefined && a.raw !== null ? a.raw.toFixed(0) : "-") + " / " +
        (a.pin_mv !== undefined && a.pin_mv !== null ? a.pin_mv + " mV" : "-");
      const v = a.value !== undefined && a.value !== null ? a.value.toFixed(a.unit === "mV" ? 0 : 3) + " " + a.unit : T("lib.live.no_conv");
      return html`<tr data-ai=${String(a.ch)}><td class="mono">${"AI" + a.ch}</td><td class="mono">${raw}</td><td class="mono">${v}</td>
        ${ref(a.ch, "ain")}${liveCmp(lv, a.ch)}</tr>`;
    })));
    for (const a of lv.analog || []) {
      if (!a.unit) { parts.push(html`<div class="hint">${T("lib.live.no_range")}</div>`); break; }
      if (!a.calibrated) { parts.push(html`<div class="hint">${T("lib.live.not_cal", { ch: "AI" + a.ch })}</div>`); }
    }
  }

  if (lv.kind === "aout") {
    parts.push(html`<div class="hint">${T("lib.live.ao_hint")}</div>`, liveTab([T("lib.live.col.ch"), T("lib.live.ma_label"), T("lib.live.col.raw_ao"),
      T("lib.live.col.cal_ao"), refHead, devHead("aout")], (lv.analog || []).map(a => {
      const key = it.id + "|" + a.ch;
      // Unit and limits follow this channel's registered range (PORTTOOL-FLOW.md C.3.6 「AO 手动」).
      const lim = a.unit ? { min: String(a.min || 0), max: String(a.fs), placeholder: (a.min || 0) + "–" + a.fs } : {};
      const calv = a.set !== undefined && a.set !== null && a.value !== undefined && a.value !== null
        ? T("lib.live.ao_val", { set: a.set, v: a.value.toFixed(a.unit === "mV" ? 0 : 3), u: a.unit }) : T("lib.live.ao_unset");
      return html`<tr data-ao=${String(a.ch)}>
        <td class="mono">${"AO" + a.ch}</td>
        <td><span><input type="text" inputMode="decimal" ...${lim} data-livema=${key} disabled=${!run} value=${liveMA[key] ?? ""}
          onInput=${e => { liveMA[key] = e.currentTarget.value; }}/>${a.unit ? html`<span class="sub">${" " + a.unit + " "}</span>` : null}<button
          data-aoset=${String(a.ch)} disabled=${!run} onClick=${() => liveAct(it.id, { op: "ao", ch: a.ch, ma: Number(liveMA[key]) })}>${T("lib.live.ao_set")}</button></span></td>
        <td class="mono">${a.raw !== undefined && a.raw !== null ? String(a.raw) : "-"}</td>
        <td class="mono"><span data-aoval=${String(a.ch)}>${calv}</span></td>
        ${ref(a.ch, "aout")}${liveCmp(lv, a.ch)}</tr>`;
    })));
    for (const a of lv.analog || []) {
      if (!a.calibrated) { parts.push(html`<div class="hint">${T("lib.live.not_cal", { ch: "AO" + a.ch })}</div>`); }
    }
  }

  return html`<div class="live" data-live=${it.id} data-frames=${String(lv.frames)}>
    ${run ? html`<div class="hint">${T("lib.live.frames", { n: lv.frames })}</div>` : null}
    ${parts}
    ${run ? html`<button class="primary" data-liveend=${it.id} onClick=${() => liveAct(it.id, { op: "end" })}>${T("lib.live.end")}</button>` : null}
  </div>`;
}

// DO under load measured by a person, one channel on at a time:
// A din reading as words: which inputs are high.
function dinBitsText(v) {
  const bits = parseInt(v);   // "0x05" or "5"
  if (Number.isNaN(bits) || bits < 0) { return v; }
  if (bits === 0) { return T("lib.din.all_low"); }
  const hi = [];
  for (let i = 0; i < 8; i++) { if ((bits >> i) & 1) { hi.push("DI" + (i + 1)); } }
  return T("lib.din.high", { list: hi.join(T("shell.list_sep")) });
}

// DI level walked by a person in R&D (decisions 128, 133): per input what it should read,
// what the board read and why it ended.
function LibDinWalk({ d }) {
  const why = r => T({ ok: "lib.din.why.ok", wrong: "lib.din.why.wrong", none: "lib.din.why.none" }[r.why] || "lib.din.why.none");
  return html`<div data-dinwalk=${d.on ? String(d.on) : "done"}>
    ${d.on ? html`<div class="hint">${T("lib.din.on", { ch: d.on })}</div>` : null}
    ${(d.rows || []).length ? liveTab([T("lib.live.col.ch"), T("lib.din.col.want"), T("dio.col.board_level"), T("dio.col.result")],
      d.rows.map(r => html`<tr data-ch=${String(r.ch)}>
        <td class="mono">${"DI" + r.ch}</td><td>${T("lib.din.only", { ch: r.ch })}</td><td>${r.seen ? dinBitsText(r.seen) : "-"}</td>
        <td class=${r.pass ? "ok" : "bad"} data-pass=${r.pass ? "1" : "0"}>${(r.pass ? "✅ " : "❌ ") + why(r)}</td></tr>`)) : null}
  </div>`;
}

// raw duty, state, the drop typed as the reference, and the criterion.
function LibDrop({ d }) {
  return html`<div data-drop=${d.on ? String(d.on) : "done"}>
    ${d.on ? html`<div class="hint">${T("lib.drop.on", { ch: d.on })}</div>` : null}
    ${(d.rows || []).length ? liveTab([T("lib.live.col.ch"), T("lib.live.col.raw_do"), T("lib.live.col.state"),
      T("lib.drop.col.ref"), T("lib.drop.col.crit", { max: d.max || "-" })], d.rows.map(r => html`<tr data-ch=${String(r.ch)}>
        <td class="mono">${"DO" + r.ch}</td><td class="mono">${String(r.duty)}</td><td>${T("lib.live.on")}</td>
        <td class="mono">${r.drop === undefined || r.drop === null ? T("lib.drop.skipped") : r.drop + " V"}</td>
        <td class=${r.pass === true ? "ok" : r.pass === false ? "bad" : ""} data-pass=${r.pass === true ? "1" : r.pass === false ? "0" : ""}>${
          r.pass === true ? "✅ " + T("lib.live.pass") : r.pass === false ? "❌ " + T("lib.live.fail") : "-"}</td></tr>`)) : null}
  </div>`;
}
